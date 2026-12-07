package testsupport

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFileHelpers(t *testing.T) {
	root := t.TempDir()
	dir := Dir(t, root, "fixture")
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("fixture directory: %v, %v", info, err)
	}
	file := filepath.Join(dir, "payload")
	RequireMissing(t, file)
	WriteFile(t, file, "fixture data")
	if data, err := os.ReadFile(file); err != nil || string(data) != "fixture data" {
		t.Fatalf("fixture content: %q, %v", data, err)
	}
	RequireError(t, errors.New("fixture failed"), "failed")
}
