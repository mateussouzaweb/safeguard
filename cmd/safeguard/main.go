package main

import (
	"fmt"
	"os"
	"syscall"

	"github.com/mateussouzaweb/safeguard/src"
)

func main() {
	syscall.Umask(0o077)
	if err := safeguard.Run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
