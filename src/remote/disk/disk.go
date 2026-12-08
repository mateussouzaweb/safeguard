package disk

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/mateussouzaweb/safeguard/src/internal/yamlutil"
	"github.com/mateussouzaweb/safeguard/src/remote"
	"github.com/mateussouzaweb/safeguard/src/repository"
	"go.yaml.in/yaml/v3"
)

type diskRemote struct {
	path string
}

func ParseConfig(node *yaml.Node) (remote.Remote, error) {
	values, ok := yamlutil.Fields(node, "id", "type", "path")
	if !ok {
		return nil, errors.New("invalid disk remote")
	}
	path, ok := yamlutil.Scalar(values["path"], "!!str")
	if !ok || !filepath.IsAbs(path) || strings.ContainsAny(path, "\x00\r\n") {
		return nil, errors.New("remote.path must be an absolute directory path")
	}
	path = filepath.Clean(path)
	if path == string(filepath.Separator) {
		return nil, errors.New("remote.path must point to a dedicated backup directory")
	}
	return diskRemote{path: path}, nil
}

func (destination diskRemote) Upload(mirror repository.Mirror, output io.Writer) error {
	return destination.transfer(mirror, output, true)
}

func (destination diskRemote) Download(mirror repository.Mirror, output io.Writer) error {
	return destination.transfer(mirror, output, false)
}

func (destination diskRemote) transfer(mirror repository.Mirror, output io.Writer, upload bool) error {
	diskPath, err := filepath.EvalSymlinks(destination.path)
	if err != nil {
		return fmt.Errorf("resolve disk remote path: %w", err)
	}
	info, err := os.Stat(diskPath)
	if err != nil {
		return fmt.Errorf("read disk remote path: %w", err)
	}
	if !info.IsDir() || diskPath == string(filepath.Separator) {
		return errors.New("disk remote requires an existing dedicated backup directory")
	}
	local, err := filepath.EvalSymlinks(mirror.Root)
	if err != nil {
		return fmt.Errorf("resolve local backup path: %w", err)
	}
	backup, err := filepath.EvalSymlinks(mirror.BackupRoot())
	if err != nil {
		return err
	}
	if contains(diskPath, backup) || contains(backup, diskPath) {
		return errors.New("disk remote overlaps the local backup directory")
	}

	source, target := diskPath, local
	args := []string{"--recursive", "--times", "--omit-dir-times", "--checksum"}
	if upload {
		source, target = local, diskPath
		args = append(args, "--delete-after")
	}
	for _, file := range mirror.ExcludedFiles {
		args = append(args, "--filter", "- /"+file)
	}
	for _, directory := range mirror.ExcludedDirectories {
		args = append(args, "--filter", "- /"+directory+"/***")
	}
	for _, directory := range mirror.Directories {
		args = append(args, "--filter", "+ /"+directory+"/***")
	}
	for _, file := range mirror.Files {
		args = append(args, "--filter", "+ /"+file)
	}
	if !mirror.All {
		args = append(args, "--filter", "- *")
	}
	args = append(args, "--", source+"/", target+"/")

	cmd := exec.Command("rsync", args...)
	cmd.Stdout, cmd.Stderr = output, output
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("disk remote rsync failed: %w", err)
	}
	return nil
}

func contains(parent, child string) bool {
	relative, err := filepath.Rel(parent, child)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
