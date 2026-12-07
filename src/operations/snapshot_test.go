package operations

import (
	"encoding/json"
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

func TestRestorePreflightsManifestAndEveryArtifact(t *testing.T) {
	for _, tc := range []struct{ name, response, wantError string }{
		{"all steps approved", "yes\nyes\nyes\n", ""},
		{"second step skipped", "yes\nyes\nskip\n", ""},
		{"second step declined", "yes\nyes\nno\n", "confirmation declined"},
		{"missing manifest", "yes\nyes\nyes\n", "no such file"},
		{"malformed manifest", "yes\nyes\nyes\n", "invalid backup manifest"},
		{"wrong identity", "yes\nyes\nyes\n", "manifest identity"},
		{"wrong version", "yes\nyes\nyes\n", "manifest identity"},
		{"changed definition", "yes\nyes\nyes\n", "definition is incompatible"},
		{"missing later artifact", "yes\nyes\nyes\n", "second"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			source := testsupport.Dir(t, root, "source")
			target := testsupport.Dir(t, root, "target")
			recovery := Operation{Steps: []Step{
				{ID: "first", Context: "project", Action: "copy", Path: "first.txt", Artifact: "first", Direction: "restore"},
				{ID: "second", Context: "project", Action: "copy", Path: "second.txt", Artifact: "second", Direction: "restore"},
			}}
			hash := recoveryHash(recovery)
			record := manifest{Version: 1, Identity: "team:source", RecoveryHash: hash}
			switch tc.name {
			case "wrong identity":
				record.Identity = "team:other"
			case "wrong version":
				record.Version = 2
			case "changed definition":
				record.RecoveryHash = "other"
			}
			var staging string
			session := repository.Session{Identity: "team:source", Repository: restoreRepository{restore: func(id, dir string) error {
				if id != "snapshot" {
					t.Fatalf("restored snapshot %q", id)
				}
				staging = dir
				raw, err := json.Marshal(record)
				if err != nil {
					return err
				}
				switch tc.name {
				case "missing manifest":
				case "malformed manifest":
					testsupport.WriteFile(t, filepath.Join(dir, manifestFile), "{")
				default:
					testsupport.WriteFile(t, filepath.Join(dir, manifestFile), string(raw))
				}
				testsupport.WriteFile(t, filepath.Join(dir, "first"), "first payload")
				if tc.name != "missing later artifact" && tc.name != "second step skipped" {
					testsupport.WriteFile(t, filepath.Join(dir, "second"), "second payload")
				}
				return nil
			}}}
			confirm := ConfirmationFrom(strings.NewReader(tc.response), io.Discard)
			err := Restore(source, "snapshot", target, recovery, session, io.Discard, confirm)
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

func TestRecoveryHashCompatibility(t *testing.T) {
	// SHA-256 of the existing manifest input {"Limitations":null,"Steps":null}.
	const want = "0e2d3e0f69c3d7a018ae5786eb5de0ba7923a63bee40c6ecd9bbfea3c700e981"
	if got := recoveryHash(Operation{}); got != want {
		t.Fatalf("recovery hash = %s, want %s", got, want)
	}
}
