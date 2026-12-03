package safeguard

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type retentionPolicy string

const (
	retainAll         retentionPolicy = "all"
	retainLastThree   retentionPolicy = "last-three"
	retainDailyWeekly retentionPolicy = "daily-weekly"
)

func (policy retentionPolicy) valid() bool {
	return policy == retainAll || policy == retainLastThree || policy == retainDailyWeekly
}

type repositorySettings struct {
	Identity  string `json:"identity"`
	Namespace string `json:"namespace"`
}

var repositoryIdentityPattern = regexp.MustCompile(`^([a-zA-Z0-9_.-]+:[a-zA-Z0-9_.-]+|safeguard-[A-Z2-7]{26,})$`)

func passwordPath(input io.Reader, prompts io.Writer, configured string) (string, func(), error) {
	if configured == "" {
		if _, err := fmt.Fprint(prompts, "Enter backup repository password: "); err != nil {
			return "", nil, fmt.Errorf("write password prompt: %w", err)
		}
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

// loadSettings runs under the project lock.
func loadSettings(backup, participant, namespace string, repo repository, creating bool) (repositorySettings, error) {
	filename := filepath.Join(backup, "safeguard.json")
	raw, err := os.ReadFile(filename)
	if err == nil {
		var settings repositorySettings
		if json.Unmarshal(raw, &settings) != nil || !repositoryIdentityPattern.MatchString(settings.Identity) {
			return repositorySettings{}, errors.New("invalid backup/safeguard.json")
		}
		if settings.Namespace != "" && settings.Namespace != namespace {
			return repositorySettings{}, errors.New("settings.namespace does not match backup/safeguard.json")
		}
		if settings.Namespace == "" {
			if previous, _, namespaced := strings.Cut(settings.Identity, ":"); namespaced && previous != namespace {
				return repositorySettings{}, errors.New("settings.namespace does not match the saved repository identity")
			}
			settings.Namespace = namespace
			return settings, writeSettings(filename, settings)
		}
		return settings, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return repositorySettings{}, err
	}

	if !creating {
		return repositorySettings{}, errors.New("existing repository requires backup/safeguard.json")
	}
	_, err = os.Stat(filepath.Join(repo.directory, "config"))
	if err == nil {
		return repositorySettings{}, errors.New("existing repository requires backup/safeguard.json")
	}
	if !errors.Is(err, os.ErrNotExist) {
		return repositorySettings{}, err
	}
	if !participantPattern.MatchString(participant) {
		return repositorySettings{}, errors.New("project directory name is invalid for a configured namespace")
	}
	settings := repositorySettings{Identity: namespace + ":" + participant, Namespace: namespace}
	return settings, writeSettings(filename, settings)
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
