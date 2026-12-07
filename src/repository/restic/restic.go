package restic

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mateussouzaweb/safeguard/src/repository"
)

type resticRepository struct{ directory, passwordFile, identity string }

func New(directory, passwordFile, identity string) repository.Repository {
	return resticRepository{directory, passwordFile, identity}
}

var fullSnapshotID = regexp.MustCompile(`^[0-9a-f]{64}$`)
var reportedSnapshotID = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

func (repo resticRepository) run(cwd string, output io.Writer, args ...string) error {
	cmd := exec.Command("restic", append([]string{"--repo", repo.directory, "--password-file", repo.passwordFile}, args...)...)
	cmd.Dir = cwd
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = output, &stderr
	if err := cmd.Run(); err != nil {
		diagnostic := "check repository access and available disk space"
		message := strings.ToLower(stderr.String())
		switch {
		case strings.Contains(message, "no space left on device"):
			diagnostic = "disk is full"
		case strings.Contains(message, "wrong password"), strings.Contains(message, "no key found"):
			diagnostic = "repository authentication failed"
		case strings.Contains(message, "permission denied"):
			diagnostic = "repository access was denied"
		}
		return fmt.Errorf("restic %s failed: %s", args[0], diagnostic)
	}
	return nil
}

func (repo resticRepository) Initialized() (bool, error) {
	info, err := os.Stat(filepath.Join(repo.directory, "config"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("repository/config must be a regular file")
	}
	return true, nil
}

func (repo resticRepository) Initialize() error {
	if initialized, err := repo.Initialized(); initialized || err != nil {
		return err
	}
	entries, err := os.ReadDir(repo.directory)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(entries) != 0 {
		return errors.New("refusing to initialize a nonempty backup directory")
	}
	if err := os.MkdirAll(repo.directory, 0o700); err != nil {
		return err
	}
	return repo.run("", nil, "init")
}

func (repo resticRepository) snapshotRecords(args ...string) ([]repository.SnapshotEntry, error) {
	var output bytes.Buffer
	if err := repo.run("", &output, append([]string{"snapshots", "--json"}, args...)...); err != nil {
		return nil, err
	}
	var records []repository.SnapshotEntry
	if err := json.Unmarshal(output.Bytes(), &records); err != nil || records == nil {
		return nil, errors.New("invalid snapshot inventory")
	}
	return records, nil
}

func (repo resticRepository) inventory(tag string) ([]repository.SnapshotEntry, error) {
	records, err := repo.snapshotRecords("--tag", repo.identity+","+tag)
	if err != nil {
		return nil, err
	}
	result := make([]repository.SnapshotEntry, 0, len(records))
	for _, record := range records {
		if !fullSnapshotID.MatchString(record.ID) || !slices.Contains(record.Tags, repo.identity) ||
			!slices.Contains(record.Tags, tag) || (tag == "complete" && record.Time == nil) {
			return nil, fmt.Errorf("invalid %s snapshot inventory", tag)
		}
		result = append(result, record)
	}
	return result, nil
}

func (repo resticRepository) clearPending() error {
	entries, err := repo.inventory("pending")
	if err != nil || len(entries) == 0 {
		return err
	}
	args := []string{"forget"}
	for _, entry := range entries {
		args = append(args, entry.ID)
	}
	return repo.run("", nil, append(args, "--prune")...)
}

func (repo resticRepository) Capture(source string, policy repository.RetentionPolicy) error {
	if err := repo.clearPending(); err != nil {
		return err
	}
	var output bytes.Buffer
	if err := repo.run(source, &output, "backup", "--json", "--tag", repo.identity, "--tag", "pending", "."); err != nil {
		return errors.Join(err, repo.clearPending())
	}
	decoder := json.NewDecoder(&output)
	var id string
	found := false
	for {
		var event struct {
			Type string `json:"message_type"`
			ID   string `json:"snapshot_id"`
		}
		if err := decoder.Decode(&event); err != nil {
			if err == io.EOF {
				break
			}
			return errors.New("invalid restic backup output")
		}
		if event.Type == "summary" && !found {
			id, found = event.ID, true
		}
	}
	if !reportedSnapshotID.MatchString(id) {
		return errors.New("restic did not report a snapshot")
	}
	if err := repo.Verify(); err != nil {
		if repo.clearPending() != nil {
			return errors.New("backup verification failed and the pending snapshot could not be removed")
		}
		return err
	}
	if err := repo.run("", nil, "tag", "--remove", "pending", "--add", "complete", id); err != nil {
		return err
	}
	args := []string{"forget", "--tag", repo.identity + ",complete", "--group-by", ""}
	switch policy {
	case repository.RetainLastThree:
		args = append(args, "--keep-last", "3")
	case repository.RetainDailyWeekly:
		args = append(args, "--keep-daily", "7", "--keep-weekly", "4")
	case repository.RetainAll:
		return nil
	default:
		return errors.New("invalid retention policy")
	}
	return repo.run("", nil, append(args, "--prune")...)
}

func (repo resticRepository) completeSnapshot(id string) (repository.SnapshotEntry, error) {
	const invalid = "snapshot does not belong to this participant"
	if !fullSnapshotID.MatchString(id) {
		return repository.SnapshotEntry{}, errors.New(invalid)
	}
	entries, err := repo.inventory("complete")
	if err != nil {
		return repository.SnapshotEntry{}, err
	}
	for _, entry := range entries {
		if entry.ID == id {
			return entry, nil
		}
	}
	return repository.SnapshotEntry{}, errors.New(invalid)
}

func (repo resticRepository) Restore(id, destination string) error {
	if _, err := repo.completeSnapshot(id); err != nil {
		return err
	}
	if err := repo.Verify(); err != nil {
		return err
	}
	return repo.run("", nil, "restore", id, "--target", destination)
}

func (repo resticRepository) Verify() error {
	return repo.run("", nil, "check", "--read-data")
}

func (repo resticRepository) Snapshots() ([]repository.SnapshotEntry, error) {
	return repo.inventory("complete")
}

func (repo resticRepository) TransientPaths() (files, directories []string) {
	return nil, []string{"locks"}
}

func (repo resticRepository) Inspect(id string) (repository.SnapshotInspection, error) {
	snapshot, err := repo.completeSnapshot(id)
	if err != nil {
		return repository.SnapshotInspection{}, err
	}

	var raw bytes.Buffer
	if err := repo.run("", &raw, "stats", "--json", "--mode", "restore-size", id); err != nil {
		return repository.SnapshotInspection{}, err
	}
	var stats struct {
		Size  *uint64 `json:"total_size"`
		Count uint64  `json:"total_file_count"`
	}
	if err := json.Unmarshal(raw.Bytes(), &stats); err != nil || stats.Size == nil {
		return repository.SnapshotInspection{}, errors.New("invalid restic restore statistics")
	}

	raw.Reset()
	if err := repo.run("", &raw, "ls", "--json", id); err != nil {
		return repository.SnapshotInspection{}, err
	}

	report := repository.SnapshotInspection{
		Snapshot: snapshot,
		Restore:  repository.RestoreStatistics{Size: stats.Size, Count: stats.Count},
		Files:    []repository.InspectedFile{},
	}
	decoder := json.NewDecoder(&raw)
	hasSnapshot := false
	for {
		var node struct {
			MessageType string      `json:"message_type"`
			StructType  string      `json:"struct_type"`
			Type        string      `json:"type"`
			Path        string      `json:"path"`
			Mode        os.FileMode `json:"mode"`
			UID         uint32      `json:"uid"`
			GID         uint32      `json:"gid"`
			Size        uint64      `json:"size"`
			Modified    *time.Time  `json:"mtime"`
		}
		if err := decoder.Decode(&node); err != nil {
			if err == io.EOF {
				break
			}
			return repository.SnapshotInspection{}, errors.New("invalid restic file listing")
		}
		switch cmp.Or(node.MessageType, node.StructType) {
		case "snapshot":
			hasSnapshot = true
		case "node":
			if node.Path == "" || node.Type == "" {
				return repository.SnapshotInspection{}, errors.New("invalid restic file listing")
			}
			file := repository.InspectedFile{
				Type: node.Type, Path: node.Path, Permissions: node.Mode.String(),
				UID: node.UID, GID: node.GID, Modified: node.Modified,
			}
			if node.Type == "file" {
				file.Size = &node.Size
			}
			report.Files = append(report.Files, file)
		}
	}
	if !hasSnapshot {
		return repository.SnapshotInspection{}, errors.New("invalid restic file listing")
	}
	return report, nil
}
