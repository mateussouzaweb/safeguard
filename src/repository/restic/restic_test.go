package restic

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
	"github.com/mateussouzaweb/safeguard/src/repository"
)

func TestRepositoryRetention(t *testing.T) {
	root := t.TempDir()
	bin := testsupport.Dir(t, root, "bin")
	log := filepath.Join(root, "commands")
	testsupport.InstallCommand(t, bin, "restic", "retention")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("RESTIC_TEST_LOG", log)
	repo := New(filepath.Join(root, "repository"), filepath.Join(root, "password"), "fixture:app")
	if err := repo.Initialize(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RESTIC_TEST_FAIL", "yes")
	testsupport.RequireError(t, repo.Capture(root, repository.RetainLastThree), "restic check failed")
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
	if err := repo.Capture(root, repository.RetainAll); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(readLog(), " forget ") {
		t.Fatal("retention was applied without opting in")
	}
	if err := repo.Capture(root, repository.RetainDailyWeekly); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readLog(), "--keep-daily 7 --keep-weekly 4 --prune") {
		t.Fatal("daily and weekly retention did not run")
	}
	if err := repo.Capture(root, repository.RetainLastThree); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readLog(), "--keep-last 3 --prune") {
		t.Fatal("retention did not run")
	}
	testsupport.RequireError(t, repo.Restore("latest", root), "snapshot does not belong")
}

func TestMain(m *testing.M) { testsupport.RunCommands(m) }

func TestResticRejectsIneligibleSnapshotInventory(t *testing.T) {
	root := t.TempDir()
	script := `#!/bin/sh
[ "$5 $6 $7 $8" = 'snapshots --json --tag team:project,complete' ] || exit 9
printf '%s\n' "$SAFEGUARD_RESTIC_INVENTORY"
`
	if err := os.WriteFile(filepath.Join(root, "restic"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	repo := New("repo", "password", "team:project")
	id := strings.Repeat("a", 64)
	for _, tc := range []struct{ name, record string }{
		{"null inventory", "null"},
		{"malformed inventory", "["},
		{"foreign participant", `[{"id":"` + id + `","time":"2025-03-04T05:06:07Z","tags":["team:other","complete"]}]`},
		{"pending snapshot", `[{"id":"` + id + `","time":"2025-03-04T05:06:07Z","tags":["team:project","pending"]}]`},
		{"missing timestamp", `[{"id":"` + id + `","tags":["team:project","complete"]}]`},
		{"short id", `[{"id":"aaaaaaaa","time":"2025-03-04T05:06:07Z","tags":["team:project","complete"]}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SAFEGUARD_RESTIC_INVENTORY", tc.record)
			snapshots, err := repo.Snapshots()
			testsupport.RequireError(t, err, "snapshot inventory")
			if snapshots != nil {
				t.Fatalf("returned invalid snapshots: %+v", snapshots)
			}
			testsupport.RequireError(t, repo.Restore(id, root), "snapshot inventory")
		})
	}
	t.Setenv("SAFEGUARD_RESTIC_INVENTORY", "[]")
	testsupport.RequireError(t, repo.Restore(id, root), "does not belong")
}

func TestResticCaptureFailureStopsPromotion(t *testing.T) {
	const script = `#!/bin/sh
command=$5
printf '%s\n' "$command" >> "$SAFEGUARD_RESTIC_LOG"
case "$command" in
  snapshots)
    if [ -f "$SAFEGUARD_RESTIC_PENDING" ]; then
      if [ "$SAFEGUARD_RESTIC_PHASE" = cleanup ]; then exit 1; fi
      printf '[{"id":"%064d","tags":["team:project","pending"]}]\n' 1
    else
      printf '[]\n'
    fi
    ;;
  backup)
    case "$SAFEGUARD_RESTIC_PHASE" in
      backup) exit 1 ;;
      malformed) printf '{\n'; exit 0 ;;
      missing) printf '{"message_type":"status"}\n'; exit 0 ;;
    esac
    : > "$SAFEGUARD_RESTIC_PENDING"
    printf '{"message_type":"summary","snapshot_id":"%064d"}\n' 1
    ;;
  check)
    if [ "$SAFEGUARD_RESTIC_PHASE" = cleanup ]; then printf 'wrong password\n' >&2; exit 1; fi
    ;;
  tag)
    if [ "$SAFEGUARD_RESTIC_PHASE" = tag ]; then printf 'permission denied\n' >&2; exit 1; fi
    ;;
  forget) [ "$6" = "$(printf '%064d' 1)" ] && [ "$7" = '--prune' ] || exit 8 ;;
esac
`
	for _, tc := range []struct {
		phase, wantError, commands string
		policy                     repository.RetentionPolicy
		preexisting                bool
	}{
		{"backup", "restic backup failed", "snapshots backup snapshots", repository.RetainAll, false},
		{"malformed", "invalid restic backup output", "snapshots backup", repository.RetainAll, false},
		{"missing", "restic did not report a snapshot", "snapshots backup", repository.RetainAll, false},
		{"cleanup", "pending snapshot could not be removed", "snapshots backup check snapshots", repository.RetainAll, false},
		{"tag", "repository access was denied", "snapshots backup check tag", repository.RetainAll, false},
		{"policy", "invalid retention policy", "snapshots forget backup check tag", "unsupported", true},
	} {
		t.Run(tc.phase, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "restic"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			log, pending := filepath.Join(root, "commands"), filepath.Join(root, "pending")
			t.Setenv("PATH", root)
			t.Setenv("SAFEGUARD_RESTIC_LOG", log)
			t.Setenv("SAFEGUARD_RESTIC_PENDING", pending)
			t.Setenv("SAFEGUARD_RESTIC_PHASE", tc.phase)
			if tc.preexisting {
				testsupport.WriteFile(t, pending, "")
			}
			repo := New("repo", "password", "team:project")
			testsupport.RequireError(t, repo.Capture(root, tc.policy), tc.wantError)
			raw, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(strings.Fields(string(raw)), " "); got != tc.commands {
				t.Fatalf("commands = %q, want %q", got, tc.commands)
			}
		})
	}
}

func TestResticInspectRejectsIncompleteCommandOutput(t *testing.T) {
	root := t.TempDir()
	script := `#!/bin/sh
case "$5" in
  snapshots) printf '[{"id":"%064d","time":"2025-03-04T05:06:07Z","tags":["team:project","complete"]}]\n' 1 ;;
  stats)
    case "$SAFEGUARD_RESTIC_INSPECTION" in
      'stats error') printf 'no space left on device\n' >&2; exit 1 ;;
      'missing size') printf '{}\n' ;;
      *) printf '{"total_size":0,"total_file_count":0}\n' ;;
    esac
    ;;
  ls)
    case "$SAFEGUARD_RESTIC_INSPECTION" in
      'listing error') exit 1 ;;
      'malformed listing') printf '{\n' ;;
      'missing path') printf '{"message_type":"snapshot"}\n{"message_type":"node","type":"file"}\n' ;;
      'missing snapshot header') printf '{"message_type":"node","type":"file","path":"/file"}\n' ;;
    esac
    ;;
  check) printf 'wrong password\n' >&2; exit 1 ;;
  *) exit 9 ;;
esac
`
	if err := os.WriteFile(filepath.Join(root, "restic"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	repo := New("repo", "password", "team:project")
	id := strings.Repeat("0", 63) + "1"
	for _, tc := range []struct{ phase, want string }{
		{"stats error", "disk is full"},
		{"missing size", "invalid restic restore statistics"},
		{"listing error", "restic ls failed"},
		{"malformed listing", "invalid restic file listing"},
		{"missing path", "invalid restic file listing"},
		{"missing snapshot header", "invalid restic file listing"},
	} {
		t.Run(tc.phase, func(t *testing.T) {
			t.Setenv("SAFEGUARD_RESTIC_INSPECTION", tc.phase)
			_, err := repo.Inspect(id)
			testsupport.RequireError(t, err, tc.want)
		})
	}
	testsupport.RequireError(t, repo.Restore(id, root), "repository authentication failed")
}

func TestResticInitializationRejectsInvalidRepositoryDirectory(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"regular file as repository", "not a directory"},
		{"directory as config", "repository/config must be a regular file"},
		{"nonempty repository", "refusing to initialize a nonempty backup directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "repository")
			switch tc.name {
			case "regular file as repository":
				testsupport.WriteFile(t, dir, "keep")
			case "directory as config":
				testsupport.Dir(t, root, "repository")
				testsupport.Dir(t, dir, "config")
			case "nonempty repository":
				testsupport.Dir(t, root, "repository")
				testsupport.WriteFile(t, filepath.Join(dir, "data"), "keep")
			}
			t.Setenv("PATH", root)
			testsupport.RequireError(t, New(dir, "password", "team:project").Initialize(), tc.want)
		})
	}
}
