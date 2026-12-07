package borg

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/mateussouzaweb/safeguard/src/repository"
)

type borgRepository struct {
	directory, passwordFile, identity string
}

func New(directory, passwordFile, identity string) repository.Repository {
	return borgRepository{directory, passwordFile, identity}
}

func (repo borgRepository) run(cwd string, output io.Writer, args ...string) error {
	password, err := os.Open(repo.passwordFile)
	if err != nil {
		return fmt.Errorf("open Borg passphrase file: %w", err)
	}
	defer password.Close()
	cmd := exec.Command("borg", args...)
	cmd.Dir = cwd
	cmd.ExtraFiles = []*os.File{password}
	for _, entry := range cmd.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "BORG_BASE_DIR", "BORG_CACHE_DIR", "BORG_CONFIG_DIR", "BORG_SECURITY_DIR":
			cmd.Env = append(cmd.Env, entry)
		default:
			if !strings.HasPrefix(key, "BORG_") && key != "TZ" {
				cmd.Env = append(cmd.Env, entry)
			}
		}
	}
	// Borg's JSON timestamps omit the zone. UTC makes them unambiguous.
	// A verified off-site copy moves from staging into its final directory.
	cmd.Env = append(cmd.Env, "TZ=UTC", "BORG_PASSPHRASE_FD=3", "BORG_RELOCATED_REPO_ACCESS_IS_OK=yes")
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = output, &stderr
	if err := cmd.Run(); err != nil {
		diagnostic := "check repository integrity, access, and available disk space"
		message := strings.ToLower(stderr.String())
		switch {
		case errors.Is(err, exec.ErrNotFound):
			diagnostic = "install BorgBackup and ensure borg is on PATH"
		case strings.Contains(message, "passphrase"):
			diagnostic = "repository authentication failed"
		case strings.Contains(message, "no space left"):
			diagnostic = "disk is full"
		case strings.Contains(message, "permission denied"):
			diagnostic = "repository access was denied"
		}
		return fmt.Errorf("borg %s failed: %s (%w)", args[0], diagnostic, err)
	}
	return nil
}

func (repo borgRepository) Initialized() (bool, error) {
	filename := filepath.Join(repo.directory, "config")
	info, err := os.Lstat(filename)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("repository/config must be a regular file")
	}
	raw, err := os.ReadFile(filename)
	if err != nil {
		return false, err
	}
	if !strings.HasPrefix(strings.TrimSpace(string(raw)), "[repository]") {
		return false, errors.New("backup/repository is not a Borg repository")
	}
	return true, nil
}

func (repo borgRepository) Initialize() error {
	if initialized, err := repo.Initialized(); initialized || err != nil {
		return err
	}
	entries, err := os.ReadDir(repo.directory)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(entries) != 0 {
		return errors.New("refusing to initialize a nonempty backup directory")
	}
	return repo.run("", nil, "init", "--encryption=repokey-blake2", repo.directory)
}

func (repo borgRepository) Capture(source string, policy repository.RetentionPolicy) error {
	if !policy.Valid() {
		return errors.New("invalid retention policy")
	}
	if err := repo.clearPending(); err != nil {
		return err
	}
	suffix := time.Now().UTC().Format(archiveTime) + "-" + rand.Text()
	complete, pending := repo.archivePrefix(false)+suffix, repo.archivePrefix(true)+suffix
	if err := repo.run(source, nil, "create", "--files-cache=disabled", repo.location(pending), "."); err != nil {
		return errors.Join(err, repo.clearPending())
	}
	if err := repo.Verify(); err != nil {
		return errors.Join(err, repo.clearPending())
	}
	if err := repo.run("", nil, "rename", repo.location(pending), complete); err != nil {
		return err
	}
	return repo.retain(policy)
}

func (repo borgRepository) Verify() error {
	return repo.run("", nil, "check", "--verify-data", repo.directory)
}

func (repo borgRepository) Restore(id, destination string) error {
	archive, err := repo.completeArchive(id)
	if err != nil {
		return err
	}
	if err := repo.Verify(); err != nil {
		return err
	}
	return repo.run(destination, nil, "extract", repo.location(archive.Name))
}

func (repo borgRepository) TransientPaths() (files, directories []string) {
	return []string{"lock.roster"}, []string{"lock.exclusive"}
}

func (repo borgRepository) archivePrefix(pending bool) string {
	hash := sha256.Sum256([]byte(repo.identity))
	prefix := "safeguard-" + hex.EncodeToString(hash[:]) + "-"
	if pending {
		return prefix + "pending-"
	}
	return prefix + "complete-"
}

func (repo borgRepository) location(name string) string {
	return repo.directory + "::" + name
}
