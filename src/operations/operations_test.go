package operations

import (
	"archive/tar"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
	"github.com/mateussouzaweb/safeguard/src/operations/host"
)

func TestProjectFileSteps(t *testing.T) {
	root := t.TempDir()
	source, artifacts, target := testsupport.Dir(t, root, "source"), testsupport.Dir(t, root, "artifacts"), testsupport.Dir(t, root, "target")
	testsupport.WriteFile(t, filepath.Join(source, "config"), "test")
	capture := Step{Action: "copy", Path: "config", Artifact: "config", Direction: "capture"}
	restore := Step{Action: "copy", Path: "config", Artifact: "config", Direction: "restore"}
	if err := executeStep(capture, source, artifacts, "capture"); err != nil {
		t.Fatal(err)
	}
	if err := executeStep(restore, target, artifacts, "restore"); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(target, "config")); err != nil || string(raw) != "test" {
		t.Fatalf("restored %q: %v", raw, err)
	}
	if err := executeStep(restore, target, artifacts, "restore"); !os.IsExist(err) {
		t.Fatalf("unexpected overwrite result: %v", err)
	}
	if err := os.Symlink(filepath.Join(source, "config"), filepath.Join(source, "link")); err != nil {
		t.Fatal(err)
	}
	capture.Path, capture.Artifact = "link", "link"
	testsupport.RequireError(t, executeStep(capture, source, artifacts, "capture"), "symbolic links")
}

func writeArchive(t *testing.T, filename string, entries ...tar.Header) {
	t.Helper()
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	writer := tar.NewWriter(file)
	for _, entry := range entries {
		if err := writer.WriteHeader(&entry); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(strings.Repeat("x", int(entry.Size)))); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestComposeSteps(t *testing.T) {
	root := t.TempDir()
	bin := testsupport.Dir(t, root, "bin")
	project := testsupport.Dir(t, root, "project")
	artifacts := testsupport.Dir(t, root, "artifacts")
	log := filepath.Join(root, "docker.log")
	volume, empty := filepath.Join(root, "volume.tar"), filepath.Join(root, "empty.tar")
	writeArchive(t, volume, tar.Header{Name: "data/", Mode: 0o700, Typeflag: tar.TypeDir}, tar.Header{Name: "data/item", Mode: 0o600, Size: 4})
	writeArchive(t, empty, tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o700})
	testsupport.InstallCommand(t, bin, "docker", "operations")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_LOG", log)
	t.Setenv("TEST_VOLUME", volume)
	t.Setenv("TEST_EMPTY", empty)
	t.Setenv("TEST_MODE", "capture")
	archive := Step{Context: "compose", Action: "copy", Service: "app", Path: "/data", Artifact: "data", Direction: "capture"}
	dump := Step{Context: "compose", Action: "exec", Service: "app", Command: []string{"dump"}, CommandOutput: "dump"}
	compressed := archive
	compressed.Action, compressed.Artifact = "compress", "data.tar.gz"
	if err := ExecuteSteps([]Step{archive, compressed, dump}, project, artifacts, "capture", io.Discard); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(artifacts, "dump")); err != nil || string(raw) != "dump" {
		t.Fatalf("dump %q: %v", raw, err)
	}
	archive.Direction = "restore"
	compressed.Direction = "restore"
	steps := []Step{archive, compressed, {Context: "compose", Action: "exec", Service: "app", Command: []string{"restore"}, CommandInput: "dump"}}
	if err := ValidateRestoreArtifacts(steps, artifacts); err != nil {
		t.Fatal(err)
	}
	testsupport.RequireError(t, ExecuteSteps(steps, project, artifacts, "restore", io.Discard), "volume must be empty")
	t.Setenv("TEST_MODE", "restore")
	if err := ExecuteSteps(steps, project, artifacts, "restore", io.Discard); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(log)
	if err != nil || !strings.HasSuffix(string(raw), "compose cp - app:/data\ncompose exec -T app restore\n") {
		t.Fatalf("restore commands %q: %v", raw, err)
	}
	t.Setenv("TEST_FAIL", "yes")
	testsupport.RequireError(t, executeStep(dump, project, testsupport.Dir(t, root, "failed"), "capture"), "Docker Compose exec failed")
	testsupport.RequireError(t, ExecuteSteps(steps, project, artifacts, "restore", io.Discard), "Docker Compose cp failed")
}

func TestComposeFileTransfers(t *testing.T) {
	root := t.TempDir()
	bin := testsupport.Dir(t, root, "bin")
	artifacts := testsupport.Dir(t, root, "artifacts")
	file := filepath.Join(root, "report.tar")
	writeArchive(t, file, tar.Header{Name: "report", Mode: 0o600, Size: 4})
	testsupport.InstallCommand(t, bin, "docker", "operations")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_LOG", filepath.Join(root, "commands"))
	t.Setenv("TEST_FILE", file)
	for _, action := range []string{"copy", "compress"} {
		capture := Step{Context: "compose", Action: action, Service: "app", Path: "/report", Artifact: action, Direction: "capture"}
		if err := executeStep(capture, root, artifacts, "capture"); err != nil {
			t.Fatalf("%s capture: %v", action, err)
		}
		restore := capture
		restore.Direction, restore.Path = "restore", "/renamed"
		if err := executeStep(restore, root, artifacts, "restore"); err != nil {
			t.Fatalf("%s restore: %v", action, err)
		}
	}
}

func TestArchiveRejectsUnsafeEntries(t *testing.T) {
	for _, entry := range []tar.Header{
		{Name: "../outside", Typeflag: tar.TypeReg},
		{Name: "/outside", Typeflag: tar.TypeReg},
		{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "outside"},
	} {
		file := filepath.Join(t.TempDir(), "archive.tar")
		writeArchive(t, file, entry)
		testsupport.RequireError(t, host.CheckArchive(file, false, false), "unsafe or invalid")
	}
}

func TestHostSteps(t *testing.T) {
	root := t.TempDir()
	source := testsupport.Dir(t, root, "source")
	target := testsupport.Dir(t, root, "target")
	artifacts := testsupport.Dir(t, root, "artifacts")
	data := testsupport.Dir(t, source, "data")
	testsupport.WriteFile(t, filepath.Join(data, "item"), "directory data")

	capture := []Step{
		{Action: "exec", Command: []string{"cat", "data/item"}, CommandOutput: "stream"},
		{Action: "copy", Path: "data", Artifact: "tree", Direction: "capture"},
		{Action: "copy", Path: "data/item", Artifact: "item", Direction: "capture"},
		{Action: "compress", Path: "data", Artifact: "tree.tar.gz", Direction: "capture"},
		{Action: "compress", Path: "data/item", Artifact: "item.tar.gz", Direction: "capture"},
	}
	restore := []Step{
		{Action: "exec", Command: []string{"sh", "-c", "cat > streamed"}, CommandInput: "stream"},
		{Action: "copy", Path: "data", Artifact: "tree", Direction: "restore"},
		{Action: "copy", Path: "copied", Artifact: "item", Direction: "restore"},
		{Action: "compress", Path: "unpacked", Artifact: "tree.tar.gz", Direction: "restore"},
		{Action: "compress", Path: "decompressed", Artifact: "item.tar.gz", Direction: "restore"},
		{Action: "exec", Command: []string{"touch", "finished"}},
	}
	if err := ExecuteSteps(capture, source, artifacts, "capture", io.Discard); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(artifacts, "tree", "item")); err != nil || string(raw) != "directory data" {
		t.Fatalf("copy did not preserve an uncompressed directory: %q, %v", raw, err)
	}
	if err := ValidateRestoreArtifacts(restore, artifacts); err != nil {
		t.Fatal(err)
	}
	if err := ExecuteSteps(restore, target, artifacts, "restore", io.Discard); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{
		"streamed": "directory data", "data/item": "directory data",
		"copied": "directory data", "unpacked/item": "directory data",
		"decompressed": "directory data", "finished": "",
	} {
		raw, err := os.ReadFile(filepath.Join(target, file))
		if err != nil || string(raw) != want {
			t.Errorf("%s = %q, %v", file, raw, err)
		}
	}
	testsupport.RequireError(t, executeStep(restore[1], target, artifacts, "restore"), "directory must be empty")
}

func TestServiceActions(t *testing.T) {
	project := t.TempDir()
	bin := testsupport.Dir(t, project, "bin")
	testsupport.InstallCommand(t, bin, "docker", "operations")
	systemctl := filepath.Join(bin, "systemctl")
	testsupport.WriteFile(t, systemctl, "#!/bin/sh\nprintf 'systemctl %s %s %s\\n' \"$1\" \"$2\" \"$3\" >> \"$TEST_LOG\"\n")
	if err := os.Chmod(systemctl, 0o700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(project, "commands")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_LOG", log)

	for _, mode := range []string{"capture", "restore"} {
		steps := []Step{
			{Context: "systemd", Action: "stop", Service: "app"},
			{Context: "systemd", Action: "start", Service: "app"},
			{Context: "compose", Action: "stop", Service: "app"},
			{Context: "compose", Action: "start", Service: "app"},
			{Action: "exec", Command: []string{"touch", mode + "-ran"}},
			{Context: "compose", Action: "run", Service: "app", Command: []string{"true"}},
		}
		if err := ExecuteSteps(steps, project, project, mode, io.Discard); err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		if _, err := os.Stat(filepath.Join(project, mode+"-ran")); err != nil {
			t.Fatalf("host run during %s: %v", mode, err)
		}
	}
	want := strings.Repeat("systemctl stop -- app\nsystemctl start -- app\ncompose stop app\ncompose start app\ncompose run --rm --no-deps app true\n", 2)
	if raw, err := os.ReadFile(log); err != nil || string(raw) != want {
		t.Fatalf("service commands = %q, %v", raw, err)
	}
}

func TestMain(m *testing.M) { testsupport.RunCommands(m) }
