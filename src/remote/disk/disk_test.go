package disk

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
	"github.com/mateussouzaweb/safeguard/src/repository"
)

func TestUploadRejectsOverlappingDirectory(t *testing.T) {
	root := t.TempDir()
	local := testsupport.Dir(t, root, "local")
	nested := testsupport.Dir(t, local, "mirror")
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(nested, alias); err != nil {
		t.Fatal(err)
	}
	mirror := repository.Mirror{Root: local}
	for _, path := range []string{root, local, nested, alias} {
		remote := diskRemote{path: path}
		testsupport.RequireError(t, remote.Upload(mirror, io.Discard), "overlaps the local backup directory")
	}
}

func TestDiskMirrorsAndDownloadsFiles(t *testing.T) {
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync is required")
	}
	root := t.TempDir()
	source := testsupport.Dir(t, root, "source")
	mirrorDir := testsupport.Dir(t, root, "mirror with spaces")
	downloaded := testsupport.Dir(t, root, "downloaded")
	sourceRepo := testsupport.Dir(t, source, "repository")
	mirrorRepo := testsupport.Dir(t, mirrorDir, "repository")
	testsupport.WriteFile(t, filepath.Join(sourceRepo, "data"), "current snapshot")
	testsupport.WriteFile(t, filepath.Join(sourceRepo, "lock.roster"), "stale lock")
	testsupport.WriteFile(t, filepath.Join(source, "safeguard.json"), "identity")
	testsupport.WriteFile(t, filepath.Join(source, "safeguard.lock"), "local lock")
	testsupport.WriteFile(t, filepath.Join(mirrorRepo, "obsolete"), "delete")
	testsupport.WriteFile(t, filepath.Join(mirrorDir, "unrelated"), "keep")

	selection := repository.Mirror{
		Root: source, Files: []string{"safeguard.json"}, Directories: []string{"repository"},
		ExcludedFiles: []string{"repository/lock.roster"},
	}
	remote := diskRemote{path: mirrorDir}
	if err := remote.Upload(selection, io.Discard); err != nil {
		t.Fatal(err)
	}
	testsupport.RequireMissing(t, filepath.Join(mirrorRepo, "obsolete"))
	testsupport.RequireMissing(t, filepath.Join(mirrorRepo, "lock.roster"))
	testsupport.RequireMissing(t, filepath.Join(mirrorDir, "safeguard.lock"))
	if data, err := os.ReadFile(filepath.Join(mirrorDir, "unrelated")); err != nil || string(data) != "keep" {
		t.Fatalf("unrelated file changed: %q (%v)", data, err)
	}

	testsupport.WriteFile(t, filepath.Join(mirrorRepo, "lock.roster"), "stale remote lock")
	selection.Root = downloaded
	if err := remote.Download(selection, io.Discard); err != nil {
		t.Fatal(err)
	}
	testsupport.RequireMissing(t, filepath.Join(downloaded, "repository", "lock.roster"))
	testsupport.RequireMissing(t, filepath.Join(downloaded, "unrelated"))
	for path, want := range map[string]string{"repository/data": "current snapshot", "safeguard.json": "identity"} {
		if data, err := os.ReadFile(filepath.Join(downloaded, path)); err != nil || string(data) != want {
			t.Fatalf("downloaded %s: %q (%v)", path, data, err)
		}
	}
}

func TestDiskTransferFailsBeforeUsingAnInvalidPath(t *testing.T) {
	root := t.TempDir()
	local := testsupport.Dir(t, root, "local")
	remoteDir := testsupport.Dir(t, root, "remote")
	file := filepath.Join(root, "file")
	testsupport.WriteFile(t, file, "keep")
	for _, tc := range []struct{ name, remote, local, want string }{
		{"missing remote", filepath.Join(root, "missing"), local, "resolve disk remote path"},
		{"remote is a file", file, local, "requires an existing dedicated backup directory"},
		{"remote is root", "/", local, "requires an existing dedicated backup directory"},
		{"missing local backup", remoteDir, filepath.Join(root, "missing"), "resolve local backup path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PATH", t.TempDir())
			remote := diskRemote{path: tc.remote}
			mirror := repository.Mirror{Root: tc.local}
			testsupport.RequireError(t, remote.Upload(mirror, io.Discard), tc.want)
			testsupport.RequireError(t, remote.Download(mirror, io.Discard), tc.want)
		})
	}
}

func TestDiskTransferReportsRsyncFailure(t *testing.T) {
	root := t.TempDir()
	local := testsupport.Dir(t, root, "local")
	remoteDir := testsupport.Dir(t, root, "remote")
	bin := testsupport.Dir(t, root, "bin")
	if err := os.WriteFile(filepath.Join(bin, "rsync"), []byte("#!/bin/sh\nexit 7\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	err := (diskRemote{path: remoteDir}).Upload(repository.Mirror{
		Root: local, ExcludedDirectories: []string{"repository/locks"},
	}, io.Discard)
	testsupport.RequireError(t, err, "disk remote rsync failed")
	testsupport.RequireError(t, err, "exit status 7")
}
