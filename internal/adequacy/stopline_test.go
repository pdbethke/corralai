// SPDX-License-Identifier: Elastic-2.0

package adequacy

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func needStdbuf(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("stdbuf"); err != nil {
		t.Skip("stdbuf is not on PATH: the workspace runner stops no run at a line without it")
	}
}

func isFail(line string) bool { return strings.HasPrefix(line, "FAIL ") }

// A run asked to stop at a line ends there: killed at once, read as a
// failing run, with the line in its output and nothing printed after it.
// The writer is sed into a pipe, which buffers its output as swift test's
// test processes do (measured on Swift 6.3.2 and 6.4.3): without the
// runner's stdbuf the line would arrive only when the run ended, after 30 s.
func TestAWorkspaceRunStopsAtItsFailureLine(t *testing.T) {
	needStdbuf(t)
	w := NewWorkspaceRunner(wsTree(t, map[string]string{"a.txt": "x\n"}), time.Minute)
	start := time.Now()
	ok, out, err := w.RunTestDetailed(withStopAt(context.Background(), isFail), nil,
		[]string{"sh", "-c", `{ echo "ok t0"; echo "FAIL t1"; sleep 30; echo after; } | sed -e ''`})
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("the run took %s: it was not stopped at its failure line", took)
	}
	if ok {
		t.Fatal("a run stopped at a failure line read as passing")
	}
	if !strings.Contains(string(out), "FAIL t1") || strings.Contains(string(out), "after") {
		t.Fatalf("output %q: want the failure line and nothing printed after it", out)
	}
}

// Stopping a run stops every process it started, not only the command and
// its process group: a test process left running would go on writing in the
// tree while the next mutant is graded in it. The child here is in a
// session (so a process group) of its own, as swift test's test runner is in
// a group of its own (Swift 6.3.2 and 6.4.2); a group kill alone left it
// running. A run that times out is killed the same way.
func TestStoppingAWorkspaceRunKillsWhatItStarted(t *testing.T) {
	needStdbuf(t)
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid is not on PATH")
	}
	for _, tc := range []struct {
		name    string
		ctx     context.Context
		timeout time.Duration
		wantErr bool
	}{
		{"stopped at its failure line", withStopAt(context.Background(), isFail), time.Minute, false},
		{"timed out", context.Background(), time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := NewWorkspaceRunner(wsTree(t, map[string]string{"a.txt": "x\n"}), tc.timeout)
			marker := filepath.Join(t.TempDir(), "outlived")
			_, err := w.RunTest(tc.ctx, nil,
				[]string{"sh", "-c", `setsid sh -c 'sleep 3; touch "$1"' sh "$1" & sleep 0.3; echo "FAIL t1"; sleep 30`, "sh", marker})
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want error %v", err, tc.wantErr)
			}
			time.Sleep(4 * time.Second)
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("a process the run started, in a session of its own, outlived it")
			}
		})
	}
}

// A run whose output never matches runs to its end and keeps its own exit
// status, and a run with no stop line is run as it always was.
func TestAWorkspaceRunWithNoFailureLineRunsToItsEnd(t *testing.T) {
	needStdbuf(t)
	w := NewWorkspaceRunner(wsTree(t, map[string]string{"a.txt": "x\n"}), time.Minute)
	for _, tc := range []struct {
		script string
		want   bool
	}{
		{`echo "ok t1"; echo "ok t2"`, true},
		{`echo "ok t1"; exit 3`, false},
	} {
		ok, out, err := w.RunTestDetailed(withStopAt(context.Background(), isFail), nil, []string{"sh", "-c", tc.script})
		if err != nil || ok != tc.want {
			t.Errorf("%q: ok=%v err=%v, want ok=%v", tc.script, ok, err, tc.want)
		}
		if !strings.Contains(string(out), "ok t1") {
			t.Errorf("%q: output %q lost what the run printed", tc.script, out)
		}
	}
}

// Score stops a mutant's run at its runner's failure line when the jail
// can, proves the line on the healthy suite first, and grades the same
// verdict: the mutant is killed in a moment instead of after the suite's
// slow test, and its confirmation repeat is stopped the same way.
func TestScoreStopsAMutantRunAtTheRunnersFailureLine(t *testing.T) {
	needStdbuf(t)
	root := wsTree(t, map[string]string{"a.txt": "good\n"})
	w := NewWorkspaceRunner(root, 2*time.Minute)
	suite := []string{"sh", "-c", `if ! grep -qx good a.txt; then echo "FAIL t1"; fi; sleep 4; grep -qx good a.txt || exit 1; echo "ok t1"`}
	stopFF := func(cmd []string) (FailFastRun, bool) { return FailFastRun{Cmd: cmd, StopAt: isFail}, true }

	rep, err := Score(context.Background(), w, nil, "a.txt", "good\n",
		[]Mutant{{ID: "m1", Search: "good", Replace: "bad"}}, suite, WithMutantFailFast(stopFF))
	if err != nil {
		t.Fatal(err)
	}
	if !rep.FailFast || rep.FailFastNote != "" {
		t.Fatalf("FailFast=%v note=%q, want fail-fast used", rep.FailFast, rep.FailFastNote)
	}
	if len(rep.Killed) != 1 {
		t.Fatalf("killed %v, want m1", rep.Killed)
	}
	// The suite sleeps 4 s after printing its failure line; the mutant's
	// grading run is stopped at the line.
	if d := rep.PerMutant["m1"].Duration; d >= 2*time.Second {
		t.Fatalf("m1's grading run took %s: it was not stopped at its failure line", d)
	}
}

// A line the healthy suite prints would stop every mutant's run and read as
// a kill, so a stop line the healthy suite matches is not used, and says so.
func TestScoreDropsAFailureLineTheHealthySuitePrints(t *testing.T) {
	needStdbuf(t)
	w := NewWorkspaceRunner(wsTree(t, map[string]string{"a.txt": "good\n"}), time.Minute)
	suite := []string{"sh", "-c", `echo "FAIL is just a word here"; grep -qx good a.txt`}
	stopFF := func(cmd []string) (FailFastRun, bool) { return FailFastRun{Cmd: cmd, StopAt: isFail}, true }
	rep, err := Score(context.Background(), w, nil, "a.txt", "good\n",
		[]Mutant{{ID: "m1", Search: "good", Replace: "bad"}}, suite, WithMutantFailFast(stopFF))
	if err != nil {
		t.Fatal(err)
	}
	if rep.FailFast || !strings.Contains(rep.FailFastNote, "a line it prints is taken for a failure") {
		t.Fatalf("FailFast=%v note=%q, want the stop line dropped and why", rep.FailFast, rep.FailFastNote)
	}
	if len(rep.Killed) != 1 {
		t.Fatalf("killed %v, want m1 graded by its whole run", rep.Killed)
	}
}

// plainJail is a Jail that says nothing about stopping runs.
type plainJail struct{ Jail }

// A jail that cannot stop a run at a line gets no stop line: its runs go to
// their end, and the note says why.
func TestScoreUsesNoFailureLineOnAJailThatCannotStopARun(t *testing.T) {
	w := NewWorkspaceRunner(wsTree(t, map[string]string{"a.txt": "good\n"}), time.Minute)
	suite := []string{"sh", "-c", `grep -qx good a.txt || { echo "FAIL t1"; exit 1; }`}
	stopFF := func(cmd []string) (FailFastRun, bool) { return FailFastRun{Cmd: cmd, StopAt: isFail}, true }
	rep, err := Score(context.Background(), plainJail{w}, nil, "a.txt", "good\n",
		[]Mutant{{ID: "m1", Search: "good", Replace: "bad"}}, suite, WithMutantFailFast(stopFF))
	if err != nil {
		t.Fatal(err)
	}
	if rep.FailFast || !strings.Contains(rep.FailFastNote, "cannot stop a run at a line of its output") {
		t.Fatalf("FailFast=%v note=%q", rep.FailFast, rep.FailFastNote)
	}
}

// A run that prints its failure line and then exits 0 at once fails,
// whichever comes first, the exit or the kill: read as its exit code, a stop
// line the healthy suite prints could pass Score's proof of it whenever the
// suite ended before the kill (seen under the full suite's load).
func TestAWorkspaceRunThatPrintsItsFailureLineFailsWhateverItsExit(t *testing.T) {
	needStdbuf(t)
	w := NewWorkspaceRunner(wsTree(t, map[string]string{"a.txt": "x\n"}), time.Minute)
	for i := 0; i < 30; i++ {
		ok, err := w.RunTest(withStopAt(context.Background(), isFail), nil, []string{"sh", "-c", `echo "FAIL t1"; exit 0`})
		if err != nil || ok {
			t.Fatalf("run %d: ok=%v err=%v, want a failing run", i, ok, err)
		}
	}
}

// A run asked to stop at a line with no stdbuf on PATH is not made at all:
// made unwatched, it would run to its end while the report said mutant runs
// stopped at their first failure.
func TestARunToStopWithNoStdbufIsNotMade(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	bin := t.TempDir()
	if err := os.Symlink(sh, filepath.Join(bin, "sh")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	w := NewWorkspaceRunner(wsTree(t, map[string]string{"a.txt": "x\n"}), time.Minute)
	if err := w.StopsAtLine(); err == nil {
		t.Fatal("StopsAtLine said it can stop a run with no stdbuf on PATH")
	}
	if _, err := w.RunTest(withStopAt(context.Background(), isFail), nil, []string{"sh", "-c", "echo ok"}); err == nil || !strings.Contains(err.Error(), "stdbuf") {
		t.Fatalf("err = %v, want the run refused for want of stdbuf", err)
	}
}

// A file the workspace writes never gets new bytes in the same whole second
// as the bytes it holds: a build that judges a source unchanged by its mtime
// at one-second grain (the Swift driver, on Swift 6.3.2) would otherwise
// keep the object compiled from the bytes before, so a mutant written in the
// second its original was could be graded as the original, and the original
// restored in the second its mutant was could run the mutant's code (seen
// after a mutant's run stopped at its first failing test). Both the write
// and the restore wait for the next second when they must, and a quick
// command still sees the mutant.
func TestAWorkspaceWriteNeverChangesAFileWithinTheSecondOfItsLastWrite(t *testing.T) {
	root := wsTree(t, map[string]string{"a.txt": "original\n"})
	w := NewWorkspaceRunner(root, time.Minute, WithSourceMtimeGrain(time.Second))
	second := func() int64 {
		fi, err := os.Stat(filepath.Join(root, "a.txt"))
		if err != nil {
			t.Fatal(err)
		}
		return fi.ModTime().Unix()
	}
	for i := 0; i < 3; i++ {
		before := second()
		_, out, err := w.RunTestDetailed(context.Background(), map[string]string{"a.txt": "mutant\n"}, []string{"sh", "-c", "cat a.txt; stat -c %Y a.txt"})
		if err != nil {
			t.Fatal(err)
		}
		f := strings.Fields(string(out))
		if len(f) != 2 || f[0] != "mutant" {
			t.Fatalf("the run saw %q, want the mutant", out)
		}
		during := f[1]
		after := second()
		if during == strconv.FormatInt(before, 10) {
			t.Errorf("round %d: the mutant was written in second %s, the second the original was", i, during)
		}
		if strconv.FormatInt(after, 10) == during {
			t.Errorf("round %d: the original was restored in second %s, the second the mutant was", i, during)
		}
		if got := read(t, root, "a.txt"); got != "original\n" {
			t.Fatalf("restored %q", got)
		}
	}
	// Writing the bytes a file already holds never waits.
	start := time.Now()
	for i := 0; i < 3; i++ {
		if _, err := w.RunTest(context.Background(), map[string]string{"a.txt": "original\n"}, []string{"true"}); err != nil {
			t.Fatal(err)
		}
	}
	if took := time.Since(start); took > 900*time.Millisecond {
		t.Errorf("three runs that change no bytes took %s: an unchanged write waited", took)
	}
}
