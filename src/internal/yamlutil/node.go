package yamlutil

import (
	"regexp"
	"slices"

	"go.yaml.in/yaml/v3"
)

// Fields accepts only the specified keys and rejects duplicates.
func Fields(node *yaml.Node, allowed ...string) (map[string]*yaml.Node, bool) {
	if node.Kind != yaml.MappingNode || node.ShortTag() != "!!map" {
		return nil, false
	}
	result := make(map[string]*yaml.Node)
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str" || !slices.Contains(allowed, key.Value) || result[key.Value] != nil {
			return nil, false
		}
		result[key.Value] = value
	}
	return result, true
}

func Scalar(node *yaml.Node, tag string) (string, bool) {
	if node == nil || node.Kind != yaml.ScalarNode || node.ShortTag() != tag {
		return "", false
	}
	return node.Value, true
}

var identifierPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

func ValidIdentifier(id string) bool {
	return identifierPattern.MatchString(id)
}
