package operations

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mateussouzaweb/safeguard/src/operations/docker"
	"github.com/mateussouzaweb/safeguard/src/operations/host"
)

func safePath(root, relative string, writing bool) (string, error) {
	if !ValidArtifactPath(relative) {
		return "", errors.New("invalid relative path")
	}
	current, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	parts := strings.Split(relative, "/")
	for i, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		switch {
		case err == nil:
			if info.Mode()&os.ModeSymlink != 0 {
				return "", errors.New("symbolic links are not supported")
			}
		case !errors.Is(err, os.ErrNotExist):
			return "", err
		case i < len(parts)-1:
			if !writing {
				return "", errors.New("path does not exist")
			}
			if err := os.Mkdir(current, 0o700); err != nil {
				return "", err
			}
		}
	}
	return current, nil
}

func ValidateRestoreArtifacts(steps []Step, artifacts string) error {
	for _, operation := range steps {
		artifact := operation.Artifact
		if operation.Action == "exec" {
			artifact = operation.CommandInput
		}
		if artifact == "" {
			continue
		}
		filename, err := safePath(artifacts, artifact, false)
		if err != nil {
			return err
		}
		if operation.Action == "copy" {
			if err := host.WalkPath(filename, func(string, os.FileInfo) error { return nil }); err != nil {
				return err
			}
			continue
		}
		info, err := os.Stat(filename)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return errors.New("recovery artifact is missing or empty")
		}
		if operation.Action == "compress" {
			if err := host.CheckArchive(filename, false, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func ExecuteSteps(steps []Step, project, artifacts, mode string, output io.Writer) error {
	job := "backup"
	if mode == "restore" {
		job = "restore"
	}
	for _, operation := range steps {
		logStatus := func(status string) {
			fmt.Fprintf(output, "%s [%s] step %s: %s\n", time.Now().Format(time.RFC3339), job, status, operation.ID)
		}
		logStatus("started")
		if err := executeStep(operation, project, artifacts, mode); err != nil {
			logStatus("failed")
			return fmt.Errorf("step %q: %w", operation.ID, err)
		}
		logStatus("completed")
	}
	return nil
}

func executeStep(s Step, project, artifacts, mode string) error {
	if s.Direction != "" && s.Direction != mode {
		return errors.New("operation direction does not match job")
	}
	switch s.Action {
	case "exec":
		var input, output string
		var err error
		if s.CommandInput != "" {
			input, err = safePath(artifacts, s.CommandInput, false)
			if err != nil {
				return err
			}
		}
		if s.CommandOutput != "" {
			output, err = safePath(artifacts, s.CommandOutput, true)
			if err != nil {
				return err
			}
		}
		if s.Context != "compose" {
			return host.Run(project, s.Command, input, output)
		}
		return docker.Exec(project, s.Service, s.Command, input, output)
	case "start", "stop":
		if s.Context == "systemd" {
			return host.SystemdService(project, s.Action, s.Service)
		}
		return docker.Service(project, s.Action, s.Service)
	case "run":
		return docker.Run(project, s.Service, s.Options, s.Command)
	}
	artifact, err := safePath(artifacts, s.Artifact, mode == "capture")
	if err != nil {
		return err
	}
	if s.Context == "compose" {
		return docker.Transfer(project, s.Service, s.Path, artifact, mode, s.Action == "compress")
	}
	path, err := safePath(project, s.Path, mode == "restore")
	if err != nil {
		return err
	}
	if s.Action == "compress" {
		return host.TransferCompressed(project, path, artifact, mode)
	}
	if mode == "capture" {
		return host.CopyPath(path, artifact)
	}
	if s.Replace {
		info, err := os.Lstat(artifact)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return host.CopyFile(artifact, path, true)
		}
	}
	return host.CopyPath(artifact, path)
}
