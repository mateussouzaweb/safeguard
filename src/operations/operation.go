package operations

import (
	"slices"
	"strings"
)

type Operation struct {
	Limitations []string
	Steps       []Step
}

type Step struct {
	ID, Context, Action, Service, CommandInput, CommandOutput string
	Artifact, Direction, Path                                 string
	Command, Options                                          []string
	Replace                                                   bool
}

func ValidArtifactPath(value string) bool {
	if strings.ContainsRune(value, 0) {
		return false
	}
	for _, part := range strings.Split(value, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func ServiceNames(operations ...Operation) []string {
	names := map[string]bool{}
	for _, operation := range operations {
		for _, step := range operation.Steps {
			if step.Context == "compose" {
				names[step.Service] = true
			}
		}
	}
	result := make([]string, 0, len(names))
	for name := range names {
		result = append(result, name)
	}
	slices.Sort(result)
	return result
}
