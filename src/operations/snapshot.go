package operations

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/mateussouzaweb/safeguard/src/operations/host"
	"github.com/mateussouzaweb/safeguard/src/repository"
)

func Capture(source string, backup Operation, session repository.Session, policy repository.RetentionPolicy, output io.Writer) error {
	repo := session.Repository
	var temporary string
	var err error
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
	if err := repo.Initialize(); err != nil {
		return err
	}
	return repo.Capture(temporary, policy)
}

func Restore(source, id, destinationPath string, operation Operation, session repository.Session, output io.Writer, confirm ConfirmRestore) error {
	destination, err := host.RealPath(destinationPath)
	if err != nil {
		return err
	}
	inPlace := source == destination
	if !inPlace && (host.ContainsPath(source, destination) || host.ContainsPath(destination, source)) {
		return errors.New("restore destination overlaps source")
	}
	operation.Steps, err = approveRestore(id, destination, inPlace, operation.Steps, confirm)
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
	if err := ValidateRestoreArtifacts(operation.Steps, temporary); err != nil {
		return err
	}
	return ExecuteSteps(operation.Steps, destination, temporary, "restore", output)
}
