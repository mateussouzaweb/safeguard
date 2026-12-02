package safeguard

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

func safePath(root, relative string, writing bool) (string, error) {
	if !relativeArtifact(relative) {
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

func runCompose(project string, args []string, input, output string) error {
	cmd := exec.Command("docker", append([]string{"compose"}, args...)...)
	cmd.Dir = project
	if input != "" {
		file, err := os.Open(input)
		if err != nil {
			return err
		}
		defer file.Close()
		cmd.Stdin = file
	}
	var outputFile *os.File
	if output != "" {
		var err error
		outputFile, err = os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		defer outputFile.Close()
		cmd.Stdout = outputFile
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("Docker Compose %s failed (%w); check the service and Docker logs", args[0], err)
	}
	if outputFile != nil {
		info, err := outputFile.Stat()
		if err != nil {
			return err
		}
		if info.Size() == 0 {
			return errors.New("backup operation produced an empty artifact")
		}
	}
	return nil
}

func checkArchive(file string, empty bool) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	reader := tar.NewReader(f)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return nil
		}
		if empty {
			if err != nil || header.Typeflag != tar.TypeDir || (header.Name != "." && header.Name != "./") {
				return errors.New("recovery volume must be empty")
			}
		} else if err != nil ||
			(header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeDir) ||
			strings.HasPrefix(header.Name, "/") || slices.Contains(strings.Split(header.Name, "/"), "..") {
			return errors.New("volume archive contains unsafe or invalid entries")
		}
	}
}

func validateRestoreArtifacts(steps []step, artifacts string) error {
	for _, operation := range steps {
		artifact := operation.Artifact
		if operation.Type == "compose-exec" {
			artifact = operation.CommandInput
		}
		if artifact == "" {
			continue
		}
		filename, err := safePath(artifacts, artifact, false)
		if err != nil {
			return err
		}
		info, err := os.Stat(filename)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return errors.New("recovery artifact is missing or empty")
		}
		if operation.Type == "compose-copy" {
			if err := checkArchive(filename, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func executeSteps(steps []step, project, artifacts, mode string) error {
	for _, operation := range steps {
		if err := executeStep(operation, project, artifacts, mode); err != nil {
			return err
		}
	}
	return nil
}

func executeStep(s step, project, artifacts, mode string) error {
	if s.Direction != "" && s.Direction != mode {
		return errors.New("operation direction does not match job")
	}
	docker := func(args ...string) error { return runCompose(project, args, "", "") }
	serviceExec := func(args []string) []string {
		return append([]string{"exec", "-T", s.Service}, args...)
	}
	switch s.Type {
	case "compose-exec":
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
		return runCompose(project, serviceExec(s.Command), input, output)
	case "compose-control":
		if mode != "restore" {
			return errors.New("backup must not stop hosted services")
		}
		if s.Action == "stop" {
			return docker("stop", s.Service)
		}
		return docker("up", "-d", "--force-recreate", "--no-deps", s.Service)
	case "compose-run":
		if mode != "restore" {
			return errors.New("temporary service runs are restricted to recovery")
		}
		args := append([]string{"run", "--rm", "--no-deps"}, s.Options...)
		return docker(append(append(args, s.Service), s.Command...)...)
	}
	artifact, err := safePath(artifacts, s.Artifact, mode == "capture")
	if err != nil {
		return err
	}
	container := s.Service + ":" + s.ContainerPath
	switch s.Type {
	case "compose-copy":
		if mode == "capture" {
			if err := runCompose(project, []string{"cp", container, "-"}, "", artifact); err != nil {
				return err
			}
			return checkArchive(artifact, false)
		}
		directory, err := os.MkdirTemp("", "backup-volume-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(directory)
		contents := filepath.Join(directory, "contents.tar")
		if err := runCompose(project, []string{"cp", container, "-"}, "", contents); err != nil {
			return err
		}
		if err := checkArchive(contents, true); err != nil {
			return err
		}
		return runCompose(project, []string{"cp", "-", container}, artifact, "")
	case "compose-file", "compose-temp-file":
		transfer := func() error {
			if mode == "capture" {
				return docker("cp", container, artifact)
			}
			return docker("cp", artifact, container)
		}
		if s.Type == "compose-file" {
			return transfer()
		}
		err := func() error {
			if mode == "capture" {
				if err := docker(serviceExec(s.Command)...); err != nil {
					return err
				}
			}
			if err := transfer(); err != nil {
				return err
			}
			if mode == "restore" {
				return docker(serviceExec(s.Command)...)
			}
			return nil
		}()
		if cleanup := docker(serviceExec([]string{"rm", "-f", s.ContainerPath})...); cleanup != nil {
			return cleanup
		}
		return err
	case "project-file":
		projectFile, err := safePath(project, s.Path, mode == "restore")
		if err != nil {
			return err
		}
		if mode == "capture" {
			return copyProjectFile(projectFile, artifact, false)
		}
		return copyProjectFile(artifact, projectFile, s.Replace)
	default:
		return errors.New("unknown backup operation")
	}
}

func copyProjectFile(source, target string, replace bool) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("project file must be a regular file")
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if replace {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	output, err := os.OpenFile(target, flags, 0o600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(output, input)
	return errors.Join(copyErr, output.Chmod(0o600), output.Close())
}
