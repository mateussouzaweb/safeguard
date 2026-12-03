package safeguard

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

type manifest struct {
	Version      int               `json:"version"`
	Identity     string            `json:"identity"`
	Daemon       string            `json:"daemon"`
	Limitations  []string          `json:"limitations"`
	RecoveryHash string            `json:"recoveryHash"`
	Images       map[string]string `json:"images"`
	ImageIDs     map[string]string `json:"imageIds"`
}

const manifestFile = ".backup-manifest.json"

var participantPattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

func readDockerDaemon() (string, error) {
	raw, err := dockerProject("").output("info", "--format", "{{.ID}}")
	daemon := strings.TrimSpace(string(raw))
	if err != nil || daemon == "" {
		return "", errors.New("cannot identify Docker daemon")
	}
	return daemon, nil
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

func readRecoveryDefinition(project string) (definition, string, error) {
	return readDefinition(project, "recovery.yml")
}

// Run executes the backup CLI.
func Run(args []string, output io.Writer) error {
	var terminal *os.File
	var input *bufio.Reader
	defer func() {
		if terminal != nil {
			terminal.Close()
		}
	}()
	confirm := func(prompt string, allowSkip bool) (bool, error) {
		if terminal == nil {
			var err error
			terminal, err = os.OpenFile("/dev/tty", os.O_RDWR, 0)
			if err != nil {
				return false, fmt.Errorf("recovery requires an interactive terminal: %w", err)
			}
			input = bufio.NewReader(terminal)
		}
		return confirmRecovery(input, terminal, prompt, allowSkip)
	}
	return runWithInput(args, os.Stdin, output, os.Stderr, confirm)
}

func confirmRecovery(input *bufio.Reader, output io.Writer, prompt string, allowSkip bool) (bool, error) {
	if _, err := fmt.Fprintf(output, "%s ", prompt); err != nil {
		return false, err
	}
	response, err := input.ReadString('\n')
	if err == nil {
		switch strings.TrimSpace(response) {
		case "Y", "y", "Yes", "yes":
			return true, nil
		case "skip":
			if allowSkip {
				return false, nil
			}
		}
	}
	return false, errors.New("recovery confirmation declined or unavailable")
}

func logOperationStatus(output io.Writer, action, status string) {
	fmt.Fprintf(output, "%s [%s] %s %s\n", time.Now().Format(time.RFC3339), action, action, status)
}

func runWithInput(args []string, input io.Reader, output, prompts io.Writer, confirm func(string, bool) (bool, error)) (runErr error) {
	const expectedCommand = "expected backup, list, inspect, or restore"
	if len(args) == 0 {
		return errors.New(expectedCommand)
	}
	action := args[0]
	syntax := action + " [--project <path>]"
	flags := flag.NewFlagSet(action, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	project := flags.String("project", ".", "project directory")
	var snapshot, destination string
	var asJSON bool
	switch action {
	case "backup", "list":
	case "inspect", "restore":
		syntax += " --snapshot <snapshot-id>"
		flags.StringVar(&snapshot, "snapshot", "", "snapshot ID")
	default:
		return errors.New(expectedCommand)
	}
	if action == "list" || action == "inspect" {
		syntax += " [--json]"
		flags.BoolVar(&asJSON, "json", false, "output as JSON")
	}
	if action == "restore" {
		syntax += " [--destination <path>]"
		flags.Func("destination", "recovery destination", func(value string) error {
			if value == "" {
				return errors.New("destination path must not be empty")
			}
			destination = value
			return nil
		})
	}
	if err := flags.Parse(args[1:]); err != nil {
		return fmt.Errorf("%s: %w", syntax, err)
	}
	if flags.NArg() != 0 || *project == "" || (flags.Lookup("snapshot") != nil && snapshot == "") {
		return errors.New("expected " + syntax)
	}
	if destination == "" {
		destination = *project
	}
	source, err := realPath(*project)
	if err != nil {
		return err
	}
	if action == "backup" {
		logOperationStatus(output, action, "started for "+source)
	}
	if action == "backup" || action == "restore" {
		defer func() {
			if runErr != nil {
				logOperationStatus(output, action, "failed")
				return
			}
			logOperationStatus(output, action, "finished")
		}()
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
	if err != nil {
		return err
	}
	if backupDefinition.Settings == nil || backupDefinition.Settings.Namespace == "" {
		return errors.New("settings.namespace is required in backup.yml")
	}
	if backupDefinition.Settings.Retention == "" {
		return errors.New("settings.retention is required in backup.yml")
	}
	config := *backupDefinition.Settings
	repo := repository{directory: filepath.Join(backup, "repository")}
	if action != "backup" {
		if _, err := os.Stat(filepath.Join(repo.directory, "config")); errors.Is(err, os.ErrNotExist) {
			if action == "list" {
				return writeSnapshotList(output, []snapshotEntry{}, asJSON)
			}
			return errors.New("backup repository has not been initialized")
		} else if err != nil {
			return err
		}
	}
	password, cleanup, err := passwordPath(input, prompts, config.Password)
	if err != nil {
		return err
	}
	defer cleanup()
	repo.passwordFile = password
	settings, err := loadSettings(backup, filepath.Base(source), config.Namespace, repo, action == "backup")
	if err != nil {
		return err
	}
	repo.identity = settings.Identity
	switch action {
	case "backup":
		return capture(source, backupDefinition, repo, config.Retention, output)
	case "list":
		entries, err := repo.inventory("complete")
		if err != nil {
			return err
		}
		slices.SortStableFunc(entries, func(a, b snapshotEntry) int {
			return b.Time.Compare(*a.Time)
		})
		return writeSnapshotList(output, entries, asJSON)
	case "inspect":
		return repo.inspect(snapshot, output, asJSON)
	default:
		return restore(source, snapshot, destination, repo, output, confirm)
	}
}

func capture(source string, backup definition, repo repository, policy retentionPolicy, output io.Writer) error {
	recovery, hash, err := readRecoveryDefinition(source)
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
	if err := executeSteps(backup.Steps, source, temporary, "capture", output); err != nil {
		return err
	}
	var daemon string
	if len(services) != 0 {
		daemon, err = readDockerDaemon()
		if err != nil {
			return err
		}
	}
	record := manifest{
		Version: 1, Identity: repo.identity, Daemon: daemon,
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

func restore(source, id, destinationPath string, repo repository, output io.Writer, confirm func(string, bool) (bool, error)) error {
	destination, err := realPath(destinationPath)
	if err != nil {
		return err
	}
	inPlace := source == destination
	if !inPlace && (inside(source, destination) || inside(destination, source)) {
		return errors.New("recovery destination overlaps source")
	}
	definition, hash, err := readRecoveryDefinition(source)
	if err != nil {
		return err
	}
	prompt := fmt.Sprintf("Are you sure you want to restore snapshot %q into %q?", id, destination)
	if inPlace {
		prompt = "In-place recovery may overwrite project files, change live service data, or interrupt services. " +
			"If recovery stops or fails, completed changes remain applied.\n" + prompt
	}
	if _, err := confirm(prompt, false); err != nil {
		return err
	}
	approved := make([]step, 0, len(definition.Steps))
	for i, operation := range definition.Steps {
		prompt := fmt.Sprintf("Should restore run the step %q?", operation.ID)
		if i == 0 {
			prompt = `Review the restore steps below. For each step, enter "y" or "yes" to approve it, "skip" to omit it, or "no" to cancel the restore.` + "\n" + prompt
		}
		runStep, err := confirm(prompt, true)
		if err != nil {
			return fmt.Errorf("step %q: %w", operation.ID, err)
		}
		if runStep {
			approved = append(approved, operation)
		}
	}
	definition.Steps = approved
	logOperationStatus(output, "restore", "started for "+source)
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
	if record.Version != 1 || record.Identity != repo.identity {
		return errors.New("backup manifest identity is invalid")
	}
	services := serviceNames(definition)
	if len(services) != 0 && record.Daemon == "" {
		return errors.New("backup manifest is missing Docker metadata")
	}
	if record.RecoveryHash != hash {
		return errors.New("recovery definition is incompatible with the snapshot")
	}
	project := dockerProject(destination)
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
	if !inPlace {
		if err := project.validateDestination(services, config); err != nil {
			return err
		}
	}
	return executeSteps(definition.Steps, destination, temporary, "restore", output)
}
