package testsupport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func WriteFile(t *testing.T, filename, data string) {
	t.Helper()
	if err := os.WriteFile(filename, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func Dir(t *testing.T, parent, name string) string {
	t.Helper()
	dir := filepath.Join(parent, name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func RequireError(t *testing.T, err error, message string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), message) {
		t.Fatalf("wanted %q, got %v", message, err)
	}
}

func RequireMissing(t *testing.T, filename string) {
	t.Helper()
	if _, err := os.Stat(filename); !os.IsNotExist(err) {
		t.Fatalf("%s exists or could not be inspected: %v", filename, err)
	}
}
