package safeguard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

type manifest struct {
	Version      int               `json:"version"`
	Identity     string            `json:"identity"`
	Daemon       string            `json:"daemon"`
	Host         string            `json:"host"`
	Limitations  []string          `json:"limitations"`
	RecoveryHash string            `json:"recoveryHash"`
	Images       map[string]string `json:"images"`
	ImageIDs     map[string]string `json:"imageIds"`
}

const manifestFile = ".backup-manifest.json"

var participantPattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)
var hostPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

func readIdentities(configuredHost string, readHostFile func(string) ([]byte, error)) (daemon, host string, err error) {
	docker, err := dockerProject("").output("info", "--format", "{{.ID}}")
	daemon = strings.TrimSpace(string(docker))
	if err != nil || daemon == "" {
		return "", "", errors.New("cannot identify Docker daemon")
	}
	if configuredHost != "" {
		return daemon, configuredHost, nil
	}
	raw, err := readHostID(readHostFile)
	host = strings.TrimSpace(string(raw))
	if err != nil || !hostPattern.MatchString(host) {
		return "", "", errors.New("cannot identify backup host")
	}
	return daemon, host, nil
}

func realPath(filename string) (string, error) {
	absolute, err := filepath.Abs(filename)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

func readDefinition(project, name string) (definition, string, error) {
	raw, err := os.ReadFile(filepath.Join(project, name))
	if err != nil {
		return definition{}, "", err
	}
	parsed, err := parseDefinition(string(raw))
	if err == nil && name != "backup.yml" && parsed.Settings != nil {
		return definition{}, "", errors.New("settings are only supported in backup.yml")
	}
	hash := sha256.Sum256(raw)
	return parsed, hex.EncodeToString(hash[:]), err
}

func readRestoreDefinition(project string) (definition, string, error) {
	parsed, hash, err := readDefinition(project, "restore.yml")
	return parsed, hash, err
}

func readHostID(readFile func(string) ([]byte, error)) ([]byte, error) {
	raw, err := readFile("/run/host-machine-id")
	if errors.Is(err, os.ErrNotExist) {
		return readFile("/etc/machine-id")
	}
	return raw, err
}

// Run executes the backup CLI.
func Run(args []string, output io.Writer) error {
	return runWithInput(args, os.Stdin, output, os.ReadFile)
}

func runWithInput(args []string, input io.Reader, output io.Writer, readHostFile func(string) ([]byte, error)) error {
	if len(args) == 0 {
		return errors.New("expected create, list, or restore")
	}
	action := args[0]
	switch action {
	case "create", "list":
		if len(args) != 2 || args[1] == "" {
			return errors.New("expected " + action + " <project>")
		}
	case "restore":
		if len(args) != 4 || args[1] == "" || args[2] == "" || args[3] == "" {
			return errors.New("expected restore <project> <snapshot-id> <destination>")
		}
	default:
		return errors.New("expected create, list, or restore")
	}
	source, err := realPath(args[1])
	if err != nil {
		return err
	}
	backup := filepath.Join(source, "backup")
	info, err := os.Lstat(backup)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		return errors.New("backup path must not be a symlink")
	}
	if err := os.MkdirAll(backup, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(backup, ".runner-lock"), os.O_CREATE|os.O_RDONLY|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("backup operation failed or is already running")
	}
	backupDefinition, _, err := readDefinition(source, "backup.yml")
	if err != nil && (action == "create" || !errors.Is(err, os.ErrNotExist)) {
		return err
	}
	var config backupSettings
	if backupDefinition.Settings != nil {
		config = *backupDefinition.Settings
	}
	repo := repository{directory: filepath.Join(backup, "repository")}
	if action != "create" {
		if _, err := os.Stat(filepath.Join(repo.directory, "config")); errors.Is(err, os.ErrNotExist) {
			if action == "list" {
				return json.NewEncoder(output).Encode([]snapshotEntry{})
			}
			return errors.New("backup repository has not been initialized")
		} else if err != nil {
			return err
		}
	}
	password, cleanup, err := passwordPath(input, config.Password)
	if err != nil {
		return err
	}
	defer cleanup()
	repo.passwordFile = password
	settings, err := loadSettings(backup, filepath.Base(source), config.Namespace, repo, action == "create")
	if err != nil {
		return err
	}
	repo.identity = settings.Identity
	policy := config.Retention
	if policy == "" {
		policy = settings.Retention
	}
	switch action {
	case "create":
		return capture(source, backupDefinition, readHostFile, repo, policy)
	case "list":
		entries, err := repo.inventory("complete")
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(entries)
	default:
		return restore(source, args[2], args[3], config.Host, readHostFile, repo)
	}
}

func capture(source string, backup definition, readHostFile func(string) ([]byte, error), repo repository, policy retentionPolicy) error {
	recovery, hash, err := readRestoreDefinition(source)
	if err != nil {
		return err
	}
	project := dockerProject(source)
	services := serviceNames(backup, recovery)
	config, err := project.config(services)
	if err != nil {
		return err
	}
	images, err := configuredImages(config, services)
	if err != nil {
		return err
	}
	actual, err := project.actualImages(services)
	if err != nil {
		return err
	}
	resolved, err := project.resolvedImages(services, images)
	if err != nil {
		return err
	}
	if !matchImages(services, actual, resolved) {
		return errors.New("running and configured service images differ")
	}
	temporary, err := os.MkdirTemp("", "backup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	if err := executeSteps(backup.Steps, source, temporary, "capture"); err != nil {
		return err
	}
	var configuredHost string
	if backup.Settings != nil {
		configuredHost = backup.Settings.Host
	}
	daemon, host, err := readIdentities(configuredHost, readHostFile)
	if err != nil {
		return err
	}
	record := manifest{
		Version: 1, Identity: repo.identity, Daemon: daemon, Host: host,
		Limitations: backup.Limitations, RecoveryHash: hash, Images: images, ImageIDs: actual,
	}
	file, err := os.OpenFile(filepath.Join(temporary, manifestFile), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := errors.Join(json.NewEncoder(file).Encode(record), file.Close()); err != nil {
		return err
	}
	if err := repo.initialize(); err != nil {
		return err
	}
	return repo.capture(temporary, policy)
}

func matchImages(services []string, current, expected map[string]string) bool {
	for _, service := range services {
		if current[service] != expected[service] {
			return false
		}
	}
	return true
}

func restore(source, id, destinationPath, configuredHost string, readHostFile func(string) ([]byte, error), repo repository) error {
	destination, err := realPath(destinationPath)
	if err != nil {
		return err
	}
	if inside(source, destination) || inside(destination, source) {
		return errors.New("recovery destination overlaps source")
	}
	definition, hash, err := readRestoreDefinition(source)
	if err != nil {
		return err
	}
	temporary, err := os.MkdirTemp("", "restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	if err := repo.restore(id, temporary); err != nil {
		return err
	}
	var record manifest
	raw, err := os.ReadFile(filepath.Join(temporary, manifestFile))
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, &record) != nil {
		return errors.New("invalid backup manifest")
	}
	if record.Version != 1 || record.Identity != repo.identity || record.Daemon == "" || record.Host == "" {
		return errors.New("backup identity or recovery destination is invalid")
	}
	daemon, host, err := readIdentities(configuredHost, readHostFile)
	if err != nil {
		return err
	}
	if daemon == record.Daemon || host == record.Host {
		return errors.New("backup identity or recovery destination is invalid")
	}
	if record.RecoveryHash != hash {
		return errors.New("recovery definition is incompatible with the snapshot")
	}
	project := dockerProject(destination)
	services := serviceNames(definition)
	config, err := project.config(services)
	if err != nil {
		return err
	}
	images, err := configuredImages(config, services)
	if err != nil {
		return err
	}
	if !matchImages(services, images, record.Images) {
		return errors.New("recovery service images are incompatible with the snapshot")
	}
	actual, err := project.actualImages(services)
	if err != nil {
		return err
	}
	if !matchImages(services, actual, record.ImageIDs) {
		return errors.New("recovery container images are incompatible with the snapshot")
	}
	resolved, err := project.resolvedImages(services, images)
	if err != nil {
		return err
	}
	if !matchImages(services, resolved, record.ImageIDs) {
		return errors.New("configured recovery images are incompatible with the snapshot")
	}
	if err := validateRestoreArtifacts(definition.Steps, temporary); err != nil {
		return err
	}
	if err := project.validateDestination(services, config); err != nil {
		return err
	}
	return executeSteps(definition.Steps, destination, temporary, "restore")
}
