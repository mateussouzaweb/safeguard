package safeguard

import (
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

type definition struct {
	Settings    *backupSettings
	Limitations []string
	Steps       []step
}

type step struct {
	ID, Context, Action, Service, CommandInput, CommandOutput string
	Artifact, Direction, Path                                 string
	Command, Options                                          []string
	Replace                                                   bool
}

var servicePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

func relativeArtifact(value string) bool {
	if strings.ContainsRune(value, 0) {
		return false
	}
	for _, part := range strings.Split(value, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// fields accepts only the specified keys and rejects aliases and duplicates.
func fields(node *yaml.Node, allowed ...string) (map[string]*yaml.Node, bool) {
	if node.Kind != yaml.MappingNode || node.ShortTag() != "!!map" {
		return nil, false
	}
	result := make(map[string]*yaml.Node)
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str" || !slices.Contains(allowed, key.Value) || result[key.Value] != nil {
			return nil, false
		}
		result[key.Value] = value
	}
	return result, true
}

func scalar(node *yaml.Node, tag string) (string, bool) {
	if node == nil || node.Kind != yaml.ScalarNode || node.ShortTag() != tag {
		return "", false
	}
	return node.Value, true
}

func stringList(node *yaml.Node, arguments bool) ([]string, bool) {
	if node == nil || node.Kind != yaml.SequenceNode || node.ShortTag() != "!!seq" {
		return nil, false
	}
	result := make([]string, 0, len(node.Content))
	for _, item := range node.Content {
		value, ok := scalar(item, "!!str")
		if !ok || (arguments && strings.ContainsRune(value, 0)) {
			return nil, false
		}
		result = append(result, value)
	}
	return result, true
}

func parseDefinition(source string) (definition, error) {
	invalid := errors.New("invalid backup definition")
	var doc, extra yaml.Node
	decoder := yaml.NewDecoder(strings.NewReader(source))
	if decoder.Decode(&doc) != nil || len(doc.Content) != 1 || decoder.Decode(&extra) != io.EOF {
		return definition{}, invalid
	}
	root, ok := fields(doc.Content[0], "version", "limitations", "steps", "settings")
	if !ok {
		return definition{}, invalid
	}
	var version float64
	versionNode := root["version"]
	if versionNode == nil || versionNode.Kind != yaml.ScalarNode ||
		(versionNode.ShortTag() != "!!int" && versionNode.ShortTag() != "!!float") ||
		versionNode.Decode(&version) != nil || version != 1 {
		return definition{}, invalid
	}
	limitations, ok := stringList(root["limitations"], false)
	steps := root["steps"]
	if !ok || steps == nil || steps.Kind != yaml.SequenceNode || steps.ShortTag() != "!!seq" || len(steps.Content) == 0 {
		return definition{}, invalid
	}
	result := definition{Limitations: limitations}
	if node := root["settings"]; node != nil {
		settings, err := parseBackupSettings(node)
		if err != nil {
			return definition{}, err
		}
		result.Settings = &settings
	}
	ids := make(map[string]bool, len(steps.Content))
	for _, node := range steps.Content {
		operation, err := parseStep(node)
		if err != nil {
			return definition{}, err
		}
		if ids[operation.ID] {
			return definition{}, fmt.Errorf("duplicate step ID %q", operation.ID)
		}
		ids[operation.ID] = true
		result.Steps = append(result.Steps, operation)
	}
	return result, nil
}

type backupSettings struct {
	Namespace string
	Password  string
	Retention retentionPolicy
}

func parseBackupSettings(node *yaml.Node) (backupSettings, error) {
	var settings backupSettings
	values, ok := fields(node, "namespace", "password", "retention")
	if !ok {
		return settings, errors.New("invalid backup settings")
	}
	for name, node := range values {
		value, valid := scalar(node, "!!str")
		if !valid || value == "" || strings.ContainsAny(value, "\x00\r\n") {
			return settings, fmt.Errorf("invalid backup setting %s", name)
		}
		switch name {
		case "namespace":
			if !participantPattern.MatchString(value) {
				return settings, errors.New("invalid backup namespace")
			}
			settings.Namespace = value
		case "password":
			settings.Password = value
		case "retention":
			settings.Retention = retentionPolicy(value)
			if !settings.Retention.valid() {
				return settings, errors.New("invalid backup retention policy")
			}
		}
	}
	return settings, nil
}

var stepFields = map[string]map[string][]string{
	"host": {
		"exec":     {"command", "input", "output"},
		"copy":     {"path", "artifact", "direction", "replace"},
		"compress": {"path", "artifact", "direction"},
	},
	"systemd": {
		"start": {"service"},
		"stop":  {"service"},
	},
	"compose": {
		"exec":     {"service", "command", "input", "output"},
		"run":      {"service", "command", "options"},
		"copy":     {"service", "path", "artifact", "direction"},
		"compress": {"service", "path", "artifact", "direction"},
		"start":    {"service"},
		"stop":     {"service"},
	},
}

func parseStep(node *yaml.Node) (step, error) {
	if node.Kind != yaml.MappingNode {
		return step{}, errors.New("invalid backup step")
	}
	context := "host"
	var action string
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		switch key.Value {
		case "context":
			context, _ = scalar(value, "!!str")
		case "action":
			action, _ = scalar(value, "!!str")
		}
	}
	allowed, exists := stepFields[context][action]
	if !exists {
		return step{}, fmt.Errorf("unsupported action %q in context %q", action, context)
	}
	invalid := fmt.Errorf("invalid %s %s step", context, action)
	values, ok := fields(node, append(slices.Clone(allowed), "id", "context", "action")...)
	if !ok {
		return step{}, invalid
	}
	id, ok := scalar(values["id"], "!!str")
	if !ok || !servicePattern.MatchString(id) {
		return step{}, fmt.Errorf("%s step requires a valid id", action)
	}
	result := step{ID: id, Context: context, Action: action}
	for key, target := range map[string]*string{
		"service": &result.Service, "input": &result.CommandInput, "output": &result.CommandOutput,
		"artifact": &result.Artifact, "direction": &result.Direction,
		"path": &result.Path,
	} {
		if field := values[key]; field != nil {
			value, valid := scalar(field, "!!str")
			if !valid {
				return step{}, invalid
			}
			*target = value
		}
	}
	if slices.Contains(allowed, "service") && !servicePattern.MatchString(result.Service) {
		return step{}, invalid
	}
	if slices.Contains(allowed, "direction") && result.Direction != "capture" && result.Direction != "restore" {
		return step{}, invalid
	}
	if slices.Contains(allowed, "artifact") && !relativeArtifact(result.Artifact) {
		return step{}, invalid
	}
	if slices.Contains(allowed, "command") {
		result.Command, ok = stringList(values["command"], true)
		if !ok || len(result.Command) == 0 || result.Command[0] == "" {
			return step{}, invalid
		}
	}
	if slices.Contains(allowed, "path") {
		if context == "host" && !relativeArtifact(result.Path) {
			return step{}, invalid
		}
		if context == "compose" {
			if !strings.HasPrefix(result.Path, "/") || path.Clean(result.Path) == "/" ||
				slices.Contains(strings.Split(result.Path, "/"), "..") || strings.ContainsRune(result.Path, 0) {
				return step{}, invalid
			}
			result.Path = path.Clean(result.Path)
		}
	}
	if (values["input"] != nil && !relativeArtifact(result.CommandInput)) ||
		(values["output"] != nil && !relativeArtifact(result.CommandOutput)) {
		return step{}, invalid
	}
	if values["options"] != nil {
		result.Options, ok = stringList(values["options"], true)
		if !ok {
			return step{}, invalid
		}
	}
	if field := values["replace"]; field != nil {
		value, valid := scalar(field, "!!bool")
		if !valid || result.Direction != "restore" {
			return step{}, invalid
		}
		result.Replace = strings.EqualFold(value, "true")
	}

	return result, nil
}
