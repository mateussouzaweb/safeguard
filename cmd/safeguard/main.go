package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/mateussouzaweb/safeguard/src/cli"
)

// Set by the release build using the Go linker.
var version = "development"

const usage = `Usage:
  safeguard backup [--project <path>]
  safeguard sync [--project <path>]
  safeguard download [--project <path>] [--remote <remote-id>]
  safeguard list [--project <path>] [--json]
  safeguard inspect [--project <path>] --snapshot <snapshot-id> [--json]
  safeguard restore [--project <path>] --snapshot <snapshot-id> [--destination <path>]
  safeguard -h | --help
  safeguard -v | --version

The project defaults to the current directory.

Commands:
  backup    Capture and verify a backup snapshot.
  sync      Retry uploading the local repository to the configured S3 destination.
  download  Download and verify the configured S3 repository so you can restore locally.
  list      Show completed snapshots.
  inspect   Show snapshot metadata, restore statistics, and files.
  restore   Restore a snapshot. The destination defaults to the project directory.
`

func run(args []string, output io.Writer) error {
	if len(args) == 0 {
		_, err := io.WriteString(output, usage)
		return err
	}
	switch args[0] {
	case "-h", "--help":
		_, err := io.WriteString(output, usage)
		return err
	case "-v", "--version":
		_, err := fmt.Fprintln(output, "safeguard", version)
		return err
	}
	return cli.Run(args, output)
}

func main() {
	syscall.Umask(0o077)
	args := os.Args[1:]

	// Docker Compose exec bypasses the image entrypoint. The command symlinks
	// invoke this binary as backup, sync, download, list, inspect, or restore.
	switch command := filepath.Base(os.Args[0]); command {
	case "backup", "sync", "download", "list", "inspect", "restore":
		args = append([]string{command}, args...)
	}

	if err := run(args, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
