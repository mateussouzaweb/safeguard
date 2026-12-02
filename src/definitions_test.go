package safeguard

import (
	"strings"
	"testing"
)

func TestDefinitionValidation(t *testing.T) {
	const valid = `version: 1
limitations: [live copy]
steps:
  - id: capture-data
    action: copy
    context: compose
    service: app
    path: /data/.
    artifact: data.tar
    direction: capture
`
	if d, err := parseDefinition(valid); err != nil || len(d.Steps) != 1 {
		t.Fatalf("valid definition: %+v, %v", d, err)
	}
	for _, input := range []string{
		strings.Replace(valid, "  - id: capture-data\n    action:", "  - action:", 1),
		strings.Replace(valid, "id: capture-data", "id: invalid ID", 1),
		valid + strings.SplitN(valid, "steps:\n", 2)[1],
		strings.Replace(valid, "limitations:", "settings:\n  unknown: value\nlimitations:", 1),
		strings.Replace(valid, "data.tar", "../data.tar", 1),
		strings.Replace(valid, "/data/.", "/data/../secret", 1),
		strings.Replace(valid, "action: copy", "action: arbitrary", 1),
		strings.Replace(valid, "version: 1", "version: 2", 1),
		strings.Replace(valid, "[live copy]", "[42]", 1),
		strings.Replace(valid, "context: compose", "context: systemd", 1),
		strings.Replace(valid, "[live copy]", "[&note live copy, *note]", 1),
		valid + "version: 1\n",
		valid + "---\nversion: 1\n",
	} {
		if _, err := parseDefinition(input); err == nil {
			t.Errorf("accepted invalid definition:\n%s", input)
		}
	}
}

func TestServiceStepContexts(t *testing.T) {
	for _, context := range []string{"systemd", "compose"} {
		for _, action := range []string{"stop", "start"} {
			source := "version: 1\nlimitations: []\nsteps:\n  - {id: manage, service: app, context: " + context + ", action: " + action + "}\n"
			definition, err := parseDefinition(source)
			if err != nil {
				t.Fatalf("parse %s %s: %v", context, action, err)
			}
			step := definition.Steps[0]
			if step.Context != context || step.Action != action {
				t.Errorf("unexpected step: %+v", step)
			}
			if services := serviceNames(definition); (len(services) == 1) != (context == "compose") {
				t.Errorf("wrong Compose services for %s: %v", context, services)
			}
		}
	}
}
