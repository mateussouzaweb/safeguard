package main

import (
	"fmt"
	"io"
	"os"
	"syscall"

	"github.com/mateussouzaweb/safeguard/src"
)

// Set by the release build using the Go linker.
var version = "dev"

const usage = `Usage:
  safeguard create <project>
  safeguard list <project>
  safeguard restore <project> <snapshot-id> <destination>
  safeguard -h | --help
  safeguard -v | --version

Commands:
  create   Capture and verify a backup snapshot.
  list     Print completed snapshots as JSON.
  restore  Restore a snapshot into an isolated destination.

Backup commands require BACKUP_NAMESPACE and BACKUP_PASSWORD_FILE.
BACKUP_HOST_ID_FILE defaults to /run/host-machine-id.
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
	return safeguard.Run(args, output)
}

func main() {
	syscall.Umask(0o077)
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
