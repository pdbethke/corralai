// SPDX-License-Identifier: Elastic-2.0

package advpool

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/pdbethke/corralai/internal/shadowpool"
	"log"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/pdbethke/corralai/internal/adequacy"
	"github.com/pdbethke/corralai/internal/buildstore"
	"github.com/pdbethke/corralai/internal/certify"
	golang "github.com/pdbethke/corralai/internal/lang"
	"github.com/pdbethke/corralai/internal/pairing"
	"github.com/pdbethke/corralai/internal/testgen"
	"github.com/pdbethke/corralai/internal/testmap"
	"github.com/pdbethke/corralai/internal/transparency"
)

// pluginFor resolves the language plugin from the code file's extension,
// fail-closed on an unknown language (the gate never grades what it cannot
// run).
func pluginFor(codePath string) (golang.Plugin, error) {
	p, ok := golang.Detect(codePath)
	if !ok {
		return nil, fmt.Errorf("advpool: no language plugin for %q — refusing to grade", codePath)
	}
	return p, nil
}

// advPoolTestPath names the synthetic test file a candidate test is written
// to in the jail workspace: pairing.Primary over the code file's own plugin's
// TestRules. A file no plugin claims is named by Go's rules instead, matching
// advPoolBase, which gives such a file the Go scaffold — the test name and the
// scaffold must agree on one language. A claimed plugin that yields no
// candidate would also fall back to Go's name; no shipped plugin does.
//
// For a language with an Inline rule (Rust) Primary IS the source, so this
// returns codePath itself, and a workspace built from it would overwrite the
// code under test. Nothing here prevents that; lang.CheckTestLanding does,
// refusing such a file at every entry with no repository to read its
// landing from (the brain's AdvPoolRuntime.StartRun, certify --adversarial,
// single-file certify --local) before this is ever called — see that
// function's doc for the list and why the condition is derived from the
// landing rather than a language name. A Rust file the repository doors
// admit has a Declared or an Inline landing, and its authored test never
// comes here: authoredTestPath answers it from the AuthoredLanding, and an
// Inline one rides the code itself (AuthoredLanding.authored).
func advPoolTestPath(codePath string) string {
	if p, err := pluginFor(codePath); err == nil {
		if c, ok := pairing.Primary(p.TestRules(), codePath); ok {
			return c.Path
		}
	}
	// Neither discarded ok can be false: Go is always registered, and its
	// single Sibling rule always yields a candidate.
	goPlug, _ := golang.ByName("go")
	c, _ := pairing.Primary(goPlug.TestRules(), codePath)
	return c.Path
}

// authoredTestMarker distinguishes the pool's authored test file from the
// dev's own test living in the same directory. Deliberately part of the STEM
// (not the extension or a prefix) so each plugin's own TestRules convention
// still wraps it into a discovery-matching name — `_corral` survives into
// tests/test_cli_corral.py, login_corral_test.go, pricing_corral_test.rb and
// foo_corral.test.js alike.
const authoredTestMarker = "_corral"

// authoredTestCollisionLimit bounds the disambiguation search below. Reaching
// it means ten distinct candidate names were all already real repo files,
// which is not a shape any real project has — falling back is honest
// degradation, and the positive control still grades the result.
const authoredTestCollisionLimit = 10

// AuthoredLanding is where this run's authored test lands — the
// pairing.Landing the door computed with lang.TestLanding, its Path rewritten
// to the workspace key — and Existing, that file's content when the door read
// it. It is computed ONCE, by the door that admitted the file
// (lang.CheckTestLanding read the same value), and carried: on RunSpec (the
// driver's own refusal and the writer's prompt) and on JailValidator and
// JailScorer (every workspace that holds an authored test), all three set
// from one variable by the caller. Nothing in this package re-derives it.
//
// Existing is carried rather than read from BaseFiles because on the
// workspace substrate BaseFiles is deliberately EMPTY (the checkout is
// already on disk), and an Into landing composed onto "" would replace the
// project's test file with corral's module alone.
//
// The zero value is "no landing computed": authoredTestPath keeps its
// path-language rule, and lang.CheckTestLanding refuses a content language —
// fail closed.
type AuthoredLanding struct {
	pairing.Landing
	Existing string
	// Occupied names the candidate paths for a NEW authored test file
	// (AuthoredTestCandidates) that the checkout already holds, as the door
	// read them off the disk. authoredTestPath steps past them as it steps
	// past a file in BaseFiles. It is carried for the same reason Existing
	// is: on the workspace substrate BaseFiles is empty, so the rule saw no
	// file there and named the developer's own tests/test_x_corral.py, which
	// the run then replaced with corral's test for its length
	// (CR-20261214-13). Unused by an Into landing, which names its file.
	Occupied []string
}

// AppendTo is the file an authored test must be appended to — the landing's
// Path when it is a landing INTO an existing file, "" when the test is a file
// of its own. The one reading of the landing every reporter uses
// (Verdict.AuthoredLanding).
func (l AuthoredLanding) AppendTo() string {
	if !l.Into {
		return ""
	}
	return l.Path
}

// Inline reports whether the authored test lands in the code file itself: a
// landing Into the audited source (Rust's inline `mod tests`, the block
// reaching the code with `use super::*` at depth 0). Such a test cannot be
// written once at its path, because every grading run writes the code it is
// asking about (original, mutant or canary) at that very path; it must ride
// the code into each run instead (authored).
func (l AuthoredLanding) Inline(codePath string) bool {
	return l.Into && l.Path != "" && filepath.Clean(filepath.FromSlash(l.Path)) == filepath.Clean(filepath.FromSlash(codePath))
}

// authored is the workspace a run of the authored test (content, as
// ParseTest landed it) sees, as the Overlay its code is written through: base
// with the test landed at testPath — ComposeLanding, the landing file's
// existing bytes with the block appended, for an Into landing; the test
// alone, as a file of its own, otherwise — or, for an Inline landing, base
// untouched and the block appended to whatever code the run writes at
// codePath (adequacy.AppendBlock). Nothing is ever written at testPath for an
// inline landing: that path IS codePath, and a write there would be
// overwritten by the code, or would overwrite it.
//
// The one rule for where an authored test goes in a workspace, shared by
// CompileTest, the authored pass, the clean-code failure run and the
// positive control, so the file compiled and the file graded are composed
// the same way. base is never modified.
func (l AuthoredLanding) authored(base map[string]string, codePath, testPath, content string) adequacy.Overlay {
	ws := maps.Clone(base)
	if ws == nil {
		ws = map[string]string{}
	}
	if l.Inline(codePath) {
		return adequacy.Overlay{Base: ws, CodePath: codePath, Compose: adequacy.AppendBlock(content)}
	}
	ws[testPath] = golang.ComposeLanding(l.Landing, l.Existing, content)
	return adequacy.Overlay{Base: ws, CodePath: codePath}
}

// authoredTestPath derives the path the POOL-AUTHORED test is written to in
// repo-aware mode. It differs from advPoolTestPath (which names the synthetic
// SINGLE-FILE test path) in the one way that decides whether the authored
// test grades anything at all: the file must land somewhere the project's own
// unmodified test command actually COLLECTS.
//
// advPoolTestPath returns a sibling of the code file, which is wrong for any
// project that confines discovery to a test root. pallets/flask is the
// measured case: `testpaths = ["tests"]` in pyproject.toml means a test
// written to src/flask/cli_test.py is never collected, so it compiles, it
// "passes", and it grades NOTHING — the exact CompliantPass=true
// CanaryKilled=false [TEST UNSOUND] verdict a paid audit produced on
// 2026-07-31.
//
// The fix relocates the code file's STEM into the DEV TEST's own directory
// and lets the language plugin name it from there. The dev test's directory
// is collected BY CONSTRUCTION — it holds the test that paired with this code
// file, and that suite demonstrably executes the file, since running it is
// what produced the dev-adequacy score this whole run is measured against.
// Deriving the NAME from the plugin keeps this language-agnostic: corral
// never parses `testpaths`, jest `roots`, or a rake FileList, an endless
// per-language tail in which every miss is a silent wrong verdict rather than
// a loud one.
//
// `base` is the repo workspace (may be nil): the returned path is overlaid
// onto it, so a name the repo ALREADY contains would silently replace real
// source — the same class of defect as the stale-.pyc phantom survivors, a
// measurement taken in a workspace that is not the one it claims to be. Any
// clash is disambiguated away; an empty devTestPath (single-file mode, or any
// caller with no dev test to offer) falls back to advPoolTestPath unchanged.
//
// l is the run's AuthoredLanding, and it is asked FIRST: a landing INTO an
// existing file (a Rust source whose own `mod` declaration loads a separate
// test file) is that file, whatever the dev test is — the relocation below
// would invent foo_corral_tests.rs, which no module declaration compiles, so
// the authored test would grade nothing. The zero AuthoredLanding (every
// path language, and every caller with no landing) leaves the rule below
// exactly as it was.
func authoredTestPath(l AuthoredLanding, codePath, devTestPath string, base map[string]string) string {
	if l.Into {
		return l.Path
	}
	fallback := advPoolTestPath(codePath)
	for _, q := range AuthoredTestCandidates(codePath, devTestPath) {
		if q == "" || q == devTestPath || q == codePath || slices.Contains(l.Occupied, q) {
			continue
		}
		if _, exists := base[q]; !exists {
			return q
		}
	}
	return fallback
}

// AuthoredTestCandidates is every path authoredTestPath may give a new
// authored test file beside devTestPath, in the order it tries them: the
// marked name, then the marked name numbered 1 to
// authoredTestCollisionLimit-1. Exported so the door that holds the checkout
// can say which of them are already files (AuthoredLanding.Occupied) without
// a second copy of the naming rule. Nil when there is no dev test or no
// plugin, where authoredTestPath answers advPoolTestPath.
func AuthoredTestCandidates(codePath, devTestPath string) []string {
	if strings.TrimSpace(devTestPath) == "" {
		return nil
	}
	p, err := pluginFor(codePath)
	if err != nil {
		return nil
	}

	dir := filepath.Dir(devTestPath)
	ext := filepath.Ext(codePath)
	stem := strings.TrimSuffix(filepath.Base(codePath), ext)

	// WHICH of the plugin's conventions the project actually uses is read
	// off the dev test itself: when its basename contains the code stem
	// (calc_spec.rb, test_calc.py, calc.test.js all contain "calc"), the
	// authored name is that basename with the stem swapped for stem+marker —
	// the same shape, in the same directory. Taking the plugin's rank-0 form
	// unconditionally handed an RSpec project `spec/calc_corral_test.rb`,
	// which `rspec` (pattern `*_spec.rb`) never collects — so no survivor
	// could ever be proven there, and the positive control refused the audit
	// blaming the operator's command. A dev test whose name does not contain
	// the stem (a hand-mapped, unconventional pairing) falls back to the
	// plugin's rank-0 form as before.
	devBase := filepath.Base(devTestPath)
	var out []string
	for i := 0; i < authoredTestCollisionLimit; i++ {
		marker := authoredTestMarker
		if i > 0 {
			marker = fmt.Sprintf("%s%d", authoredTestMarker, i)
		}
		var pick string
		if marked, ok := markStem(devBase, stem, marker); ok {
			pick = filepath.Join(dir, marked)
		} else {
			// Ask the plugin what a test for the marked stem is CALLED
			// (pairing.Primary on a synthetic source) and keep only that
			// name, in the dev test's directory. Only the name: the
			// directory is the dev test's, which its runner collects, and a
			// rule that maps a source's directory to a test directory would
			// map this one a second time. SwiftPM's (Sources/<T>/ to
			// Tests/<T>Tests/) turned Tests/CalcTests/ into
			// Tests/CalcTestsTests/, a directory SwiftPM never compiles.
			// Every other path language's primary rule is a sibling, whose
			// directory is the synthetic source's own, so for them this is
			// the path it always was (Rust lands Into a file, returned
			// by authoredTestPath before it asks).
			c, ok := pairing.Primary(p.TestRules(), filepath.Join(dir, stem+marker+ext))
			if !ok {
				return out
			}
			pick = filepath.Join(dir, filepath.Base(c.Path))
		}
		out = append(out, filepath.ToSlash(pick))
	}
	return out
}

// markStem returns devBase with marker appended to the code stem where the
// stem appears in the NAME part of devBase as a whole token — bounded by
// the start or end of the name or by a non-alphanumeric character — and
// false when it does not. The extension is never searched: the stem `go`
// occurs in every `.go` file name, and an unanchored first-occurrence
// replace turned `foo_test.go` into `foo_test.go_corral` (no extension) and,
// for the stem `st`, `login_test.go` into `login_test_corral.go` (no
// `_test.go` suffix) — an authored test that is never collected, which is
// the trap that reports `proven_missed 0` forever. Found by a gemini
// reviewer, let stand by a Claude Code verifier (review a79b583bacea#R1).
func markStem(devBase, stem, marker string) (string, bool) {
	if stem == "" {
		return "", false
	}
	ext := filepath.Ext(devBase)
	name := strings.TrimSuffix(devBase, ext)
	ident := func(c byte) bool {
		return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
	}
	for from := 0; from <= len(name)-len(stem); {
		i := strings.Index(name[from:], stem)
		if i < 0 {
			return "", false
		}
		i += from
		end := i + len(stem)
		if (i == 0 || !ident(name[i-1]) || !ident(stem[0])) && (end == len(name) || !ident(name[end]) || !ident(stem[len(stem)-1])) {
			return name[:end] + marker + name[end:] + ext, true
		}
		from = i + 1
	}
	return "", false
}

// goScaffold is the exact go workspace scaffold/default test command kept
// from the prior implementation's fallback (mirrors
// internal/controlgate.LangScaffold("go"), duplicated here in miniature so
// this leaf package need not import internal/controlgate).
func goScaffold() (base map[string]string, testCmd []string) {
	return map[string]string{"go.mod": "module control\ngo 1.26\n"}, []string{"go", "test", "./..."}
}

// advPoolBase returns the workspace scaffold + default test command for the
// code file's resolved language plugin. The default testCmd is deliberately
// RECURSIVE for go ("./...", never controlgate.LangScaffold's own "./"
// default): a run's code_path is very commonly a subdirectory (e.g.
// internal/auth/login.go), which lands the candidate files under
// internal/auth/ in the jail workspace — "go test ./" from the module root
// only ever sees the root package (no .go files there), so a non-recursive
// default would silently no-op the scorer/compile-check for every
// subdirectory target. This is the SAME asymmetry bug CompileTest had (I-1):
// the scorer already honors the run's own TestCmd when set, this only fixes
// the fallback used when TestCmd is empty.
//
// Unknown/unresolvable codePath falls back to the exact go scaffold/cmd kept
// from the prior go-only implementation — callers that can fail instead
// (StartRun) preflight first and refuse the run rather than silently
// grading under the wrong language.
func advPoolBase(codePath string) (base map[string]string, testCmd []string) {
	if p, err := pluginFor(codePath); err == nil {
		return p.Scaffold(), p.TestCmd()
	}
	return goScaffold()
}

// JailScorer adapts adequacy.Score (the SAME deterministic, brain-side,
// jail-run mutation scorer the control gate uses) to advpool.Scorer. This is
// the soundness-#1 seam: the driver never trusts a worker's self-reported
// kill rate, only what this Scorer actually observes running in the jail.
type JailScorer struct {
	Jail adequacy.Jail
	// RepoDir is the operator's checkout, "" in single-file mode. It is read
	// only to scope the mutant compile gate the way the test command was
	// scoped (see compileCheckFor); nothing is written to it.
	RepoDir string
	// BaseFiles, when non-nil, switches the scorer into REPO-AWARE mode: the
	// jail workspace is seeded with these files (a whole cloned repo/package,
	// keyed by repo-relative path) instead of the synthetic single-file
	// scaffold, `codePath` is the repo-relative path of the file under audit
	// (so a mutant overwrites the real file IN CONTEXT), and the project's OWN
	// test command (the run's TestCmd) grades it. The dev's tests already live
	// in BaseFiles, so — unlike single-file mode — no synthetic dev-test is
	// overlaid. nil preserves the exact single-file behavior byte-for-byte.
	BaseFiles map[string]string
	// MutantTimeout, when > 0, overrides adequacy.Score's auto-derived
	// per-mutant timeout (see adequacy.WithMutantTimeout) with an explicit
	// cap — the plumbing for `certify --local --test-timeout`. The zero
	// value (so every existing JailScorer{} literal keeps today's behavior
	// unchanged) means auto-derive from the healthy baseline's own runtime.
	MutantTimeout time.Duration
	// DevTestPath is the repo-relative path of the DEV's own paired test, used
	// only to site the POOL-AUTHORED test somewhere the project actually
	// collects — see authoredTestPath. Empty (the zero value, so every
	// existing literal is unchanged) keeps the old sibling-of-the-code-file
	// placement, which single-file mode wants and which silently graded
	// nothing on any project that confines discovery to a test root.
	DevTestPath string
	// Landing is the run's AuthoredLanding (see its doc): where the authored
	// test is written and what is already there. MUST equal the
	// JailValidator's and the RunSpec's — one value, set by the caller.
	Landing AuthoredLanding
	// EvidenceLines are the audited source's own test-module lines (an inline
	// Rust `#[cfg(test)] mod`), read through repoindex. Every Score call this
	// scorer makes refuses a mutant that edits them (adequacy.WithEvidenceLines).
	// Empty for a language whose source declares none.
	EvidenceLines []golang.LineRange
	// Lang, Selection and SelectionMap shape the AUTHORED pass's command
	// (authoredCmd); the DEV pass's is built by its callers, from the same
	// fields on the RunSpec, via DevCommand. The selection engine
	// (testmap.WithAuthoredTest) adds the authored test's path to the
	// selection — under selection the authored test is not in the evidence
	// and would otherwise never be collected, which reads as TEST UNSOUND for
	// every file. SelectionMap is the map Selection was made from: it names
	// the runner row that builds the command and the grain the engine builds
	// it at, neither of which a Selection carries. It MUST be the RunSpec's
	// SelectionMap — one value, set by the caller.
	Lang         string
	Selection    golang.Selection
	SelectionMap testmap.Map
	// Concurrency, when > 1, scores that many mutants at once. The zero value
	// (every existing JailScorer{} literal) is strictly sequential — today's
	// behavior, unchanged.
	//
	// THE CALLER OWNS THE SAFETY ARGUMENT, because it depends entirely on which
	// Jail is wired in (see adequacy.WithConcurrency): bwrapJail does its own
	// os.MkdirTemp per call and is safe; adequacy.WorkspacePool borrows one of
	// its N private trees per call and is safe up to N (its Trees() is the
	// only honest value); a bare adequacy.WorkspaceRunner mutates ONE checkout
	// in place with no mutex and MUST stay at 1. This field cannot
	// tell the difference, so it must never be set from anywhere that doesn't
	// know the substrate — see cmd/corral's resolveMutantConcurrency, which is
	// the single place that decision is made.
	Concurrency int
	// FailureParser, when non-nil, names the first test that failed on each
	// KILLED mutant, read out of the runner's own output (see
	// adequacy.WithFailureParser). nil — every existing JailScorer{} literal
	// — records nothing, which is what the ledger held before this existed.
	//
	// It is passed in rather than derived from Lang here so that the ONE
	// place that resolves a plugin for a run also decides whether that
	// plugin's runner output is parseable at all.
	FailureParser golang.FailureParser
	// KillerCmd, when non-nil, narrows a mutant's grading command to the one
	// test the failing run blamed, so a kill is confirmed by that test alone
	// on the mutant and on the unmutated code (see adequacy.WithKillConfirmer).
	// nil — every existing JailScorer{} literal — still confirms every kill,
	// by repeating its grading run: there is no unconfirmed state.
	//
	// Passed in rather than derived from Lang here for the reason
	// FailureParser is: it is the same runner row, resolved in the same place.
	KillerCmd adequacy.KillerCmdFor
	// FailFast, when non-nil, lets each MUTANT's run stop at its first failing
	// test (see adequacy.WithMutantFailFast). nil — every existing
	// JailScorer{} literal, and the `--no-fail-fast` escape hatch — runs every
	// selected test to completion, which is what corral always did.
	//
	// Passed in rather than derived from Lang here for the same reason
	// FailureParser is: the ONE place that resolves a plugin for a run also
	// decides whether the operator asked for this at all.
	FailFast adequacy.FailFastFor
	// CommandRewrite, when non-nil, rewrites EVERY command this scorer hands
	// its Jail, through one helper (rewriteCmd): Score's own commands by way
	// of adequacy.WithCommandRewrite in baseScoreOpts, and the commands the
	// other doors run (CompliantRun, the positive control). cmd/corral sets
	// it (gradingRewrite) to two rewrites, either of which may be absent:
	// when the Jail shares a tool cache among its runs, the no-replay rewrite,
	// because such a cache also holds test RESULTS and a command that reached
	// the jail unrewritten could replay one instead of running the test; then,
	// last, the runner row's report rewrite (lang.ReportArgv: pytest's -rfE
	// and its failure hook's `sh -c` wrapper, without which a project's own
	// report settings hide what FailureParser and salvage read), on the jail
	// and on the workspace substrate alike. Because that wrapper is a command
	// nothing can narrow, every door derives its command from the operator's
	// own words and calls this as its last step before the Jail. nil
	// — every existing JailScorer{} literal, the daemon's included — hands
	// the jail the operator's command byte for byte.
	//
	// Passed in rather than derived from Lang here for the reason
	// FailureParser is: the ONE place that builds the grading jail also
	// decides whether it shares a cache at all, and an unshared run must keep
	// the operator's command but for the report rewrite (the runner row's
	// report flags, and its failure hook's wrapper around the same words).
	CommandRewrite func(cmd []string) []string
	// WarmCheck, when non-nil, says whether the DEV pass's own baseline
	// command forbids a cached test result once rewritten (cmd/corral sets it
	// from lang.RunCacheCmd: true only for RunCacheRewritten). The dev pass,
	// and only the dev pass (ScoreDevReport), asks it of the exact command it
	// is about to run on the unmutated tree, and warms the jail's shared
	// cache with that baseline only when it answers true. nil — every
	// existing JailScorer{} literal, the daemon's included — never warms.
	WarmCheck func(cmd []string) bool
}

// ScoreDevReport is ScoreReport / ScoreReportFor for the run's DEV-suite
// pass, the one pass that may warm the grading jail's shared cache: it runs
// the developer's own tests on the unmutated tree, so what its baseline writes
// to the cache is the project's own build. WarmCheck is asked of the exact
// baseline command here, where it is known. A nil cmdFor is ScoreReport.
func (s JailScorer) ScoreDevReport(ctx context.Context, codePath, code, test string, mutants []adequacy.Mutant, testCmd string, cmdFor adequacy.CommandFor) (adequacy.Report, error) {
	scoreBase, cmd := s.scoreWorkspace(codePath, test, testCmd)

	opts := s.gatedScoreOpts(codePath, scoreBase)
	if cmdFor != nil {
		opts = append(opts, adequacy.WithCommandFor(cmdFor))
	}
	if s.WarmCheck != nil && s.WarmCheck(cmd) {
		opts = append(opts, adequacy.WithWarmBaseline())
	}
	rep, err := adequacy.Score(ctx, s.Jail, scoreBase, codePath, code, mutants, cmd, opts...)
	if err != nil {
		return adequacy.Report{}, fmt.Errorf("advpool: score dev report: %w", err)
	}
	return rep, nil
}

// rewriteCmd is cmd as the jail is handed it: through f when f is set, else
// untouched. The one helper behind every door that runs a command outside
// adequacy.Score, so a door cannot be added that forgets the rewrite.
func rewriteCmd(f func([]string) []string, cmd []string) []string {
	if f == nil {
		return cmd
	}
	return f(slices.Clone(cmd))
}

// scoreOpts is the option list every adequacy.Score call in this file shares.
// Factored out because there are three such calls with identical options and a
// fourth would be added by the next feature — a per-call copy is exactly how
// one path silently keeps scoring sequentially while the others parallelize.
//
// WithWarmBaseline is deliberately NOT in this list. Every Score call shares
// it, and most of them run a tree that holds a test a model wrote (the
// authored and salvage passes) or are not the developer's own suite (the
// critic's checks, the matrix); warming writes the cache every later run
// reads. It is added at ONE call site, ScoreDevReport.
func (s JailScorer) baseScoreOpts() []adequacy.ScoreOption {
	return []adequacy.ScoreOption{
		adequacy.WithMutantTimeout(s.MutantTimeout),
		adequacy.WithConcurrency(s.Concurrency),
		adequacy.WithFailureParser(s.FailureParser),
		adequacy.WithKillConfirmer(s.KillerCmd),
		adequacy.WithMutantFailFast(s.FailFast),
		adequacy.WithCommandRewrite(s.CommandRewrite),
		adequacy.WithEvidenceLines(s.EvidenceLines),
	}
}

// gatedScoreOpts is baseScoreOpts PLUS the mutant compile gate. It is used by
// the DEV-scoring paths only — the ones that produce DevKillRate, the number
// the signed record asserts.
//
// ScoreAuthoredReport deliberately does NOT use it. The mutants it is handed
// are SURVIVORS of the dev pass, so they have already demonstrated they build
// and run; re-gating them buys nothing, costs a check per survivor, and adds a
// real failure mode — the authored test shares the workspace, so a test that
// compiles but trips a stricter checker would mark every survivor invalid and
// erase the very set being adjudicated.
func (s JailScorer) gatedScoreOpts(codePath string, base map[string]string) []adequacy.ScoreOption {
	opts := s.baseScoreOpts()

	// THE MUTANT COMPILE GATE. Without it, a mutant that does not build makes
	// the test command exit non-zero and adequacy scored that as a KILL — the
	// suite credited with catching a bug that never existed in runnable form.
	// The inflation lands hardest on low-coverage code, where more mutations
	// fail to build and fewer are genuinely caught, and corral's product is a
	// SIGNED record asserting "your tests catch K% of injected bugs".
	//
	// The check is the LANGUAGE PLUGIN's own (the same CompileCheck sequence
	// JailValidator.CompileTest already uses for authored tests), so nothing
	// here pattern-matches compiler output — which would silently misclassify
	// for python, ruby, javascript and typescript.
	p, err := pluginFor(codePath)
	if err != nil {
		// An unsupported language cannot be audited at all; it fails with a
		// real message elsewhere. Inventing a gate here would only turn that
		// into "every mutant invalid", which is a worse diagnosis.
		return opts
	}
	if cc, test, codeOnly := s.mutantGate(p, codePath, base); len(cc) > 0 {
		opts = append(opts, adequacy.WithMutantCompileCheck(cc))
		if len(codeOnly) > 0 {
			opts = append(opts, adequacy.WithMutantCompileFallback(test, codeOnly))
		}
	}
	return opts
}

// mutantGate is the compile gate's sequence for codePath, checking the test
// mutantGateTestPath names, and, when that test is not the code and the
// plugin's check reads it (the two sequences differ), the test's path and
// the sequence on the code alone: the check every language ran before the
// gate was handed a test, which adequacy falls back to when the unmutated
// tree's check rejects the test (see adequacy.WithMutantCompileFallback).
// No shipped language therefore loses a gate it had on the code alone.
func (s JailScorer) mutantGate(p golang.Plugin, codePath string, base map[string]string) (check [][]string, testPath string, codeOnly [][]string) {
	t := s.mutantGateTestPath(codePath, base)
	check = compileCheckFor(p, s.RepoDir, codePath, t)
	if t == codePath {
		return check, "", nil
	}
	alone := compileCheckFor(p, s.RepoDir, codePath, codePath)
	if reflect.DeepEqual(alone, check) {
		return check, "", nil
	}
	return check, t, alone
}

// mutantGateTestPath is the test file the mutant compile gate checks beside
// the code. A mutant can break only the tests' view of the code (a changed
// signature a test calls): the code itself still builds, the suite's build
// fails, and without a test in the check that failure is scored as a KILL.
// So the gate is handed a test the tree holds, in this order:
//
//  1. the authored test, when its path is already a file of the tree (a
//     landing Into the project's own test file);
//  2. the developer's own test, which every repo-mode run has: the jail's
//     workspace map holds it (it is put there explicitly), and on the
//     workspace substrate the map is deliberately EMPTY because the
//     checkout it was read from IS the tree (see AuthoredLanding);
//  3. the code alone, when neither is in the tree: single-file mode, where
//     the dev test sits at the synthetic advPoolTestPath under whatever
//     name the operator gave it, and a run with no dev test.
//
// Never a path the tree lacks: a per-file checker (python, ruby, node) is
// handed BOTH paths and fails on a missing one, which would mark EVERY
// mutant invalid and erase the exam entirely.
//
// What each plugin's check does with the dev test: Go and Rust ignore the
// test path (their builds already compile the tests); TypeScript type-checks
// the dev test against the mutant; Swift builds the dev test's target, which
// compiles the source with it; Python, Ruby, JavaScript and PHP add the dev
// test, which a mutant never changes, to their per-file syntax and lint
// checks. A check that rejects the dev test as it stands falls back to the
// code alone for the file (mutantGate), never switching the gate off.
func (s JailScorer) mutantGateTestPath(codePath string, base map[string]string) string {
	if p := authoredTestPath(s.Landing, codePath, s.DevTestPath, s.BaseFiles); inMap(base, p) {
		return p
	}
	if s.DevTestPath != "" && (inMap(base, s.DevTestPath) || (s.BaseFiles != nil && len(s.BaseFiles) == 0)) {
		return s.DevTestPath
	}
	return codePath
}

func inMap(m map[string]string, k string) bool { _, ok := m[k]; return ok }

func (s JailScorer) Score(ctx context.Context, codePath, code, test string, mutants []adequacy.Mutant, testCmd string) (float64, []adequacy.Mutant, error) {
	scoreBase, cmd := s.scoreWorkspace(codePath, test, testCmd)

	rep, err := adequacy.Score(ctx, s.Jail, scoreBase, codePath, code, mutants, cmd, s.gatedScoreOpts(codePath, scoreBase)...)
	if err != nil {
		return 0, nil, fmt.Errorf("advpool: score: %w", err)
	}
	return rep.KillRate(), survivorsFrom(rep, mutants), nil
}

// ScoreReport is Score's richer sibling: it reuses the SAME scoreWorkspace +
// adequacy.Score call Score itself makes above, but returns the raw
// adequacy.Report instead of collapsing it to a kill rate + survivor slice —
// so a caller can distinguish a baseline that couldn't pass (CompliantPass
// false) from a genuine zero-kill (CompliantPass true, len(Killed)==0).
//
// It runs EXACTLY the command it is handed. It used to narrow that command to
// the run's Selection itself, which broke the matrix — whose whole point is to
// score one named test selector at a time — and which is why narrowing now
// lives at the callers that mean "the run's command" (see DevCommand).
func (s JailScorer) ScoreReport(ctx context.Context, codePath, code, test string, mutants []adequacy.Mutant, testCmd string) (adequacy.Report, error) {
	scoreBase, cmd := s.scoreWorkspace(codePath, test, testCmd)

	rep, err := adequacy.Score(ctx, s.Jail, scoreBase, codePath, code, mutants, cmd, s.gatedScoreOpts(codePath, scoreBase)...)
	if err != nil {
		return adequacy.Report{}, fmt.Errorf("advpool: score report: %w", err)
	}
	return rep, nil
}

// ScoreFor is Score with a per-mutant command: identical in every respect
// except that each mutant is graded by cmdFor(m) instead of the shared
// testCmd. It is JailScorer's half of PerMutantScorer — see that interface
// for why the richer contract is optional. A nil cmdFor is exactly Score.
func (s JailScorer) ScoreFor(ctx context.Context, codePath, code, test string, mutants []adequacy.Mutant, testCmd string, cmdFor adequacy.CommandFor) (float64, []adequacy.Mutant, error) {
	scoreBase, cmd := s.scoreWorkspace(codePath, test, testCmd)

	opts := append(s.gatedScoreOpts(codePath, scoreBase), adequacy.WithCommandFor(cmdFor))
	rep, err := adequacy.Score(ctx, s.Jail, scoreBase, codePath, code, mutants, cmd, opts...)
	if err != nil {
		return 0, nil, fmt.Errorf("advpool: score: %w", err)
	}
	return rep.KillRate(), survivorsFrom(rep, mutants), nil
}

// ScoreReportFor is ScoreReport with a per-mutant command — JailScorer's
// other half of PerMutantScorer. The returned Report carries PerMutant: what
// each mutant was actually graded with, which is what lets the verdict
// disclose the narrowing instead of merely performing it.
//
// The baseline and the compile gate still run the shared command: they are
// questions about the FILE (does the suite pass at all, does this mutant
// compile), not about one mutant's span.
func (s JailScorer) ScoreReportFor(ctx context.Context, codePath, code, test string, mutants []adequacy.Mutant, testCmd string, cmdFor adequacy.CommandFor) (adequacy.Report, error) {
	scoreBase, cmd := s.scoreWorkspace(codePath, test, testCmd)

	opts := append(s.gatedScoreOpts(codePath, scoreBase), adequacy.WithCommandFor(cmdFor))
	rep, err := adequacy.Score(ctx, s.Jail, scoreBase, codePath, code, mutants, cmd, opts...)
	if err != nil {
		return adequacy.Report{}, fmt.Errorf("advpool: score report: %w", err)
	}
	return rep, nil
}

// ScoreAuthoredReport scores a POOL-authored test (the test-writer's output)
// against mutants — the AuthoredScorer extension tickPoolAdequacy prefers
// over ScoreReport. Identical to ScoreReport in single-file mode (BaseFiles
// nil): scoreWorkspace already overlays `test` at the synthetic path there.
//
// In repo-aware mode (BaseFiles set) it explicitly overlays `test` at
// advPoolTestPath(codePath) — the same path JailValidator.CompileTest already
// overlays it at (see CompileTest above) — instead of silently discarding it
// the way scoreWorkspace does. scoreWorkspace's drop is CORRECT for the DEV
// test (already on disk; overlaying would shadow the real suite — see its own
// doc) but WRONG for an AUTHORED test: it is a brand-new file the repo does
// not already contain, so there is nothing to shadow. Before this method
// existed, tickPoolAdequacy called Score/ScoreReport directly, and in
// repo-aware mode the authored test's content never reached any workspace the
// jail ran — the pool silently re-scored the DEV suite against its own
// already-known survivors, so they "survived" again and ProvenMissed computed
// to 0 for EVERY repo-aware run, unconditionally. The asymmetry was easy to
// miss because CompileTest DOES overlay (so the compile gate passed and
// TestWriterFailed stayed false) while SCORING silently used a workspace that
// never contained the test at all.
// RuleAuthoredAlone is the per-mutant rule the AUTHORED pass records: the
// survivor was run against the authored test and nothing else.
const RuleAuthoredAlone = "authored-alone"

// AuthoredAlone reports whether this run's authored pass proves survivors
// with the authored test alone — true exactly when the run carries a
// selection the engine can build commands from (selectionRow) AND the
// engine builds the authored-alone command (selectionDisclosure). It used
// to stop at the first: a unit row can refuse the authored unit (it would
// also run a listed unit nobody named, or no unit holds the file), and the
// pass then ran something else while the verdict still said "alone". It is
// spec-derived so the verdict can say it without asking the scorer.
func AuthoredAlone(rs RunSpec) bool {
	_, _, alone := selectionDisclosure(rs)
	return alone
}

func (s JailScorer) ScoreAuthoredReport(ctx context.Context, codePath, code, test string, mutants []adequacy.Mutant, testCmd string) (adequacy.Report, error) {
	return s.scoreAuthoredReport(ctx, codePath, code, test, mutants, testCmd, nil)
}

// ScoreAuthoredDeselected is the authored pass of a SALVAGE: the same pass
// ScoreAuthoredReport runs from the run's base command testCmd, with the
// authored examples that failed on the unmutated code (ids) excluded from
// every command it runs by the runner row's own DeselectCmd.
//
// It exists because salvage used to hand ScoreAuthoredReport the WHOLE
// excluding command (deselectedCmd) as if it were the base. A unit row
// refuses to narrow argv that carries a name filter (rspec's -E), so the
// pass fell back to the whole suite while the verdict, which judges the
// run's base, recorded "proven by the authored test alone" (hashie,
// 2026-11-10: three files in one run, four in another). Building from the
// base and excluding afterwards keeps the salvaged pass the pass the verdict
// describes: alone where the unsalvaged pass is alone, beside the selection
// where that one is, and the whole command (deselectedCmd) only where the
// unsalvaged pass is the whole command too. Where the row cannot exclude
// from the narrowed command it is an error, and the salvage records nothing,
// rather than a wider run under a narrower claim.
func (s JailScorer) ScoreAuthoredDeselected(ctx context.Context, codePath, code, test string, mutants []adequacy.Mutant, testCmd, deselectedCmd string, ids []string) (adequacy.Report, error) {
	if len(ids) == 0 {
		return adequacy.Report{}, errors.New("advpool: a salvaged authored pass needs the failing examples it excludes")
	}
	return s.scoreAuthoredReport(ctx, codePath, code, test, mutants, testCmd, &exclusion{ids: ids, whole: adequacy.ShellSplit(deselectedCmd)})
}

// exclusion is a salvage's failing authored examples, and the whole command
// with them excluded for a pass that runs the whole command.
type exclusion struct {
	ids   []string
	whole []string
}

// apply excludes x's examples from argv, a command this pass built from the
// run's base through the selection row (built) or the base itself (!built,
// where the whole excluding command is already known). nil x is no salvage.
func (s JailScorer) exclude(argv []string, built bool, x *exclusion) ([]string, error) {
	if x == nil {
		return argv, nil
	}
	if !built {
		return x.whole, nil
	}
	r, ok := s.selectionRow()
	if !ok || r.DeselectCmd == nil {
		return nil, fmt.Errorf("advpool: the %s runner cannot exclude the failing examples from %v", r.ID, argv)
	}
	out, ok := r.DeselectCmd(argv, x.ids)
	if !ok {
		return nil, fmt.Errorf("advpool: the %s runner cannot exclude the failing examples from %v, so the salvage would run a wider command than the verdict describes", r.ID, argv)
	}
	return out, nil
}

// errAuthoredUnnameable marks an authored pass that was not run because the
// authored test cannot be run apart from the file's own tests: an inline
// block whose tests have no exact id (inlineAlone). It is a fact about that
// one test, not about the run: the driver records the seat (or the batched
// pass) as unmeasured — compiled, never graded — and the file's other seats
// go on. Returned as an error rather than a Report because no field of a
// Report could say it without claiming a run that never happened.
var errAuthoredUnnameable = errors.New("advpool: the authored test cannot be run apart from the file's own tests, so it was not graded")

func (s JailScorer) scoreAuthoredReport(ctx context.Context, codePath, code, test string, mutants []adequacy.Mutant, testCmd string, x *exclusion) (adequacy.Report, error) {
	scoreBase, base := s.scoreWorkspace(codePath, test, testCmd)
	cmd, built := s.authoredCmdBuilt(codePath, base)
	cmd, err := s.exclude(cmd, built, x)
	if err != nil {
		return adequacy.Report{}, err
	}
	opts := s.baseScoreOpts()
	if s.BaseFiles != nil {
		ov := s.authoredWorkspace(codePath, test)
		scoreBase = ov.Base
		if s.Landing.Inline(codePath) {
			// The block rides every run of the Score — baseline, canary,
			// each survivor, its confirmation — appended to the code each
			// one writes (see AuthoredLanding.authored).
			opts = append(opts, adequacy.WithInlineTest(test))
		}
	}

	// The mutants here are SURVIVORS of the dev pass: no selected dev test
	// killed them, so re-running those tests cannot kill them either — the
	// only test that can is the authored one. Under a selection the WHOLE
	// pass therefore runs the authored test ALONE — the compliance baseline,
	// the canary, the positive control and each survivor. Every one of them
	// is a question about that test (does it pass on the unmutated code,
	// does it react to broken source, does it kill), and none of them is
	// answered any better by the file's dev tests riding along. They used
	// to ride along on the first three: per seat, three full runs of the
	// file's selection — 146 to 336 tests on psf/requests' hub files — so a
	// file with thirty survivors spent twenty-five minutes proving and timed
	// out with half of them never attempted, while the report said "proven
	// by the authored test alone". Alone is also the stronger canary: with
	// the dev tests in the command, any dev test reacting to broken source
	// satisfied it for free, whether or not the authored test ever read the
	// file. It is also more honest on the kill: a dev test that flaked
	// during this pass used to count as the authored test proving a gap.
	if r, ok := s.selectionRow(); ok {
		path := authoredTestPath(s.Landing, codePath, s.DevTestPath, s.BaseFiles)
		alone, aerr := testmap.AuthoredTestCmd(s.SelectionMap, golang.Selection{Base: s.Selection.Base}, r, base, s.RepoDir, path)
		if aerr == nil && s.Landing.Inline(codePath) {
			// The unit holding an inline block also holds the file's own
			// tests: alone only once narrowed to the block's (inlineAlone).
			// The verdict asks the same question with the canary alone
			// (selectionDisclosure); a block whose own tests then cannot be
			// named is an error, never a wider run under the narrower claim.
			// A salvage's failing examples are left out of the narrowed id
			// list (inlineAlone's drop), never deselected afterwards.
			if _, aerr = inlineAlone(s.Landing, r, s.RepoDir, codePath, code, alone, nil); aerr == nil {
				if s.KillerCmd != nil {
					// The narrowed command already names its tests, so
					// the row's KillerCmd refuses it and every kill would
					// be confirmed by repeating the run; the killing test
					// is selected alone from the unit instead.
					opts = append(opts, adequacy.WithKillConfirmer(inlineKiller(r, alone)))
				}
				var drop []string
				if x != nil {
					drop = x.ids
				}
				if alone, err = inlineAlone(s.Landing, r, s.RepoDir, codePath, code, alone, drop, test); err != nil {
					// The unit can be narrowed, but not to THIS block's
					// tests (a case-generating test, no test listed, every
					// test failing on a salvage): nothing is run, and the
					// seat is unmeasured, never a Tick error that ends the
					// file's other seats (errAuthoredUnnameable).
					return adequacy.Report{}, fmt.Errorf("%w: %w", errAuthoredUnnameable, err)
				}
				x = nil
			}
		}
		if aerr == nil {
			if alone, err = s.exclude(alone, true, x); err != nil {
				return adequacy.Report{}, err
			}
			cmd = alone
			opts = append(opts, adequacy.WithCommandFor(func(adequacy.Mutant) adequacy.MutantCommand {
				return adequacy.MutantCommand{Cmd: alone, Tests: 1, Rule: RuleAuthoredAlone}
			}))
		} else {
			// Disclosed on the verdict, not only here: selectionDisclosure
			// asks the engine the same question, so AuthoredAlone is false
			// and, when cmd is the whole command, AuthoredFallback says why.
			log.Printf("advpool: %s: no command runs the authored test %s alone with the %s runner (%v); the authored pass runs %v", codePath, path, r.ID, aerr, cmd)
		}
	}
	rep, err := adequacy.Score(ctx, s.Jail, scoreBase, codePath, code, mutants, cmd, opts...)
	if err != nil {
		return adequacy.Report{}, fmt.Errorf("advpool: score authored report: %w", err)
	}

	// POSITIVE CONTROL (repo-aware mode only — single-file mode has no
	// project discovery config to be excluded by; see
	// verifyAuthoredTestReaches' own doc). CompliantPass and CanaryKilled
	// above are checks on the WHOLE test command, which a dev suite that
	// already transitively imports codePath satisfies on its own — they say
	// nothing about whether cmd ever actually reached the authored test's
	// own file. Only worth running once mutants were actually scored
	// (rep.Total > 0); a CompliantPass==false or Total==0 run is already
	// unsound via the existing checks below, with no need to spend another
	// jail run proving it twice.
	if s.BaseFiles != nil && rep.Total > 0 {
		reaches, verr := s.authoredTestRan(ctx, codePath, code, test, cmd, len(rep.Killed) > 0)
		if verr != nil {
			return adequacy.Report{}, fmt.Errorf("advpool: positive-control authored test: %w", verr)
		}
		if !reaches {
			// A DIAGNOSIS, not a score: the run never actually reached the
			// authored test, so nothing rep observed about the survivors
			// means anything. Route it through the SAME CanaryKilled==false
			// path tickPoolAdequacy already treats as PoolTestUnsound —
			// no new state needed, this is exactly what "the suite never
			// read the file" already means, just proven against the
			// authored test's own path instead of codePath.
			rep.CanaryKilled = false
			// ...and say WHICH of the two things went wrong. Routing this into
			// CanaryKilled alone was correct about the mechanism and lossy
			// about the diagnosis: the operator was told the authored test
			// "did not pass on the unmutated code (or never reads the file)"
			// and left to guess. It is nearly always the command, and the fix
			// is one word wider — but only if we say so.
			rep.AuthoredTestUnreached = true
		}
	}
	return rep, nil
}

// CompliantFailure runs the authored test against the UNMUTATED code and
// returns the runner's own combined output — the detail that turns a
// clean-code-failure retry into a corrective one, exactly as CompileError's
// output does for a build failure. It is CompliantRun's whole captured
// output; the caller that shows it to the writer clips it
// (writerFailureDetail).
//
// A backend that can surface output does, and one that cannot degrades to ""
// rather than failing the run. Costs one extra run, and only on the failure
// path — the scoring run that produced CompliantPass=false has already
// returned by the time this is called, and Report carries no output to reuse.
func (s JailScorer) CompliantFailure(ctx context.Context, codePath, code, test, testCmd string) string {
	_, out, err := s.CompliantRun(ctx, codePath, code, test, testCmd)
	if err != nil {
		return ""
	}
	return out
}

// CompliantRun runs test against the UNMUTATED code with the authored command
// and reports whether it passed, with the runner's output. It is
// CompliantFailure's run, answering the yes/no too: the together check
// (checkAuthoredTogether) needs the verdict, the retry needs only the output.
// A jail that cannot surface output is an error here, so a caller records
// "not checked" rather than a pass.
//
// WHICH PART OF THE OUTPUT. BOTH ENDS, from one run: the first 16 KiB and
// the last 64 KiB with an elision line between them, and all of it when it
// fits (adequacy.EndsJail's RunTestEnds), on every jail that offers that
// run: the bwrap jail, the workspace runner and the workspace pool. This
// output has three readers:
//
//   - salvage (salvageByDeselect) reads the failing tests' names from it, and
//     a runner names those LAST: pytest's summary lines and the report hook's
//     marker block, rspec's "Failed examples". It is given the whole captured
//     string;
//   - the test writer is shown it when a test fails on clean code
//     (writerFailureDetail). What the writer needs can be at either end: an
//     assertion failure is reported after the tests have run, but a Go test
//     that hangs under `go test -timeout` prints `panic: test timed out` and
//     the running test's name FIRST and then every goroutine's stack (264,781
//     bytes in the run that showed this: the last 64 KiB named no test). So
//     the writer is shown the first 16 KiB and the last 16 KiB, which bounds
//     a retry prompt at 32 KiB on every substrate;
//   - the together check keeps the last 2000 bytes for the record
//     (authored_together_output), as it always did.
//
// Until 2026-11-18 this door ran RunTestVerbose, which in the bwrap jail
// keeps the FIRST 16 KiB of a run and on the workspace substrate keeps all
// of it. In the jail, a run noisier than that lost the failing tests' names
// and nothing was salvaged; on the workspace substrate nothing bounded what
// went into the writer's prompt. (For a few commits on the branch that made
// this change the door kept the last 64 KiB alone, on the claim that the
// failing assertion "too is at the end". The Go hang above is the run that
// showed that claim false.)
//
// A jail that offers no such run (only RunTestVerbose) is run as it always
// was and hands back whatever that run keeps. The door that names a killing
// test (adequacy.Score, through DetailedJail) is unchanged: it keeps the
// tail alone. What remains: a runner's record of its failures that is
// itself larger than the kept tail loses its beginning, or is split by the
// elision, and the readers then treat it as incomplete.
func (s JailScorer) CompliantRun(ctx context.Context, codePath, code, test, testCmd string) (bool, string, error) {
	ej, ends := s.Jail.(adequacy.EndsJail)
	vj, verbose := s.Jail.(verboseJail)
	if !ends && !verbose {
		return false, "", errors.New("this jail cannot report a run's output")
	}
	ws, base := s.scoreWorkspace(codePath, test, testCmd)
	// The AUTHORED command, as ScoreAuthoredReport builds it three hundred
	// lines up — not the scoring command. This took the scoring one, so under
	// a selection the feedback described a different run from the one the
	// authored pass performs, and a writer reading "why does your test fail"
	// could be shown the wrong tests' output entirely.
	//
	// Tiered honestly: an antigravity seat declared this REPRODUCED and codex
	// REFUTED the reproduction — with `pytest tests/`, directory discovery
	// collects the authored file either way, so that script demonstrated
	// nothing. The asymmetry is still real for a runner that does not
	// auto-discover, and this is feedback text rather than a measured number,
	// which is why it is a one-line fix and not an incident. (2026-09-08.)
	cmd := s.authoredCmd(codePath, base)
	ov := adequacy.Overlay{Base: ws, CodePath: codePath}
	if s.BaseFiles != nil {
		ov = s.authoredWorkspace(codePath, test)
	}
	// The UNMUTATED code: this asks "why does your test fail on software that
	// is correct", which is the only question worth feeding back. For an
	// inline landing the test rides it (ov.Compose).
	ws = ov.With(code)
	if ends {
		return ej.RunTestEnds(ctx, ws, rewriteCmd(s.CommandRewrite, cmd))
	}
	return vj.RunTestVerbose(ctx, ws, rewriteCmd(s.CommandRewrite, cmd))
}

// authoredWorkspace builds the repo-aware scoring workspace with `content`
// placed where the landing puts the authored test — the SAME overlay
// ScoreAuthoredReport itself needs and the positive control below needs
// too, just with the canary in place of the real test. Where it goes
// depends on the landing (AuthoredLanding.authored): a file of its own is a
// new file at a path no file of the workspace holds (authoredTestPath
// renames past one), so nothing is shadowed; an Into landing appends it to
// the existing test file it names, which that file's own tests still sit
// in; and an inline landing appends it as a block to the code each run
// writes, so it is not a file of the workspace at all. Extracted so every
// call site builds the identical workspace shape, and returned as the
// Overlay the run's code goes through for the inline case.
func (s JailScorer) authoredWorkspace(codePath, content string) adequacy.Overlay {
	return s.Landing.authored(s.BaseFiles, codePath, authoredTestPath(s.Landing, codePath, s.DevTestPath, s.BaseFiles), content)
}

// authoredTestRan is the positive control of a scored authored pass: did cmd
// run the authored test?
//
// When the pass killed something the test evidently ran, and invalid source at
// its path (verifyAuthoredTestReaches) is control enough. When it killed
// NOTHING there are two explanations, and invalid source cannot tell them
// apart: the test ran and missed, or cmd's filter (`go test -run Unit`,
// `pytest -m unit`) left it out, in which case the broken file still fails the
// build or the collection and reads as "reached" while the writer is blamed
// for a test nobody ran (CR-20261214-14). So the control there is the authored
// test ITSELF, made to fail when it runs (lang.BreakTests), its names and
// markers its own: a run that passes over it never ran it. That run replaces
// the invalid-source one, since a command that never reads the file passes
// over both, so it costs nothing extra.
//
// A test whose language cannot break it soundly (one meant to fail, a file
// whose tests cannot be listed) keeps the invalid-source control, and the log
// says a filter was not ruled out. An inline landing keeps its own control,
// which already plants a test that runs.
func (s JailScorer) authoredTestRan(ctx context.Context, codePath, code, test string, cmd []string, killed bool) (bool, error) {
	if killed || s.Landing.Inline(codePath) {
		return s.verifyAuthoredTestReaches(ctx, codePath, code, cmd)
	}
	path := authoredTestPath(s.Landing, codePath, s.DevTestPath, s.BaseFiles)
	broken, ok := "", false
	if p, known := golang.Detect(codePath); known {
		broken, ok = golang.BreakTests(p, path, test)
	}
	if !ok {
		log.Printf("advpool: %s: the authored test %s killed nothing, and corral cannot make it fail on purpose; checking only that the command reads the file, so a filter in the command that skips the test is not ruled out", codePath, path)
		return s.verifyAuthoredTestReaches(ctx, codePath, code, cmd)
	}
	r, err := s.plantedReach(ctx, codePath, broken, cmd, "the run passed with the authored test made to fail")
	return r.Outcome == ReachReached, err
}

// verifyAuthoredTestReaches is corral's POSITIVE CONTROL for a pool-authored
// test scored in repo-aware mode: the same idea as adequacy.CanaryCode
// (deliberately invalid source that any check genuinely reading a file MUST
// fail on), applied to the AUTHORED TEST'S OWN FILE instead of the code
// under audit. ScoreAuthoredReport's ordinary CompliantPass/CanaryKilled
// checks run the WHOLE project test command and ask "did SOMETHING fail" —
// satisfied for free whenever the dev suite already imports codePath
// (extremely common), regardless of whether the authored test ever ran at
// all. This asks a narrower, unmasked question: does the project's own
// unmodified test command even NOTICE the file at the authored test's own
// path?
//
// It overlays adequacy.CanaryCode — invalid source in every language corral
// supports — at exactly the path ScoreAuthoredReport itself writes the
// authored test to (advPoolTestPath(codePath)), leaves codePath at its real,
// compiling content, and runs cmd unmodified (the SAME command the real
// scoring run used, never a scoped/explicit-path variant — the point is to
// prove what the ACTUAL scoring invocation does, not what a more targeted
// one could do). Two outcomes:
//
//   - The run FAILS (or times out — a hang IS a reaction, same convention
//     adequacy.Score's own canary uses): the command genuinely parses/
//     imports the file at that path, so it plausibly saw the real authored
//     test too. reaches=true.
//   - The run PASSES: nothing at that path affected the outcome — either
//     the project's own discovery config never looks there (pallets/flask's
//     `testpaths = ["tests"]` excluding src/flask/, the shape this fix
//     exists for) or something else masks it. Either way the authored
//     test's own verdict from the real scoring run is worthless.
//     reaches=false.
//
// For an INLINE landing the authored test's own file is codePath, and invalid
// source there would ask only what adequacy.Score's own canary already asked
// (does the command compile this file?): a command that compiles it but
// whose filter never runs the appended block would pass as "reached", and
// AuthoredTestUnreached could never fire. So the control is instead the
// language's always-failing test (lang.ReachCanaryBlock: the TestLander's
// ReachCanaryTest, landed where the authored block lands), appended to code
// through the same Compose (AuthoredLanding.authored), and the run's own
// failure reader must NAME that canary failing for the block to count as
// reached (inlineCanaryReach). A failure is not enough: a build error (a
// crate under `#![deny(warnings)]` once rejected the canary block's unused
// glob, measured on cargo 1.90.0), another test's failure or a timeout says
// nothing about whether the block's tests ran, and each is unreached, which
// can only lower a proven count. A run that passes never ran the block:
// unreached. code is read only then; a landing with a file of its own
// leaves codePath as the workspace already has it, as it always did.
func (s JailScorer) verifyAuthoredTestReaches(ctx context.Context, codePath, code string, cmd []string) (bool, error) {
	r, err := s.AuthoredTestReach(ctx, codePath, code, cmd)
	return r.Outcome == ReachReached, err
}

// ReachOutcome is what the positive control saw (AuthoredTestReach). Only
// ReachReached counts the authored test reached; every other outcome is
// unreached for the score, and they are told apart because a caller acting
// on one before the run (the pre-flight) must say a different thing for
// each: only a run that PASSED shows the command does not run the test.
type ReachOutcome string

const (
	// ReachReached: the run failed on the control (for an inline landing,
	// the runner named the reach canary failing; otherwise any failure or
	// a timeout on the planted invalid source).
	ReachReached ReachOutcome = "reached"
	// ReachRunPassed: the run passed, so the control never ran.
	ReachRunPassed ReachOutcome = "run-passed"
	// ReachRunnerUnreadable: an inline landing under a command whose
	// runner names no failing test corral can read (`make test`, `sh -c
	// …`), so the canary cannot be seen failing; nothing is run.
	ReachRunnerUnreadable ReachOutcome = "runner-unreadable"
	// ReachTimedOut: an inline landing's control run timed out, which does
	// not show the canary ran.
	ReachTimedOut ReachOutcome = "timed-out"
	// ReachFailedWithoutCanary: an inline landing's control run failed
	// without naming the canary (a build error, another test's failure),
	// or no test could be named in the canary's block.
	ReachFailedWithoutCanary ReachOutcome = "failed-without-canary"
)

// Reach is the positive control's outcome and, for every outcome but
// ReachReached, what it saw: the line a failed run's output says why, the
// command that cannot be read.
type Reach struct {
	Outcome ReachOutcome
	Detail  string
}

// AuthoredTestReach runs the positive control (verifyAuthoredTestReaches'
// doc) and says what it saw.
func (s JailScorer) AuthoredTestReach(ctx context.Context, codePath, code string, cmd []string) (Reach, error) {
	if s.Landing.Inline(codePath) {
		return s.inlineCanaryReach(ctx, codePath, code, cmd)
	}
	return s.plantedReach(ctx, codePath, adequacy.CanaryCode, cmd, "the run passed with invalid source at the authored test's path")
}

// plantedReach runs cmd with content at the authored test's own path: a run
// that fails or hangs reacted to it, and one that passes did not (passedDetail
// is what the Reach then says).
func (s JailScorer) plantedReach(ctx context.Context, codePath, content string, cmd []string, passedDetail string) (Reach, error) {
	ws := s.authoredWorkspace(codePath, content).Base
	passed, err := s.Jail.RunTest(ctx, ws, rewriteCmd(s.CommandRewrite, cmd))
	if err != nil {
		if errors.Is(err, adequacy.ErrTestTimeout) {
			return Reach{Outcome: ReachReached}, nil // hung on what was planted -> it reacted
		}
		return Reach{}, err
	}
	if passed {
		return Reach{Outcome: ReachRunPassed, Detail: passedDetail}, nil
	}
	return Reach{Outcome: ReachReached}, nil
}

// inlineCanaryReach is the inline positive control: code with the reach
// canary block appended, run under cmd on a jail that returns the run's
// output (adequacy.DetailedJail, the tail the scorer names a killing test
// from), and reached only when the run failed AND cmd's runner, reading
// that output (lang.DeselectorFor's failure list), names the canary's test
// among the failures. The canary is matched by its path within the source
// (`corral_tests::corral_reach_canary`, from the plugin's own reading of
// the block): equal to a failing id, or its last segments, since the id
// carries the module path of the file (and nextest's the binary before it).
// Every other outcome is unreached, its own ReachOutcome, and the log says
// why. A jail that cannot return output is an error: this control has
// nothing to read.
func (s JailScorer) inlineCanaryReach(ctx context.Context, codePath, code string, cmd []string) (Reach, error) {
	dj, ok := s.Jail.(adequacy.DetailedJail)
	if !ok {
		return Reach{}, fmt.Errorf("advpool: the positive control for the test landed in %s reads which tests failed from the run's output, and this jail cannot return it", codePath)
	}
	block, err := golang.ReachCanaryBlock(s.Landing.Landing, code)
	if err != nil {
		return Reach{}, err
	}
	p, err := pluginFor(codePath)
	if err != nil {
		return Reach{}, err
	}
	canary := p.TestNamesInSource(codePath, block)
	unreached := func(o ReachOutcome, why string) (Reach, error) {
		log.Printf("advpool: %s: positive control: the authored block counts as unreached: %s", codePath, why)
		return Reach{Outcome: o, Detail: why}, nil
	}
	if len(canary) == 0 {
		return unreached(ReachFailedWithoutCanary, "no test can be named in the reach canary's block")
	}
	failed, ok := golang.DeselectorFor(p, golang.Cmd(cmd))
	if !ok {
		return unreached(ReachRunnerUnreadable, fmt.Sprintf("the runner of %v names no failing test, so the reach canary cannot be seen failing", cmd))
	}
	passed, out, err := dj.RunTestDetailed(ctx, s.authoredWorkspace(codePath, block).With(code), rewriteCmd(s.CommandRewrite, cmd))
	if err != nil {
		if errors.Is(err, adequacy.ErrTestTimeout) {
			return unreached(ReachTimedOut, "the run timed out, which does not show the reach canary ran")
		}
		return Reach{}, err
	}
	if passed {
		return unreached(ReachRunPassed, "the run passed, so the reach canary never ran")
	}
	for _, id := range failed(string(out)) {
		if i := strings.LastIndexByte(id, ' '); i >= 0 {
			id = id[i+1:] // nextest's `<binary> <path>`
		}
		for _, c := range canary {
			if id == c || strings.HasSuffix(id, "::"+c) {
				return Reach{Outcome: ReachReached}, nil
			}
		}
	}
	return unreached(ReachFailedWithoutCanary, "the run failed without the reach canary failing: "+failureReason(string(out)))
}

// failureReason is the line of a failed run's output that says why: the
// first that starts with "error" (cargo's build failure, after its
// Compiling lines), else the first meaningful line (firstLine); "(no
// output)" when there is none.
func failureReason(out string) string {
	for l := range strings.Lines(out) {
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "error") {
			return t
		}
	}
	if l := firstLine(out); l != "" {
		return l
	}
	return "(no output)"
}

// AuthoredTestPathFor is the path the pool-authored test is written to, for
// an error message that can name the file rather than describe it.
func AuthoredTestPathFor(l AuthoredLanding, codePath, devTestPath string) string {
	return authoredTestPath(l, codePath, devTestPath, nil)
}

// AuthoredTestWouldBeCollected reports whether the project's own test command
// would RUN a test written to the authored path — the exported form of the
// positive control, so a caller can ask BEFORE spending a run rather than
// learning it from an unsound verdict afterwards.
//
// The check existed already; only its timing was wrong. It ran after the
// test-writer had authored a killing test, which meant an operator whose
// command names a single FILE paid for a full audit, received
// proven_missed: 0, and was then told to widen the command and run again. Two
// runs and a contradictory-looking pair of verdicts to discover something one
// jail execution and no model calls can settle up front.
//
// authoredTestPath deliberately lands the file in the DEV TEST's directory on
// the reasoning that the directory is "collected by construction". That holds
// for a command naming a directory or a discovery-based runner, and fails for
// a command naming one file — `node tests/x.test.js`, `pytest tests/x_test.py`
// — which is an ordinary way to invoke a suite, not an exotic one.
//
// Returns (true, nil) when the authored test would be collected. Costs one
// jail run and nothing else. code is the unmutated source, which an inline
// landing's reach canary is appended to (see verifyAuthoredTestReaches).
func (s JailScorer) AuthoredTestWouldBeCollected(ctx context.Context, codePath, code string, cmd []string) (bool, error) {
	if s.BaseFiles == nil {
		// Single-file mode overlays the test at the plugin's own synthetic
		// path and supplies the command, so collection is not in question.
		return true, nil
	}
	return s.verifyAuthoredTestReaches(ctx, codePath, code, cmd)
}

// selectionRow is the runner row the engine builds this scorer's authored
// commands with, or false when the run has no Selection to build from — in
// which case the authored pass runs the resolved command untouched, exactly
// as before selection existed.
func (s JailScorer) selectionRow() (golang.Runner, bool) {
	return selectionRow(s.Lang, s.Selection, s.SelectionMap)
}

// DevCommand is the DEV pass's command for a run: the string a caller that
// means "grade the dev suite as this run grades it" hands to a Scorer.
//
// It is a CALLER-side helper, not a scorer-internal rewrite, and that is the
// fix it embodies. As a rewrite inside ScoreReport it did two wrong things at
// once: it narrowed a command the caller had chosen deliberately (the
// matrix's own per-test selector — see driver_matrix.go), and it did nothing
// at all for Score, so the shadow pass graded the WHOLE suite against the
// same mutants the primary graded against the selection. Two passes that are
// meant to be a controlled comparison were answering different questions.
//
// Every caller that means "the run's command" calls this; a caller that
// issues its own command (the matrix, the critic's auto-refute) passes that
// command through untouched.
// The run's own TestCmd string is returned VERBATIM when nothing narrowed,
// not re-rendered: ShellJoin quotes every element, so round-tripping an
// unchanged command would rewrite `pytest tests/` as `'pytest' 'tests/'` on
// every pre-selection path. Equivalent to a shell, but not byte-identical,
// and this string is carried, logged and compared.
func DevCommand(rs RunSpec) string {
	base := adequacy.ShellSplit(rs.TestCmd)
	narrowed := DevCommandArgv(rs.Selection, rs.SelectionMap, rs.Lang, base, rs.RepoDir, rs.DevTestPath)
	if slices.Equal(narrowed, base) {
		return rs.TestCmd
	}
	return adequacy.ShellJoin(narrowed)
}

// DevCommandArgv is DevCommand's argv form, and the SINGLE definition of what
// the dev pass runs. cmd/corral's executor resolves its own baseline command
// for the same job (see localExecutor.testCmd) and the two must be identical
// — a narrowed scoring run graded against an unnarrowed baseline compares
// different things and silently corrupts every kill rate — so both go through
// here rather than each re-deriving it.
//
// The selection's own narrowed command when it selected tests. Nothing is
// appended: the dev suite already lives in the checkout. When the selection
// is EMPTY (uncovered) the paired dev test file runs ALONE — the evidence
// says it never reaches the code, so every mutant survives BY MEASUREMENT at
// the cost of one small file, and the verdict is marked Uncovered rather than
// printing that 0.00.
//
// A zero Selection (or a language with no selector) returns base unchanged,
// byte-identical to every pre-selection path.
//
// m is the map sel was made from and repoRoot the checkout it was made for:
// the uncovered case builds its command through the selection engine
// (testmap.WithAuthoredTest), which reads the runner row and the grain from
// the map and, at unit grain, the dev test's unit from repoRoot.
func DevCommandArgv(sel golang.Selection, m testmap.Map, langName string, base []string, repoRoot, devTestPath string) []string {
	r, ok := selectionRow(langName, sel, m)
	if !ok {
		return base
	}
	if len(sel.Tests) > 0 {
		return append([]string{}, sel.Cmd...)
	}
	if devTestPath == "" {
		// Uncovered, but there is no paired test file to run alone. A repo
		// candidate always has one (pairing is what made it a candidate), so
		// this is the defensive branch: appending "" would hand pytest an
		// empty positional argument, and falling through to a bare stripped
		// base would collect the ENTIRE suite while the record said
		// "uncovered". Return the base the caller already had — the same
		// whole-suite command every pre-selection path ran — and let the
		// Selection's own Fallback/Uncovered fields say what happened.
		return base
	}
	cmd, ok := testmap.WithAuthoredTest(m, sel, r, base, repoRoot, devTestPath)
	if !ok {
		// No command runs the paired test alone. Running base instead grades
		// against the whole suite, which the Selection's Uncovered finding
		// does not describe — so it is said on the verdict's Fallback
		// (selectionDisclosure asks the engine the same question), and
		// logged here, where it happens.
		log.Printf("advpool: no command runs the paired test %s alone with the %s runner; the uncovered file's dev pass runs %v", devTestPath, r.ID, base)
		return base
	}
	return cmd
}

// DevCommandFor is DevCommand at the MUTANT grain: the closure the dev (and
// shadow) pass hands a scorer so each mutant is graded by the tests that
// actually reach the lines it changed, rather than by the whole file
// selection every mutant shares.
//
// It returns nil — meaning "exactly today's behaviour" — whenever there is
// nothing honest to narrow BY: no per-test line evidence (a v1-shaped
// Selection recorded before evidence carried line ranges), no selected tests
// (an uncovered file: the file selection is already empty, and narrowing an
// empty set is not a measurement), or no runner row to build with. A nil
// CommandFor is the one value adequacy.WithCommandFor treats as "grade every
// mutant with the shared command", so the fallback is byte-for-byte the
// pre-per-mutant path rather than a second, subtly different one.
func DevCommandFor(rs RunSpec) adequacy.CommandFor {
	sel := rs.Selection
	// Evidence that cannot narrow the tests that will actually run is no
	// evidence: a whole-suite run, a v1-shaped Selection, an uncovered file,
	// or one whose node ids were collapsed to containing files. Each of them
	// must grade with the file's one shared command — today's behaviour,
	// byte for byte — rather than per mutant against a lookup that misses.
	if !sel.NarrowableByLine() {
		return nil
	}
	r, ok := selectionRow(rs.Lang, sel, rs.SelectionMap)
	if !ok {
		return nil
	}
	return func(m adequacy.Mutant) adequacy.MutantCommand {
		cmd, tests, rule := testmap.ForSpan(sel, r, m.Span)
		return adequacy.MutantCommand{Cmd: cmd, Tests: len(tests), Rule: rule}
	}
}

// selectionRow is the runner row that built sel from m, which the engine
// builds every further command from (the authored pass, the uncovered dev
// pass, each mutant's span), or false when there is nothing to build from:
// no Method (the zero Selection — the whole suite), or a map naming no row
// of the run's language. The row is the map's own (Map.Runner, recorded
// where the evidence was read), not one re-detected from the command here:
// a Selection is narrowed by one row, and a second detection could only
// ever disagree with it.
//
// It once also required the plugin to produce per-test evidence
// (lang.TestEvidence), which only Python does: every other language's
// selection, made from the unit pass's map, was then silently run
// whole-suite. The map is what says a selection can be built; the plugin's
// own evidence form is the map builder's business.
func selectionRow(langName string, sel golang.Selection, m testmap.Map) (golang.Runner, bool) {
	r, err := selectionRowErr(langName, sel, m)
	if err != nil {
		if sel.Method != "" {
			log.Printf("advpool: %v; its commands are not narrowed", err)
		}
		return golang.Runner{}, false
	}
	return r, true
}

// selectionRowErr is selectionRow with the reason it found no row, for the
// verdict to disclose (selectionDisclosure). A map naming no row is refused
// by name: no row is re-detected or assumed in its place.
func selectionRowErr(langName string, sel golang.Selection, m testmap.Map) (golang.Runner, error) {
	if sel.Method == "" {
		return golang.Runner{}, fmt.Errorf("advpool: the selection has no method: nothing was narrowed")
	}
	p, ok := golang.ByName(langName)
	if !ok {
		return golang.Runner{}, fmt.Errorf("advpool: %s selection is for a language corral does not know", langName)
	}
	if m.Runner == "" {
		return golang.Runner{}, fmt.Errorf("advpool: the %s selection's map names no runner row, so no command can be built from it", langName)
	}
	r, err := golang.RunnerByID(p, m.Runner)
	if err != nil {
		return golang.Runner{}, fmt.Errorf("advpool: %s selection carries no usable runner row (%v)", langName, err)
	}
	return r, nil
}

// selectionDisclosure is what the engine would NOT build for this run, said
// on the verdict where the measurement is recorded: every one of these
// refusals makes a pass run the run's whole command instead of the command
// its Selection describes, which is a different measurement.
//
//   - dev: why the DEV pass runs the whole command although the Selection
//     has a Method — its map names no usable row, or the file is uncovered
//     and its paired test's command cannot be built (DevCommandArgv's two
//     fallbacks). "" when the dev pass runs what the Selection says.
//   - authored: why the AUTHORED pass runs the whole command — neither the
//     authored test alone nor the selection plus it could be built
//     (JailScorer.ScoreAuthoredReport tries them in that order).
//   - alone: the authored pass runs the authored test ALONE, the stronger
//     claim the verdict's AuthoredAlone makes.
//
// The authored test's path is the one the scorer resolved and the RunSpec
// carries (AuthoredTestPath): the scorer renames a path that collides with
// a file in its workspace, and a renamed file can be another unit. It used
// to be recomputed here without the workspace, which could judge a file the
// pass never ran. The verdict stays spec-derived, as AuthoredAlone always
// was, so a cached and a fresh verdict say the same.
// The commands are built from the run's TestCmd, the base every pass starts
// from.
func selectionDisclosure(rs RunSpec) (dev, authored string, alone bool) {
	sel := rs.Selection
	if sel.Method == "" {
		return "", "", false
	}
	r, err := selectionRowErr(rs.Lang, sel, rs.SelectionMap)
	if err != nil {
		return err.Error(), err.Error(), false
	}
	base := adequacy.ShellSplit(rs.TestCmd)
	if len(sel.Tests) == 0 {
		if rs.DevTestPath == "" {
			dev = "advpool: the file is uncovered but has no paired test file to run alone, so the dev pass runs the whole command"
		} else if _, err := testmap.AuthoredTestCmd(rs.SelectionMap, sel, r, base, rs.RepoDir, rs.DevTestPath); err != nil {
			dev = fmt.Sprintf("advpool: no command runs the paired test %s alone (%v), so the dev pass runs the whole command", rs.DevTestPath, err)
		}
	}
	path := rs.AuthoredTestPath
	if path == "" {
		if rs.RepoDir != "" {
			why := "advpool: the run carries no resolved authored test path (RunSpec.AuthoredTestPath), so nothing can be said about what the authored pass ran"
			return dev, why, false
		}
		// Single-file mode: the scorer has no workspace, so its path is
		// this rule with no files to collide with.
		path = authoredTestPath(rs.Landing, rs.CodePath, rs.DevTestPath, nil)
	}
	aloneCmd, aloneErr := testmap.AuthoredTestCmd(rs.SelectionMap, golang.Selection{Base: sel.Base}, r, base, rs.RepoDir, path)
	if aloneErr == nil && rs.Landing.Inline(rs.CodePath) {
		// What the authored pass narrows to (inlineAlone), asked with the
		// positive control's block, which is all the spec holds.
		_, aloneErr = inlineAlone(rs.Landing, r, rs.RepoDir, rs.CodePath, rs.Landing.Existing, aloneCmd, nil)
	}
	if aloneErr == nil {
		return dev, "", true
	}
	if _, err := testmap.AuthoredTestCmd(rs.SelectionMap, sel, r, base, rs.RepoDir, path); err != nil {
		authored = fmt.Sprintf("advpool: the authored test %s could not run alone or beside the selection (%v), so the authored pass runs the whole command", path, err)
	}
	return dev, authored, false
}

// inlineAlone narrows alone — the command the engine built to run the unit
// that holds an inline landing's authored test — to that test's own tests:
// those of each block in blocks (as landed) and of the positive control's
// reach canary, landed on target as verifyAuthoredTestReaches lands it, each
// by its exact id (lang.InlineTestIDs) through the row's SelectCmd.
//
// It exists because an inline block shares its test binary with the
// source's own tests (a Rust library unit runs every `mod tests` of the
// crate), so the unit alone is not "the authored test alone": a kill there
// could be the developer's test, credited to corral's. Narrowed, the claim
// is true again. A row with no SelectCmd, or ids that cannot be named (a
// file no module path names, a block whose tests cannot be listed), is an
// error: the pass is then not recorded alone.
//
// drop is a salvage's failing examples (exclusion.ids): they are left out of
// the id list rather than excluded afterwards, because the row's DeselectCmd
// refuses a command that already names its tests (cargo test's would carry
// `--exact <ids>`), which dropped every partly failing inline test under
// cargo test, Rust's default runner. A failing id is matched by its test
// path: libtest names a failure by it (`extra::corral_tests::kills`, the
// InlineTestIDs form), and nextest as `<binary> <path>`, whose binary is the
// one unit this command already runs. A block left with no test to run is
// an error — nothing is left to salvage — and never an empty selection,
// which `--exact` with no name would turn into the whole unit.
func inlineAlone(l AuthoredLanding, r golang.Runner, repoDir, codePath, target string, alone, drop []string, blocks ...string) ([]string, error) {
	if r.SelectCmd == nil {
		return nil, fmt.Errorf("advpool: the authored test lands in %s itself, whose unit also runs the file's own tests, and the %s runner cannot run tests by name, so the authored test cannot run alone", codePath, r.ID)
	}
	canary, err := golang.ReachCanaryBlock(l.Landing, target)
	if err != nil {
		return nil, err
	}
	failing := make(map[string]bool, len(drop))
	for _, id := range drop {
		if i := strings.LastIndexByte(id, ' '); i >= 0 {
			id = id[i+1:]
		}
		failing[id] = true
	}
	var ids []string
	add := func(b string, salvaged bool) (int, error) {
		got, err := golang.InlineTestIDs(repoDir, codePath, b)
		if err != nil {
			return 0, fmt.Errorf("advpool: the authored test lands in %s itself, whose unit also runs the file's own tests, and its tests cannot be named apart from them: %w", codePath, err)
		}
		n := 0
		for _, id := range got {
			if salvaged && failing[id] {
				continue
			}
			n++
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		return n, nil
	}
	for _, b := range blocks {
		n, err := add(b, true)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, fmt.Errorf("advpool: every test of the authored block in %s failed on the unmutated code (%v), so nothing is left to salvage", codePath, drop)
		}
	}
	if _, err := add(canary, false); err != nil {
		return nil, err
	}
	out, ok := r.SelectCmd(alone, ids)
	if !ok {
		return nil, fmt.Errorf("advpool: the authored test lands in %s itself, whose unit also runs the file's own tests, and the %s runner cannot narrow %v to its tests %v", codePath, r.ID, alone, ids)
	}
	return out, nil
}

// inlineKiller is the kill confirmer of an inline landing's authored pass:
// the test the failing run blamed, selected alone from unit (the command
// running the unit that holds the block, before inlineAlone narrowed it)
// through the row's SelectCmd, by its test path (libtest names a failure
// by it; nextest as `<binary> <path>`, whose binary is the unit's). The
// row's own KillerCmd refuses the narrowed command, which already names
// its tests (`--exact …`, a test(=…) filterset), so without this every
// inline kill was confirmed by repeating the whole grading run.
func inlineKiller(r golang.Runner, unit []string) adequacy.KillerCmdFor {
	return func(_ []string, killedBy string) ([]string, bool) {
		if i := strings.LastIndexByte(killedBy, ' '); i >= 0 {
			killedBy = killedBy[i+1:]
		}
		if killedBy == "" {
			return nil, false
		}
		return r.SelectCmd(unit, []string{killedBy})
	}
}

// AuthoredTestPath is where this scorer writes the authored test for
// codePath: the landing rule, renamed past any file already in its
// workspace. The run's RunSpec carries it (RunSpec.AuthoredTestPath) so the
// verdict judges the same file.
func (s JailScorer) AuthoredTestPath(codePath string) string {
	return authoredTestPath(s.Landing, codePath, s.DevTestPath, s.BaseFiles)
}

// AuthoredCommand is the command the AUTHORED pass really runs for codePath,
// given the run's own base command — the exported form of authoredCmd, for a
// caller that must ask a question ABOUT that pass before it happens.
//
// The pre-flight (AuthoredTestWouldBeCollected) is the caller this exists
// for. It was being handed the run's BASE command, which is not what the
// authored pass runs: the authored pass appends the authored test's own path
// precisely so a project whose discovery config excludes it still collects
// it. Checking the base command therefore refused audits — before any model
// ran, naming the operator's command as the fault — for a problem the run had
// already solved.
func (s JailScorer) AuthoredCommand(codePath string, base []string) []string {
	return s.authoredCmd(codePath, base)
}

// authoredCmd is the AUTHORED pass's command: the selection plus the path
// the authored test is actually placed at (authoredWorkspace writes it
// there). The evidence run never saw that file, so without this the
// narrowed command would never collect it and every file would read
// TEST UNSOUND.
func (s JailScorer) authoredCmd(codePath string, cmd []string) []string {
	out, _ := s.authoredCmdBuilt(codePath, cmd)
	return out
}

// authoredCmdBuilt is authoredCmd, saying whether the command was built
// through the selection row (true) or is cmd unchanged (false).
func (s JailScorer) authoredCmdBuilt(codePath string, cmd []string) ([]string, bool) {
	r, ok := s.selectionRow()
	if !ok {
		return cmd, false
	}
	path := authoredTestPath(s.Landing, codePath, s.DevTestPath, s.BaseFiles)
	out, err := testmap.AuthoredTestCmd(s.SelectionMap, s.Selection, r, cmd, s.RepoDir, path)
	if err != nil {
		// No command runs the selection plus the authored test exactly; the
		// pass runs the resolved command, and the positive control
		// (verifyAuthoredTestReaches) still decides whether it reached the
		// authored test at all. The verdict's AuthoredFallback says so
		// (selectionDisclosure asks the engine the same question).
		log.Printf("advpool: %s: no command adds the authored test %s to the selection with the %s runner (%v); the authored pass runs %v", codePath, path, r.ID, err, cmd)
		return cmd, false
	}
	return out, true
}

// scoreWorkspace builds the jail base file-map and the test command for a
// scoring run. In single-file mode (BaseFiles nil) it reproduces the original
// behavior exactly: the language scaffold plus the dev test overlaid at the
// plugin's synthetic test path, defaulting the command to the plugin's when
// the run carries none. In repo-aware mode (BaseFiles set) the whole repo IS
// the base, the dev test already lives inside it (so `test` is NOT overlaid —
// overlaying would shadow the real suite), and the run's own TestCmd (the
// project's command) is authoritative — there is no synthetic default.
func (s JailScorer) scoreWorkspace(codePath, test, testCmd string) (map[string]string, []string) {
	if s.BaseFiles != nil {
		base := make(map[string]string, len(s.BaseFiles))
		for k, v := range s.BaseFiles {
			base[k] = v
		}
		return base, adequacy.ShellSplit(testCmd)
	}
	base, defaultCmd := advPoolBase(codePath)
	cmd := adequacy.ShellSplit(testCmd)
	if len(cmd) == 0 {
		cmd = defaultCmd
	}
	scoreBase := make(map[string]string, len(base)+1)
	for k, v := range base {
		scoreBase[k] = v
	}
	scoreBase[advPoolTestPath(codePath)] = test
	return scoreBase, cmd
}

// JailEnumerator implements the driver's TestEnumerator over the SAME
// jail/workspace conventions JailScorer uses (scoreWorkspace), so a matrix
// enumeration sees the identical scaffold/BaseFiles-mode a subsequent
// ScoreReport call for one of its selectors would see. It holds an
// adequacy.Enumerator rather than adequacy.Jail — RunTest only ever answers
// pass/fail, never stdout, so enumeration needs the stdout-capturing sibling
// (see internal/adequacy.Enumerator).
type JailEnumerator struct {
	Jail adequacy.Enumerator
	// BaseFiles mirrors JailScorer.BaseFiles: nil preserves single-file mode.
	BaseFiles map[string]string
}

// Enumerate builds the same jail workspace scoreWorkspace would for a scoring
// run (base scaffold/whole-repo plus the dev test overlaid at its synthetic
// path in single-file mode), overlays codePath -> code exactly as
// adequacy.Score's own run closure does, and runs listCmd through the
// stdout-capturing jail.
func (e JailEnumerator) Enumerate(ctx context.Context, codePath, code, test string, listCmd []string) (string, error) {
	scoreBase, _ := (JailScorer{BaseFiles: e.BaseFiles}).scoreWorkspace(codePath, test, "")
	files := adequacy.Overlay{Base: scoreBase, CodePath: codePath}.With(code)
	return e.Jail.Enumerate(ctx, files, listCmd)
}

// JailValidator brain-side-validates a worker's structured artifacts before
// the driver trusts them: CompileTest jail-compiles a candidate test against
// the code (via `go vet`, which type-checks test files without executing
// them — the "does it compile" check, never "does it pass", which would
// corrupt CompileTest's meaning); ParseMutants is testgen's proven
// mutant-output parser (the Task 1.2 seam), reused verbatim so a distributed
// worker's raw response parses identically to the in-process generator's own
// output.
//
// CompileTest MUST cover the same scope the Scorer actually runs against
// (I-1): a subdirectory code_path (e.g. internal/auth/login.go) lands the
// candidate code+test under internal/auth/ in the jail workspace, so
// `go vet ./` (module root, non-recursive) sees zero .go files there and
// fails EVERY authored test regardless of whether it actually compiles —
// the run then never converges. `go vet ./...` is recursive and always
// covers whatever directory the files actually landed in.
type JailValidator struct {
	Jail adequacy.Jail
	// RepoDir mirrors JailScorer.RepoDir, so the authored test is
	// compile-checked over the same unit the mutants are.
	RepoDir string
	// BaseFiles mirrors JailScorer.BaseFiles: in repo-aware mode the authored
	// test is compile-checked against the WHOLE repo (so a test that imports
	// the package resolves), not the bare single-file scaffold. nil preserves
	// the original single-file behavior.
	BaseFiles map[string]string
	// DevTestPath mirrors JailScorer.DevTestPath and MUST be set to the same
	// value: CompileTest overlays the candidate test at authoredTestPath, and
	// if the validator and the scorer disagreed about that path the pool would
	// compile-check a file at one location and grade a file at another.
	DevTestPath string
	// Landing mirrors JailScorer.Landing and MUST be the same value, for the
	// same reason: ParseTest lands the writer's body for it, and CompileTest
	// composes it there.
	Landing AuthoredLanding
	// CommandRewrite mirrors JailScorer.CommandRewrite and MUST be the same
	// value: the compile check runs in the same jail, and a command that
	// reached a cache-sharing jail unrewritten could replay a cached test
	// result. nil hands the jail the plugin's command untouched.
	CommandRewrite func(cmd []string) []string
}

// CompileError is returned by CompileTest when the authored test builds a
// workspace but does not compile. It carries the FAILING command's own
// compiler output (never a preceding command's — see the note in
// CompileTest's loop) so the driver can feed it back to the test-writer on
// retry instead of blindly re-asking — a bare "does not compile" taught the
// writer nothing, so it repeated the same mistake until it exhausted its
// attempts. Output is empty only when the jail could not surface it (the
// RunTest fallback path).
type CompileError struct {
	Output string
	// Cmd is the argv of the specific command in CompileCheck's sequence
	// that failed (or is empty, for the RunTest fallback / the empty-sequence
	// case), included in Error() so a multi-command sequence (ruby -c /
	// node --check, one file per invocation) says WHICH file's check failed,
	// not just that the sequence as a whole didn't pass.
	Cmd []string
}

func (e *CompileError) Error() string {
	switch {
	case strings.TrimSpace(e.Output) == "" && len(e.Cmd) == 0:
		return "advpool: test does not compile"
	case strings.TrimSpace(e.Output) == "":
		return fmt.Sprintf("advpool: test does not compile (command %v)", e.Cmd)
	default:
		return fmt.Sprintf("advpool: test does not compile (command %v):\n%s", e.Cmd, e.Output)
	}
}

// verboseJail is the optional Jail extension that also returns the compiler
// output. bwrapJail implements it; a Jail that doesn't falls back to the bare
// RunTest path below — still a correct pass/fail, just no output to feed back.
type verboseJail interface {
	RunTestVerbose(ctx context.Context, files map[string]string, cmd []string) (bool, string, error)
}

func (v JailValidator) CompileTest(ctx context.Context, codePath, code, test string) error {
	p, err := pluginFor(codePath)
	if err != nil {
		return err
	}
	base := p.Scaffold()
	if v.BaseFiles != nil {
		base = v.BaseFiles
	}
	// The workspace as it stands WITHOUT the authored test, kept to ask one
	// question of a failing check: does it fail here too? See below.
	unmodified := adequacy.Overlay{Base: base, CodePath: codePath}.With(code)
	testPath := authoredTestPath(v.Landing, codePath, v.DevTestPath, v.BaseFiles)
	ws := v.Landing.authored(base, codePath, testPath, test).With(code)

	// CompileCheck returns a SEQUENCE of commands (see lang.Plugin.CompileCheck's
	// doc comment): most plugins yield exactly one, but a plugin whose checker
	// can only look at one file per invocation (ruby -c, node --check) yields
	// one per file, meant to run in order and stop at the first failure — the
	// exact "run A, then B only if A succeeded" semantics a shell's `&&` used
	// to express. This runs that sequence directly over v.Jail, WITHOUT ever
	// joining it into a single shell command: v.Jail may be a bare
	// exec.Command on the workspace substrate (internal/adequacy/workspace.go),
	// which has no shell to interpret `&&` at all — see this method's own
	// history (the pallets/flask PYTHONPYCACHEPREFIX regression, and its
	// ruby/js && sibling) for exactly what silently breaks when a plugin's
	// CompileCheck output assumes one.
	seq := compileCheckFor(p, v.RepoDir, codePath, testPath)
	if len(seq) == 0 {
		// An empty sequence must NOT read as "nothing to check, therefore
		// compiles": that is exactly the failure mode this method's own
		// history is about — a validation gate reporting "compiles" without
		// ever invoking a single command. No plugin returns this today (all
		// five yield >=1 command), but a future plugin's early-return, or a
		// stub/fake Jail-adjacent Plugin (e.g. a test double) forgetting a
		// case, must fail CLOSED here, not silently pass every test as
		// compiling. See lang.Plugin.CompileCheck's doc comment for the
		// contract this enforces.
		return fmt.Errorf("advpool: compile-verify test: %s plugin's CompileCheck(%q, %q) returned an empty command sequence — refusing to report a compile pass without running anything", p.Name(), codePath, testPath)
	}
	for _, cmd := range seq {
		compiles, output, err := v.runCompileCmd(ctx, ws, cmd)
		if err != nil {
			return fmt.Errorf("advpool: compile-verify test: %w", err)
		}
		if compiles {
			continue
		}
		// A CHECK THE UNMODIFIED SOURCE FAILS JUDGES NOTHING ABOUT THE TEST.
		// adequacy.Score switches such a check off for mutants (#416); this
		// is the same rule at the writer's door. webmozart/assert,
		// 2026-10-15: PHP's load check could not find a trait, the mutant
		// gate disabled itself for that reason, and this gate, running the
		// same command, refused all three of the writer's tests — so no PHP
		// survivor on that file could be proven. So a failing command is run
		// once more without the authored test, and skipped if it fails there
		// too. A command naming the test file is the test's own check and is
		// never excused, and neither is a failure the compiler reports
		// AGAINST the test file: TypeScript's check is one sh -c script that
		// names the test only inside the script, so on REA (2026-10-26) the
		// argv check never saw it, the re-run without the test failed on the
		// missing file, and tests with TS2352 in their own lines were excused,
		// graded by execution (vitest strips types without checking them) and
		// counted as proven. Skipping a check the source alone fails cannot
		// fabricate a proof where the runner builds what it runs: the test is
		// still run against the compliant code before it can kill anything.
		if !slices.Contains(cmd, testPath) && !outputNamesFile(output, testPath) {
			if ok, _, berr := v.runCompileCmd(ctx, unmodified, cmd); berr == nil && !ok {
				log.Printf("advpool: %s: compile check %s rejects the UNMODIFIED source too, so it cannot judge the authored test — skipped; the test is graded by execution instead. Gate output: %s",
					codePath, strings.Join(cmd, " "), strings.TrimSpace(output))
				continue
			}
		}
		// Output/Cmd carry ONLY this failing command's own output — never a
		// preceding, PASSING command's output. A multi-command sequence (ruby
		// -c code, ruby -c test) means a passing first command would
		// otherwise prefix the real diagnostic with a success message
		// ("Syntax OK\n<real error>"), which is noise the test-writer has to
		// see past on retry, not a fact worth feeding it. Cmd names which
		// command in the sequence failed, since "test does not compile" alone
		// no longer says whether it was the code file or the test file's own
		// check.
		return &CompileError{Output: output, Cmd: cmd}
	}
	return nil
}

// outputNamesFile reports whether compiler output attributes a diagnostic to
// path: the path itself, or its base name followed by the position syntax
// compilers print after a file (tsc `x.ts(15,23)`, go and ruby `x.go:12`),
// for a compiler that prints the path in another frame (`./pkg/x_test.go`,
// an absolute temp path).
func outputNamesFile(output, path string) bool {
	if path == "" || output == "" {
		return false
	}
	if strings.Contains(output, path) {
		return true
	}
	base := filepath.Base(path)
	return strings.Contains(output, base+"(") || strings.Contains(output, base+":")
}

// runCompileCmd runs one command of the compile sequence, with its output
// when the jail can surface it (verboseJail) and without otherwise — still a
// correct pass/fail, just nothing to feed back to the writer.
func (v JailValidator) runCompileCmd(ctx context.Context, ws map[string]string, cmd []string) (bool, string, error) {
	cmd = rewriteCmd(v.CommandRewrite, cmd)
	if vj, ok := v.Jail.(verboseJail); ok {
		return vj.RunTestVerbose(ctx, ws, cmd)
	}
	compiles, err := v.Jail.RunTest(ctx, ws, cmd)
	return compiles, "", err
}

func (v JailValidator) ParseMutants(raw, original string) ([]adequacy.Mutant, error) {
	return testgen.ParseMutantsOutput(raw, original)
}

// ParseTest is the writer's test as the run compiles, grades and delivers it:
// testgen's parse, then — for a landing INTO an existing file — the landing
// file's TestLander wraps it as the block appended there (Rust: a
// corral_tests module with the use line the landing's depth calls for). It
// happens HERE, once, before any compile or proof, so every attempt, the
// shadow writer's included, is the landed block: what was proven is exactly
// what the operator is handed and what the concatenator merges.
func (v JailValidator) ParseTest(raw string) string {
	return golang.LandBody(v.Landing.Landing, v.Landing.Existing, testgen.ParseTestOutput(raw))
}

// CertSigner signs a terminal Verdict via the SAME certify chain
// certifyBuild/report_build uses — mirroring certifyBuild's own body
// (internal/brain/buildcert.go), duplicated here (rather than called) since
// this leaf package cannot import internal/brain (brain already imports
// advpool; the reverse would be a cycle). The verdict is marshaled and
// sha256-digested (mirroring controlgate.PostControlGate's digest pattern)
// so the signed record's output_digest is a tamper-evident fingerprint of
// every Verdict field (subject = repo@commit, byproducts = the digest), then
// certified with a distinct actor so a signed advpool record is never
// confused with a human `corral certify` submission, a merge-gate run, or a
// control-gate run.
//
// CertSigner implements the driver's Signer interface, and is deliberately
// narrower than brain.Options: it takes ONLY the three fields SignVerdict
// actually reads (the signing key, the build store, the transparency
// witness) — no Telemetry field, so unlike the brain-hosted advpoolSigner
// this does not emit the brain's "build_certified" telemetry event; that is
// the one intentional behavior narrowing of this move (the CLI has no
// telemetry store to feed).
type CertSigner struct {
	Key     ed25519.PrivateKey
	Store   *buildstore.Store
	Witness transparency.Witness
}

func (s CertSigner) SignVerdict(ctx context.Context, v Verdict) (int64, string, error) {
	exitCode := 0
	if v.Status != StatusCertified {
		exitCode = 1
	}
	b, err := json.Marshal(v)
	if err != nil {
		return 0, "", fmt.Errorf("advpool: marshal verdict: %w", err)
	}
	sum := sha256.Sum256(b)
	digest := "sha256:" + hex.EncodeToString(sum[:])

	// producedBy surfaces the run's role assignment as human-readable
	// "role:model" strings directly on the signed record (M-2), rather than
	// leaving the models only re-derivable by unpacking output_digest against
	// a separately-stored Verdict. Sorted so the record is deterministic.
	roles := make([]string, 0, len(v.ModelsByRole))
	for role := range v.ModelsByRole {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	producedBy := make([]string, 0, len(roles))
	for _, role := range roles {
		entry := role + ":" + v.ModelsByRole[role]
		if role == RoleMutantGeneratorShadow || role == RoleTestWriterShadow {
			// A challenger seat is measurement, not the exam: the generator's
			// mutants never entered the set the dev suite was graded against,
			// and the writer's authored suite never touched ProvenMissed. An
			// unmarked entry here would read to a record's audience as a model
			// that helped SET the certification, so say plainly that it did
			// not.
			if sel, ok := shadowpool.Drawn(v.ShadowSelection, role); ok {
				entry += fmt.Sprintf(" (non-gating, drawn from a pool of %d)", len(sel.Members))
			} else {
				entry += " (non-gating)"
			}
		}
		producedBy = append(producedBy, entry)
	}

	const actor = "corral-advpool"
	steps := []certify.Step{
		{
			Kind:    "context",
			Actor:   actor,
			Subject: v.Repo + "@" + v.Commit,
			Detail: map[string]any{
				"repo":   v.Repo,
				"commit": v.Commit,
				"branch": "",
			},
		},
		{
			Kind:    "execution",
			Actor:   actor,
			Subject: "corral/adversarial-pool",
			Detail: map[string]any{
				"exit_code": exitCode,
				"ok":        exitCode == 0,
				// THE MEASURED DURATION, OR NOTHING. This signed 0.0 — a
				// positive claim that the pool took no time — in every
				// record, against the repository's own NULL-not-zero rule,
				// while the Verdict beside it carried the real phase clocks.
				// A duration the run did not measure is omitted, not zeroed.
				"duration_s":      signedDurationS(v.Timing),
				"output_digest":   digest,
				"regions_total":   v.RegionsTotal,
				"regions_probed":  v.RegionsProbed,
				"dropped_regions": v.DroppedRegions,
			},
		},
	}
	built, head := certify.BuildLedger(steps)

	// The measured numbers ride the STATEMENT, in the clear, not only inside
	// output_digest. The digest binds them (the ledger head commits to it and
	// certverify checks subject-digest == head) but binds them OPAQUELY: no
	// shipped artifact carried the Verdict bytes and nothing recomputes the
	// digest, so a third party could verify the record was authentic while
	// being unable to read the kill rate at all. `--repo --attest` has always
	// signed these in the clear; now both paths mean the same thing.
	//
	// DevScored is the discriminator, not a zero check: a run that could not
	// grade has a REAL 0.0 that must not be signed as a measurement. Absent
	// beats zero-filled, exactly as WeakFile.KillRate treats it.
	scored := &certify.ScoredCertification{
		MutantsTotal:     v.MutantsTotal,
		Survivors:        v.Survivors,
		ProvenMissed:     v.ProvenMissed,
		TestWriterFailed: v.TestWriterFailed,
		PoolTestUnsound:  v.PoolTestUnsound,
		BaselineFailed:   v.BaselineFailed,
		SuiteIgnoresFile: v.SuiteIgnoresFile,
		TimedOut:         v.TimedOut,
	}
	// SuiteIgnoresFile is BaselineFailed's PEER, and was missing from this one
	// guard. Its own doc says the suite "provably never compiles or imports the
	// file under audit, so DevKillRate is meaningless" — and every other site
	// treats the two together (the repo exit code, the verdict renderer,
	// reposcan's disposition). Only the signing path read one and not the other,
	// so a run reaching SuiteIgnoresFile=true with BaselineFailed=false signed
	// "killRate": 0 over N mutants with 0 survivors: not merely unmeasured, but
	// internally inconsistent.
	//
	// The rule is stated two lines up in this file's own comment: a run that
	// could not grade has a REAL 0.0 that must not be signed as a measurement.
	if v.DevScored && !v.BaselineFailed && !v.SuiteIgnoresFile {
		rate := v.DevKillRate
		scored.KillRate = &rate
	}

	br := certify.BuildRecord{
		Repo:         v.Repo,
		Commit:       v.Commit,
		Actor:        actor,
		Command:      "corral/adversarial-pool",
		ExitCode:     exitCode,
		OutputDigest: digest,
		ProducedBy:   producedBy,
		Scored:       scored,
		// The bytes digest was computed over, captured HERE — the only place
		// that can honestly claim to have them.
		VerdictJSON: string(b),
	}
	stmt := certify.BuildAttestation(br, head)

	// Sign the FULL canonical statement (not just the head) as a DSSE
	// envelope: a head-only signature leaves the predicate freely editable in
	// storage without invalidating the signature. The envelope embeds its own
	// copy of the canonical statement bytes it signed, so a later VerifyDSSE
	// call checks the identical bytes the signature covers with no separate
	// canonical-bytes column to keep in sync.
	envelope, err := certify.SignDSSE(stmt, s.Key, "brain")
	if err != nil {
		return 0, "", fmt.Errorf("advpool: signing statement: %w", err)
	}
	canonical, err := certify.CanonicalStatement(stmt)
	if err != nil {
		return 0, "", fmt.Errorf("advpool: canonicalizing statement: %w", err)
	}

	stepsJSON, err := certify.MarshalSteps(built)
	if err != nil {
		return 0, "", fmt.Errorf("advpool: marshaling steps: %w", err)
	}

	// Anchor the signed envelope to the transparency witness — an ADDITIONAL
	// trustless guarantee, never a build-blocking gate: an unreachable log
	// must degrade the record to anchored=false, not fail the run. s.Witness
	// == nil means anchoring is disabled entirely (same outcome).
	var rekorJSON string
	var anchored bool
	if s.Witness != nil {
		entry, anchorErr := s.Witness.Anchor(ctx, envelope)
		if anchorErr != nil {
			// Loud but keyless: never log the envelope's signing key material
			// (there is none here — envelope/entry are both public artifacts —
			// but keep the message scoped to repo/commit for consistency with
			// the brain's own warning style).
			log.Printf("advpool: transparency witness unreachable for %s@%s, degrading to anchored=false: %v", v.Repo, v.Commit, anchorErr)
		} else {
			entryJSON, marshalErr := json.Marshal(entry)
			if marshalErr != nil {
				log.Printf("advpool: encoding transparency entry for %s@%s, degrading to anchored=false: %v", v.Repo, v.Commit, marshalErr)
			} else {
				rekorJSON = string(entryJSON)
				anchored = true
			}
		}
	}

	// pass mirrors the "execution" step's own ok field above — it's the same
	// exit_code == 0 check, denormalized to a queryable column so a dashboard
	// doesn't have to unpack steps/statement JSON per row for a cheap status
	// filter.
	pass := exitCode == 0

	id, err := s.Store.Save(v.Repo, v.Commit, "", actor, head, string(envelope), string(canonical), string(stepsJSON), rekorJSON, anchored,
		"", "", "", "", pass)
	if err != nil {
		return 0, "", err
	}
	return id, head, nil
}

// signedDurationS is the pool's measured wall clock in seconds, or nil when
// the run recorded no timing at all — a zero in a signed record is an
// assertion, and "unmeasured" is not an assertion of zero.
func signedDurationS(t Timing) any {
	if !t.Measured() {
		return nil
	}
	return t.Total.Seconds()
}

// compileCheckFor is the plugin's compile check, scoped the way the test
// command is: through lang.ScopeTestCmd, the one door every per-file command
// goes through. A check that builds more than the test command grades is not
// just slower — on a workspace it can exceed the per-mutant timeout and fail
// the whole file before one mutant is scored (Warp: `cargo test --no-run`
// from the root built all 80 crates while the suite graded one).
//
// With no checkout (single-file mode) the plugin's check is used as is: the
// scaffold is the whole unit. If scoping fails, which cannot happen once the
// test command itself was scoped against the same checkout and file, the
// unscoped check is kept — slower, but it still decides "does it build",
// whereas dropping the gate would count every unbuildable mutant as a kill.
func compileCheckFor(p golang.Plugin, repoDir, codePath, testPath string) [][]string {
	seq := p.CompileCheck(codePath, testPath)
	if repoDir == "" {
		return seq
	}
	out := make([][]string, 0, len(seq))
	for _, cmd := range seq {
		scoped, err := golang.ScopeTestCmd(p, repoDir, codePath, cmd)
		if err != nil {
			return seq
		}
		out = append(out, scoped)
	}
	return out
}
