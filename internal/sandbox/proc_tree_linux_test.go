// SPDX-License-Identifier: Elastic-2.0

//go:build linux

package sandbox

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Killing a guarded run kills what it started in a process group of its own
// (a session, here, from setsid), which its group kill alone did not: the
// shape of swift test's test runner, in a group of its own on Swift 6.3.2 and
// 6.4.2. And once the run has been waited for, StopRun kills nothing.
func TestStopRunKillsADescendantInAGroupOfItsOwn(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid is not on PATH")
	}
	cmd := exec.CommandContext(context.Background(), "sh", "-c", "setsid sleep 60 & sleep 60")
	GuardProcess(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Wait for the shape this test is about, not just for two processes: sh
	// forks the background child before that child runs setsid, so for a
	// moment both descendants are in the run's group. Sampling that moment
	// failed validate on main several times (2026-11-29/30) while it passed
	// locally.
	var kids, pgids []int
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		kids, pgids = descendants(cmd.Process.Pid), nil
		for _, k := range kids {
			g, _ := syscall.Getpgid(k)
			pgids = append(pgids, g)
		}
		if len(kids) == 2 && slices.ContainsFunc(pgids, func(g int) bool { return g != cmd.Process.Pid }) {
			break
		}
	}
	if len(kids) != 2 {
		t.Fatalf("descendants = %v, want the two sleeps", kids)
	}
	if !slices.ContainsFunc(pgids, func(g int) bool { return g != cmd.Process.Pid }) {
		t.Fatalf("pgids %v: the setsid child never left the run's group, so this tests nothing", pgids)
	}
	StopRun(cmd)
	_ = cmd.Wait()
	time.Sleep(200 * time.Millisecond)
	for _, k := range kids {
		if alive(k) {
			t.Errorf("process %d the run started is still running", k)
		}
	}
	StopRun(cmd) // after Wait: must not signal anything
}

// alive reports whether pid names a process that is not a zombie.
func alive(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat") // #nosec G304 -- a /proc stat file
	if err != nil {
		return false
	}
	s := string(b)
	f := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
	return len(f) > 0 && f[0] != "Z"
}
