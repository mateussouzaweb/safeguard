package directory

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
	"github.com/mateussouzaweb/safeguard/src/repository"
)

const testIdentity = "test:project"

func newStore(t *testing.T) store {
	t.Helper()
	output := t.TempDir()
	testsupport.WriteFile(t, filepath.Join(output, repository.SafeguardFile), `{"identity":"test:project","namespace":"test"}`)
	return store{root: output, identity: testIdentity}
}

func TestCaptureReplacesCurrentBackup(t *testing.T) {
	backup := newStore(t)
	root := backup.root
	if initialized, err := backup.Initialized(); err != nil || initialized {
		t.Fatalf("new storage initialized = %v, %v", initialized, err)
	}

	unrelated := filepath.Join(root, "unrelated.txt")
	testsupport.WriteFile(t, unrelated, "keep")
	capture(t, backup, "first")
	checkData(t, root, "first")
	stage, err := backup.StageCapture()
	if err != nil {
		t.Fatal(err)
	}
	testsupport.WriteFile(t, filepath.Join(stage, "data"), "incomplete")
	if err := os.Symlink("data", filepath.Join(stage, "symlink")); err != nil {
		t.Fatal(err)
	}
	if err := backup.Capture(stage, repository.RetainNone); err == nil {
		t.Fatal("capture published an unsupported artifact")
	}
	checkData(t, backup.root, "first")

	capture(t, backup, "second")
	checkData(t, root, "second")
	if got, err := os.ReadFile(unrelated); err != nil || string(got) != "keep" {
		t.Fatalf("unrelated file = %q, %v", got, err)
	}
	for _, name := range []string{"repository", pending, next} {
		if _, err := os.Lstat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected internal path %q: %v", name, err)
		}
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

func TestInitializeFinishesInterruptedPublication(t *testing.T) {
	backup := newStore(t)
	capture(t, backup, "previous")
	stage := stageBackup(t, backup, "recovered")
	testsupport.WriteFile(t, filepath.Join(stage, captureJournal),
		`{"version":2,"identity":"test:project","capturedAt":"2026-12-08T00:00:00Z","artifacts":[{"path":"data"}]}`)
	if err := os.Rename(stage, filepath.Join(backup.root, next)); err != nil {
		t.Fatal(err)
	}
	if initialized, err := backup.Initialized(); err != nil || !initialized {
		t.Fatalf("interrupted storage initialized = %v, %v", initialized, err)
	}
	checkData(t, backup.root, "recovered")
}

func TestCaptureOverwritesUnrelatedOutputCollision(t *testing.T) {
	backup := newStore(t)
	testsupport.WriteFile(t, filepath.Join(backup.root, "data"), "unrelated")
	capture(t, backup, "captured")
	checkData(t, backup.root, "captured")
}

func TestInitializeMigratesLegacyBackup(t *testing.T) {
	backup := newStore(t)
	legacy := filepath.Join(backup.root, "repository", repository.CurrentBackup)
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	testsupport.WriteFile(t, filepath.Join(legacy, "data"), "legacy")
	raw := []byte(`{"version":1,"identity":"test:project","capturedAt":"2026-12-08T00:00:00Z"}`)
	if err := repository.WriteCaptureMetadata(backup.root, testIdentity, raw); err != nil {
		t.Fatal(err)
	}
	if initialized, err := backup.Initialized(); err != nil || !initialized {
		t.Fatalf("legacy storage initialized = %v, %v", initialized, err)
	}
	checkData(t, backup.root, "legacy")
	if _, err := os.Lstat(filepath.Dir(legacy)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("legacy repository still exists: %v", err)
	}
	if err := backup.Verify(); err != nil {
		t.Fatal(err)
	}
}

func TestInstallDownloadedPublishesRootArtifacts(t *testing.T) {
	mirror := newStore(t)
	capture(t, mirror, "downloaded")
	backup := newStore(t)
	output := backup.root
	if err := backup.InstallDownloaded(mirror.root); err != nil {
		t.Fatal(err)
	}
	checkData(t, output, "downloaded")
}

func capture(t *testing.T, backup store, content string) {
	t.Helper()
	stage := stageBackup(t, backup, content)
	if err := backup.Capture(stage, repository.RetainNone); err != nil {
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
