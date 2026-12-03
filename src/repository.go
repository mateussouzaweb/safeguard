package safeguard

import (
	"bytes"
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
)

type repository struct{ directory, passwordFile, identity string }

type snapshotEntry struct {
	ID       string           `json:"id"`
	Time     *time.Time       `json:"time"`
	Hostname string           `json:"hostname,omitempty"`
	Paths    []string         `json:"paths,omitempty"`
	Tags     []string         `json:"tags,omitempty"`
	Summary  *snapshotSummary `json:"summary,omitempty"`
}

type snapshotSummary struct {
	TotalFiles *uint64 `json:"total_files_processed,omitempty"`
	TotalBytes *uint64 `json:"total_bytes_processed,omitempty"`
}

var fullSnapshotID = regexp.MustCompile(`^[0-9a-f]{64}$`)
var reportedSnapshotID = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

func (repo repository) run(cwd string, output io.Writer, args ...string) error {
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

func (repo repository) initialize() error {
	if _, err := os.Stat(filepath.Join(repo.directory, "config")); err == nil {
		return nil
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

func (repo repository) snapshotRecords(args ...string) ([]snapshotEntry, error) {
	var output bytes.Buffer
	if err := repo.run("", &output, append([]string{"snapshots", "--json"}, args...)...); err != nil {
		return nil, err
	}
	var records []snapshotEntry
	if err := json.Unmarshal(output.Bytes(), &records); err != nil || records == nil {
		return nil, errors.New("invalid snapshot inventory")
	}
	return records, nil
}

func (repo repository) inventory(tag string) ([]snapshotEntry, error) {
	records, err := repo.snapshotRecords("--tag", repo.identity+","+tag)
	if err != nil {
		return nil, err
	}
	result := make([]snapshotEntry, 0, len(records))
	for _, record := range records {
		if !fullSnapshotID.MatchString(record.ID) || !slices.Contains(record.Tags, repo.identity) ||
			!slices.Contains(record.Tags, tag) || (tag == "complete" && record.Time == nil) {
			return nil, fmt.Errorf("invalid %s snapshot inventory", tag)
		}
		result = append(result, record)
	}
	return result, nil
}

func (repo repository) clearPending() error {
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

func (repo repository) capture(source string, policy retentionPolicy) error {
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
	if err := repo.run("", nil, "check", "--read-data"); err != nil {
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
	case retainLastThree:
		args = append(args, "--keep-last", "3")
	case retainDailyWeekly:
		args = append(args, "--keep-daily", "7", "--keep-weekly", "4")
	case retainAll:
		return nil
	default:
		return errors.New("invalid retention policy")
	}
	return repo.run("", nil, append(args, "--prune")...)
}

func (repo repository) requireCompleteSnapshot(id string) error {
	const invalid = "snapshot does not belong to this participant"
	if !fullSnapshotID.MatchString(id) {
		return errors.New(invalid)
	}
	entries, err := repo.inventory("complete")
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(entries, func(entry snapshotEntry) bool { return entry.ID == id }) {
		return errors.New(invalid)
	}
	return nil
}

func (repo repository) inspect(id string, output io.Writer) error {
	if err := repo.requireCompleteSnapshot(id); err != nil {
		return err
	}
	sections := []struct {
		heading string
		args    []string
	}{
		{"Snapshot metadata", []string{"cat", "snapshot", id}},
		{"Restore statistics", []string{"stats", "--mode", "restore-size", id}},
		{"Files and directories", []string{"ls", "--long", id}},
	}
	for i, section := range sections {
		if i > 0 {
			if _, err := fmt.Fprintln(output); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintln(output, section.heading); err != nil {
			return err
		}
		if err := repo.run("", output, section.args...); err != nil {
			return err
		}
	}
	return nil
}

func (repo repository) restore(id, destination string) error {
	if err := repo.requireCompleteSnapshot(id); err != nil {
		return err
	}
	if err := repo.run("", nil, "check", "--read-data"); err != nil {
		return err
	}
	return repo.run("", nil, "restore", id, "--target", destination)
}
