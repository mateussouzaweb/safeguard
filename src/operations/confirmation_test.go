package operations

import (
	"errors"
	"testing"
)

func TestRestoreRejectsNegativeConfirmation(t *testing.T) {
	calls := 0
	_, err := approveRestore("snapshot", "/target", false, []Step{{ID: "first"}}, func(string, bool) (bool, error) {
		calls++
		return false, nil
	})
	if !errors.Is(err, ErrRestoreDeclined) || calls != 1 {
		t.Fatalf("expected restore to stop after the initial confirmation, got %v and %d prompts", err, calls)
	}
}
