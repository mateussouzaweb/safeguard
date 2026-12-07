package repository

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
	"go.yaml.in/yaml/v3"
)

type importRepository struct {
	Repository
	directory string
	identity  string
	verifyErr error
	empty     bool
}

func (r importRepository) Initialized() (bool, error) {
	_, err := os.Stat(filepath.Join(r.directory, "data"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (r importRepository) Verify() error {
	if r.identity != "example:source" {
		return errors.New("verification requires downloaded identity")
	}
	return r.verifyErr
}

func (r importRepository) Snapshots() ([]SnapshotEntry, error) {
	if r.empty {
		return nil, nil
	}
	return []SnapshotEntry{{ID: "complete"}}, nil
}

func (r importRepository) TransientPaths() ([]string, []string) {
	return []string{"lock"}, []string{"cache"}
}

func TestWorkspaceImportInstallsOnlyVerifiedRepository(t *testing.T) {
	transferErr := errors.New("transfer failed")
	verifyErr := errors.New("verification failed")
	for _, tc := range []struct {
		name, wantError, existingIdentity string
		fetchErr, verifyErr               error
		missingRepo, empty                bool
	}{
		{name: "successful"},
		{name: "retry with matching metadata", existingIdentity: "example:source"},
		{name: "conflicting metadata", existingIdentity: "example:other", wantError: "identity differs"},
		{name: "transfer failed", fetchErr: transferErr, wantError: "transfer failed"},
		{name: "missing repository", missingRepo: true, wantError: "missing an initialized repository"},
		{name: "verification failed", verifyErr: verifyErr, wantError: "verification failed"},
		{name: "no completed snapshots", empty: true, wantError: "no completed snapshots"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project := t.TempDir()
			ws, err := LockWorkspace(project, "backups")
			if err != nil {
				t.Fatal(err)
			}
			defer ws.Close()
			metadata := filepath.Join(ws.dir, identityFilename)
			if tc.existingIdentity != "" {
				if err := writeIdentity(metadata, Identity{tc.existingIdentity, "example"}); err != nil {
					t.Fatal(err)
				}
			}
			var passwordFile string
			config := Config{Password: "test-password", Namespace: "example", open: func(dir, password, identity string) Repository {
				passwordFile = password
				return importRepository{directory: dir, identity: identity, verifyErr: tc.verifyErr, empty: tc.empty}
			}}
			var stage string
			fetch := func(m Mirror) error {
				stage = m.Root
				want := Mirror{Root: stage, Files: []string{"safeguard.json"}, Directories: []string{"repository"}, ExcludedFiles: []string{"repository/lock"}, ExcludedDirectories: []string{"repository/cache"}}
				if !reflect.DeepEqual(m, want) || filepath.Dir(stage) != ws.dir || stage == ws.dir {
					t.Fatalf("unexpected staging mirror: %+v", m)
				}
				if err := writeIdentity(filepath.Join(stage, identityFilename), Identity{"example:source", "example"}); err != nil {
					t.Fatal(err)
				}
				if !tc.missingRepo {
					dir := testsupport.Dir(t, stage, repositoryDirectory)
					testsupport.WriteFile(t, filepath.Join(dir, "data"), "snapshot payload")
				}
				return tc.fetchErr
			}
			err = ws.Import(config, nil, io.Discard, fetch)
			if stage == "" || passwordFile == "" {
				t.Fatalf("import did not run: %v", err)
			}
			testsupport.RequireMissing(t, stage)
			testsupport.RequireMissing(t, passwordFile)
			destination := filepath.Join(ws.dir, repositoryDirectory)
			if tc.wantError != "" {
				testsupport.RequireError(t, err, tc.wantError)
				testsupport.RequireMissing(t, destination)
				if tc.existingIdentity == "" {
					testsupport.RequireMissing(t, metadata)
				} else {
					got, err := LoadIdentity(ws.dir, "", "example", nil, false)
					if err != nil || got.Identity != tc.existingIdentity {
						t.Fatalf("existing metadata changed: %+v, %v", got, err)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := LoadIdentity(ws.dir, "", "example", nil, false)
			if err != nil || got.Identity != "example:source" {
				t.Fatalf("installed identity = %+v, %v", got, err)
			}
			if data, err := os.ReadFile(filepath.Join(destination, "data")); err != nil || string(data) != "snapshot payload" {
				t.Fatalf("installed data = %q, %v", data, err)
			}
			err = ws.Import(config, nil, io.Discard, func(Mirror) error { t.Fatal("fetched over existing repository"); return nil })
			testsupport.RequireError(t, err, "existing local repository")
		})
	}
}

func TestLoadIdentityMigratesLegacyMetadata(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, identityFilename)
	testsupport.WriteFile(t, path, `{"identity":"example:old-project"}`)
	_, err := LoadIdentity(dir, "new-project", "other", nil, false)
	testsupport.RequireError(t, err, "does not match")
	want := Identity{"example:old-project", "example"}
	for i := 0; i < 2; i++ {
		if got, err := LoadIdentity(dir, "new-project", "example", nil, false); err != nil || got != want {
			t.Fatalf("identity = %+v, %v", got, err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(data, []byte(`"namespace":"example"`)) {
		t.Fatalf("legacy metadata was not persisted: %q, %v", data, err)
	}
}

func TestPasswordFile(t *testing.T) {
	var prompt bytes.Buffer
	path, cleanup, err := PasswordFile(strings.NewReader("  secret  \r\n"), &prompt, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	if data, err := os.ReadFile(path); err != nil || string(data) != "  secret  \n" {
		t.Fatalf("password = %q, %v", data, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("password file unsafe: %v, %v", info, err)
	}
	if !strings.Contains(prompt.String(), "password:") || strings.Contains(prompt.String(), "secret") {
		t.Fatalf("unexpected prompt: %q", prompt.String())
	}
	cleanup()
	testsupport.RequireMissing(t, path)
	for _, input := range []string{"", "\r\n", "a\x00b\n", "a\rb\n"} {
		path, cleanup, err := PasswordFile(strings.NewReader(input), io.Discard, "")
		if path != "" || cleanup != nil || err == nil {
			t.Errorf("accepted invalid input %q", input)
		}
	}
}

func TestParseRepositoryConfig(t *testing.T) {
	for _, tc := range []struct{ fields, wantError string }{
		{"type: restic\nnamespace: example\nretention: all\npath: backups", ""},
		{"type: restic\nnamespace: example\nretention: all", "repository.path is required"},
		{"type: restic\nnamespace: example\nretention: all\npath: 123", "invalid repository.path"},
		{"type: restic\nretention: all", "namespace is required"},
		{"type: restic\nnamespace: example", "retention is required"},
		{"namespace: a/b\nretention: all", "invalid repository.namespace"},
		{"namespace: example\nretention: forever", "invalid repository.retention"},
		{"namespace: example\nretention: all\npath: backups\ntype: unknown", "unsupported repository.type"},
		{"namespace: example\nretention: all\npassword: 123", "invalid repository.password"},
	} {
		t.Run(tc.fields, func(t *testing.T) {
			var doc yaml.Node
			if err := yaml.Unmarshal([]byte(tc.fields), &doc); err != nil {
				t.Fatal(err)
			}
			called := false
			cfg, err := ParseConfig(doc.Content[0], map[string]Factory{"restic": func(dir, password, identity string) Repository {
				called = true
				if dir != "dir" || password != "password" || identity != "example:source" {
					t.Fatalf("provider inputs = %q %q %q", dir, password, identity)
				}
				return importRepository{}
			}})
			if tc.wantError != "" {
				testsupport.RequireError(t, err, tc.wantError)
				return
			}
			if err != nil || cfg.Type != "restic" || cfg.Path != "backups" || cfg.Namespace != "example" || cfg.Retention != RetainAll {
				t.Fatalf("config = %+v, %v", cfg, err)
			}
			cfg.Open("dir", "password", "example:source")
			if !called {
				t.Fatal("provider was not opened")
			}
		})
	}
}

func TestLockWorkspaceRejectsUnexpectedFilesystemEntries(t *testing.T) {
	for _, name := range []string{"symlinked backup", "backup regular file", "symlinked lock"} {
		t.Run(name, func(t *testing.T) {
			project := t.TempDir()
			backup := filepath.Join(project, "backups")
			if name == "backup regular file" {
				testsupport.WriteFile(t, backup, "keep")
			} else {
				target := filepath.Join(t.TempDir(), "target")
				link := backup
				if name == "symlinked lock" {
					testsupport.Dir(t, project, "backups")
					link = filepath.Join(backup, ".runner-lock")
				}
				if err := os.Symlink(target, link); err != nil {
					t.Fatal(err)
				}
				defer testsupport.RequireMissing(t, target)
			}
			ws, err := LockWorkspace(project, "backups")
			if err == nil {
				ws.Close()
				t.Fatal("workspace accepted an unexpected filesystem entry")
			}
		})
	}
}

func TestMirrorSourceRequiresRepositoryDirectoryAndRegularIdentity(t *testing.T) {
	workspace, err := LockWorkspace(t.TempDir(), "backups")
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	_, err = workspace.MirrorSource(nil)
	testsupport.RequireError(t, err, "requires a local repository directory")
	testsupport.Dir(t, workspace.dir, repositoryDirectory)
	identity := filepath.Join(workspace.dir, identityFilename)
	target := filepath.Join(t.TempDir(), identityFilename)
	testsupport.WriteFile(t, target, "{}")
	if err := os.Symlink(target, identity); err != nil {
		t.Fatal(err)
	}
	_, err = workspace.MirrorSource(nil)
	testsupport.RequireError(t, err, "requires a regular")
}

func TestLoadIdentityRejectsInvalidMetadata(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"malformed JSON", "{", "invalid safeguard.json"},
		{"invalid identity", `{"identity":"invalid"}`, "invalid safeguard.json"},
		{"wrong namespace", `{"identity":"team:source","namespace":"team"}`, "does not match safeguard.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backup := t.TempDir()
			path := filepath.Join(backup, identityFilename)
			testsupport.WriteFile(t, path, tc.raw)
			_, err := LoadIdentity(backup, "project", "other", nil, false)
			testsupport.RequireError(t, err, tc.want)
			raw, err := os.ReadFile(path)
			if err != nil || string(raw) != tc.raw {
				t.Fatalf("metadata changed: %q, %v", raw, err)
			}
		})
	}
}
