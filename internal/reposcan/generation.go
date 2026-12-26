// SPDX-License-Identifier: Elastic-2.0

package reposcan

// VerdictGeneration identifies the engine behaviour a cached verdict was
// earned under. It is the EngineVersion component of KeyInputs.
//
// It is bumped BY HAND, and deliberately. It used to be corral's release
// version, which meant every release invalidated every cached verdict for
// every tenant: v0.3.6 was a documentation-only release and would have thrown
// away the entire corpus for no behavioural reason. Our release cadence must
// not set a customer's recompute bill.
//
// BUMP THIS when a change can move a verdict for unchanged source: anything in
// internal/adequacy, internal/advpool, or a plugin in internal/lang. It is
// part of the review checklist for those packages.
//
// BUMP IT ALSO for any change to advpool.Verdict's own FIELDS — the serialized
// shape, not just the behaviour that fills it in. A cached verdict is stored
// as verdict_json and read back with encoding/json, which unmarshals an older
// document CLEANLY and leaves every new field at its zero value: no error, no
// warning. Add DevKilledMutants-shaped detail and a reused pre-change verdict
// yields a scan_files row claiming mutants_total=42 next to ZERO scan_mutants
// rows — a ledger that contradicts itself, in a record that is
// tamper-evident and therefore uncorrectable afterwards.
//
// Getting it wrong in the safe direction — bumping when you did not have to —
// only costs money. Not bumping when you should serves a stale verdict, which
// signs a claim about behaviour that was never measured. When unsure, bump.
//
// It is also the purge lever: a generation of verdicts later found to be wrong
// is invalidated wholesale by bumping this, without deleting any ledger data.
//
// "2" (2026-08-28): coverage-guided test selection changed what the scorer runs.
// "3" (2026-08-29): per-mutant selection changed what the dev pass runs per mutant.
// "4" (2026-08-30): the authored pass proves each survivor with the authored
// test alone — a proven count can no longer come from a flaking dev test.
// "5" (2026-09-01): TEN commits of drift, caught by review rather than by a
// gate. Since "4" the scorer, the pool and the plugins changed under it —
// per-mutant fail-fast changed the graded command (#212), hunk-native mutants
// changed the generator prompt AND the writer call shape (#174), coverage
// became candidacy (#192), a sixth language landed (#188) — and Verdict itself
// gained THIRTEEN fields, every one of which an older cached document
// unmarshals to its zero value in silence. The behaviour half of this contract
// is still enforced by review; the SHAPE half is now gated, below.
// "6" (2026-09-01): the Verdict gained PoolScored, the discriminator that says
// whether ProvenMissed was MEASURED. A cached "5" verdict unmarshals it as
// false, which reads as "the pool never scored" — turning a proven gap back
// into an unproven one on every cache hit. Exactly the silent zero-fill the
// comment above describes, caught by the gate below on its first outing.
// "7" (2026-09-02): a banked TIMEOUT verdict now carries ChallengerAgreement,
// which was assigned on the converged path only. The shape is unchanged, so the
// fingerprint below does not move and could not have forced this — which is the
// behaviour half the comment above says no fingerprint can catch. A cached "6"
// timeout verdict has nil where a fresh one has a real coefficient, and the
// rule for that case is stated three paragraphs up: when unsure, bump.
// "8" (2026-09-03): the Verdict gained WriterProviderFailed (the writer's
// provider never answered — TestWriterFailed without the model's fault), and
// the cache now REFUSES any verdict whose writer half never graded, so a
// cached "7" document with TestWriterFailed set would not be served either
// way; the flag is what lets the scorecard tell the two apart.
// "9" (2026-09-04): the Verdict gained MutantBudget, and the EXAM CHANGED —
// a run with no explicit --n-mutants now plants a complexity-derived budget
// (floor 5, ceiling 40) instead of a flat 5 per seat, and the authored pass
// runs the authored test alone for its baseline and canary too. A cached "8"
// verdict measured a different exam and must not be served as this one; its
// zero-valued MutantBudget would also read as "generated nothing". The same
// generation also gained ExamCoverage (symbols and decision points the
// mutants reached), MutantRef.Span, and ExamIndicative/IndicativeReason
// (a rate that cleared the threshold on an exam too small to certify is
// needs-review), and PriorsApplied/PriorDigest/PriorSource (a run handed a
// prior sat a different exam) — the SAME change, one bump.
// "10" (2026-10-04): the Verdict gained ShadowSelection — a challenger seat
// DRAWN from an operator-named pool, with each member's posterior and the
// seed that replays the draw (docs/design/shadow-seat-selection.md). The
// bump is for the Verdict's SHAPE: shape and generation change together
// (VerdictShapeSHA256 below), so a cached "9" document is re-measured once
// rather than served under a generation whose fields it never had.
// The scorecard's challenger-writer row and lang column landed in the same
// change; the bump itself is for the Verdict shape.
// (Corrected 2026-10-04, final branch review: this entry first said a "9"
// document "would present a drawn challenger's run as a hand-named one".
// No "9" verdict was ever drawn — pools did not exist — and a served verdict
// already shows how it was measured, so that reason was false.)
// "11" (2026-10-05): the Verdict gained CriticIncomplete. The critic's loop
// read one tool call per reply and stopped after six replies, so a suite with
// more vacuous tests than that reported at most six findings, recorded under a
// canned summary that read as a complete review; and a timed-out verdict never
// read the critic's findings at all. Both now say the review is incomplete. A
// cached "10" document unmarshals the field as false, which would present a
// possibly-truncated count as complete, and shape and generation change
// together in any case.
// "12" (2026-10-05): the critic seat changed from a tool loop to a typed
// single-call review (agentworker.runCritic), retried once on an answer that
// does not parse and falling back to the loop after that. The Verdict's shape
// is unchanged, so the fingerprint below cannot force this; it is the
// behaviour half. A cached "11" verdict carries a critic count the loop
// produced, and on the bench the two disagree (the loop missed tests the
// typed critic caught and flagged sound tests it did not), so it is
// re-measured once rather than served as this generation's review.
// "13" (2026-10-06): the typed critic now asks its provider to hold the
// answer to its schema (agentworker.ResponseFormat), so a model that used to
// answer off-shape, and fall back to a retry or the loop, now answers in
// shape. The Verdict's shape is unchanged; the critic count a "12" verdict
// carries may have come from the fallback path, so it is re-measured once.
// "14" (2026-10-06): for Go and Python the critic is now handed the test
// file's tests by name (lang.Plugin.TestNamesInSource) and must judge every
// one: the schema requires each name, and an answer that skips or invents
// one is retried, then handed to the loop. A local model that listed only
// the tests it flagged under "13" now cannot. Shape unchanged; behaviour
// bump.
// "15" (2026-10-06): a test file with more than 20 tests is now judged in
// batches of at most 20 names per call. Under "14" one keyed schema carried
// every name, which both providers refuse past their grammar limits, so on a
// large file the critic fell to the loop; its count came from a different
// path than a "15" critic's. Shape unchanged; behaviour bump.
// "16" (2026-10-07): the test list the critic must judge changed for Python
// (a scanner that tracks strings and brackets now finds tests it missed and
// stops inventing ones inside strings) and for Go (a renamed "testing"
// import), a test defined twice is listed once, and a transient provider
// error no longer drops the answer schema for the rest of a review. A "15"
// critic count may have come from a list that forbade judging real tests, or
// counted one twice. Shape unchanged; behaviour bump.
// "17" (2026-10-07): two more ways the critic's work was cut short without
// saying so. The Python scanner now honours a backslash inside a triple-quoted
// string (an escaped triple quote used to close it early and drop every test
// after it from the list), and lists nothing when it ends inside a string or
// an open bracket instead of an undercount. And a 401, 403 or 408 from a
// provider no longer sends the critic's plain re-ask (which spent a second
// large prompt to hit the same refusal); only 400, 413 and 422 do. A "16"
// critic count may have been held to a list that was missing real tests.
// Shape unchanged; behaviour bump.
// "18" (2026-10-13): the Verdict gained AuthoredLanding — the file a Rust
// authored test (a `mod corral_tests` block) must be appended to, the one file
// it compiles in. A cached "17" document unmarshals it as "", which would hand
// the block over with nowhere to put it; shape and generation change
// together. The same change admitted Rust files whose tests live in a file
// the source declares, so the exam also changed for them (no "17" verdict
// for such a file could exist: every .rs file was refused). The same bump
// covers BaselineFlaky (the tests a passing baseline passed only on a nextest
// retry), added in the same change: a "17" document unmarshals it as nil,
// which would read as "no test leaned on a retry". On certify --repo it is
// the union of the stability runs before the audit and the audit's own dev
// pass (folded in localExecutor.Execute before the verdict is recorded or
// cached). That fold landed before "18" left this branch, so no "18"
// verdict holds the narrower list and it needed no generation of its own.
// The same holds for the workspace pool's downgrade note
// (Verdict.Concurrency.Note), reworded under "18" to stop blaming the suite
// for what may be an incomplete copy: every verdict carrying the old words is
// a "17" one, which "18" already retires.
// "21" (2026-10-14): a seat can now be a coding-agent CLI. Two changes ride
// it. advpool.ModelCall gained UnmeteredCalls (model_calls[].unmetered_calls),
// so a `text`-wire seat's calls count as not metered rather than as measured
// zeros; that is inside a nested type the shallow fingerprint below does not
// see, and a cached document without it would read an unmetered seat's calls
// as free. And the Verdict gained SeatTools, each agent seat's CLI and version
// beside the plain spec in ModelsByRole (mirroring review's ReviewerTool), so
// a cached verdict without it would read an agent seat as an API one. The
// bug-catching rows a converged verdict feeds now mark an unpinned agent seat
// so per-model analysis leaves it out, and the cache key names an agent
// seat's tool (seatToolProbe.keyName, via modelSetKeyWith in cmd/corral), so
// a CLI upgrade re-measures. "19" and "20" are burned, never assigned: the
// agent-seats branch stamped "18" and "19" on its own acceptance runs before
// "18" landed on main for Rust, and an unreleased build combining both
// branches stamped "20" into a local ledger. Skipping both keeps any of those
// entries from being read as a verdict of this shape.
// "22" (2026-10-15): for PHP the critic is now handed the test file's tests
// by name (lang.Plugin.TestNamesInSource, PHPUnit's Class::method) and must
// judge every one, as Go and Python have since "14". Without the list a
// claude-haiku-4-5 critic on webmozart/assert's AssertTest.php judged 1, 5,
// 6 or 0 of its 14 tests across four replays, named data-provider cases as
// tests, and twice answered with no tests at all, which sent it to the tool
// loop. A "21" PHP critic count may be a partial review read as complete.
// Shape unchanged; behaviour bump.
// "23" (2026-10-15): Rust gets the same list (lang.Plugin.TestNamesInSource:
// libtest's test functions by their module path within the file), so a
// Rust critic must judge every test as Go, Python and PHP critics do. A
// "22" Rust critic count came from an answer nothing held to the file's
// tests. Shape unchanged; behaviour bump.
// "24" (2026-10-15): the Verdict gained RefutedFindings, the critic claims
// execution disproved, and VacuousFindings no longer holds them. A cached
// "23" document unmarshals RefutedFindings as nil and still counts its
// refuted claims (and, from certify --repo, never ran the check at all), so
// its critic count would be served as one that excludes them.
// "25" (2026-10-16): JavaScript, TypeScript, Ruby and PHP critic claims are
// now checked by execution (jest, vitest, mocha, node --test, rspec and
// PHPUnit list a file's tests and run one alone). A "24" verdict for those languages carries every whole-test claim
// unchecked, so a refuted one would be served as standing. Shape unchanged;
// behaviour bump.
// "26" (2026-10-16): a test command that runs a package script (npm test,
// yarn test, pnpm test, composer test) is now read through the script
// (lang.Resolve), so a one-command script's runner gets its fail-fast flag
// and its critic claims are checked by execution. A "25" verdict for such a
// command graded every mutant with the whole suite and left every critic
// claim unchecked. Shape unchanged; behaviour bump.
// "27" (2026-10-16): jest, vitest, mocha, node --test, rspec and minitest now
// name the killing test, and those six plus phpunit and go test salvage a
// partly failing authored test by skipping its failing tests. A "26" verdict
// for those languages has no killed_by labels and a ProvenMissed of 0 where
// salvage now proves gaps; node --test's one-test command also ran every test
// under an operator path (its flag landed after the path), so its refuted
// claims could be wrong. Shape unchanged; behaviour bump.
// "28" (2026-10-17): MutantsTotal no longer counts UNMEASURED mutants (their
// grading command failed on the compliant code), and the certification
// interval is taken over distinct measured edits, not over every duplicate.
// A "27" verdict could certify on one measured mutant beside seven
// unmeasured ones, or on eight copies of one edit (found by an outside
// review, 2026-10-17). Adds Verdict.MutantsUnmeasured; behaviour bump.
//
// "29" (2026-10-17): a per-survivor run with two or more proven tests now runs
// the merged file once, whole, on the unmutated code and records what that
// showed (Verdict.AuthoredTogether, AuthoredTogetherOutput). Each proof runs
// its test alone, so on Warp's secret_redaction ten proven tests that swapped
// one global regex passed alone and one failed in the combined suite. A "28"
// verdict never ran that check; a disclosure, no count or status changes.
// "30" (2026-10-18): JavaScript, TypeScript and Ruby critics are now handed
// the test file's tests by name (lang.Plugin.TestNamesInSource: describe/it
// titles joined with "::", rspec's full description, minitest's
// Class#test_name) and must judge every one, as Go, Python, PHP and Rust
// critics already must. A "29" critic count for those languages came from an
// answer nothing held to the file's tests. Shape unchanged; behaviour bump.
//
// "31" (2026-10-18): the JavaScript/TypeScript list is now withheld when a
// test function is bound under another name (import { test as check }, or
// node:test's default export imported or required as nt). Calls through the
// new name declare tests node runs and the list left out, so a "30" critic
// could be held to a short list and pass as complete (found by an outside
// review, Codex). Shape unchanged; behaviour bump.
//
// "32" (2026-10-18): `node ./node_modules/jest/bin/jest.js` and mocha's
// bin/mocha.js or bin/_mocha (the jail form AGENTS.md gives) are now the jest
// and mocha rows, not node --test's Default. A "31" verdict for that command
// never listed tests, named a killing test or checked a critic claim by
// execution. Shape unchanged; behaviour bump.
//
// "33" (2026-10-18): the verdict carries the certification interval's sample,
// MutantsDistinct and MutantsDistinctSurvived (distinct measured edits), and
// every printed and signed 95% interval is taken over it. A "32" verdict has
// no such sample, and its printed band counted duplicates (eight copies of
// one edit as n=8). Shape change: two fields added.
//
// "34" (2026-10-25): evidence pairing in every language. The jest and vitest
// one-test and salvage commands refuse a bundled short name filter, which a
// "33" verdict's commands did not. Preflight results changed: files with no executable lines are omitted, the
// pcov include marker is fixed, and the vitest script-range check is new.
// Rust gained a coverage pre-flight. A unit evidence pass now pairs files by
// execution in Go, JavaScript, TypeScript, Ruby, PHP and Rust, which changes
// which files are audited. Riding along, a record change only: the number of
// test units that executed a file is kept in its own field (Candidate.
// CoveringUnits, then ledger.Row.CoveringUnits, then covering_units), and
// covering_tests keeps meaning Python's per-test count. Shape unchanged;
// behaviour bump.
//
// "35" (2026-10-26): TypeScript's compile gate checks under the project's
// own tsconfig (extended, file selection still corral's) instead of pinned
// options (ruling R27). A "34" TypeScript verdict for a project whose code
// needs its own options was graded with the gate off, its authored tests
// never type-checked (REA). Riding along: proven tests with a multi-line
// import now merge into a file that parses, so a "34" AuthoredTest and its
// AuthoredTogether result could be a broken merge; a TypeScript authored
// test whose own lines do not type-check is no longer excused from the
// compile check, so a "34" TypeScript ProvenMissed can count tests that do
// not type-check; and plain named imports of one module are unioned in the
// merged file. Shape unchanged; behaviour bump.
//
// "36" (2026-10-27): non-Python files are now graded by the test units their
// evidence links (plus every unit that reported no evidence), not the whole
// suite. Go, JavaScript, TypeScript, Ruby, PHP and Rust selections are made
// by the one selection engine (internal/testmap) from the unit pass's map,
// so a "35" verdict for one of those files ran every planted bug against the
// whole suite where a "36" runs it against the linked units: a different
// measurement of the same file, and the scan's method ("unit-evidence")
// moves the cache key too. A selection the engine cannot run exactly (one
// that would also collect a unit nobody named, a unit pass that reported no
// unit) grades whole-suite, disclosed. Riding along: AuthoredAlone is no
// longer claimed when the engine refuses the authored-alone command, so a
// "35" Python verdict could say "alone" for a pass that ran beside the
// selection. Verdict's own fields unchanged; TestSelection gained Unreported
// AuthoredFallback, UnreportedReason and UnitNoun (nested, so outside the
// shallow fingerprint below).
// Behaviour bump.
//
// "37" (2026-10-27): the unit evidence pass runs vitest units with
// --pool=threads (lang.EvidenceUnitCmd). Under the forks pool a unit's
// worker wrote no coverage, so a "36" pass recorded a forks-project unit as
// clean evidence holding only what the main process and subprocesses wrote
// (measured on REA: 1, 4 and 13 source files where threads executes 40, 11
// and 59), and a "36" verdict's selection could leave out a unit that runs
// the file. "36" never left its branch; bumped anyway, because a dev box's
// cache holds "36" verdicts graded on that evidence. Verdict unchanged;
// behaviour bump.
//
// Riding along in "37", and not confined to the evidence pass: on a bwrap
// that overlays (0.10 and later), EVERY jailed run, baseline and graded
// mutant runs included, mounts a dependency directory (node_modules) as one
// copy-on-write overlay instead of one read-only bind per top-level entry
// (sandbox.Bind.PerEntry). The jail now sees the host's dependency tree as
// it is: top-level dot-files and the .pnpm store are visible (the per-entry
// binds skipped every dot-entry but .bin; top-level dot-directories that are
// not symlinks, other than .bin and .pnpm, are still masked empty), a write to an existing dependency file succeeds
// for the rest of that run where it was EROFS, and a top-level symlink that
// leaves the directory (an npm-workspace link such as node_modules/pkg ->
// ../packages/pkg, which the per-entry binds left out) is a symlink in the
// jail, resolved there, so a relative one reaches the workspace's copy of
// its target. Any of these can move a verdict. Measured: REA's
// dependencyInstall.test.ts reads node_modules/.package-lock.json and was
// red under the per-entry binds, green under the overlay. Kept on graded
// runs deliberately, because the jail should see the dependency tree the
// host has; a "36" or earlier verdict on such a project was graded without
// it.
//
// "38" (2026-10-29): a red baseline is retried once without the units in
// its selection whose own run FAILED on unmutated code in the unit pass
// (reposcan.WithoutRedUnits). Every unit that reported no evidence joins
// every selection, so one such unit made every file's baseline red: measured
// on REA (545 of 2,186 units red in the jail) and on corral's own Go tree (18
// of 99), where a "37" scan graded nothing. (This note first blamed REA's
// gitignored build output; the jail's copy does not filter gitignored files.
// Read from the code, not yet run: REA's acceptance tests import a dist/ file
// over the seed's silent 1 MiB per-file limit. Since run: confirmed, and the
// retry does not rescue REA, whose acceptance units never ran alone. The
// per-file limit is gone in this generation too, so a file graded under
// "37" may have been graded without a large file its tests read.) A retry with a stably green baseline is graded, and
// its verdict says how many units it left out and the first one's reason
// (TestSelection.Excluded, ExcludedReason; nested, so outside the shallow
// fingerprint). A unit the time limit cut, never ran alone, or could not
// start is not red and stays. "37" never left its branch; bumped because a
// "37" result for such a file is an ungradable the retry can now grade.
// Riding along in "38": Python's instrumented run keeps its evidence when
// tests fail (pytest exit 1 only, with every failure named by node id),
// where any failure used to discard all of it (spec-kit: 2 failures under
// coverage, 13,445 passes, every file graded whole-suite). A failed test
// has no edge and joins every selection and every mutant's command
// (Selection.Always), so a "37" whole-suite Python verdict can now be a
// narrowed one. And a TypeScript file of a repo where JavaScript and
// TypeScript share one unit-pass run (one vitest command; the map is named
// "javascript") is now graded by its units (SameEvidenceRun) where every
// "37" verdict for one graded it by the whole suite: REA's 1,784 auditable
// TypeScript files. Behaviour bump.
//
// Riding along in "38" too (2026-10-31): a baseline still red after the
// retry above is retried once more without the units its own output names
// failing that the evidence pass ran green (reposcan.WithoutBaselineRedUnits;
// TestSelection.ExcludedRedInBaseline names them, nested, so outside the
// fingerprint), so a file REA's tenth run could not grade can be graded;
// and every runner's failure output is read with its terminal escapes
// removed, so a vitest 5 kill now carries the killed_by label a "38" verdict
// graded before this lacked. "38" has not left its branch, and no vitest 5
// file was graded under it (REA's runs were all ungraded), so no cached
// verdict differs; not bumped.
// "39" (2026-11-01): the Verdict gained MutantSources, where each graded
// mutant came from (the generator seat's model, or a mutation tool's report),
// and a run can now grade a tool's mutants beside or instead of a model's
// (RunSpec.ToolMutants, a tool-only PresetMutants run). A cached "38"
// document unmarshals MutantSources as nil, which reads as "no source was
// recorded" for mutants this generation would have named. "38" has reached
// main, so this is a shape bump, not a ride-along.
// "40" (2026-11-02): a kill is confirmed before it is credited (spec
// 2026-11-02-kill-confirmation-design.md). A failing grading run used to be
// a kill on its exit code alone; REA's t14 credited 7 kills to one slow test
// that passes alone on every one of those mutants. Now the test the run
// blamed is run alone on the mutant and on the unmutated code, or the
// grading run is repeated, and a first-run failure that does not repeat is a
// survivor (MutantRef.UnrepeatedKilledBy names the test it blamed). The
// meaning of "killed" changed, so a "39" verdict's kills are unconfirmed and
// must be re-measured, not reused: kill rates can fall. MutantRef also gained
// KillConfirmation ("alone", "repeated", or "reprobed" for a timeout kill
// whose compliant re-probe passed, on a kill; "not-repeated" on a refuted
// survivor) and UnrepeatedKilledBy, which sit inside the Verdict's mutant
// lists and so outside the shallow fingerprint below; Verdict gained
// ConfirmDuration (`json:"-"`, not recorded). Behaviour bump.
// "41" (2026-11-10): a SALVAGED authored pass runs what the verdict says.
// Salvage handed the scorer its excluding command (rspec's -E) as if it were
// the run's base; the rspec unit row refuses to narrow argv carrying a name
// filter, so the pass fell back to the whole suite, while the verdict,
// judging the unsalvaged base, recorded AuthoredAlone and every mutant
// ProvenByAuthoredAlone (hashie: 3 files in ledger entry 72574089, 4 in
// e0e4f5ac). The pass is now built from the base and the failing examples
// excluded after (advpool.JailScorer.ScoreAuthoredDeselected), so a salvaged
// pass is alone wherever the unsalvaged one is, and a row that cannot
// exclude from its narrowed command salvages nothing. A "40" verdict's
// salvaged files may claim "alone" for a whole-suite run, so they must be
// re-measured, not reused. Behaviour bump.
// "42" (2026-11-12): the Verdict gained SeatProviders, the provider each
// seat's model was served from as the seat resolver decided it (the vendor
// of a vendor/model seat, the registry entry's provider, the pinned gateway,
// ollama for a discovered or placed daemon, an agent seat's vendor label).
// Since the seat resolver (#522) a vendor/model seat is recorded as its bare model, so
// openai/x and anthropic/x signed the same roster and the record could not
// say where the audited source was sent. A cached "41" document unmarshals
// SeatProviders as nil, which reads as "not recorded" for a seat whose
// provider this generation would have named; "41" has reached main, so this
// is a shape bump, not a ride-along. The verdict cache key's model set now
// names each seat's provider too (modelSetKeyWith in cmd/corral keys a seat
// as provider/model), so a verdict measured on one provider is never served
// to a run naming the same bare model on another; without it one entry could
// carry an ollama verdict under a row saying openai. Changing the key costs
// nothing extra: this bump already retires every "41" verdict.
// "43" (2026-11-16): merged Python proven tests parse when their parts
// disagree about `from __future__ import …`. Headers were hoisted in
// first-seen order, so a part without the line followed by a part with it
// put the directive below other imports, which Python rejects: the delivered
// merged file was a SyntaxError and authored_together recorded "fail" for
// tests that each pass alone (Kludex/starlette 271c277: 7 of 25 files'
// merged tests, 6 of them flagged by the together run). The Python merge now
// emits those headers first (lang.pyPlugin.ConcatTests). A "42" verdict for
// such a file carries a merged test that does not compile and a together
// result that describes the merge, not the tests, so it is re-measured
// rather than reused. Behaviour bump; the shape is unchanged.
// "44" (2026-11-17): a timed-out mutant on a warmed run cache is graded under
// a cap floored at the warming run. Since a jailed run sees its tree at one
// path (sandbox.WorkTarget), a frozen compliant run of a Go file is a full
// build-cache hit while a mutant rebuilds its package and every dependent
// (2.7× to 6.9× the cached build, measured outside the jail on this
// repository), so the per-mutant cap, 3× the compliant run with a 30s floor,
// could time out a mutant that was only rebuilding, and the compliant
// re-probe then credited it as a kill (KillConfirmedReprobed); in the
// authored pass, a proven gap from a test that never ran. The cap is now also
// at least 3× the warming run (adequacy.mutantTimeoutCap). A cap can only
// grow from this, so a "43" verdict graded on a warmed jail (where a narrowed
// command's compliant run could be far shorter than the warming run) may hold
// a timeout kill this generation would grade by the run's own result, so it
// is re-measured rather than reused. In the same generation, an authored
// test that names that path (/corral-work) is refused and reissued to the
// writer (advpool.checkAuthoredTest), since it passes in every jailed run and
// fails on the developer's machine (it rides along: under "43" no run saw
// that path, so such a test could not have passed). Behaviour bump; the shape is unchanged.
// "45" (2026-11-17): every pytest command grading runs carries -rfE
// (lang.Runner.ReportArgs, applied by lang.ReportCmd through the scorer's one
// command rewrite on the jail and the workspace substrate). A project whose
// pytest config sets its own -r (Kludex/starlette's addopts carry -rXs)
// printed no `FAILED <node id>` line, so a "44" verdict on such a project
// recorded no killing test, confirmed every kill by repeating the grading run
// rather than by the killing test alone, and could not salvage an authored
// test whose cases partly failed. With the lines back, killed_by is filled,
// confirmation runs the blamed test alone (a kill the whole run repeats but
// that test alone does not is still confirmed by the repeat), and salvage can
// keep the passing cases, so proven counts can rise. "44" has reached main,
// so it gets its own generation rather than riding along. Behaviour bump; the
// shape is unchanged.
// "46" (2026-11-18): a graded pytest run that corral can rewrite has pytest
// itself record its failing tests, through a plugin loaded by the wrapper
// lang.ReportCmd puts around the command (lang.Runner.ReportHook), and the readers take that
// record before pytest's printed lines. A "45" verdict could differ in two
// ways. On a project whose config carries --no-summary or -p no:terminal,
// which hide the `FAILED <node id>` lines whatever -r says, it recorded no
// killing test, confirmed every kill by repeating the grading run, and could
// not salvage a partly failing authored test; now killed_by is filled, the
// blamed test is run alone, and salvage can keep the passing cases, so proven
// counts can rise. And a killing test whose id holds a space (a parametrized
// `test_x[a b]`) was recorded cut at the space, an id that
// names no test; now the id is whole. "45" has reached
// main, so this gets its own generation. In the same generation, for every
// language: the clean-code run of an authored test (JailScorer.CompliantRun)
// hands back the first 16 KiB and the last 64 KiB of its output, where it
// handed back the first 16 KiB alone in the bwrap jail and all of it on the
// workspace substrate. A verdict from a jailed run whose clean-code failure
// printed more than 16 KiB recorded no salvage, because the failing tests
// are named at the end; it can now record one, so proven counts can rise.
// The writer's retry is fed the first and last 16 KiB of that run on both
// substrates, so the test a retry produces can differ, and
// authored_together_output is the run's true last 2000 bytes rather than the
// end of its first 16 KiB. It rides along: "46" has not left this branch.
// Behaviour bump; the shape is unchanged.
//
// "47" (2026-11-18): PHPUnit's test-file listing is `--list-tests` with PHP
// naming each test class's file (lang.phpunitListUnits), where it was
// `--list-test-files`, an option PHPUnit 9 and 10 do not have. A "46" scan
// of a project on PHPUnit 9 or 10 had no unit listing: no unit evidence, so
// its files were candidates by name pairing only and every one was graded by
// the whole suite. Now those projects list, so a file can be paired by
// evidence and graded by the test files that execute it, which can change
// which files are audited and, through per-mutant time caps and fail-fast
// order, what a file's verdict holds. PHPUnit 11 and 12 list the same files
// as before (captured on both). In the same generation, the PHP coverage
// run names `extension=pcov` only when PHP lacks it under the injected scan
// path: the second load's stderr warning failed every test PHPUnit runs in
// a separate process, so such a test file gave no unit evidence and was
// added to every file's selection instead (ramsey/uuid: 59 of 67 test files
// reported before, 67 after). "46" was released in rc.34, so this gets its
// own generation.
//
// "48" (2026-11-19): the Verdict gained SeatedBy and SeatEvidence: how each
// seat's model was chosen (operator flag, the recorded ranking, or the order
// the operator named the pool) and what the ranking read, for the run's
// --models proposal. A cached "47" document unmarshals both as absent, which
// means "every seat was named by flag": true of every verdict that
// generation could have produced, so it is not misread, but "47" is on main,
// so this is a shape bump and not a ride-along. The verdict cache key does
// not name how a seat was chosen, so a verdict served from cache carries the
// seating basis it was measured under.
//
// "49" (2026-11-19): the mutant compile gate checks the developer's own test
// beside the code (advpool.JailScorer.mutantGate), where it checked the code
// alone whenever corral's authored test was not yet a file of the tree, which
// was every mutant of every path language. A mutant that still compiles but
// breaks the tests' view of it (a changed signature a test calls) failed the
// suite's build and was scored as a KILL. Now TypeScript's tsc type-checks
// the dev test against each mutant and Swift builds the dev test's target,
// so such a mutant is invalid; Python, Ruby, JavaScript and PHP add the
// unchanged dev test to their per-file checks. Go and Rust ignore the test
// path. When the unmutated tree's check rejects the dev test (measured only
// with oxlint 1.87.0 run by hand: its no-undef rejects a Jest test's globals;
// a TypeScript test with type errors that only a type-stripping runner loads
// is the same case by construction and was not run), the gate falls back to the
// code alone for that file, as every language ran before, and says so in the
// compile-gate note: adequacy.Report.CompileGateNote, which the driver prints
// to the run's log beside the dev-adequacy line and which no Verdict field
// carries. A "48" TypeScript verdict may count such mutants as kills. Shape
// unchanged; behaviour bump.
//
// "50" (2026-11-20): corral reads a Swift file's functions and branches
// (repoindex's swift row), so a Swift file's exam changes: its mutant budget
// is derived from its complexity where it was the default 5, it gets one
// generator seat per group of functions where it had one over the whole
// file, its prompts carry a signature surface, and its exam coverage is
// measured. In every language, a file whose parse set code aside outside
// every function it read now gets no signatures (repoindex.ErrIncompleteParse),
// where it got the functions that were read, so its exam changes the other
// way: one seat over the whole file and the default budget. A "49" verdict
// for either kind of file sat a different exam. "49" has reached main, so
// this is its own generation. Shape unchanged; behaviour bump.
// "51" (2026-11-21): jest, vitest, mocha, rspec and cargo-nextest commands
// that grading runs carry their row's report flags (lang.Runner.ReportArgs:
// --reporters=default, --reporter=default, --reporter spec, --format
// progress, and nextest's default status levels), as pytest's carry -rfE
// since "45". A project whose config replaced the default reporter printed no
// line the readers take, so a "50" verdict on such a project recorded no
// killing test, confirmed each kill by repeating the grading run, and kept no
// passing case of an authored test whose cases partly failed. "50" has
// reached main, so this gets its own generation. Behaviour bump; the shape is
// unchanged.
// "52" (2026-11-21): rspec, PHPUnit, cargo test and cargo-nextest confirm a
// kill by running the killing test alone (lang.Runner.KillerCmd), as Go,
// Python, jest and vitest have; a "51" verdict for those confirmed every kill
// by repeating the whole grading run. A kill the test alone does not repeat
// is still confirmed by the repeat, so a count can only stay or move to the
// stricter reading; the recorded confirmation differs. Behaviour bump; the
// shape is unchanged. (Corrected 2026-11-26: the count can also rise. The
// test alone can confirm a kill the repeat would have left unmeasured, when
// the whole suite fails on the original code again for another, flaky test
// while the killing test alone passes on it.)
// "53" (2026-11-23): cargo test and cargo-nextest salvage an authored test
// whose cases partly fail on the unmutated code (lang.Runner.FailedTests and
// DeselectCmd: libtest's `--exact --skip`, and a nextest filterset excluding
// each failing test, folded with the run's own unit filterset), as every
// other language but Swift does. A "52" Rust verdict discarded such a test
// whole, so its passing cases proved nothing; now they can prove a survivor.
// Given its own generation because "52" may reach main before it. Behaviour
// bump; the shape is unchanged.
// "54" (2026-11-24): a Rust source whose tests are inline, or that declares
// no test module, is audited: its authored test is appended to the code each
// grading run writes (adequacy.WithInlineTest), lang.CheckTestLanding admits
// that landing, and Rust's unit evidence adds such a file to the audit when
// a unit executes it. A "53" scan refused every such file before pairing
// (test-landing-not-built), so no earlier verdict exists for one: a "53"
// record says nothing about it, and it is not a cache entry to reuse. A Rust
// file "53" did audit (one whose `mod` declaration loads a separate test
// file) may sit a different exam too: a mutant whose edit overlaps the
// source's own test code (repoindex.OwnTestLines: any test module, or item
// carrying a test attribute or a cfg holding `test`, at any nesting level)
// is invalid (adequacy.WithEvidenceLines), where "53" graded it, and a
// file whose parse set code aside outside those spans and outside every
// function body is not audited at all (ReasonOwnTestsUnreadable: excluded
// by Enumerate and refused at every audit door, before any spend). For the newly audited
// files, the inline positive control appends a landed test that always
// fails, and an authored pass recorded alone runs only corral's block, by
// exact test name (lang.Runner.SelectCmd), where the library unit would
// also run the file's own tests. Such a file with no test module of its
// own has no developer test, so its assigned critic is not run, and the
// Verdict gained CriticNotRun saying why (where a run would otherwise have
// recorded a critic that judged an empty file and found nothing). Behaviour
// and shape bump, both in this one generation since neither has reached
// main.
// "55" (2026-11-25): a PHPUnit data set's id loses the arguments PHPUnit
// prints after its name (lang.phpDataSetID: `C::m with data set "two" (2)`
// is `C::m with data set "two"`, `... #2 (9, 'z')` is `... #2`). The printed
// arguments are the data set's exported values, not its position, and the
// killer command built from an id carrying them selected no test (PHPUnit
// 11.5.57: "No tests executed!"), so a data set's kill fell back to
// repeating the run; now that data set is run alone and the kill can be
// confirmed by the test itself. A recorded killed_by id for a data set
// changes form. In the same generation, since neither has reached main:
// every PHPUnit run corral can rewrite now writes PHPUnit's own JUnit record
// (--log-junit, lang.phpunitRecordHook), and the killing test is read from
// it, so a project whose phpunit.xml sets testdox="true", where "54" read no
// killing test from the printed lines, now names one, and that kill can be
// confirmed by the test alone. A PHPUnit killed_by can also change where
// the two sources disagree: an error the record leaves out (a throwing
// setUpBeforeClass or data provider, printed only) is now named after every
// id the record gives, where "54" read the printed lines in their order, and
// under --reverse-list, where PHPUnit prints each section in reverse and the
// record does not change, the first named error is the record's first, not
// the first printed (PHPUnit 11.5.57). Also in "55": every `swift test` run corral
// can rewrite writes swift-testing's JUnit record (--xunit-output,
// lang.swiftRecordHook), and a swift-testing killing test is read from it
// by the id `swift test list` prints (`CalcTests.Arithmetic/adds()`) where
// "54" recorded the bare name the printed line gives (`adds()`, or a
// display name), so a recorded Swift killed_by changes form. An XCTest
// killing test keeps its form (Class.method, read from the printed line, as
// XCTest writes no record), but which test is named first changes on a run
// where both frameworks fail: "54" named the XCTest test, printed first
// (AdderTests.testFails), and "55" names the record's swift-testing test,
// which comes first (Swift 6.3.2 and 6.4.2, swift-hook-fail-*.txt). Also in
// "55": every `node --test` run corral can rewrite writes
// node's JUnit record (lang.nodeRecordHook) and the killing test is read
// from it, by the same id the printed TAP gave, so a node killed_by keeps
// its form; a todo test that fails, which node does not fail the run for
// and the TAP reader used to name, is named by neither source, so a "54"
// killed_by that named one names the test that failed. On node 23 and
// later the printed report under the hook is TAP, not spec; the ids are
// the same. Also in "55": every jest and rspec run corral can rewrite
// writes the runner's JSON record (lang.jestRecordHook, --json
// --outputFile; lang.rspecRecordHook, --format json --out) and the killing
// test is read from it by the id the printed lines gave, so an rspec
// killed_by keeps its form, and so does a jest one except for a test whose
// title holds jest's printed separator ` › `: "54" split that title
// (`Sep::a::b`) and the record keeps it whole (`Sep::a › b`), which the
// killer command now selects. Also in "55": every `cargo nextest run`
// corral can rewrite writes nextest's JUnit record (lang.nextestRecordHook,
// --tool-config-file naming a config corral writes) and the killing test is
// read from it, by the id the printed FAIL lines gave (`<binary id>
// <test>`), so a nextest killed_by keeps its form; but the record also names
// a test that failed every retry, aborted or timed out (printed as `TRY n
// FAIL`, `SIGABRT`, `TIMEOUT`, which the printed reader never took), and the
// first failure is the record's first, in its order, not the first printed,
// so a "54" nextest killed_by that was empty, or named another failing test
// of the same run, can now name such a test. Also in "55": go test's
// printed reader (lang.goFailHeading) takes a `--- FAIL:` heading that ends
// a line it does not start, which go prints after a test's own output that
// did not end in a newline (go 1.26.11). "54" skipped that line, so a go
// killed_by that was empty, or named a later failing test (or, for a
// subtest's output, the subtest where its parent's heading came first), can
// now name the test whose heading it was; on a line where a test printed a
// heading of its own, the name is go's heading that ends it; a t.Log or
// t.Error line ending in that shape still names nothing. And go test's
// killer command (lang.goKillerCmd) now declines a command that filters by
// name in any spelling go reads (`-test.run=X`, `--run=X`), among go's own
// words, or with `-test.run` / `--test.run` after -args, which the test
// binary reads and which overrides go's -run (go 1.26.7), where "54" built
// a killer the operator's filter overrode, so such a kill is now confirmed
// by repeating the run; a plain `-run` or `--run` after -args, which the
// binary refuses and which filters nothing, no longer declines it. The
// salvage -skip declines the same, and `-test.skip` / `--test.skip` after
// -args. Behaviour bump;
// the shape is unchanged.
// "56" (2026-11-26): swift test confirms a kill by running the killing test
// alone (lang.Runner.KillerCmd: the one-test --filter, built only from an id
// swift-testing's own record gives), as every other language does; a "55"
// Swift verdict confirmed every kill by repeating the whole grading run. A
// kill named from the printed lines only (XCTest's Class.method, a
// swift-testing test the record omits) is still confirmed by the repeat. As
// with "52", the recorded confirmation differs, and a count can stay or
// rise: a kill the test alone does not repeat falls to the repeat as before,
// and the test alone can confirm a kill the repeat would have left
// unmeasured (the whole suite failing again on the original code for
// another, flaky test).
// Overloaded parameterised tests share one id, so their "alone" run runs
// each overload. Also in "56": swift test salvages an authored test
// whose cases partly fail on the unmutated code (lang.Runner.FailedTests and
// DeselectCmd: a --skip per failure the record names, and per XCTest
// Class.method in any target), as every other language does; a "55" Swift
// verdict discarded such a test whole, so its passing cases proved nothing.
// "55" has reached main, so this is its own generation.
// Behaviour bump; the shape is unchanged.
// "57" (2026-11-26): every language makes the workspace substrate's rebuild
// run (lang.RebuildProbe), where only Swift did, so a Go, Python, Ruby,
// JavaScript, TypeScript, PHP or Rust file graded there has its per-mutant
// cap floored at three times a run on the probe, as "44" floored a warmed
// jail's. A timed-out mutant's kill is now confirmed by re-running that
// probe, which pays the rebuild the mutant paid, where "55" re-ran the
// unmutated code, which on Swift skips the relink (adequacy.RebuildProbeJail),
// so a box too slow to finish a rebuild in the budget fails the file's
// grading with the reason instead of crediting a kill; the kill
// confirmation's repeat, when it times out, is judged on the probe the same
// way and leaves the mutant unmeasured, where "55" called it repeated on the
// cheap unmutated run. A Python file's coding cookie and a Ruby file's
// encoding comment stay where they are read, after which the probe goes. (A go test command without
// -count=1 replays a cached result for the probe as for the unmutated code,
// go 1.26.7, so for Go this changes the cap and the re-probe by nothing.) A rebuild run is refused only when it is itself slower than the
// five-minute ceiling, where "55" refused one whose three times was, so a
// Swift file whose rebuild run took 100 s to 5 min, not graded under "55",
// is now graded with its cap at the ceiling. A "55" verdict from the
// workspace substrate may hold a timeout kill this generation would not
// credit, or a cap it would floor, so it is re-measured rather than reused.
// "57", not "56", because the Swift kill-confirmation branch (#579) takes
// "56" and either may reach main first. Behaviour bump; the shape is
// unchanged.
// "58" (2026-11-26): proven PHPUnit tests are merged into the one class the
// file is named after (lang.phpPlugin.ConcatTests), where "55" handed back
// the first as the file and every other as a file of its own, and proven
// Swift tests are merged with each part's type suffixed by its mutant id
// (lang.swiftPlugin.ConcatTests), where "55" merged none. A "55" verdict for
// a PHP or Swift file with two or more proven tests carries the authored
// test and extras of the old shape and no together run of a merged file, so
// it is re-measured rather than reused. "58" because #579 takes "56" and
// #580 "57", and any of them may reach main first. Behaviour bump; the
// shape is unchanged.
// "59" (2026-11-26): vitest's row stops each mutant run at the first failing
// test (--bail=1, lang.FailFastArgsFor), as jest's and mocha's do, where
// "55" ran every selected test of a vitest mutant; the graded command
// changes, as it did for a script's runner in "26". "59" because #579, #580
// and the PHP/Swift merge take "56" to "58", and any of them may reach main
// first. Behaviour bump; the shape is unchanged.
// "60" (2026-11-26): a minitest kill is confirmed by running the killing
// test alone (lang.minitestKillerCmd: `--name /\A<Class#method>\z/` after
// the test file, for a `ruby <file.rb>` command), as rspec's is, where "55"
// confirmed it by repeating the whole grading run; a kill whose test passes
// alone is now refuted that way rather than repeated. "60" because #579 to
// #582 take "56" to "59", and any of them may reach main first. Behaviour
// bump; the shape is unchanged.
// "61" (2026-11-27): a mocha kill is confirmed by running the killing test
// alone (lang.mochaKillerCmd: `--grep ^<full title>$` added to the failing
// run's own command), as jest's and vitest's are, where "55" confirmed it by
// repeating the whole grading run; a kill whose test passes alone is now
// refuted that way rather than repeated. "61" because #579 to #582 and the
// minitest killer take "56" to "60", and any of them may reach main first.
// Behaviour bump; the shape is unchanged.
// "62" (2026-11-27): a Rust file's grading in the sandbox shares one cargo
// target directory (CARGO_TARGET_DIR, the cargo rows' EvidenceCache),
// warmed by the unmutated run and frozen for every other, as go's GOCACHE
// is, so its per-mutant time cap is now floored at three times that warming
// run, and its file row records RunCache; the unit evidence pass shares it
// among its units. Every jailed run now takes its cache before writing its
// workspace (cargo judges a build by mtimes, and a mutant written during the
// warm build was graded as the original). "62" because #579 to #582 and the
// minitest and mocha killers take "56" to "61", and any of them may reach
// main first. Behaviour bump; the shape is unchanged.
// "63" (2026-11-27): a JavaScript or TypeScript file graded with jest in the
// sandbox shares one jest cache directory (the jest row's EvidenceCache,
// named on the command by --cacheDirectory, which RunCacheCmd adds), warmed
// by the unmutated run and frozen for every other, so its per-mutant time
// cap is floored at three times that warming run and its file row records
// RunCache; the unit evidence pass shares it among its units, and only for a
// command grading would share it with. A project that uses ts-jest shares
// none (its cache key leaves out the files a file imports). Stacked on
// "62". Behaviour bump; the shape is unchanged.
//
// "64": on the workspace substrate every go test and gotestsum command
// grading runs takes the row's no-replay rewrite (-count=1 where the command
// has no -count; cmd/corral workspaceNoReplay), as the jail's do when they
// share a cache. "55" ran them as typed over the operator's GOCACHE, so the
// unmutated baseline, its stability runs and the re-probe that confirms a
// timed-out kill could report a stored result instead of running: a cap
// derived from a run that took no time, a flaky suite read as stable, and a
// timeout confirmed as a kill by a replay
// (adequacy.TestAWorkspaceGoBaselineThatReplaysCreditsAFalseKill). "64"
// because the open branches for #579 to #585 and the jest run cache take
// "56" to "63", and any of them may reach main first. Behaviour bump; the
// shape is unchanged.
// "65" (2026-11-28): a Swift mutant's run stops at its first failing test
// (the Swift row's FailureLine, watched by the workspace runner under
// stdbuf, proven on the unmutated suite first), so its killing test is
// named from the printed line rather than swift-testing's record, which a
// stopped run does not write, and the kill is confirmed by repeating the run
// rather than by its killing test alone. And a run killed for a timeout, or
// stopped, now has its descendants killed too, not only its process group:
// swift test's test runner is in a group of its own and was left running in
// the tree. And on the workspace substrate no Swift file is given new bytes in
// the whole second its current ones were written (waitOutGrain): Swift
// 6.3.2's driver judged a source unchanged within that second, so a stopped
// mutant's restored original ran the mutant's code, and a mutant written in
// its original's second could be graded as the original. Behaviour bump; the
// shape is unchanged.
// "66" (2026-11-30): on the workspace substrate a file's mutant budget is
// fitted to its rebuild run (one mutant-shaped run in a warm tree) where one
// was made, not to half the concurrency probe, which on Swift was half a
// cold build: Runtime.swift on taplin/Lariat was fitted from 40 mutants to
// 34 at "52 s a round" while its mutants took a median 7-8 s. A fitted file
// can now plan more mutants, so its verdict can change for unchanged source.
// MutantBudget gained RoundCostFrom, a field inside a type the Verdict holds,
// which the shallow fingerprint below does not see. Behaviour bump.
// "67" (2026-12-01): PHPUnit 9 runs only the first of several test files
// its command line names (9.6.39: 1 of 3 tests), and since "47" a PHP file
// whose evidence selected several test files was graded by one command
// naming them all: on PHPUnit 9 each mutant faced only the first, and the
// positive control's canary, sorted in after it, never ran, so the file was
// refused as "not collected" (every ramsey/uuid file, CI run 46659684623).
// Where the unit listing shows PHPUnit 9, a selection of several files now
// runs as the whole command. Behaviour bump; the shape is unchanged.
// "68" (2026-12-14): under an operator's --test-timeout no floor reaches a
// mutant's cap, and over a shared run cache the unmutated code's re-probe is
// a full cache hit, so a mutant that only ran out of time rebuilding was
// confirmed as a kill ("reprobed": an equivalent mutant, a 7.6 s build, a
// 2 s cap; CR-20261214-02). Such a timeout now fails the file's report, and
// a repeat that times out the same way is unmeasured, so a cached verdict
// can hold a kill this generation would not credit. Behaviour bump; the
// shape is unchanged.
// "69" (2026-12-14): a pytest command with a long option corral does not
// know followed by a word naming a path in the repository (`--envfile
// .env.test tests`) had that word stripped as a collection target, so the
// first selected node id became the option's value and never ran: a mutant
// the suite kills was graded a survivor, with both tests recorded as
// selected (CR-20261214-03). The selection is now refused and such a file is
// graded by the whole command. Behaviour bump; the shape is unchanged.
// "70" (2026-12-15): the check of a Go critic's "this test can never fail"
// claim ran `go test -run ^Name$ ./...`, so another package's test of that
// name could kill a mutant and refute a true claim; it also dropped the
// operator's -tags. It now runs in the paired test's package under the
// operator's options, and --matrix lists and runs that package only
// (CR-20261214-04). A file's refuted and standing claims can change for
// unchanged source. Behaviour bump; the shape is unchanged.
// "71" (2026-12-16): a critic whose replies were all empty was recorded as a
// complete review that flagged nothing (CR-20261214-05). Such a verdict now
// says CriticIncomplete; a cached one still claims the review. Behaviour
// bump; the shape is unchanged.
// "72" (2026-12-22): an authored test the operator's command filtered out
// (`go test -run Unit`, `pytest -m unit`) was counted as run, because the
// control planted invalid source, which fails the build before any filter
// applies. The file read as graded with zero proven. A pass that killed
// nothing is now controlled with the authored test itself made to fail, and
// such a file is TEST UNSOUND, its command to blame (CR-20261214-14).
// Behaviour bump; the shape is unchanged.
// "73" (2026-12-26): proven Rust tests that import one name through
// differently written `use` lines were merged into a block that binds it
// twice and does not compile (E0252; ripgrep's crates/globset/src/lib.rs).
// Each name is now bound once, and one name from two paths is handed back as
// a separate block, so a cached verdict can hold an AuthoredTest, and a
// failed together-run, that this generation would not produce. Behaviour
// bump; the shape is unchanged.
const VerdictGeneration = "73"

// VerdictShapeSHA256 fingerprints advpool.Verdict's serialized shape: every
// exported field's name, type and json tag, sorted by name and hashed.
//
// IT CHANGES TOGETHER WITH VerdictGeneration ABOVE, and that is the entire
// point. TestVerdictShapeIsPinnedToItsGeneration fails the moment a field is
// added, removed, retyped or re-tagged, and the only way to make it pass is to
// edit this constant — which puts a reviewer's eye directly on the line above
// it. Generation "5" exists because thirteen fields arrived without one.
//
// Sorted by name, so REORDERING fields is deliberately not a change: field
// order does not affect what encoding/json produces or accepts.
//
// WHAT IT DOES NOT COVER, stated plainly because a guard trusted past its
// scope is worse than no guard: it is SHALLOW. A change inside a nested type
// that Verdict merely holds — Timing's own fields, modelcorr.Pair's,
// golang.AuthoredPart's — alters the serialized document without altering this
// fingerprint. It matches the contract the comment above states ("advpool.
// Verdict's own FIELDS") and nothing wider. Nor can any fingerprint catch the
// behaviour half: a scorer that computes a DIFFERENT number into the SAME
// field is invisible here, and remains a review responsibility.
const VerdictShapeSHA256 = "b62aeaae10c01511dd39f2ede16b20a600e3308c65e28b1e7cb57379a2c9c402"
