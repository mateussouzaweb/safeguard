package host

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
)

func TestRunCommandArtifact(t *testing.T) {
	root := t.TempDir()
	input, output := filepath.Join(root, "in"), filepath.Join(root, "out")
	testsupport.WriteFile(t, input, "payload")
	if err := RunCommand(exec.Command("sh", "-c", "cat"), input, output); err != nil {
		t.Fatal(err)
	}
	if err := RunCommand(exec.Command("sh", "-c", "printf replaced"), "", output); !os.IsExist(err) {
		t.Fatalf("existing output: %v", err)
	}
	if data, err := os.ReadFile(output); err != nil || string(data) != "payload" {
		t.Fatalf("output: %q (%v)", data, err)
	}
	testsupport.RequireError(t, RunCommand(exec.Command("sh", "-c", ":"), "", filepath.Join(root, "empty")), "empty artifact")
}

func TestCopyPathPreservesExistingData(t *testing.T) {
	root := t.TempDir()
	source, target := testsupport.Dir(t, root, "source"), testsupport.Dir(t, root, "target")
	nested := testsupport.Dir(t, source, "nested")
	testsupport.WriteFile(t, filepath.Join(nested, "file"), "backup")
	if err := CopyPath(source, target); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(target, "nested", "file")
	testsupport.WriteFile(t, file, "local data")
	testsupport.RequireError(t, CopyPath(source, target), "must be empty")
	if data, err := os.ReadFile(file); err != nil || string(data) != "local data" {
		t.Fatalf("existing data changed: %q (%v)", data, err)
	}
	testsupport.RequireError(t, CopyPath(source, filepath.Join(source, "copy")), "inside the source")
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(source, alias); err != nil {
		t.Fatal(err)
	}
	testsupport.RequireError(t, CopyPath(alias, filepath.Join(root, "copy")), "must be a regular file or directory")
}

func TestCheckArchiveValidatesGzipTrailer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "artifact.tar.gz")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "file", Mode: 0o600, Size: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("safe")); err != nil {
		t.Fatal(err)
	}
	for _, closer := range []interface{ Close() error }{tw, gz, file} {
		if err := closer.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := CheckArchive(path, false, true); err != nil {
		t.Fatal(err)
	}
	testsupport.RequireError(t, CheckArchive(path, true, true), "must be empty")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-8] ^= 1
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	testsupport.RequireError(t, CheckArchive(path, false, true), "checksum")
}

func TestHostFilesystemFailures(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	missing := filepath.Join(root, "missing")
	testsupport.WriteFile(t, source, "data")
	for _, tc := range []struct {
		name string
		run  func() error
		want string
	}{
		{"command fails", func() error { return Run(root, []string{"sh", "-c", "exit 7"}, "", "") }, "host command"},
		{"missing input", func() error { return RunCommand(exec.Command("sh", "-c", "exit 7"), missing, "") }, "no such file"},
		{"missing copy source", func() error { return CopyFile(missing, source, false) }, "no such file"},
		{"directory as file source", func() error { return CopyFile(root, missing, false) }, "must be a regular file"},
		{"file as directory destination", func() error { return CopyPath(t.TempDir(), source) }, "not a directory"},
		{"capture inside source", func() error { return TransferCompressed(root, root, filepath.Join(root, "output"), "capture") }, "inside its source"},
		{"archive missing", func() error { return CheckArchive(missing, false, true) }, "no such file"},
		{"restore invalid gzip", func() error { return TransferCompressed(root, missing, source, "restore") }, "EOF"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testsupport.RequireError(t, tc.run(), tc.want)
		})
	}
}
