package borg

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
)

func TestBorgInventoryAndInspection(t *testing.T) {
	root := t.TempDir()
	password := filepath.Join(root, "password")
	testsupport.WriteFile(t, password, "fixture\n")
	repo := borgRepository{directory: filepath.Join(root, "repository"), passwordFile: password, identity: "team:project"}
	script := `#!/bin/sh
IFS= read -r password <&3
[ "$password" = fixture ] && [ "$BORG_PASSPHRASE_FD" = 3 ] &&
  [ "${BORG_PASSPHRASE-unset}" = unset ] && [ "$TZ" = UTC ] || exit 8
case "$1 $2" in
  'list --json-lines') printf '%s\n' "$SAFEGUARD_BORG_FILES" ;;
  'list --json'|'info --json') printf '%s\n' "$SAFEGUARD_BORG_ARCHIVES" ;;
  'check --verify-data')
    if [ "${SAFEGUARD_BORG_BAD_PASSWORD-}" = yes ]; then
      printf 'incorrect passphrase\n' >&2
      exit 1
    fi
    ;;
  'extract '*)
    [ "$PWD" = "$SAFEGUARD_BORG_DESTINATION" ] &&
      [ "$2" = "$SAFEGUARD_BORG_LOCATION" ] || exit 8
    printf '%s\n' 'restored payload' > recovered
    ;;
  *) exit 9 ;;
esac
`
	if err := os.WriteFile(filepath.Join(root, "borg"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	t.Setenv("BORG_PASSPHRASE", "ambient")
	t.Setenv("TZ", "America/Sao_Paulo")
	id := strings.Repeat("a", 64)
	suffix := "20250304T050607.123456789Z-" + strings.Repeat("A", 26)
	setInventory := func(mode, name, id string) {
		t.Helper()
		record := map[string]any{"id": id, "name": name, "hostname": "fixture", "stats": map[string]int{"nfiles": 1, "original_size": 42}}
		data, err := json.Marshal(map[string]any{"archives": []any{record}, "encryption": map[string]string{"mode": mode}})
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("SAFEGUARD_BORG_ARCHIVES", string(data))
	}
	setInventory("repokey-blake2", repo.archivePrefix(false)+suffix, id)
	t.Setenv("SAFEGUARD_BORG_FILES", `{"type":"d","path":"dir","isomtime":"2025-03-04T05:06:07"}
{"type":"-","mode":"-rw-------","path":"dir/file","isomtime":"2025-03-04T05:06:07","size":42}`)
	snapshots, err := repo.Snapshots()
	wantTime := time.Date(2025, 3, 4, 5, 6, 7, 123456789, time.UTC)
	if err != nil || len(snapshots) != 1 || snapshots[0].ID != id || snapshots[0].Time == nil || !snapshots[0].Time.Equal(wantTime) || snapshots[0].Summary == nil || snapshots[0].Summary.TotalFiles == nil || *snapshots[0].Summary.TotalFiles != 1 {
		t.Fatalf("snapshots = %+v, %v", snapshots, err)
	}
	report, err := repo.Inspect(id)
	if err != nil || len(report.Files) != 2 || report.Files[0].Type != "dir" || report.Files[0].Size != nil ||
		report.Files[1].Path != "dir/file" || report.Files[1].Type != "file" || report.Files[1].Size == nil ||
		*report.Files[1].Size != 42 || report.Restore.Count != 2 || report.Restore.Size == nil || *report.Restore.Size != 42 {
		t.Fatalf("inspection = %+v, %v", report, err)
	}
	destination := testsupport.Dir(t, root, "destination")
	t.Setenv("SAFEGUARD_BORG_DESTINATION", destination)
	t.Setenv("SAFEGUARD_BORG_LOCATION", repo.directory+"::"+repo.archivePrefix(false)+suffix)
	recovered := filepath.Join(destination, "recovered")
	t.Setenv("SAFEGUARD_BORG_BAD_PASSWORD", "yes")
	testsupport.RequireError(t, repo.Restore(id, destination), "repository authentication failed")
	testsupport.RequireMissing(t, recovered)
	testsupport.RequireError(t, repo.Restore("short", destination), "does not belong")
	t.Setenv("SAFEGUARD_BORG_BAD_PASSWORD", "no")
	if err := repo.Restore(id, destination); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(recovered); err != nil || string(raw) != "restored payload\n" {
		t.Fatalf("restored file = %q, %v", raw, err)
	}
	_, err = repo.Inspect(strings.Repeat("b", 64))
	testsupport.RequireError(t, err, "does not belong")
	t.Setenv("SAFEGUARD_BORG_FILES", `{"type":"-","path":"dir/file","isomtime":"invalid"}`)
	_, err = repo.Inspect(id)
	testsupport.RequireError(t, err, "invalid Borg file listing")
	for _, tc := range []struct{ mode, name, id, want string }{
		{"none", repo.archivePrefix(false) + suffix, id, "encrypted"},
		{"repokey", borgRepository{identity: "team:other"}.archivePrefix(false) + suffix, id, "invalid Borg archive inventory"},
		{"repokey", repo.archivePrefix(true) + suffix + ".checkpoint", id, "invalid Borg archive inventory"},
		{"repokey", repo.archivePrefix(false) + suffix, "short", "invalid Borg archive inventory"},
	} {
		setInventory(tc.mode, tc.name, tc.id)
		_, err := repo.Snapshots()
		testsupport.RequireError(t, err, tc.want)
	}
	setInventory("repokey", repo.archivePrefix(false)+"20251304T050607.123456789Z-"+strings.Repeat("A", 26), id)
	_, err = repo.Snapshots()
	testsupport.RequireError(t, err, "invalid Borg archive timestamp")
	t.Setenv("SAFEGUARD_BORG_ARCHIVES", "null")
	_, err = repo.Snapshots()
	testsupport.RequireError(t, err, "invalid Borg archive inventory")
	setInventory("repokey", repo.archivePrefix(true)+suffix+".checkpoint.1", id)
	if got, err := repo.archives(true, false); err != nil || len(got) != 1 || got[0].ID != id {
		t.Fatalf("pending checkpoint = %v, %v", got, err)
	}
}
