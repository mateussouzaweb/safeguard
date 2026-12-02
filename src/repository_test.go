package safeguard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepositoryRetention(t *testing.T) {
	root := t.TempDir()
	bin := testDir(t, root, "bin")
	log := filepath.Join(root, "commands")
	installCommand(t, bin, "restic", "retention")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("RESTIC_TEST_LOG", log)
	repo := repository{filepath.Join(root, "repository"), filepath.Join(root, "password"), "fixture:plane"}
	if err := repo.initialize(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RESTIC_TEST_FAIL", "yes")
	mustFailWith(t, repo.capture(root), "restic check failed")
	readLog := func() string {
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if strings.Contains(readLog(), "--keep-last") {
		t.Fatal("retention ran after a failed check")
	}
	t.Setenv("RESTIC_TEST_FAIL", "no")
	if err := repo.capture(root); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readLog(), "--keep-last 3 --prune") {
		t.Fatal("retention did not run")
	}
	mustFailWith(t, repo.restore("latest", root), "snapshot does not belong")
}
