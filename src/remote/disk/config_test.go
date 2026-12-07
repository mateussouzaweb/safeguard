package disk

import (
	"testing"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
	"go.yaml.in/yaml/v3"
)

func TestParseDiskConfig(t *testing.T) {
	for _, tc := range []struct{ name, source, want string }{
		{"absolute path", "path: /backup path/nested/..", "/backup path"},
		{"relative path", "path: backups", "absolute directory path"},
		{"root after cleaning", "path: /backups/..", "dedicated backup directory"},
		{"wrong scalar", "path: 42", "absolute directory path"},
		{"unknown field", "mount: /backups", "invalid disk remote"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var doc yaml.Node
			if err := yaml.Unmarshal([]byte(tc.source), &doc); err != nil {
				t.Fatal(err)
			}
			got, err := ParseConfig(doc.Content[0])
			if tc.name != "absolute path" {
				testsupport.RequireError(t, err, tc.want)
				return
			}
			if r, ok := got.(diskRemote); err != nil || !ok || r.path != tc.want {
				t.Fatalf("remote = %+v, %v", got, err)
			}
		})
	}
}
