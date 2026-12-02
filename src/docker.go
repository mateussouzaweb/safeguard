package safeguard

import (
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

type composeMount struct {
	Type, Source, Target string
	ReadOnly             bool `json:"read_only"`
}
type composeVolume struct {
	Name, Driver  string
	External      bool
	DriverOptions map[string]string `json:"driver_opts"`
}
type composeService struct {
	Image       string
	Volumes     []composeMount
	Ports       []json.RawMessage
	NetworkMode string `json:"network_mode"`
	Networks    map[string]json.RawMessage
}
type composeProject struct {
	Name     string
	Services map[string]composeService
	Volumes  map[string]composeVolume
	Networks map[string]struct {
		Name, Driver       string
		Internal, External bool
	}
}
type containerInfo struct {
	Image      string
	Config     struct{ Labels map[string]string }
	HostConfig struct {
		PortBindings map[string]json.RawMessage
		NetworkMode  string
	}
	NetworkSettings struct{ Networks map[string]json.RawMessage }
	Mounts          []struct {
		Type, Source, Destination, Name, Driver string
		RW                                      *bool
	}
}

type dockerProject string

func (project dockerProject) output(args ...string) ([]byte, error) {
	cmd := exec.Command("docker", args...)
	cmd.Dir = string(project)
	return cmd.Output()
}

func (project dockerProject) config(services []string) (composeProject, error) {
	var result composeProject
	if len(services) == 0 {
		return result, nil
	}
	raw, err := project.output("compose", "config", "--format", "json")
	if err != nil || json.Unmarshal(raw, &result) != nil {
		return result, errors.New("cannot inspect Compose project")
	}
	return result, nil
}

func serviceNames(definitions ...definition) []string {
	names := map[string]bool{}
	for _, definition := range definitions {
		for _, step := range definition.Steps {
			if step.Context == "compose" {
				names[step.Service] = true
			}
		}
	}
	result := make([]string, 0, len(names))
	for name := range names {
		result = append(result, name)
	}
	slices.Sort(result)
	return result
}

func configuredImages(config composeProject, services []string) (map[string]string, error) {
	result := make(map[string]string, len(services))
	for _, name := range services {
		image := config.Services[name].Image
		if image == "" {
			return nil, errors.New("cannot identify service image")
		}
		result[name] = image
	}
	return result, nil
}

func (project dockerProject) containerIDs(service ...string) ([]string, error) {
	raw, err := project.output(append([]string{"compose", "ps", "-aq", "--no-trunc"}, service...)...)
	return lines(raw), err
}

func lines(raw []byte) []string {
	result := strings.Split(string(raw), "\n")
	return slices.DeleteFunc(result, func(line string) bool { return line == "" })
}

func inspectOne[T any](project dockerProject, args ...string) (T, bool) {
	var items []*T
	raw, err := project.output(args...)
	if err == nil && json.Unmarshal(raw, &items) == nil && len(items) == 1 && items[0] != nil {
		return *items[0], true
	}
	var zero T
	return zero, false
}

func (project dockerProject) actualImages(services []string) (map[string]string, error) {
	images := make(map[string]string, len(services))
	for _, service := range services {
		ids, err := project.containerIDs(service)
		if err != nil || len(ids) != 1 {
			return nil, errors.New("cannot identify service container")
		}
		container, ok := inspectOne[containerInfo](project, "inspect", ids[0])
		if !ok || !strings.HasPrefix(container.Image, "sha256:") {
			return nil, errors.New("cannot identify service image")
		}
		images[service] = container.Image
	}
	return images, nil
}

func (project dockerProject) resolvedImages(services []string, images map[string]string) (map[string]string, error) {
	result := make(map[string]string, len(images))
	resolved := make(map[string]string, len(images))
	for _, service := range services {
		name := images[service]
		id, ok := resolved[name]
		if !ok {
			image, valid := inspectOne[struct{ ID string }](project, "image", "inspect", name)
			if !valid || !strings.HasPrefix(image.ID, "sha256:") {
				return nil, errors.New("cannot identify configured service image")
			}
			id = image.ID
			resolved[name] = id
		}
		result[service] = id
	}
	return result, nil
}

func inside(parent, child string) bool {
	relative, err := filepath.Rel(parent, child)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
}

func (config composeProject) volume(name string) (composeVolume, bool) {
	if volume, ok := config.Volumes[name]; ok {
		return volume, true
	}
	for _, volume := range config.Volumes {
		if volume.Name == name {
			return volume, true
		}
	}
	return composeVolume{}, false
}

const serviceLabel = "com.docker.compose.service"
const projectLabel = "com.docker.compose.project"

func (project dockerProject) validateDestination(services []string, config composeProject) error {
	if len(services) == 0 {
		return nil
	}
	if config.Name == "" {
		return errors.New("cannot identify recovery project")
	}
	ids, err := project.containerIDs()
	if err != nil {
		return errors.New("cannot inspect recovery containers")
	}
	projectIDs := map[string]bool{}
	for _, id := range ids {
		projectIDs[id] = true
	}
	if err := project.validateNetworks(config, ids, projectIDs); err != nil {
		return err
	}
	for _, name := range services {
		if err := project.validateMounts(config, name, projectIDs); err != nil {
			return err
		}
	}
	return nil
}

func (project dockerProject) validateNetworks(config composeProject, ids []string, projectIDs map[string]bool) error {
	allowed := map[string]bool{}
	isolated := func(name string) bool {
		info, ok := inspectOne[struct {
			Internal   bool
			Driver     string
			Containers map[string]json.RawMessage
		}](project, "network", "inspect", name)
		if !ok || !info.Internal || info.Driver != "bridge" {
			return false
		}
		for member := range info.Containers {
			if !projectIDs[member] {
				return false
			}
		}
		return true
	}
	for _, service := range config.Services {
		if len(service.Ports) != 0 || (service.NetworkMode != "" && service.NetworkMode != "none") {
			return errors.New("recovery project must not publish ports or use host networking")
		}
		for network := range service.Networks {
			desired, ok := config.Networks[network]
			if !ok || !desired.Internal || desired.External || (desired.Driver != "" && desired.Driver != "bridge") {
				return errors.New("recovery project requires isolated internal networks")
			}
			name := desired.Name
			if name == "" {
				name = network
			}
			if !isolated(name) {
				return errors.New("recovery network is not isolated")
			}
			allowed[name] = true
		}
	}
	for _, id := range ids {
		container, ok := inspectOne[containerInfo](project, "inspect", id)
		if !ok {
			return errors.New("cannot inspect recovery project container")
		}
		service, ok := config.Services[container.Config.Labels[serviceLabel]]
		mode := container.HostConfig.NetworkMode
		if !ok || len(container.HostConfig.PortBindings) != 0 ||
			(service.NetworkMode == "none" && mode != "none") || (service.NetworkMode != "none" && !allowed[mode]) {
			return errors.New("recovery container networking differs from its configuration")
		}
		for network := range container.NetworkSettings.Networks {
			if !allowed[network] || !isolated(network) {
				return errors.New("recovery network is not isolated")
			}
		}
	}
	return nil
}

func (project dockerProject) validateMounts(config composeProject, name string, projectIDs map[string]bool) error {
	service, ok := config.Services[name]
	if !ok {
		return errors.New("cannot inspect recovery service mounts")
	}
	for _, mount := range service.Volumes {
		if mount.ReadOnly {
			continue
		}
		switch mount.Type {
		case "bind":
			source, err := filepath.EvalSymlinks(mount.Source)
			if mount.Source == "" || err != nil || !inside(string(project), source) {
				return errors.New("recovery bind mount is outside the isolated destination")
			}
		case "volume":
			volume, ok := config.volume(mount.Source)
			if mount.Source == "" || !ok || volume.External || (volume.Driver != "" && volume.Driver != "local") || len(volume.DriverOptions) != 0 {
				return errors.New("recovery requires isolated local volumes")
			}
		case "tmpfs":
		default:
			return errors.New("unsupported recovery mount")
		}
	}
	ids, err := project.containerIDs(name)
	if err != nil || len(ids) != 1 || !projectIDs[ids[0]] {
		return errors.New("recovery requires one existing container per service")
	}
	container, ok := inspectOne[containerInfo](project, "inspect", ids[0])
	if !ok || container.Config.Labels[projectLabel] != config.Name ||
		container.Config.Labels[serviceLabel] != name || container.Mounts == nil {
		return errors.New("recovery container identity is invalid")
	}
	seen := map[string]bool{}
	for _, actual := range container.Mounts {
		index := slices.IndexFunc(service.Volumes, func(m composeMount) bool { return m.Target == actual.Destination })
		if index < 0 || actual.Destination == "" {
			return errors.New("recovery container mounts differ from its configuration")
		}
		desired := service.Volumes[index]
		if desired.Type != actual.Type || actual.RW == nil || *actual.RW == desired.ReadOnly {
			return errors.New("recovery container mounts differ from its configuration")
		}
		seen[actual.Destination] = true
		switch actual.Type {
		case "bind":
			source, sourceErr := filepath.EvalSymlinks(actual.Source)
			expected, expectedErr := filepath.EvalSymlinks(desired.Source)
			if actual.Source == "" || desired.Source == "" || sourceErr != nil || expectedErr != nil || source != expected {
				return errors.New("recovery bind mount differs from its configuration")
			}
			if *actual.RW && !inside(string(project), source) {
				return errors.New("recovery bind mount is outside the isolated destination")
			}
		case "volume":
			volume, _ := config.volume(desired.Source)
			expected := volume.Name
			if expected == "" {
				expected = desired.Source
			}
			if actual.Name == "" || actual.Name != expected || actual.Driver != "local" {
				return errors.New("recovery volume differs from its configuration")
			}
			if err := project.validateVolume(actual.Name, projectIDs); err != nil {
				return err
			}
		case "tmpfs":
		default:
			return errors.New("unsupported recovery mount")
		}
	}
	for _, mount := range service.Volumes {
		if !seen[mount.Target] {
			return errors.New("recovery container is missing configured mounts")
		}
	}
	return nil
}

func (project dockerProject) validateVolume(name string, projectIDs map[string]bool) error {
	info, ok := inspectOne[struct {
		Driver  string
		Options map[string]json.RawMessage
	}](project, "volume", "inspect", name)
	if !ok || info.Driver != "local" || len(info.Options) != 0 {
		return errors.New("recovery requires ordinary local volumes")
	}
	users, err := project.output("ps", "-aq", "--no-trunc", "--filter", "volume="+name)
	if err != nil {
		return errors.New("cannot inspect recovery containers")
	}
	for _, id := range lines(users) {
		if !projectIDs[id] {
			return errors.New("recovery volume is shared with another project")
		}
	}
	return nil
}
