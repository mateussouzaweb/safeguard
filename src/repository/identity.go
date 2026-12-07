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

var repositoryIdentityPattern = regexp.MustCompile(`^([a-zA-Z0-9_.-]+:[a-zA-Z0-9_.-]+|safeguard-[A-Z2-7]{26,})$`)

// LoadIdentity runs under the project lock.
func LoadIdentity(backup, participant, namespace string, repo Repository, creating bool) (Identity, error) {
	filename := filepath.Join(backup, identityFilename)
	raw, err := os.ReadFile(filename)
	if err == nil {
		var settings Identity
		if json.Unmarshal(raw, &settings) != nil || !repositoryIdentityPattern.MatchString(settings.Identity) {
			return Identity{}, errors.New("invalid backup/safeguard.json")
		}
		if settings.Namespace != "" && settings.Namespace != namespace {
			return Identity{}, errors.New("repository.namespace does not match backup/safeguard.json")
		}
		if settings.Namespace == "" {
			if previous, _, namespaced := strings.Cut(settings.Identity, ":"); namespaced && previous != namespace {
				return Identity{}, errors.New("repository.namespace does not match the saved repository identity")
			}
			settings.Namespace = namespace
			return settings, writeIdentity(filename, settings)
		}
		return settings, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return Identity{}, err
	}

	if !creating {
		return Identity{}, errors.New("existing repository requires backup/safeguard.json")
	}
	initialized, err := repo.Initialized()
	if err != nil {
		return Identity{}, err
	}
	if initialized {
		return Identity{}, errors.New("existing repository requires backup/safeguard.json")
	}
	if !ValidNamespace(participant) {
		return Identity{}, errors.New("project directory name is invalid for a configured namespace")
	}
	settings := Identity{Identity: namespace + ":" + participant, Namespace: namespace}
	return settings, writeIdentity(filename, settings)
}

func writeIdentity(filename string, settings Identity) error {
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
