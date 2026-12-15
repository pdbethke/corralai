// SPDX-License-Identifier: Elastic-2.0

// Package adequacy implements the deterministic mutation-testing adequacy
// scorer for the control-gate control loop: it measures how well a candidate
// test "bites" by running it against compliant code (must pass) and against
// a set of goal-violating mutants (each catch = a kill), reporting the kill
// rate and the surviving (uncaught) mutants.
//
// Scoring is deterministic in its VERDICTS (kill/survive/pass never depend on
// wall-clock, only on what the Jail reports) and has no LLM or network calls.
// It does read time.Now() once, around the compliant-baseline run, solely to
// auto-derive a short per-mutant timeout from how long a healthy suite
// actually took (see mutantTimeoutCap) — that derived duration only ever
// widens or narrows a timeout window, it never changes a kill/survive
// verdict for a run that completes. The only external dependency for the
// verdicts themselves is the injected Jail, which runs a test command
// against a set of files and reports whether it passed.
package adequacy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pdbethke/corralai/internal/lang"
)

// minMutantTimeout / maxMutantTimeout bound the auto-derived per-mutant
// timeout (see scoreConfig.mutantTimeout / mutantTimeoutCap): a floor so a
// pathologically fast healthy suite (sub-second) still gives a mutant enough
// room to run at all, and a ceiling so a pathologically slow healthy suite
// doesn't turn "3x baseline" into a per-mutant wait that is itself most of
// the whole-run budget.
const (
	minMutantTimeout = 30 * time.Second
	maxMutantTimeout = 5 * time.Minute
	// mutantTimeoutMultiple is how many multiples of the healthy baseline's
	// own wall-clock a mutant run gets before it is treated as
	// non-terminating. It was 8. PIT — fifteen years of the same problem —
	// uses 1.25× plus a constant; 3 leaves room for the contention of six
	// trees grading at once (the baseline is measured alone) and is still a
	// third of what a hang used to cost: on psf/requests' models.py three
	// hung mutants ran to the five-minute ceiling and were fifteen of the
	// file's twenty-four dev-pass minutes. The kill is still only credited
	// when the compliant baseline passes under the same cap (see the
	// re-probe below), so a shorter cap cannot invent a kill on a slow box.
	mutantTimeoutMultiple = 3
)

// CapFloorApplies reports whether a per-mutant cap is derived at all, and so
// whether any floor (a warm duration) reaches it: not when the caller set the
// cap itself (WithMutantTimeout, the operator's --test-timeout), which every
// mutant then gets as given. Score's budgets follow it, and a record of which
// floor applied must ask it too, so the two cannot disagree.
func CapFloorApplies(mutantTimeout time.Duration) bool { return mutantTimeout <= 0 }

// mutantTimeoutCap derives a per-mutant timeout from how long the compliant
// run of THE SAME COMMAND took (baseDur): mutantTimeoutMultiple x that,
// clamped to [floor, maxMutantTimeout] (floor is minMutantTimeout outside
// tests). Auto-adapts to any repo's suite with no operator tuning. Per
// command, not per file: under per-mutant selection one mutant's command runs
// two tests and another's three hundred, and a cap derived from the file's
// shared baseline gave the two-test mutant five minutes to hang in.
//
// THE CAP ASSUMES THE BASELINE AND THE MUTANT DO THE SAME BUILD WORK. A
// timed-out mutant is credited as a kill when the compliant code, re-run
// under the same cap, passes (KillConfirmedReprobed), which reads "the box
// finished the unmutated run in this budget, so the mutant hung". That held
// while every run rebuilt the project at its own path. It does not hold on a
// jail whose runs share a warmed build cache (RunCacheJail): there a frozen
// compliant run of unchanged code is a full cache hit, while a mutant must
// rebuild the package it changed and everything that depends on it —
// measured outside the jail on this repository at 2.7× to 6.9× the cached
// build, so past the multiple, and only the floor stood between a slow
// rebuild and a credited kill. In the authored-test pass that kill becomes a
// proven gap from a test that never ran.
//
// The workspace substrate breaks the same assumption another way. Every run
// there writes the file into the real checkout, the unmutated baseline
// included, so a toolchain that rebuilds by timestamp recompiles the file on
// every run alike. But SwiftPM then skips the relink when the object it
// compiled is unchanged, and a mutant's is not: measured 2026-11-19 on
// taplin/Lariat (Swift 6.3.2, one 32-core machine, in Docker, container
// start included), `swift test` took 7.8 s with the file rewritten unchanged, as a baseline is, and
// 17.1 s on a one-line mutant, which relinked six products.
//
// So warmDur floors the cap at the same multiple: max(multiple x baseDur,
// multiple x warmDur, floor), under the ceiling. It comes from the jail
// (WarmDurationJail), and from one of two runs: the jail's warming run
// (RunCacheJail.WarmDuration: the one run that paid for a full build), or,
// on the workspace substrate, the run WorkspacePool.MeasureRebuild timed
// with the file changed so it must recompile and relink
// (lang.RebuildProbe). Zero (no run cache, never warmed, no rebuild run)
// changes nothing, and a cap can only grow from it. This is the ONE place a
// cap is derived from a baseline; every budget in Score comes from it or
// from a cap it returned.
func mutantTimeoutCap(baseDur, warmDur, floor time.Duration) time.Duration {
	d := max(baseDur, warmDur) * mutantTimeoutMultiple
	return min(max(d, floor), maxMutantTimeout)
}

// ScoreOption configures a single Score call. The zero value of every option
// preserves auto-derive behavior.
type ScoreOption func(*scoreConfig)

type scoreConfig struct {
	// evidenceLines: see WithEvidenceLines.
	evidenceLines []lang.LineRange
	// warmBaseline routes the baseline through RunCacheJail.WarmRun, the one
	// run that may write the jail's shared cache. Off by default: see
	// WithWarmBaseline.
	warmBaseline bool
	// capFloor overrides minMutantTimeout for this Score call. Unexported,
	// test-only: the per-command cap derivation is invisible under the 30s
	// floor unless a baseline exceeds 10s, and a test that sleeps 12s to
	// see it is a test nobody runs.
	capFloor time.Duration

	mutantTimeout time.Duration
	concurrency   int
	// mutantCompileCheck is the language plugin's own CompileCheck sequence,
	// run against each mutant BEFORE the suite. Empty disables the gate, which
	// preserves the pre-gate behavior for every caller that has not opted in.
	mutantCompileCheck [][]string
	// mutantCompileTest and mutantCompileCodeOnly are the gate's fallback
	// (WithMutantCompileFallback): the test file mutantCompileCheck checks
	// beside the code, and the sequence that checks the code alone.
	mutantCompileTest     string
	mutantCompileCodeOnly [][]string
	// commandFor, when set, grades each mutant with the command it chooses
	// for that mutant instead of the shared testCmd. nil (the default)
	// reproduces today's behavior byte-for-byte.
	commandFor CommandFor
	// failureParser, when set AND the Jail implements DetailedJail, reads the
	// id of the first failing test out of each KILLED mutant's run output.
	// nil (the default) leaves every KilledBy empty and keeps the mutant runs
	// on the plain, output-discarding path they have always used.
	failureParser lang.FailureParser
	// failFast, when set, yields the runner's stop-at-first-failure arguments
	// for a MUTANT run's command. nil (the default) is today's behaviour.
	failFast FailFastFor
	// killConfirmer, when set AND the failing run named its killer, builds
	// the command that runs that one test alone (step A of confirmation).
	// nil does NOT turn confirmation off: every candidate kill is still
	// confirmed, by repeating its grading run (step B). There is no off.
	killConfirmer KillerCmdFor
	// rewrite, when set, is applied to a COPY of every command Score hands
	// the jail, at the one point it does so (see toJail in Score).
	rewrite func(cmd []string) []string
	// compose, when set, is the Overlay.Compose every run of this Score
	// writes its code through (WithInlineTest). nil writes the code as is.
	compose func(code string) string
}

// The values of MutantGrading.KillConfirmation: what the confirmation of a
// failing grading run concluded. Three are set on a KILL and say HOW it was
// confirmed before it was credited; one is set on a SURVIVOR and says a
// first-run failure was refuted. A closed set: readers print it as-is.
//
// "" means the mutant was never a candidate (it survived its first run, or
// was unmeasured), or the entry was recorded before confirmation existed
// (generation < 40). On a KILL, "" therefore means only the latter:
// recorded before kills were confirmed. KillConfirmation is never itself
// evidence that a mutant was killed — Outcome / Report.Killed is.
const (
	// KillConfirmedAlone: the test the failing run blamed was run BY ITSELF
	// on the mutant and failed, and by itself on the compliant code and
	// passed. The strongest kind: that one test, without the rest of the
	// suite around it, tells the mutant from the original.
	KillConfirmedAlone = "alone"
	// KillConfirmedRepeated: the mutant's own grading command failed on it
	// a second time, on an otherwise idle run, and passed on the compliant
	// code. Weaker than alone, and recorded apart from it because it covers
	// two things the record cannot tell apart: a real kill by a test that
	// only fails alongside others (an order-dependent test), and an
	// environment that failed the same way twice in a row.
	KillConfirmedRepeated = "repeated"
	// KillConfirmedReprobed: the mutant's grading run TIMED OUT, and the
	// same command then finished and passed on the unmutated code under the
	// same cap (the timeout branch's compliant re-probe, which has existed
	// since before confirmation did). That re-probe is the confirmation: the
	// box was healthy enough to finish the unmutated run, so the hang was
	// the mutant's. No further runs are made for it.
	KillConfirmedReprobed = "reprobed"
	// KillNotRepeated: set on a SURVIVOR. Its first grading run failed, and
	// the repeat of that command passed on the mutant, so the first failure
	// was not the mutant's doing. Recorded even when the first run named no
	// test (UnrepeatedKilledBy ""), because a refutation nobody records is a
	// measurement dropped on the floor.
	KillNotRepeated = "not-repeated"
)

// KillerCmdFor narrows base — the command the mutant was graded with — to the
// one test killedBy names, or ok=false when it cannot. It is the runner's row
// (lang.KillerCmdFor), passed in rather than looked up here so adequacy stays
// language-agnostic, exactly as FailFastFor is.
type KillerCmdFor func(base []string, killedBy string) ([]string, bool)

// WithKillConfirmer lets confirmation try the cheaper, stronger check first:
// the test the failing run blamed, run alone (see the confirmation pass in
// Score). Without it, or when the run named no test, or on a Jail that cannot
// hand back output, every candidate kill is confirmed by repeating its
// grading run instead — never left unconfirmed.
func WithKillConfirmer(f KillerCmdFor) ScoreOption {
	return func(c *scoreConfig) { c.killConfirmer = f }
}

// FailFastFor returns how one MUTANT run of cmd stops at its first failing
// test (FailFastRun): the command with the runner's stop-at-first-failure
// flag placed where the runner reads it, or, for a runner with no flag, the
// command and the line its output prints as a test fails; ok=false for a
// runner with neither. A command that already carries the flag comes back
// unchanged with ok true. It is the runner's row (lang.FailFastFor), passed
// in rather than looked up here so adequacy stays language-agnostic: where
// the flag goes is the runner's business too (before cargo's `--`, not after
// it).
type FailFastFor func(cmd []string) (run FailFastRun, ok bool)

// MutantCommand is what CommandFor decides for one mutant.
type MutantCommand struct {
	Cmd   []string
	Tests int    // tests the command runs; 0 when unknown
	Rule  string // lang.SpanRule*; "" when CommandFor was not set
}

// CommandFor chooses the test command to grade a single mutant with.
type CommandFor func(m Mutant) MutantCommand

// WithCommandFor grades each mutant with the command f returns for it,
// instead of the testCmd every mutant shares. nil is today's behaviour.
// The baseline and the compile gate are unaffected — they run with testCmd.
func WithCommandFor(f CommandFor) ScoreOption {
	return func(c *scoreConfig) { c.commandFor = f }
}

// WithInlineTest appends block to the code at codePath on every run of this
// Score (baseline, canary, mutants, fail-fast probe, kill confirmation), by
// AppendBlock through the one Overlay every run is built with. It is how an
// authored test that lands IN the audited file is graded: every run rewrites
// that file with the code it is asking about, so a test written there once
// would be overwritten by the first mutant, and the block must instead ride
// the code into each run.
func WithInlineTest(block string) ScoreOption {
	return func(c *scoreConfig) { c.compose = AppendBlock(block) }
}

// WithMutantTimeout overrides the auto-derived per-mutant timeout with an
// explicit cap. d <= 0 restores auto-derive (the default when no option is
// given at all).
func WithMutantTimeout(d time.Duration) ScoreOption {
	return func(c *scoreConfig) { c.mutantTimeout = d }
}

// WithMutantCompileCheck gates every mutant on the language's own compile
// check before it is scored. A mutant that fails the check is recorded in
// Report.Invalid, never in Killed or Survived, and never reaches the suite.
//
// The sequence is the plugin's Plugin.CompileCheck output and is chained as by
// `&&`: run in order, stop at the first non-zero exit. Passing it in rather
// than deriving it here keeps adequacy language-agnostic — no Go-specific
// string matching on compiler output, which would silently misclassify for
// python, ruby, javascript and typescript.
func WithMutantCompileCheck(cmds [][]string) ScoreOption {
	return func(c *scoreConfig) { c.mutantCompileCheck = cmds }
}

// probeGate runs a compile-gate sequence on the compliant code, stopping at
// the first command that fails or cannot run: ok, or that command, its
// output and its error.
func probeGate(ctx context.Context, run func(context.Context, string, []string) (bool, string, error), code string, seq [][]string) (cmd []string, out string, err error, ok bool) {
	for _, c := range seq {
		passed, o, e := run(ctx, code, c)
		if e != nil || !passed {
			return c, o, e, false
		}
	}
	return nil, "", nil, true
}

// gateRejectionText is how a note says what a failed probe command did.
type gateRejectionText struct{ what, output string }

func gateRejection(cmd []string, out string, err error) gateRejectionText {
	if err != nil {
		return gateRejectionText{what: fmt.Sprintf("%s could not run (%v)", strings.Join(cmd, " "), err)}
	}
	return gateRejectionText{what: strings.Join(cmd, " ") + " rejects it", output: ". Gate output: " + strings.TrimSpace(lastLines(out, 6))}
}

// WithMutantCompileFallback names the developer's test file the
// WithMutantCompileCheck sequence checks beside the code, and the sequence
// that checks the code alone. The gate is probed on the unmutated tree with
// the test first; when that is rejected and the code alone is not, the gate
// runs on the code alone for this file, and CompileGateNote names the test:
// a checker that refuses the test as it stands (a linter that does not know
// the test framework's globals, a type checker over a test only a
// type-stripping runner loads) must not cost the file the gate it has on
// the code. Only when the code alone is rejected is the gate switched off.
func WithMutantCompileFallback(testPath string, codeOnly [][]string) ScoreOption {
	return func(c *scoreConfig) { c.mutantCompileTest, c.mutantCompileCodeOnly = testPath, codeOnly }
}

// WithWarmBaseline makes this Score call's baseline, the run on the unmutated
// code, the run that WARMS the jail's shared cache (RunCacheJail.WarmRun, the
// cache writable). Without it, even a RunCacheJail runs its baseline frozen
// like any other run, exactly as a jail with no run cache would.
//
// OPT-IN, because the warming run writes what every later run reads: only a
// caller that knows the tree holds the project's own code and tests, and no
// test a model wrote, may ask for it. Score cannot tell, so it never warms on
// its own.
func WithWarmBaseline() ScoreOption {
	return func(c *scoreConfig) { c.warmBaseline = true }
}

// WithFailureParser names, for each KILLED mutant, the first test the runner
// reported as failing — best effort, and only ever the id the output itself
// printed (see lang.FailureParser).
//
// It changes NOTHING that is measured. The kill/survive verdict is the same
// run and the same exit code; the only difference is that the run's output is
// kept and read instead of discarded. Two conditions must BOTH hold or the
// column simply stays empty: a parser is supplied here, and the Jail
// implements DetailedJail. A survivor never gets an id, because nothing
// caught it, and an output whose summary cannot be parsed gets "" rather than
// a guess.
func WithFailureParser(p lang.FailureParser) ScoreOption {
	return func(c *scoreConfig) { c.failureParser = p }
}

// WithMutantFailFast lets each MUTANT's run stop at its first failing test.
//
// A killed mutant needs exactly ONE failing test; scoring has always paid for
// the whole selected set to finish anyway, on every one of the ~42 runs a file
// costs. This is the largest per-mutant saving available that cannot move a
// verdict: "did any selected test fail" is the same question whether the
// runner stopped at the first failure or ran to the end, and killed_by already
// records the FIRST failure the output named.
//
// THREE THINGS ARE DELIBERATELY OUT OF ITS REACH:
//
//   - the compliant BASELINE, which must execute everything — a suite corral
//     certifies is a suite corral ran;
//   - the CANARY, which is a baseline run on invalid source;
//   - the compile gate, which is not a test run at all.
//
// AND IT IS PROVEN BEFORE IT IS USED. An argument the runner does not
// recognise makes it exit non-zero, which this scorer reads as a kill — so an
// unrecognised flag would silently take every kill rate to 1.00. Score
// therefore re-runs the compliant baseline ONCE with the args appended and
// only enables fail-fast if that run still passes; otherwise it is dropped and
// Report.FailFastNote says so. One extra suite run per file, against a saving
// proportional to the mutant count.
func WithMutantFailFast(f FailFastFor) ScoreOption {
	return func(c *scoreConfig) { c.failFast = f }
}

// WithEvidenceLines names lines of the audited source that are the audit's own
// EVIDENCE, an inline test module such as Rust's `#[cfg(test)] mod tests`. A
// mutant whose edit touches them would mutate the developer's test: the
// mutated assertion fails and the mutant "kills" itself, a fabricated kill.
// Such a mutant is invalid, counted in MutantsInvalid and never graded.
//
// FAIL CLOSED: a mutant whose Span is unknown (zero) cannot be shown to leave
// the tests alone, so with evidence lines set it is invalid too. With none set
// (every language that reports no inline module) nothing changes, and
// zero-span mutants grade as before.
func WithEvidenceLines(r []lang.LineRange) ScoreOption {
	return func(c *scoreConfig) { c.evidenceLines = r }
}

// evidenceInvalidReason is why m is invalid against cfg's evidence lines, or
// "" when it may be graded.
func (c *scoreConfig) evidenceInvalidReason(m Mutant) string {
	if len(c.evidenceLines) == 0 {
		return ""
	}
	if m.Span.IsZero() {
		return "its edited lines are unknown, so it cannot be shown to leave the source's own tests alone"
	}
	for _, e := range c.evidenceLines {
		if m.Span.Overlaps(e) {
			return fmt.Sprintf("edits the source's own tests (lines %d-%d), which are the audit's evidence", e.Start, e.End)
		}
	}
	return ""
}

// WithCommandRewrite rewrites EVERY command Score hands the jail: the
// baseline, the fail-fast probe, each mutant's command (after selection and
// fail-fast arguments are added), each confirmation command (alone or
// repeated), the compile gate and the canary. It is applied in the one place
// commands reach the jail, to a copy, after the command is fully assembled, so
// f never sees the same slice twice and never mutates the caller's. Grading
// keys (the per-command timeout cap) stay on the raw command. nil is no
// rewrite.
func WithCommandRewrite(f func(cmd []string) []string) ScoreOption {
	return func(c *scoreConfig) { c.rewrite = f }
}

// WithConcurrency scores up to n mutants at once. The default (and anything
// < 2) is strictly sequential, which is what every existing caller gets.
//
// OPT-IN ON PURPOSE, and the caller — not this package — owns the safety
// argument, because it depends entirely on the Jail implementation:
//
//   - bwrapJail is a stateless value whose writeWorkspace does its own
//     os.MkdirTemp per call, so concurrent runs are fully isolated. Safe.
//   - WorkspaceRunner mutates ONE checkout in place and has NO mutex.
//     Concurrent applyFiles would interleave and corrupt the tree. NEVER
//     raise this for that substrate.
//
// This is the single biggest lever on audit wall-clock. Scoring runs the
// target's whole suite once per mutant, so cost is O(mutants x suite runtime)
// — measured at 1.46s/suite for pallets/flask but 77s for psf/requests, where
// the suite is ~96% of a file's audit. Sequentially that is the wall a hosted
// tier would hit; the work is embarrassingly parallel and was simply never
// distributed.
func WithConcurrency(n int) ScoreOption {
	return func(c *scoreConfig) { c.concurrency = n }
}

// Mutant is a single goal-violating variant of the code under test.
// A MUTANT IS ITS HUNK, not a copy of the file.
//
// It used to carry Code: the whole mutated file, materialised once at parse
// time and then dragged through every prompt, every recorded set and every
// event that touched it. Cost telemetry put the number on it — the writer
// seat spending ~0.5M tokens on one file — because a ten-line edit was being
// shipped as six hundred lines, forty-two times over. The generator already
// emits a SEARCH/REPLACE hunk; the whole-file copy was something corral built
// itself and then never threw away.
//
// So the hunk IS the representation, and the file exists only where a file is
// genuinely required: inside the jail, for the length of one run, via Apply.
type Mutant struct {
	ID string
	// ParentSHA256 is the hex SHA-256 of the EXACT original code this mutant was
	// derived from (empty for hand-built test fixtures). It ties each mutant to
	// the precise bytes under audit: a mutant is a faithful single-point edit of
	// that original, so `sha256(original) == ParentSHA256` and Apply against
	// those bytes reproduces the mutated file. Set by testgen's patch applier,
	// which drops any mutant that cannot be proven a clean single-region
	// derivative.
	ParentSHA256 string
	// Span is the 1-based, inclusive range of ORIGINAL lines this mutant's
	// SEARCH anchor occupied — the lines a test must reach to observe it.
	// Zero when the producer cannot say (hand-built fixtures): the scorer
	// then grades the mutant by the file's whole selection and says so.
	Span lang.LineRange
	// Search is the VERBATIM anchor the generator emitted — indentation and
	// line endings included, because that is what makes the edit provably
	// single-point against known bytes. Empty means the v1 whole-file shape:
	// a mutant read back from a corral-mutants-1 document, which recorded the
	// finished file and not the hunk that produced it.
	Search string
	// Replace is what Search becomes. When Search is empty, Replace IS the
	// whole mutated file.
	Replace string
}

// invalidReasonAnchor prefixes the InvalidReasons entry for a mutant whose
// hunk would not apply to the source being graded. It sits on the same
// accounting path as a compile-gate rejection because it is the same kind of
// fact: the mutant never sat the exam, so it belongs in neither numerator nor
// denominator — and it is DISCLOSED rather than dropped, since a set that
// silently loses mutants looks identical to a set that never had them.
const invalidReasonAnchor = "anchor"

// IsWholeFile reports the v1 shape: no anchor, so Replace is the entire
// mutated file rather than a hunk of it.
func (m Mutant) IsWholeFile() bool { return m.Search == "" }

// Apply materialises the mutated file.
//
// It is the ONLY place a mutant becomes a file, and it is byte-for-byte the
// algorithm testgen.applyMutation used to run at parse time.
//
// THE GUARANTEE IS THE PARENT HASH, not a round-trip. This used to end by
// undoing its own splice and demanding the original back, described as the
// thing a signed verdict rests on. It was not: mutated[:i] + Search +
// mutated[i+len(Replace):] is arithmetic over the string Apply built one line
// earlier, so it reconstructs `original` for ANY source the anchor occurs in
// and can only fail if Go's own slicing is wrong. It proved that the splice
// was a splice, which was never in doubt, and said nothing about WHICH bytes
// were spliced.
//
// So when the mutant records one (ParentSHA256, set by the generator's patch
// applier), the real check is made instead: sha256(original) must be the
// bytes this mutant is a single-point edit OF. A replay against a file that
// has changed since — the case --mutants exists to make safe — is refused on
// the anchor-invalid path rather than grading an exam nobody wrote. An EMPTY
// ParentSHA256 is not a claim (hand-built fixtures, pre-hash producers) and
// is checked against nothing.
//
// A whole-file mutant (Search == "") returns Replace verbatim, whatever
// original says — that is the v1 compatibility path, where the recorded
// document holds the finished file and there is nothing to splice.
//
// THE EMPTY SEARCH IS OVERLOADED, so be exact about who may construct one: an
// empty Search is the v1 whole-file shape and is only ever CONSTRUCTED by the
// v1 reader — the parser refuses an empty SEARCH from a model. Were it not,
// a generator that botched a hunk would produce a "whole-file mutant" whose
// entire content is the three lines it meant to substitute, and Apply would
// hand that to the jail as the file under audit.
//
// Otherwise Search must be non-empty, must DIFFER from Replace (a mutation
// that changes nothing is not a mutant), and must occur EXACTLY ONCE in
// original. Every violation is an error and never a silent no-op: an
// unanchored mutant scored as a survivor would be a coverage gap that does
// not exist, and scored as a kill would be credit for catching nothing.
func (m Mutant) Apply(original string) (string, error) {
	// BEFORE the whole-file shortcut, deliberately: the v1 path returns
	// Replace without ever reading original, so it was the one shape with no
	// tie to the bytes at all. A v1 document that recorded a parent hash
	// still names the only source its finished file is a derivative of.
	if m.ParentSHA256 != "" {
		sum := sha256.Sum256([]byte(original))
		if got := hex.EncodeToString(sum[:]); got != m.ParentSHA256 {
			return "", fmt.Errorf("adequacy: mutant %s is an edit of source %s, not the %s being graded — a mutant is a single-point edit of SPECIFIC bytes and re-applying it to different ones grades an exam nobody wrote", m.ID, short(m.ParentSHA256), short(got))
		}
	}
	if m.IsWholeFile() {
		return m.Replace, nil
	}
	if m.Search == m.Replace {
		return "", fmt.Errorf("adequacy: mutant %s has SEARCH identical to REPLACE — it changes nothing", m.ID)
	}
	i := strings.Index(original, m.Search)
	if i < 0 {
		return "", fmt.Errorf("adequacy: mutant %s does not anchor: its SEARCH is not in the source's bytes", m.ID)
	}
	// From i+1, not i+len(SEARCH): resuming past the whole match cannot see
	// an occurrence that OVERLAPS the first, so "aa" in "aaa" read as unique
	// and Apply silently mutated the first of two — leaving a recorded hunk
	// that no longer identifies which occurrence was changed. The doc above
	// promises EXACTLY ONCE; this now enforces it. Found by an antigravity
	// seat, let stand by claude-code, 2026-09-08.
	if strings.Contains(original[i+1:], m.Search) {
		return "", fmt.Errorf("adequacy: mutant %s does not anchor uniquely: its SEARCH occurs more than once", m.ID)
	}
	return original[:i] + m.Replace + original[i+len(m.Search):], nil
}

// short renders a hex digest for an error message. Full 64-hex digests in a
// one-line rejection push the sentence off the operator's terminal, and the
// first twelve are already unambiguous for telling "these two files differ"
// apart at a glance.
func short(hexDigest string) string {
	if len(hexDigest) <= 12 {
		return hexDigest
	}
	return hexDigest[:12]
}

// HunkSpan is the 1-based, inclusive range of ORIGINAL lines that search
// occupied — the lines a test must reach to observe the mutant.
//
// THE SPAN ALGORITHM LIVES HERE, next to Apply and nowhere else. Both are
// derived from the same two inputs (original, Search), and a second copy in
// the parser would be free to drift: the span is what a selection rule aims a
// test at, and Apply is what the jail actually grades, so a disagreement
// between them would aim tests at the wrong lines while every number still
// looked plausible.
//
// A zero LineRange means the anchor is absent (or empty) — the caller has
// nothing to say about where the edit lands.
func HunkSpan(original, search string) lang.LineRange {
	if search == "" {
		return lang.LineRange{}
	}
	i := strings.Index(original, search)
	if i < 0 {
		return lang.LineRange{}
	}
	start := strings.Count(original[:i], "\n") + 1
	end := start + strings.Count(strings.TrimSuffix(search, "\n"), "\n")
	return lang.LineRange{Start: start, End: end}
}

// EditSpan is HunkSpan for a hunk whose REPLACE is known: the lines the edit
// actually changes. It differs from HunkSpan in one case, a LINE-BOUNDED
// anchor — SEARCH and REPLACE both beginning with "\n", the newline that ends
// the line before, borrowed so a line cannot match the tail of a longer one
// (mutantsources builds them). That newline is unchanged, so the edit starts
// on the next line. It lives here beside HunkSpan, and the patch applier and
// RenderHunk both call it, so the recorded span and the rendered one cannot
// disagree.
func EditSpan(original, search, replace string) lang.LineRange {
	r := HunkSpan(original, search)
	if !r.IsZero() && strings.HasPrefix(search, "\n") && strings.HasPrefix(replace, "\n") && r.Start < r.End {
		r.Start++
	}
	return r
}

// Jail runs a test command against a set of files (path -> content) in an
// isolated environment and reports whether the test passed. Task 1 exercises
// this via a fake; Task 2 wires in the real bwrap-jail adapter.
type Jail interface {
	RunTest(ctx context.Context, files map[string]string, testCmd []string) (bool, error)
}

// Enumerator runs a command in the SAME jailed, disposable-workspace
// convention as Jail.RunTest, but returns its captured stdout instead of a
// bool pass/fail — the seam the tests×mutants matrix needs to enumerate a
// suite's individual tests (Jail.RunTest only ever answers "did it pass",
// never "what did it print"). bwrapJail implements both over the identical
// writeWorkspace helper, so an Enumerate call gets the exact same
// perms/anti-traversal/backend handling RunTest does.
type Enumerator interface {
	Enumerate(ctx context.Context, files map[string]string, cmd []string) (stdout string, err error)
}

// CanaryCode is deliberately invalid source in every language corral
// supports (TestCanaryCodeIsInvalidSourceInEveryLanguage runs each
// registered language's own syntax check on it). Any check command
// that genuinely compiles or imports the file under audit MUST fail on it.
// A suite that still passes provably never reads the file, so nothing it
// reports about that file can mean anything.
//
// It opens with `<?php` because in PHP, text outside that tag is not code but
// literal output: the bare "!!!corral canary!!!" this used to be was VALID
// PHP. PHPUnit loaded a canary test file, printed it and passed, so the
// authored-test positive control refused every PHP `certify --repo` as not
// collected. The tag is itself a syntax error in every other language.
const CanaryCode = "<?php !!!corral canary!!!"

// Report is the outcome of scoring a candidate test against compliant code
// and a set of mutants.
type Report struct {
	CompliantPass bool
	// CanaryKilled reports whether the suite failed on deliberately invalid
	// source. False means the suite never compiles or imports the file, so
	// KillRate is meaningless — the same fail-closed shape as
	// CompliantPass. Callers MUST check this before reading KillRate.
	CanaryKilled bool
	// AuthoredTestUnreached narrows CanaryKilled==false for ONE specific,
	// extremely common cause: the test command never collected the authored
	// test's own file, so the run proved nothing about it.
	//
	// The two causes are wildly different to act on. "Your authored test fails
	// on correct code" is a problem with the test. "Your test command doesn't
	// run that file" is a problem with the COMMAND — usually because it was
	// pinned to one path (`vitest run one.test.ts`, a `-run` regex, a narrow
	// glob) while the authored test is a NEW file beside the developer's. That
	// run grades perfectly and reports proven_missed 0 forever, which reads as
	// "your suite has no provable gaps" when it means "nobody looked".
	//
	// Set only by the positive control in advpool's authored-scoring path,
	// which already computes exactly this and used to discard the distinction.
	// CanaryKilled stays false alongside it — this narrows the diagnosis, it
	// never softens it.
	AuthoredTestUnreached bool
	// BaselineOutput is the runner's OWN output from the compliant (unmutated)
	// run, populated only when that run FAILED and only when the Jail can
	// report it (see VerboseJail).
	//
	// A failing baseline is the most common way a real audit dies, and for a
	// long time it reported nothing but "baseline does not pass unmutated" —
	// discarding the compiler/runner text that says exactly why. Two paid
	// audits on two different repos dead-ended on that missing string: one was
	// a Python venv the offline jail could not see, one was never diagnosed at
	// all. corral already feeds the compiler's own error back to the
	// test-writer for the same reason; the baseline deserves the same respect.
	//
	// Empty on success (there is nothing to explain) and empty for a Jail that
	// only implements RunTest.
	BaselineOutput string
	// BaselineFlaky names the tests the compliant run PASSED ONLY ON A RETRY
	// (cargo-nextest's FLAKY), read from the same output by the run's
	// FailureParser when it is also a lang.FlakyReporter. The run exited 0,
	// so it is graded as passed — the project's own retry policy decides —
	// and this is what lets the scan line say so by name instead of
	// silently. nil when the parser reports none, cannot, or the Jail could
	// not hand over the output.
	BaselineFlaky []string
	// BaselineDuration is how long the compliant (unmutated) suite took.
	//
	// It was computed on every run since this package existed — to derive the
	// per-mutant timeout — and then discarded. It is the single input to the
	// audit cost model: cost is O(mutants x the TARGET's suite runtime), and
	// that multiplier is the target's, not ours. Measured at 1.46s for
	// pallets/flask and 77s for psf/requests, a 53x spread between two
	// ordinary Python repos, which is why an estimate extrapolated from one
	// repo is worthless. Recording it turns capacity planning into a query.
	BaselineDuration time.Duration
	// BaselineTimedOut reports that the compliant suite was killed at the
	// run's bound rather than finishing red. Both leave CompliantPass false,
	// and until this field the report could not tell them apart: REA's
	// eleventh run (2026-10-31) printed "baseline does not pass unmutated"
	// over a tail of passing tests, because the suite had run out of time,
	// not failed.
	BaselineTimedOut bool
	// FailFast reports whether MUTANT runs actually stopped at their first
	// failing test (see WithMutantFailFast). False both when no fail-fast was
	// configured and when the probe below rejected it.
	FailFast bool
	// DuplicateMutants is how many of the graded mutants were byte-identical
	// edits of an earlier one and so were RUN once and answered twice (see
	// the collapse in Score). It changes no number in this report — every
	// duplicate is still in Killed/Survived, still has its own PerMutant
	// entry, and still counts in Total — it only says how many suite runs the
	// set did not have to pay for. Disclosed because a reader comparing wall
	// clock to mutant count is otherwise looking at an unexplained gap.
	DuplicateMutants int
	// FailFastNote explains a fail-fast that was asked for and NOT used —
	// empty when none was asked for, and empty when it was used. It is a
	// disclosure, not an error: the run is correct either way, just slower.
	FailFastNote string
	// Total is the number of mutants actually GRADED — killed + survived. It
	// deliberately EXCLUDES Invalid, because KillRate divides by it and a
	// mutant the compiler rejected is not part of any exam the suite sat.
	Total    int
	Killed   []string
	Survived []string
	// Invalid are mutants that failed the language's own compile check and so
	// were never run against the suite.
	//
	// WHY THIS EXISTS. Before the gate, a mutant that did not compile made the
	// test command exit non-zero, and `killed: !passed` scored that as a KILL —
	// the suite was credited with catching a bug that never existed in runnable
	// form. On low-coverage code, where more mutations fail to build and fewer
	// are genuinely caught, that inflated the headline rate exactly where an
	// honest number matters most. corral's product is a SIGNED, offline-
	// verifiable record asserting "this change's tests catch K% of injected
	// bugs"; an inflated K signs a false claim, which in a system whose value is
	// trust is not a rounding error.
	//
	// An invalid mutant is evidence about the GENERATOR, not the suite. It is
	// reported, never silently dropped — hiding it would trade one dishonesty
	// for another.
	Invalid []string
	// InvalidReasons maps an Invalid mutant's ID to what the compile checker
	// actually printed, when the Jail can report output (VerboseJail).
	//
	// The COUNT says the exam shrank; only the REASON says why. Live audits
	// rejected 56-92% of mutants and the count alone could not distinguish a
	// generator dropping a used import from one changing a signature — nor
	// could anything feed the mistake back so the model could correct it. A
	// plain Jail leaves this empty rather than failing.
	InvalidReasons map[string]string
	// Unmeasured lists mutants whose GRADING COMMAND fails on the compliant
	// code, so nothing that command says about the mutant is evidence. They
	// are neither killed nor survived and are excluded from Total.
	//
	// This category exists because its absence let a proof be fabricated.
	// The compliant baseline was proven for ONE command — the shared one —
	// while every mutant could be graded by a DIFFERENT command that was
	// never run against compliant code: a per-span narrowing in the dev pass,
	// or the authored test ALONE in the proving pass. A command that fails
	// for reasons that have nothing to do with the mutant then reads as a
	// kill. Reproduced with real pytest: an authored file whose class is
	// named CalcTest (pytest collects nothing, exit 5) marked a genuinely
	// unobservable mutant KILLED, and the driver signed it as a proven gap.
	Unmeasured        []string
	UnmeasuredReasons map[string]string
	// CompileGateNote is set when the compile gate rejected the COMPLIANT
	// file and was therefore disabled for this run — see Score.
	CompileGateNote string
	// PerMutant records what each GRADED mutant was actually graded with,
	// keyed by Mutant.ID. There is one entry per mutant that reached the
	// suite — a mutant the compile gate rejected is absent, because nothing
	// graded it and it has nothing to report.
	//
	// It used to be populated only under WithCommandFor. It is now filled on
	// every run because every graded mutant is TIMED, and a per-mutant
	// duration is the only thing that can say whether a slow file is one
	// pathological mutant or forty ordinary ones. TestsRun and Rule stay
	// zero for a caller that did not opt in, exactly as before, and nothing
	// downstream infers the grading MODE from this map (see the driver's
	// perMutantGraded, which is recorded from the call, not from here).
	PerMutant map[string]MutantGrading
	// MutantDurationMedian and MutantDurationMax summarize PerMutant's
	// durations — CONTENDED ones under concurrency, so median x graded can
	// exceed the pass they were measured in; see MutantGrading.Duration —
	// over the GRADED mutants — the compile-gate rejects are
	// excluded, for the same reason they are excluded from Total: they never
	// sat the exam, and a run of zeros folded into the spread would report a
	// file as faster than any mutant of it ever was.
	//
	// The median is the upper of the two middle values on an even count,
	// never their mean: it is a duration something actually took.
	MutantDurationMedian time.Duration
	MutantDurationMax    time.Duration
	// ConfirmDuration is the wall clock of the kill-confirmation pass: the
	// serial runs Score makes after every grading run has finished, to
	// confirm each failing run before it is credited (see Score). Zero when
	// no run was a candidate. Uncontended by construction — the pass runs
	// alone — so unlike the per-mutant durations it is a real cost the run
	// paid on top of grading.
	ConfirmDuration time.Duration
}

// MutantGrading is what a single mutant was actually graded with.
type MutantGrading struct {
	// TestsRun and Rule are set only when WithCommandFor chose a command for
	// this mutant; both stay zero on a run graded by one shared command.
	TestsRun int
	Rule     string
	// Duration is the wall clock of the ONE suite run that graded this
	// mutant — not the compile gate that preceded it (which is not the
	// exam), and not a timed-out mutant's second, baseline-reprobing run
	// (which measures the machine, not the mutant).
	//
	// CONTENDED under WithConcurrency(N>1): the run was one of N sharing the
	// box, so this is how long it took under that load, not how long it
	// would take alone. The durations of N mutants therefore OVERLAP, and
	// summing them (or multiplying the median by the graded count) exceeds
	// the wall clock of the pass they happened in. They are a cost
	// distribution — which mutants are expensive — never a budget.
	Duration time.Duration
	// KilledBy is the id of the FIRST test the runner reported as failing on
	// this mutant — the test that was awake. Set only for KILLED mutants, and
	// only when WithFailureParser supplied a parser AND the Jail could hand
	// back the run's output (DetailedJail); "" everywhere else, including for
	// a mutant killed by a TIMEOUT, where no test reported anything at all.
	//
	// Best effort and never inferred: it is lifted verbatim from the output's
	// own summary, so an unparsable run stores NULL rather than naming a test
	// that may not have run.
	KilledBy string
	// KillConfirmation is the outcome of confirming this mutant's first
	// failing grading run: KillConfirmedAlone, KillConfirmedRepeated or
	// KillConfirmedReprobed on a KILL; KillNotRepeated on a SURVIVOR whose
	// first-run failure did not repeat. "" when the mutant was never a
	// candidate (it survived its first run, or was unmeasured). It is never
	// itself the verdict: whether the mutant was killed is Report.Killed.
	//
	// It exists because every kill used to be the unchecked exit code of ONE
	// run. REA's run t14 (2026-11-01) credited 7 kills to one slow test that
	// passes when run alone on every one of those mutants: almost certainly
	// a per-test timeout under parallel load, signed as seven caught bugs.
	KillConfirmation string
	// UnrepeatedKilledBy is set on a SURVIVOR whose first grading run failed
	// and whose repeat passed (KillConfirmation KillNotRepeated): the test
	// that first run blamed (KilledBy then, cleared now), which may be ""
	// when the run named none — the refutation itself is KillConfirmation. A refuted kill
	// is an ordinary survivor everywhere; this is its footnote, kept because
	// a test that fails on a mutant only some of the time is itself a
	// finding, and dropping the name would discard a real measurement.
	UnrepeatedKilledBy string
}

// VerboseJail is a Jail that can also report what a run PRINTED, not just
// whether it passed. bwrapJail implements it via RunTestVerbose over the same
// workspace helper, so honouring it costs nothing extra — the baseline is one
// run either way and the output is simply kept instead of dropped.
//
// Optional on purpose: Jail stays a one-method interface, so every existing
// implementation (and every test fake) keeps compiling and simply reports no
// output.
type VerboseJail interface {
	RunTestVerbose(ctx context.Context, files map[string]string, testCmd []string) (bool, string, error)
}

// maxDetailedOutput bounds what a DetailedJail hands back: the LAST 64 KiB of
// the run. A failing suite's summary is at the END of its output — pytest's
// "short test summary info" block and `go test`'s FAIL lines both trail
// everything else — so the tail is the half that can answer "which test", and
// a stack-trace-heavy run must not be able to hold megabytes per mutant.
const maxDetailedOutput = 64 << 10

// DetailedJail is a Jail that can hand back what a run PRINTED as bytes, for
// the ONE reader that needs them: the language plugin's failure parser, which
// turns the runner's own summary into the id of the first test that failed
// (lang.FailureParser). VerboseJail already returns output, but only the
// baseline and the compile gate go through it; this is the mutant path, and
// it is separated so that the mutant path's cost is opted into rather than
// inherited.
//
// Optional on purpose, exactly like VerboseJail: a Jail that only implements
// RunTest keeps working and simply reports no killer. Nothing MEASURED
// changes either way — the pass/fail that decides the verdict is the same
// run, the same exit code, the same semantics.
type DetailedJail interface {
	RunTestDetailed(ctx context.Context, files map[string]string, testCmd []string) (ok bool, output []byte, err error)
}

// maxEndsHead is how much of the START of a run an EndsJail keeps: 16 KiB,
// the cap the jail's RunTestVerbose has always kept of a run's opening
// (sandbox.Run's default), which is what the test writer was shown of a
// failing run in the jail until 2026-11-18.
const maxEndsHead = 16 << 10

// EndsJail is a Jail that can hand back BOTH ends of what a run printed: its
// first maxEndsHead bytes and its last maxDetailedOutput bytes, with one
// elision line between them counting the bytes not shown (clip.Elision), and
// the whole output when it fits. It is for the one door whose readers need
// both, the clean-code run of an authored test (advpool's
// JailScorer.CompliantRun):
//
//   - a runner names its failing tests LAST (pytest's summary and report
//     hook block, rspec's "Failed examples"), which salvage reads;
//   - some failures are named FIRST: a Go test that hangs under `go test
//     -timeout` prints `panic: test timed out` and the running test's name,
//     then every goroutine's stack, hundreds of KiB of them, so the last
//     64 KiB of that run say nothing about which test hung. The test writer,
//     who is shown this output to repair the test, needs that opening.
//
// The door that names a killing test keeps the tail alone (DetailedJail) and
// is unchanged: it runs once per mutant, and its one reader reads the end.
//
// Optional, as DetailedJail and VerboseJail are: the bwrap jail, the
// workspace runner and the workspace pool implement it; a Jail without it is
// run through RunTestVerbose and hands back what that keeps.
type EndsJail interface {
	RunTestEnds(ctx context.Context, files map[string]string, testCmd []string) (ok bool, output string, err error)
}

// tailBytes keeps the last n bytes of b, copying rather than aliasing so the
// runner's buffer can be reused.
func tailBytes(b []byte, n int) []byte {
	if len(b) > n {
		b = b[len(b)-n:]
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

// KillRate is the adequacy score: the fraction of mutants the test caught.
// Zero when no mutants were run (including when the report is invalid
// because the test failed on compliant code, or because the canary survived
// and the suite provably never reads the file).
func (r Report) KillRate() float64 {
	if r.Total == 0 || !r.CanaryKilled {
		return 0
	}
	return float64(len(r.Killed)) / float64(r.Total)
}

// Score runs a candidate test (identified by testCmd, operating on the file
// tree in base plus the code under test at codePath) against the compliant
// code and then against each mutant in turn, reporting kills and survivors.
//
// Fail-safe: if the test does not pass against the compliant code, it is
// broken or overreaching, and the report is marked invalid (CompliantPass
// false) with no mutants run — an invalid test must never earn a kill rate.
//
// Determinism: mutants are run in slice order, and Killed/Survived are
// appended in that same order (never collected via a map) so the report is
// reproducible.
//
// Non-terminating mutants: a mutation that breaks a loop bound (extremely
// common on iterator/loop-heavy code) can make the candidate suite hang
// forever. Score protects against that by timing the compliant baseline and
// deriving a short per-MUTANT timeout from it (mutantTimeoutMultiple x the
// baseline's own wall-clock, floored at the same multiple of the jail's
// warm duration when it has one, clamped — see mutantTimeoutCap), or by using
// the caller's explicit WithMutantTimeout override. A mutant run that times
// out (Jail.RunTest returning an error matching ErrTestTimeout) is scored as
// KILLED: non-termination is a detected divergence from the baseline's own
// runtime, exactly the kind of thing mutation testing exists to catch — by
// convention it counts as a catch, not an inconclusive result. The baseline
// itself is NOT subject to this short cap (it runs under the jail's own
// generous construction timeout); if the baseline itself times out, the
// suite is broken/too-slow and Score fails closed: CompliantPass=false, no
// mutants scored, no kill rate.
func Score(ctx context.Context, j Jail, base map[string]string, codePath, compliantCode string, mutants []Mutant, testCmd []string, opts ...ScoreOption) (Report, error) {
	var cfg scoreConfig
	for _, o := range opts {
		o(&cfg)
	}

	// toJail is THE door every grading command passes through on its way to
	// the jail: runCmd, runCmdDetailed, runCmdVerbose and baselineRun below all
	// call it as their last step, and there is no other call of the jail in
	// this function. It hands the rewrite a copy, so the rewrite never sees
	// the caller's slice nor one it has already seen.
	toJail := func(cmd []string) []string {
		if cfg.rewrite == nil {
			return cmd
		}
		return cfg.rewrite(append([]string(nil), cmd...))
	}

	// ov is every run's workspace: base, with the code in place at codePath
	// through cfg.compose (WithInlineTest). Built once, so no run below can
	// be the one that forgot the block.
	ov := Overlay{Base: base, CodePath: codePath, Compose: cfg.compose}

	runCmd := func(rctx context.Context, code string, cmd []string) (bool, error) {
		files := ov.With(code)
		return j.RunTest(rctx, files, toJail(cmd))
	}

	run := func(rctx context.Context, code string) (bool, error) {
		return runCmd(rctx, code, testCmd)
	}

	// THE MUTANT PATH, when — and only when — both halves of the killed_by
	// feature are present: a parser to read the output and a jail that can
	// hand it over. Everything else about the run is identical to runCmd's,
	// including which exit code means killed.
	dj, detailed := j.(DetailedJail)
	nameKiller := cfg.failureParser != nil && detailed
	runCmdDetailed := func(rctx context.Context, code string, cmd []string) (bool, []byte, error) {
		files := ov.With(code)
		return dj.RunTestDetailed(rctx, files, toJail(cmd))
	}

	// runCmdVerbose keeps the checker's OUTPUT when the Jail can report it.
	// Mutant test runs deliberately stay on the plain path (their output is not
	// evidence), but a COMPILE rejection's output is the only thing that says
	// why — and is what a future repair round would feed back to the generator.
	runCmdVerbose := func(rctx context.Context, code string, cmd []string) (bool, string, error) {
		vj, ok := j.(VerboseJail)
		if !ok {
			pass, err := runCmd(rctx, code, cmd)
			return pass, "", err
		}
		files := ov.With(code)
		return vj.RunTestVerbose(rctx, files, toJail(cmd))
	}

	// The BASELINE run alone keeps its output when the jail can: it is a
	// single run either way, so keeping the output costs nothing, and it is
	// the one run whose failure a human must be able to diagnose. Mutant runs
	// deliberately stay on the plain path — there are ~42 of them and their
	// output is not evidence of anything.
	//
	// The TAIL when the jail can keep one (DetailedJail), the head only
	// otherwise: a runner names what failed at the end of its output. REA's
	// sixth run (2026-10-30) failed its baseline and printed 64 KiB of
	// passing acceptance tests, cut off before vitest's failure summary.
	baselineRun := func(rctx context.Context, code string) (bool, string, error) {
		files := ov.With(code)
		// WARM THE RUN CACHE with this run, only when the caller asked
		// (WithWarmBaseline): the warming run writes what every later run
		// reads, so it must be a run of the project's own code and tests. A
		// caller whose tree holds a test a model wrote does not ask, and its
		// baseline is a frozen run like any other. Taken whether or not the
		// cache is shared (an unshared jail's WarmRun is a detailed run), so
		// no branch on RunCache() here.
		if rj, ok := j.(RunCacheJail); ok && cfg.warmBaseline {
			p, out, err := rj.WarmRun(rctx, files, toJail(testCmd))
			return p, string(out), err
		}
		if dj, ok := j.(DetailedJail); ok {
			p, out, err := dj.RunTestDetailed(rctx, files, toJail(testCmd))
			return p, string(out), err
		}
		vj, ok := j.(VerboseJail)
		if !ok {
			p, err := run(rctx, code)
			return p, "", err
		}
		return vj.RunTestVerbose(rctx, files, toJail(testCmd))
	}

	start := time.Now()
	pass, baseOut, err := baselineRun(ctx, compliantCode)
	baseDur := time.Since(start)
	if err != nil {
		if errors.Is(err, ErrTestTimeout) {
			// The healthy suite itself couldn't pass within the jail's own
			// generous budget — it is broken or too slow. Fail closed: never
			// score mutants against a baseline that can't even pass. The
			// output rides along: "which test hung" is exactly the question a
			// timed-out baseline leaves open.
			trep := Report{CompliantPass: false, BaselineOutput: baseOut, BaselineDuration: baseDur, BaselineTimedOut: true}
			return trep, nil
		}
		return Report{}, err
	}
	rep := Report{CompliantPass: pass}
	rep.BaselineDuration = baseDur
	if fr, ok := cfg.failureParser.(lang.FlakyReporter); ok && pass {
		rep.BaselineFlaky = fr.FlakyTests([]byte(baseOut))
	}
	if !pass {
		// broken/overreaching test — do not score mutants (fail-safe: no kill
		// rate for an invalid test). Carry the runner's own words: without them
		// this is the single least debuggable outcome an audit can produce.
		rep.BaselineOutput = baseOut
		return rep, nil
	}

	// The canary runs only when there are mutants to score. The
	// baseline-stability path calls Score with none, twice per file, and a
	// canary there would triple its cost for no information.
	if len(mutants) > 0 {
		cpass, cerr := run(ctx, CanaryCode)
		if cerr != nil {
			if errors.Is(cerr, ErrTestTimeout) {
				// A suite that hangs on invalid source did react to it.
				rep.CanaryKilled = true
			} else {
				return Report{}, cerr
			}
		} else {
			rep.CanaryKilled = !cpass
		}
		if !rep.CanaryKilled {
			// The suite passed on source that cannot compile: it never reads
			// this file. Fail closed — no mutants scored, no kill rate.
			return rep, nil
		}
	}

	// clamp is every cap below: mutantTimeoutCap over a command's own
	// baseline, floored by the jail's warm duration when it has one (a
	// warmed run cache, or a measured rebuild run; see WarmDurationJail).
	// The warm duration is read from the jail at each cap, so a cap computed
	// after the jail was warmed sees it.
	floor := minMutantTimeout
	if cfg.capFloor > 0 {
		floor = cfg.capFloor
	}
	wj, _ := j.(WarmDurationJail)
	clamp := func(d time.Duration) time.Duration {
		var warm time.Duration
		if wj != nil {
			warm = wj.WarmDuration()
		}
		return mutantTimeoutCap(d, warm, floor)
	}
	// rebuildReprobe is the code a timed-out mutant's run is judged against:
	// whether the box can finish a run in the budget the mutant ran out of
	// is asked of a run that pays the build work the mutant paid. Where the
	// jail made a rebuild run of this file (RebuildProbeJail) that is its
	// probe, since a mutant can pay work the unmutated code does not (SwiftPM
	// relinks a mutant and not the unchanged file), and a box that finishes
	// the cheap unmutated run but not a rebuild would otherwise credit the
	// rebuild's slowness as a kill. Otherwise it is the compliant code. The
	// probe is the compliant code with one comment line added; a test that
	// asserts a line number of this file (an authored one, say: the rebuild
	// run ran only the developer's) fails on it, and that re-probe then
	// fails the report, as a failing compliant re-probe does: it errs toward
	// grading nothing, never toward a kill. A go test without -count=1
	// replays a cached result for the probe as for the unmutated code (go
	// 1.26.7, 2026-11-26) while a mutant runs its tests, which is why the
	// workspace gives every go command it can read -count=1
	// (lang.NoReplayCmd, TestAWorkspaceGoBaselineThatReplaysCreditsAFalseKill).
	reprobeCode, reprobeWhat := compliantCode, "the compliant baseline"
	if rp, ok := j.(RebuildProbeJail); ok {
		if path, compliant, probed := rp.RebuildProbe(); probed != "" && path == codePath && compliant == compliantCode {
			reprobeCode, reprobeWhat = probed, "the compliant baseline's rebuild probe"
		}
	}
	// cachedReprobeProvesNothing reports whether a timeout under budget
	// cannot be judged by re-running reprobeCode, and the warm duration that
	// says so. It is true when all three hold:
	//
	//   - the jail reports a warm duration, so an unmutated run skips build
	//     work a mutant pays (a frozen run over a warmed cache is a full
	//     hit);
	//   - no rebuild probe was made, so the re-probe IS that cheap run;
	//   - the operator set the cap (--test-timeout), so no floor reached it,
	//     and it is below the floor a derived cap gets from that same warm
	//     duration.
	//
	// The re-probe then finishes in any budget and says nothing about
	// whether the box could have finished the mutant's rebuild: an
	// equivalent mutant of a package that builds in 7.6 s was recorded as
	// killed under a 2 s cap, where the same Score on a jail with no cache
	// said nothing is inferred (CR-20261214-02). Both doors that judge a
	// timeout by a re-probe ask this, the first run's and the repeat's. A
	// derived cap is never asked: it is floored at this multiple already,
	// and the ceiling that can bring it below is not the operator's choice.
	cachedReprobeProvesNothing := func(budget time.Duration) (time.Duration, bool) {
		if CapFloorApplies(cfg.mutantTimeout) || reprobeCode != compliantCode || wj == nil {
			return 0, false
		}
		warm := wj.WarmDuration()
		return warm, warm > 0 && budget < warm*mutantTimeoutMultiple
	}
	perMutant := cfg.mutantTimeout
	if CapFloorApplies(cfg.mutantTimeout) {
		perMutant = clamp(baseDur)
	}
	// capFor is the per-COMMAND cap: a narrowed command's own compliant
	// duration (measured by the proving loop below) × the multiple, or the
	// file-level cap when nothing narrower was measured. An explicit
	// --test-timeout overrides both.
	//
	// KEYED BY THE RAW GRADING ARGV AT BOTH DOORS. The proving loop records
	// the baseline under the raw command; the lookup used to be made with
	// the fail-fast-decorated argv, so with WithMutantFailFast and
	// WithCommandFor both set — which advpool/gate.go always sets — it never
	// hit and the per-command cap silently never applied (b3307bbbb5e6#R2).
	commandBaseline := map[string]time.Duration{}
	capFor := func(rawCmd []string) time.Duration {
		if !CapFloorApplies(cfg.mutantTimeout) {
			return cfg.mutantTimeout
		}
		if d, ok := commandBaseline[strings.Join(rawCmd, "\x00")]; ok {
			return clamp(d)
		}
		return perMutant
	}

	// FAIL-FAST, PROVEN BEFORE IT IS USED. The args come from the language
	// plugin's own runner knowledge, but "the runner accepts this flag" is a
	// fact about the TARGET's installed toolchain, not about the plugin — and
	// a rejected flag exits non-zero, which every mutant run below would score
	// as a kill. So the compliant baseline is re-run once with the args
	// appended: if it still passes, the runner took the flag and a mutant's
	// non-zero exit still means a failing test. If it does not, fail-fast is
	// dropped for this file and the reason is disclosed. Never attempted with
	// no mutants to score (there is nothing to save) and never applied to the
	// baseline or the canary above, which must run everything.
	//
	// A runner with no flag stops instead at the first line its output
	// prints as a test fails (FailFastRun.StopAt), which the jail watches
	// for: only a jail that says it can (StopAtLineJail), and proven the same
	// way, since a line a healthy run prints would stop every mutant's run
	// and read as a kill just as a rejected flag would.
	failFast := func(cmd []string) FailFastRun { return FailFastRun{Cmd: cmd} }
	if cfg.failFast != nil && len(mutants) > 0 {
		if probe, ok := cfg.failFast(testCmd); ok {
			what := strings.Join(probe.Cmd, " ")
			var stopErr error
			if probe.StopAt != nil {
				what = "stopping the run at the first line that says a test failed"
				if sj, can := j.(StopAtLineJail); !can {
					stopErr = errors.New("this substrate cannot stop a run at a line of its output")
				} else {
					stopErr = sj.StopsAtLine()
				}
			}
			switch {
			case stopErr != nil:
				rep.FailFastNote = fmt.Sprintf("fail-fast (%s) not used: %v", what, stopErr)
			case probe.StopAt == nil && slices.Equal(probe.Cmd, testCmd):
				rep.FailFastNote = "the test command already stops at the first failure"
			default:
				pctx, pcancel := context.WithTimeout(withStopAt(ctx, probe.StopAt), perMutant)
				ffPass, ffErr := runCmd(pctx, compliantCode, probe.Cmd)
				pcancel()
				switch {
				case ffErr != nil:
					rep.FailFastNote = fmt.Sprintf("fail-fast (%s) not used: the probe run failed: %v", what, ffErr)
				case !ffPass && probe.StopAt != nil:
					rep.FailFastNote = fmt.Sprintf("fail-fast (%s) not used: the healthy suite does not pass with it, so a line it prints is taken for a failure", what)
				case !ffPass:
					rep.FailFastNote = fmt.Sprintf("fail-fast (%s) not used: the healthy suite does not pass with it, so the runner does not accept it", what)
				default:
					rep.FailFast = true
					// Said as well as its absence (below): a run's output
					// that names only fail-fast's absence leaves every
					// other pass to be read from silence, and its timings
					// cannot be read as with fail-fast or without.
					log.Printf("adequacy: fail-fast (%s) used: each mutant's run stops at its first failing test", what)
					failFast = func(cmd []string) FailFastRun {
						if out, ok := cfg.failFast(cmd); ok {
							return out
						}
						return FailFastRun{Cmd: cmd}
					}
				}
			}
		} else {
			rep.FailFastNote = "this runner has no stop-at-first-failure flag corral is sure of"
		}
		// SAY IT (and the case where it was used, above). FailFastNote had no reader anywhere — the probe spent one
		// extra suite run per file and its answer reached nobody, which is
		// this repository's own named recurring defect: a real measurement
		// computed and then dropped on the floor.
		//
		// A log line rather than a Verdict field: the note explains why a run
		// is SLOWER than the operator expected, which is a thing to say while
		// they are waiting, not a thing to sign. The verdict is identical
		// either way — fail-fast changes the clock, not the answer, and
		// internal/adequacy's own verdict-identity acceptance proves it.
		if rep.FailFastNote != "" {
			log.Printf("adequacy: %s — every mutant runs the whole suite, so this file costs more wall clock than one with fail-fast", rep.FailFastNote)
		}
	}

	// rep.Total is NOT set from len(mutants) here: with the compile gate on,
	// the graded count is only known once invalid mutants have been separated
	// out (see the assignment after the assembly loop). Setting it up front is
	// how invalid mutants would sneak back into KillRate's denominator.

	// Results are collected into an INDEXED slice and assembled in mutants'
	// own order below — never appended as they finish. Score's contract is
	// that Killed/Survived follow the input order so the report is
	// reproducible, and this ledger is signed: an ordering that depended on
	// scheduling would make two runs of identical inputs disagree.
	type outcome struct {
		killed bool
		// candidate: the grading run FINISHED and FAILED. killed is set
		// alongside it, and the confirmation pass below decides whether it
		// stays set. cmd (the raw command, the key capFor reads) and
		// gradeCmd (what actually ran) ride along so that pass rebuilds
		// nothing.
		candidate bool
		cmd       []string
		gradeCmd  []string
		// gradeStop is the line gradeCmd's run was stopped at
		// (FailFastRun.StopAt), nil for none; its confirmation repeats it.
		gradeStop        func(string) bool
		err              error
		invalid          bool
		invalidReason    string
		unmeasured       bool
		unmeasuredReason string
		grading          *MutantGrading
		// gateSkipped: the compile gate could not RUN on this mutant (not
		// a rejection, not a timeout), so it was graded by execution alone.
		gateSkipped bool
	}
	outcomes := make([]outcome, len(mutants))

	// EVERY GRADING COMMAND IS PROVEN ON COMPLIANT CODE BEFORE IT MAY DECIDE
	// ANYTHING. The shared testCmd was proven by the baseline above; a
	// per-mutant command (WithCommandFor) was not, and a command that fails
	// on the unmutated code cannot distinguish a mutant from itself — its
	// non-zero exit is a fact about the command, not about the mutant.
	//
	// Three reproduced shapes, all real pytest, all previously counted as
	// kills: an authored test file pytest does not collect (exit 5, "no tests
	// ran"); an order-dependent dev test that only passes after a sibling the
	// narrowing dropped; and `addopts = --cov-fail-under=90` in pytest.ini,
	// which fails any subset covering less than the whole. In the proving
	// pass each of those signed a "proven missed" the authored test never
	// earned.
	//
	// One probe per DISTINCT command, not per mutant: the authored pass uses
	// one command for every survivor, and the dev pass reuses narrowings
	// across mutants sharing a span, so this is a handful of extra runs
	// against a suite already being run once per mutant.
	// THE COMPILE GATE IS PROBED ON THE COMPLIANT FILE FIRST. A gate that
	// rejects the UNMUTATED source is a broken gate for this file, not a
	// verdict on the mutants: a pre-existing `fmt.Sprintf("x")` statement
	// anywhere in a Go file — which `go test` runs happily — made `go vet`
	// reject every mutant with a reason pointing at a line no mutant
	// touched, the exam reported Total 0, and the report blamed the
	// GENERATOR ("evidence about the generator"). That is a plausible cause
	// of the 56-92% rejection rates seen in live audits. A gate the pristine
	// file cannot pass is switched off for the run and the report says so;
	// every mutant is then graded by execution, which is the measurement
	// that matters anyway.
	//
	// A COMPILE GATE NEVER COSTS THE FILE ITS GRADE. The gate is an
	// optimisation and a classifier; the measurement is the suite. So the
	// probe runs within the FILE's budget (ctx), not the per-mutant test
	// timeout — a build can take longer than the suite it builds, and on Warp
	// an unscoped `cargo test --no-run` ran past that timeout and made the
	// whole file COULD-NOT-GRADE before one mutant was scored. A probe that
	// cannot run switches the gate off for the file, said so, exactly as a
	// probe the compliant file fails does. Only the file's own cancellation
	// (its --timeout, an interrupt) stops the run here.
	//
	// The probe is TIMED, and each mutant's check is capped at a multiple of
	// that measurement (never below the test cap), so the gate is held to what
	// this file's build actually takes rather than to what its tests take.
	gateCap := perMutant
	var gateProbe time.Duration
	if len(cfg.mutantCompileCheck) > 0 {
		probeStart := time.Now()
		if cmd, out, gerr, ok := probeGate(ctx, runCmdVerbose, compliantCode, cfg.mutantCompileCheck); !ok {
			if cerr := ctx.Err(); cerr != nil {
				return Report{}, fmt.Errorf("adequacy: probing the compile gate on compliant code: %w", cerr)
			}
			checked := codePath
			if cfg.mutantCompileTest != "" {
				checked = codePath + " with the developer's test " + cfg.mutantCompileTest
			}
			rejected := gateRejection(cmd, out, gerr)
			switch {
			case len(cfg.mutantCompileCodeOnly) == 0:
				rep.CompileGateNote = fmt.Sprintf("compile gate DISABLED for this file: %s on the unmutated %s, so it cannot judge a mutant — every mutant graded by execution instead%s",
					rejected.what, checked, rejected.output)
				cfg.mutantCompileCheck = nil
			default:
				cmd2, out2, gerr2, ok2 := probeGate(ctx, runCmdVerbose, compliantCode, cfg.mutantCompileCodeOnly)
				if !ok2 {
					if cerr := ctx.Err(); cerr != nil {
						return Report{}, fmt.Errorf("adequacy: probing the compile gate on compliant code: %w", cerr)
					}
					r2 := gateRejection(cmd2, out2, gerr2)
					rep.CompileGateNote = fmt.Sprintf("compile gate DISABLED for this file: %s on the unmutated %s alone, so it cannot judge a mutant — every mutant graded by execution instead%s",
						r2.what, codePath, r2.output)
					cfg.mutantCompileCheck = nil
					break
				}
				rep.CompileGateNote = fmt.Sprintf("compile gate runs on the code alone for this file: %s on the unmutated %s, and accepts %s alone, so a mutant that breaks only the developer's test's build is not gated and is graded by execution%s",
					rejected.what, checked, codePath, rejected.output)
				cfg.mutantCompileCheck = cfg.mutantCompileCodeOnly
			}
		}
		gateProbe = time.Since(probeStart)
		if c := gateProbe * mutantTimeoutMultiple; c > gateCap {
			gateCap = c
		}
	}

	commandFailsOnCompliant := map[string]string{}
	// THE CANARY IS PROVEN PER GRADING COMMAND TOO. CanaryKilled above
	// proves that the SHARED command reaches this file; a narrowed
	// per-mutant command was assumed to, and a narrowing that selected
	// tests which never import the file passed on every mutant — each
	// reported SURVIVED under CanaryKilled=true, a coverage gap that did not
	// exist, in the default mode (b3307bbbb5e6#R1). One canary run per
	// distinct command: a command that passes on source that cannot compile
	// never executes the file, and its mutants are UNMEASURED, never
	// survivors.
	commandNeverReaches := map[string]bool{}
	if cfg.commandFor != nil {
		sharedKey := strings.Join(testCmd, "\x00")
		distinct := map[string][]string{}
		for _, m := range mutants {
			mc := cfg.commandFor(m)
			if len(mc.Cmd) == 0 {
				continue
			}
			key := strings.Join(mc.Cmd, "\x00")
			if key == sharedKey {
				continue // proven by the baseline
			}
			distinct[key] = mc.Cmd
		}
		for key, cmd := range distinct {
			pctx, pcancel := context.WithTimeout(ctx, perMutant)
			pstart := time.Now()
			ff := failFast(cmd)
			passed, out, perr := runCmdVerbose(withStopAt(pctx, ff.StopAt), compliantCode, ff.Cmd)
			pcancel()
			// The proof doubles as this command's baseline: how long its
			// compliant run takes is what its mutants' cap is derived from.
			commandBaseline[key] = time.Since(pstart)
			if perr != nil {
				// FAIL CLOSED, as the compile gate does: a probe that could
				// not RUN says nothing about the command, and treating it as
				// failed would quietly discard the exam.
				return Report{}, fmt.Errorf("adequacy: proving grading command %v on compliant code: %w", cmd, perr)
			}
			if !passed {
				commandFailsOnCompliant[key] = strings.TrimSpace(lastLines(out, 12))
				continue
			}
			cctx, ccancel := context.WithTimeout(ctx, perMutant)
			cpass, cerr := runCmd(cctx, CanaryCode, cmd)
			ccancel()
			switch {
			case cerr != nil && errors.Is(cerr, ErrTestTimeout):
				// Hung on invalid source: it reacted to the file.
			case cerr != nil:
				return Report{}, fmt.Errorf("adequacy: proving grading command %v reaches the file: %w", cmd, cerr)
			case cpass:
				commandNeverReaches[key] = true
			}
		}
	}

	// DUPLICATE HUNKS ARE GRADED ONCE AND ANSWERED TWICE.
	//
	// Two mutants with the same (span, SEARCH, REPLACE, parent) are the same
	// edit of the same bytes: the jail would build the identical file and the
	// suite would return the identical answer, at the cost of a second full
	// suite run. Sharded generation produces them routinely (several seats
	// aimed at overlapping regions; a model asked for n distinct mutations
	// emitting one twice).
	//
	// THE DENOMINATOR IS NOT TOUCHED. Every duplicate still appears in
	// Killed/Survived, still gets its own PerMutant entry with the same
	// killed_by, and still counts in Total — it is simply not RUN a second
	// time to be told what its twin already proved. That is what keeps this a
	// speed change and not a measurement change: collapsing the DENOMINATOR
	// instead would move the kill rate whenever a set contained a repeat,
	// which is a different exam, not a faster one.
	//
	// Never across files by construction: every mutant here is a single-point
	// edit of the same compliantCode.
	//
	// A duplicate is the same edit GRADED THE SAME WAY. Under WithCommandFor
	// two identical edits can be assigned different commands, and those are
	// two measurements: keyed on the edit alone, a mutant that survived its
	// own command inherited its twin's kill, and the kill rate could only
	// move up from that error (corral review, codex:gpt-6-astra, R1).
	type dedupeKey struct {
		edit MutantIdentity
		cmd  string
	}
	repOf := make([]int, len(mutants))
	firstSeen := make(map[dedupeKey]int, len(mutants))
	dupes := 0
	for i, m := range mutants {
		id := dedupeKey{edit: IdentityOf(m)}
		if cfg.commandFor != nil {
			if mc := cfg.commandFor(m); len(mc.Cmd) > 0 {
				id.cmd = strings.Join(mc.Cmd, "\x00")
			}
		}
		if j, ok := firstSeen[id]; ok {
			repOf[i] = j
			dupes++
			continue
		}
		firstSeen[id] = i
		repOf[i] = i
	}
	rep.DuplicateMutants = dupes

	scoreOne := func(i int, m Mutant) {
		// THE FILE IS MATERIALISED HERE AND NOWHERE ELSE. A mutant is its hunk;
		// this is the one moment it has to become source, for exactly as long
		// as the jail needs it.
		//
		// An anchor that does not apply is an INVALID mutant, on the same
		// accounting path the compile gate uses — never a kill (nothing was
		// caught) and never a survivor (nothing was missed). It cannot happen
		// for a mutant this run generated, whose anchor was proven unique
		// against these exact bytes; it CAN happen for a replayed set whose
		// parent hash was somehow satisfied by different source, and that is
		// precisely the case that must not quietly become a number.
		if r := cfg.evidenceInvalidReason(m); r != "" {
			outcomes[i] = outcome{invalid: true, invalidReason: r}
			return
		}
		mutantCode, aerr := m.Apply(compliantCode)
		if aerr != nil {
			outcomes[i] = outcome{invalid: true, invalidReason: invalidReasonAnchor + ": " + aerr.Error()}
			return
		}
		// The compile gate runs FIRST and is cheap relative to a suite run, so
		// an invalid mutant costs one type-check instead of a full execution.
		gateSkipped := false
		if len(cfg.mutantCompileCheck) > 0 {
			gctx, gcancel := context.WithTimeout(ctx, gateCap)
		gate:
			for _, cmd := range cfg.mutantCompileCheck {
				ok, out, err := runCmdVerbose(gctx, mutantCode, cmd)
				switch {
				case err != nil && ctx.Err() != nil:
					// The file's own cancellation, not the gate's.
					gcancel()
					outcomes[i] = outcome{err: ctx.Err()}
					return
				case err != nil && (errors.Is(err, ErrTestTimeout) || errors.Is(err, context.DeadlineExceeded)):
					// The compliant file built within gateProbe; this mutant
					// did not build within a multiple of it. That is a fact
					// about the mutant, like a build that fails.
					gcancel()
					outcomes[i] = outcome{invalid: true, invalidReason: fmt.Sprintf("the compile check did not finish within %s (the unmutated file's took %s): %s",
						gateCap.Round(time.Millisecond), gateProbe.Round(time.Millisecond), strings.Join(cmd, " "))}
					return
				case err != nil:
					// The gate could not RUN on this mutant. That says nothing
					// about the mutant, so it is neither invalid nor fatal: it
					// is graded by execution, as with no gate, and counted.
					gateSkipped = true
					break gate
				case !ok:
					gcancel()
					outcomes[i] = outcome{invalid: true, invalidReason: strings.TrimSpace(out)}
					return
				}
			}
			gcancel()
		}
		if gateSkipped {
			// Every path below assigns outcomes[i] whole; this marks
			// whichever one it was.
			defer func() { outcomes[i].gateSkipped = true }()
		}
		cmd := testCmd
		var grading *MutantGrading
		if cfg.commandFor != nil {
			mc := cfg.commandFor(m)
			if len(mc.Cmd) > 0 {
				cmd = mc.Cmd
			}
			grading = &MutantGrading{TestsRun: mc.Tests, Rule: mc.Rule}
		}
		if grading == nil {
			// Every graded mutant gets an entry, because every graded mutant
			// is timed. A caller that never set WithCommandFor still gets
			// TestsRun 0 / Rule "" here, which is what it always got.
			grading = &MutantGrading{}
		}
		if why, unsound := commandFailsOnCompliant[strings.Join(cmd, "\x00")]; unsound {
			outcomes[i] = outcome{
				unmeasured: true,
				unmeasuredReason: fmt.Sprintf("the command that would grade this mutant FAILS ON THE COMPLIANT CODE, so its verdict is not evidence about the mutant (command: %s): %s",
					strings.Join(cmd, " "), why),
				grading: grading,
			}
			return
		}
		if commandNeverReaches[strings.Join(cmd, "\x00")] {
			outcomes[i] = outcome{
				unmeasured: true,
				unmeasuredReason: fmt.Sprintf("the command that would grade this mutant PASSES ON SOURCE THAT CANNOT COMPILE, so it never executes this file and its verdict is not evidence about the mutant (command: %s)",
					strings.Join(cmd, " ")),
				grading: grading,
			}
			return
		}
		// The cap is looked up by the RAW command — the key the proving
		// loop recorded — before fail-fast decorates it.
		mutantCap := capFor(cmd)
		// FAIL-FAST APPLIES HERE AND ONLY HERE: one mutant's own suite run.
		// A no-op unless the probe above proved the runner takes the flag.
		gradeRun := failFast(cmd)
		gradeCmd, gradeStop := gradeRun.Cmd, gradeRun.StopAt
		mctx, cancel := context.WithTimeout(withStopAt(ctx, gradeStop), mutantCap)
		// THE measurement: the single suite run that decides this mutant's
		// verdict. Recorded even when that run errors or times out, so a
		// mutant that ate its whole budget says so.
		mstart := time.Now()
		var (
			passed   bool
			err      error
			killedBy string
		)
		if nameKiller {
			var out []byte
			passed, out, err = runCmdDetailed(mctx, mutantCode, gradeCmd)
			if err == nil && !passed {
				// A kill, and the output is the only thing entitled to say
				// which test made it one. "" when the summary says nothing.
				killedBy = cfg.failureParser.FirstFailure(out)
			}
		} else {
			passed, err = runCmd(mctx, mutantCode, gradeCmd)
		}
		grading.Duration = time.Since(mstart)
		cancel()
		if err != nil {
			if errors.Is(err, ErrTestTimeout) {
				// A timeout has TWO causes and they are opposite verdicts:
				//
				//   1. The mutant is non-terminating. The suite hanging IS a
				//      caught divergence from the healthy baseline — a kill.
				//   2. The MACHINE was slow. A loaded shared runner (which is
				//      exactly where the GitHub Action executes) can push an
				//      ordinary run past a timeout derived from a baseline
				//      measured when the box was idle.
				//
				// Counting both as kills silently INFLATES the kill rate on a
				// busy machine — the same defect class as scoring a mutant the
				// compiler rejected as caught: crediting the tests with a
				// divergence they never detected.
				//
				// Tell them apart by re-probing the COMPLIANT code under
				// the same budget, not by re-running the mutant. Re-running the
				// mutant makes a genuine infinite loop wait twice (it must
				// exhaust a second, larger budget before the kill is recorded),
				// which is why the fast-kill guarantee this scorer advertises
				// belongs to the baseline probe instead:
				//
				//   - baseline still finishes  -> the box is fine, so the
				//     mutant really does not terminate. Kill, immediately.
				//   - baseline ALSO times out  -> the box is slow, and this
				//     mutant's run proves nothing. Not a kill, and not a
				//     survivor either: it is UNMEASURED, and an error is the
				//     honest report.
				//
				// WITH THE COMMAND THAT GRADED THE MUTANT, under its budget.
				// This ran the SHARED suite under a narrowed command's cap,
				// so a slow whole suite could not finish in a budget derived
				// from a two-test command, and a real non-terminating mutant
				// on a healthy box aborted the file's report as "too loaded"
				// (b3307bbbb5e6#R3). The question is whether THIS command
				// finishes on compliant code right now; only it can answer.
				//
				// AND PAYING THE MUTANT'S REBUILD (rebuildReprobe above).
				reCode, reWhat := reprobeCode, reprobeWhat
				if warm, nothing := cachedReprobeProvesNothing(mutantCap); nothing {
					outcomes[i] = outcome{err: fmt.Errorf("mutant %s: run timed out under --test-timeout %s, and the unmutated code's re-run cannot confirm that as a kill: it reads a cache the mutant must rebuild (the run that filled it took %s), so it would finish in a budget no rebuild fits — nothing is inferred from this mutant; give --test-timeout at least %s, or leave it out and the cap is derived", m.ID, mutantCap, warm.Round(time.Millisecond), (warm*mutantTimeoutMultiple + time.Second - 1).Truncate(time.Second))}
					return
				}
				bctx, bcancel := context.WithTimeout(withStopAt(ctx, gradeStop), mutantCap)
				bpassed, berr := runCmd(bctx, reCode, gradeCmd)
				bcancel()
				if berr == nil {
					// THE RE-PROBE MUST PASS, not merely return. This read
					// `_, berr :=` and credited a kill whenever the compliant
					// run came back within budget — including when it came
					// back FAILING. A suite that is failing at that moment
					// (flaky, or the box is unhealthy) proves nothing about
					// the mutant, and "timed out, then compliant failed" is
					// evidence the environment is wrong, not that the mutant
					// was caught.
					if !bpassed {
						outcomes[i] = outcome{err: fmt.Errorf("mutant %s: run timed out, and %s FAILED when re-run under the same budget (%s) — the suite is not stable right now, so nothing is inferred from this mutant", m.ID, reWhat, mutantCap)}
						return
					}
					// The re-probe IS this kill's confirmation: the
					// unmutated code finished, and passed, in the budget
					// the mutant ran out of.
					grading.KillConfirmation = KillConfirmedReprobed
					outcomes[i] = outcome{killed: true, grading: grading}
					return
				}
				if errors.Is(berr, ErrTestTimeout) {
					outcomes[i] = outcome{err: fmt.Errorf("mutant %s: run timed out AND %s timed out under the same budget (%s) — the machine is too loaded to grade this mutant; nothing is inferred from it", m.ID, reWhat, mutantCap)}
					return
				}
				outcomes[i] = outcome{err: berr}
				return
			}
			outcomes[i] = outcome{err: err}
			return
		}
		// test PASSED on a violation => it did NOT catch it. A failure is
		// only a CANDIDATE kill until the confirmation pass below agrees.
		if !passed {
			grading.KilledBy = killedBy
		}
		outcomes[i] = outcome{killed: !passed, candidate: !passed, cmd: cmd, gradeCmd: gradeCmd, gradeStop: gradeStop, grading: grading}
	}

	// confirmRun is one confirmation run under the mutant's own budget. A
	// run that did not finish within it reports timedOut, which every caller
	// reads as "did not pass" — never as a kill. Any other jail error, and
	// the file's own cancellation, is returned: like the timeout branch
	// above, a run that could not be RUN is not evidence either way.
	confirmRun := func(code string, cmd []string, stop func(string) bool, budget time.Duration) (passed, timedOut bool, err error) {
		rctx, cancel := context.WithTimeout(withStopAt(ctx, stop), budget)
		defer cancel()
		p, rerr := runCmd(rctx, code, cmd)
		switch {
		case rerr == nil:
			return p, false, nil
		case ctx.Err() != nil:
			return false, false, ctx.Err()
		case errors.Is(rerr, ErrTestTimeout) || errors.Is(rerr, context.DeadlineExceeded):
			return false, true, nil
		default:
			return false, false, rerr
		}
	}

	// confirmKill decides one candidate (see the confirmation pass below for
	// the why). It rewrites o in place: killed stays set with a
	// KillConfirmation, or becomes a survivor with UnrepeatedKilledBy, or
	// becomes unmeasured.
	compliantKPassed := map[string]bool{}
	confirmKill := func(m Mutant, o *outcome) error {
		// The anchor applied for the grading run a moment ago against the
		// same bytes; re-applying is the file existing for one more run,
		// not a second derivation of it.
		mutantCode, aerr := m.Apply(compliantCode)
		if aerr != nil {
			return aerr
		}
		budget := capFor(o.cmd)
		g := o.grading

		// Step A: the blamed test alone. Only a fail on the mutant AND a
		// pass on the compliant code confirms; everything else falls to B.
		if nameKiller && g.KilledBy != "" && cfg.killConfirmer != nil {
			if k, ok := cfg.killConfirmer(o.gradeCmd, g.KilledBy); ok {
				mp, mto, err := confirmRun(mutantCode, k, nil, budget)
				if err != nil {
					return err
				}
				if !mp && !mto {
					// The compliant code is the same for every mutant of
					// this file, so a PASS of K on it is remembered per
					// narrowed command (t14: seven candidates on one K).
					// Only a pass: an error or a timeout is not an answer
					// about K, and the next candidate asks again.
					key := strings.Join(k, "\x00")
					if compliantKPassed[key] {
						g.KillConfirmation = KillConfirmedAlone
						return nil
					}
					cp, cto, err := confirmRun(compliantCode, k, nil, budget)
					if err != nil {
						return err
					}
					if cp && !cto {
						compliantKPassed[key] = true
						g.KillConfirmation = KillConfirmedAlone
						return nil
					}
				}
			}
		}

		// Step B: the grading command again, on an idle run. A repeat that
		// timed out did not repeat the failure, so whether the box could
		// have finished it is asked of a run that pays the mutant's rebuild
		// (rebuildReprobe), as the first timeout's re-probe is; the cheap
		// unmutated run would pass and call a failure repeated that never
		// was (TestARepeatThatTimesOutIsJudgedOnTheRebuildProbe).
		mp, mto, err := confirmRun(mutantCode, o.gradeCmd, o.gradeStop, budget)
		if err != nil {
			return err
		}
		if mp {
			o.killed = false
			g.UnrepeatedKilledBy, g.KilledBy = g.KilledBy, ""
			g.KillConfirmation = KillNotRepeated
			return nil
		}
		againCode := compliantCode
		if mto {
			againCode = reprobeCode
			if warm, nothing := cachedReprobeProvesNothing(budget); nothing {
				o.killed = false
				g.KilledBy = ""
				o.unmeasured = true
				o.unmeasuredReason = fmt.Sprintf("kill not confirmed: the mutant's repeat ran out of --test-timeout %s, and the unmutated code's re-run cannot say the box would have finished it: it reads a cache the mutant must rebuild (the run that filled it took %s); give --test-timeout at least %s, or leave it out (command: %s)", budget, warm.Round(time.Millisecond), (warm*mutantTimeoutMultiple + time.Second - 1).Truncate(time.Second), ShellJoin(o.gradeCmd))
				return nil
			}
		}
		cp, cto, err := confirmRun(againCode, o.gradeCmd, o.gradeStop, budget)
		if err != nil {
			return err
		}
		if cp && !cto {
			g.KillConfirmation = KillConfirmedRepeated
			return nil
		}
		// KilledBy is cleared with the kill: it names the test that caught
		// a KILLED mutant, and this one is not killed.
		o.killed = false
		g.KilledBy = ""
		o.unmeasured = true
		o.unmeasuredReason = fmt.Sprintf("kill not confirmed: the grading command also failed on the unmutated code when re-run alone, so the suite is not stable enough for this mutant's failure to be evidence (command: %s)", ShellJoin(o.gradeCmd))
		if mto {
			o.unmeasuredReason = fmt.Sprintf("kill not confirmed: the mutant's repeat ran out of its %s budget, and %s did not pass in the same budget, so the box could not show it finishes such a run (command: %s)", budget, reprobeWhat, ShellJoin(o.gradeCmd))
		}
		return nil
	}

	if cfg.concurrency > 1 && len(mutants) > 1 {
		sem := make(chan struct{}, cfg.concurrency)
		var wg sync.WaitGroup
		for i, m := range mutants {
			if repOf[i] != i {
				continue
			}
			wg.Add(1)
			sem <- struct{}{}
			go func(i int, m Mutant) {
				defer wg.Done()
				defer func() { <-sem }()
				scoreOne(i, m)
			}(i, m)
		}
		wg.Wait()
	} else {
		for i, m := range mutants {
			if repOf[i] != i {
				continue
			}
			scoreOne(i, m)
		}
	}

	// EVERY FAILING RUN IS A CANDIDATE, CONFIRMED HERE BEFORE IT IS A KILL.
	//
	// A kill used to be the unchecked exit code of one run. REA's run t14
	// (2026-11-01) credited 7 kills to one slow (~6.5s) test that passes when
	// run alone on every one of those mutants — almost certainly a per-test
	// timeout under the load of parallel mutant runs. Each of those seven
	// read as a caught bug, and none had been.
	//
	// SERIAL, AFTER EVERY PARALLEL RUN HAS FINISHED, in mutant order. That is
	// the point of confirming at all: a confirmation that ran under the same
	// contention could repeat the false failure, and a compliant re-run
	// passing in that same moment would seal it as a kill. "The same
	// conditions" means the same command and the same budget on an otherwise
	// idle run, not the same load. The cost is wall clock that adds to the
	// run instead of overlapping it; holding a pool slot instead was rejected
	// for exactly the reason above.
	//
	// BEFORE duplicate inheritance, so a twin inherits the CONFIRMED outcome
	// and the confirmation is paid for once.
	//
	// Step A (only when the run named its killer K, the jail could hand back
	// output, and the runner can narrow to K): K alone on the mutant, then on
	// the compliant code. Fails then passes => killed, `alone`. Anything else
	// — K passing alone (including a zero-test run that exits 0: a narrowed
	// filter that matched nothing), either run timing out — is "not
	// confirmed", never a refutation: a test that leans on a sibling's setup
	// can pass alone and still be a real kill inside the suite.
	//
	// Step B: the mutant's own grading command again. A pass refutes the
	// kill — the suite has been seen passing on this mutant, so the first
	// failure was not the mutant's — and it is a survivor, which goes to the
	// test-writer like any other. A failure (or a timeout: the suite did not
	// pass) is checked against the compliant code under the same command:
	// pass => killed, `repeated`; anything else => the suite is not stable
	// enough for the failure to be evidence, and the mutant is UNMEASURED,
	// on the existing per-mutant path, so one unstable mutant does not abort
	// the file's report.
	//
	// A jail error that is not a timeout, or the file's own cancellation,
	// fails the report as any mutant that could not be RUN always has.
	gradingFailed := false
	for _, o := range outcomes {
		if o.err != nil {
			gradingFailed = true
			break
		}
	}
	candidates := 0
	if !gradingFailed {
		for i := range mutants {
			if repOf[i] == i && outcomes[i].candidate {
				candidates++
			}
		}
	}
	confirmStart := time.Now()
	confirmed := 0
	for i, m := range mutants {
		// A grading error fails the report below, so confirming would be up
		// to four serial runs per candidate whose answers nobody reads.
		if gradingFailed {
			break
		}
		if repOf[i] != i || !outcomes[i].candidate {
			continue
		}
		// A beat per candidate, on the channel this scorer already reports
		// on (log, as the fail-fast note above): the pass is serial wall
		// clock after every parallel run, and minutes of silence there read
		// as a hang.
		confirmed++
		log.Printf("adequacy: confirming kill %d of %d (%s)", confirmed, candidates, m.ID)
		if err := confirmKill(m, &outcomes[i]); err != nil {
			// The report fails on this error below; confirming the rest
			// would be runs whose answers nobody reads.
			outcomes[i].err = fmt.Errorf("mutant %s: confirming its kill: %w", m.ID, err)
			break
		}
	}

	if candidates > 0 {
		rep.ConfirmDuration = time.Since(confirmStart)
	}

	// Every duplicate inherits its representative's outcome VERBATIM — the
	// same verdict, the same killed_by, the same invalid reason — because it
	// is the same edit and would have produced exactly that. Duration is
	// inherited too and is the ONE field that is a claim about a run that did
	// not happen; it is the twin's real measurement of the identical work, and
	// mutantSpread reads a set of durations, not a bill.
	for i := range mutants {
		j := repOf[i]
		if j == i {
			continue
		}
		o := outcomes[j]
		if o.grading != nil {
			g := *o.grading
			o.grading = &g
		}
		outcomes[i] = o
	}

	gateSkippedN := 0
	for _, o := range outcomes {
		if o.gateSkipped {
			gateSkippedN++
		}
	}
	if gateSkippedN > 0 {
		note := fmt.Sprintf("the compile gate could not run on %d mutant(s); they were graded by execution alone", gateSkippedN)
		if rep.CompileGateNote != "" {
			note = rep.CompileGateNote + "; " + note
		}
		rep.CompileGateNote = note
	}

	for i, m := range mutants {
		if outcomes[i].err != nil {
			// Fail the whole report, exactly as the sequential path did: a
			// mutant that could not be RUN is not a mutant that survived, and
			// must never be scored as one.
			return Report{}, outcomes[i].err
		}
		if outcomes[i].invalid {
			rep.Invalid = append(rep.Invalid, m.ID)
			if r := outcomes[i].invalidReason; r != "" {
				if rep.InvalidReasons == nil {
					rep.InvalidReasons = map[string]string{}
				}
				rep.InvalidReasons[m.ID] = r
			}
			continue
		}
		// The grading record is kept for every mutant that has one — an
		// UNMEASURED mutant's included: which command would have graded it
		// and under which rule is what the scorer learned, and it was being
		// computed and dropped (b3307bbbb5e6#R4). Total and the spreads never
		// read this map's keys, so the record costs the numbers nothing.
		if g := outcomes[i].grading; g != nil {
			if rep.PerMutant == nil {
				rep.PerMutant = map[string]MutantGrading{}
			}
			rep.PerMutant[m.ID] = *g
		}
		if outcomes[i].unmeasured {
			rep.Unmeasured = append(rep.Unmeasured, m.ID)
			if rep.UnmeasuredReasons == nil {
				rep.UnmeasuredReasons = map[string]string{}
			}
			rep.UnmeasuredReasons[m.ID] = outcomes[i].unmeasuredReason
			continue
		}
		if outcomes[i].killed {
			rep.Killed = append(rep.Killed, m.ID)
			continue
		}
		rep.Survived = append(rep.Survived, m.ID)
	}
	// Total is the GRADED count. Set here, after the gate has run, rather than
	// from len(mutants) up front: dividing by the emitted count would put the
	// invalid mutants back into the denominator by the back door.
	rep.Total = len(rep.Killed) + len(rep.Survived)
	rep.MutantDurationMedian, rep.MutantDurationMax = mutantSpread(rep.PerMutant)
	return rep, nil
}

// mutantSpread is the middle and the worst of what grading one mutant cost,
// over the mutants that were actually graded. Both are zero when nothing was
// timed — a run whose baseline failed, or one on a Jail so fast every run
// rounds to nothing — and every reader stores that as NULL rather than as a
// file whose mutants were free.
func mutantSpread(per map[string]MutantGrading) (median, max time.Duration) {
	if len(per) == 0 {
		return 0, 0
	}
	ds := make([]time.Duration, 0, len(per))
	for _, g := range per {
		if g.Duration > 0 {
			ds = append(ds, g.Duration)
		}
	}
	if len(ds) == 0 {
		return 0, 0
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
	// The UPPER of the two middle values on an even count, matching the
	// tests-per-mutant spread beside it: this is a duration some mutant
	// really took, not an average of two that nothing did.
	return ds[len(ds)/2], ds[len(ds)-1]
}

// lastLines returns the final n lines of s — a failing command's summary is at
// the end of its output, which is the half that explains itself.
func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
