package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/joho/godotenv"
	"github.com/mateussouzaweb/safeguard/src/internal/yamlutil"
	"github.com/mateussouzaweb/safeguard/src/operations"
	"github.com/mateussouzaweb/safeguard/src/remote"
	"github.com/mateussouzaweb/safeguard/src/remote/disk"
	"github.com/mateussouzaweb/safeguard/src/remote/s3"
	"github.com/mateussouzaweb/safeguard/src/repository"
	"github.com/mateussouzaweb/safeguard/src/repository/borg"
	"github.com/mateussouzaweb/safeguard/src/repository/directory"
	"github.com/mateussouzaweb/safeguard/src/repository/restic"
	"go.yaml.in/yaml/v3"
)

type projectConfig struct {
	Repository      repository.Config
	Backup, Restore operations.Operation
	Remotes         []remote.Entry
}

type envLookup func(string) (string, bool)

var credentialReference = regexp.MustCompile(`\$\$|\$\{[a-zA-Z_][a-zA-Z0-9_]*\}`)

func parseConfiguration(source string, lookup envLookup) (projectConfig, error) {
	invalid := errors.New("invalid safeguard.yml")
	var doc, extra yaml.Node
	decoder := yaml.NewDecoder(strings.NewReader(source))
	if decoder.Decode(&doc) != nil || len(doc.Content) != 1 || decoder.Decode(&extra) != io.EOF {
		return projectConfig{}, invalid
	}
	root, ok := yamlutil.Fields(doc.Content[0], "version", "repository", "backup", "restore", "remotes")
	if !ok {
		return projectConfig{}, invalid
	}
	var version float64
	versionNode := root["version"]
	if versionNode == nil || versionNode.Kind != yaml.ScalarNode ||
		(versionNode.ShortTag() != "!!int" && versionNode.ShortTag() != "!!float") ||
		versionNode.Decode(&version) != nil || version != 1 {
		return projectConfig{}, invalid
	}
	if root["repository"] == nil {
		return projectConfig{}, errors.New("repository is required in safeguard.yml")
	}
	if err := resolveCredentialFields(root["repository"], lookup, "password"); err != nil {
		return projectConfig{}, fmt.Errorf("repository: %w", err)
	}
	settings, err := repository.ParseConfig(root["repository"], map[string]repository.Factory{
		repository.BorgType:      borg.New,
		repository.DirectoryType: directory.New,
		repository.ResticType:    restic.New,
	})
	if err != nil {
		return projectConfig{}, err
	}
	backup, err := operations.ParseConfig(root["backup"], "capture")
	if err != nil {
		return projectConfig{}, fmt.Errorf("backup: %w", err)
	}
	restore, err := operations.ParseConfig(root["restore"], "restore")
	if err != nil {
		return projectConfig{}, fmt.Errorf("restore: %w", err)
	}
	result := projectConfig{Repository: settings, Backup: backup, Restore: restore}
	if node := root["remotes"]; node != nil {
		parseS3 := func(node *yaml.Node) (remote.Remote, error) {
			if err := resolveCredentialFields(node, lookup, "accessKey", "secretKey"); err != nil {
				return nil, err
			}
			return s3.ParseConfig(node)
		}
		remotes, err := remote.ParseConfig(node, map[string]remote.Factory{"s3": parseS3, "disk": disk.ParseConfig})
		if err != nil {
			return projectConfig{}, err
		}
		result.Remotes = remotes
	}
	return result, nil
}

func resolveCredentialFields(node *yaml.Node, lookup envLookup, fields ...string) error {
	if node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(node.Content); i += 2 {
		key, _ := yamlutil.Scalar(node.Content[i], "!!str")
		valueNode := node.Content[i+1]
		value, isString := yamlutil.Scalar(valueNode, "!!str")
		if !isString || !slices.Contains(fields, key) {
			continue
		}
		var missing string
		resolved := credentialReference.ReplaceAllStringFunc(value, func(reference string) string {
			if reference == "$$" {
				return "$"
			}
			name := reference[2 : len(reference)-1]
			value, _ := lookup(name)
			if value == "" && missing == "" {
				missing = name
			}
			return value
		})
		if missing != "" {
			return fmt.Errorf("%s requires a nonempty environment variable %s", key, missing)
		}
		valueNode.Value = resolved
	}
	return nil
}

func readProjectConfig(directory string) (projectConfig, error) {
	raw, err := os.ReadFile(filepath.Join(directory, "safeguard.yml"))
	if err != nil {
		return projectConfig{}, err
	}
	var values map[string]string
	envFile, err := os.Open(filepath.Join(directory, ".env"))
	if err == nil {
		defer envFile.Close()
		values, err = godotenv.Parse(envFile)
		if err != nil {
			return projectConfig{}, errors.New("could not parse project .env")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return projectConfig{}, err
	}
	return parseConfiguration(string(raw), func(name string) (string, bool) {
		if value, found := os.LookupEnv(name); found {
			return value, true
		}
		value, found := values[name]
		return value, found
	})
}
