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
	fmt.Fprintf(output, "%s [%s] %s %s\n", time.Now().Format(time.RFC3339), action, action, status)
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
	if action == "backup" || action == "sync" || action == "download" {
		logOperationStatus(output, action, "started for "+source)
	}
	if action == "backup" || action == "sync" || action == "download" || action == "restore" {
		defer func() {
			if runErr != nil {
				logOperationStatus(output, action, "failed")
				return
			}
			logOperationStatus(output, action, "finished")
		}()
	}
	cfg, err := readProjectConfig(source)
	if err != nil {
		return err
	}
	workspace, err := repository.LockWorkspace(source, cfg.Repository.Path)
	if err != nil {
		return err
	}
	defer workspace.Close()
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
