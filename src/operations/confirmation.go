package operations

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

var ErrRestoreDeclined = errors.New("recovery confirmation declined or unavailable")

// ConfirmRestore asks the caller to confirm a restore or one of its steps.
type ConfirmRestore func(prompt string, allowSkip bool) (bool, error)

func approveRestore(id, destination string, inPlace bool, steps []Step, confirm ConfirmRestore) ([]Step, error) {
	if confirm == nil {
		terminal, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if err != nil {
			return nil, fmt.Errorf("recovery requires an interactive terminal: %w", err)
		}
		defer terminal.Close()
		confirm = ConfirmationFrom(terminal, terminal)
	}
	prompt := fmt.Sprintf("Are you sure you want to restore snapshot %q into %q?", id, destination)
	if inPlace {
		prompt = "In-place recovery may overwrite project files, change live service data, or interrupt services. " +
			"If recovery stops or fails, completed changes remain applied.\n" + prompt
	}
	confirmed, err := confirm(prompt, false)
	if err != nil {
		return nil, err
	}
	if !confirmed {
		return nil, ErrRestoreDeclined
	}
	approved := make([]Step, 0, len(steps))
	for i, operation := range steps {
		prompt := fmt.Sprintf("Should restore run the step %q?", operation.ID)
		if i == 0 {
			prompt = `Review the restore steps below. For each step, enter "y" or "yes" to approve it, "skip" to omit it, or "no" to cancel the restore.` + "\n" + prompt
		}
		runStep, err := confirm(prompt, true)
		if err != nil {
			return nil, fmt.Errorf("step %q: %w", operation.ID, err)
		}
		if runStep {
			approved = append(approved, operation)
		}
	}
	return approved, nil
}

// ConfirmationFrom reads restore approvals from the supplied streams.
func ConfirmationFrom(input io.Reader, output io.Writer) ConfirmRestore {
	reader := bufio.NewReader(input)
	return func(prompt string, allowSkip bool) (bool, error) {
		if _, err := fmt.Fprintf(output, "%s ", prompt); err != nil {
			return false, err
		}
		response, err := reader.ReadString('\n')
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
		return false, ErrRestoreDeclined
	}
}
