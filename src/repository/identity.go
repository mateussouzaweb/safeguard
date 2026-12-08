package repository

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type Identity struct {
	Identity  string `json:"identity"`
	Namespace string `json:"namespace"`
}

const SafeguardFile = "safeguard.json"

type safeguardMetadata struct {
	Identity
	Capture json.RawMessage `json:"capture,omitempty"`
}

func ReadCaptureMetadata(root string) (json.RawMessage, error) {
	metadata, err := readMetadata(filepath.Join(root, SafeguardFile))
	if err != nil {
		return nil, err
	}
	return metadata.Capture, nil
}

func WriteCaptureMetadata(root, identity string, capture json.RawMessage) error {
	filename := filepath.Join(root, SafeguardFile)
	metadata, err := readMetadata(filename)
	if err != nil {
		return err
	}
	if identity != metadata.Identity.Identity || !repositoryIdentityPattern.MatchString(identity) {
		return errors.New("backup metadata identity does not match safeguard.json")
	}
	metadata.Capture = capture
	return writeMetadata(filename, metadata)
}

func readMetadata(filename string) (safeguardMetadata, error) {
	var metadata safeguardMetadata
	info, err := os.Lstat(filename)
	if err != nil {
		return metadata, err
	}
	if !info.Mode().IsRegular() {
		return metadata, errors.New("safeguard.json must be a regular file")
	}
	raw, err := os.ReadFile(filename)
	if err != nil {
		return metadata, err
	}
	if err := json.Unmarshal(raw, &metadata); err != nil {
		return metadata, errors.New("invalid safeguard.json")
	}
	return metadata, nil
}

var repositoryIdentityPattern = regexp.MustCompile(`^([a-zA-Z0-9_.-]+:[a-zA-Z0-9_.-]+|safeguard-[A-Z2-7]{26,})$`)

// LoadIdentity runs under the project lock.
func LoadIdentity(backup, participant, namespace string, repo Repository, creating bool) (Identity, error) {
	filename := filepath.Join(backup, SafeguardFile)
	metadata, err := readMetadata(filename)
	if err == nil {
		settings := metadata.Identity
		if !repositoryIdentityPattern.MatchString(settings.Identity) {
			return Identity{}, errors.New("invalid safeguard.json")
		}
		if settings.Namespace != "" && settings.Namespace != namespace {
			return Identity{}, errors.New("repository.namespace does not match safeguard.json")
		}
		if settings.Namespace == "" {
			if previous, _, namespaced := strings.Cut(settings.Identity, ":"); namespaced && previous != namespace {
				return Identity{}, errors.New("repository.namespace does not match the saved repository identity")
			}
			settings.Namespace = namespace
			metadata.Identity = settings
			return settings, writeMetadata(filename, metadata)
		}
		return settings, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return Identity{}, err
	}

	if !creating {
		return Identity{}, errors.New("existing repository requires safeguard.json")
	}
	initialized, err := repo.Initialized()
	if err != nil {
		return Identity{}, err
	}
	if initialized {
		return Identity{}, errors.New("existing repository requires safeguard.json")
	}
	if !ValidNamespace(participant) {
		return Identity{}, errors.New("project directory name is invalid for a configured namespace")
	}
	settings := Identity{Identity: namespace + ":" + participant, Namespace: namespace}
	return settings, writeIdentity(filename, settings)
}

func writeIdentity(filename string, settings Identity) error {
	return writeMetadata(filename, safeguardMetadata{Identity: settings})
}

func writeMetadata(filename string, settings safeguardMetadata) error {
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
