package operations

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/mateussouzaweb/safeguard/src/internal/yamlutil"
	"go.yaml.in/yaml/v3"
)

func stringList(node *yaml.Node, arguments bool) ([]string, bool) {
	if node == nil || node.Kind != yaml.SequenceNode || node.ShortTag() != "!!seq" {
		return nil, false
	}
	result := make([]string, 0, len(node.Content))
	for _, item := range node.Content {
		value, ok := yamlutil.Scalar(item, "!!str")
		if !ok || (arguments && strings.ContainsRune(value, 0)) {
			return nil, false
		}
		result = append(result, value)
	}
	return result, true
}

func ParseConfig(node *yaml.Node, direction string) (Operation, error) {
	invalid := errors.New("expected limitations and a nonempty list of steps")
	if node == nil {
		return Operation{}, invalid
	}
	values, ok := yamlutil.Fields(node, "limitations", "steps")
	if !ok {
		return Operation{}, invalid
	}
	limitations, ok := stringList(values["limitations"], false)
	steps := values["steps"]
	if !ok || steps == nil || steps.Kind != yaml.SequenceNode || steps.ShortTag() != "!!seq" || len(steps.Content) == 0 {
		return Operation{}, invalid
	}
	result := Operation{Limitations: limitations}
	ids := make(map[string]bool, len(steps.Content))
	for _, node := range steps.Content {
		operation, err := parseStep(node)
		if err != nil {
			return Operation{}, err
		}
		if operation.Direction != "" && operation.Direction != direction {
			return Operation{}, fmt.Errorf("step %q must use direction %q", operation.ID, direction)
		}
		if ids[operation.ID] {
			return Operation{}, fmt.Errorf("duplicate step ID %q", operation.ID)
		}
		ids[operation.ID] = true
		result.Steps = append(result.Steps, operation)
	}
	return result, nil
}

var stepFields = map[string]map[string][]string{
	"host": {
		"exec":     {"command", "input", "output"},
		"copy":     {"path", "artifact", "direction", "replace"},
		"compress": {"path", "artifact", "direction"},
	},
	"systemd": {
		"start": {"service"},
		"stop":  {"service"},
	},
	"compose": {
		"exec":     {"service", "command", "input", "output"},
		"run":      {"service", "command", "options"},
		"copy":     {"service", "path", "artifact", "direction"},
		"compress": {"service", "path", "artifact", "direction"},
		"start":    {"service"},
		"stop":     {"service"},
	},
}

func parseStep(node *yaml.Node) (Step, error) {
	if node.Kind != yaml.MappingNode {
		return Step{}, errors.New("invalid backup step")
	}
	context := "host"
	var action string
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		switch key.Value {
		case "context":
			context, _ = yamlutil.Scalar(value, "!!str")
		case "action":
			action, _ = yamlutil.Scalar(value, "!!str")
		}
	}
	allowed, exists := stepFields[context][action]
	if !exists {
		return Step{}, fmt.Errorf("unsupported action %q in context %q", action, context)
	}
	invalid := fmt.Errorf("invalid %s %s step", context, action)
	values, ok := yamlutil.Fields(node, append(slices.Clone(allowed), "id", "context", "action")...)
	if !ok {
		return Step{}, invalid
	}
	id, ok := yamlutil.Scalar(values["id"], "!!str")
	if !ok || !yamlutil.ValidIdentifier(id) {
		return Step{}, fmt.Errorf("%s step requires a valid id", action)
	}
	result := Step{ID: id, Context: context, Action: action}
	for key, target := range map[string]*string{
		"service": &result.Service, "input": &result.CommandInput, "output": &result.CommandOutput,
		"artifact": &result.Artifact, "direction": &result.Direction,
		"path": &result.Path,
	} {
		if field := values[key]; field != nil {
			value, valid := yamlutil.Scalar(field, "!!str")
			if !valid {
				return Step{}, invalid
			}
			*target = value
		}
	}
	if slices.Contains(allowed, "service") && !yamlutil.ValidIdentifier(result.Service) {
		return Step{}, invalid
	}
	if slices.Contains(allowed, "direction") && result.Direction != "capture" && result.Direction != "restore" {
		return Step{}, invalid
	}
	if slices.Contains(allowed, "artifact") && !ValidArtifactPath(result.Artifact) {
		return Step{}, invalid
	}
	if slices.Contains(allowed, "command") {
		result.Command, ok = stringList(values["command"], true)
		if !ok || len(result.Command) == 0 || result.Command[0] == "" {
			return Step{}, invalid
		}
	}
	if slices.Contains(allowed, "path") {
		if context == "host" && !ValidArtifactPath(result.Path) {
			return Step{}, invalid
		}
		if context == "compose" {
			if !strings.HasPrefix(result.Path, "/") || path.Clean(result.Path) == "/" ||
				slices.Contains(strings.Split(result.Path, "/"), "..") || strings.ContainsRune(result.Path, 0) {
				return Step{}, invalid
			}
			result.Path = path.Clean(result.Path)
		}
	}
	if (values["input"] != nil && !ValidArtifactPath(result.CommandInput)) ||
		(values["output"] != nil && !ValidArtifactPath(result.CommandOutput)) {
		return Step{}, invalid
	}
	if values["options"] != nil {
		result.Options, ok = stringList(values["options"], true)
		if !ok {
			return Step{}, invalid
		}
	}
	if field := values["replace"]; field != nil {
		value, valid := yamlutil.Scalar(field, "!!bool")
		if !valid || result.Direction != "restore" {
			return Step{}, invalid
		}
		result.Replace = strings.EqualFold(value, "true")
	}

	return result, nil
}
