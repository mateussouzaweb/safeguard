package directory

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
	"github.com/mateussouzaweb/safeguard/src/repository"
)

const testIdentity = "test:project"
const testRecord = `{"version":1,"identity":"test:project","capturedAt":"2026-12-08T12:00:00Z"}`

func newStore(t *testing.T) store {
	t.Helper()
	output := t.TempDir()
	testsupport.WriteFile(t, filepath.Join(output, repository.SafeguardFile), `{"identity":"test:project","namespace":"test"}`)
	return store{root: filepath.Join(output, "repository"), identity: testIdentity}
}

func TestCaptureReplacesCurrentBackup(t *testing.T) {
	backup := newStore(t)
	root := backup.root
	if initialized, err := backup.Initialized(); err != nil || initialized {
		t.Fatalf("new storage initialized = %v, %v", initialized, err)
	}

	unrelated := filepath.Join(filepath.Dir(root), "unrelated.txt")
	testsupport.WriteFile(t, unrelated, "keep")
	capture(t, backup, "first")
	checkData(t, filepath.Dir(root), "first")
	stage, err := backup.StageCapture()
	if err != nil {
		t.Fatal(err)
	}
	testsupport.WriteFile(t, filepath.Join(stage, "data"), "incomplete")
	if err := backup.CaptureWithMetadata(stage, repository.RetainNone, nil); err == nil {
		t.Fatal("capture published staging without recovery metadata")
	}
	checkData(t, backup.current(), "first")

	capture(t, backup, "second")
	checkData(t, filepath.Dir(root), "second")
	if got, err := os.ReadFile(unrelated); err != nil || string(got) != "keep" {
		t.Fatalf("unrelated file = %q, %v", got, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != repository.CurrentBackup {
		t.Fatalf("expected only the current backup, got %v (%v)", entries, err)
	}

	snapshots, err := backup.Snapshots()
	if err != nil || len(snapshots) != 1 || snapshots[0].ID != repository.CurrentBackup {
		t.Fatalf("expected one current backup, got %+v (%v)", snapshots, err)
	}
	report, err := backup.Inspect(repository.CurrentBackup)
	if err != nil || report.Snapshot.Time == nil || report.Restore.Count != 1 {
		t.Fatalf("unexpected current backup inspection: %+v (%v)", report, err)
	}
	destination := t.TempDir()
	if err := backup.Restore(repository.CurrentBackup, destination); err != nil {
		t.Fatal(err)
	}
	checkData(t, destination, "second")
}

func TestInitializedRecoversInterruptedPublication(t *testing.T) {
	backup := newStore(t)
	root := backup.root
	capture(t, backup, "previous")
	if _, err := backup.StageCapture(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(backup.current(), filepath.Join(root, previous)); err != nil {
		t.Fatal(err)
	}

	if initialized, err := backup.Initialized(); err != nil || !initialized {
		t.Fatalf("interrupted storage initialized = %v, %v", initialized, err)
	}
	checkData(t, backup.current(), "previous")
}

func TestCaptureRejectsUnrelatedOutputCollision(t *testing.T) {
	backup := newStore(t)
	output := filepath.Dir(backup.root)
	testsupport.WriteFile(t, filepath.Join(output, "data"), "unrelated")
	stage := stageBackup(t, backup, "captured")
	if err := backup.CaptureWithMetadata(stage, repository.RetainNone, []byte(testRecord)); err == nil {
		t.Fatal("capture replaced an unrelated file")
	}
	checkData(t, output, "unrelated")
}

func TestInstallDownloadedPublishesRootArtifacts(t *testing.T) {
	mirror := newStore(t)
	capture(t, mirror, "downloaded")
	backup := newStore(t)
	output := filepath.Dir(backup.root)
	if err := backup.InstallDownloaded(mirror.root); err != nil {
		t.Fatal(err)
	}
	checkData(t, output, "downloaded")
}

func capture(t *testing.T, backup store, content string) {
	t.Helper()
	stage := stageBackup(t, backup, content)
	if err := backup.CaptureWithMetadata(stage, repository.RetainNone, []byte(testRecord)); err != nil {
		t.Fatal(err)
	}
}

func stageBackup(t *testing.T, backup store, content string) string {
	t.Helper()
	stage, err := backup.StageCapture()
	if err != nil {
		t.Fatal(err)
	}
	testsupport.WriteFile(t, filepath.Join(stage, "data"), content)
	return stage
}

func checkData(t *testing.T, root, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(root, "data"))
	if err != nil || string(got) != want {
		t.Fatalf("backup data = %q, %v; want %q", got, err, want)
	}
}
