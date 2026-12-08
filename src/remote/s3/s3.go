package s3

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/mateussouzaweb/safeguard/src/repository"
)

type Remote struct{ Config }

func (destination Remote) Upload(mirror repository.Mirror, output io.Writer) error {
	return destination.transfer("sync", mirror, output)
}

func (destination Remote) Download(mirror repository.Mirror, output io.Writer) error {
	return destination.transfer("download", mirror, output)
}

func (destination Remote) transfer(action string, mirror repository.Mirror, output io.Writer) error {
	remote := ":s3:" + destination.Bucket + "/" + destination.Prefix
	args := []string{"sync", mirror.Root, remote, "--delete-after"}
	if action == "download" {
		args = []string{"copy", remote, mirror.Root}
	}
	provider := "AWS"
	if destination.Endpoint != "" {
		provider = "Other"
	}
	args = append(args, "--config", os.DevNull)
	for _, file := range mirror.ExcludedFiles {
		args = append(args, "--filter", "- /"+file)
	}
	for _, directory := range mirror.ExcludedDirectories {
		args = append(args, "--filter", "- /"+directory+"/**")
	}
	for _, directory := range mirror.Directories {
		args = append(args, "--filter", "+ /"+directory+"/**")
	}
	for _, file := range mirror.Files {
		args = append(args, "--filter", "+ /"+file)
	}
	envAuth := "--s3-env-auth"
	if destination.AccessKey != "" {
		envAuth = "--s3-env-auth=false"
	}
	if !mirror.All {
		args = append(args, "--filter", "- **")
	}
	args = append(args, "--s3-provider", provider, envAuth, "--s3-no-check-bucket",
		"--s3-region", destination.Region, "--s3-endpoint", destination.Endpoint)
	if destination.Profile != "" && destination.AccessKey == "" {
		args = append(args, "--s3-profile", destination.Profile)
	}
	cmd := exec.Command("rclone", args...)
	// The destination and transfer behavior come from Safeguard's config.
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "RCLONE_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	if destination.AccessKey != "" {
		cmd.Env = append(cmd.Env,
			"RCLONE_S3_ACCESS_KEY_ID="+destination.AccessKey,
			"RCLONE_S3_SECRET_ACCESS_KEY="+destination.SecretKey)
	}
	cmd.Stdout, cmd.Stderr = output, output
	fmt.Fprintf(output, "%s [%s] %s transferring s3://%s/%s\n", time.Now().Format(time.RFC3339), action, action, destination.Bucket, destination.Prefix)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("S3 %s failed: %w", action, err)
	}
	fmt.Fprintf(output, "%s [%s] %s transfer completed\n", time.Now().Format(time.RFC3339), action, action)
	return nil
}
