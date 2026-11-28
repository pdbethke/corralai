// SPDX-License-Identifier: Elastic-2.0

package lang

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A runner with no stop-at-first-failure flag and a FailureLine gets its
// command back unchanged and the line to stop at; a runner with a flag gets
// the flag and no line; and the same commands are refused for both, so a
// shell-wrapped Swift command is never stopped by its output either.
func TestFailFastForGivesSwiftItsFailureLineAndOthersTheirFlag(t *testing.T) {
	swift, _ := ByName("swift")
	py, _ := ByName("python")

	cmd, stop, ok := FailFastFor(swift, Invocation{Argv: []string{"swift", "test", "--filter", "X"}})
	if !ok || stop == nil || !slices.Equal(cmd, []string{"swift", "test", "--filter", "X"}) {
		t.Fatalf("swift test: got cmd=%q stop-set=%v ok=%v, want the command unchanged and a stop line", cmd, stop != nil, ok)
	}
	cmd, stop, ok = FailFastFor(py, Invocation{Argv: []string{"python3", "-m", "pytest"}})
	if !ok || stop != nil || !slices.Contains(cmd, "-x") {
		t.Fatalf("pytest: got cmd=%q stop-set=%v ok=%v, want -x and no stop line", cmd, stop != nil, ok)
	}
	for _, argv := range [][]string{
		{"sh", "-c", "swift test"},
		{"env", "A=1", "sh", "-c", "swift test"},
		{"make", "test"},
	} {
		if _, _, ok := FailFastFor(swift, Invocation{Argv: argv}); ok {
			t.Errorf("%q: got a fail-fast, want none (the rules FailFastArgsFor applies to a flag)", argv)
		}
	}
	if _, _, ok := FailFastFor(swift, Invocation{Argv: []string{"swift", "test"}, Runner: "some-other-row"}); ok {
		t.Error("a --runner naming another row still got Swift's stop line")
	}
}

// The stop line must be one a passing run never prints, or every mutant
// would be stopped and read as killed. Over every committed capture of a
// real Swift run: no line of a run that passed matches, and each failing
// run's first match is a line swiftPrintedFailures reads as that test's
// failure, so the line that stops the run is the one that names its killer.
func TestSwiftFailureLineMatchesOnlyAFinishedFailure(t *testing.T) {
	for _, name := range []string{"swift-pass.txt", "swift-hook-pass-6.3.2.txt", "swift-hook-pass-6.4.2.txt", "swift-hook-unhooked-pass-6.3.2.txt", "swift-hook-unhooked-pass-6.4.2.txt"} {
		for _, line := range fixtureLines(t, name) {
			if swiftFailureLine(line) {
				t.Errorf("%s: a passing run's line stops the run: %q", name, line)
			}
		}
	}
	for _, name := range []string{"swift-fail-testing.txt", "swift-fail-xctest.txt", "swift-hook-fail-6.3.2.txt", "swift-hook-fail-6.4.2.txt"} {
		var first string
		for _, line := range fixtureLines(t, name) {
			if swiftFailureLine(line) {
				first = line
				break
			}
		}
		if first == "" {
			t.Errorf("%s: a failing run printed no line that stops it", name)
			continue
		}
		if got := swiftPrintedFailures(first); len(got) != 1 {
			t.Errorf("%s: the stop line %q names %q, want one failing test", name, first, got)
		}
	}
	for _, line := range []string{
		`✘ Test a() recorded an issue at AdderSTTests.swift:5:20: Expectation failed`,
		`✘ Suite Arith failed after 15.001 seconds with 1 issue.`,
		`✘ Test run with 2 tests in 1 suite failed after 15.001 seconds with 1 issue.`,
		`Test Case 'AdderTests.testB' passed (15.0 seconds)`,
		`	 Executed 2 tests, with 1 failure (0 unexpected) in 15.001 (15.001) seconds`,
	} {
		if swiftFailureLine(line) {
			t.Errorf("stops at %q, which is not a test that has finished failing", line)
		}
	}
	for _, line := range []string{
		"✘ Test a() failed after 0.001 seconds with 1 issue.\r",
		`✘ Test "adds two numbers" failed after 0.001 seconds with 1 issue.`,
		"Test Case 'AdderTests.testA' failed (0.001 seconds)",
	} {
		if !swiftFailureLine(line) {
			t.Errorf("does not stop at %q", line)
		}
	}
}

func fixtureLines(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "runners", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(string(b), "\n")
}
