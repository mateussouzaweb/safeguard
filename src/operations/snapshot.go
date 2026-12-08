package operations

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/mateussouzaweb/safeguard/src/operations/docker"
	"github.com/mateussouzaweb/safeguard/src/operations/host"
	"github.com/mateussouzaweb/safeguard/src/repository"
)

type manifest struct {
	CapturedAt   *time.Time        `json:"capturedAt,omitempty"`
	Version      int               `json:"version"`
	Identity     string            `json:"identity"`
	Daemon       string            `json:"daemon"`
	Limitations  []string          `json:"limitations"`
	RecoveryHash string            `json:"recoveryHash"`
	Images       map[string]string `json:"images"`
	ImageIDs     map[string]string `json:"imageIds"`
}

const manifestFile = ".backup-manifest.json"

func recoveryHash(recovery Operation) string {
	// Operation is composed of JSON-compatible strings, booleans, and slices.
	raw, _ := json.Marshal(recovery)
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}

func Capture(source string, backup, recovery Operation, session repository.Session, policy repository.RetentionPolicy, output io.Writer) error {
	repo := session.Repository
	hash := recoveryHash(recovery)
	compose := docker.DockerProject(source)
	services := ServiceNames(backup, recovery)
	config, err := compose.Config(services)
	if err != nil {
		return err
	}
	images, err := docker.ConfiguredImages(config, services)
	if err != nil {
		return err
	}
	actual, err := compose.ActualImages(services)
	if err != nil {
		return err
	}
	resolved, err := compose.ResolvedImages(services, images)
	if err != nil {
		return err
	}
	if !matchImages(services, actual, resolved) {
		return errors.New("running and configured service images differ")
	}
	var temporary string
	if stager, ok := repo.(repository.CaptureStager); ok {
		temporary, err = stager.StageCapture()
	} else {
		temporary, err = os.MkdirTemp("", "backup-")
	}
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	if err := ExecuteSteps(backup.Steps, source, temporary, "capture", output); err != nil {
		return err
	}
	var daemon string
	if len(services) != 0 {
		daemon, err = docker.ReadDockerDaemon()
		if err != nil {
			return err
		}
	}
	capturedAt := time.Now().UTC()
	record := manifest{
		CapturedAt: &capturedAt,
		Version:    1, Identity: session.Identity, Daemon: daemon,
		Limitations: backup.Limitations, RecoveryHash: hash, Images: images, ImageIDs: actual,
	}
	if storage, ok := repo.(repository.CaptureMetadataStore); ok {
		raw, err := json.Marshal(record)
		if err != nil {
			return err
		}
		return storage.CaptureWithMetadata(temporary, policy, raw)
	}
	file, err := os.OpenFile(filepath.Join(temporary, manifestFile), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := errors.Join(json.NewEncoder(file).Encode(record), file.Close()); err != nil {
		return err
	}
	if err := repo.Initialize(); err != nil {
		return err
	}
	return repo.Capture(temporary, policy)
}

func matchImages(services []string, current, expected map[string]string) bool {
	for _, service := range services {
		if current[service] != expected[service] {
			return false
		}
	}
	return true
}

func Restore(source, id, destinationPath string, recovery Operation, session repository.Session, output io.Writer, confirm ConfirmRestore) error {
	destination, err := host.RealPath(destinationPath)
	if err != nil {
		return err
	}
	inPlace := source == destination
	if !inPlace && (host.ContainsPath(source, destination) || host.ContainsPath(destination, source)) {
		return errors.New("recovery destination overlaps source")
	}
	hash := recoveryHash(recovery)
	recovery.Steps, err = approveRestore(id, destination, inPlace, recovery.Steps, confirm)
	if err != nil {
		return err
	}
	timestamp := time.Now().Format(time.RFC3339)
	fmt.Fprintf(output, "%s [restore] restore started for %s\n", timestamp, source)
	if session.Location != "" {
		fmt.Fprintf(output, "%s [restore] %s\n", timestamp, session.Location)
	}
	temporary, err := os.MkdirTemp("", "restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	if err := session.Repository.Restore(id, temporary); err != nil {
		return err
	}
	var record manifest
	var raw []byte
	if storage, ok := session.Repository.(repository.CaptureMetadataStore); ok {
		raw, err = storage.RestoreMetadata()
	} else {
		raw, err = os.ReadFile(filepath.Join(temporary, manifestFile))
	}
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, &record) != nil {
		return errors.New("invalid backup manifest")
	}
	if record.Version != 1 || record.Identity != session.Identity {
		return errors.New("backup manifest identity is invalid")
	}
	services := ServiceNames(recovery)
	if len(services) != 0 && record.Daemon == "" {
		return errors.New("backup manifest is missing Docker metadata")
	}
	if record.RecoveryHash != hash {
		return errors.New("recovery definition is incompatible with the snapshot")
	}
	compose := docker.DockerProject(destination)
	config, err := compose.Config(services)
	if err != nil {
		return err
	}
	images, err := docker.ConfiguredImages(config, services)
	if err != nil {
		return err
	}
	if !matchImages(services, images, record.Images) {
		return errors.New("recovery service images are incompatible with the snapshot")
	}
	actual, err := compose.ActualImages(services)
	if err != nil {
		return err
	}
	if !matchImages(services, actual, record.ImageIDs) {
		return errors.New("recovery container images are incompatible with the snapshot")
	}
	resolved, err := compose.ResolvedImages(services, images)
	if err != nil {
		return err
	}
	if !matchImages(services, resolved, record.ImageIDs) {
		return errors.New("configured recovery images are incompatible with the snapshot")
	}
	if err := ValidateRestoreArtifacts(recovery.Steps, temporary); err != nil {
		return err
	}
	if !inPlace {
		if err := compose.ValidateDestination(services, config); err != nil {
			return err
		}
	}
	return ExecuteSteps(recovery.Steps, destination, temporary, "restore", output)
}
