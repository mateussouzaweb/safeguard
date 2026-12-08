package remote

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/mateussouzaweb/safeguard/src/repository"
)

// Sync runs while Safeguard holds the project lock.
func Sync(remotes []Entry, workspace *repository.Workspace, repo repository.Repository, output io.Writer) error {
	if len(remotes) == 0 {
		return nil
	}
	mirror, err := workspace.MirrorSource(repo)
	if err != nil {
		return err
	}
	defer mirror.Close()
	var failures []error
	for _, remote := range remotes {
		fmt.Fprintf(output, "%s [sync] sync uploading to remote %s\n", time.Now().Format(time.RFC3339), remote.ID)
		if err := remote.Remote.Upload(mirror, output); err != nil {
			failures = append(failures, fmt.Errorf("remote %q: %w", remote.ID, err))
		}
	}
	return errors.Join(failures...)
}

func SyncExisting(remotes []Entry, workspace *repository.Workspace, config repository.Config, input io.Reader, output, prompts io.Writer) error {
	if len(remotes) == 0 {
		return errors.New("at least one remote is required for sync")
	}
	session, err := workspace.Open(config, false, input, prompts)
	if err != nil {
		return err
	}
	defer session.Close()

	repo := session.Repository
	snapshots, err := repo.Snapshots()
	if err != nil {
		return err
	}
	if len(snapshots) == 0 {
		return errors.New("sync requires at least one completed local snapshot")
	}
	if err := repo.Verify(); err != nil {
		return err
	}
	return Sync(remotes, workspace, repo, output)
}

func Download(remotes []Entry, id string, workspace *repository.Workspace, config repository.Config, input io.Reader, output, prompts io.Writer) error {
	if len(remotes) == 0 {
		return errors.New("at least one remote is required for download")
	}
	selected, err := Select(remotes, id)
	if err != nil {
		return err
	}
	return workspace.Import(config, input, prompts, func(mirror repository.Mirror) error {
		return selected.Download(mirror, output)
	})
}
