package remote

import (
	"errors"
	"fmt"

	"github.com/mateussouzaweb/safeguard/src/internal/yamlutil"
	"go.yaml.in/yaml/v3"
)

type Factory func(*yaml.Node) (Remote, error)

type Entry struct {
	ID     string
	Remote Remote
}

func ParseConfig(node *yaml.Node, providers map[string]Factory) ([]Entry, error) {
	if node.Kind != yaml.SequenceNode || node.ShortTag() != "!!seq" {
		return nil, errors.New("remotes must be a list")
	}
	remotes := make([]Entry, 0, len(node.Content))
	ids := make(map[string]bool, len(node.Content))
	for _, item := range node.Content {
		remote, err := parseRemote(item, providers)
		if err != nil {
			return nil, err
		}
		if ids[remote.ID] {
			return nil, fmt.Errorf("duplicate remote ID %q", remote.ID)
		}
		ids[remote.ID] = true
		remotes = append(remotes, remote)
	}
	return remotes, nil
}

func parseRemote(node *yaml.Node, providers map[string]Factory) (Entry, error) {
	if node.Kind != yaml.MappingNode || node.ShortTag() != "!!map" {
		return Entry{}, errors.New("expected a remote provider mapping")
	}
	var id, kind string
	for i := 0; i < len(node.Content); i += 2 {
		key, _ := yamlutil.Scalar(node.Content[i], "!!str")
		switch key {
		case "id":
			id, _ = yamlutil.Scalar(node.Content[i+1], "!!str")
		case "type":
			kind, _ = yamlutil.Scalar(node.Content[i+1], "!!str")
		}
	}
	if !yamlutil.ValidIdentifier(id) {
		return Entry{}, errors.New("remote requires a valid id")
	}
	factory := providers[kind]
	if factory == nil {
		if kind == "" {
			return Entry{}, fmt.Errorf("remote %q requires a valid type", id)
		}
		return Entry{}, fmt.Errorf("remote %q: unsupported type %q", id, kind)
	}
	provider, err := factory(node)
	if err != nil {
		return Entry{}, fmt.Errorf("remote %q: %w", id, err)
	}
	return Entry{ID: id, Remote: provider}, nil
}
