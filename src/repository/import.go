package repository

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Import stages a transfer under the workspace lock and installs a verified repository.
func (workspace *Workspace) Import(config Config, input io.Reader, prompts io.Writer, fetch func(Mirror) error) error {
	passwordFile, cleanup, err := config.passwordFile(input, prompts)
	if err != nil {
		return err
	}
	defer cleanup()
	backup := workspace.dir
	directory := workspace.repositoryPath()

	if config.Type == DirectoryType {
		directory = backup
		initialized, err := config.Open(directory, passwordFile, "").Initialized()
		if err != nil {
			return err
		}
		if initialized {
			return errors.New("download requires a project without an existing local backup")
		}
	} else if _, err := os.Lstat(directory); err == nil {
		return errors.New("download requires a project without an existing local repository")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	stage, err := os.MkdirTemp(backup, ".download-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	stagedDirectory := filepath.Join(stage, repositoryDirectory)
	if config.Type == DirectoryType {
		stagedDirectory = stage
	}
	stagedRepo := config.Open(stagedDirectory, passwordFile, "")
	mirror := describeMirror(stage, stagedRepo)
	if config.Type == DirectoryType {
		mirror = Mirror{Root: stage, All: true}
	}
	if err := fetch(mirror); err != nil {
		return err
	}
	initialized, err := stagedRepo.Initialized()
	if err != nil {
		return err
	}
	if !initialized {
		return errors.New("downloaded backup is missing an initialized repository")
	}
	settings, err := LoadIdentity(stage, "", config.Namespace, stagedRepo, false)
	if err != nil {
		return err
	}
	stagedRepo = config.Open(stagedDirectory, passwordFile, settings.Identity)
	if downloaded, ok := stagedRepo.(interface{ PrepareDownload() error }); ok {
		if err := downloaded.PrepareDownload(); err != nil {
			return err
		}
	}
	if err := stagedRepo.Verify(); err != nil {
		return err
	}
	snapshots, err := stagedRepo.Snapshots()
	if err != nil {
		return err
	}
	if len(snapshots) == 0 {
		return errors.New("downloaded repository has no completed snapshots for this project")
	}

	// Install the identity first so a visible repository always has its metadata.
	// If an earlier install stopped there, reuse the same identity on retry.
	metadata := filepath.Join(backup, SafeguardFile)
	if config.Type == DirectoryType {
		if _, err = os.Lstat(metadata); errors.Is(err, os.ErrNotExist) {
			err = writeIdentity(metadata, settings)
		} else if err == nil {
			err = os.ErrExist
		}
	} else {
		err = os.Link(filepath.Join(stage, SafeguardFile), metadata)
	}
	if errors.Is(err, os.ErrExist) {
		if info, err := os.Lstat(metadata); err != nil || !info.Mode().IsRegular() {
			return errors.New("download requires a regular safeguard.json file")
		}
		existing, err := LoadIdentity(backup, "", config.Namespace, stagedRepo, false)
		if err != nil {
			return err
		}
		if existing != settings {
			return errors.New("downloaded repository identity differs from safeguard.json")
		}
	} else if err != nil {
		return err
	}
	if installer, ok := config.Open(directory, passwordFile, settings.Identity).(interface{ InstallDownloaded(string) error }); ok {
		return installer.InstallDownloaded(stagedDirectory)
	}
	return os.Rename(stagedDirectory, directory)
}
