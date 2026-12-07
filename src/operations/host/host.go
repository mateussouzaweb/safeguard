package host

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

func Run(project string, command []string, input, output string) error {
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Dir = project
	if err := RunCommand(cmd, input, output); err != nil {
		return fmt.Errorf("host command %q failed: %w", command[0], err)
	}
	return nil
}

func SystemdService(project, action, service string) error {
	return Run(project, []string{"systemctl", action, "--", service}, "", "")
}

func WalkPath(source string, visit func(string, fs.FileInfo) error) error {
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

func CopyPath(source, target string) error {
	if ContainsPath(source, target) {
		return errors.New("copy destination is inside the source")
	}
	return WalkPath(source, func(path string, info fs.FileInfo) error {
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		destination := filepath.Join(target, relative)
		if !info.IsDir() {
			return CopyFile(path, destination, false)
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

func TransferCompressed(project, path, artifact, mode string) error {
	if mode == "capture" {
		if ContainsPath(path, artifact) {
			return errors.New("compressed artifact would be inside its source")
		}
		command := []string{"tar", "-czf", "-", "-C", filepath.Dir(path), "./" + filepath.Base(path)}
		if err := Run(project, command, "", artifact); err != nil {
			return err
		}
		return CheckArchive(artifact, false, true)
	}

	staging, err := os.MkdirTemp("", "safeguard-extract-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	source, err := ExtractArchive(project, artifact, staging, true)
	if err != nil {
		return err
	}
	return CopyPath(source, path)
}

func ExtractArchive(project, artifact, staging string, compressed bool) (string, error) {
	if err := CheckArchive(artifact, false, compressed); err != nil {
		return "", err
	}
	flags := "-xf"
	if compressed {
		flags = "-xzf"
	}
	command := []string{"tar", flags, "-", "-o", "--no-same-permissions", "-C", staging}
	if err := Run(project, command, artifact, ""); err != nil {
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

func RunCommand(cmd *exec.Cmd, input, output string) error {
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

func CheckArchive(file string, empty, compressed bool) error {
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

func CopyFile(source, target string, replace bool) error {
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

func ContainsPath(parent, child string) bool {
	relative, err := filepath.Rel(parent, child)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
}

func RealPath(filename string) (string, error) {
	absolute, err := filepath.Abs(filename)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}
