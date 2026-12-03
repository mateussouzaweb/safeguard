package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	safeguard "github.com/mateussouzaweb/safeguard/src"
)

// Set by the release build using the Go linker.
var version = "development"

const usage = `Usage:
  safeguard backup [--project <path>]
  safeguard list [--project <path>]
  safeguard inspect [--project <path>] --snapshot <snapshot-id>
  safeguard restore [--project <path>] --snapshot <snapshot-id> [--destination <path>]
  safeguard -h | --help
  safeguard -v | --version

The project defaults to the current directory.

Commands:
  backup   Capture and verify a backup snapshot.
  list     Print completed snapshots as JSON.
  inspect  Show snapshot metadata, restore statistics, and files.
  restore  Restore a snapshot. The destination defaults to the project directory.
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
	args := os.Args[1:]

	// Docker Compose exec bypasses the image entrypoint. The command symlinks
	// invoke this binary as backup, list, or restore.
	switch command := filepath.Base(os.Args[0]); command {
	case "backup", "list", "restore":
		args = append([]string{command}, args...)
	}

	if err := run(args, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
