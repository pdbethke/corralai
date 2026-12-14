// SPDX-License-Identifier: Elastic-2.0

package lang

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// Runner is everything corral knows about one test runner. One row per
// runner, declared once: what stops it at the first failure, what lists its
// tests, what runs one alone, how it reports a failure. These are facts about
// a RUNNER, not a language — vitest is the same tool under javascript and
// typescript, and a Python repository may be graded by pytest or unittest —
// so a per-language method had to re-detect the runner each time it was
// asked, and two languages sharing a runner held two copies of it.
//
// A nil or empty field means "this runner has none", never a guess, exactly
// as langSpec's zero fields do. Detection happens in one place, RunnerFor.
type Runner struct {
	Name string
	// ID is the row's --runner value: lowercase words joined by hyphens.
	ID        string
	Languages []string // plugin names whose commands this runner runs
	// Default marks the row RunnerFor answers for its languages when no row
	// is detected in the command. Each language has exactly one.
	Default bool
	// Words are command words that name the runner (whole-word, as cmdHasWord
	// matches; in a shell-wrapped script, the word in command position).
	Words []string
	// Detect replaces Words where a word cannot say it (go test vs go build,
	// cargo test vs cargo nextest). It reads argv only, never a script.
	Detect func(argv []string) bool
	// At is where the runner's word is in argv, -1 when it is not there, for
	// a row Words cannot place: an entry script (node
	// ./node_modules/jest/bin/jest.js) or a subcommand (cargo nextest).
	// ReportCmd reads the runner's options from there. nil: the first of
	// Words.
	At func(argv []string) int
	// OptionsEnd is where the runner's options end, for a runner whose
	// options do not run to its own `--` or the command's end
	// (runnerOptionsEnd): node reads its options only before the first file,
	// so a flag after one is handed to the test files, and its options end
	// right after `--test`, where nodeWith puts its own; go test's end at
	// -args, after which every word is the test binary's
	// (goTestOptionsEnd). at is At's answer.
	// nil: runnerOptionsEnd. ReportCmd and FailFastCmd both place what they
	// add there (optionsEnd).
	OptionsEnd func(argv []string, at int) int

	// FailFast is the runner's stop-at-first-failure flag, appended only to a
	// command that NAMES this runner and is not shell-wrapped (see
	// FailFastArgsFor for why a wrong guess inflates the kill rate).
	FailFast []string
	// FailureLine reports whether one line a run prints is the line the
	// runner prints when a test has just failed, for a runner with no
	// FailFast flag: corral then stops a MUTANT's run at the first such line
	// by killing it (FailFastFor, adequacy.FailFastRun), where the jail can
	// watch a run's output. It must match only a line printed once a test
	// has finished failing, never one a passing run prints: adequacy proves
	// that on the healthy suite before any mutant is stopped by it, as it
	// proves a flag. nil for a runner with a flag, or none known.
	FailureLine func(line string) bool
	// ReportArgs are the flags that make the runner print, whatever the
	// project's own configuration says, the lines this row's failure readers
	// (FirstFailure, FailedTests) read. A project's config can hide them:
	// pytest prints a `FAILED <node id>` line only for the report characters
	// -r asks for, and a project whose addopts set its own -r (starlette's
	// -rXs) replaces the default fE, so the readers name nothing. These are
	// appended to every command grading runs (ReportCmd says where and when),
	// and they may change only what is printed, never what passes or fails.
	// nil for a runner whose failure lines no project setting is known to
	// hide, or whose override flag has not been run; the parity table's
	// "readable-failures" exemptions say which.
	//
	// pytest: -rfE. pytest keeps the LAST -r it is given (an option stored,
	// not added to; verified on pytest 5.4.3, 6.2.5, 9.1.1 and 9.2.0, whose
	// default is fE), and addopts are read before the command line, so the
	// appended -rfE wins over the project's -r and over an -r the operator
	// wrote earlier in the command. Their extra report characters (s, x, X,
	// p...) are therefore lost from corral's captured output. That is
	// accepted rather than merged: those summary lines are output only, corral
	// reads none of them, the operator's own runs outside corral are
	// untouched, and a merge could not be exact, since the project's -r lives
	// in config files corral does not read and an operator's -r can hide in a
	// short-option cluster (-vrs).
	ReportArgs []string
	// ReportHook has the runner itself record which tests failed, in marker
	// lines the row's failure readers read in preference to the runner's
	// printed lines: no report setting of the project's reaches them, and
	// they carry an id whole, spaces included. nil for a runner corral has
	// built no such hook for; the parity table's "failure-hook" exemptions
	// say why for each language. ReportCmd applies it after ReportArgs, to
	// the same commands.
	ReportHook *ReportHook
	// ListCmd enumerates the tests the command (or, for runners that ignore
	// it, the test file) runs; ParseList reads its stdout into ids.
	ListCmd   func(argv []string, testPath string) ([]string, bool)
	ParseList func(stdout string) []string
	// SingleCmd runs exactly one test id.
	SingleCmd func(argv []string, testPath, id string) ([]string, bool)
	// ResolveByList: a critic's file-relative name is mapped onto a listed id
	// (ResolveListedTest) before SingleCmd, because the runner's ids carry a
	// prefix the source does not (Rust's module path).
	ResolveByList bool
	// ListsFullNames: ParseList builds ids with idFromFull, so a nested
	// test's groups are one space-joined segment ("Outer Inner::leaf") and
	// resolveForRow also takes the "Outer::Inner::leaf" spelling of it.
	ListsFullNames bool
	// Coruns reports whether running id alone would also run other: the
	// runner selects by a pattern a second listed test can match too. nil
	// means its ids are exact. ResolveForRun refuses an id that coruns.
	Coruns func(id, other string) bool
	// FirstFailure names the first failing test in the runner's output (a
	// label, never a grade); Flaky names tests that passed only on a retry.
	FirstFailure func(output []byte) string
	Flaky        func(output []byte) []string
	// KillerCmd is the run's own argv, narrowed by name to the test
	// FirstFailure named, so that it runs that test without the rest of the
	// suite. No file is needed, because argv already scopes the files. false
	// when argv carries a filter of its own, or the id cannot be narrowed to.
	KillerCmd func(argv []string, killedBy string) ([]string, bool)
	// FailedTests and DeselectCmd let a partly failing authored test be
	// salvaged: the failing ids, and argv rerun without them. DeselectCmd is
	// shaped like SingleCmd, and refuses as it does (a name filter already in
	// argv, a launcher that takes no arguments): a skip handed to the wrong
	// program, or ORed with the operator's own filter, runs a set nobody chose.
	FailedTests func(output string) []string
	DeselectCmd func(argv, ids []string) ([]string, bool)
	// SelectCmd is DeselectCmd's converse: argv — a command the selection
	// engine built to run one unit — rerun with ONLY the tests ids, each by
	// its exact name. It refuses as DeselectCmd does (a name filter already
	// in argv, which the ids would be ORed with; a command it cannot read)
	// and refuses an empty list. It is what keeps an authored test that
	// shares its unit with the developer's own tests (an inline Rust block,
	// lang.InlineTestIDs) running alone. nil on a row whose units hold only
	// the authored file, where the unit alone already is.
	SelectCmd func(argv, ids []string) ([]string, bool)
	// FailedUnits names the units (UnitNoun) the runner's output reports
	// failing, a file that failed to load included, in report order and each
	// once, in the spelling ParseUnits gives them; nil when the output names
	// none it can read. It is what a red baseline is retried without when no
	// unit in it failed alone in the evidence pass (reposcan.
	// WithoutBaselineRedUnits). Optional per runner, as EvidenceArgs is: a row
	// without it retries nothing a second time, which is the run's answer
	// before it existed. Callers go through FailedUnitsFor.
	FailedUnits func(output string) []string
	// ListUnits is the command that lists the test UNITS argv collects —
	// the smallest thing the runner runs on its own (a test file for the
	// JavaScript runners) — and ParseUnits reads its stdout into unit names
	// as the runner printed them: ParseUnitList makes them repository-
	// relative. UnitCmd is argv running exactly one unit with every operator
	// flag kept; it refuses (ok=false) where it cannot, as SingleCmd does: a
	// name filter already in argv, file arguments it cannot tell from flag
	// values, a launcher that takes no arguments. UnitCoruns reports whether
	// running unit would also run other (the runner selects by a pattern a
	// second listed unit can match); nil means a unit run is exact.
	ListUnits  func(argv []string) ([]string, bool)
	ParseUnits func(stdout string) []string
	// ListUnitsSetup is shell the listing runs before its command, for a
	// runner whose listing needs something beside it (PHPUnit: a file PHP
	// loads into the listing). It may write only under "$d", the listing's
	// own temporary directory, removed when the listing ends, and export
	// what the command reads. "" on every row whose listing is the command
	// alone.
	ListUnitsSetup string
	UnitCmd        func(argv []string, unit string) ([]string, bool)
	UnitCoruns     func(unit, other string) bool
	// CollectionBase is argv with the operator's collection targets removed,
	// so appending a chosen set NARROWS the run instead of joining a
	// directory argv already names (pytest `tests/` plus a node id still
	// collects the whole directory). nil means appending narrows as it is:
	// argv is the base. An error is an argv it cannot strip without guessing
	// which words are targets; the caller then narrows nothing and grades by
	// the whole command.
	CollectionBase func(argv []string, repoRoot string) ([]string, error)
	// TestsCmd is base (a CollectionBase result) running exactly these test
	// ids with every operator flag kept; it refuses (ok=false) where it
	// cannot, as SingleCmd does.
	TestsCmd func(base []string, ids []string) ([]string, bool)
	// TestUnit names the unit a test id belongs to, in a spelling TestsCmd
	// accepts in place of the id (pytest: the file before "::"). It is what
	// a selection whose ids would overflow the command line widens to: a
	// coarser set, still the evidence's, never the whole suite. nil means
	// the row's ids cannot be widened; a caller then runs the selection it
	// already had.
	TestUnit func(id string) string
	// UnitsCmd is argv running exactly these units (the multi-unit UnitCmd),
	// refusing wherever UnitCmd would, and refusing a list that is not a set
	// (empty, an empty name, a name twice). UnitCmd(argv, u) is
	// UnitsCmd(argv, [u]) on every row. UnitsCoruns reports whether a run of
	// units would also run other, as UnitCoruns does for one; nil means a
	// multi-unit run is exact. UnitForFile names the unit a test file
	// (repository-relative) belongs to, in the spelling the row lists units
	// in, so the authored test is run in the unit it was written into even
	// when no listing named that unit. It reads the repository's own
	// manifests under repoRoot where the unit's name is declared there (Go's
	// module path, a Cargo package name); ok=false when no unit the row can
	// run holds the file. All three are nil on a runner with no unit pass.
	UnitsCmd func(argv []string, units []string) ([]string, bool)
	// UnitsApart reads the unit listing's own output (ListUnitsCmd's stdout)
	// and returns why this runner, at the version that listing shows, runs
	// only one unit per command, or "" when UnitsCmd's several-unit form
	// runs every unit it names. Optional: a row without it runs them
	// together. Callers go through UnitsApartFromListing; the evidence pass
	// records the answer on the map (testmap.Map.UnitsApart), and the
	// selection engine then names one unit per command or none.
	UnitsApart  func(listing string) string
	UnitsCoruns func(units []string, other string) bool
	UnitForFile func(repoRoot, testFile string) (string, bool)
	// UnitNoun is what one of this row's units IS, in the plural, as the
	// scan line counts them: "graded by 4 of 1,339 test files". A unit is
	// a file for jest, a package for go test and a target for cargo, and a
	// line that called all three "tests" would claim a finer grain than the
	// run measured. Every row with a unit pass names one and no row has a
	// fallback noun (TestEveryUnitRowNamesItsUnitNoun); "" on a row with no
	// unit pass.
	UnitNoun string
	// CarryArgs is the operator args a selected command must keep when the
	// authored pass rebuilds argv from the base (pytest --deselect): the one
	// thing a caller may legitimately add back to a narrowed command.
	CarryArgs func(argv []string) []string
	// UnitNoCoverage is what a one-unit run of this runner means when its
	// coverage report names no project file at all — no entry, nothing
	// disclosed — measured, with what to do about it; "" when the runner
	// has no such known cause and the general "unparseable" reason stands.
	UnitNoCoverage string
	// EvidenceArgs is a unit command (UnitRunCmd's result) with the flags
	// the unit EVIDENCE pass needs and grading does not: the pass runs each
	// unit alone under coverage to learn what it executes, and a flag that
	// changes how the runner schedules its workers can change what coverage
	// those workers write without changing whether the tests pass. Grading
	// never sees these flags; its own no-replay rewrite is RunCacheArgs.
	// nil means the evidence pass runs the unit
	// command unchanged; the field is optional per runner, so the parity
	// table holds no entry for it. Callers go through EvidenceUnitCmd and
	// EvidenceNote, never the field. It must also accept the operator's own
	// argv: EvidenceNote applies it there to name what it adds and
	// replaces, and the unit pass's cache key digests it over that argv.
	//
	// vitest sets it because its forks pool SIGTERMs its workers, which then
	// write no V8 coverage: the pass recorded only what the main process
	// and subprocesses wrote, and called the unit clean. Measured
	// 2026-10-27 on vitest 5.0.3: three forks-pool units executed 1, 4 and
	// 13 source files that way (n=1), and 40, 11 and 59 with --pool=threads
	// (n=3, identical each run). A SIGTERM handler calling v8.takeCoverage
	// recovered worker coverage for 30 and then 84 of 93 files on two runs
	// of the same batch, so it is not a fix.
	EvidenceArgs func(unitCmd []string) []string
	// EvidenceCache is the tool cache a pass shares among its runs
	// (EvidenceCache says how), or nil for none: each run then starts from
	// the empty cache a jailed run always had. The unit evidence pass reads
	// it through EvidenceCacheFor, grading through RunCacheFor and
	// RunCacheCmd (RunCacheArgs); the support page's
	// run-cache row is this field. Callers go through those, never the
	// field.
	//
	// go test and gotestsum set it to GOCACHE: every jailed unit rebuilt
	// the standard library and the module's dependencies from nothing,
	// 6.21 s against 1.96 s with a warm cache for one corral package and
	// 15.07 s against 11.13 s for another (n=3 each, one worker). Their
	// EvidenceArgs add -count=1 for the same reason: see goEvidenceArgs.
	EvidenceCache *EvidenceCache
	// RunCacheArgs is what grading does to a command it hands the jail when
	// the row's cache is shared: the no-replay rewrite and what became of
	// the command (RunCacheRewrite). Optional, and meaningful only with an
	// EvidenceCache; callers go through RunCacheCmd. It is not EvidenceArgs:
	// grading's commands carry filters and a test-binary tail a unit
	// command never does, and a command it cannot read must say so.
	RunCacheArgs func(cmd []string) ([]string, RunCacheRewrite)
	// VersionCmd is argv with everything after the runner's own binary
	// replaced by its version flag: the command that prints the version of the
	// runner argv runs, in the form argv launches it (the entry script behind
	// a host interpreter, the module behind `python3 -m`). It refuses
	// (ok=false) where argv does not show the binary: a package script, a
	// shell-wrapped command. Optional per runner, as EvidenceArgs is, so the
	// parity table holds no entry for it; a row without one is recorded as
	// "not read", never as absent. Set only where the runner's real
	// `--version` output was captured (testdata/runners/*-version.txt).
	// Callers go through the row, never a plugin.
	VersionCmd func(argv []string) ([]string, bool)
	// Disclose is what the scan line says about running this runner in
	// repoDir; PreflightBin is the binary that must be on PATH.
	Disclose     func(repoDir string, argv []string) []string
	PreflightBin func(argv []string) string
	// Note qualifies a capability the row borrows from another runner, for
	// the support page: what it really runs, or what was not run against it.
	Note string
}

// goTestCmd matches an actual `go test` invocation and nothing else: a
// Makefile wrapper or a gotestsum shape is not one.
func goTestCmd(argv []string) bool {
	return len(argv) >= 2 && isGoBinary(argv[0]) && argv[1] == "test"
}

func goListCmd(_ []string, testPath string) ([]string, bool) { return goListTestsCmd(testPath) }
func goSingleCmd(_ []string, testPath, id string) ([]string, bool) {
	return goSingleTestCmd(testPath, id)
}
func pyListCmd(_ []string, testPath string) ([]string, bool) { return pyListTestsCmd(testPath) }
func pySingleCmd(_ []string, testPath, id string) ([]string, bool) {
	return pySingleTestCmd(testPath, id)
}

// pyTestsCmd appends the chosen node ids to base. It copies base: Select
// built Cmd the same way, and a shared backing array would let two commands
// overwrite each other's ids.
func pyTestsCmd(base, ids []string) ([]string, bool) {
	return append(append([]string{}, base...), ids...), true
}

// pyTestUnit is the file a pytest node id lives in: everything before its
// first "::". pytest collects a file named on the command line as it
// collects a node id, so the file stands in for its ids.
func pyTestUnit(id string) string { return strings.SplitN(id, "::", 2)[0] }

// runners is the table. ORDER IS LOAD-BEARING: RunnerFor takes the first row
// that matches, so a row whose command also contains a more general row's
// word comes first (cargo nextest before cargo test, jest and mocha before
// vitest). go test comes before gotestsum for the opposite reason: its Detect
// is exact (argv[0] go, argv[1] test), and gotestsum's word would otherwise
// claim `go test ./cmd/gotestsum`.
var runners = []Runner{
	{
		// -failfast stops after the first test binary failure.
		Name: "go test", ID: "go-test", Languages: []string{"go"}, Default: true, Detect: goTestCmd,
		At: goTestAt, OptionsEnd: goTestOptionsEnd,
		FailFast: []string{"-failfast"},
		ListCmd:  goListCmd, ParseList: goParseTestList, SingleCmd: goSingleCmd,
		FirstFailure: goFirstFailure, FailedTests: goFailedTests, DeselectCmd: goDeselectCmd, KillerCmd: goKillerCmd,
		ListUnits: goTestListUnits, ParseUnits: goParseUnits, UnitCmd: oneUnit(goTestUnitsCmd),
		UnitsCmd: goTestUnitsCmd, UnitForFile: goUnitForFile, UnitNoun: "packages",
		EvidenceArgs: goTestEvidenceArgs, EvidenceCache: goEvidenceCache, RunCacheArgs: goRunCacheArgs,
		Note: "one-package and several-package runs and their `go list` listing verified on go 1.26; -failfast is added before the operator's -args (after it, the test binary refuses it and a passing run exits 1, measured on go 1.26.11); a failing test is read from its `--- FAIL:` line, also where go prints it after a test's own output that did not end in a newline (go 1.26.11); the unit evidence pass runs each package with -count=1 over one GOCACHE the pass shares, warmed by its first package and frozen for the rest, so a cached test result is never read as a run",
	},
	{
		Name: "gotestsum", ID: "gotestsum", Languages: []string{"go"}, Words: []string{"gotestsum"},
		ListCmd: goListCmd, ParseList: goParseTestList, SingleCmd: goSingleCmd,
		FirstFailure: goFirstFailure,
		ListUnits:    gotestsumListUnits, ParseUnits: goParseUnits, UnitCmd: oneUnit(gotestsumUnitsCmd),
		UnitsCmd: gotestsumUnitsCmd, UnitForFile: goUnitForFile, UnitNoun: "packages",
		EvidenceArgs: gotestsumEvidenceArgs, EvidenceCache: goEvidenceCache, RunCacheArgs: goRunCacheArgs,
		Note: "listing and one-test runs use `go test` itself; the killing test is read from `--- FAIL:` lines, which gotestsum passes through for a failed test but was not run here; units are listed with `go list` and one or several packages run through gotestsum, verified on gotestsum 1.13; the unit evidence pass adds -count=1 after its `--` and shares one GOCACHE as for go test (not run through gotestsum)",
	},
	{
		Name: "pytest", ID: "pytest", Languages: []string{"python"}, Default: true, Words: []string{"pytest"},
		FailFast: []string{"-x"}, ReportArgs: []string{"-rfE"}, ReportHook: pyReportHook,
		ListCmd: pyListCmd, ParseList: pyParseTestList, SingleCmd: pySingleCmd,
		FirstFailure: pyFirstFailure, FailedTests: pyFailedTests, DeselectCmd: pyDeselectCmd, KillerCmd: pyKillerCmd,
		CollectionBase: pyCollectionBase, TestsCmd: pyTestsCmd, TestUnit: pyTestUnit, CarryArgs: deselectArgs,
		VersionCmd: versionAtWord("pytest"),
		Note:       "every graded run corral can rewrite (the command names pytest, is not shell-wrapped and is not a package script) goes through `sh -c` with a pytest plugin of corral's own loaded through `PYTEST_PLUGINS`, which records each failing test from pytest's own reports; corral reads the killing test from that record, so a project's `-r`, `--no-summary` or `-p no:terminal` does not hide it and an id with a space in it is whole. A run the plugin does not load in is repeated without it, so its result is the command's own. Not wrapped: Windows (the wrapper is a POSIX shell script), and pytest behind tox, nox, docker or podman or under `python -I`/`-E`, where the plugin could not load. Run on pytest 9.1.1, on Linux in the bubblewrap sandbox and on the workspace substrate; the macOS sandbox, the container backend and pytest-xdist (where the plugin records on the controller alone) were not run. The record is the last thing a run prints, so one larger than the 64 KiB of output corral keeps is not read. -rfE is still added, after the project's own options, so the printed `FAILED` lines are there too: they are what corral reads when the plugin's record is missing or cut short, and for a command it does not wrap; pytest keeping the last -r it is given was verified on pytest 5.4.3, 6.2.5, 9.1.1 and 9.2.0. The printed lines alone are still hidden by `--no-summary` and `-p no:terminal` (measured on pytest 9.1.1), and cut an id at its first space",
	},
	{
		// No salvage: unittest exits 2 on pytest's --deselect, so a rerun
		// with it could never pass. No FirstFailure: pytest's parser needs a
		// `FAILED <node id>` line unittest never prints. List and single-test
		// commands are pytest's, as they always were for every Python
		// command; pytest collects unittest suites.
		Name: "unittest", ID: "unittest", Languages: []string{"python"}, Words: []string{"unittest"},
		FailFast: []string{"--failfast"},
		ListCmd:  pyListCmd, ParseList: pyParseTestList, SingleCmd: pySingleCmd,
		Note: "listing and one-test runs use pytest, which collects unittest suites; they need pytest installed",
	},
	// jest and mocha take --bail, and vitest --bail=1 (it takes a count).
	// vitest was left without one because its spelling was said to have
	// changed across major versions, and an unrecognised flag makes every
	// mutant exit non-zero, which reads as a kill. Measured 2026-11-26:
	// vitest 1.6.1, 2.1.9, 3.2.7, 5.1.0 and 5.1.2 all take --bail=1, stop after the
	// first failing test, and exit 0 with it on a passing suite (vitest 4 was
	// not installed: npm failed). A vitest that refuses it (0.x before 0.29
	// had no --bail) fails the baseline re-run adequacy makes with the flag
	// before trusting it, so the flag is then dropped, never read as kills.
	// node --test has no such flag.
	{
		// Detect adds jest's entry script (node ./node_modules/jest/bin/jest.js,
		// the form AGENTS.md gives for the jail) to the word.
		Name: "jest", ID: "jest", Languages: []string{"javascript", "typescript"}, Words: []string{"jest"}, FailFast: []string{"--bail"},
		Detect: func(argv []string) bool { return jestIndex(argv) >= 0 },
		At:     jestIndex,
		// A reporters list in the project's jest config replaces the
		// default reporter, whose `●` lines the readers take; a reporter
		// named on the command line replaces the config's (measured on jest
		// 30.5.2 with reporters ["summary"] and []).
		ReportArgs: []string{"--reporters=default"},
		ReportHook: jestRecordHook,
		ListCmd:    jestListCmd, ParseList: jestParseList, SingleCmd: jestSingleCmd, ResolveByList: true, Coruns: jestCoruns,
		FirstFailure: firstOf(jestFailedTests), FailedTests: jestFailedTests, DeselectCmd: jestDeselectCmd, FailedUnits: jestFailedUnits, KillerCmd: jestKillerCmd,
		ListUnits: jestListUnits, ParseUnits: jestParseUnits, UnitCmd: oneUnit(jestUnitsCmd), UnitCoruns: jestUnitCoruns,
		UnitsCmd: jestUnitsCmd, UnitsCoruns: eachUnitCoruns(jestUnitCoruns), UnitForFile: fileUnitForFile, UnitNoun: "test files",
		VersionCmd: jestVersionCmd, EvidenceCache: jestRunCache, RunCacheArgs: jestRunCacheArgs,
		Note: "listing, one-test, one-file and several-file runs verified on jest 30.5; --reporters=default verified on jest 30.5.2 against a config whose reporters list hides the failures (testdata/runners/report-jest-*.txt); through a package script corral adds nothing. Every graded run corral can rewrite (the command names jest, is not shell-wrapped or a package script, and names no `--json` or `--outputFile` of its own) goes through `sh -c` with `--json --outputFile=<a temporary file>` added after `--reporters=default`, and corral reads the killing test from jest's JSON record by the id the printed `●` headings give (ancestor titles and title joined by `::`; a title holding ` › `, which the printed heading splits, is whole), then adds the tests the printed headings name that the record does not. Run on jest 30.5.2 on Linux outside the sandbox: exit code unchanged, printed output, on stdout and stderr together (`--json` moves jest-cli's own messages from stdout to stderr), unchanged but for one more line, `Test results written to: <file>`; and the hook writes no project file: a jest config's `json`/`outputFile` (which are command-line options, not configuration), a package.json `jest` block naming them and a configured reporter with an `outputFile` option are not written, with or without the hook, and a testResultsProcessor writes what it writes either way. The record hook was not run on other jest versions, in the bubblewrap sandbox, on the workspace substrate or on macOS, and is not added on Windows. In the sandbox a file's graded runs share one jest cache directory (`--cacheDirectory=/corral-cache` added to every command corral can read as jest's, warmed by the unmutated run and frozen for the rest; jest keeps no test result there, only transformed code keyed by each file's bytes, module metadata and test-file timings), and the unit evidence pass shares one among its units, where a project's own transformer then reports fewer of its lines run in a frozen unit than in the warming one, since it transforms only on a cache miss (measured on jest 30.5.2); a command that sets the cache itself or chooses its tests from jest's records or version control (`--onlyFailures`, `--onlyChanged`, `--changedSince`, `--findRelatedTests` and the like) shares none. Measured in the bubblewrap sandbox on 2026-11-27, three runs each: on iamkun/dayjs at d3e43be (jest 22.4.4, Babel, 794 tests) a run took 3.34 to 3.52 s unshared and 1.17 to 1.28 s frozen on unchanged code, 1.28 to 1.29 s frozen for a mutant in a plugin and 2.56 to 2.74 s for one in src/index.js, which every test imports; on typestack/class-transformer at a2734a5 (jest 26.6.3, ts-jest 26.5.6, 96 tests) 2.13 to 2.88 s unshared, 1.17 to 1.45 s frozen on unchanged code and 2.39 to 2.81 s frozen for a mutant, so a TypeScript mutant saved little; every run failed the same tests shared or not, but class-transformer now shares none: in a project that uses ts-jest (package.json names it or node_modules holds it) no cache is shared, since ts-jest keys a file's output on its own bytes and not the files it imports, and over a warm cache a const enum member changed in an imported file was graded as the original (jest 26.6.3, ts-jest 26.5.6, outside the sandbox); TypeScript compiled by babel-jest shares one, and in the sandbox that same mutant failed over the shared cache (jest 30.5.2, @babel/preset-typescript 7.29.16, a fixture). A record over 30 KiB (lang.RecordPrintMax) is not printed, so that it cannot push the printed lines out of the 64 KiB tail corral keeps of a mutant's run: the wrapper prints one `corral-record-skipped <format> <bytes>` line in its place, and the printed lines are read, as without the hook. A record that is printed still takes its size out of that tail, leaving the printed lines at least 34 KiB, so a failure only the printed lines name can fall out of the tail when the run printed more than that (measured with PHPUnit's edge capture, 40 KiB of printed failure text and a record just under the bound: a throwing setUpBeforeClass and a throwing data provider, named without the hook, were not named with it)",
	},
	{
		ListsFullNames: true,
		Name:           "mocha", ID: "mocha", Languages: []string{"javascript", "typescript"}, Words: []string{"mocha"}, FailFast: []string{"--bail"},
		Detect: func(argv []string) bool { return mochaIndex(argv) >= 0 },
		At:     mochaIndex,
		// A .mocharc reporter (json, tap) replaces spec, whose numbered
		// failure lines the readers take; one on the command line wins
		// (measured on mocha 12.0.3).
		ReportArgs: []string{"--reporter", "spec"},
		ListCmd:    mochaListCmd, ParseList: mochaParseList, SingleCmd: mochaSingleCmd, ResolveByList: true, Coruns: lastFullColl,
		FirstFailure: firstOf(mochaFailures), FailedTests: mochaFailures, DeselectCmd: mochaDeselectCmd, KillerCmd: mochaKillerCmd,
		// No unit form: mocha ADDS a configured spec (.mocharc) to the files
		// on its command line (measured on mocha 11.8.0), so `mocha <file>`
		// runs every configured spec as well, and argv cannot show whether
		// a config names one.
		Note: "listing and one-test runs verified on mocha 11.8 and 12.0 (listing needs mocha 9 or later); a killing test is run alone by `--grep ^<full title>$` added to the failing run's own command, run on mocha 12.0.3 for a nested test, one whose title holds regex characters and a top-level one, one test each (two tests sharing a full title both run); --reporter spec verified on mocha 12.0.3 against a .mocharc json reporter; no unit evidence: its config's spec list is always added to the files on its command line, so it has no one-file run; no failure hook: mocha runs one reporter, the last one named (on mocha 12.0.3, `--reporter spec --reporter xunit` printed none of spec's lines), so a record reporter would replace the spec lines corral reads and the operator sees",
	},
	{
		// Detect adds vitest's entry script to the word; a shell-wrapped
		// script is still read through Words.
		Name: "vitest", ID: "vitest", Languages: []string{"javascript", "typescript"}, Words: []string{"vitest"}, FailFast: []string{"--bail=1"},
		Detect: func(argv []string) bool { return vitestIndex(argv) >= 0 },
		At:     vitestIndex,
		// A reporters list in the project's vitest config (json, junit)
		// replaces the default reporter, whose ` FAIL ` lines the readers
		// take; one on the command line wins (measured on vitest 5.1.0).
		//
		// No ReportHook, on purpose: a JUnit record next to the default
		// reporter would be the hook, and no command line keeps vitest
		// from writing it into a project's file. vitest keeps the options
		// a config gives a reporter whenever the command line names the
		// same reporter (its resolveConfig maps CLI reporter names onto the
		// config's [name, options] pairs), and a reporter's own outputFile
		// wins over --outputFile, so under `reporters: [['junit',
		// {outputFile: 'x.xml'}]]` `--reporter=junit` writes x.xml whatever
		// else is given; the capture script's vitest-outputfile-* checks
		// run each config shape. --reporter=default alone writes no file.
		ReportArgs: []string{"--reporter=default"},
		ListCmd:    vitestListCmd, ParseList: vitestParseList, SingleCmd: vitestSingleCmd, ResolveByList: true, Coruns: vitestCoruns,
		FirstFailure: firstOf(vitestFailures), FailedTests: vitestFailures, DeselectCmd: vitestDeselectCmd, FailedUnits: vitestFailedUnits, KillerCmd: vitestKillerCmd,
		ListUnits: vitestListUnits, ParseUnits: vitestParseUnits, UnitCmd: oneUnit(vitestUnitsCmd), UnitCoruns: vitestUnitCoruns,
		UnitsCmd: vitestUnitsCmd, UnitsCoruns: eachUnitCoruns(vitestUnitCoruns), UnitForFile: fileUnitForFile, UnitNoun: "test files",
		EvidenceArgs:   vitestEvidenceArgs,
		VersionCmd:     vitestVersionCmd,
		UnitNoCoverage: "no worker coverage: the run's V8 coverage named no project file, though corral ran the unit with --pool=threads; that is what vitest's forks pool gives (measured on vitest 3.2.7 and 5.0.3), so check whether the test file itself forces another pool",
		Note:           "listing, one-test, one-file and several-file runs verified on vitest 3.2 and 5.1, salvage on 5.1; --bail=1 on mutant runs verified on vitest 1.6.1, 2.1.9, 3.2.7, 5.1.0 and 5.1.2 (two failing files: one failed, where 2 fail without it; a passing run exits 0 with it), not on vitest 4; --reporter=default verified on vitest 5.1.0 against a config whose reporters list (json) hides the failures; the unit evidence pass runs each file with --pool=threads, because the forks pool wrote no worker coverage (measured on vitest 3.2.7 and 5.0.3); unit evidence counted through corral's vm source-map preload on vitest 3.2.7 and 5.0.3; vitest 1, 2 and 4 were not run. vitest has no failure hook, because corral must never write into a project's file and no command line keeps vitest's JUnit report out of one (measured on vitest 5.1.0, report/vitest-outputfile): `--outputFile=<file>` keeps it out of a config's `outputFile`, a string or an object, but a reporter the config names with options, `reporters: [['junit', {outputFile}]]`, keeps them when the command line names the same reporter, and the report goes to the project's file (`--outputFile.junit=<file>` loses to a config's string `outputFile` as well); so the killing test is read from the printed ` FAIL ` lines alone",
	},
	{
		Name: "node --test", ID: "node-test", Languages: []string{"javascript", "typescript"}, Default: true,
		Detect: func(argv []string) bool {
			return len(argv) > 0 && filepath.Base(argv[0]) == "node" && slices.Contains(argv, "--test")
		},
		// node reads its options only before the first file, so the
		// hook's words go right after `--test` (nodeWith's place).
		At: nodeTestAt, OptionsEnd: func(_ []string, at int) int { return at + 1 },
		ReportHook: nodeRecordHook,
		ListCmd:    nodeListCmd, ParseList: nodeParseList, SingleCmd: nodeSingleCmd, ResolveByList: true, Coruns: nodeCoruns,
		FirstFailure: firstOf(nodeFailedTests), FailedTests: nodeFailedTests, DeselectCmd: nodeDeselectCmd,
		ListUnits: nodeListUnits, ParseUnits: nodeParseUnits, UnitCmd: oneUnit(nodeUnitsCmd),
		UnitsCmd: nodeUnitsCmd, UnitForFile: fileUnitForFile, UnitNoun: "test files",
		Note: "node has no collect-only mode, so listing RUNS the test file once on the unmutated code; verified on node 22.23 and 24.22: listing, one-test, one-file and several-file runs, and salvage, on both (24.22.2 measured 2026-11-10). Through a package script, listing, one-test runs and salvage need `--test` to be the script's last word, since node reads options only before the first file. Every graded run corral can rewrite (the program is node, every word before `--test` is an option or its value, and no reporter or config file is named in the command or in NODE_OPTIONS) goes through `sh -c` with `--test-reporter=tap --test-reporter-destination=stdout --test-reporter=junit --test-reporter-destination=<a temporary file>` added right after `--test`, and corral reads the killing test from node's JUnit record by the same id the printed TAP gives (suites and name joined by `::`), then adds the tests the printed TAP names that the record does not; a file that failed to load and a failing todo test are named by neither. Run on node 22.23.5 on Linux outside the sandbox (printed output and exit code unchanged, on a failing run and a passing one) and node 24.22.1 in a container (exit code unchanged; node 24's spec report is replaced by TAP). Not run: the bubblewrap sandbox, the workspace substrate, macOS. Not wrapped: Windows. A record over 30 KiB (lang.RecordPrintMax) is not printed, so that it cannot push the printed lines out of the 64 KiB tail corral keeps of a mutant's run: the wrapper prints one `corral-record-skipped <format> <bytes>` line in its place, and the printed lines are read, as without the hook. A record that is printed still takes its size out of that tail, leaving the printed lines at least 34 KiB, so a failure only the printed lines name can fall out of the tail when the run printed more than that (measured with PHPUnit's edge capture, 40 KiB of printed failure text and a record just under the bound: a throwing setUpBeforeClass and a throwing data provider, named without the hook, were not named with it)",
	},
	// rspec takes --fail-fast. Minitest is deliberately without one: its own
	// --fail-fast arrived in minitest 5.22, and an older minitest treats an
	// unknown option as an error, which the scorer would read as a kill.
	{
		ListsFullNames: true,
		Name:           "rspec", ID: "rspec", Languages: []string{"ruby"}, Default: true, Words: []string{"rspec"}, FailFast: []string{"--fail-fast"},
		// An .rspec `--format json` or `--format failures` drops the
		// `Failed examples:` list the readers take; a format named on the
		// command line replaces the file's (measured on rspec-core 3.13.6,
		// with documentation too).
		ReportArgs: []string{"--format", "progress"},
		ReportHook: rspecRecordHook,
		ListCmd:    rspecListCmd, ParseList: rspecParseList, SingleCmd: rspecSingleCmd, ResolveByList: true, Coruns: lastFullColl,
		FirstFailure: firstOf(rspecFailedTests), FailedTests: rspecFailedTests, DeselectCmd: rspecDeselectCmd, KillerCmd: rspecKillerCmd,
		ListUnits: rspecListUnits, ParseUnits: rspecParseUnits, UnitCmd: oneUnit(rspecUnitsCmd),
		UnitsCmd: rspecUnitsCmd, UnitForFile: fileUnitForFile, UnitNoun: "test files",
		Note: "listing, one-test, one-file and several-file runs verified on rspec-core 3.13 (one-test runs need 3.12 or later); --format progress verified on rspec-core 3.13.6 against an .rspec `--format json`, and it replaces an .rspec `--format documentation` too. Every graded run corral can rewrite (the command names rspec and is not shell-wrapped) goes through `sh -c` with `--format json --out <a temporary file>` added after `--format progress`, and corral reads the killing test from rspec's JSON record by its full description, the id the printed `Failed examples:` list gives, then adds the examples that list names that the record does not. Run on rspec-core 3.13.6 on Linux outside the sandbox: printed output and exit code unchanged, and the hook writes no project file: an `--out` in ~/.rspec, .rspec or .rspec-local was already replaced by `--format progress` and is not written with or without the hook, while a SPEC_OPTS naming a formatter, or an `--out` of the operator's or a formatter a spec_helper adds, is written with or without it (a SPEC_OPTS formatter replaces corral's, so there no record is written and the printed lines, if any, are read). Not run: other rspec versions, the bubblewrap sandbox, the workspace substrate, macOS. Not wrapped: Windows. A record over 30 KiB (lang.RecordPrintMax) is not printed, so that it cannot push the printed lines out of the 64 KiB tail corral keeps of a mutant's run: the wrapper prints one `corral-record-skipped <format> <bytes>` line in its place, and the printed lines are read, as without the hook. A record that is printed still takes its size out of that tail, leaving the printed lines at least 34 KiB, so a failure only the printed lines name can fall out of the tail when the run printed more than that (measured with PHPUnit's edge capture, 40 KiB of printed failure text and a record just under the bound: a throwing setUpBeforeClass and a throwing data provider, named without the hook, were not named with it)",
	},
	{
		Name: "minitest", ID: "minitest", Languages: []string{"ruby"}, Words: []string{"ruby", "rake", "testrb"},
		FirstFailure: firstOf(minitestFailures), FailedTests: minitestFailures, DeselectCmd: minitestDeselectCmd, KillerCmd: minitestKillerCmd,
		Note: "minitest has no list mode, so it lists no test and runs none alone for the critic; rspec is the Ruby runner that does. A killing test is run alone by `--name /\\A<Class#method>\\z/` after the test file, which minitest 5.20.0 matches against `Class#method` (run on the fixture: one test, nested module included), only when the command is `ruby <file.rb>`; no unit evidence: no listing command; Ruby falls back to name pairing under minitest; no report flags: a reporter the project installs in its own test helper (minitest-reporters, not run here) can replace the printed failures, and no flag undoes it; no failure hook: no option minitest 5.20.0 lists (the --help of the fixture's test file, run) writes a record of the run to a file, and a reporter gem that writes one (minitest-reporters' JUnit reporter, not run) is installed by the project's own test helper, which no command-line word does, so its failures are read from what it prints",
	},
	{
		Name: "phpunit", ID: "phpunit", Languages: []string{"php"}, Default: true, Words: []string{"phpunit"},
		FailFast: []string{"--stop-on-failure"}, ReportHook: phpunitRecordHook,
		FirstFailure: phpFirstFailure, FailedTests: phpFailures, DeselectCmd: phpunitDeselectCmd, KillerCmd: phpunitKillerCmd,
		ListCmd: phpunitListCmd, ParseList: phpunitParseList, SingleCmd: phpunitSingleCmd, ResolveByList: true,
		ListUnits: phpunitListUnits, ParseUnits: phpunitParseUnits, ListUnitsSetup: phpunitUnitsSetup, UnitCmd: oneUnit(phpunitUnitsCmd),
		UnitsCmd: phpunitUnitsCmd, UnitsApart: phpunitUnitsApart, UnitForFile: fileUnitForFile, UnitNoun: "test files",
		Note: "listing, one-test, one-file and several-file runs verified on PHPUnit 11.5, several-file runs also on 10.5 and 12.5; PHPUnit 9 runs only the first of several test files it is given (9.6.39: 1 of 3 tests ran), so where the listing shows PHPUnit 9 corral runs one test file per command and a selection of several runs as the whole command; the test-file listing (`--list-tests`, with PHP naming each test class's file) also on 9.6, 10.5 and 12.5, where one-file runs were run as well; PHPUnit 9 and 10 ignore `--group` and `--exclude-group` when listing, so a command carrying one gets no test-file listing there. Every graded run corral can rewrite (the command names phpunit, is not shell-wrapped or a composer script, and names no `--log-junit` of its own) goes through `sh -c` with `--log-junit <a temporary file>` added after PHPUnit's options, and corral reads the killing test from that JUnit record, errors first as PHPUnit prints them, so a phpunit.xml with testdox=\"true\" (which replaces the printed `N) Class::method` lines) does not hide it; the tests the printed lines name that the record leaves out (a throwing setUpBeforeClass or data provider) are added after the record's, and the printed lines are the whole answer when the record is missing, cut short or not well-formed. Run on PHPUnit 11.5.57 on Linux outside the sandbox: printed output and exit code unchanged, on a failing run and a passing one, a passing run still passing with the record sent to /dev/null when the hook cannot make its directory, and a `<junit>` logging entry in phpunit.xml is not written on a graded run (PHPUnit writes one JUnit file, the last named): PHPUnit is the one hooked row where corral's record overrides a report the project's configuration asks for, because corral does not read phpunit.xml before it wraps a command; a command with a `--log-junit` of its own is not wrapped, as the other rows decline an operator's own record option, so that file is written. Not run: PHPUnit 9, 10 and 12, the bubblewrap sandbox, the workspace substrate, macOS. Not wrapped: Windows. A record over 30 KiB (lang.RecordPrintMax) is not printed, so that it cannot push the printed lines out of the 64 KiB tail corral keeps of a mutant's run: the wrapper prints one `corral-record-skipped <format> <bytes>` line in its place, and the printed lines are read, as without the hook. A record that is printed still takes its size out of that tail, leaving the printed lines at least 34 KiB, so a failure only the printed lines name can fall out of the tail when the run printed more than that (measured with PHPUnit's edge capture, 40 KiB of printed failure text and a record just under the bound: a throwing setUpBeforeClass and a throwing data provider, named without the hook, were not named with it)",
	},
	{
		// The readers read the grammar off the output, not the command
		// (rustGrammarOf). This row reads its failure hook's JUnit record
		// first and the printed lines second (nextestFailedTests); the
		// cargo test row, which has no hook, reads the printed lines.
		Name: "cargo nextest", ID: "cargo-nextest", Languages: []string{"rust"}, Detect: isNextest, At: nextestIndex,
		EvidenceCache: cargoRunCache, RunCacheArgs: cargoRunCacheArgs,
		// A .config/nextest.toml profile with status-level and
		// final-status-level "none" drops the FAIL lines the readers take.
		// These are nextest's own defaults, so an unconfigured project
		// prints exactly what it did, retry lines included (measured on
		// cargo-nextest 0.9.148).
		ReportArgs: []string{"--status-level", "pass", "--final-status-level", "flaky"},
		ReportHook: nextestRecordHook,
		ListCmd:    nextestListCmd, ParseList: nextestParseList, SingleCmd: nextestSingleCmd, ResolveByList: true,
		// --fail-fast is nextest's default, so it changes a run only where a
		// profile or the command turned it off (`fail-fast = false`,
		// --no-fail-fast); the last of the two flags wins and the command
		// line overrides the profile (measured on cargo-nextest 0.9.148).
		// cargo test has no such flag: libtest has none, and cargo already
		// stops at the first failing test binary unless told otherwise.
		FailFast:     []string{"--fail-fast"},
		FirstFailure: firstOf(nextestFailedTests), Flaky: nextestFlakyTests, KillerCmd: nextestKillerCmd,
		FailedTests: nextestFailedTests, DeselectCmd: nextestDeselectCmd, SelectCmd: nextestSelectCmd,
		Disclose: nextestDisclose, PreflightBin: nextestPreflightBin,
		ListUnits: nextestListUnits, ParseUnits: nextestParseUnits, UnitCmd: oneUnit(nextestUnitsCmd),
		UnitsCmd: nextestUnitsCmd, UnitForFile: nextestUnitForFile, UnitNoun: "test targets",
		Note: "one-binary and several-binary runs (one `-E 'binary_id(=...)'` each) and their `list` listing verified on cargo-nextest 0.9.148; --status-level pass --final-status-level flaky (nextest's own defaults) verified on 0.9.148 against a profile with both set to none; a command with its own filterset or a partition has no unit form. Every graded run corral can rewrite (a cargo nextest command with `run`, or its alias `r`, directly after `nextest`, not shell-wrapped and naming no `--tool-config-file` of its own) goes through `sh -c` with `--tool-config-file corral:<a temporary file>` added after its options: a nextest config corral writes in its own temporary directory, setting only `[profile.default.junit] path` (which every profile inherits) to another temporary file. corral reads the killing test from nextest's JUnit record by the id the printed FAIL lines give (`<binary id> <test>`), then adds the tests the printed lines name that the record does not; the record also names a test that failed every retry, aborted or timed out, which the printed lines show as `TRY n FAIL`, `SIGABRT` and `TIMEOUT` and the printed reader does not take. Run on cargo-nextest 0.9.148 on Linux outside the sandbox: printed output and exit code unchanged, on a failing run and a passing one; 0.9.50, 0.9.70 and 0.9.100 were run by hand on one failing crate (exit code and printed lines unchanged, record written) and not captured. The hook writes no project file (report/nextest-junit): a JUnit path the project's own config sets for the profile in use (the default profile, one chosen with -P or NEXTEST_PROFILE, an absolute path, an operator's --config-file) wins, and is written with and without the hook, with the same content (each of the four compared, run id and clocks aside, on 0.9.148), while no record of corral's is written and the printed lines are read; but with a JUnit report configured nextest creates the profile's store directory (target/nextest/<profile>, or <store.dir>/<profile>) when it is missing, so a graded run can leave that directory, empty, where the run without the hook would not. Not run: the bubblewrap sandbox, the workspace substrate, macOS. Not wrapped: Windows. A record over 30 KiB (lang.RecordPrintMax) is not printed, so that it cannot push the printed lines out of the 64 KiB tail corral keeps of a mutant's run: the wrapper prints one `corral-record-skipped <format> <bytes>` line in its place, and the printed lines are read, as without the hook. A record that is printed still takes its size out of that tail, leaving the printed lines at least 34 KiB, so a failure only the printed lines name can fall out of the tail when the run printed more than that (measured with PHPUnit's edge capture, 40 KiB of printed failure text and a record just under the bound: a throwing setUpBeforeClass and a throwing data provider, named without the hook, were not named with it)",
	},
	{
		Name: "cargo test", ID: "cargo-test", Languages: []string{"rust"}, Default: true, Words: []string{"cargo"},
		EvidenceCache: cargoRunCache, RunCacheArgs: cargoRunCacheArgs,
		ListCmd: libtestListCmd, ParseList: libtestParseList, SingleCmd: libtestSingleCmd, ResolveByList: true,
		FirstFailure: rustFirstFailure, Flaky: rustFlakyTests, KillerCmd: cargoKillerCmd,
		FailedTests: rustFailedTests, DeselectCmd: cargoDeselectCmd, SelectCmd: cargoSelectCmd,
		Disclose: libtestDisclose, PreflightBin: libtestPreflightBin,
		ListUnits: cargoListUnits, ParseUnits: cargoParseUnits, UnitCmd: oneUnit(cargoUnitsCmd),
		UnitsCmd: cargoUnitsCmd, UnitsCoruns: cargoUnitsCoruns, UnitForFile: cargoUnitForFile, UnitNoun: "test targets",
		Note: "libtest has no retries; flaky tests are named when the output is nextest's (a wrapper that runs nextest under another command); one-target runs (`-p <package>` with `--lib`, `--test` or `--bin`, in place of the command's own package and target selection) verified on cargo 1.90; a run of several targets runs each named target in every named package, since cargo selects targets across the packages it is given (measured on cargo 1.90); doc tests, examples and benches are no unit; no failure hook: libtest writes a record of the run only in its json and junit formats, which stable refuses (on cargo 1.90 `-- --format junit` and `-- -Z unstable-options --format json` exit 101), and to its --logfile, which every test binary of the run rewrites, so it held the last binary's tests alone (three test binaries, cargo 1.90); its failures are read from what it prints, and cargo-nextest is the Rust runner with the hook",
	},
	{
		Name: "swift test", ID: "swift-test", Languages: []string{"swift"}, Default: true, Words: []string{"swift"},
		// ResolveByList: `swift test list` lists the whole package, not the
		// test file, and a critic's name (TestNamesInSource's, already in
		// the listing's form) is checked against it before it is run.
		ListCmd: swiftListCmd, ParseList: swiftParseList, SingleCmd: swiftSingleCmd, ResolveByList: true, Coruns: swiftCoruns,
		FirstFailure: swiftFirstFailure, FailureLine: swiftFailureLine, ReportHook: swiftRecordHook, KillerCmd: swiftKillerCmd, FailedTests: swiftFailedTests, DeselectCmd: swiftDeselectCmd,
		ListUnits: swiftListUnits, ParseUnits: swiftParseUnits, UnitCmd: oneUnit(swiftUnitsCmd),
		UnitsCmd: swiftUnitsCmd, UnitForFile: swiftUnitForFile, UnitNoun: "test targets",
		Disclose: swiftDisclose, PreflightBin: func(argv []string) string { return preflightBin(argv, "swift") },
		Note: "corral's sandbox does not run Swift, so a Swift audit runs only on `certify --repo --substrate workspace`, and no audit with models has been run on one yet. Run on Swift 6.3.2 on Linux, in a container: the listing; one test alone (`--filter`) for each of four id shapes, an XCTest Class/method, a top-level swift-testing function, one in a suite with a display name and a parameterised one, each running exactly one test; one-target and two-target runs; and the failure lines of both frameworks. Other id shapes (nested suites, a name that is no ASCII identifier) were not run. The --help lists no retry option, so no test is reported flaky; the --help (6.3.2, 6.4.2, 6.4.3 and a 6.5 development build) lists no option to stop at the first failure either, so corral stops a mutant's run itself at the first line that says a test failed (`✘ Test … failed after`, `Test Case '…' failed`), on the workspace substrate on Linux only (on macOS no process of a run in a group of its own can be found, and swift test's runner is one), run under `stdbuf -oL -eL` (without it both frameworks' lines reached a pipe only when the run ended, and NSUnbufferedIO=YES did not change that), killing every process the run started (swift test starts each test runner in a process group of its own), and only once the unmutated suite has run under that watch and passed; a stopped run writes no record, so its killing test is named from the printed line and the kill is confirmed by repeating the run, not by the killing test alone (run on 6.3.2, 6.4.2 and 6.4.3 in a container, for an XCTest and a swift-testing failure, and on a real mutant: 1.4 s against a 14 s unmutated run); a swift-testing failure is named by the id `swift test list` prints, read from swift-testing's own record of the run (`--xunit-output`, run on Swift 6.3.2 and 6.4.2), and by its function or display name, as its output prints it, where there is no record (a command the hook does not wrap, or a crashed test process); XCTest writes no record unless its tests run in parallel, which the hook does not add, so an XCTest failure is never read from a record: it is named from its printed line, as Class.method without its target; a kill is confirmed by running the killing test alone, with the one-test --filter, only when the record named it by its listed id (run on 6.3.2 and 6.4.2 on a failing run, for a test in a suite with a display name and a parameterised one, each running that test alone and failing; overloaded parameterised tests share one id, and that run runs every overload, measured on both); a kill named from the printed lines alone is confirmed by repeating the grading run; an authored test whose cases partly fail is salvaged by a rerun with a --skip for each failure the record names and each XCTest Class.method (in any target, which can skip a passing test of that name in another target, as a record id's skip does every overload sharing it), run on 6.3.2 and 6.4.2, on the bare command, with both frameworks failing: the four skips ran the other four tests and passed, and with a unit --filter the two left in that target; a swift-testing failure only the printed lines name is not skipped, so a run with one salvages nothing; a test target declared with its own `path:` in Package.swift is not mapped to its files; a swift-testing record over 30 KiB (lang.RecordPrintMax) is not printed, so that it cannot push the printed lines out of the 64 KiB tail corral keeps of a mutant's run: the wrapper prints one `corral-record-skipped <format> <bytes>` line in its place, and the printed lines are read, as without the hook; a record that is printed still takes its size out of that tail, leaving the printed lines at least 34 KiB, so an XCTest failure, or a test of a crashed swift-testing process, which only the printed lines name, can fall out of it when the run printed more than that",
	},
}

// RunnerFor is the ONE place a command is mapped to a runner: the row an
// operator named with --runner, else the first row for p's language that the
// command (or the package script it runs) names, else that language's
// Default row.
// ok is false only for a language with no row at all.
func RunnerFor(p Plugin, inv Invocation) (Runner, bool) {
	if inv.Runner != "" {
		if r, err := RunnerByID(p, inv.Runner); err == nil {
			return r, true
		}
	}
	if r, ok := namedRunner(p, inv.detectWords()); ok {
		return r, true
	}
	for _, r := range runners {
		if r.Default && slices.Contains(r.Languages, p.Name()) {
			return r, true
		}
	}
	return Runner{}, false
}

// namedRunner is the row argv itself names, with no fallback. A
// shell-wrapped command is read through its script's command words, as
// coverage claiming reads it, so `sh -c 'pytest -q'` is still pytest's.
func namedRunner(p Plugin, argv []string) (Runner, bool) {
	if len(argv) == 0 {
		return Runner{}, false
	}
	var script []string
	if cmdIsShellWrapped(argv) {
		if i := slices.Index(argv, "-c"); i >= 0 && i+1 < len(argv) {
			script = shellCommandWords(argv[i+1])
		}
	}
	for _, r := range runners {
		if !slices.Contains(r.Languages, p.Name()) {
			continue
		}
		if script != nil {
			for _, w := range script {
				if slices.Contains(r.Words, strings.TrimSuffix(filepath.Base(w), ".cmd")) {
					return r, true
				}
			}
			continue
		}
		if r.Detect != nil {
			if r.Detect(argv) {
				return r, true
			}
			continue
		}
		for _, w := range r.Words {
			if cmdHasWord(argv, w) {
				return r, true
			}
		}
	}
	return Runner{}, false
}

// entryScriptIndex is the index of the word in argv that is pkg's own entry
// script, node_modules/<pkg>/<one of bins>, or -1. It matches the package
// path, not a base name, so a test file that happens to be called jest.js
// names no runner.
// jestIndex is where jest's word or entry script is in argv, -1 if neither.
func jestIndex(argv []string) int {
	return firstIndex(wordIndex(argv, "jest"), entryScriptIndex(argv, "jest", "bin/jest.js"))
}

// mochaIndex is where mocha's word or entry script is in argv, -1 if neither.
func mochaIndex(argv []string) int {
	return firstIndex(wordIndex(argv, "mocha"), entryScriptIndex(argv, "mocha", "bin/mocha.js", "bin/_mocha"))
}

// firstIndex is the smallest index that is not -1, or -1.
func firstIndex(is ...int) int {
	at := -1
	for _, i := range is {
		if i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	return at
}

func entryScriptIndex(argv []string, pkg string, bins ...string) int {
	return slices.IndexFunc(argv, func(a string) bool {
		a = filepath.ToSlash(a)
		for _, b := range bins {
			if suffix := "node_modules/" + pkg + "/" + b; a == suffix || strings.HasSuffix(a, "/"+suffix) {
				return true
			}
		}
		return false
	})
}

// RunnerByID is the row an operator named with --runner, refused when it
// does not run p's language; the error lists the ids that do.
func RunnerByID(p Plugin, id string) (Runner, error) {
	var ids []string
	for _, r := range runners {
		if !slices.Contains(r.Languages, p.Name()) {
			continue
		}
		if r.ID == id {
			return r, nil
		}
		ids = append(ids, r.ID)
	}
	return Runner{}, fmt.Errorf("--runner %q is not a %s runner; one of: %s", id, p.Name(), strings.Join(ids, ", "))
}

// CheckRunnerID refuses an id no row has, listing every id: a --runner typo
// is caught when the flag is read, before any language is known.
func CheckRunnerID(id string) error {
	ids := make([]string, len(runners))
	for i, r := range runners {
		if r.ID == id {
			return nil
		}
		ids[i] = r.ID
	}
	return fmt.Errorf("--runner %q is not a runner corral knows; one of: %s", id, strings.Join(ids, ", "))
}

// ListTestsCmd is the command that lists the tests argv runs, from its runner.
func ListTestsCmd(p Plugin, inv Invocation, testPath string) ([]string, bool) {
	r, ok := RunnerFor(p, inv)
	if !ok || r.ListCmd == nil {
		return nil, false
	}
	return inv.shape(p, func(w []string) ([]string, bool) { return r.ListCmd(w, testPath) })
}

// ParseTestList reads ListTestsCmd's stdout into test ids.
func ParseTestList(p Plugin, inv Invocation, stdout string) []string {
	r, ok := RunnerFor(p, inv)
	if !ok || r.ParseList == nil {
		return nil
	}
	return r.ParseList(stdout)
}

// SingleTestCmd is argv's runner narrowed to the one test id.
func SingleTestCmd(p Plugin, inv Invocation, testPath, id string) ([]string, bool) {
	r, ok := RunnerFor(p, inv)
	if !ok || r.SingleCmd == nil {
		return nil, false
	}
	return inv.shape(p, func(w []string) ([]string, bool) { return r.SingleCmd(w, testPath, id) })
}

// ResolvesByList reports whether a critic's test name must be resolved
// against the runner's own list before SingleTestCmd.
func ResolvesByList(p Plugin, inv Invocation) bool {
	r, ok := RunnerFor(p, inv)
	return ok && r.ResolveByList
}

// ResolveForRun maps a critic's test name onto the one listed id
// SingleTestCmd may run: ResolveListedTest's answer, refused when the
// runner's selection for that id would also run another listed test. What a
// run killed is credited to the test it names, so a run that also ran a
// second test cannot be credited at all.
func ResolveForRun(p Plugin, inv Invocation, listed []string, name string) (string, bool) {
	r, _ := RunnerFor(p, inv)
	id, ok := resolveForRow(r, listed, name)
	if !ok || !RunsAlone(p, inv, listed, id) {
		return "", false
	}
	return id, true
}

// RunsAlone reports whether SingleTestCmd for the listed id runs that test
// and no other listed one: the id is listed once, and no other listed test
// is one the runner's selection would also run (Coruns).
func RunsAlone(p Plugin, inv Invocation, listed []string, id string) bool {
	if id != listedName(id) {
		return false
	}
	r, found := RunnerFor(p, inv)
	n := 0
	for _, other := range listed {
		if other == id {
			n++
		} else if found && r.Coruns != nil && r.Coruns(id, listedName(other)) {
			return false
		}
	}
	return n == 1
}

// ReportHook is a runner's own record of its failing tests, as a command
// wrapper. Wrap is cmd (the row's ReportArgs already added) turned into the
// command that runs it with the hook loaded and prints the hook's record
// after the runner's own output. Wrap must keep cmd's words as they are,
// must exit with the code cmd would have exited with had the hook not been
// there (a hook that cannot load included), and must return a command
// ReportCmd cannot read again (a shell wrapper), so that applying it twice
// wraps once. Wraps, when set, declines a command the hook is known not to
// load in (at is the index of the runner's word); nil wraps every command
// ReportCmd can read. Says is the scan line's sentence about it, after the
// runner's name.
//
// Args, when set, is the words the hook needs on the runner's own command
// line (a record-file runner's `--log-junit <token>`, FileRecordHook).
// ReportCmd inserts them where the runner's options end (optionsEnd),
// after the row's ReportArgs, and only when it applies the hook: they belong
// to the wrapper, which is what replaces the token they carry, so a command
// the hook is not applied to (Windows, a command Wraps declines) gets
// neither.
type ReportHook struct {
	Args  func() []string
	Wrap  func(cmd []string) []string
	Wraps func(cmd []string, at int) bool
	Says  string
}

// RunDisclosures is what the scan line says about running testCmd in
// repoDir that differs from how the project's own setup runs its suite.
// corral runs the operator's command and never substitutes one of its own;
// what it adds to it is said here: a row's ReportArgs, when ReportCmd adds
// them (pytest's -rfE replaces a project's own -r), and a row's ReportHook,
// when ReportCmd wraps the command in it (pytest's own plugin). Rust reports a project
// nextest.toml that `cargo test` bypasses, and nextest's passed-on-retry
// grading. nil when the
// runner has nothing to say; the one way a caller asks, so no caller
// switches on a language to decide whether there is anything to disclose.
// It leads with how the runner was found when that was not the command
// itself (a package script, --runner): Invocation.Describe.
func RunDisclosures(p Plugin, repoDir string, inv Invocation) []string {
	var out []string
	if d := inv.Describe(p); d != "" {
		out = append(out, d)
	}
	if r, ok := RunnerFor(p, inv); ok && r.Disclose != nil {
		out = append(out, r.Disclose(repoDir, inv.Argv)...)
	}
	return append(out, reportDisclosures(p, inv)...)
}

// FailureParserFor is argv's runner as the FailureParser adequacy holds, or
// nil when the runner names no failures. It also implements FlakyReporter
// when the runner reports retries.
func FailureParserFor(p Plugin, inv Invocation) FailureParser {
	r, ok := RunnerFor(p, inv)
	if !ok || r.FirstFailure == nil {
		return nil
	}
	if r.Flaky != nil {
		return flakyRowParser{rowParser{r}}
	}
	return rowParser{r}
}

// KillerCmdFor is argv's runner narrowed by name to the test FirstFailure
// named, shaped as SingleTestCmd is (so a package script still passes the
// words through). nil when the runner has no KillerCmd.
func KillerCmdFor(p Plugin, inv Invocation) func(argv []string, killedBy string) ([]string, bool) {
	r, ok := RunnerFor(p, inv)
	if !ok || r.KillerCmd == nil {
		return nil
	}
	return func(argv []string, killedBy string) ([]string, bool) {
		return inv.WithArgv(argv).shape(p, func(w []string) ([]string, bool) { return r.KillerCmd(w, killedBy) })
	}
}

type rowParser struct{ r Runner }

func (p rowParser) FirstFailure(output []byte) string {
	return p.r.FirstFailure([]byte(plainText(string(output))))
}

type flakyRowParser struct{ rowParser }

func (p flakyRowParser) FlakyTests(output []byte) []string {
	return p.r.Flaky([]byte(plainText(string(output))))
}

// DeselectorFor is argv's runner's failure list for salvage, ok=false when
// the runner cannot salvage (DeselectCmd builds the rerun without them),
// for salvaging a partially broken authored test. The compliant check is
// all-or-nothing per FILE: if any test in the authored file fails against the
// unmutated code, the whole file is discarded and nothing is scored.
//
// Measured cost of that, on the first authored test corral ever retained
// (gemini-3.6-flash on pallets/flask, 2026-07-31): 13 tests, TEN PASSED, and
// all 13 were thrown away because 3 carried wrong API assumptions.
//
// Asking the model to repair itself is one answer and depends on the model
// being able to. Deselecting the failures and scoring with the remainder does
// not depend on the model at all — it is arithmetic over the runner's own
// output.
//
// Deliberately absent from rows for runners corral cannot parse failures
// from precisely, and from unittest, which exits 2 on pytest's --deselect. A wrong selector would
// deselect the wrong test and silently narrow the exam, which is worse than
// not salvaging: the run would look healthier while proving less.
func DeselectorFor(p Plugin, inv Invocation) (failed func(string) []string, ok bool) {
	r, found := RunnerFor(p, inv)
	if !found || r.FailedTests == nil || r.DeselectCmd == nil {
		return nil, false
	}
	return func(out string) []string { return r.FailedTests(plainText(out)) }, true
}

// FailedUnitsOf is the units row r reports failing in output
// (Runner.FailedUnits), ok=false when the row reads none from its output.
// It takes the row, not argv, because its caller holds the row the unit
// evidence was collected under (testmap.Map.Runner). Read colour-free, as
// every parser here is.
func FailedUnitsOf(r Runner, output string) ([]string, bool) {
	if r.FailedUnits == nil {
		return nil, false
	}
	return r.FailedUnits(plainText(output)), true
}

// DeselectCmd is argv rerun without the tests ids, from its runner, shaped
// as SingleTestCmd is; ok=false when there is nothing to skip or the runner
// cannot skip them through this command.
func DeselectCmd(p Plugin, inv Invocation, ids []string) ([]string, bool) {
	r, ok := RunnerFor(p, inv)
	if !ok || r.DeselectCmd == nil || len(ids) == 0 {
		return nil, false
	}
	return inv.shape(p, func(w []string) ([]string, bool) { return r.DeselectCmd(w, ids) })
}

// Runners returns the runner table in its order, for readers outside the
// package (scripts/langsupport renders it). The rows are copies.
func Runners() []Runner { return slices.Clone(runners) }
