package main

import (
	"fmt"
	"io"
	"os"
	"syscall"

	safeguard "github.com/mateussouzaweb/safeguard/src"
)

// Set by the release build using the Go linker.
var version = "1.0.0"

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

Put settings in backup.yml and restore steps in restore.yml.
If backup.yml has no password, Safeguard reads one line from stdin.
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
