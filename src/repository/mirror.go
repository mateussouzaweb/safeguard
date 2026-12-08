package repository

import (
	"os"
	"path/filepath"
)

const (
	repositoryDirectory = "repository"
)

// Mirror describes the selected paths to transfer relative to Root.
type Mirror struct {
	Root                                                   string
	All                                                    bool
	workspace                                              string
	Files, Directories, ExcludedFiles, ExcludedDirectories []string
}

// BackupRoot is the workspace path used for overlap checks.
func (mirror Mirror) BackupRoot() string {
	if mirror.workspace != "" {
		return mirror.workspace
	}
	return mirror.Root
}

func (mirror Mirror) Close() {
	if mirror.workspace != "" {
		_ = os.RemoveAll(mirror.Root)
	}
}

func describeMirror(root string, repo Repository) Mirror {
	mirror := Mirror{
		Root:        root,
		Files:       []string{SafeguardFile},
		Directories: []string{repositoryDirectory},
	}
	files, directories := repo.TransientPaths()
	for _, file := range files {
		mirror.ExcludedFiles = append(mirror.ExcludedFiles, filepath.ToSlash(filepath.Join(repositoryDirectory, file)))
	}
	for _, directory := range directories {
		mirror.ExcludedDirectories = append(mirror.ExcludedDirectories, filepath.ToSlash(filepath.Join(repositoryDirectory, directory)))
	}
	return mirror
}
