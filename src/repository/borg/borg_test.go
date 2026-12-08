package borg

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
	"github.com/mateussouzaweb/safeguard/src/repository"
)

func TestBorgCaptureInspectAndRestore(t *testing.T) {
	borgPath, err := exec.LookPath("borg")
	if err != nil {
		t.Skip("BorgBackup is required")
	}
	version, err := exec.Command(borgPath, "--version").Output()
	if err != nil || !strings.HasPrefix(string(version), "borg 1.4.") {
		t.Skipf("BorgBackup 1.4 is required, got %q (%v)", version, err)
	}

	root := t.TempDir()
	source := testsupport.Dir(t, root, "source")
	destination := testsupport.Dir(t, root, "restore")
	t.Setenv("BORG_BASE_DIR", testsupport.Dir(t, root, "borg-state"))
	for _, key := range []string{"BORG_CACHE_DIR", "BORG_CONFIG_DIR", "BORG_SECURITY_DIR"} {
		t.Setenv(key, testsupport.Dir(t, root, key))
	}
	password := filepath.Join(root, "password")
	testsupport.WriteFile(t, password, "borg-provider-fixture\n")
	repo := New(filepath.Join(root, "repository"), password, "example:project")
	if err := repo.Initialize(); err != nil {
		t.Fatal(err)
	}
	initialIDs := make(map[string]bool)
	for i := 1; i <= 4; i++ {
		testsupport.WriteFile(t, filepath.Join(source, "example.txt"), fmt.Sprintf("payload %d", i))
		if err := repo.Capture(source, repository.RetainLastThree); err != nil {
			t.Fatal(err)
		}
		if i == 3 {
			snapshots, err := repo.Snapshots()
			if err != nil || len(snapshots) != 3 {
				t.Fatalf("wanted three snapshots before pruning, got %v (%v)", snapshots, err)
			}
			for _, snapshot := range snapshots {
				initialIDs[snapshot.ID] = true
			}
		}
	}
	snapshots, err := repo.Snapshots()
	if err != nil || len(snapshots) != 3 {
		t.Fatalf("wanted three retained snapshots, got %v (%v)", snapshots, err)
	}
	var latest repository.SnapshotEntry
	for _, snapshot := range snapshots {
		if !initialIDs[snapshot.ID] {
			latest = snapshot
		}
	}
	if latest.Summary == nil || latest.Summary.TotalFiles == nil || *latest.Summary.TotalFiles != 1 {
		t.Fatalf("missing Borg archive summary: %+v", latest)
	}
	report, err := repo.Inspect(latest.ID)
	if err != nil || report.Snapshot.ID != latest.ID || len(report.Files) == 0 {
		t.Fatalf("wanted latest archive details, got %+v (%v)", report, err)
	}
	if err := repo.Restore(latest.ID, destination); err != nil {
		t.Fatal(err)
	}
	if contents, err := os.ReadFile(filepath.Join(destination, "example.txt")); err != nil || string(contents) != "payload 4" {
		t.Fatalf("wanted latest restored payload, got %q (%v)", contents, err)
	}
}

func TestBorgCapturePromotesOnlyVerifiedArchive(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure string
		policy  repository.RetentionPolicy
		want    string
	}{
		{"retain all", "", repository.RetainAll, "init,list,create,check,rename"},
		{"last three", "", repository.RetainLastThree, "init,list,create,check,rename,list,delete,compact"},
		{"deletion failure", "delete", repository.RetainLastThree, "init,list,create,check,rename,list,delete"},
		{"prune failure", "prune", repository.RetainDailyWeekly, "init,list,create,check,rename,prune"},
		{"daily and weekly retention", "", repository.RetainDailyWeekly, "init,list,create,check,rename,prune,compact"},
		{"creation failure", "create", repository.RetainAll, "init,list,create,list,delete"},
		{"verification failure", "check", repository.RetainAll, "init,list,create,check,list,delete"},
		{"promotion failure", "rename", repository.RetainDailyWeekly, "init,list,create,check,rename"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			bin := testsupport.Dir(t, root, "bin")
			dir := filepath.Join(root, "repository")
			source := testsupport.Dir(t, root, "source")
			log := filepath.Join(root, "commands")
			pending := filepath.Join(root, "pending")
			password := filepath.Join(root, "password")
			testsupport.WriteFile(t, password, "fixture\n")
			script := `#!/bin/sh
printf '%s\n' "$1" >> "$SAFEGUARD_BORG_LOG"
case "$1" in
  init)
    [ "$2" = '--encryption=repokey-blake2' ] || exit 8
    /bin/mkdir "$3" && printf '[repository]\n' > "$3/config"
    ;;
  list)
    [ "$2" = '--json' ] || exit 8
    if [ "$5" = '--format' ]; then
      prefix=${4%\*}
      printf '{"encryption":{"mode":"repokey"},"archives":['
      comma=
      for day in 03 04 01 02; do
        printf '%s{"name":"%s202503%sT000000.000000000Z-AAAAAAAAAAAAAAAAAAAAAAAAAA","id":"%062d%s"}' "$comma" "$prefix" "$day" 0 "$day"
        comma=,
      done
      printf ']}\n'
      exit 0
    fi
    [ "$5" = '--consider-checkpoints' ] || exit 8
    if [ -f "$SAFEGUARD_BORG_PENDING" ]; then
      IFS= read -r name < "$SAFEGUARD_BORG_PENDING"
      printf '{"archives":[{"name":"%s","id":"%064d"}],"encryption":{"mode":"repokey"}}\n' "$name" 1
    else
      printf '{"archives":[],"encryption":{"mode":"repokey"}}\n'
    fi
    ;;
  create)
    [ "$2" = '--files-cache=disabled' ] && [ "$4" = '.' ] &&
      [ "$PWD" = "$SAFEGUARD_BORG_SOURCE" ] || exit 8
    printf '%s\n' "${3#*::}" > "$SAFEGUARD_BORG_PENDING"
    ;;
  check) [ "$2" = '--verify-data' ] || exit 8 ;;
  rename)
    IFS= read -r name < "$SAFEGUARD_BORG_PENDING"
    case "$3" in
      *-complete-"${name#*-pending-}") ;;
      *) exit 8 ;;
    esac
    [ "${2#*::}" = "$name" ] || exit 8
    ;;
  delete)
    IFS= read -r name < "$SAFEGUARD_BORG_PENDING"
    case "${2#*::}" in
      *-complete-20250301T000000.000000000Z-AAAAAAAAAAAAAAAAAAAAAAAAAA) ;;
      "$name") /bin/rm "$SAFEGUARD_BORG_PENDING" || exit 8 ;;
      *) exit 8 ;;
    esac
    ;;
  prune) [ "$4 $5 $6 $7" = '--keep-daily 7 --keep-weekly 4' ] || exit 8 ;;
  compact) ;;
  *) exit 8 ;;
esac
if [ "$1" = "$SAFEGUARD_BORG_FAILURE" ]; then
  printf 'permission denied\n' >&2
  exit 1
fi
`
			if err := os.WriteFile(filepath.Join(bin, "borg"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			t.Setenv("SAFEGUARD_BORG_LOG", log)
			t.Setenv("SAFEGUARD_BORG_PENDING", pending)
			t.Setenv("SAFEGUARD_BORG_SOURCE", source)
			t.Setenv("SAFEGUARD_BORG_FAILURE", tc.failure)
			repo := New(dir, password, "team:source")
			if initialized, err := repo.Initialized(); initialized || err != nil {
				t.Fatalf("new repository initialized = %v, %v", initialized, err)
			}
			for i := 0; i < 2; i++ {
				if err := repo.Initialize(); err != nil {
					t.Fatal(err)
				}
			}
			err := repo.Capture(source, tc.policy)
			if tc.failure == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				testsupport.RequireError(t, err, "borg "+tc.failure+" failed: repository access was denied")
			}
			if tc.failure == "check" || tc.failure == "create" {
				testsupport.RequireMissing(t, pending)
			}
			raw, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(strings.Fields(string(raw)), ","); got != tc.want {
				t.Fatalf("Borg commands = %s, want %s", got, tc.want)
			}
		})
	}
}
