package operations

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestOperationValidation(t *testing.T) {
	const valid = `limitations: [live copy]
steps:
  - id: capture-data
    action: copy
    context: compose
    service: app
    path: /data/.
    artifact: data.tar
    direction: capture
`
	if d, err := parseTestOperation(valid); err != nil || len(d.Steps) != 1 {
		t.Fatalf("valid operation: %+v, %v", d, err)
	}
	for _, input := range []string{
		strings.Replace(valid, "  - id: capture-data\n    action:", "  - action:", 1),
		strings.Replace(valid, "id: capture-data", "id: invalid ID", 1),
		valid + strings.SplitN(valid, "steps:\n", 2)[1],
		strings.Replace(valid, "limitations:", "repository:\n  unknown: value\nlimitations:", 1),
		strings.Replace(valid, "data.tar", "../data.tar", 1),
		strings.Replace(valid, "/data/.", "/data/../secret", 1),
		strings.Replace(valid, "action: copy", "action: arbitrary", 1),
		strings.Replace(valid, "[live copy]", "[42]", 1),
		strings.Replace(valid, "context: compose", "context: systemd", 1),
		strings.Replace(valid, "[live copy]", "[&note live copy, *note]", 1),
		valid + "version: 1\n",
	} {
		if _, err := parseTestOperation(input); err == nil {
			t.Errorf("accepted invalid operation:\n%s", input)
		}
	}
}

func TestServiceStepContexts(t *testing.T) {
	for _, context := range []string{"systemd", "compose"} {
		for _, action := range []string{"stop", "start"} {
			source := "limitations: []\nsteps:\n  - {id: manage, service: app, context: " + context + ", action: " + action + "}\n"
			operation, err := parseTestOperation(source)
			if err != nil {
				t.Fatalf("parse %s %s: %v", context, action, err)
			}
			step := operation.Steps[0]
			if step.Context != context || step.Action != action {
				t.Errorf("unexpected step: %+v", step)
			}
			if services := ServiceNames(operation); (len(services) == 1) != (context == "compose") {
				t.Errorf("wrong Compose services for %s: %v", context, services)
			}
		}
	}
}

func parseTestOperation(source string) (Operation, error) {
	var node yaml.Node
	err := yaml.Unmarshal([]byte(source), &node)
	if err != nil {
		return Operation{}, err
	}
	return ParseConfig(node.Content[0], "capture")
}

func TestOperationRejectsMalformedStepFields(t *testing.T) {
	if _, err := ParseConfig(nil, "capture"); err == nil {
		t.Fatal("missing operation accepted")
	}
	const prefix = "limitations: []\nsteps:\n  - "
	for _, tc := range []struct{ name, step, want string }{
		{"scalar entry", "backup", "invalid backup step"},
		{"unexpected field", "{id: x, action: exec, command: [true], script: echo}", "invalid host exec step"},
		{"non-string field", "{id: x, action: copy, path: true, artifact: file, direction: capture}", "invalid host copy step"},
		{"missing service", "{id: x, context: systemd, action: start}", "invalid systemd start step"},
		{"missing direction", "{id: x, action: copy, path: file, artifact: file}", "invalid host copy step"},
		{"scalar command", "{id: x, action: exec, command: echo}", "invalid host exec step"},
		{"host path outside project", "{id: x, action: copy, path: ../file, artifact: file, direction: capture}", "invalid host copy step"},
		{"input outside artifacts", "{id: x, action: exec, command: [cat], input: ../file}", "invalid host exec step"},
		{"malformed options", "{id: x, context: compose, action: run, service: worker, command: [task], options: [true]}", "invalid compose run step"},
		{"replace on capture", "{id: x, action: copy, path: file, artifact: file, direction: capture, replace: true}", "invalid host copy step"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseTestOperation(prefix + tc.step)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("parse error = %v, want %q", err, tc.want)
			}
		})
	}

	operation, err := parseTestOperation(prefix + "{id: x, context: compose, action: run, service: worker, command: [task], options: [--no-TTY]}")
	if err != nil || len(operation.Steps) != 1 || len(operation.Steps[0].Options) != 1 || operation.Steps[0].Options[0] != "--no-TTY" {
		t.Fatalf("Compose options = %+v, %v", operation, err)
	}
}
