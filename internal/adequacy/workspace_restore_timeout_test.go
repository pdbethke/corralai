// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package adequacy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestARestoreFailureDuringATimeoutIsNotReadAsATimeout: applyRunRestore says
// a restore that could not complete overrides whatever the run returned, and
// it joined the two errors, so the result still matched ErrTestTimeout. Every
// caller that asks "did it time out" first (Score credits a timed-out mutant
// as a kill once the unmutated code passes in the same budget; a timed-out
// baseline is a report, not an error) then read a tree that was not put back
// as an ordinary timeout and went on grading in it (CR-20261214-28). The
// restore failure is the error; the timeout is only in its text.
func TestARestoreFailureDuringATimeoutIsNotReadAsATimeout(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("original\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := NewWorkspaceRunner(dir, time.Second)
	// The command replaces the overlaid file with a non-empty directory,
	// which the restore cannot write over, and then outlives the timeout.
	_, _, err := w.RunTestVerbose(context.Background(), map[string]string{"f.txt": "mutant\n"},
		[]string{"sh", "-c", "rm f.txt && mkdir f.txt && touch f.txt/x && sleep 30"})
	if !isRestoreError(err) {
		t.Fatalf("err = %v, want a *RestoreError", err)
	}
	if errors.Is(err, ErrTestTimeout) || errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a run whose tree was not put back still reads as a timeout: %v", err)
	}
	if !strings.Contains(err.Error(), "timed out") && !strings.Contains(err.Error(), "timeout") {
		t.Errorf("the error no longer says the run timed out: %v", err)
	}
}
