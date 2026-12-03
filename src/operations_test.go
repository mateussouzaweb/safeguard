package safeguard

import (
	"archive/tar"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectFileSteps(t *testing.T) {
	root := t.TempDir()
	source, artifacts, target := testDir(t, root, "source"), testDir(t, root, "artifacts"), testDir(t, root, "target")
	writeTestFile(t, filepath.Join(source, "config"), "test")
	capture := step{Action: "copy", Path: "config", Artifact: "config", Direction: "capture"}
	restore := step{Action: "copy", Path: "config", Artifact: "config", Direction: "restore"}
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
	mustFailWith(t, executeStep(capture, source, artifacts, "capture"), "symbolic links")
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
	bin := testDir(t, root, "bin")
	project := testDir(t, root, "project")
	artifacts := testDir(t, root, "artifacts")
	log := filepath.Join(root, "docker.log")
	volume, empty := filepath.Join(root, "volume.tar"), filepath.Join(root, "empty.tar")
	writeArchive(t, volume, tar.Header{Name: "data/", Mode: 0o700, Typeflag: tar.TypeDir}, tar.Header{Name: "data/item", Mode: 0o600, Size: 4})
	writeArchive(t, empty, tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o700})
	installCommand(t, bin, "docker", "operations")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_LOG", log)
	t.Setenv("TEST_VOLUME", volume)
	t.Setenv("TEST_EMPTY", empty)
	t.Setenv("TEST_MODE", "capture")
	archive := step{Context: "compose", Action: "copy", Service: "app", Path: "/data", Artifact: "data", Direction: "capture"}
	dump := step{Context: "compose", Action: "exec", Service: "app", Command: []string{"dump"}, CommandOutput: "dump"}
	compressed := archive
	compressed.Action, compressed.Artifact = "compress", "data.tar.gz"
	if err := executeSteps([]step{archive, compressed, dump}, project, artifacts, "capture", io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(artifacts, "dump")); err != nil || string(raw) != "dump" {
		t.Fatalf("dump %q: %v", raw, err)
	}
	archive.Direction = "restore"
	compressed.Direction = "restore"
	steps := []step{archive, compressed, {Context: "compose", Action: "exec", Service: "app", Command: []string{"restore"}, CommandInput: "dump"}}
	if err := validateRestoreArtifacts(steps, artifacts); err != nil {
		t.Fatal(err)
	}
	mustFailWith(t, executeSteps(steps, project, artifacts, "restore", io.Discard, nil), "volume must be empty")
	t.Setenv("TEST_MODE", "restore")
	if err := executeSteps(steps, project, artifacts, "restore", io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(log)
	if err != nil || !strings.HasSuffix(string(raw), "compose cp - app:/data\ncompose exec -T app restore\n") {
		t.Fatalf("restore commands %q: %v", raw, err)
	}
	t.Setenv("TEST_FAIL", "yes")
	mustFailWith(t, executeStep(dump, project, testDir(t, root, "failed"), "capture"), "Docker Compose exec failed")
	mustFailWith(t, executeSteps(steps, project, artifacts, "restore", io.Discard, nil), "Docker Compose cp failed")
}

func TestComposeFileTransfers(t *testing.T) {
	root := t.TempDir()
	bin := testDir(t, root, "bin")
	artifacts := testDir(t, root, "artifacts")
	file := filepath.Join(root, "report.tar")
	writeArchive(t, file, tar.Header{Name: "report", Mode: 0o600, Size: 4})
	installCommand(t, bin, "docker", "operations")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_LOG", filepath.Join(root, "commands"))
	t.Setenv("TEST_FILE", file)
	for _, action := range []string{"copy", "compress"} {
		capture := step{Context: "compose", Action: action, Service: "app", Path: "/report", Artifact: action, Direction: "capture"}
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
		mustFailWith(t, checkArchive(file, false, false), "unsafe or invalid")
	}
}

func TestHostSteps(t *testing.T) {
	root := t.TempDir()
	source := testDir(t, root, "source")
	target := testDir(t, root, "target")
	artifacts := testDir(t, root, "artifacts")
	data := testDir(t, source, "data")
	writeTestFile(t, filepath.Join(data, "item"), "directory data")

	capture := []step{
		{Action: "exec", Command: []string{"cat", "data/item"}, CommandOutput: "stream"},
		{Action: "copy", Path: "data", Artifact: "tree", Direction: "capture"},
		{Action: "copy", Path: "data/item", Artifact: "item", Direction: "capture"},
		{Action: "compress", Path: "data", Artifact: "tree.tar.gz", Direction: "capture"},
		{Action: "compress", Path: "data/item", Artifact: "item.tar.gz", Direction: "capture"},
	}
	restore := []step{
		{Action: "exec", Command: []string{"sh", "-c", "cat > streamed"}, CommandInput: "stream"},
		{Action: "copy", Path: "data", Artifact: "tree", Direction: "restore"},
		{Action: "copy", Path: "copied", Artifact: "item", Direction: "restore"},
		{Action: "compress", Path: "unpacked", Artifact: "tree.tar.gz", Direction: "restore"},
		{Action: "compress", Path: "decompressed", Artifact: "item.tar.gz", Direction: "restore"},
		{Action: "exec", Command: []string{"touch", "finished"}},
	}
	if err := executeSteps(capture, source, artifacts, "capture", io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(artifacts, "tree", "item")); err != nil || string(raw) != "directory data" {
		t.Fatalf("copy did not preserve an uncompressed directory: %q, %v", raw, err)
	}
	if err := validateRestoreArtifacts(restore, artifacts); err != nil {
		t.Fatal(err)
	}
	if err := executeSteps(restore, target, artifacts, "restore", io.Discard, nil); err != nil {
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
	mustFailWith(t, executeStep(restore[1], target, artifacts, "restore"), "directory must be empty")
}

func TestServiceActions(t *testing.T) {
	project := t.TempDir()
	bin := testDir(t, project, "bin")
	installCommand(t, bin, "docker", "operations")
	systemctl := filepath.Join(bin, "systemctl")
	writeTestFile(t, systemctl, "#!/bin/sh\nprintf 'systemctl %s %s %s\\n' \"$1\" \"$2\" \"$3\" >> \"$TEST_LOG\"\n")
	if err := os.Chmod(systemctl, 0o700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(project, "commands")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_LOG", log)

	for _, mode := range []string{"capture", "restore"} {
		steps := []step{
			{Context: "systemd", Action: "stop", Service: "app"},
			{Context: "systemd", Action: "start", Service: "app"},
			{Context: "compose", Action: "stop", Service: "app"},
			{Context: "compose", Action: "start", Service: "app"},
			{Action: "exec", Command: []string{"touch", mode + "-ran"}},
			{Context: "compose", Action: "run", Service: "app", Command: []string{"true"}},
		}
		if err := executeSteps(steps, project, project, mode, io.Discard, nil); err != nil {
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
