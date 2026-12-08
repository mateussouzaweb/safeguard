package docker

import (
	"archive/tar"
	"os"
	"path/filepath"
	"testing"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
)

func TestMain(m *testing.M) { testsupport.RunCommands(m) }

func TestTransferFile(t *testing.T) {
	root := t.TempDir()
	bin := testsupport.Dir(t, root, "bin")
	archivePath := filepath.Join(root, "report.tar")
	file, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	archive := tar.NewWriter(file)
	if err := archive.WriteHeader(&tar.Header{Name: "report", Mode: 0o600, Size: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := archive.Write([]byte("xxxx")); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	testsupport.InstallCommand(t, bin, "docker", "operations")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_LOG", filepath.Join(root, "commands"))
	t.Setenv("TEST_FILE", archivePath)

	for _, tc := range []struct {
		name       string
		compressed bool
	}{
		{name: "copy"},
		{name: "compress", compressed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			artifact := filepath.Join(root, tc.name)
			if err := Transfer(root, "app", "/report", artifact, "capture", tc.compressed); err != nil {
				t.Fatal(err)
			}
			if err := Transfer(root, "app", "/renamed", artifact, "restore", tc.compressed); err != nil {
				t.Fatal(err)
			}
		})
	}
}
