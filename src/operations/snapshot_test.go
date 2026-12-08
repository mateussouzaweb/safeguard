package operations

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
	"github.com/mateussouzaweb/safeguard/src/repository"
)

type restoreRepository struct {
	repository.Repository
	restore func(string, string) error
}

func (r restoreRepository) Restore(id, staging string) error { return r.restore(id, staging) }

func TestRestorePreflightsEveryArtifact(t *testing.T) {
	for _, tc := range []struct{ name, response, wantError string }{
		{"all steps approved", "yes\nyes\nyes\n", ""},
		{"second step skipped", "yes\nyes\nskip\n", ""},
		{"second step declined", "yes\nyes\nno\n", "confirmation declined"},
		{"missing later artifact", "yes\nyes\nyes\n", "second"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			source := testsupport.Dir(t, root, "source")
			target := testsupport.Dir(t, root, "target")
			operation := Operation{Steps: []Step{
				{ID: "first", Context: "project", Action: "copy", Path: "first.txt", Artifact: "first", Direction: "restore"},
				{ID: "second", Context: "project", Action: "copy", Path: "second.txt", Artifact: "second", Direction: "restore"},
			}}
			var staging string
			session := repository.Session{Repository: restoreRepository{restore: func(id, dir string) error {
				if id != "snapshot" {
					t.Fatalf("restored snapshot %q", id)
				}
				staging = dir
				testsupport.WriteFile(t, filepath.Join(dir, "first"), "first payload")
				if tc.name != "missing later artifact" && tc.name != "second step skipped" {
					testsupport.WriteFile(t, filepath.Join(dir, "second"), "second payload")
				}
				return nil
			}}}
			confirm := ConfirmationFrom(strings.NewReader(tc.response), io.Discard)
			err := Restore(source, "snapshot", target, operation, session, io.Discard, confirm)
			if (staging == "") != (tc.name == "second step declined") {
				t.Fatalf("unexpected repository restore: staging=%q, error=%v", staging, err)
			}
			if staging != "" {
				testsupport.RequireMissing(t, staging)
			}
			entries, listErr := os.ReadDir(target)
			if listErr != nil {
				t.Fatal(listErr)
			}
			var names []string
			for _, entry := range entries {
				names = append(names, entry.Name())
			}
			if tc.wantError != "" {
				testsupport.RequireError(t, err, tc.wantError)
				if len(names) != 0 {
					t.Fatalf("restore modified target before validation: %v", names)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"first.txt"}
			if tc.name == "all steps approved" {
				want = append(want, "second.txt")
			}
			if !reflect.DeepEqual(names, want) {
				t.Fatalf("restored files = %v, want %v", names, want)
			}
			for _, name := range want {
				payload, err := os.ReadFile(filepath.Join(target, name))
				if err != nil || string(payload) != strings.TrimSuffix(name, ".txt")+" payload" {
					t.Fatalf("%s = %q (%v)", name, payload, err)
				}
			}
		})
	}
}
