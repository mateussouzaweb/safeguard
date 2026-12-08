package repository

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/mateussouzaweb/safeguard/src/internal/yamlutil"
	"go.yaml.in/yaml/v3"
)

const (
	BorgType      = "borg"
	DirectoryType = "directory"
	ResticType    = "restic"
)

type Factory func(directory, passwordFile, identity string) Repository

type Config struct {
	Type      string
	Path      string
	Namespace string
	Password  string
	Retention RetentionPolicy
	open      Factory
}

func ParseConfig(node *yaml.Node, providers map[string]Factory) (Config, error) {
	var settings Config
	values, ok := yamlutil.Fields(node, "type", "path", "namespace", "password", "retention")
	if !ok {
		return settings, errors.New("invalid repository configuration")
	}
	for name, node := range values {
		value, valid := yamlutil.Scalar(node, "!!str")
		if !valid || value == "" || strings.ContainsAny(value, "\x00\r\n") {
			return settings, fmt.Errorf("invalid repository.%s", name)
		}
		switch name {
		case "type":
			settings.Type = value
		case "path":
			settings.Path = value
		case "namespace":
			if !ValidNamespace(value) {
				return settings, errors.New("invalid repository.namespace")
			}
			settings.Namespace = value
		case "password":
			settings.Password = value
		case "retention":
			settings.Retention = RetentionPolicy(value)
			if !settings.Retention.Valid() && settings.Retention != RetainNone {
				return settings, errors.New("invalid repository.retention")
			}
		}
	}
	if settings.Type == "" {
		return settings, errors.New("repository.type is required in safeguard.yml")
	}
	if settings.Namespace == "" {
		return settings, errors.New("repository.namespace is required in safeguard.yml")
	}
	if settings.Type == DirectoryType {
		if settings.Retention != RetainNone {
			return settings, errors.New("directory storage requires repository.retention: none")
		}
		if settings.Password != "" {
			return settings, errors.New("directory storage does not accept repository.password")
		}
	} else if settings.Retention == "" {
		return settings, errors.New("repository.retention is required in safeguard.yml")
	}
	if settings.Type != DirectoryType && settings.Retention == RetainNone {
		return settings, errors.New("repository.retention: none requires directory storage")
	}
	if settings.Path == "" {
		return settings, errors.New("repository.path is required in safeguard.yml")
	}
	settings.open = providers[settings.Type]
	if settings.open == nil {
		return settings, fmt.Errorf("unsupported repository.type %q", settings.Type)
	}
	return settings, nil
}

// Location describes the configured repository location for command logs.
func (config Config) Location() string {
	path := config.Path
	if filepath.IsLocal(path) && !strings.HasPrefix(path, "./") {
		path = "./" + path
	}
	if config.Type == DirectoryType {
		return "directory backup at " + path
	}
	return config.Type + " repository at " + path
}

func (config Config) Open(directory, passwordFile, identity string) Repository {
	return config.open(directory, passwordFile, identity)
}

var namespacePattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

func ValidNamespace(name string) bool {
	return namespacePattern.MatchString(name)
}
