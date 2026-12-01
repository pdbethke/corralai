// SPDX-License-Identifier: Elastic-2.0

package adequacy

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pdbethke/corralai/internal/lang"
)

// SWIFT STOPS AT ITS FIRST FAILING TEST, against the real toolchain: the
// command a mutant's run is graded with (the row's failure hook wrapping
// `swift test`), run by the workspace runner with the stop line the Swift
// row gives (lang.FailFastFor). For XCTest and for swift-testing, a run
// whose first test fails is stopped at that test's line instead of running
// the 20 s test after it, it reads as failing, its output names the failing
// test as the row's reader names it, and no process of it is left running.
// A passing run under the same watch runs to its end and passes. Skipped
// without swift and stdbuf.
func TestSwiftRunStopsAtItsFirstFailingTest(t *testing.T) {
	if _, err := exec.LookPath("swift"); err != nil {
		t.Skip("swift not installed — this check needs the real toolchain")
	}
	needStdbuf(t)
	swift, _ := lang.ByName("swift")
	dir := t.TempDir()
	if out, err := exec.Command("cp", "-r", filepath.Join("testdata", "swift-failfast")+"/.", dir).CombinedOutput(); err != nil {
		t.Fatalf("copy fixture: %v\n%s", err, out)
	}
	build := exec.Command("swift", "build", "--build-tests")
	build.Dir = dir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("swift build: %v\n%s", err, out)
	}
	argv := []string{"swift", "test", "--skip-build"}
	inv := lang.Cmd(argv)
	cmd, stop, ok := lang.FailFastFor(swift, inv)
	if !ok || stop == nil {
		t.Fatalf("FailFastFor(swift test) = %q, stop set %v, ok %v", cmd, stop != nil, ok)
	}
	graded := lang.ReportArgv(swift, inv)(cmd)
	w := NewWorkspaceRunner(dir, 5*time.Minute)
	run := func(t *testing.T, env ...string) (bool, string, time.Duration) {
		t.Helper()
		for i := 0; i+1 < len(env); i += 2 {
			t.Setenv(env[i], env[i+1])
		}
		start := time.Now()
		passed, out, err := w.RunTestDetailed(withStopAt(context.Background(), stop), nil, graded)
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		return passed, string(out), time.Since(start)
	}

	for _, tc := range []struct{ name, want string }{
		{"xctest", "AdderTests.testA"},
		{"swift-testing", "a()"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The failing test is the first of its framework's two, and the
			// one after it runs 20 s; the other framework's tests pass at once.
			fw := map[string]string{"xctest": "XC", "swift-testing": "ST"}[tc.name]
			passed, out, took := run(t, "FF_"+fw+"_WANT", "3", "FF_"+fw+"_SLEEP", "20")
			if passed {
				t.Fatalf("a failing run read as passing:\n%s", out)
			}
			if took >= 15*time.Second {
				t.Fatalf("the run took %s, past the 20 s test after the failing one began: it was not stopped\n%s", took, out)
			}
			if got := lang.FailureParserFor(swift, inv).FirstFailure([]byte(out)); got != tc.want {
				t.Errorf("FirstFailure = %q, want %q\n%s", got, tc.want, out)
			}
			time.Sleep(time.Second)
			if left := runningUnder(t, dir); left != "" {
				t.Fatalf("processes of the stopped run are still running:\n%s", left)
			}
		})
	}
	t.Run("passing", func(t *testing.T) {
		t.Setenv("FF_XC_SLEEP", "1")
		t.Setenv("FF_ST_SLEEP", "1")
		passed, out, err := w.RunTestDetailed(withStopAt(context.Background(), stop), nil, graded)
		if err != nil || !passed {
			t.Fatalf("a passing run under the watch: passed=%v err=%v\n%s", passed, err, out)
		}
	})
}

// AND SCORE GRADES A REAL SWIFT MUTANT WITH IT: the healthy suite proves
// the stop line (rep.FailFast), the mutant that breaks add is killed in its
// first XCTest test instead of after the 12 s tests of both frameworks, the
// killing test is named, and the kill is confirmed (by repeating the run:
// a stopped run writes no record, and confirm-alone needs the record's id).
func TestScoreStopsARealSwiftMutantAtItsFirstFailingTest(t *testing.T) {
	if _, err := exec.LookPath("swift"); err != nil {
		t.Skip("swift not installed — this check needs the real toolchain")
	}
	needStdbuf(t)
	swift, _ := lang.ByName("swift")
	dir := t.TempDir()
	if out, err := exec.Command("cp", "-r", filepath.Join("testdata", "swift-failfast")+"/.", dir).CombinedOutput(); err != nil {
		t.Fatalf("copy fixture: %v\n%s", err, out)
	}
	// 12 s per framework, so a run that was not stopped takes at least 24 s
	// plus its rebuild, and one that was stopped is its rebuild and testA.
	// With 5 s each and a 9 s bar a stopped run failed on a CI runner whose
	// relink took most of 9.56 s (2026-12-01, PR #607's validate).
	t.Setenv("FF_XC_SLEEP", "12")
	t.Setenv("FF_ST_SLEEP", "12")
	const path = "Sources/Calc/Calc.swift"
	code, err := os.ReadFile(filepath.Join(dir, path)) // #nosec G304 -- the fixture's copy
	if err != nil {
		t.Fatal(err)
	}
	argv := []string{"swift", "test"}
	inv := lang.Cmd(argv)
	ff := func(cmd []string) (FailFastRun, bool) {
		out, stop, ok := lang.FailFastFor(swift, inv.WithArgv(cmd))
		return FailFastRun{Cmd: out, StopAt: stop}, ok
	}
	w := NewWorkspaceRunner(dir, 10*time.Minute, WithSourceMtimeGrain(lang.SourceMtimeGrain(swift)))
	rep, err := Score(context.Background(), w, nil, path, string(code),
		[]Mutant{{ID: "sub", Search: "a + b", Replace: "a - b"}}, argv,
		WithMutantFailFast(ff),
		WithCommandRewrite(lang.ReportArgv(swift, inv)),
		WithFailureParser(lang.FailureParserFor(swift, inv)),
		WithKillConfirmer(lang.KillerCmdFor(swift, inv)))
	if err != nil {
		t.Fatal(err)
	}
	if !rep.FailFast {
		t.Fatalf("fail-fast not used: %q", rep.FailFastNote)
	}
	g := rep.PerMutant["sub"]
	if len(rep.Killed) != 1 || g.KilledBy != "AdderTests.testA" {
		t.Fatalf("killed %v by %q, want sub by AdderTests.testA (unmeasured: %v)", rep.Killed, g.KilledBy, rep.UnmeasuredReasons)
	}
	if g.KillConfirmation != KillConfirmedRepeated {
		t.Errorf("KillConfirmation = %q, want %q: a stopped run writes no record, so its kill is confirmed by a repeat", g.KillConfirmation, KillConfirmedRepeated)
	}
	if g.Duration >= 17*time.Second {
		t.Fatalf("the mutant's run took %s (baseline %s): it ran the suite's 24 s of tests instead of stopping at testA", g.Duration, rep.BaselineDuration)
	}
	t.Logf("baseline %s, mutant run %s (rebuild included)", rep.BaselineDuration, g.Duration)
}

// runningUnder lists the processes whose working directory is dir, "" for
// none: a test process of a run in dir runs there.
func runningUnder(t *testing.T, dir string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	procs, _ := filepath.Glob("/proc/[0-9]*/cwd")
	var left []string
	for _, p := range procs {
		if cwd, err := os.Readlink(p); err == nil && (cwd == real || strings.HasPrefix(cwd, real+"/")) {
			comm, _ := os.ReadFile(filepath.Join(filepath.Dir(p), "cmdline"))
			left = append(left, filepath.Dir(p)+": "+strings.ReplaceAll(string(comm), "\x00", " "))
		}
	}
	return strings.Join(left, "\n")
}
