// SPDX-License-Identifier: Elastic-2.0

package lang

import (
	"slices"
	"strings"
)

// cmdHasWord reports whether cmd runs the program called name: a word that
// IS name (or a path ending in it, e.g. .venv/bin/pytest) where a program's
// name stands (programPositions). Whole-word only, deliberately: a substring
// match would fire on `sh -c "pytest ..."`, where appending a flag adds a
// positional argument to sh — which becomes $0 — instead of an option to the
// runner. And at a program's position only: the same word as a make target, a
// tox environment, a directory or a package (`make pytest`, `tox -e pytest`,
// `discover -s tests/pytest`, `cargo test -p nextest`) once selected that
// runner's row, and its flags were appended to a command that is not its
// (CR-20261214-15).
func cmdHasWord(cmd []string, name string) bool { return wordIndex(cmd, name) >= 0 }

// wordIndex is the index of the first word in cmd that names name by
// cmdHasWord's rule, or -1.
func wordIndex(cmd []string, name string) int {
	for _, i := range programPositions(cmd) {
		if programName(cmd[i]) == name {
			return i
		}
	}
	return -1
}

// AppendFailFast appends args to cmd, unless there is nothing to append, the
// command is shell-wrapped, or a flag from args is already present (an
// operator who wrote -x themselves must not get a second one).
//
// It NEVER inserts: appending is the only position that is correct for every
// runner here (`python -m pytest` would break on an insert after argv[0]), and
// pytest, go test, jest, mocha and phpunit all accept their options after
// their positional arguments.
func AppendFailFast(cmd, args []string) []string {
	if len(cmd) == 0 || len(args) == 0 || cmdIsShellWrapped(cmd) {
		return cmd
	}
	for _, a := range args {
		flag := strings.SplitN(a, "=", 2)[0]
		for _, c := range cmd {
			if c == flag || strings.HasPrefix(c, flag+"=") {
				return cmd
			}
		}
	}
	out := make([]string, 0, len(cmd)+len(args))
	out = append(out, cmd...)
	return append(out, args...)
}

// FailFastCmd is inv's command with its runner's stop-at-first-failure flag
// (FailFastArgsFor) placed where the runner reads it, or ok=false where
// FailFastArgsFor gives none. For MUTANT runs only, for the reasons
// FailFastArgsFor gives.
//
// A runner named in the command gets the flag after its word and before its
// own `--`, or where its row's OptionsEnd says its options end (optionsEnd,
// the rule ReportCmd uses; go test's end at -args): appended after that
// separator the flag is a positional argument, a path to pytest or an
// argument to cargo's test binary, and nextest then refuses the run (exit 96,
// "failed to parse test binary arguments", cargo-nextest 0.9.148), which the
// scorer would read as a kill. A launcher script (`npm test`) gets it
// appended, after the launcher's separator, where FailFastArgsFor's args
// already say to put it. A command that already carries one of the args
// before the separator is returned unchanged, ok still true, so a caller can
// tell "the operator asked for it" from "this runner has none".
func FailFastCmd(p Plugin, inv Invocation) ([]string, bool) {
	args, ok := FailFastArgsFor(p, inv)
	if !ok {
		return nil, false
	}
	cmd := inv.Argv
	end := len(cmd)
	if inv.Script == nil {
		if r, named := namedRunner(p, inv.detectWords()); named {
			if at := runnerWordIndex(cmd, r); at >= 0 {
				end = optionsEnd(r, cmd, at)
			}
		}
	}
	if len(AppendFailFast(cmd[:end], args)) == end {
		return slices.Clone(cmd), true
	}
	out := make([]string, 0, len(cmd)+len(args))
	out = append(out, cmd[:end]...)
	out = append(out, args...)
	return append(out, cmd[end:]...), true
}

// FailFastArgsFor is the stop-at-first-failure flag of the runner testCmd
// names, for MUTANT runs only, or ok=false.
//
// WHY IT EXISTS. Scoring costs O(mutants × the target's suite runtime), and a
// KILLED mutant needs exactly ONE failing test to be killed — the rest of the
// selected set is paid for and then discarded. pytest -x, go test -failfast,
// jest --bail and phpunit --stop-on-failure all stop at the first failure, so
// the average killed mutant costs the tests up to its killer instead of the
// whole set. `killed_by` already records the FIRST failure the runner named,
// so nothing recorded changes either.
//
// IT MUST NEVER BE USED ON THE BASELINE. A green baseline is the claim that
// the suite passes; a baseline that stopped early would certify a suite corral
// never fully ran.
//
// THE FLAG IS THE RUNNER'S, NOT THE LANGUAGE'S. A Python repo may be graded by
// pytest or by unittest; a JS repo by node --test, jest, mocha or vitest, and
// only some of those have such a flag. So the decision is made from the
// COMMAND, and a command whose runner corral does not recognise gets ok=false
// — no flag, unchanged behaviour. This matters more than it looks: an
// unrecognised flag makes the runner exit NON-ZERO, which the scorer reads as
// a KILL, so a wrong guess here would silently inflate every kill rate to
// 1.00. adequacy re-runs the compliant baseline once WITH these args before
// trusting them for exactly that reason; this list stays conservative anyway.
//
// So the flag lives on the runner's row, and is offered only when the
// command, or the one-command package script it runs, NAMES that row: a
// language's Default row, answered for a command no row recognises, never
// adds one, and neither does a --runner the command words do not name.
func FailFastArgsFor(p Plugin, inv Invocation) ([]string, bool) {
	r, ok := failFastRow(p, inv)
	if !ok || len(r.FailFast) == 0 {
		return nil, false
	}
	if inv.Script != nil && inv.Pass != "" && !slices.Contains(inv.Argv, inv.Pass) {
		// Through a launcher the flag reaches the script only after its
		// separator: `npm test -- --bail`.
		return append([]string{inv.Pass}, r.FailFast...), true
	}
	return slices.Clone(r.FailFast), true
}

// failFastRow is the row whose fail-fast inv's command may use, by the rules
// FailFastArgsFor gives: the command, or the one-command package script it
// runs, NAMES the row, nothing wraps it in a shell, and a --runner names the
// same row. One rule for the flag and for the stop line (FailFastFor), so
// the two cannot disagree about which commands a row's fail-fast reaches.
func failFastRow(p Plugin, inv Invocation) (Runner, bool) {
	words := inv.detectWords()
	if cmdIsShellWrapped(inv.Argv) || cmdIsShellWrapped(words) || (inv.Script != nil && !inv.Narrow) {
		return Runner{}, false
	}
	r, ok := namedRunner(p, words)
	if !ok || (inv.Runner != "" && r.ID != inv.Runner) {
		return Runner{}, false
	}
	// A shell behind a prefix (`env A=1 sh -c pytest`) is a wrapper too, by
	// the rule ReportCmd uses: the flag would be the script's $1. A row
	// detected without a word places its runner through At (go test's is
	// `test`, goTestAt), and the words before it are checked.
	if shellWrappedBefore(words, runnerWordIndex(words, r)) {
		return Runner{}, false
	}
	return r, true
}

// FailFastFor is how a MUTANT's run of inv's command stops at its first
// failing test, or ok=false: the command with the runner's flag
// (FailFastCmd), stop nil; or, for a row with no flag and a FailureLine, the
// command unchanged and stop that line, for the jail to stop the run at
// (adequacy.FailFastRun). The one door both kinds go through, under
// failFastRow's rules, and for mutant runs only, as FailFastArgsFor says.
func FailFastFor(p Plugin, inv Invocation) (cmd []string, stop func(line string) bool, ok bool) {
	if out, ok := FailFastCmd(p, inv); ok {
		return out, nil, true
	}
	r, ok := failFastRow(p, inv)
	if !ok || len(r.FailFast) > 0 || r.FailureLine == nil {
		return nil, nil, false
	}
	return slices.Clone(inv.Argv), r.FailureLine, true
}
