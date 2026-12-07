package repository

import "path/filepath"

const (
	repositoryDirectory = "repository"
	identityFilename    = "safeguard.json"
)

// Mirror describes the selected paths to transfer relative to Root.
type Mirror struct {
	Root                                                   string
	Files, Directories, ExcludedFiles, ExcludedDirectories []string
}

func describeMirror(root string, repo Repository) Mirror {
	mirror := Mirror{
		Root:        root,
		Files:       []string{identityFilename},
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
