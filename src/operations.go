package safeguard

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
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
	if err := runCommand(cmd, input, output); err != nil {
		return fmt.Errorf("Docker Compose %s failed (%w); check the service and Docker logs", args[0], err)
	}
	return nil
}

func runCommand(cmd *exec.Cmd, input, output string) error {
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
		return err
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

func checkArchive(file string, empty, compressed bool) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	var stream io.Reader = f
	if compressed {
		gzipReader, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer gzipReader.Close()
		stream = gzipReader
	}
	reader := tar.NewReader(stream)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			if compressed {
				_, err := io.Copy(io.Discard, stream)
				return err
			}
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
			if err := walkHostPath(filename, func(string, os.FileInfo) error { return nil }); err != nil {
				return err
			}
			continue
		}
		info, err := os.Stat(filename)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return errors.New("recovery artifact is missing or empty")
		}
		if operation.Action == "compress" {
			if err := checkArchive(filename, false, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func executeSteps(steps []step, project, artifacts, mode string, output io.Writer, confirm func(string) error) error {
	job := "backup"
	if mode == "restore" {
		job = "restore"
	}
	for _, operation := range steps {
		logStatus := func(status string) {
			fmt.Fprintf(output, "%s [%s] - step %s: %s\n", time.Now().Format(time.RFC3339), job, status, operation.ID)
		}
		if confirm != nil {
			prompt := fmt.Sprintf("run recovery step %q (%s %s)?", operation.ID, operation.Context, operation.Action)
			if err := confirm(prompt); err != nil {
				return fmt.Errorf("step %q: %w", operation.ID, err)
			}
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

func executeStep(s step, project, artifacts, mode string) error {
	if s.Direction != "" && s.Direction != mode {
		return errors.New("operation direction does not match job")
	}
	docker := func(args ...string) error { return runCompose(project, args, "", "") }
	serviceExec := func(args []string) []string {
		return append([]string{"exec", "-T", s.Service}, args...)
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
			return runHost(project, s.Command, input, output)
		}
		return runCompose(project, serviceExec(s.Command), input, output)
	case "start", "stop":
		if s.Context == "systemd" {
			return runHost(project, []string{"systemctl", s.Action, "--", s.Service}, "", "")
		}
		return docker(s.Action, s.Service)
	case "run":
		args := append([]string{"run", "--rm", "--no-deps"}, s.Options...)
		return docker(append(append(args, s.Service), s.Command...)...)
	}
	artifact, err := safePath(artifacts, s.Artifact, mode == "capture")
	if err != nil {
		return err
	}
	if s.Context == "compose" {
		return transferCompose(s, project, artifact, mode)
	}
	path, err := safePath(project, s.Path, mode == "restore")
	if err != nil {
		return err
	}
	if s.Action == "compress" {
		return transferCompressed(project, path, artifact, mode)
	}
	if mode == "capture" {
		return copyHostPath(path, artifact)
	}
	if s.Replace {
		info, err := os.Lstat(artifact)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return copyProjectFile(artifact, path, true)
		}
	}
	return copyHostPath(artifact, path)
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
