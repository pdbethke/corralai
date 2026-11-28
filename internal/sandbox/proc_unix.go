// SPDX-License-Identifier: Elastic-2.0

//go:build unix

package sandbox

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// setProcGroup puts the command in its own process group, so a timeout can
// take out the command AND every child it spawned.
func setProcGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// maxTreeRounds bounds how many times killProcGroup lists the command's
// descendants again for any it has not yet stopped: a process listed between
// two rounds can have started a child before it was stopped.
const maxTreeRounds = 10

// killProcGroup kills the command's whole process group (-pid) and every
// process descended from it. A bare process kill would orphan children and
// hold the output pipe open past the deadline. The group alone is not every
// child: `swift test` starts each test runner in a process group of its own
// (measured on Swift 6.3.2 and 6.4.2), so a group kill left the runner going
// on, in the tree the next run is graded in. So the descendants are found
// from their parents (descendants, from /proc on Linux; none where there is
// no /proc), each is stopped (SIGSTOP) as it is found, so it cannot start
// another while the rest are listed, the tree is listed again until a round
// finds none it has not stopped, and then every one of them and the group
// are killed. A process that left the tree by having its parent exit first
// is found only if it stayed in the group, and so is one the command itself
// (which is never stopped) starts in a new group after the last round.
//
// The tree is walked only while the command has not been waited for
// (runDone): a cancellation can reach here just after cmd.Wait reaped it,
// when its pid may already name another process, whose children the walk
// would then stop and kill. After that only the group is killed, as before
// the walk existed.
func killProcGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	root := cmd.Process.Pid
	seen := map[int]bool{}
	for round := 0; round < maxTreeRounds && !runDone(cmd); round++ {
		found := false
		for _, pid := range descendants(root) {
			if !seen[pid] {
				seen[pid] = true
				found = true
				_ = syscall.Kill(pid, syscall.SIGSTOP)
			}
		}
		if !found {
			break
		}
	}
	_ = syscall.Kill(-root, syscall.SIGKILL)
	for pid := range seen {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	return nil
}

// runDone reports whether cmd has been waited for: os.Process answers a
// signal sent after that with os.ErrProcessDone, without sending it.
func runDone(cmd *exec.Cmd) bool {
	return errors.Is(cmd.Process.Signal(syscall.Signal(0)), os.ErrProcessDone)
}

func runCommand(cmd *exec.Cmd) error {
	return cmd.Run()
}
