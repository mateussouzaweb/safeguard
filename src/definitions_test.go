package safeguard

import (
	"strings"
	"testing"
)

func TestDefinitionValidation(t *testing.T) {
	const valid = `version: 1
limitations: [live copy]
steps:
  - type: compose-copy
    service: minio
    containerPath: /data/.
    artifact: data.tar
    direction: capture
`
	if d, err := parseDefinition(valid); err != nil || len(d.Steps) != 1 {
		t.Fatalf("valid definition: %+v, %v", d, err)
	}
	for _, input := range []string{
		strings.Replace(valid, "data.tar", "../data.tar", 1),
		strings.Replace(valid, "/data/.", "/data/../secret", 1),
		strings.Replace(valid, "compose-copy", "arbitrary", 1),
		strings.Replace(valid, "version: 1", "version: 2", 1),
		strings.Replace(valid, "[live copy]", "[42]", 1),
		strings.Replace(valid, "direction: capture", "direction: restore", 1),
		strings.Replace(valid, "[live copy]", "[&note live copy, *note]", 1),
		valid + "version: 1\n",
		valid + "---\nversion: 1\n",
	} {
		if _, err := parseDefinition(input); err == nil {
			t.Errorf("accepted invalid definition:\n%s", input)
		}
	}
}
