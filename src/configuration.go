package safeguard

import (
	"bufio"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type retentionPolicy string

const (
	retainAll         retentionPolicy = "none"
	retainLastThree   retentionPolicy = "last-three"
	retainDailyWeekly retentionPolicy = "daily-weekly"
)

func (policy retentionPolicy) valid() bool {
	return policy == retainAll || policy == retainLastThree || policy == retainDailyWeekly
}

type repositorySettings struct {
	Identity  string          `json:"identity"`
	Retention retentionPolicy `json:"retention"`
}

var repositoryIdentityPattern = regexp.MustCompile(`^([a-zA-Z0-9_.-]+:[a-zA-Z0-9_.-]+|safeguard-[A-Z2-7]{26,})$`)

func passwordPath(input io.Reader, configured string) (string, func(), error) {
	if configured == "" {
		line, err := bufio.NewReader(input).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", nil, fmt.Errorf("read backup password from stdin: %w", err)
		}
		configured = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if configured == "" || strings.ContainsAny(configured, "\x00\r\n") {
			return "", nil, errors.New("provide a backup password in backup.yml or via stdin")
		}
	}
	file, err := os.CreateTemp("", "safeguard-password-")
	if err != nil {
		return "", nil, err
	}
	filename := file.Name()
	cleanup := func() { _ = os.Remove(filename) }
	if _, err := io.WriteString(file, configured+"\n"); err != nil {
		_ = file.Close()
		cleanup()
		return "", nil, err
	}
	if err := file.Close(); err != nil {
		cleanup()
		return "", nil, err
	}
	return filename, cleanup, nil
}

// loadSettings runs under the project lock. Older repositories retain their
// snapshot tag and retention policy when the sidecar is first written.
func loadSettings(backup, participant, namespace string, repo repository, creating bool) (repositorySettings, error) {
	filename := filepath.Join(backup, "safeguard.json")
	raw, err := os.ReadFile(filename)
	if err == nil {
		var settings repositorySettings
		if json.Unmarshal(raw, &settings) != nil || !repositoryIdentityPattern.MatchString(settings.Identity) || !settings.Retention.valid() {
			return repositorySettings{}, errors.New("invalid backup/safeguard.json")
		}
		return settings, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return repositorySettings{}, err
	}

	_, err = os.Stat(filepath.Join(repo.directory, "config"))
	var settings repositorySettings
	switch {
	case err == nil:
		if !participantPattern.MatchString(namespace) || !participantPattern.MatchString(participant) {
			return settings, errors.New("existing repository has no backup/safeguard.json; set the original namespace in backup.yml to adopt it")
		}
		settings = repositorySettings{Identity: namespace + ":" + participant, Retention: retainLastThree}
		if err := repo.verifyLegacyIdentity(settings.Identity); err != nil {
			return repositorySettings{}, err
		}
	case !errors.Is(err, os.ErrNotExist):
		return settings, err
	case !creating:
		return settings, nil
	default:
		settings = repositorySettings{Retention: retainAll}
		if namespace == "" {
			settings.Identity = "safeguard-" + rand.Text()
		} else {
			if !participantPattern.MatchString(participant) {
				return settings, errors.New("project directory name is invalid for a configured namespace")
			}
			settings.Identity = namespace + ":" + participant
		}
	}
	return settings, writeSettings(filename, settings)
}

func (repo repository) verifyLegacyIdentity(identity string) error {
	records, err := repo.snapshotRecords()
	if err != nil {
		return err
	}
	for _, record := range records {
		if !slices.Contains(record.Tags, identity) ||
			(!slices.Contains(record.Tags, "pending") && !slices.Contains(record.Tags, "complete")) {
			return fmt.Errorf("repository snapshots do not match legacy identity %q", identity)
		}
	}
	return nil
}

func writeSettings(filename string, settings repositorySettings) error {
	file, err := os.CreateTemp(filepath.Dir(filename), ".safeguard-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := errors.Join(json.NewEncoder(file).Encode(settings), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filename)
}
