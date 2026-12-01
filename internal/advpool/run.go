// SPDX-License-Identifier: Elastic-2.0

// Package advpool is the pure driver for the adversarial testing pool: a
// run definition, roles-as-data, and the DAG builder that turns a run into
// queue.TaskSpecs. It has no queue/jail/brain wiring of its own — callers
// enqueue the returned specs and drive completions themselves (Phase 5).
package advpool

import (
	"github.com/pdbethke/corralai/internal/shadowpool"
	"time"

	"github.com/pdbethke/corralai/internal/adequacy"
	"github.com/pdbethke/corralai/internal/lang"
	"github.com/pdbethke/corralai/internal/mutantsources"
	"github.com/pdbethke/corralai/internal/testmap"
)

// RunSpec is one adversarial-pool run: the code under review PLUS the
// developer's own tests for it. The pool's central question is not "does
// the code pass its tests" but "do the dev's tests actually test anything" —
// so DevTestPath/DevTestCode are first-class input, not an afterthought.
type RunSpec struct {
	Repo        string
	Commit      string
	Goal        string
	CodePath    string
	Code        string
	DevTestPath string
	DevTestCode string
	TestCmd     string
	NMutants    int

	// Invocation is what the runner table resolved about TestCmd at run
	// start, where the repository was on disk: the package script it runs
	// (npm test) and an operator's --runner. The driver has no repository
	// directory and must not re-read files, so it carries the answer; its
	// Argv is always TestCmd's (inv). Zero means nothing was resolved, and
	// the command answers as a bare argv.
	Invocation lang.Invocation

	// Landing is where the authored test lands (AuthoredLanding), as the
	// door that admitted CodePath computed it: StartRun refuses on it
	// (lang.CheckTestLanding) and the writer is told where its test goes
	// from it. The zero value — a caller with no repository to read a
	// landing from (the brain) — refuses a content language and changes
	// nothing for a path one. It MUST equal the JailScorer's and the
	// JailValidator's Landing.
	Landing AuthoredLanding
	// AuthoredTestPath is where the authored test is written, as the run's
	// JailScorer resolved it (JailScorer.AuthoredTestPath): the scorer
	// renames a path that collides with a file already in the workspace,
	// and at unit grain a renamed file can be a different unit with
	// different corun answers. The verdict judges the authored pass's
	// command at this path (selectionDisclosure), so what it says is about
	// the file the pass ran. Required for a repository run with a
	// Selection; "" in single-file mode, where the scorer has no workspace
	// to collide with and the path is the landing rule's alone.
	AuthoredTestPath string

	// Selection narrows TestCmd to the tests that EXECUTED CodePath, from
	// evidence recorded once per scan (the scan's test map, through the
	// selection engine, internal/testmap). The zero value is the whole
	// suite. When Method is set and Tests is empty the file is UNCOVERED: no
	// test executes it, the dev pass runs nothing, and the verdict says so
	// instead of printing a 0.00 nobody measured.
	Selection lang.Selection
	// SelectionMap is the test map Selection was made from. Every command
	// built from Selection after it was made — the uncovered dev pass, each
	// mutant's span (DevCommandFor), the authored pass — goes through the
	// engine, which reads the runner row (Map.Runner) and the grain
	// (Map.Method) from it; a Selection carries neither. Zero whenever
	// Selection is: nothing is narrowed. It MUST be the JailScorer's
	// SelectionMap.
	SelectionMap testmap.Map
	// RepoDir is the checkout the selection was made for, "" in single-file
	// mode. Nothing here reads it: it is handed to the engine, which reads
	// manifests under it only to name the unit a test file belongs to at
	// unit grain (lang.Runner.UnitForFile). It MUST be the JailScorer's
	// RepoDir.
	RepoDir string
	// Concurrency carries how many private trees the workspace substrate's
	// probe granted this file (or why it granted only one), from
	// cmd/corral/certify_local.go's buildJailWiring — see
	// advpool.Concurrency's doc: Trees < 1 is the explicit "not recorded"
	// state, never rounded up to a 1 nothing measured.
	Concurrency Concurrency
	Lang        string // "" defaults to "go" at render time (back-compat)

	// ImportPath is the PRE-COMPUTED result of the run's language plugin's
	// ImportPath(CodePath, exists) — the real, package-qualified import for
	// CodePath, when the caller had a real checkout on disk to derive it
	// from (see cmd/corral/certify_local.go's prepareAuditJail, the only
	// caller with filesystem access). "" means either the language needs no
	// such correction (every plugin but python) or a python file whose
	// import path could not be established (no checkout available, e.g. the
	// brain/MCP path in internal/brain/advpool.go, which never sets this —
	// it has no filesystem to consult and must not guess). renderTestWriter
	// turns this into the test-writer's per-task ImportNote — see
	// internal/lang.Plugin.ImportNote and roles.renderTestWriterWithRepair.
	ImportPath string

	// MaxShards bounds how many mutant-generator seats fan out across the
	// file's top-level symbols. 0 or 1 means unsharded (one generator, whole
	// file — the pre-slice-2 behavior, byte-identical prompt). It bounds
	// PARALLELISM only: every symbol is probed regardless (see ShardSymbols).
	// NMutants is the PER-SHARD budget, so total mutants scale with width.
	MaxShards int

	// MutantRoundCost is a MEASURED wall-clock cost of grading one round of
	// mutants — Concurrency.Trees of them at once — on this file's own
	// command, and MutantRoundCostFrom the run it was measured on: the
	// workspace pool's rebuild run where one was made (RoundCostRebuildRun:
	// one mutant-shaped run in a warm tree), else half the workspace probe
	// (RoundCostProbe: the baseline in every tree, then the canary, so two
	// rounds; on a language whose trees build from scratch, half a cold
	// build). 0 when nothing measured it (a pool of one probes nothing; the
	// jail substrate has no pool), and then PlanShards fits nothing.
	// Deadline is the per-file --timeout the run must converge inside.
	// Together they let PlanShards fit the budget to the clock — see
	// MutantBudget.Fitted.
	MutantRoundCost     time.Duration
	MutantRoundCostFrom string
	Deadline            time.Duration

	// Prior is the paragraph the generator reads about edits earlier runs
	// already tried on THIS EXACT VERSION of the file (internal/prior); ""
	// is no prior. PriorsApplied and PriorDigest are its disclosure — how
	// many edits, under which fingerprint — carried onto the verdict, the
	// ledgers and the statement, because a run that knows what survived
	// last time sits a different exam. PriorSource names where it came from.
	Prior         string
	PriorsApplied int
	PriorDigest   string
	PriorSource   string

	// ShadowModel is the CHALLENGER generator model. When set, every shard is
	// attacked a second time by this model for a region-controlled head-to-head.
	// Shadow mutants are parsed, scored, and recorded, but NEVER feed the
	// verdict — the exam's difficulty stays set by the primary model alone, so
	// certification means exactly what it meant before. "" disables.
	ShadowModel string

	// ShadowWriterModel is the CHALLENGER writer model. When set, a second
	// model authors its own suite against the SAME mutant set the primary
	// writer faced, and both seats' per-mutant outcomes are recorded for a
	// correlation measurement.
	//
	// OFF unless named, for the same reason ShadowModel is: it is a
	// measurement seat that never gates a verdict, so the cost of it being off
	// by default is nothing but a comparison nobody asked for — whereas a
	// default would silently spend tokens and force a vendor.
	ShadowWriterModel string

	// ShadowSelection discloses each shadow seat whose model was DRAWN from
	// an operator-named pool (docs/design/shadow-seat-selection.md): the
	// pool, each member's posterior and sample, the seed. Empty when every
	// challenger was named by hand. It is disclosure only — the drawn model
	// is already in ShadowModel / ShadowWriterModel, and nothing here may
	// influence a verdict seat.
	// SeatTools is each agent seat's tool and version
	// (agentbackend.SeatTool), keyed by role; API seats are absent. Carried
	// to Verdict.SeatTools by signedSeats on BOTH construction paths.
	SeatTools map[string]string
	// SeatProviders is each seat's provider as the CLI's seat resolver
	// decided it (cmd/corral seatSet.providers: the registry entry's
	// provider, the vendor of a vendor/model seat, the pinned gateway,
	// ollama for a discovered or placed daemon, an agent seat's vendor
	// label), keyed by role. A seat whose provider was not resolved is
	// absent, never filled in: the brain's daemon path resolves none and
	// leaves this nil. Carried to Verdict.SeatProviders by signedSeats on
	// BOTH construction paths.
	SeatProviders map[string]string
	// SeatedBy is how each seat's model was chosen, keyed by role:
	// "operator" (named by flag), "evidence" (the recorded ranking picked
	// it) or "order" (the first of the pool the operator named). Nil when
	// every seat was named by flag, which is every run without --models.
	// Carried to Verdict.SeatedBy by signedSeats on BOTH construction paths.
	SeatedBy map[string]string
	// SeatEvidence names what the ranking read to seat the "evidence"
	// seats, with no host path, for example "the machine ledger (31
	// scan(s), 2 review(s)); language go". "" when nothing was read.
	// Carried to Verdict.SeatEvidence the same way, and dropped there when
	// the roster keeps no evidence seat.
	SeatEvidence    string
	ShadowSelection []shadowpool.Selection

	// WriterMode is HOW the writer seat attacks the survivors:
	// WriterModePerSurvivor fans out into one call per survivor, each proven
	// alone against its own mutant; WriterModeBatched makes ONE call carrying
	// every survivor as a diff and proves the resulting file against all of
	// them at once.
	//
	// EMPTY MEANS BATCHED, deliberately. Per-survivor is the CLI's default —
	// `certify --repo` and `certify --local` both resolve it before they get
	// here — but a RunSpec built by any other caller (the brain, an
	// in-package test) has never asked for a fan-out and must keep the shape
	// it has always had. A zero value that silently changed how many model
	// calls a run makes, and what its verdict discloses, would be a default
	// nobody chose.
	//
	// The distinction is disclosed on the verdict (Verdict.WriterMode) rather
	// than left implicit: the two modes cost differently and prove
	// differently — per-survivor proves each survivor with a test written for
	// IT, batched proves whichever survivors one shared file happens to kill
	// — so two verdicts earned under different modes are not the same
	// measurement, and a reader must be able to tell which one they hold.
	WriterMode string

	// Matrix opts a run into the tests×mutants matrix (swarm slice 5): after
	// pool-adequacy, the driver enumerates the dev suite's individual tests
	// and scores each ALONE against the run's own mutants, then drives critic
	// finding adjudication (refute + confirm) off that per-test data instead
	// of the single re-scored test the pre-matrix path used. false (the
	// default) preserves today's single-test critic auto-refute path byte-
	// for-byte — every existing run/test keeps behaving exactly as before.
	Matrix bool

	// PresetMutants REPLACES generation: when non-nil the run seeds no
	// mutant-generator seat (nor a shadow-generator one), spends no model
	// call on generation, and grades the dev suite against exactly these
	// mutants, in this order.
	//
	// It exists because the exam is otherwise re-drawn every run. Mutants are
	// authored by a MODEL, and the same model on the same unchanged file
	// produces a different set each time — generator variance on one file is
	// larger than most effects a comparison would be trying to measure. So
	// two runs of "the same" audit are not two samples of one measurement;
	// they are two different exams, and their kill rates are not comparable.
	// Pinning the set makes them comparable, which is the only way a claim
	// about anything ELSE that changed (concurrency, a writer model, a
	// substrate) can be proven rather than asserted.
	//
	// nil — the default, and every pre-existing caller — generates as before.
	PresetMutants []adequacy.Mutant

	// ToolMutants JOIN generation: mutants an established mutation tool
	// planted (internal/mutantsources), appended to the generator's mutants
	// where those become the exam — after the sharded ID prefixing, before
	// the duplicate count — so both sources sit ONE dev pass, one writer
	// fan-out and one proof rule. The generator seat still runs. A run with
	// only a tool source does not use this field: it is a PresetMutants run
	// (no generator seat at all), and setting both is refused by StartRun.
	//
	// They join the PRIMARY exam only. A shadow (challenger) generator is
	// graded on its own mutants for a head-to-head between models; a tool's
	// mutants are not either model's, and adding them there would credit a
	// challenger with gaps it did not find.
	//
	// They also make the exam non-empty on their own: a generator that
	// planted nothing, or whose every region was dropped, leaves the tool's
	// mutants to grade rather than ErrNoUsableMutants.
	//
	// nil — every caller that names no tool source — changes nothing.
	ToolMutants []adequacy.Mutant

	// MutantSources says where each mutant handed IN came from, keyed by
	// mutant ID: every ToolMutants entry (Kind tool, required), and — when
	// set at all on a PresetMutants run — every preset entry. It must name
	// no ID the run was not given. StartRun refuses a spec that breaks any
	// of these, because a mutant whose source is guessed is a record that
	// cannot be queried for what it claims.
	//
	// The driver adds a Kind model entry for every mutant the generator
	// planted, under the mutant-generator seat's assigned model, and carries
	// the union out as Verdict.MutantSources, restricted to the exam that
	// was graded. A PresetMutants replay with nil MutantSources signs none:
	// its provenance is the run that recorded the set, not this one.
	MutantSources map[string]mutantsources.MutantSource

	// SelectionDuration and PoolDuration are the two phases of a file's audit
	// the driver CANNOT time, handed to it by the caller that did.
	//
	// Selection is the scan's single instrumented coverage run
	// (cmd/corral's collectSelection): it happens once for the whole repo
	// and is SHARED BY EVERY FILE of it, before any run is started. It rides
	// every RunSpec so a file's readout can name each phase of its audit, but
	// it is never added into that file's Timing.Total — the scan header
	// records it once, which is the copy a cost query sums.
	//
	// PoolDuration, by contrast, is per FILE: the workspace substrate's copy of the
	// checkout, its concurrency probe and its rebuild run
	// (adequacy.Disclosure.CopyDuration + ProbeDuration + RebuildDuration),
	// which happen while the jail wiring is being built — again before the
	// driver exists.
	//
	// They ride the spec rather than being re-derived downstream so there is
	// ONE measurement of each, taken where the work actually happened. Zero
	// (every caller that does not set them, including the brain/MCP path)
	// means the phase did not run, and every reader prints and stores it as
	// unknown rather than as a phase that was free.
	SelectionDuration time.Duration
	PoolDuration      time.Duration
}

// RoleAssignment maps a role name (Role.Name) to the gate-earned model that
// should run it, e.g. from StaffingManager off the leaderboard.
type RoleAssignment map[string]string

// inv is the run's test command as the runner table reads it: TestCmd's
// words, with whatever was resolved about them at run start.
func (rs RunSpec) inv() lang.Invocation {
	return rs.Invocation.WithArgv(adequacy.ShellSplit(rs.TestCmd))
}

// writtenAuthoredPath is where the authored test is written: the scorer's
// resolved path (AuthoredTestPath) when the run carries it, which every
// certify run does, single-file mode included, else the landing rule on an
// empty tree with the run's dev test. Only the brain reaches that fallback,
// and its scorer is built without a dev test path, so it writes at
// advPoolTestPath while this names the dev-test-shaped file: the same answer
// the writer was given before this method existed, not yet corrected.
func (rs RunSpec) writtenAuthoredPath() string {
	if rs.AuthoredTestPath != "" {
		return rs.AuthoredTestPath
	}
	return authoredTestPath(rs.Landing, rs.CodePath, rs.DevTestPath, nil)
}
