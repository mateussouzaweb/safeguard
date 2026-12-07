package docker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
)

func TestValidateDestination(t *testing.T) {
	for _, tc := range []struct{ name, wantError string }{
		{"isolated", ""},
		{"configured port", "must not publish ports"},
		{"runtime port", "networking differs"},
		{"shared network", "network is not isolated"},
		{"shared volume", "volume is shared"},
		{"wrong volume", "volume differs"},
		{"outside bind", "bind mount is outside"},
		{"wrong project", "container identity is invalid"},
		{"missing mount", "missing configured mounts"},
		{"unnamed project", "cannot identify recovery project"},
		{"missing service", "cannot inspect recovery service mounts"},
		{"external volume", "requires isolated local volumes"},
		{"nonstandard volume", "requires ordinary local volumes"},
		{"undeclared mount", "mounts differ"},
		{"wrong mount permissions", "mounts differ"},
		{"unsupported mount", "unsupported recovery mount"},
		{"isolated bind", ""},
		{"different bind source", "bind mount differs"},
		{"readonly bind", ""},
		{"unexpected attached network", "network is not isolated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			project := testsupport.Dir(t, root, "project")
			bin := testsupport.Dir(t, root, "bin")
			t.Setenv("PATH", bin)
			t.Setenv("SAFEGUARD_DOCKER_FIXTURES", root)
			script := `#!/bin/sh
case "$1 $2" in
  'compose config') fixture=config ;;
  'compose ps') printf 'container-id\n'; exit 0 ;;
  'inspect container-id') fixture=container ;;
  'network inspect') fixture=network ;;
  'volume inspect') fixture=volume ;;
  'ps -aq') fixture=users ;;
  *) exit 8 ;;
esac
while IFS= read -r line; do printf '%s\n' "$line"; done < "$SAFEGUARD_DOCKER_FIXTURES/$fixture"
`
			if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			service := composeService{Image: "db:1", Networks: map[string]json.RawMessage{"private": nil}, Volumes: []composeMount{{Type: "volume", Source: "data", Target: "/data"}}}
			users, members := "container-id\n", `{"container-id":{}}`
			volumeInspection := `[{"Driver":"local","Options":{}}]`
			actualVolume, label := "project_data", "project"
			var ports map[string]json.RawMessage
			switch tc.name {
			case "configured port":
				service.Ports = []json.RawMessage{json.RawMessage(`{}`)}
			case "runtime port":
				ports = map[string]json.RawMessage{"80/tcp": json.RawMessage(`[]`)}
			case "shared network":
				members = `{"container-id":{},"other":{}}`
			case "shared volume":
				users += "other\n"
			case "wrong volume":
				actualVolume = "other_data"
			case "outside bind", "readonly bind":
				service.Volumes = []composeMount{{Type: "bind", Source: root, Target: "/data", ReadOnly: tc.name == "readonly bind"}}
			case "isolated bind", "different bind source":
				service.Volumes = []composeMount{{Type: "bind", Source: project, Target: "/data"}}
			case "unsupported mount":
				service.Volumes[0].Type = "unknown"
			case "nonstandard volume":
				volumeInspection = `[{"Driver":"local","Options":{"type":"nfs"}}]`
			case "wrong project":
				label = "other"
			}
			var config composeProject
			if err := json.Unmarshal([]byte(`{"name":"project","networks":{"private":{"name":"project_private","internal":true}},"volumes":{"data":{"name":"project_data"}}}`), &config); err != nil {
				t.Fatal(err)
			}
			config.Services = map[string]composeService{"db": service}
			switch tc.name {
			case "unnamed project":
				config.Name = ""
			case "external volume":
				config.Volumes["data"] = composeVolume{External: true}
			}
			var container containerInfo
			container.Config.Labels = map[string]string{projectLabel: label, serviceLabel: "db"}
			container.HostConfig.NetworkMode = "project_private"
			container.HostConfig.PortBindings = ports
			container.NetworkSettings.Networks = map[string]json.RawMessage{"project_private": nil}
			if err := json.Unmarshal([]byte(`[{"Type":"volume","Destination":"/data","Driver":"local","RW":true}]`), &container.Mounts); err != nil {
				t.Fatal(err)
			}
			container.Mounts[0].Name = actualVolume
			switch tc.name {
			case "missing mount":
				container.Mounts = container.Mounts[:0]
			case "undeclared mount":
				container.Mounts[0].Destination = "/other"
			case "wrong mount permissions":
				*container.Mounts[0].RW = false
			case "isolated bind", "different bind source", "readonly bind":
				container.Mounts[0].Type = "bind"
				container.Mounts[0].Source = service.Volumes[0].Source
				*container.Mounts[0].RW = !service.Volumes[0].ReadOnly
				if tc.name == "different bind source" {
					container.Mounts[0].Source = root
				}
			case "unexpected attached network":
				container.NetworkSettings.Networks["external"] = nil
			}
			writeJSON := func(name string, value any) {
				t.Helper()
				raw, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				testsupport.WriteFile(t, filepath.Join(root, name), string(raw)+"\n")
			}
			writeJSON("config", config)
			writeJSON("container", []containerInfo{container})
			testsupport.WriteFile(t, filepath.Join(root, "network"), `[{"Internal":true,"Driver":"bridge","Containers":`+members+` }]`+"\n")
			testsupport.WriteFile(t, filepath.Join(root, "volume"), volumeInspection+"\n")
			testsupport.WriteFile(t, filepath.Join(root, "users"), users)
			docker := DockerProject(project)
			readConfig, err := docker.Config([]string{"db"})
			if err != nil {
				t.Fatal(err)
			}
			services := []string{"db"}
			if tc.name == "missing service" {
				services = []string{"undefined"}
			}
			err = docker.ValidateDestination(services, readConfig)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("destination error = %v, want %q", err, tc.wantError)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}
