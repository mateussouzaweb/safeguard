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

func readIdentities() (daemon, host string, err error) {
	docker, err := dockerProject("").output("info", "--format", "{{.ID}}")
	daemon = strings.TrimSpace(string(docker))
	if err != nil || daemon == "" {
		return "", "", errors.New("cannot identify Docker daemon")
	}
	filename := os.Getenv("BACKUP_HOST_ID_FILE")
	if filename == "" {
		filename = "/run/host-machine-id"
	}
	raw, err := os.ReadFile(filename)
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
	hash := sha256.Sum256(raw)
	return parsed, hex.EncodeToString(hash[:]), err
}

// Run executes the backup CLI with the current process environment.
func Run(args []string, output io.Writer) error {
	namespace, password := os.Getenv("BACKUP_NAMESPACE"), os.Getenv("BACKUP_PASSWORD_FILE")
	if len(args) < 2 || args[1] == "" || !participantPattern.MatchString(namespace) || password == "" {
		return errors.New("missing backup configuration")
	}
	source, err := realPath(args[1])
	if err != nil {
		return err
	}
	participant := filepath.Base(source)
	if !participantPattern.MatchString(participant) {
		return errors.New("invalid participant")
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
	repo := repository{filepath.Join(backup, "repository"), password, namespace + ":" + participant}
	switch args[0] {
	case "create":
		return capture(source, repo)
	case "list":
		entries, err := repo.inventory("complete")
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(entries)
	case "restore":
		if len(args) < 4 || args[2] == "" || args[3] == "" {
			return errors.New("snapshot and destination are required")
		}
		return restore(source, args[2], args[3], repo)
	default:
		return errors.New("expected create, list, or restore")
	}
}

func capture(source string, repo repository) error {
	backup, _, err := readDefinition(source, "backup.yml")
	if err != nil {
		return err
	}
	recovery, hash, err := readDefinition(source, "recovery.yml")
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
	daemon, host, err := readIdentities()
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
	return repo.capture(temporary)
}

func matchImages(services []string, current, expected map[string]string) bool {
	for _, service := range services {
		if current[service] != expected[service] {
			return false
		}
	}
	return true
}

func restore(source, id, destinationPath string, repo repository) error {
	destination, err := realPath(destinationPath)
	if err != nil {
		return err
	}
	if inside(source, destination) || inside(destination, source) {
		return errors.New("recovery destination overlaps source")
	}
	definition, hash, err := readDefinition(source, "recovery.yml")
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
	daemon, host, err := readIdentities()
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
