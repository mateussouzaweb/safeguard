package main

import (
	"fmt"
	"os"
	"os/exec"
)

func main() {
	version := os.Getenv("SAFEGUARD_VERSION")
	if version == "" {
		version = "development"
	}
	if err := os.MkdirAll("bin", 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		target := "bin/safeguard-" + arch
		cmd := exec.Command("go", "build", "-buildvcs=false", "-trimpath",
			"-ldflags", "-X main.version="+version, "-o", target, "./cmd/safeguard")
		cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "Build %s: %v\n", target, err)
			os.Exit(1)
		}
	}
}
