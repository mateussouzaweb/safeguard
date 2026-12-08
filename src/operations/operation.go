package operations

import "strings"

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
