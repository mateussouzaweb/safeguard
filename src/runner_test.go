package safeguard

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestReadHostID(t *testing.T) {
	for _, test := range []struct {
		name       string
		mountedErr error
		want       string
		wantErr    error
		paths      []string
	}{
		{"mounted ID", nil, "host", nil, []string{"/run/host-machine-id"}},
		{"missing mount", os.ErrNotExist, "native", nil, []string{"/run/host-machine-id", "/etc/machine-id"}},
		{"unreadable mount", os.ErrPermission, "", os.ErrPermission, []string{"/run/host-machine-id"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var paths []string
			got, err := readHostID(func(path string) ([]byte, error) {
				paths = append(paths, path)
				if path == "/run/host-machine-id" {
					if test.mountedErr != nil {
						return nil, test.mountedErr
					}
					return []byte("host"), nil
				}
				return []byte("native"), nil
			})
			if string(got) != test.want || !errors.Is(err, test.wantErr) || !slices.Equal(paths, test.paths) {
				t.Fatalf("readHostID() = %q, %v, read paths %v", got, err, paths)
			}
		})
	}
}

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
		project: testDir(t, root, "app"), destination: testDir(t, root, "destination"),
		bin: testDir(t, root, "bin"), id: strings.Repeat("a", 64),
		host: filepath.Join(root, "host"), log: filepath.Join(root, "commands"),
	}
	writeTestFile(t, f.host, strings.Repeat("a", 32))
	t.Setenv("PATH", f.bin+string(os.PathListSeparator)+os.Getenv("PATH"))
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
	writeTestFile(t, filepath.Join(f.project, "restore.yml"), header+restore+"\n")
}

func (f runnerFixture) readHostFile(path string) ([]byte, error) {
	if path != "/run/host-machine-id" {
		return nil, os.ErrNotExist
	}
	return os.ReadFile(f.host)
}

func (f runnerFixture) run(output *bytes.Buffer, action string, args ...string) error {
	return runWithInput(append([]string{action, f.project}, args...), strings.NewReader("fixture password\n"), output, f.readHostFile)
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
	var output bytes.Buffer
	mustFailWith(t, f.run(&output, "list"), "already running")
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err := f.run(&output, "list"); err != nil {
		t.Fatal(err)
	}
}

func TestAdoptLegacyRepository(t *testing.T) {
	f := newRunnerFixture(t)
	backup := testDir(t, f.project, "backup")
	repo := testDir(t, backup, "repository")
	writeTestFile(t, filepath.Join(repo, "config"), "")
	t.Setenv("TEST_LEGACY_IDENTITY", "original:app")
	var output bytes.Buffer

	mustFailWith(t, f.run(&output, "list"), "set the original namespace in backup.yml")
	const legacyDefinition = `version: 1
settings:
  namespace: original
limitations: []
steps:
  - {type: project-file, path: data, artifact: data, direction: capture}
`
	filename := filepath.Join(f.project, "backup.yml")
	writeTestFile(t, filename, strings.Replace(legacyDefinition, "namespace: original", "namespace: wrong", 1))
	mustFailWith(t, f.run(&output, "list"), "do not match legacy identity")
	mustNotExist(t, filepath.Join(backup, "safeguard.json"))

	writeTestFile(t, filename, legacyDefinition)

	if err := f.run(&output, "list"); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filename, strings.Replace(legacyDefinition, "settings:\n  namespace: original\n", "", 1))
	output.Reset()
	if err := f.run(&output, "list"); err != nil {
		t.Fatal(err)
	}
	settings, err := loadSettings(backup, "", "", repository{}, false)
	if err != nil || settings.Identity != "original:app" || settings.Retention != retainLastThree {
		t.Fatalf("legacy settings = %+v, %v", settings, err)
	}
}

func TestRunnerBackupSettings(t *testing.T) {
	f := newRunnerFixture(t)
	installCommand(t, f.bin, "docker", "identity")
	noHostFiles := func(path string) ([]byte, error) {
		t.Fatalf("read %s with a configured host", path)
		return nil, os.ErrNotExist
	}
	t.Setenv("TEST_EXPECT_PASSWORD", "fixture secret")
	log := filepath.Join(filepath.Dir(f.project), "restic.log")
	t.Setenv("TEST_RESTIC_COMMANDS", log)
	writeTestFile(t, filepath.Join(f.project, "data"), "fixture")
	writeTestFile(t, filepath.Join(f.project, "backup.yml"), `version: 1
settings:
  namespace: example
  host: Backup-Host
  password: "fixture secret"
  retention: daily-weekly
limitations: []
steps:
  - {type: project-file, path: data, artifact: data, direction: capture}
`)
	writeTestFile(t, filepath.Join(f.project, "restore.yml"), `version: 1
limitations: []
steps:
  - {type: project-file, path: data, artifact: data, direction: restore}
`)
	var output bytes.Buffer
	if err := runWithInput([]string{"create", f.project}, strings.NewReader(""), &output, noHostFiles); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(log)
	if err != nil || !strings.Contains(string(raw), "--tag example:app,complete --group-by  --keep-daily 7 --keep-weekly 4 --prune") {
		t.Fatalf("configured retention was not applied: %q, %v", raw, err)
	}
	config, err := os.ReadFile(filepath.Join(f.project, "backup", "safeguard.json"))
	if err != nil || strings.Contains(string(config), "fixture secret") {
		t.Fatalf("repository settings could not be read or contained the password: %v", err)
	}
	t.Setenv("TEST_EXPECT_PASSWORD", "stdin secret")
	const backupWithoutPassword = `version: 1
settings:
  host: backup-host
limitations: []
steps:
  - {type: project-file, path: data, artifact: data, direction: capture}
`
	backupPath := filepath.Join(f.project, "backup.yml")
	writeTestFile(t, backupPath, backupWithoutPassword)
	if err := runWithInput([]string{"list", f.project}, strings.NewReader("stdin secret\nignored\n"), &output, noHostFiles); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), f.id) {
		t.Fatalf("missing snapshot ID in %q", output.String())
	}
	t.Setenv("TEST_DAEMON", "restore")
	restoreArgs := []string{"restore", f.project, f.id, f.destination}
	mustFailWith(t, runWithInput(restoreArgs, strings.NewReader("stdin secret\n"), &output, noHostFiles), "identity or recovery destination")
	mustNotExist(t, filepath.Join(f.destination, "data"))
	writeTestFile(t, backupPath, strings.Replace(backupWithoutPassword, "backup-host", "restore-host", 1))
	if err := runWithInput(restoreArgs, strings.NewReader("stdin secret\n"), &output, noHostFiles); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(f.destination, "data")); err != nil || string(raw) != "fixture" {
		t.Fatalf("restored %q: %v", raw, err)
	}
}
