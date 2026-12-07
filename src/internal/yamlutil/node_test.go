package yamlutil

import (
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestFields(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		valid        bool
	}{
		{"mapping", "name: value", true},
		{"duplicate", "name: first\nname: second", false},
		{"unknown", "other: value", false},
		{"non-string key", "123: value", false},
		{"sequence", "[name]", false},
		{"custom tag", "!custom {name: value}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var doc yaml.Node
			if err := yaml.Unmarshal([]byte(tc.source), &doc); err != nil {
				t.Fatal(err)
			}
			fields, valid := Fields(doc.Content[0], "name")
			if valid != tc.valid {
				t.Fatalf("Fields = %v, %v", fields, valid)
			}
			if valid {
				if value, ok := Scalar(fields["name"], "!!str"); !ok || value != "value" {
					t.Fatalf("Scalar = %q, %v", value, ok)
				}
				if _, ok := Scalar(fields["name"], "!!int"); ok {
					t.Fatal("accepted wrong scalar type")
				}
				if _, ok := Scalar(fields["missing"], "!!str"); ok {
					t.Fatal("accepted missing scalar")
				}
			}
		})
	}
}

func TestValidIdentifier(t *testing.T) {
	for value, want := range map[string]bool{"A1._-": true, "": false, "-option": false, ".hidden": false, "a/b": false, "a\n": false} {
		if got := ValidIdentifier(value); got != want {
			t.Errorf("ValidIdentifier(%q) = %v, want %v", value, got, want)
		}
	}
}
