package safeguard

import (
	"archive/tar"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectFileSteps(t *testing.T) {
	root := t.TempDir()
	source, artifacts, target := testDir(t, root, "source"), testDir(t, root, "artifacts"), testDir(t, root, "target")
	writeTestFile(t, filepath.Join(source, "config"), "test")
	capture := step{Type: "project-file", Path: "config", Artifact: "config", Direction: "capture"}
	restore := step{Type: "project-file", Path: "config", Artifact: "config", Direction: "restore"}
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
	writeArchive(t, volume, tar.Header{Name: "data", Mode: 0o600, Size: 4})
	writeArchive(t, empty, tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o700})
	installCommand(t, bin, "docker", "operations")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_LOG", log)
	t.Setenv("TEST_VOLUME", volume)
	t.Setenv("TEST_EMPTY", empty)
	t.Setenv("TEST_MODE", "capture")
	archive := step{Type: "compose-copy", Service: "app", ContainerPath: "/data/.", Artifact: "data.tar", Direction: "capture"}
	dump := step{Type: "compose-exec", Service: "app", Command: []string{"dump"}, CommandOutput: "dump"}
	if err := executeSteps([]step{archive, dump}, project, artifacts, "capture"); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(artifacts, "dump")); err != nil || string(raw) != "dump" {
		t.Fatalf("dump %q: %v", raw, err)
	}
	archive.Direction = "restore"
	steps := []step{archive, {Type: "compose-exec", Service: "app", Command: []string{"restore"}, CommandInput: "dump"}}
	if err := validateRestoreArtifacts(steps, artifacts); err != nil {
		t.Fatal(err)
	}
	mustFailWith(t, executeSteps(steps, project, artifacts, "restore"), "volume must be empty")
	t.Setenv("TEST_MODE", "restore")
	if err := executeSteps(steps, project, artifacts, "restore"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(log)
	if err != nil || !strings.HasSuffix(string(raw), "compose cp - app:/data/.\ncompose exec -T app restore\n") {
		t.Fatalf("restore commands %q: %v", raw, err)
	}
	t.Setenv("TEST_FAIL", "yes")
	mustFailWith(t, executeStep(dump, project, testDir(t, root, "failed"), "capture"), "Docker Compose exec failed")
	mustFailWith(t, executeSteps(steps, project, artifacts, "restore"), "Docker Compose cp failed")
}

func TestArchiveRejectsUnsafeEntries(t *testing.T) {
	for _, entry := range []tar.Header{
		{Name: "../outside", Typeflag: tar.TypeReg},
		{Name: "/outside", Typeflag: tar.TypeReg},
		{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "outside"},
	} {
		file := filepath.Join(t.TempDir(), "archive.tar")
		writeArchive(t, file, entry)
		mustFailWith(t, checkArchive(file, false), "unsafe or invalid")
	}
}
