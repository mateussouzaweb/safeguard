package remote

import (
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
	"github.com/mateussouzaweb/safeguard/src/repository"
	"go.yaml.in/yaml/v3"
)

type transferRemote struct {
	upload func(repository.Mirror) error
}

func (r *transferRemote) Upload(m repository.Mirror, _ io.Writer) error { return r.upload(m) }
func (r *transferRemote) Download(repository.Mirror, io.Writer) error   { panic("unexpected download") }

type mirrorRepository struct{ repository.Repository }

func (mirrorRepository) TransientPaths() ([]string, []string) {
	return []string{"lock"}, []string{"cache"}
}

func TestSelectRemote(t *testing.T) {
	first, second := new(transferRemote), new(transferRemote)
	entries := []Entry{{ID: "first", Remote: first}, {ID: "second", Remote: second}}
	for _, tc := range []struct {
		entries   []Entry
		id        string
		want      Remote
		wantError string
	}{
		{entries[:1], "", first, ""}, {entries, "second", second, ""},
		{entries, "", nil, "first, second"}, {entries, "missing", nil, "unknown remote"},
	} {
		got, err := Select(tc.entries, tc.id)
		if tc.wantError != "" {
			testsupport.RequireError(t, err, tc.wantError)
		} else if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Fatalf("selected incorrect remote for %q", tc.id)
		}
	}
}

func TestSyncAttemptsEveryRemoteAndReportsFailures(t *testing.T) {
	project := t.TempDir()
	workspace, err := repository.LockWorkspace(project, "backups")
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	root := filepath.Join(project, "backups")
	testsupport.Dir(t, root, "repository")
	testsupport.WriteFile(t, filepath.Join(root, "safeguard.json"), "{}")
	want := repository.Mirror{Root: root, Files: []string{"safeguard.json"}, Directories: []string{"repository"}, ExcludedFiles: []string{"repository/lock"}, ExcludedDirectories: []string{"repository/cache"}}
	failure1, failure2 := errors.New("first failure"), errors.New("last failure")
	var calls []string
	makeRemote := func(id string, failure error) Entry {
		return Entry{ID: id, Remote: &transferRemote{upload: func(m repository.Mirror) error {
			calls = append(calls, id)
			if !reflect.DeepEqual(m, want) {
				t.Errorf("remote %s received mirror %+v, want %+v", id, m, want)
			}
			return failure
		}}}
	}
	var log bytes.Buffer
	err = Sync([]Entry{makeRemote("first", failure1), makeRemote("second", nil), makeRemote("third", failure2)}, workspace, mirrorRepository{}, &log)
	if !errors.Is(err, failure1) || !errors.Is(err, failure2) {
		t.Fatalf("sync error: %v", err)
	}
	testsupport.RequireError(t, err, `remote "first"`)
	testsupport.RequireError(t, err, `remote "third"`)
	if !reflect.DeepEqual(calls, []string{"first", "second", "third"}) {
		t.Fatalf("upload calls: %v", calls)
	}
}

type syncRepository struct {
	mirrorRepository
	snapshots              []repository.SnapshotEntry
	snapshotErr, verifyErr error
}

func (r syncRepository) Initialized() (bool, error) { return true, nil }
func (r syncRepository) Snapshots() ([]repository.SnapshotEntry, error) {
	return r.snapshots, r.snapshotErr
}
func (r syncRepository) Verify() error { return r.verifyErr }

func TestSyncExistingRejectsInvalidLocalRepository(t *testing.T) {
	failure := errors.New("provider failure")
	for _, tc := range []struct {
		name, want string
		repo       repository.Repository
		metadata   bool
	}{
		{"missing metadata", "requires safeguard.json", syncRepository{}, false},
		{"inventory failed", "provider failure", syncRepository{snapshotErr: failure}, true},
		{"no completed snapshots", "requires at least one completed local snapshot", syncRepository{}, true},
		{"verification failed", "provider failure", syncRepository{snapshots: []repository.SnapshotEntry{{ID: "complete"}}, verifyErr: failure}, true},
		{"missing local repository directory", "requires a local repository directory", syncRepository{snapshots: []repository.SnapshotEntry{{ID: "complete"}}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project := t.TempDir()
			workspace, err := repository.LockWorkspace(project, "backups")
			if err != nil {
				t.Fatal(err)
			}
			defer workspace.Close()
			if tc.metadata {
				testsupport.WriteFile(t, filepath.Join(project, "backups", "safeguard.json"), `{"identity":"team:source","namespace":"team"}`)
			}
			var doc yaml.Node
			if err := yaml.Unmarshal([]byte("type: restic\nnamespace: team\nretention: all\npath: backups\npassword: fixture"), &doc); err != nil {
				t.Fatal(err)
			}
			cfg, err := repository.ParseConfig(doc.Content[0], map[string]repository.Factory{"restic": func(string, string, string) repository.Repository { return tc.repo }})
			if err != nil {
				t.Fatal(err)
			}
			remotes := []Entry{{ID: "unused", Remote: &transferRemote{upload: func(repository.Mirror) error {
				t.Fatal("invalid local repository was uploaded")
				return nil
			}}}}
			testsupport.RequireError(t, SyncExisting(remotes, workspace, cfg, nil, io.Discard, io.Discard), tc.want)
		})
	}
}

func TestTransferWithoutRemotes(t *testing.T) {
	testsupport.RequireError(t, SyncExisting(nil, nil, repository.Config{}, nil, io.Discard, io.Discard), "at least one remote is required for sync")
	testsupport.RequireError(t, Download(nil, "", nil, repository.Config{}, nil, io.Discard, io.Discard), "at least one remote is required for download")
}
