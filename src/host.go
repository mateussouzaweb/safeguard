package safeguard

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
)

func runHost(project string, command []string, input, output string) error {
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Dir = project
	if err := runCommand(cmd, input, output); err != nil {
		return fmt.Errorf("host command %q failed: %w", command[0], err)
	}
	return nil
}

func walkHostPath(source string, visit func(string, fs.FileInfo) error) error {
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("%q must be a regular file or directory", path)
		}
		return visit(path, info)
	})
}

func copyHostPath(source, target string) error {
	if inside(source, target) {
		return errors.New("copy destination is inside the source")
	}
	return walkHostPath(source, func(path string, info fs.FileInfo) error {
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		destination := filepath.Join(target, relative)
		if !info.IsDir() {
			return copyProjectFile(path, destination, false)
		}
		if relative == "." {
			entries, err := os.ReadDir(destination)
			if err == nil {
				if len(entries) != 0 {
					return errors.New("copy destination directory must be empty")
				}
				return nil
			}
			if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		return os.Mkdir(destination, 0o700)
	})
}

func transferCompressed(project, path, artifact, mode string) error {
	if mode == "capture" {
		if inside(path, artifact) {
			return errors.New("compressed artifact would be inside its source")
		}
		command := []string{"tar", "-czf", "-", "-C", filepath.Dir(path), "./" + filepath.Base(path)}
		if err := runHost(project, command, "", artifact); err != nil {
			return err
		}
		return checkArchive(artifact, false, true)
	}

	staging, err := os.MkdirTemp("", "safeguard-extract-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	source, err := extractArchive(project, artifact, staging, true)
	if err != nil {
		return err
	}
	return copyHostPath(source, path)
}

func extractArchive(project, artifact, staging string, compressed bool) (string, error) {
	if err := checkArchive(artifact, false, compressed); err != nil {
		return "", err
	}
	flags := "-xf"
	if compressed {
		flags = "-xzf"
	}
	command := []string{"tar", flags, "-", "-o", "--no-same-permissions", "-C", staging}
	if err := runHost(project, command, artifact, ""); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(staging)
	if err != nil {
		return "", err
	}
	if len(entries) != 1 {
		return "", errors.New("archive must contain exactly one root file or directory")
	}
	return filepath.Join(staging, entries[0].Name()), nil
}
