package safeguard

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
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

type runnerFixture struct{ project, destination, id, bin, log string }

func newRunnerFixture(t *testing.T) runnerFixture {
	t.Helper()
	root := t.TempDir()
	f := runnerFixture{
		project: testDir(t, root, "app"), destination: testDir(t, root, "destination"),
		bin: testDir(t, root, "bin"), id: strings.Repeat("a", 64),
		log: filepath.Join(root, "commands"),
	}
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
	steps := "limitations: []\nsteps:\n  - "
	writeTestFile(t, filepath.Join(f.project, "backup.yml"), "version: 1\nsettings:\n  namespace: example\n  retention: all\n"+steps+capture+"\n")
	writeTestFile(t, filepath.Join(f.project, "recovery.yml"), "version: 1\n"+steps+restore+"\n")
}

func (f runnerFixture) run(output *bytes.Buffer, action string, args ...string) error {
	return runWithInput(append([]string{action, "--project", f.project}, args...), strings.NewReader("fixture password\n"), output, io.Discard, approveRecovery)
}

func approveRecovery(string, bool) (bool, error) { return true, nil }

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

func TestRunnerHostFileWithoutDocker(t *testing.T) {
	f := newRunnerFixture(t)
	f.definitions(t, "{id: data, action: copy, path: source.txt, artifact: data, direction: capture}",
		"{id: data, action: copy, path: recovered.txt, artifact: data, direction: restore}")
	writeTestFile(t, filepath.Join(f.project, "source.txt"), "service data")
	t.Setenv("PATH", f.bin)
	var output bytes.Buffer
	if err := f.run(&output, "backup"); err != nil {
		t.Fatal(err)
	}
	checkOperationLogs(t, output.String(), "backup", f.project, "data", "completed", "finished")
	output.Reset()
	olderID := strings.Repeat("0", 64)
	t.Setenv("TEST_OLDER_SNAPSHOT_ID", olderID)
	if err := f.run(&output, "list"); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
	if len(lines) != 4 || lines[0] != "Snapshots" ||
		!strings.Contains(lines[1], "Processed (KB)") ||
		strings.Join(strings.Fields(lines[2]), " ") != f.id+" 2026-01-01T00:00:00Z backup-host 2 1.024" ||
		strings.Join(strings.Fields(lines[3]), " ") != olderID+" 2026-01-01T01:00:00+02:00 - - -" {
		t.Fatalf("unexpected snapshot table: %q", output.String())
	}
	output.Reset()
	if err := f.run(&output, "list", "--json"); err != nil {
		t.Fatal(err)
	}
	var entries []snapshotEntry
	if err := json.Unmarshal(output.Bytes(), &entries); err != nil || len(entries) != 2 {
		t.Fatalf("expected two snapshots in %q: %v", output.String(), err)
	}
	if entries[0].ID != f.id || entries[1].ID != olderID {
		t.Fatalf("expected newest snapshot first in %s", output.String())
	}
	entry := entries[0]
	if entry.Hostname != "backup-host" || entry.Summary == nil ||
		entry.Summary.TotalBytes == nil || *entry.Summary.TotalBytes != 1024 {
		t.Fatalf("missing snapshot metadata in %s", output.String())
	}
	recovered := filepath.Join(f.destination, "recovered.txt")
	nested := testDir(t, f.project, "nested")
	mustFailWith(t, f.run(&output, "restore", "--snapshot", f.id, "--destination", nested), "recovery destination overlaps source")
	mustNotExist(t, recovered)
	output.Reset()
	if err := f.run(&output, "restore", "--snapshot", f.id, "--destination", f.destination); err != nil {
		t.Fatal(err)
	}
	checkOperationLogs(t, output.String(), "restore", f.project, "data", "completed", "finished")
	if raw, err := os.ReadFile(recovered); err != nil || string(raw) != "service data" {
		t.Fatalf("restored %q: %v", raw, err)
	}
}

func TestRunnerSnapshotInspection(t *testing.T) {
	f := newRunnerFixture(t)
	f.definitions(t, "{id: data, action: copy, path: data, artifact: data, direction: capture}",
		"{id: data, action: copy, path: data, artifact: data, direction: restore}")
	writeTestFile(t, filepath.Join(f.project, "data"), "fixture")
	var output bytes.Buffer
	if err := f.run(&output, "backup"); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := f.run(&output, "inspect", "--snapshot", f.id); err != nil {
		t.Fatal(err)
	}
	want := `Snapshot metadata
Field  Value
ID     ` + f.id + `
Time   2026-01-01T00:00:00Z
Host   backup-host
Paths  .
Tags   example:app, complete

Restore statistics
Field      Value
Entries    2
Size (KB)  1.024

Files and directories
Type  Permissions  UID   GID   Size (KB)  Modified              Path
dir   drwxr-xr-x   1000  1000  -          2026-01-01T00:00:00Z  "/artifacts"
file  -rw-r--r--   1000  1000  1.024      2026-01-01T00:00:00Z  "/artifacts/data file"
`
	if output.String() != want {
		t.Fatalf("output = %q, want %q", output.String(), want)
	}
	output.Reset()
	if err := f.run(&output, "inspect", "--snapshot", f.id, "--json"); err != nil {
		t.Fatal(err)
	}
	var report snapshotInspection
	if err := json.Unmarshal(output.Bytes(), &report); err != nil {
		t.Fatalf("invalid JSON inspection report: %v", err)
	}
	if report.Snapshot.ID != f.id || report.Restore.Count != 2 || report.Restore.Size == nil ||
		*report.Restore.Size != 1024 || len(report.Files) != 2 || report.Files[0].Size != nil ||
		report.Files[1].Path != "/artifacts/data file" || report.Files[1].Size == nil || *report.Files[1].Size != 1024 {
		t.Fatalf("unexpected JSON inspection report: %s", output.String())
	}
	output.Reset()
	mustFailWith(t, f.run(&output, "inspect"), "--snapshot <snapshot-id>")
	mustFailWith(t, f.run(&output, "inspect", "--snapshot", strings.Repeat("0", 64)), "snapshot does not belong")
	if output.Len() != 0 {
		t.Fatalf("unexpected output for rejected snapshot: %q", output.String())
	}
}

func TestRunnerLogsFailedBackupStep(t *testing.T) {
	f := newRunnerFixture(t)
	f.definitions(t, "{id: missing, action: copy, path: missing.txt, artifact: data, direction: capture}",
		"{id: data, action: copy, path: recovered.txt, artifact: data, direction: restore}")
	var output bytes.Buffer
	mustFailWith(t, f.run(&output, "backup"), `step "missing"`)
	checkOperationLogs(t, output.String(), "backup", f.project, "missing", "failed", "failed")
}

func checkOperationLogs(t *testing.T, output, job, project, id, stepOutcome, outcome string) {
	t.Helper()
	prefix := "[" + job + "] " + job + " "
	stepPrefix := "[" + job + "] step "
	messages := []string{
		prefix + "started for " + project,
		stepPrefix + "started: " + id,
		stepPrefix + stepOutcome + ": " + id,
		prefix + outcome,
	}
	lines := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
	if len(lines) != len(messages) {
		t.Fatalf("unexpected operation logs: %q", output)
	}
	for i, line := range lines {
		timestamp, message, _ := strings.Cut(line, " ")
		if _, err := time.Parse(time.RFC3339, timestamp); err != nil {
			t.Errorf("invalid log timestamp: %v", err)
		}
		if want := messages[i]; message != want {
			t.Errorf("log message = %q, want %q", message, want)
		}
	}
}

func TestInPlaceRecovery(t *testing.T) {
	f := newRunnerFixture(t)
	f.definitions(t, "{id: capture, action: copy, path: app.conf, artifact: config, direction: capture}",
		"{id: restore, action: copy, path: app.conf, artifact: config, direction: restore, replace: true}")
	filename := filepath.Join(f.project, "app.conf")
	writeTestFile(t, filename, "saved")
	var output bytes.Buffer
	t.Chdir(f.project)
	run := func(args ...string) error {
		return runWithInput(args, strings.NewReader("fixture password\n"), &output, io.Discard, approveRecovery)
	}
	if err := run("backup"); err != nil {
		t.Fatal(err)
	}
	if err := run("list"); err != nil || !strings.Contains(output.String(), f.id) {
		t.Fatalf("list from project directory: %s, %v", &output, err)
	}
	writeTestFile(t, filename, "current")
	args := []string{"restore", "--snapshot", f.id}
	confirm := func(prompt string, allowSkip bool) (bool, error) {
		for _, text := range []string{"In-place recovery", "overwrite", "completed changes remain", f.project, f.id} {
			if !strings.Contains(prompt, text) {
				t.Errorf("in-place prompt missing %q: %s", text, prompt)
			}
		}
		return confirmRecovery(bufio.NewReader(strings.NewReader("no\n")), &output, prompt, allowSkip)
	}
	mustFailWith(t, runWithInput(args, strings.NewReader("fixture password\n"), &output, io.Discard, confirm), "confirmation declined")
	if raw, err := os.ReadFile(filename); err != nil || string(raw) != "current" {
		t.Fatalf("declined restore changed source: %q, %v", raw, err)
	}
	if err := run(args...); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filename); err != nil || string(raw) != "saved" {
		t.Fatalf("in-place restore produced %q: %v", raw, err)
	}
}

func TestRecoveryRequiresConfirmation(t *testing.T) {
	f := newRunnerFixture(t)
	f.definitions(t, "{id: capture, action: copy, path: source.txt, artifact: data, direction: capture}",
		"{id: first, action: copy, path: first.txt, artifact: data, direction: restore}\n  - {id: second, action: copy, path: second.txt, artifact: data, direction: restore}")
	writeTestFile(t, filepath.Join(f.project, "source.txt"), "service data")
	var output bytes.Buffer
	if err := f.run(&output, "backup"); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(f.destination, "first.txt")
	second := filepath.Join(f.destination, "second.txt")
	t.Setenv("TEST_RESTIC_COMMANDS", f.log)
	recover := func(responses string) error {
		output.Reset()
		input := bufio.NewReader(strings.NewReader(responses))
		confirm := func(prompt string, allowSkip bool) (bool, error) {
			return confirmRecovery(input, &output, prompt, allowSkip)
		}
		args := []string{"restore", "--project", f.project, "--snapshot", f.id, "--destination", f.destination}
		return runWithInput(args, strings.NewReader("fixture password\n"), &output, io.Discard, confirm)
	}

	mustFailWith(t, recover("no\n"), "confirmation declined")
	mustFailWith(t, recover("skip\n"), "confirmation declined")
	mustNotExist(t, f.log)
	mustFailWith(t, recover("yes\n"), `step "first"`)
	mustFailWith(t, recover("y\nno\n"), `step "first"`)
	mustNotExist(t, first)
	mustNotExist(t, second)
	mustFailWith(t, recover("Y\nYes\nno\n"), `step "second"`)
	mustNotExist(t, first)
	mustNotExist(t, second)
	mustNotExist(t, f.log)
	const restoreStarted = "[restore] restore started for "
	if strings.Contains(output.String(), restoreStarted) || strings.Contains(output.String(), "[restore] step started:") {
		t.Errorf("restore started before all approvals: %s", &output)
	}
	const stepInstructions = `Review the restore steps below. For each step, enter "y" or "yes" to approve it, "skip" to omit it, or "no" to cancel the restore.`
	for _, expected := range []string{"Are you sure", f.id, f.destination, stepInstructions + "\n",
		`Should restore run the step "first"?`, `Should restore run the step "second"?`} {
		if !strings.Contains(output.String(), expected) {
			t.Errorf("missing %q in confirmation prompts: %s", expected, &output)
		}
	}
	if err := recover("yes\nyes\nyes\n"); err != nil {
		t.Fatal(err)
	}
	if strings.Count(output.String(), stepInstructions) != 1 {
		t.Errorf("expected step instructions once: %s", &output)
	}
	lastPrompt := strings.Index(output.String(), `Should restore run the step "second"?`)
	start := strings.Index(output.String(), restoreStarted)
	if lastPrompt < 0 || start <= lastPrompt {
		t.Errorf("expected restore to start after the last prompt: %s", &output)
	}
	for _, path := range []string{first, second} {
		if raw, err := os.ReadFile(path); err != nil || string(raw) != "service data" {
			t.Fatalf("restore of %s produced %q: %v", path, raw, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := recover("yes\nskip\nyes\n"); err != nil {
		t.Fatal(err)
	}
	mustNotExist(t, first)
	if raw, err := os.ReadFile(second); err != nil || string(raw) != "service data" {
		t.Fatalf("restore after skipping first step produced %q: %v", raw, err)
	}
}

func TestRunnerRecoveryValidation(t *testing.T) {
	f := newRunnerFixture(t)
	f.definitions(t, "{id: data, context: compose, action: exec, service: db, command: [dump], output: dump}",
		"{id: data, context: compose, action: exec, service: db, command: [restore], input: dump}")
	installCommand(t, f.bin, "docker", "recovery")
	var output bytes.Buffer
	if err := f.run(&output, "backup"); err != nil {
		t.Fatal(err)
	}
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
			mustFailWith(t, f.run(&output, "restore", "--snapshot", f.id, "--destination", f.destination), scenario.errorText)
			mustNotExist(t, f.log)
		})
	}
	if err := f.run(&output, "restore", "--snapshot", f.id, "--destination", f.destination); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(f.log); err != nil || string(raw) != "restored\n" {
		t.Fatalf("restore log %q: %v", raw, err)
	}
}

func TestRunnerLock(t *testing.T) {
	f := newRunnerFixture(t)
	f.definitions(t, "{id: data, action: copy, path: data, artifact: data, direction: capture}",
		"{id: data, action: copy, path: data, artifact: data, direction: restore}")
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

func TestExistingRepositoryRequiresSettings(t *testing.T) {
	f := newRunnerFixture(t)
	f.definitions(t, "{id: data, action: copy, path: data, artifact: data, direction: capture}",
		"{id: data, action: copy, path: data, artifact: data, direction: restore}")
	backup := testDir(t, f.project, "backup")
	repo := testDir(t, backup, "repository")
	writeTestFile(t, filepath.Join(repo, "config"), "")
	var output bytes.Buffer
	for _, action := range []string{"backup", "list"} {
		mustFailWith(t, f.run(&output, action), "existing repository requires backup/safeguard.json")
		mustNotExist(t, filepath.Join(backup, "safeguard.json"))
	}
}

func TestRunnerRequiresNamespaceAndRetention(t *testing.T) {
	f := newRunnerFixture(t)
	const steps = "limitations: []\nsteps:\n  - {id: data, action: copy, path: data, artifact: data, direction: capture}\n"
	var output bytes.Buffer
	backup := filepath.Join(f.project, "backup.yml")
	writeTestFile(t, backup, "version: 1\nsettings:\n  retention: all\n"+steps)
	mustFailWith(t, f.run(&output, "backup"), "settings.namespace is required")
	writeTestFile(t, backup, "version: 1\nsettings:\n  namespace: example\n"+steps)
	mustFailWith(t, f.run(&output, "backup"), "settings.retention is required")
	mustNotExist(t, filepath.Join(f.project, "backup", "safeguard.json"))
}

func TestRunnerBackupSettings(t *testing.T) {
	f := newRunnerFixture(t)
	installCommand(t, f.bin, "docker", "identity")
	t.Setenv("TEST_EXPECT_PASSWORD", "fixture secret")
	log := filepath.Join(filepath.Dir(f.project), "restic.log")
	t.Setenv("TEST_RESTIC_COMMANDS", log)
	writeTestFile(t, filepath.Join(f.project, "data"), "fixture")
	writeTestFile(t, filepath.Join(f.project, "backup.yml"), `version: 1
settings:
  namespace: example
  password: "fixture secret"
  retention: daily-weekly
limitations: []
steps:
  - {id: data, action: copy, path: data, artifact: data, direction: capture}
`)
	writeTestFile(t, filepath.Join(f.project, "recovery.yml"), `version: 1
limitations: []
steps:
  - {id: data, action: copy, path: data, artifact: data, direction: restore}
`)
	var output, prompts bytes.Buffer
	if err := runWithInput([]string{"backup", "--project", f.project}, strings.NewReader(""), &output, &prompts, approveRecovery); err != nil {
		t.Fatal(err)
	}
	if prompts.Len() != 0 {
		t.Fatalf("unexpected prompt with configured password: %q", prompts.String())
	}
	raw, err := os.ReadFile(log)
	if err != nil || !strings.Contains(string(raw), "--tag example:app,complete --group-by  --keep-daily 7 --keep-weekly 4 --prune") {
		t.Fatalf("configured retention was not applied: %q, %v", raw, err)
	}
	config, err := os.ReadFile(filepath.Join(f.project, "backup", "safeguard.json"))
	if err != nil || strings.TrimSpace(string(config)) != `{"identity":"example:app","namespace":"example"}` {
		t.Fatalf("unexpected repository settings %q: %v", config, err)
	}
	t.Setenv("TEST_EXPECT_PASSWORD", "stdin secret")
	const backupWithoutPassword = `version: 1
settings:
  namespace: example
  retention: all
limitations: []
steps:
  - {id: data, action: copy, path: data, artifact: data, direction: capture}
`
	backupPath := filepath.Join(f.project, "backup.yml")
	writeTestFile(t, backupPath, backupWithoutPassword)
	output.Reset()
	if err := runWithInput([]string{"list", "--project", f.project, "--json"}, strings.NewReader("stdin secret\nignored\n"), &output, &prompts, approveRecovery); err != nil {
		t.Fatal(err)
	}
	if got := prompts.String(); got != "Enter backup repository password: " {
		t.Fatalf("password prompt = %q", got)
	}
	if !json.Valid(output.Bytes()) || !strings.Contains(output.String(), f.id) {
		t.Fatalf("missing snapshot ID in %q", output.String())
	}
	restoreArgs := []string{"restore", "--project", f.project, "--snapshot", f.id, "--destination", f.destination}
	if err := runWithInput(restoreArgs, strings.NewReader("stdin secret\n"), &output, io.Discard, approveRecovery); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(f.destination, "data")); err != nil || string(raw) != "fixture" {
		t.Fatalf("restored %q: %v", raw, err)
	}
}
