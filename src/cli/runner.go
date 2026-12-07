package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/mateussouzaweb/safeguard/src/operations"
)

// Run executes the backup CLI.
func Run(args []string, output io.Writer) error {
	return runWithInput(args, os.Stdin, output, os.Stderr, nil)
}

func runWithInput(args []string, input io.Reader, output, prompts io.Writer, confirm operations.ConfirmRestore) error {
	const expectedCommand = "expected backup, sync, download, list, inspect, or restore"
	if len(args) == 0 {
		return errors.New(expectedCommand)
	}
	action := args[0]
	syntax := action + " [--project <path>]"
	flags := flag.NewFlagSet(action, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	project := flags.String("project", ".", "project directory")
	var snapshot, destination, remoteID string
	var asJSON bool
	switch action {
	case "backup", "sync", "download", "list":
	case "inspect", "restore":
		syntax += " --snapshot <snapshot-id>"
		flags.StringVar(&snapshot, "snapshot", "", "snapshot ID")
	default:
		return errors.New(expectedCommand)
	}
	if action == "download" {
		syntax += " [--remote <id>]"
		flags.Func("remote", "remote ID", func(value string) error {
			if value == "" {
				return errors.New("remote ID must not be empty")
			}
			remoteID = value
			return nil
		})
	}
	if action == "list" || action == "inspect" {
		syntax += " [--json]"
		flags.BoolVar(&asJSON, "json", false, "output as JSON")
	}
	if action == "restore" {
		syntax += " [--destination <path>]"
		flags.Func("destination", "recovery destination", func(value string) error {
			if value == "" {
				return errors.New("destination path must not be empty")
			}
			destination = value
			return nil
		})
	}
	if err := flags.Parse(args[1:]); err != nil {
		return fmt.Errorf("%s: %w", syntax, err)
	}
	if flags.NArg() != 0 || *project == "" || (flags.Lookup("snapshot") != nil && snapshot == "") {
		return errors.New("expected " + syntax)
	}
	return executeJob(jobRequest{
		Action: action, Project: *project, Destination: destination, Snapshot: snapshot, RemoteID: remoteID, AsJSON: asJSON,
	}, input, output, prompts, confirm)
}
