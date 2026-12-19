// SPDX-License-Identifier: Elastic-2.0

package adequacy

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestAWorkspaceRunLeavesNoBackgroundProcessBehind: a timeout kills the
// command's whole process group, but a command that exited on its own was
// taken at its exit code and anything it had left running in the background
// was never killed. On this substrate that process is in the operator's
// checkout, where the next mutant is about to be written and graded: a
// watcher or a dev server from one run reads and writes the tree of every
// run after it (CR-20261214-29). A run that has ended has no process left.
func TestAWorkspaceRunLeavesNoBackgroundProcessBehind(t *testing.T) {
	dir := t.TempDir()
	w := NewWorkspaceRunner(dir, 30*time.Second)
	pass, err := w.RunTest(context.Background(), map[string]string{"f.txt": "x\n"},
		[]string{"sh", "-c", "sleep 300 >/dev/null 2>&1 & echo $! > pid.txt; exit 0"})
	if err != nil || !pass {
		t.Fatalf("pass=%v err=%v, want the command's own exit 0", pass, err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "pid.txt"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	alive := func() bool {
		stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return false
		}
		// The state follows the command name's closing parenthesis; a
		// zombie is dead and only waits for its new parent to reap it.
		i := strings.LastIndexByte(string(stat), ')')
		return i < 0 || !strings.HasPrefix(strings.TrimSpace(string(stat[i+1:])), "Z")
	}
	deadline := time.Now().Add(3 * time.Second)
	for alive() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if alive() {
		t.Errorf("the background process %d the command left is still running after the run returned", pid)
	}
}
