package cli

import (
	"fmt"
	"io"
	"time"

	"github.com/mateussouzaweb/safeguard/src/operations"
	"github.com/mateussouzaweb/safeguard/src/operations/host"
	"github.com/mateussouzaweb/safeguard/src/remote"
	"github.com/mateussouzaweb/safeguard/src/repository"
)

func logOperationStatus(output io.Writer, action, status string) {
	fmt.Fprintf(output, "%s [%s] %s\n", time.Now().Format(time.RFC3339), action, status)
}

type jobRequest struct {
	Action, Project, Destination, Snapshot, RemoteID string
	AsJSON                                           bool
}

func executeJob(request jobRequest, input io.Reader, output, prompts io.Writer, confirm operations.ConfirmRestore) (runErr error) {
	action, destination := request.Action, request.Destination
	if destination == "" {
		destination = request.Project
	}
	source, err := host.RealPath(request.Project)
	if err != nil {
		return err
	}
	logStart := action == "backup" || action == "sync" || action == "download"
	if logStart || action == "restore" {
		defer func() {
			if runErr != nil {
				logOperationStatus(output, action, action+" failed")
				return
			}
			logOperationStatus(output, action, action+" finished")
		}()
	}
	cfg, err := readProjectConfig(source)
	if action == "inspect" || action == "restore" {
		if request.Snapshot == "" {
			switch {
			case err != nil:
				return fmt.Errorf("could not determine whether --snapshot is required: %w", err)
			case cfg.Repository.Type == repository.DirectoryType:
				request.Snapshot = repository.CurrentBackup
			default:
				return fmt.Errorf("%s requires --snapshot <snapshot-id>", action)
			}
		}
	}
	if err != nil {
		return err
	}
	workspace, err := repository.LockWorkspace(source, cfg.Repository.Path)
	if err != nil {
		return err
	}
	defer workspace.Close()
	if logStart {
		logOperationStatus(output, action, action+" started for "+source)
		logOperationStatus(output, action, cfg.Repository.Location())
	}
	switch action {
	case "list":
		return workspace.List(cfg.Repository, input, output, prompts, request.AsJSON)
	case "inspect":
		return workspace.Inspect(cfg.Repository, request.Snapshot, input, output, prompts, request.AsJSON)
	case "download":
		return remote.Download(cfg.Remotes, request.RemoteID, workspace, cfg.Repository, input, output, prompts)
	case "sync":
		return remote.SyncExisting(cfg.Remotes, workspace, cfg.Repository, input, output, prompts)
	}
	session, err := workspace.Open(cfg.Repository, action == "backup", input, prompts)
	if err != nil {
		return err
	}
	defer session.Close()

	switch action {
	case "backup":
		if err := operations.Capture(source, cfg.Backup, cfg.Restore, session, cfg.Repository.Retention, output); err != nil {
			return err
		}
		return remote.Sync(cfg.Remotes, workspace, session.Repository, output)
	default:
		return operations.Restore(source, request.Snapshot, destination, cfg.Restore, session, output, confirm)
	}
}
