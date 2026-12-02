package safeguard

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func writeTestFile(t *testing.T, filename, data string) {
	t.Helper()
	if err := os.WriteFile(filename, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func testDir(t *testing.T, parent, name string) string {
	t.Helper()
	dir := filepath.Join(parent, name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

type runnerFixture struct{ project, destination, id, host, bin, log string }

func newRunnerFixture(t *testing.T) runnerFixture {
	t.Helper()
	root := t.TempDir()
	f := runnerFixture{
		project: testDir(t, root, "plane"), destination: testDir(t, root, "destination"),
		bin: testDir(t, root, "bin"), id: strings.Repeat("a", 64),
		host: filepath.Join(root, "host"), log: filepath.Join(root, "commands"),
	}
	writeTestFile(t, f.host, strings.Repeat("a", 32))
	t.Setenv("PATH", f.bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("BACKUP_NAMESPACE", "fixture")
	t.Setenv("BACKUP_PASSWORD_FILE", filepath.Join(root, "password"))
	t.Setenv("BACKUP_HOST_ID_FILE", f.host)
	t.Setenv("TEST_SNAPSHOT", testDir(t, root, "snapshot"))
	t.Setenv("TEST_SNAPSHOT_ID", f.id)
	t.Setenv("TEST_LOG", f.log)
	t.Setenv("TEST_DAEMON", "source")
	installCommand(t, f.bin, "restic", "runner")
	return f
}

func (f runnerFixture) definitions(t *testing.T, capture, restore string) {
	t.Helper()
	header := "version: 1\nlimitations: []\nsteps:\n  - "
	writeTestFile(t, filepath.Join(f.project, "backup.yml"), header+capture+"\n")
	writeTestFile(t, filepath.Join(f.project, "recovery.yml"), header+restore+"\n")
}

func (f runnerFixture) run(output *bytes.Buffer, action string, args ...string) error {
	return Run(append([]string{action, f.project}, args...), output)
}

func mustFailWith(t *testing.T, err error, message string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), message) {
		t.Fatalf("wanted %q, got %v", message, err)
	}
}

func mustNotExist(t *testing.T, filename string) {
	t.Helper()
	if _, err := os.Stat(filename); !os.IsNotExist(err) {
		t.Fatalf("%s exists or could not be inspected: %v", filename, err)
	}
}

func TestRunnerProjectFile(t *testing.T) {
	f := newRunnerFixture(t)
	f.definitions(t, "{type: project-file, path: source.txt, artifact: data, direction: capture}",
		"{type: project-file, path: recovered.txt, artifact: data, direction: restore}")
	writeTestFile(t, filepath.Join(f.project, "source.txt"), "service data")
	installCommand(t, f.bin, "docker", "identity")
	var output bytes.Buffer
	if err := f.run(&output, "create"); err != nil {
		t.Fatal(err)
	}
	if err := f.run(&output, "list"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), f.id) {
		t.Fatalf("missing snapshot ID in %q", output.String())
	}
	recovered := filepath.Join(f.destination, "recovered.txt")
	t.Setenv("TEST_DAEMON", "recovery")
	mustFailWith(t, f.run(&output, "restore", f.id, f.destination), "identity or recovery destination")
	mustNotExist(t, recovered)
	writeTestFile(t, f.host, strings.Repeat("b", 32))
	t.Setenv("TEST_DAEMON", "source")
	mustFailWith(t, f.run(&output, "restore", f.id, f.destination), "identity or recovery destination")
	mustNotExist(t, recovered)
	t.Setenv("TEST_DAEMON", "recovery")
	if err := f.run(&output, "restore", f.id, f.destination); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(recovered); err != nil || string(raw) != "service data" {
		t.Fatalf("restored %q: %v", raw, err)
	}
}

func TestRunnerRecoveryValidation(t *testing.T) {
	f := newRunnerFixture(t)
	f.definitions(t, "{type: compose-exec, service: db, command: [dump], output: dump}",
		"{type: compose-exec, service: db, command: [restore], input: dump}")
	installCommand(t, f.bin, "docker", "recovery")
	var output bytes.Buffer
	if err := f.run(&output, "create"); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, f.host, strings.Repeat("b", 32))
	t.Setenv("TEST_DAEMON", "recovery")
	for _, scenario := range []struct{ flag, errorText string }{
		{"TEST_SHARED", "volume is shared with another project"},
		{"TEST_STALE_MOUNT", "volume differs from its configuration"},
		{"TEST_CHANGED_IMAGE", "configured recovery images are incompatible"},
		{"TEST_CONTAINER_NETWORK", "container networking differs"},
		{"TEST_PUBLISHED_PORT", "must not publish ports"},
		{"TEST_EXTERNAL_NETWORK", "requires isolated internal networks"},
		{"TEST_SHARED_NETWORK", "network is not isolated"},
	} {
		t.Run(scenario.flag, func(t *testing.T) {
			t.Setenv(scenario.flag, "yes")
			mustFailWith(t, f.run(&output, "restore", f.id, f.destination), scenario.errorText)
			mustNotExist(t, f.log)
		})
	}
	if err := f.run(&output, "restore", f.id, f.destination); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(f.log); err != nil || string(raw) != "restored\n" {
		t.Fatalf("restore log %q: %v", raw, err)
	}
}

func TestRunnerLock(t *testing.T) {
	f := newRunnerFixture(t)
	backup := testDir(t, f.project, "backup")
	lock, err := os.Create(filepath.Join(backup, ".runner-lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	// An inherited marker from the previous CLI must not bypass the lock.
	t.Setenv("BACKUP_LOCK_HELD", "1")
	var output bytes.Buffer
	mustFailWith(t, f.run(&output, "list"), "already running")
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err := f.run(&output, "list"); err != nil {
		t.Fatal(err)
	}
}
