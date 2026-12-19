// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/pdbethke/corralai/internal/prior"
	"github.com/pdbethke/corralai/internal/statedir"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/pdbethke/corralai/internal/adequacy"
	"github.com/pdbethke/corralai/internal/advpool"
	"github.com/pdbethke/corralai/internal/agentbackend"
	"github.com/pdbethke/corralai/internal/agentworker"
	"github.com/pdbethke/corralai/internal/buildstore"
	"github.com/pdbethke/corralai/internal/creds"
	"github.com/pdbethke/corralai/internal/hoststat"
	"github.com/pdbethke/corralai/internal/lang"
	"github.com/pdbethke/corralai/internal/ledger"
	"github.com/pdbethke/corralai/internal/pairing"
	"github.com/pdbethke/corralai/internal/queue"
	"github.com/pdbethke/corralai/internal/repoindex"
	"github.com/pdbethke/corralai/internal/reposcan"
	"github.com/pdbethke/corralai/internal/sandbox"
	"github.com/pdbethke/corralai/internal/shadowpool"
	"github.com/pdbethke/corralai/internal/testmap"
)

// THERE ARE NO DEFAULT MODELS. Not here, not anywhere on the audit path.
//
// corral's claim is that it is model-agnostic — "across any model, local 7B to
// frontier" — and a binary that ships with one vendor's model names baked in
// does not make that claim, it makes an exception to it. The defaults used to
// be two Claude models off a single ANTHROPIC_API_KEY, which meant a stranger
// arriving with an OpenAI key, a Gemini key, an OpenRouter key or a local
// Ollama daemon hit a failure on their first command and had to discover five
// flags to get past it. We use Claude; we do not make anyone else.
//
// So every seat is named by the operator, and a run with an unnamed seat is
// REFUSED with a message that says which seats are empty and which provider
// credentials it can actually see (see herdNotConfiguredErr). The one rule that
// survives is decorrelation — the test-critic must differ from the test-writer
// — and that is a PROPERTY, not a vendor: it is satisfied by any two distinct
// models from any provider.
//
// The challenger (shadow) seat is OFF unless named, for the same reason: its
// default was a Claude model that stayed on through an otherwise all-Gemini
// run, silently requiring an Anthropic key nobody asked for.

// localBee is the queue bee name the single in-process worker claims under.
// A local run has exactly one claimant, so the name is a constant.
const localBee = "corral-local"

// localMissionID is the fixed run/mission id for a --local run. The queue is a
// fresh, ephemeral SQLite store per invocation (one run, one claimant), so the
// driver's caller-supplied mission id can be a constant — there is no mission
// table to collide with (queue.Store is standalone).
const localMissionID = 1

// localLeaseSeconds is the claim lease for the in-process worker. Generous
// because a single frontier LLM role can take a while and there is no rival
// claimant to hand off to — the lease only ever matters as the queue's own
// bookkeeping, never for contention.
const localLeaseSeconds = 3600

// localCertifyThreshold is the minimum dev kill-rate a --local run auto-certifies
// at — the same human-gate threshold the brain's pool uses by default. Below it
// (or with any blocking finding) the run routes to needs-review, never certified.
const localCertifyThreshold = 0.8

// runCertifyLocal implements `corral certify --local`: a COMPLETE adversarial-pool
// audit run entirely in-process — no brain daemon, no MCP, no OIDC token, no
// separate worker processes. It reads the user's own provider key from the
// environment, drives the pure advpool.Driver over a real jail-backed
// Scorer/Validator and the real certify-chain Signer, and prints a signed,
// offline-verifiable verdict. Soundness is unchanged from the distributed path:
// the kill-rate is still measured by executing tests in a sandbox jail (never a
// self-report), decorrelation is still enforced, and the verdict is still signed.
func runCertifyLocal(args []string, stdout, stderr io.Writer) int {
	return runCertifyLocalAs(args, false, stdout, stderr)
}

// runCertifyLocalAs is runCertifyLocal with the choice of subject made
// explicit. unattributed is for a run that is not a project's record (corral
// demo): the subject is empty, the identity "none" and the tree state unknown,
// WHATEVER git says about --repo-dir, because git is never asked. A demo may
// be written under a directory inside someone's checkout; asking git there
// would file the demo's measurements under that project's origin and HEAD.
func runCertifyLocalAs(args []string, unattributed bool, stdout, stderr io.Writer) int {
	// The run's start, for the ledger entry's started_at and total_millis.
	// A --models plan's interval is left out of total_millis and of the host
	// figures (poolSeating.PlanWait), never by moving this start.
	startedAt := time.Now()
	// Host load and the run's own consumption, from here to the entry. The
	// deferred Stop ends the sampler on every return; Stop is idempotent.
	hostSampler := hoststat.Start(hostSampleInterval)
	defer hostSampler.Stop()
	flagArgs, checkArgv := splitCertifyArgs(args)

	fs := flag.NewFlagSet("certify --local", flag.ContinueOnError)
	fs.SetOutput(stderr)
	_ = fs.Bool("local", false, "run the adversarial pool in-process (this mode)")
	codePath := fs.String("code", "", "path of the code under review (required)")
	testPath := fs.String("test", "", "path of the dev's test (default: resolved by the language's test conventions, then a search of its test directories)")
	langFlag := fs.String("lang", "", "source language (default: inferred from --code extension)")
	goal := fs.String("goal", "", "the correctness/security goal the code must satisfy (required)")
	nMutants := fs.Int("n-mutants", 0, "PER-SEAT seeded-violation mutant budget, when you want to set the exam by hand. Unset (0), the budget is DERIVED from the file's complexity — about one fault per decision point, floor "+fmt.Sprint(advpool.BudgetFloor)+", ceiling "+fmt.Sprint(advpool.BudgetCeiling)+" — and the verdict says which rule it used. Set, it is NOT the run's total: total mutants scale with --max-shards (default "+fmt.Sprint(advpool.DefaultMaxShards)+") seats, and DOUBLE again if you name a --shadow-model. E.g. `--n-mutants 5` with 8 seats means up to ~40 full dev-suite executions; `--n-mutants 20` roughly ~320")
	writerModel := fs.String("writer-model", "", "model for the test-writer role — REQUIRED, corral has no default models. Takes a registry alias (.corral/models.json), a hosted model as vendor/model (`anthropic/…`, `google/…`, `openai/…` — a bare cloud name is refused, corral never guesses a vendor), a local model the OLLAMA_URL daemon lists, or an agent seat (`codex`, `claude-code`, `antigravity`, or your own CORRALAI_AGENT_<NAME>)")
	criticModel := fs.String("critic-model", "", "model (or agent seat) for the test-critic role, which must differ from the writer's; \"off\" disables the critic entirely (it is advisory and never gates the verdict, so a single-vendor run with only one usable model can drop it). No default")
	mutantModel := fs.String("mutant-model", "", "model for the mutant-generator role — REQUIRED, corral has no default models. Takes a registry alias (.corral/models.json), a hosted model as vendor/model (`anthropic/…`, `google/…`, `openai/…` — a bare cloud name is refused, corral never guesses a vendor), a local model the OLLAMA_URL daemon lists, or an agent seat (`codex`, `claude-code`, `antigravity`, or your own CORRALAI_AGENT_<NAME>). \"off\" leaves the seat empty, and is allowed only with --mutants-from, whose tool mutants are then the whole exam")
	jailFlag := fs.String("jail", "", "sandbox backend: bwrap|container (Linux), sandbox-exec (macOS) (default: auto-detect for this OS; \"none\" is not supported — --local always sandboxes). \"container\" needs CORRALAI_EXEC_IMAGE set to a toolchain image, e.g. CORRALAI_EXEC_IMAGE=python:3.12-bookworm")
	timeout := fs.Duration("timeout", defaultRunTimeout, "WALL-CLOCK budget for the whole run, measured from its start — not a no-progress timer. A run still making steady progress is stopped when it exceeds this, and banks a needs-review TIMEOUT verdict: the dev kill rate and survivors survive (they were measured), the PROVING half does not. A file with many survivors needs room — 13 survivors measured at ~21-24 minutes — so raise it rather than lose the proofs. One in-flight LLM call can overshoot slightly, since the deadline is checked between ticks")
	testTimeout := fs.Duration("test-timeout", 0, "hard cap on a SINGLE test-suite run in the jail (0 = auto: derived from the healthy suite's own runtime, so a mutant that makes the suite hang is killed fast instead of eating the whole --timeout). Raise it only if your suite legitimately runs long")
	noFailFast := fs.Bool("no-fail-fast", false, noFailFastHelp)
	runnerFlag := fs.String("runner", "", runnerHelp)
	poll := fs.Duration("poll", 2*time.Second, "how long to wait between drive iterations when nothing is claimable")
	repoFlag := fs.String("repo", "", "repository the signed verdict names. --repo and --commit name ONE subject and go together: pass both or neither (exactly one is refused, exit 2). With neither, both come from --repo-dir's git (origin URL and HEAD); where git cannot tell, the run is recorded as unidentified, never under an invented name")
	commitFlag := fs.String("commit", "", "commit sha the signed verdict names; goes with --repo (both or neither, see --repo)")
	outFlag := fs.String("out", "", "also write the signed verdict as a self-contained record file, re-verifiable offline with corral certify verify <file> --pubkey <hex> --allow-unanchored")
	quietFlag := fs.Bool("quiet", false, "suppress the live progress echo on stderr (the verdict, --out and --record are unaffected)")
	repoDirFlag := fs.String("repo-dir", "", "audit --code IN THE CONTEXT of this cloned repo/package: the whole tree is seeded into the jail, the file is mutated in place, and the project's OWN test command (given after `--`) grades it — so real multi-file projects with package imports work (--code/--test are repo-relative)")
	recordStreamFlag := fs.String("record-stream", "", "stream each run event as newline-delimited JSON to this file AS IT HAPPENS — the same events --record collects into a tape at the end, so a watcher (`tail -f`, the cockpit) can follow a run in flight instead of waiting hours for it to finish. Independent of --record: either, both, or neither")

	recordFlag := fs.String("record", "", "write a replayable tape of the run (the pool's reasoning beats, task lifecycle, and findings) to this JSON file — the same {events:[…]} shape the corralai.dev cockpit replays")
	swarmFlag := fs.Int("swarm", 0, "max concurrent audit workers (0 = auto-size to this host's cores). The BUDGET clamp: independent role tasks run in parallel up to this bound, so a big audit swarms without melting the box")
	maxTokensFlag := fs.Int64("max-tokens", 0, "cap on model TOKENS for the whole run, input + output, every seat (0 = no cap; an agent seat that reports no token usage is refused, since the cap could not see it). Checked before each call and charged after it, so one in-flight call can overshoot by its own size. Once reached: a generator seat that has not run makes its file ungradable (executor-error naming the cap), a writer or critic seat is skipped and the file flagged as it is for a provider failure — the dev kill rate already measured stands. The cost line says the cap was reached and after how many calls. Corral has bounded mutants, shards and wall clock and never money; this is the money bound")
	maxShardsFlag := fs.Int("max-shards", 0, "max mutant-generator seats fanned out across the file's functions (0 = "+fmt.Sprint(advpool.DefaultMaxShards)+"). Bounds PARALLELISM only — every function is probed regardless; --n-mutants is the PER-SHARD budget")
	shadow := registerShadowSeatFlags(fs, shadowSeatHelp{
		model:       "challenger model that attacks every region a SECOND time for a region-controlled head-to-head. OFF unless named. Recorded for comparison — NEVER gates the verdict",
		pool:        "a comma-separated POOL of challenger generator models; each run DRAWS one by Thompson sampling over the scorecard's record for the audited file's language (--lang, or detected from --code), and the record says which, with every member's posterior. Every member is checked for a credential before the draw. Mutually exclusive with --shadow-model. OFF unless named; NEVER gates the verdict",
		writerModel: "challenger WRITER model that authors a second suite against the SAME mutant set for a mutant-controlled head-to-head. OFF unless named. Recorded for correlation — NEVER gates the verdict",
		writerPool:  "a comma-separated POOL of challenger WRITER models, drawn per run exactly as --shadow-pool is. Mutually exclusive with --shadow-writer-model. OFF unless named; NEVER gates the verdict",
		seed:        shadowSeedReplayHelp,
	})
	modelsPool := registerModelsFlags(fs, "a comma-separated `POOL` of models you name; corral proposes which of them seats the mutant-generator, test-writer and test-critic for this file, ranked by the recorded evidence for its language (--lang, or detected from --code), prints that plan, and nothing runs until you accept it on a terminal. With no terminal it prints the equivalent seat flags, audits nothing and exits 0, so a pipeline must pass the seat flags itself. A pool is not a default: a seat you also name by its own flag is pinned, and a seat no member qualifies for is refused, never filled from outside the pool")
	writerModeFlag := fs.String("writer-mode", "", "how the test-writer attacks this file's survivors: `per-survivor` (the default) makes ONE call per survivor — each carrying the file once as a cacheable shared prefix plus that survivor's diff, each repaired on its own budget and each PROVEN ALONE against its own mutant — or `batched`, the original shape: one call carrying every survivor, one repair budget, one proof pass over all of them. Nothing measured changes between them (a survivor is proven iff an authored test kills it alone and passes on the original, either way); what changes is that one unbuildable test no longer spends the whole file's retries and takes every other survivor down with it. Each survivor's proof in per-survivor mode runs its OWN compliant baseline (a compliant pass plus a canary, per seat), so a file with N survivors pays N baselines where batched paid one: on a repo whose suite takes a minute, prefer --writer-mode batched or expect N baselines' worth of wall clock.")
	matrixFlag := fs.Bool("matrix", false, "opt into the tests×mutants matrix: after the primary pass, re-score EVERY dev test ALONE against the run's mutants — a per-test adequacy readout + a delete-candidate list, instead of one dev-suite-wide number. COSTLY: T tests × M mutants extra jail runs (T×M, on top of the primary pass), so leave off by default on a big suite")
	var localEndpointFlag stringSlice
	fs.Var(&localEndpointFlag, "local-endpoint", "place a LOCAL seat on a specific ollama daemon, as <role>=<url> (repeatable; e.g. test-writer=http://localhost:11436). A daemon is pinned to a GPU by its own environment (HIP_VISIBLE_DEVICES / CUDA_VISIBLE_DEVICES), so this is how two models occupy two cards at once — corral selects the DAEMON, never the device. Without it every local seat shares OLLAMA_URL, one card and one VRAM budget. Roles: mutant-generator, test-writer, test-critic, mutant-generator-shadow, test-writer-shadow. An unknown role, a duplicate role, a non-absolute url, or an endpoint on a seat holding a CLOUD model is refused rather than ignored")

	priorFlag := fs.String("prior", "", "what earlier runs already tried, so this run plants DIFFERENT faults: a corral-mutants document (see --record-mutants), a ledger directory (`.corral/ledger`, the record every --repo run and review writes), or a directory holding any number of corral-mutants documents — a document brings the hunks, a ledger the outcomes, merged per edit. Applied only to a file whose bytes are EXACTLY what the prior was recorded against; a file the prior knows under other bytes gets none, and the report says so. A run handed a prior sits a different exam from one without — the verdict, the ledger and the signed statement carry priorsApplied and the prior's digest, and the digest is in the cache key, so a repeat audit never reads as the tests changing when only the exam did")
	mutantsFlag := fs.String("mutants", "", "REPLAY a recorded mutant set (see --record-mutants) instead of generating one: --code is graded against exactly the mutants recorded for it, and no mutant-generator model call is made. Refused (exit 2) if the file is absent from the set or its bytes have changed since it was recorded — a mutant is a single-point edit of specific bytes, and re-applying it to different ones grades an exam nobody wrote. Reads a corral-mutants-2 document, or an older corral-mutants-1 one, whose whole-file mutants still replay byte-for-byte.")
	var mutantsFromFlag stringSlice
	fs.Var(&mutantsFromFlag, "mutants-from", mutantsFromHelp())
	toolSeedFlag := fs.String("tool-sample-seed", "", toolSampleSeedHelp)
	recordMutantsFlag := fs.String("record-mutants", "", "write the mutants this run actually GRADED to this file, as a replayable corral-mutants-2 document — each mutant its SEARCH/REPLACE hunk, tied to the sha256 of the source it is an edit of. Mutants are authored by a model, so an ordinary run re-draws the exam every time; pin the set and a later comparison measures the thing you changed instead of generator variance. Written even when the verdict is needs-review. A v2 document re-recorded from a --mutants replay of an older corral-mutants-1 set contains that set's WHOLE-FILE entries, not hunks — the run graded what was recorded, and re-recording it does not manufacture anchors it never had")
	var bindDirFlag stringSlice
	fs.Var(&bindDirFlag, "bind-dir", "extra repo-relative dependency dir to mount read-only into the jail instead of copying it into the workspace (repeatable; node_modules/vendor/.venv/venv/.bundle are auto-detected) — --repo-dir mode only")
	ledgerFlag := fs.String("ledger", "", "ALSO write this run's ledger entry to this ledger DIRECTORY, beside the machine ledger (the state directory's ledger, see corral state paths; override CORRALAI_MACHINE_LEDGER) every --local run writes to. Refused inside --repo-dir: --local never writes into the checkout. One signed, hash-linked entry per run; corral verify --ledger <dir> walks the chain")
	noLedgerFlag := fs.Bool("no-ledger", false, "write no entry to the machine ledger (an explicit --ledger is still written)")
	noBindDepsFlag := fs.Bool("no-bind-deps", false, "copy dependency dirs into the jail workspace instead of bind-mounting them read-only (the pre-bind behavior; subject to the seed limit, --seed-limit)")
	seedLimitFlag := fs.Int("seed-limit", 0, seedLimitHelp+". --repo-dir mode only")
	if err := fs.Parse(flagArgs); err != nil {
		return flagParseExit(err)
	}

	// Validated here, before anything is spent: the mode changes how many
	// model calls a run makes and what its verdict discloses, so a typo must
	// exit 2 rather than quietly take the default and hand back a different
	// measurement than the one that was asked for.
	writerMode, wmErr := advpool.ResolveWriterMode(*writerModeFlag)
	if wmErr != nil {
		fmt.Fprintf(stderr, "%s: %v\n", "corral certify --local", wmErr)
		return 2
	}
	if *runnerFlag != "" {
		if err := lang.CheckRunnerID(*runnerFlag); err != nil {
			fmt.Fprintf(stderr, "corral certify --local: %v\n", err)
			return 2
		}
	}
	// --mutants-from and --mutant-model off, checked against each other and
	// against --mutants before anything is read or spent.
	toolSources, tsErr := resolveMutantsFrom(mutantsFromFlags{
		values: mutantsFromFlag, seed: *toolSeedFlag, mutantModel: *mutantModel, replay: *mutantsFlag,
	}, stdout)
	if tsErr != nil {
		fmt.Fprintf(stderr, "corral certify --local: %v\n", tsErr)
		return 2
	}
	// The ledger entry is signed at the END of the run; a signer that cannot
	// be used (an unknown CORRALAI_LEDGER_SIGNER, keyless with no OIDC token)
	// is refused now, before anything is spent — as certify --repo does.
	if !*noLedgerFlag || strings.TrimSpace(*ledgerFlag) != "" {
		if err := preflightLedgerSigner(); err != nil {
			fmt.Fprintf(stderr, "corral certify --local: the ledger signer cannot be used: %v — nothing was spent\n", err)
			return 2
		}
	}

	// The shadow draw happens HERE, before the registry resolves any seat, so
	// the drawn member — as typed — is resolved exactly like a named one.
	pooled := strings.TrimSpace(*shadow.pool) != "" || strings.TrimSpace(*shadow.writerPool) != ""
	// --models reads the evidence for the same language the draw reads.
	modelsGiven := modelsPool.pool != nil
	drawLang := strings.TrimSpace(*langFlag)
	if drawLang != "" && (pooled || modelsGiven) {
		// Refused HERE, before the draw reads the store: an unknown name
		// would otherwise print a measured "0 row(s)" for a language corral
		// does not have, and only then be refused below.
		if _, ok := lang.ByName(drawLang); !ok {
			fmt.Fprintf(stderr, "corral certify --local: unknown --lang %q\n", drawLang)
			return 2
		}
	}
	if drawLang == "" {
		if p, ok := lang.Detect(*codePath); ok {
			drawLang = p.Name()
		}
	}
	if drawLang == "" && pooled {
		// Can precede the --code-required refusal, so it names both fixes.
		fmt.Fprintln(stderr, "corral certify --local: a shadow pool reads history for the audited file's language, and it cannot be detected — pass --lang (or --code)")
		return 2
	}
	if drawLang == "" && modelsGiven {
		fmt.Fprintln(stderr, "corral certify --local: --models ranks evidence for the audited file's language, and it cannot be detected — pass --lang (or --code)")
		return 2
	}
	// Every refusal a flag alone decides comes BEFORE --models asks anything:
	// an operator must never accept a lineup for a run that was always going
	// to be refused. They also precede the shadow draw and seat resolution,
	// which read stores and a daemon; checking the command line first is the
	// cheaper order. certify --repo keeps the same rule, with its walk
	// between its flag refusals and its question, because the walk is what
	// tells it the scan's language.
	//
	// --local-endpoint placements are parsed BEFORE the seats resolve: a
	// placement is itself a declared source for a seat with a bare local name.
	localEndpoints, lerr := parseLocalEndpoints(localEndpointFlag)
	if lerr != nil {
		fmt.Fprintf(stderr, "corral certify --local: %v\n", lerr)
		return 2
	}
	if strings.TrimSpace(*codePath) == "" {
		fmt.Fprintln(stderr, "corral certify --local: --code is required")
		return 2
	}
	if strings.TrimSpace(*goal) == "" {
		fmt.Fprintln(stderr, "corral certify --local: --goal is required")
		return 2
	}
	// The subject is a pair. A --repo with a commit taken from --repo-dir's
	// HEAD (or the reverse) would sign "X@<a commit of some other repository>",
	// a statement about a revision that never existed. Refused before any jail,
	// store or spend, like the other flag refusals above.
	if _, _, _, err := resolveSubject(*repoFlag, *commitFlag, *repoDirFlag); err != nil {
		fmt.Fprintf(stderr, "corral certify --local: %v\n", err)
		return 2
	}
	// --bind-dir/--no-bind-deps only apply to --repo-dir mode: loadRepoFiles
	// (the only thing that reads them) is never called for a single-file
	// --code path. Without --repo-dir they'd be silently unread — refuse
	// loudly instead so an operator's misplaced flag doesn't look like a
	// no-op.
	if strings.TrimSpace(*repoDirFlag) == "" && (len(bindDirFlag) > 0 || *noBindDepsFlag) {
		fmt.Fprintln(stderr, "corral certify --local: --bind-dir/--no-bind-deps require --repo-dir (they configure how the cloned tree is seeded into the jail; a single --code file has no dependency dirs to bind or copy)")
		return 2
	}
	// --seed-limit bounds the tree --repo-dir seeds; a single --code file
	// seeds no tree, so without --repo-dir it would be silently unread.
	if strings.TrimSpace(*repoDirFlag) == "" && flagWasSet(fs, "seed-limit") {
		fmt.Fprintln(stderr, "corral certify --local: --seed-limit requires --repo-dir (it bounds the repository text seeded into the jail; a single --code file seeds no repository)")
		return 2
	}
	seedLimit, slerr := resolveSeedLimit(fs, *seedLimitFlag)
	if slerr != nil {
		fmt.Fprintf(stderr, "corral certify --local: %v\n", slerr)
		return 2
	}
	// --bind-dir asks to BIND a dir read-only; --no-bind-deps asks to COPY every
	// dep dir instead. Together they contradict: --no-bind-deps would silently
	// win and copy the explicitly-requested --bind-dir target. Refuse the
	// contradiction rather than do the opposite of one flag quietly.
	if len(bindDirFlag) > 0 && *noBindDepsFlag {
		fmt.Fprintln(stderr, "corral certify --local: --bind-dir and --no-bind-deps conflict (--bind-dir binds a dir read-only; --no-bind-deps copies all dep dirs — pick one)")
		return 2
	}
	// Refused before any jail, store or spend, like the flag refusals above:
	// an entry the run could only place inside the checkout is a write into
	// the checkout, which --local never makes.
	if l := strings.TrimSpace(*ledgerFlag); l != "" && ledgerInsideCheckout(l, strings.TrimSpace(*repoDirFlag)) {
		fmt.Fprintf(stderr, "corral certify --local: --ledger %s is inside --repo-dir %s — --local never writes into the checkout; name a directory outside it\n", l, *repoDirFlag)
		return 2
	}
	// --models proposes the seats HERE: after every flag refusal and before
	// the shadow draw (which reads the primary writer and generator) and the
	// seat resolution, so a proposed member is drawn against and resolved
	// exactly as the same model typed into its flag would be. The flags the
	// operator did type are pins.
	seatDeps := doorPoolDeps(stdout, stderr)
	seatDeps.placed = localEndpoints
	seatDeps.sampler = hostSampler
	seating, poolExit, poolDone := seatFromPool(context.Background(), "corral certify --local", *repoDirFlag, drawLang, "", modelsPool, []poolRole{
		{role: advpool.RoleMutantGenerator, val: mutantModel},
		{role: advpool.RoleTestWriter, val: writerModel},
		{role: advpool.RoleTestCritic, val: criticModel},
	}, seatDeps)
	if poolDone {
		return poolExit
	}
	// The bug-catching scorecard store: a --local run's per-seat metrics
	// (including the shadow head-to-head) persist next to the signed build
	// ledger and feed the same `corral scorecard` surface the daemon's runs feed.
	bugCatchDBPath, pathErr := statedir.PathForWrite(statedir.BugCatchDB)
	if pathErr != nil {
		fmt.Fprintln(stderr, "corral certify --local:", pathErr)
		return 2
	}
	shadowSels, drawErr := drawShadowSeats("corral certify --local", *repoDirFlag, drawLang, shadow,
		map[string]string{advpool.RoleMutantGenerator: *mutantModel, advpool.RoleTestWriter: *writerModel},
		bugCatchDBPath, stderr)
	if drawErr != nil {
		fmt.Fprintf(stderr, "corral certify --local: %v\n", drawErr)
		return 2
	}

	// Every seat resolves ONCE, here (docs/design/model-registry.md): a
	// declared alias becomes its concrete model before anything else reads the
	// value, and each seat's provider, wire and endpoint are decided in one
	// stated order (resolveSeats) so no later door re-guesses them from the
	// model's name. A registry entry places its local seat on its own daemon;
	// an explicit --local-endpoint overrides it. With no registry, this
	// changes only what a bare name that no source serves does: it refuses.
	//
	// context.Background(): no cancellable context exists yet — the SIGINT
	// handler (auditContext) is installed after the preflight, so an
	// interrupt before this point has nothing to unwind. The one network call
	// (listing OLLAMA_URL's daemon) has its own 10s bound.
	seats, regErr := resolveSeatsPlaced(context.Background(), "corral certify --local", *repoDirFlag,
		certifySeats(nil, mutantModel, writerModel, criticModel, shadow.model, shadow.writerModel), localEndpoints, stderr)
	if regErr != nil {
		fmt.Fprintf(stderr, "corral certify --local: %v\n", regErr)
		return 2
	}

	// --record: collect the run into a replayable tape. The sink is the driver's
	// EventSink (pool reasoning beats) and is also fed the task lifecycle +
	// findings from the drive loop, so one ordered stream is the tape.
	// The sink now exists on EVERY run, not only under --record: it is what
	// feeds the live progress echo. Without it a run printed four lines and
	// then went silent for minutes while eight seats worked, which reads as a
	// hang rather than as work. The tape is still only WRITTEN when --record
	// asks for one.
	rec := &recordSink{}
	if !*quietFlag {
		rec.live = stderr
	}
	// --record-stream: open the live event stream BEFORE any work starts, so a
	// watcher attached at t=0 sees the first beat. Truncated rather than
	// appended: a stream is one run's, and silently continuing a previous run's
	// file would hand a watcher two interleaved timelines.
	if p := strings.TrimSpace(*recordStreamFlag); p != "" {
		f, ferr := os.Create(p) // #nosec G304 -- operator-supplied output path, same contract as --record
		if ferr != nil {
			fmt.Fprintf(stderr, "corral certify --local: --record-stream %s: %v\n", p, ferr)
			return 2
		}
		defer func() { _ = f.Close() }()
		rec.stream = f
	}

	// The persistent build ledger + signing key `corral certify`/`corral certify
	// verify`/`corral certify pubkey` use, so a --local verdict is signed by the
	// user's own key and lands in the same offline-verifiable ledger. Opened
	// LAZILY, by auditOneFile, at exactly the point the pre-extraction code
	// opened it: every cheap validation (unknown --lang, absent toolchain,
	// collapsed decorrelation, missing provider key) must still fail fast
	// WITHOUT creating a DuckDB file. The handles are captured here because
	// --out below reads the signed record back out of the same store.
	var bs *buildstore.Store
	var key ed25519.PrivateKey
	defer func() {
		if bs != nil {
			bs.Close()
		}
	}()
	openStore := func() (*buildstore.Store, ed25519.PrivateKey, error) {
		// The SAME signed build-record ledger `corral certify` writes to and
		// `corral certify verify` reads from.
		buildPath, err := statedir.PathForWrite(statedir.BuildDB)
		if err != nil {
			return nil, nil, err
		}
		st, err := buildstore.Open(buildPath)
		if err != nil {
			return nil, nil, fmt.Errorf("opening build ledger: %w", err)
		}
		k, err := loadLocalCertifyKey()
		if err != nil {
			st.Close()
			return nil, nil, fmt.Errorf("loading signing key: %w", err)
		}
		bs, key = st, k
		return st, k, nil
	}

	// --mutants: read and CHECKED before the audit starts, against the exact
	// bytes about to be graded. The check is the whole point — a mutant is a
	// single-point edit of specific source, so replaying it against anything
	// else grades an exam nobody wrote and nobody reviewed.
	// --prior: loaded once, resolved per file against its bytes in
	// newAuditRunSpec. A path that cannot be read refuses the run up front —
	// a prior that quietly failed to load would be a run that sat the
	// unprimed exam while its operator believed otherwise.
	var loadedPrior *prior.Prior
	if p := strings.TrimSpace(*priorFlag); p != "" {
		lp, perr := prior.Load(p)
		if perr != nil {
			fmt.Fprintf(stderr, "corral certify --local: --prior: %v\n", perr)
			return 2
		}
		loadedPrior = lp
	}
	var presetMutants []adequacy.Mutant
	var mutantsFromSHA string
	if p := strings.TrimSpace(*mutantsFlag); p != "" {
		set, serr := adequacy.ReadMutantSet(p)
		if serr != nil {
			fmt.Fprintf(stderr, "corral certify --local: %v\n", serr)
			return 2
		}
		// The lookup key is the SAME codeKey the recorder writes under — see
		// localMutantSetKey. Keying on the raw --code string instead made a
		// run unable to replay its own recording whenever --code carried a
		// directory component.
		setKey, srcPath := localMutantSetKey(*repoDirFlag, *codePath)
		src, rerr := os.ReadFile(srcPath) // #nosec G304 -- the file this run was asked to audit
		if rerr != nil {
			fmt.Fprintf(stderr, "corral certify --local: --mutants: reading %s to check it against the recorded set: %v\n", *codePath, rerr)
			return 2
		}
		ms, merr := set.MutantsFor(setKey, string(src))
		if merr != nil {
			fmt.Fprintf(stderr, "corral certify --local: --mutants: %v\n", merr)
			return 2
		}
		presetMutants = ms
		// The exam's identity on the ledger row, hashed the way a repo scan
		// hashes its --mutants document.
		sum, herr := fileSHA256(p)
		if herr != nil {
			fmt.Fprintf(stderr, "corral certify --local: hashing --mutants %s: %v\n", p, herr)
			return 2
		}
		mutantsFromSHA = sum
		fmt.Fprintf(stdout, "replaying %d recorded mutant(s) for %s from %s — no mutant-generator model call will be made\n", len(ms), setKey, p)
	}

	// --mutants-from: the report must cover the file this run audits, and a
	// tool-only run must have something in it to grade. Both are refused
	// here, before the jail, a store or a model is touched, against the same
	// key and bytes the audit will use.
	if len(toolSources) > 0 {
		toolKey, toolPath := localMutantSetKey(*repoDirFlag, *codePath)
		if err := toolSources.checkCoversSome([]string{toolKey}); err != nil {
			fmt.Fprintf(stderr, "corral certify --local: %v\n", err)
			return 2
		}
		if toolSources.toolOnly() {
			src, rerr := os.ReadFile(toolPath) // #nosec G304 -- the file this run was asked to audit
			if rerr != nil {
				fmt.Fprintf(stderr, "corral certify --local: --mutants-from: reading %s: %v\n", *codePath, rerr)
				return 2
			}
			pre, nerr := toolSources.preCheck(toolKey, src)
			if nerr != nil {
				fmt.Fprintf(stderr, "corral certify --local: %v\n", nerr)
				return 2
			}
			if none, said := nothingToGrade(pre); none != "" {
				fmt.Fprintf(stderr, "corral certify --local: COULD-NOT-GRADE: --mutant-model off makes the tool the only mutant source, and %s — nothing was spent\n", said)
				return 2
			}
		}
	}

	// --record-mutants: flushed after the run on EVERY exit path below, a
	// needs-review verdict included. A red run's exam is the one most worth
	// being able to reproduce.
	// The recorder exists on EVERY run, as it does on a repo scan: its hunks
	// are the code on the ledger entry's mutant rows (stampHunks), and
	// --record-mutants decides only whether the set is ALSO written to a file.
	rc := newMutantSetRecorder()
	mutantSink := rc.sink
	// seedSkipped is what the jail's copy left out as not text, handed back
	// by the audit (localAuditInput.seedSink) for the ledger entry.
	var seedSkipped []seedSkip
	// runCache is what the jail wiring decided about a shared tool cache
	// (localAuditInput.runCache), for the file row of the ledger entry.
	runCache := new(string)
	// capFloor is where the file's per-mutant cap took its floor from
	// (localAuditInput.capFloor), for the same row.
	capFloor := new(string)
	// toolCounts is the file's account of --mutants-from's report, handed
	// back by the audit (localAuditInput.toolSink) for the scan row.
	var toolCounts []ledger.ToolMutantCounts
	// interruptRefused: the run was stopped and refused its record, so the
	// mutant set — partial, or empty — is not written either.
	interruptRefused := false
	if p := strings.TrimSpace(*recordMutantsFlag); p != "" {
		defer func() {
			if interruptRefused {
				fmt.Fprintln(stderr, "corral certify --local: --record-mutants not written — the run was interrupted")
				return
			}
			n, werr := rc.write(p)
			if werr != nil {
				fmt.Fprintf(stderr, "corral certify --local: --record-mutants NOT written: %v\n", werr)
				return
			}
			// 0/0: `certify --local` audits one file and has no verdict
			// cache, so there is no denominator or cache-hit count to
			// disclose — see mutantSetRecorder.report.
			rc.report(stdout, p, n, 0, 0)
		}()
	}

	// The critic-accuracy and writer-seat correlation stores sit beside the
	// signed build ledger and feed `corral criticscore` / `corral scorecard`,
	// the surfaces the daemon's runs feed.
	criticScoreDBPath, pathErr := statedir.PathForWrite(statedir.CriticScoreDB)
	if pathErr != nil {
		fmt.Fprintln(stderr, "corral certify --local:", pathErr)
		return 2
	}
	mutantAttemptsDBPath, pathErr := statedir.PathForWrite(statedir.MutantAttemptsDB)
	if pathErr != nil {
		fmt.Fprintln(stderr, "corral certify --local:", pathErr)
		return 2
	}

	auditCtx, stopSignals := auditContext(stderr)
	defer stopSignals()

	// The run's subject, how it was established, and whether the checkout
	// has changes its commit lacks — all decided ONCE, here, before the audit
	// starts, and handed to everything downstream. The signed verdict, the
	// build record, the scorecard rows and the ledger entry therefore name
	// one revision: the entry used to re-ask git for HEAD after the run, so
	// an operator who committed during a long audit got an entry naming the
	// new HEAD around a verdict signed for the old one (final whole-branch
	// review, 2026-10-20). resolveSubject already refused a half-typed pair
	// above, so its error cannot occur here.
	//
	// An unattributed run (corral demo) is not a project's record and asks git
	// nothing: subject "", identity "none", and an unknown tree (nil), never a
	// dirty bit about a repository it did not audit.
	subjectRepo, subjectCommit, subjectIdentity := "", "", subjectIdentityNone
	var auditedTreeDirty *bool
	if !unattributed {
		subjectRepo, subjectCommit, subjectIdentity, _ = resolveSubject(*repoFlag, *commitFlag, *repoDirFlag)
		// Against the commit the run RECORDS (treeDirtyAt): a typed --commit
		// that is not HEAD leaves the tree unknown.
		auditedTreeDirty = treeDirtyAt(*repoDirFlag, subjectCommit)
	}
	// What the finished run measured about its seats, for the ledger entry.
	var measured advpool.RunTelemetry

	in := localAuditInput{
		unattributed: unattributed,
		repoDir:      strings.TrimSpace(*repoDirFlag), codePath: *codePath,
		testPath: strings.TrimSpace(*testPath), goal: strings.TrimSpace(*goal),
		lang: strings.TrimSpace(*langFlag),

		swarm: *swarmFlag, mutantTimeout: *testTimeout, timeout: *timeout,
		noFailFast: *noFailFast,
		runner:     *runnerFlag,
		poll:       *poll, nMutants: *nMutants, maxShards: *maxShardsFlag,

		writerModel: *writerModel, criticModel: *criticModel,
		mutantModel: *mutantModel, shadowModel: *shadow.model,
		shadowWriterModel: *shadow.writerModel,
		shadowSelection:   shadowSels,
		seats:             seats,
		seating:           seating,
		writerMode:        writerMode,

		jail: *jailFlag, checkArgv: checkArgv,
		tokenBudget: agentbackend.NewTokenBudget(*maxTokensFlag),
		bindDirs:    bindDirFlag, noBindDeps: *noBindDepsFlag,
		seedLimit: seedLimit,

		repo: subjectRepo, commit: subjectCommit, subjectResolved: true,

		presetMutants: presetMutants, mutantSink: mutantSink,
		toolSources: toolSources,
		seedSink:    func(s []seedSkip) { seedSkipped = s },
		runCache:    runCache,
		capFloor:    capFloor,
		toolSink:    func(c ledger.ToolMutantCounts) { toolCounts = append(toolCounts, c) },
		prior:       loadedPrior,

		matrix: *matrixFlag, record: rec, bugCatchDB: bugCatchDBPath, criticScoreDB: criticScoreDBPath,
		mutantAttemptsDB: mutantAttemptsDBPath,
		openStore:        openStore,
		telemetry:        func(t advpool.RunTelemetry) { measured = t },
		stdout:           stdout, stderr: stderr,
	}
	verdict, err := auditOneFile(auditCtx, in)
	if localInterruptRefuses(err, &verdict) {
		interruptRefused = true
		return refuseInterrupted(stderr, "corral certify --local")
	}
	if operatorInterrupted(err) {
		// Signed before the signal landed: the run is complete and recorded,
		// and is reported as such.
		fmt.Fprintf(stderr, "corral certify --local: interrupted after the verdict was signed (record %d) — the run is complete and recorded\n", verdict.RecordID)
	}
	if err != nil {
		fmt.Fprintf(stderr, "corral certify --local: %v\n", err)
		if isAuditUsageError(err) {
			return 2
		}
		return 1
	}

	// The ledger entry: built here, after auditOneFile set verdict.ModelCalls,
	// so the entry carries the calls and the header's token totals. To the
	// machine ledger by default, never into the checkout; fail-open — see
	// writeLocalLedgerEntries.
	if b, berr := localEntryBundle(in, verdict, measured, startedAt, localRunFacts{
		treeDirty: auditedTreeDirty, repoIdentity: subjectIdentity,
		mutantsFrom: mutantsFromSHA, recorder: rc,
		sandbox:     localSandboxIdentity(*jailFlag, stderr),
		seedSkipped: seedSkippedJSON(seedSkipped),
		toolMutants: toolMutantsJSON(toolCounts),
		host:        hostSampler.Stop(),
		planWait:    seating.PlanWait,
	}); berr != nil {
		fmt.Fprintf(stderr, "corral certify --local: no ledger entry written: %v\n", berr)
	} else {
		writeLocalLedgerEntries(b, *ledgerFlag, *noLedgerFlag, in.repoDir, stdout, stderr)
	}

	// --out writes the signed record as a self-contained file the user can
	// re-verify offline. A --local record is signed by the user's OWN key but
	// never publicly witnessed (Witness is nil), so the verify hint carries
	// --allow-unanchored — an honest "signed by you, not third-party anchored"
	// claim, not a silent omission.
	// bs/key are non-nil whenever auditOneFile returned a verdict (it opens the
	// ledger before it drives the run); the nil guard is belt-and-braces so a
	// future unsigned --local mode degrades to "no record file" rather than a
	// panic.
	if out := strings.TrimSpace(*outFlag); out != "" && bs != nil {
		if err := writeLocalRecordFile(out, bs, key, verdict); err != nil {
			// Non-fatal: the verdict already printed and is signed in the ledger.
			fmt.Fprintf(stderr, "corral certify --local: writing --out %s: %v\n", out, err)
		} else {
			pubHex := hex.EncodeToString(key.Public().(ed25519.PublicKey))
			fmt.Fprintf(stdout, "\nwrote signed record to %s — re-verify offline:\n  corral certify verify %s --pubkey %s --allow-unanchored\n", out, out, pubHex)
		}
	}

	// --record: flush the replayable tape.
	if out := strings.TrimSpace(*recordFlag); out != "" && rec != nil {
		if err := rec.writeTape(out); err != nil {
			fmt.Fprintf(stderr, "corral certify --local: writing --record %s: %v\n", out, err)
		} else {
			fmt.Fprintf(stdout, "\nwrote a replayable tape (%d beats) to %s\n", len(rec.events), out)
		}
	}

	if verdict.Status == advpool.StatusCertified {
		return 0
	}
	return 3
}

// localAuditInput is everything ONE file's adversarial audit needs. It is the
// seam between a driver (the --local CLI, the --repo scan, and later a hosted
// service) and the audit itself: every caller resolves these inputs its own
// way, and they all share one implementation of the run.
//
// Zero values are the documented defaults throughout (see auditOneFile), so a
// caller only sets what it actually knows.
type localAuditInput struct {
	// toolProbe answers each agent seat's tool and version ONCE per scan
	// (seatToolProbe); nil probes each time it is asked, which is right for
	// a single-file run.
	toolProbe *seatToolProbe
	// The subject. repoDir empty = single-file mode (codePath/testPath are
	// filesystem paths); non-empty = repo-aware mode (they are repo-relative,
	// the whole tree is seeded into the jail). testPath empty = the language
	// plugin's sibling convention. lang empty = detect from codePath.
	repoDir  string
	codePath string
	testPath string
	goal     string
	lang     string

	// Budgets. Zero means the stock default for each.
	swarm int
	// mutantConcurrency scores this many mutants at once within ONE file.
	// Zero/1 is strictly sequential — today's behavior for every caller that
	// does not set it. On the bwrap-jail substrate it is that many disposable
	// jails; on the WORKSPACE substrate it is that many private trees in an
	// adequacy.WorkspacePool (it used to be pinned to 1 there, because a bare
	// WorkspaceRunner mutates one checkout in place, unsynchronized — the pool
	// is what removed the shared tree). resolveMutantConcurrency is the single
	// place that number is decided; the pool's own probe is what may still
	// reduce it, per file, to a number the suite can actually survive.
	mutantConcurrency int
	// noFailFast turns OFF the per-mutant stop-at-first-failure flag — see
	// noFailFastHelp for what that costs. False (the default) lets a killed
	// mutant stop at the one failing test that killed it.
	noFailFast    bool
	mutantTimeout time.Duration
	timeout       time.Duration
	poll          time.Duration
	nMutants      int
	maxShards     int

	// Role models. Empty means this file's stock default.
	writerModel, criticModel, mutantModel, shadowModel string
	shadowWriterModel                                  string

	// shadowSelection is the pool draw that filled a challenger seat (empty
	// when every challenger was named or off), carried onto the RunSpec so the
	// verdict and the signed record say which member ran and why.
	shadowSelection []shadowpool.Selection

	// seating is how --models chose each seat and what the ranking read
	// (seatFromPool), carried onto the RunSpec so the verdict, and from it
	// the ledger row, records it. Zero when --models was not given: every
	// seat was named by flag, and nothing is recorded.
	seating poolSeating

	// seats is every seat of this invocation, resolved once (resolveSeats):
	// the provider, wire, endpoint and key each model is served by. Provider
	// feeds the decorrelation DISCLOSURE (decorrelation still refuses on the
	// model name alone); the rest is what localChatterFor builds the
	// backends from. A seat's --local-endpoint placement is already folded in.
	// A role with a model but no seat here is refused by resolveAuditRoles.
	seats seatSet

	// writerMode is the resolved --writer-mode: how the writer seat attacks
	// this file's survivors. Already validated by ResolveWriterMode at the
	// flag boundary, so it is one of the two canonical spellings by the time
	// it reaches here — never an operator's raw string.
	writerMode string

	// tokenBudget is the RUN-WIDE cap on model tokens (--max-tokens),
	// shared by every seat and, on a scan, every file; nil is no cap. See
	// agentbackend.TokenBudget.
	tokenBudget *agentbackend.TokenBudget

	// Jail + workspace. jail empty = auto-detect this OS's backend (never
	// unsandboxed). checkArgv is the project's own test command, required in
	// repo-aware mode.
	checkArgv  []string
	jail       string
	bindDirs   []string
	noBindDeps bool
	// seedLimit is the jail seed limit in bytes (--seed-limit,
	// resolveSeedLimit), handed to buildRepoSeed when the job builds its
	// own seed; a scan's shared seed was already built under the scan's.
	seedLimit int64
	// runner is the operator's --runner: the runner-table row behind
	// checkArgv when corral cannot read it (lang.Resolve). "" = detect.
	runner string

	// baseArgv is checkArgv BEFORE coverage-guided narrowing: the operator's
	// own `-- <cmd>` or the plugin's stock recursive command. It is what
	// RunSpec.TestCmd carries, because the narrowing happens downstream from
	// the run's Selection, once per pass: the driver runs advpool.DevCommand
	// for the dev pass (and the shadow pass), and the scorer's authoredCmd
	// adds the pool's own test — which no evidence run ever saw — for the
	// authored pass. Empty means "same as checkArgv" — the `--local` path,
	// which never narrows.
	baseArgv []string

	// selection is what the scan's one instrumented run decided for THIS
	// file: the tests that executed it, or a Fallback saying why the whole
	// suite must run instead. Zero on the `--local` path, which is exactly
	// the pre-selection behaviour.
	selection lang.Selection
	// selectionMap is the scan's test map selection was made from, carried
	// to the RunSpec and the scorer so every later command built from
	// selection names the same runner row and grain. Zero with selection.
	selectionMap testmap.Map

	// presetMutants REPLAYS a recorded mutant set for THIS file instead of
	// generating one: the run seeds no mutant-generator seat and grades the
	// dev suite against exactly these mutants. nil generates as before. The
	// caller is responsible for having proven these mutants are edits of the
	// bytes about to be audited — see adequacy.MutantSetFile.MutantsFor,
	// which is the only thing that can prove it.
	presetMutants []adequacy.Mutant
	// toolSources is --mutants-from: a mutation tool's report whose mutants
	// for THIS file are read, under the file's own budget, once its bytes
	// and budget are known (auditOneFile), and joined to the exam or made
	// the exam (toolFileMutants.apply). nil is a model-only run.
	toolSources toolSources
	// toolNote, when non-nil, is also handed the file's tool-mutants scan
	// line: a repo scan discards each file's stdout and prints progress
	// through its own note instead.
	toolNote func(line string)
	// toolSink, when non-nil, is handed the file's account of the tool's
	// report (the counts the scan line is rendered from) for the scan row's
	// ToolMutants. A repo scan collects every file's; --local its one.
	toolSink func(ledger.ToolMutantCounts)
	// prior, when non-nil, is what earlier runs tried (--prior); resolved
	// per file against ITS bytes in newAuditRunSpec — see internal/prior.
	prior *prior.Prior
	// priorNote is set by newAuditRunSpec when the prior knew this path only
	// under other bytes, so the report can say the prior was refused.
	priorNote string

	// mutantSink, when non-nil, is handed the mutants this file's dev pass
	// actually GRADED, once. It is how `--record-mutants` accumulates a
	// replayable set across a whole scan. nil records nothing.
	mutantSink func(codePath string, ms []adequacy.Mutant)

	// eventSink, when non-nil, is wired to the driver as its EventSink
	// instead of `record` — the `certify --repo` position (a scan-wide
	// scanEventSink, one adapter per file, see localExecutor.auditInputFor),
	// as distinct from `certify --local`'s `record` tape sink. The two are
	// mutually exclusive in practice: nil is every `--local` caller's
	// position, and `record` is nil on every `--repo` caller's.
	eventSink advpool.EventSink

	// concurrency, when non-nil, is where the workspace substrate RECORDS
	// what its concurrency probe decided for this file: how many private
	// trees the pool actually got, and why, if it was downgraded to one (see
	// adequacy.WorkspacePool.Probe). It is a pointer sink, not a value,
	// because this input is passed BY VALUE through every layer between the
	// scan and the pool — a value field would be written on a copy and the
	// answer would die there, which is the silently-discarded-measurement
	// shape this codebase keeps producing.
	//
	// nil records nothing, which is every caller that is not on the workspace
	// substrate: the jail builds no trees and has nothing to disclose.
	concurrency *adequacy.Disclosure

	// runCache, when non-nil, is where the jail wiring RECORDS whether this
	// file's grading runs share a tool cache (gradingRunCache.Record: "shared",
	// "unshared: <reason>", or ""). A pointer sink for the reason concurrency
	// is: the input travels by value, so a value field would be written on a
	// copy. It is NOT part of the verdict (the Verdict's shape is pinned to the
	// verdict cache's generation); it rides on the file's own result.
	runCache *string
	// capFloor, when non-nil, is where the jail wiring RECORDS where this
	// file's per-mutant time cap took its floor from (reposcan.FileResult.
	// CapFloor). A pointer sink for runCache's reason, and like it on the
	// file's own result, never the verdict.
	capFloor *string

	// selectionDuration is how long the SCAN's single instrumented coverage
	// run took (cmd/corral's collectSelection), handed down so this file's
	// RunSpec can carry it onto the verdict.
	//
	// Zero whenever no such run happened: `certify --local` runs no scan-wide
	// selection pass at all, and --whole-suite (or an unsupported language)
	// returns from collectSelection before it instruments anything. The
	// measurement is taken around the RUN, not around the call, precisely so
	// those cases record nothing — the ledger then stores NULL and the report
	// prints "—", rather than a near-zero that reads as a selection pass that
	// was free.
	selectionDuration time.Duration

	// pool, when non-nil, is where THIS file-job's workspace pool lives: the
	// first thing that needs it builds and probes it, everything after that
	// borrows the same one, and the CALLER (localExecutor.Execute) closes it
	// once the whole job is done. Nil means "build your own and own it",
	// which is `certify --local`'s position and every jail-substrate caller's.
	pool *workspacePool

	// substrate selects where the audit runs: "" or substrateJail (today's
	// behavior) builds and mutates inside the bwrap jail; substrateWorkspace
	// mutates repoDir in place and skips jail construction entirely — the
	// caller (an ephemeral CI runner) IS the isolation boundary.
	substrate string

	// seed, when non-nil, is a prebuilt repo workspace SHARED across a scan's
	// jobs (see seedCache): jail prep is per-repo-and-language work, not
	// per-file work, and building it here would repeat the tree copy, the
	// vendoring and the tree walk twice for every audited file. Nil (the
	// `certify --local` position) means this run builds — and owns — its own.
	seed *repoSeed
	// seedSink, when non-nil, is handed what the jail's copy left out as not
	// text, once the run has its seed: certify --local records it on its
	// ledger entry (a repo scan reads its seedCache instead).
	seedSink func([]seedSkip)

	// iso, when non-nil, is a pre-resolved sandbox shared across a scan's
	// jobs. Resolving probes the backend, which is a scan-wide constant —
	// doing it per file re-probes bwrap once per audited file. Nil means
	// resolve one here, which is the `certify --local` path.
	iso sandbox.Isolator

	// The signed subject's identity. Empty is derived from git on --repo-dir (localSubject), else left empty.
	repo, commit string
	// subjectResolved says repo and commit are ALREADY the subject, decided by
	// the caller once for every file it audits — the repo scan's position: its
	// subject is resolveRepoName and the HEAD it read before the fan-out, and
	// every file's verdict must name that same subject, not one each audit
	// re-derived. An empty commit is then a recorded fact (the tree has no
	// HEAD), not a half-typed --repo/--commit pair for resolveSubject to
	// refuse. `certify --local` takes the same position for its one file: it
	// resolves the subject before the audit starts (runCertifyLocalAs) and
	// hands it down, so the verdict and the ledger entry built after it name
	// one revision. False — repo and commit are the flags as typed, resolved
	// here — remains for callers that never write an entry (doctor).
	subjectResolved bool
	// unattributed says this run is not a project's record: its subject is
	// "" and its identity "none", and git is never asked (corral demo). It
	// outranks --repo/--commit only because the demo passes neither.
	unattributed bool

	// telemetry, when non-nil, becomes the driver's Telemetry callback: it
	// receives everything the finished run measured about its seats, with or
	// without a signed record. The repo scan sets one per file that writes
	// into that file's own result (localExecutor.Execute), so concurrent
	// audits never share a destination. nil delivers nothing.
	telemetry func(advpool.RunTelemetry)

	// Effects, all optional. A nil openStore means the verdict is NOT signed
	// (the repo scan's H1a position — signing is H1c); an empty bugCatchDB
	// means no scorecard feed; a nil record means no tape.
	//
	// openStore is a FUNCTION, not an open handle, so the ledger is created
	// only once a run is actually going to happen: every usage error above it
	// fails fast without touching the user's DuckDB file.
	matrix     bool
	record     *recordSink
	bugCatchDB string
	// criticScoreDB is the critic-accuracy store for this run. Same contract
	// as bugCatchDB: empty means no feed at all, which is what the repo scan
	// wants (N concurrent audits must not contend on one single-process
	// DuckDB file).
	criticScoreDB string
	// mutantAttemptsDB is the writer-seat correlation store for this run. Same
	// contract again: empty means no feed. The repo scan leaves it empty for
	// the DuckDB-contention reason; its --shadow-writer-model pair is recorded
	// as a per-file Jaccard/kappa on the scan ledger row instead (see
	// certify_repo_record.go), never as per-mutant attempt rows.
	mutantAttemptsDB string
	openStore        func() (*buildstore.Store, ed25519.PrivateKey, error)

	// Where the run's human-readable progress goes. nil = io.Discard (the
	// repo scan's position: N concurrent files would interleave into mush).
	stdout, stderr io.Writer

	// cmdName prefixes WARNINGS written straight to stderr (errors are
	// returned, and the caller prefixes those itself). Empty means `corral
	// certify --local`, which is what makes the extraction invisible to that
	// command's existing output.
	cmdName string
}

// localAuditError distinguishes a USAGE error (bad flags/inputs — the CLI's
// exit 2) from an internal failure (exit 1), so the extracted audit can keep
// the exit-code contract `certify --local` already has without printing
// anything itself.
type localAuditError struct {
	usage bool
	msg   string
	// causes are the error arguments the message was formatted from, kept so
	// errors.Is / errors.As see through the message: an interrupt, a
	// cancelled context or a typed refusal must survive being reported.
	causes []error
	// scanReason, when set, is the reposcan disposition this error deserves in
	// a whole-repo report — see ScanReason.
	scanReason string
	// recorded, when set, is msg as the RECORD may hold it (RecordedDetail):
	// msg is the terminal's and may name a host path the operator typed.
	recorded string
}

func (e localAuditError) Error() string { return e.msg }

// RecordedDetail implements reposcan.RecordedDetailer: recorded when set,
// else the first cause's own recorded text, else "" (no opinion, so the
// record holds Error() as it always has). A cause's text wins over msg
// because msg was formatted from it, terminal path and all.
func (e localAuditError) RecordedDetail() string {
	if strings.TrimSpace(e.recorded) != "" {
		return e.recorded
	}
	for _, c := range e.causes {
		var rd reposcan.RecordedDetailer
		if errors.As(c, &rd) {
			if s := strings.TrimSpace(rd.RecordedDetail()); s != "" {
				return s
			}
		}
	}
	return ""
}

// Unwrap exposes every error the message was built from.
func (e localAuditError) Unwrap() []error { return e.causes }

// errorArgs are the arguments that are errors, in order.
func errorArgs(a []any) []error {
	var out []error
	for _, v := range a {
		if err, ok := v.(error); ok {
			out = append(out, err)
		}
	}
	return out
}

// ScanReason implements reposcan.ReasonCarrier: a repo scan asks an executor
// error which disposition it deserves, so a precise refusal is not flattened
// into the catch-all executor-error. Empty means "no opinion".
func (e localAuditError) ScanReason() string { return e.scanReason }

func auditUsageErr(format string, a ...any) error {
	return localAuditError{usage: true, msg: fmt.Sprintf(format, a...), causes: errorArgs(a)}
}

// notCollectedAdvice is the refusal for a test command that would not run
// the authored test. It says what this file's audit did not do (no mutant, no
// test) and never that "nothing was spent": on certify --repo the file's goal
// was already derived, at a cost the run's cost line reports. It said
// "Nothing was spent" until ramsey/uuid (2026-11-15) printed it 25 times
// above a cost line of 78.1k tokens.
const notCollectedAdvice = "your test command would not run the test this audit writes, so it could not prove a gap even if it found one.\n" +
	"  corral writes its killing test beside your own, as: %s\n" +
	"  Your command does not collect that file — a command naming a single test file is the usual cause.\n" +
	"  Widen it to the directory or the runner's own discovery: `-- pytest tests/` rather than `-- pytest tests/test_one.py`;\n" +
	"  `-- npx jest tests/` rather than a single spec path.\n" +
	"  This is checked before any mutant is planted or test written for this file."

// notCollectedInlineAdvice is notCollectedAdvice for a test appended to the
// source itself: there is no file beside the developer's to collect, and the
// usual cause is a name filter that does not match corral's module.
const notCollectedInlineAdvice = "your test command would not run the test this audit writes, so it could not prove a gap even if it found one.\n" +
	"  corral's killing test is appended to %s itself, as a corral_tests module, and your command ran without running it.\n" +
	"  A test name filter in the command is the usual cause: run the crate's tests without one (`-- cargo test`, `-- cargo nextest run`).\n" +
	"  This is checked before any mutant is planted or test written for this file."

// preflightRefusal is the pre-flight's refusal for what the positive control
// saw (advpool.AuthoredTestReach), nil when it reached the authored test.
//
// Only a run that PASSED shows the command does not run the test: that is
// the "not collected" refusal (test-cmd-cannot-collect), with advice for
// where the test goes. A test appended to the source itself (an inline
// landing) is checked by seeing corral's always-failing test fail by name,
// so it has three more outcomes, each refused for what it is: a runner
// whose failures corral cannot read, a timeout, and a failure that did not
// name that test (a build error, another test's failure). They were all
// refused as "not collected", with "corral writes its killing test beside
// your own … `-- pytest tests/`" printed for a Rust file and
// test-cmd-cannot-collect recorded in the signed rows.
func preflightRefusal(r advpool.Reach, landing advpool.AuthoredLanding, codePath, devTestPath string) error {
	switch r.Outcome {
	case advpool.ReachReached:
		return nil
	case advpool.ReachRunPassed:
		if landing.Inline(codePath) {
			return auditNotCollectedErr(notCollectedInlineAdvice, codePath)
		}
		return auditNotCollectedErr(notCollectedAdvice, advpool.AuthoredTestPathFor(landing, codePath, devTestPath))
	case advpool.ReachRunnerUnreadable:
		return localAuditError{usage: true, scanReason: reposcan.ReasonTestCmdFailuresUnreadable, msg: fmt.Sprintf(
			"corral's killing test is appended to %s itself, and to know your test command runs it corral must see its always-failing test fail by name: %s.\n"+
				"  Give the runner itself (`-- cargo test`, `-- cargo nextest run`) rather than a wrapper.\n"+
				"  This is checked before any mutant is planted or test written for this file.", codePath, r.Detail)}
	case advpool.ReachTimedOut:
		return localAuditError{usage: true, scanReason: reposcan.ReasonReachControlInconclusive, msg: fmt.Sprintf(
			"corral's killing test is appended to %s itself, and the run that checks your test command runs it timed out (%s), which shows neither that it runs it nor that it does not.\n"+
				"  Raise --timeout, or narrow what your command runs.\n"+
				"  This is checked before any mutant is planted or test written for this file.", codePath, r.Detail)}
	case advpool.ReachFailedWithoutCanary:
		return localAuditError{usage: true, scanReason: reposcan.ReasonReachControlInconclusive, msg: fmt.Sprintf(
			"corral's killing test is appended to %s itself, and the run that checks your test command runs it failed without corral's always-failing test failing: %s.\n"+
				"  A build error with a test module appended, or a test of yours failing, is the usual cause; run your command on the file as it stands.\n"+
				"  If your command wraps the runner (make, a script), corral reads its output as cargo test's; give `-- cargo test` or `-- cargo nextest run` itself.\n"+
				"  This is checked before any mutant is planted or test written for this file.", codePath, r.Detail)}
	}
	return fmt.Errorf("corral: the positive control returned an outcome this pre-flight does not know (%q), so it cannot say whether your command runs the authored test", r.Outcome)
}

// auditNotCollectedErr is auditUsageErr for the ONE refusal a repo scan must
// report distinctly: the caller's test command would not run the test this
// audit writes. It is a fact about the invocation, not a corral failure.
func auditNotCollectedErr(format string, a ...any) error {
	return localAuditError{usage: true, scanReason: reposcan.ReasonTestCmdCannotCollect, msg: fmt.Sprintf(format, a...), causes: errorArgs(a)}
}

func auditErr(format string, a ...any) error {
	return localAuditError{msg: fmt.Sprintf(format, a...), causes: errorArgs(a)}
}

// noTestFoundErr renders a reposcan.FindTest miss as the message an operator
// actually needs: not just "no test found", but every convention candidate
// FindTest already ruled out and every root its recursive fallback already
// searched — the rehearsal this whole change exists for made a stranger
// guess wrong TWICE (a --repo run that silently excluded the file, then a
// --local run that guessed one sibling path and died trying to open it)
// before ever learning where corral had actually looked. This message is the
// third guess made unnecessary.
func noTestFoundErr(codePath string, res reposcan.SearchResult) string {
	return strings.TrimRight(fmt.Sprintf("no test found for %s (pass --test to override). ", codePath)+whereItLooked(res), "\n")
}

// whereItLooked renders a FindTest miss's Tried, RefusedOutsideRoot and
// Roots — the part of a "no test found" message that saves the operator a
// guess — for noTestFoundErr and doctor's pairing check alike. A miss with
// none of them is a file that declares no test of its own (a Rust source
// with no test module) in a language that derives no test file name from a
// path: there was nothing to look for, and it says so rather than print an
// empty list or claim a search that never ran. A file whose declared test
// path was refused for leaving the repository DID declare one, so that is
// said instead.
func whereItLooked(res reposcan.SearchResult) string {
	if res.DeclarationsUnreadable {
		return "This build cannot read the file's test-module declarations (built without cgo, which the grammar needs), so the test it declares cannot be found.\n"
	}
	if len(res.Tried) == 0 && len(res.Roots) == 0 && len(res.RefusedOutsideRoot) == 0 {
		return "Nothing to look for: the file declares no test of its own, and its language derives no test file name from its path.\n"
	}
	var b strings.Builder
	if len(res.RefusedOutsideRoot) > 0 {
		b.WriteString("Refused, never read — the file declares its test here, but the path is outside the audit root (the repository, or the working directory when --code is given without --repo-dir):\n")
		for _, r := range res.RefusedOutsideRoot {
			fmt.Fprintf(&b, "  %s\n", r)
		}
	}
	if len(res.Tried) > 0 {
		b.WriteString("Looked for:\n")
	}
	for _, t := range res.Tried {
		fmt.Fprintf(&b, "  %s\n", t)
	}
	if len(res.Roots) > 0 {
		fmt.Fprintf(&b, "and searched %s recursively for a matching basename\n", strings.Join(res.Roots, ", "))
	}
	return b.String()
}

// noTestFound is a FindTest miss as an error: its text is noTestFoundErr's,
// and its type lets a caller tell "nothing to pair" (the operator's to fix —
// a usage error) from "the search itself failed".
type noTestFound struct{ msg string }

func (e noTestFound) Error() string { return e.msg }

// resolveDevTest is the ONE way a certify command finds the developer's test
// when the operator named none: reposcan.FindTest (pairing.Resolve over the
// disk under root), a noTestFound naming everywhere it looked, and a
// "paired by <how>" line saying how it was found — "search" when no naming
// convention found it, else the Resolution's Label ("sibling",
// "parallel-tree", or for Rust "inline", "path-attr", "default-module"; an
// inline pairing means the tests are IN the audited file).
// certify --local and certify --adversarial both call it, so the two cannot
// pair one file two different ways — they did until B1c, when --adversarial
// took the rank-0 candidate without checking it existed.
func resolveDevTest(plug lang.Plugin, root, codePath string, stdout io.Writer) (string, error) {
	res, err := reposcan.FindTest(plug, root, codePath)
	if err != nil {
		return "", fmt.Errorf("searching for a test for %s: %w", codePath, err)
	}
	if !res.Found {
		return "", noTestFound{msg: noTestFoundErr(codePath, res)}
	}
	if res.ViaSearch {
		// The plugin's own naming convention never found this — every
		// pairing candidate came up empty, and this is the ONE line that
		// discloses the pairing came from somewhere else instead of silently
		// presenting it as though it were the expected sibling.
		fmt.Fprintf(stdout, "  paired by search: %s\n", res.Path)
	} else {
		fmt.Fprintf(stdout, "  paired by %s: %s\n", res.Label, res.Path)
	}
	return res.Path, nil
}

// isAuditUsageError reports whether err is an auditOneFile usage error (exit
// 2 rather than exit 1). Anything else — including a nil-safe non-audit error
// — is an internal failure.
func isAuditUsageError(err error) bool {
	var ae localAuditError
	return errors.As(err, &ae) && ae.usage
}

// resolveAuditPlugin validates the subject and resolves the language plugin
// the jail will grade with — from in.lang, else the code file's extension.
// Fail closed on an unknown language or an absent toolchain: the gate never
// grades what it cannot run. Shared by auditOneFile and baselineRunnerFor so
// the baseline is measured with the SAME plugin the audit will grade with.
func resolveAuditPlugin(in localAuditInput) (lang.Plugin, error) {
	// Fail closed for non-CLI callers: the CLI checks these at flag-parse
	// time (before it opens a ledger), but a scan job or a hosted request
	// must never reach the jail with no subject or no goal — an audit with an
	// empty goal grades against nothing.
	if strings.TrimSpace(in.codePath) == "" {
		return nil, auditUsageErr("--code is required")
	}
	if strings.TrimSpace(in.goal) == "" {
		return nil, auditUsageErr("--goal is required")
	}
	var plug lang.Plugin
	if in.lang != "" {
		p, ok := lang.ByName(in.lang)
		if !ok {
			return nil, auditUsageErr("unknown --lang %q", in.lang)
		}
		plug = p
	} else {
		p, ok := lang.Detect(in.codePath)
		if !ok {
			return nil, auditUsageErr("unknown language for --code %s (pass --lang)", in.codePath)
		}
		plug = p
	}
	// Before preflight, jail or spend: a file whose authored test would be
	// written over the file itself (its landing is the source) cannot be
	// audited. certify --repo's jobs route through here too.
	if _, err := auditLanding(in); err != nil {
		return nil, err
	}
	// in.checkArgv is the operator's own `-- <cmd>` when one was given (both
	// certify --local's own flag and certify --repo's per-job testCmd route
	// through this same field, see localExecutor.Execute) — it names exactly
	// how the suite runs and is stronger evidence than any stock guess this
	// plugin could make about the host's default toolchain. See
	// lang.Plugin.Preflight's doc comment.
	if err := plug.Preflight(in.repoDir, in.checkArgv); err != nil {
		return nil, auditErr("%s toolchain unavailable — refusing to grade: %v", plug.Name(), err)
	}
	// The jail's own requirements, asked only where a jail runs: every
	// substrate but the workspace one, which runs the operator's toolchain on
	// the host (certify --local is always jailed; certify --repo jobs carry
	// their substrate here). Enforcing them on the workspace substrate
	// refused a stock rustup install that substrate runs perfectly well.
	if in.substrate != substrateWorkspace {
		if err := lang.JailPreflight(plug, in.checkArgv); err != nil {
			return nil, auditErr("%s toolchain unavailable inside the audit jail — refusing to grade: %v", plug.Name(), err)
		}
	}
	return plug, nil
}

// auditLanding is where this audit's authored test lands
// (lang.TestLanding), CHECKED (lang.CheckTestLanding) — the one call both the
// door (resolveAuditPlugin) and the wiring (prepareAuditJail) make, so the
// jail is never built around a landing that was not the one admitted.
//
// It reads the repository at --repo-dir with the same adapter that pairs
// the file (reposcan.DiskSources, the confinement root being the repository).
// With no --repo-dir there is no repository: single-file mode seeds only the
// code and its test, by base name, so a test cannot be composed into a
// project file — pairing.Sources{}, and a content language (Rust) is refused
// saying it needs --repo-dir. A path language never reads anything here.
func auditLanding(in localAuditInput) (pairing.Landing, error) {
	src := pairing.Sources{}
	if repoDir := strings.TrimSpace(in.repoDir); repoDir != "" {
		if p, ok := lang.Detect(in.codePath); ok {
			src = reposcan.DiskSources(p, repoDir)
		}
	}
	l, err := lang.TestLanding(in.codePath, src)
	if err != nil {
		return l, auditErr("where the authored test for %s lands: %v", in.codePath, err)
	}
	if err := lang.CheckTestLanding(in.codePath, l); err != nil {
		return l, auditUsageErr("%v", err)
	}
	// Asked at the same door, for the same reason: before any goal, jail,
	// store or spend. Every mutant of a file whose own tests cannot be
	// located would have to be discarded (see ownTestsRefusal).
	if p, ok := lang.Detect(in.codePath); ok {
		why, err := reposcan.OwnTestsUnread(p.Name(), strings.TrimSpace(in.repoDir), in.codePath)
		if err != nil {
			return l, auditErr("reading %s to locate its own tests: %v", in.codePath, err)
		}
		if why != "" {
			return l, ownTestsRefusal(in.codePath, why)
		}
	}
	return l, nil
}

// ownTestsRefusal refuses a source whose own tests could not be located
// (reposcan.OwnTestsUnread: the parser set part of it aside where test code
// could sit). A mutant there could edit a developer assertion and kill
// itself, so no mutant of the file can be graded; refused before anything
// is spent, under its own reason. It used to be audited, every mutant
// discarded after the generator was paid, and the readouts said the
// mutants were "rejected by the compile check" and printed a 0.00.
func ownTestsRefusal(codePath, why string) error {
	return localAuditError{usage: true, scanReason: reposcan.ReasonOwnTestsUnreadable, msg: fmt.Sprintf(
		"corral cannot audit %s: the source's own tests could not be located, because %s.\n"+
			"  A mutant there could edit one of them, so no mutant of this file can be graded.\n"+
			"  Refused before any goal is derived or mutant generated.", codePath, why)}
}

// authoredLandingFor is the run's advpool.AuthoredLanding: the checked landing
// with its Path rewritten as the workspace key (repo-relative, slash — the
// same rewrite codeKey and devTestKey get), and, for a landing INTO an
// existing file, that file's bytes as they are now, which every workspace
// composes the authored block onto. Single-file mode (no repoDir) carries
// none: auditLanding has already refused a content language there, and a
// path language's authored test keeps authoredTestPath's own rule. A new
// file's landing also carries which of its possible names the checkout
// already holds (occupiedAuthoredPaths).
func authoredLandingFor(l pairing.Landing, repoDir string, fsPath func(string) string, codeKey, devTestKey string) (advpool.AuthoredLanding, error) {
	if strings.TrimSpace(repoDir) == "" {
		return advpool.AuthoredLanding{}, nil
	}
	if l.Path == "" {
		return advpool.AuthoredLanding{Occupied: occupiedAuthoredPaths(repoDir, codeKey, devTestKey)}, nil
	}
	k, err := filepath.Rel(repoDir, fsPath(l.Path))
	if err != nil || k == ".." || strings.HasPrefix(k, ".."+string(filepath.Separator)) {
		return advpool.AuthoredLanding{}, fmt.Errorf("the authored test's landing %s is not inside --repo-dir %s", l.Path, repoDir)
	}
	out := advpool.AuthoredLanding{Landing: l}
	out.Path = filepath.ToSlash(k)
	if l.Into {
		b, rerr := os.ReadFile(fsPath(l.Path)) // #nosec G304 -- the test file the source's own declaration loads, confined to the repository by pairing (insideRoot)
		if rerr != nil {
			return advpool.AuthoredLanding{}, fmt.Errorf("reading %s, where the authored test lands: %v", l.Path, rerr)
		}
		out.Existing = string(b)
		return out, nil
	}
	out.Occupied = occupiedAuthoredPaths(repoDir, codeKey, devTestKey)
	return out, nil
}

// occupiedAuthoredPaths is which of the names a new authored test may take
// (advpool.AuthoredTestCandidates, the one copy of the naming rule) are
// already files of the checkout. Asked of the disk and on both substrates:
// the workspace hands the scorer no file map to ask, and a jail's seed can
// leave out a file the checkout holds. A name that cannot be read is counted
// as held, so nothing is written where corral could not look.
func occupiedAuthoredPaths(repoDir, codeKey, devTestKey string) []string {
	var held []string
	for _, c := range advpool.AuthoredTestCandidates(codeKey, devTestKey) {
		if _, err := os.Lstat(filepath.Join(repoDir, filepath.FromSlash(c))); err == nil || !errors.Is(err, os.ErrNotExist) {
			held = append(held, c)
		}
	}
	return held
}

// scopeAuditInput is the ONE place a file's audit commands are scoped to the
// unit that owns the file (lang.ScopeTestCmd: a Rust file is graded as its
// crate, not the whole workspace). It returns a COPY of in whose checkArgv —
// the baseline's command — and baseArgv — the scored runs' — are both scoped,
// because a baseline measured on one unit and mutants scored on another would
// certify nothing. Every path that fixes a per-file command takes the input
// from here: auditOneFile, baselineRunnerFor, and certify --adversarial's
// client side. A refusal is a usage error, raised before any spend.
func scopeAuditInput(in localAuditInput, plug lang.Plugin) (localAuditInput, error) {
	var err error
	if len(in.checkArgv) > 0 {
		if in.checkArgv, err = lang.ScopeTestCmd(plug, in.repoDir, in.codePath, in.checkArgv); err != nil {
			return in, auditUsageErr("%v", err)
		}
	}
	if len(in.baseArgv) > 0 {
		if in.baseArgv, err = lang.ScopeTestCmd(plug, in.repoDir, in.codePath, in.baseArgv); err != nil {
			return in, auditUsageErr("%v", err)
		}
	}
	return in, nil
}

// devTestKeyIn is the workspace key of the run's dev test: repo-relative and
// slash-separated, as codeKey is. "" when the run has none — a source whose
// authored test lands in itself and that declares no test module
// (lang.DevTestOf) — and then no key is written into any workspace: a key
// computed from "" would be the repository root itself.
func devTestKeyIn(in jailWiringInput) (string, error) {
	if strings.TrimSpace(in.testPath) == "" {
		return "", nil
	}
	dk, err := filepath.Rel(in.repoDir, in.fsPath(in.testPath))
	if err != nil || strings.HasPrefix(dk, "..") {
		return "", fmt.Errorf("--test %s is not inside --repo-dir %s", in.testPath, in.repoDir)
	}
	return filepath.ToSlash(dk), nil
}

// auditJailPrep is the jail-side of one file's audit: the resolved test path,
// the code + dev-test bytes, and the jail-backed scorer/validator/enumerator
// wiring. cleanup releases any Go-vendor staging dir and is always non-nil.
type auditJailPrep struct {
	// inv is what lang.Resolve found about the test command: the package
	// script it runs, and the operator's --runner.
	inv        lang.Invocation
	testPath   string
	code       []byte
	devTest    []byte
	wiring     jailWiring
	importPath string
	cleanup    func()
}

// prepareAuditJail reads the subject + its dev test and builds the jail-backed
// wiring for them. It is the single place that turns a localAuditInput into a
// runnable jail, shared by the full audit (auditOneFile) and the
// baseline-only run (baselineRunnerFor) — so the baseline is measured in
// exactly the workspace the audit will score mutants in, never a lookalike.
func prepareAuditJail(ctx context.Context, in localAuditInput, plug lang.Plugin, timeout time.Duration, stdout io.Writer) (auditJailPrep, error) {
	var p auditJailPrep
	p.cleanup = func() {}

	// In repo-aware mode, the code/test paths are repo-relative (or absolute
	// under the repo); the file lives inside the cloned tree. Resolve to
	// filesystem paths for reading; the workspace keys are computed
	// repo-relative by buildJailWiring.
	repoDir := strings.TrimSpace(in.repoDir)
	fsPath := func(q string) string {
		if repoDir == "" || filepath.IsAbs(q) {
			return q
		}
		return filepath.Join(repoDir, q)
	}

	code, err := os.ReadFile(fsPath(in.codePath)) // #nosec G304 -- operator-supplied path to the file under review
	if err != nil {
		return p, auditUsageErr("reading --code %s: %v", in.codePath, err)
	}
	// The landing the door admitted, re-derived by the same call and
	// re-checked, so the wiring below writes exactly where the check looked.
	// Asked before the dev test, because for a landing in the source itself
	// the landing decides what the developer's test is (lang.DevTestOf).
	landing, err := auditLanding(in)
	if err != nil {
		return p, err
	}
	tp := strings.TrimSpace(in.testPath)
	if own, decided := lang.DevTestOf(in.codePath, landing); decided {
		// The authored test lands in the source itself. The developer's test
		// is the source when it declares its own inline test module, and
		// there is none when it declares no test module: the file is graded
		// by the tests the evidence (or the command) says execute it, and no
		// other file is named its test. A path handed in (--test, or a scan's
		// most-covering test file for an evidence-promoted file) is not used
		// as one, and that is said rather than done silently.
		if tp != "" && filepath.Clean(tp) != filepath.Clean(in.codePath) {
			what := "none: it declares no test module, so it is graded by the tests that execute it"
			if own != "" {
				what = "its own inline test module"
			}
			fmt.Fprintf(stdout, "  dev test: %s (%s); %s is not used as its test file, because the authored test lands in %s itself\n", in.codePath, what, tp, in.codePath)
		}
		tp = own
	} else if tp == "" {
		// --test always overrides everything below it; only reached when the
		// operator named no test at all. searchRoot is where FindTest resolves
		// its candidates AND its recursive fallback against: repoDir in
		// repo-aware mode (codePath is repo-relative), the working directory
		// otherwise (codePath is already a filesystem path relative to it) —
		// the same root fsPath itself joins against.
		searchRoot := repoDir
		if searchRoot == "" {
			searchRoot = "."
		}
		found, err := resolveDevTest(plug, searchRoot, in.codePath, stdout)
		var nf noTestFound
		switch {
		case errors.As(err, &nf):
			return p, auditUsageErr("%s", nf.msg)
		case err != nil:
			return p, auditErr("%v", err)
		}
		tp = found
	}
	var devTest []byte
	if tp != "" {
		if devTest, err = os.ReadFile(fsPath(tp)); err != nil { // #nosec G304 -- operator-supplied (or convention/search-derived) test path
			return p, auditUsageErr("reading test %s: %v (pass --test to override)", tp, err)
		}
	}

	// Resolve the jail. NEVER fall back to unsandboxed — resolveLocalJail fails
	// closed if the requested/auto backend can't isolate on this host (and
	// refuses "none" outright), returning an actionable message.
	//
	// in.iso, when set, is the scan's already-resolved isolator (see
	// localExecutor): the backend is a scan-wide constant, so a repo scan
	// resolves it once and hands it to every job rather than re-probing bwrap
	// per file. `certify --local` passes nothing, so iso is nil here and this
	// resolves its own exactly as before.
	//
	// The workspace substrate is exempt, and MUST be: buildJailWiring's
	// workspace branch never touches in.iso (there is no jail to build — the
	// caller IS the isolation boundary), and on that path in.iso is always
	// nil because newLocalExecutor deliberately skips the scan-wide
	// resolution. Resolving one here anyway would fail closed on a
	// GitHub-hosted runner (no bubblewrap installed; Ubuntu 24.04 disables
	// unprivileged user namespaces) and turn EVERY audited file into
	// `could not audit: no working bwrap sandbox` — a COULD-NOT-GRADE red
	// build from jail work this substrate exists to skip. Where bwrap does
	// exist it would also re-probe the backend once per audited file,
	// defeating the resolve-once-per-scan invariant.
	iso := in.iso
	if iso == nil && in.substrate != substrateWorkspace {
		var err error
		iso, err = resolveLocalJail(in.jail)
		if err != nil {
			return p, auditErr("%v", err)
		}
	}

	// The runner behind the command, resolved ONCE, here, where the
	// repository is on disk: the package script `npm test` runs, and the
	// operator's --runner. Everything downstream carries this answer.
	inv, err := lang.Resolve(plug, repoDir, orArgv(in.baseArgv, in.checkArgv), in.runner)
	if err != nil {
		return p, auditErr("%v", err)
	}
	// Disclosed off the command grading actually runs (gradingBase), the one
	// gradingRewrite gives the report flags: a single-file run with no `--`
	// command is graded with the plugin's own.
	for _, line := range lang.RunDisclosures(plug, repoDir, inv.WithArgv(gradingBase(plug, repoDir, in.checkArgv))) {
		fmt.Fprintf(stdout, "  %s\n", line)
	}

	wiring, err := buildJailWiring(ctx, jailWiringInput{
		landing: landing,
		iso:     iso, timeout: timeout, testTimeout: in.mutantTimeout,
		codePath: in.codePath, testPath: tp, repoDir: repoDir, langName: plug.Name(), fsPath: fsPath,
		code: code, devTest: devTest, checkArgv: in.checkArgv, inv: inv,
		baseArgv: in.baseArgv, selection: in.selection, selectionMap: in.selectionMap,
		bindDirFlag: in.bindDirs, noBindDepsFlag: in.noBindDeps, seedLimit: in.seedLimit, stdout: stdout,
		seed: in.seed, seedSink: in.seedSink, substrate: in.substrate, mutantConcurrency: in.mutantConcurrency,
		concurrency: in.concurrency, pool: in.pool, noFailFast: in.noFailFast,
		runCache: in.runCache, capFloor: in.capFloor,
	})
	if err != nil {
		var refusal localAuditError
		if errors.As(err, &refusal) && refusal.scanReason != "" {
			return p, err // a refusal with its own scan reason keeps it
		}
		return p, auditUsageErr("%v", err)
	}
	if line := runCacheUnsharedLine(in.codePath, wiring.runCache); line != "" {
		fmt.Fprintf(stdout, "  %s\n", line)
	}

	// Derive the test-writer's real import fact NOW, while a real filesystem
	// (fsPath, scoped to repoDir when one was given) is in scope — the ONLY
	// place in the --local/--repo path that has one; the brain/MCP path
	// (internal/brain/advpool.go) has no checkout to consult and leaves
	// RunSpec.ImportPath unset, honestly. wiring.codeKey (not in.codePath) is
	// what actually lands in RunSpec.CodePath below, so it is what must be
	// derived from: in single-file mode it is already the bare base name
	// (buildJailWiring's else branch), so the derivation below never even
	// calls exists — the base name IS correct there, unchanged from before
	// this fix (see lang.Plugin.ImportPath's doc comment).
	importPath, _ := plug.ImportPath(wiring.codeKey, func(q string) bool {
		_, statErr := os.Stat(fsPath(q))
		return statErr == nil
	})

	return auditJailPrep{inv: inv, testPath: tp, code: code, devTest: devTest, wiring: wiring, importPath: importPath, cleanup: wiring.cleanup}, nil
}

// jailBaselineRunner runs a candidate's UNMUTATED suite in the jail, once per
// RunBaseline call, off the SAME scorer the audit grades mutants with:
// adequacy.Score with an empty mutant list executes exactly the healthy
// baseline and reports whether it passed (see adequacy.Report.CompliantPass).
// That is the honest definition of "the baseline ran" — no second jail
// invocation, no reimplementation of the workspace.
type jailBaselineRunner struct {
	ctx     context.Context
	scorer  advpool.JailScorer
	codeKey string
	code    string
	devTest string
	testCmd string
	// lastOutput is the runner's own output from the most recent FAILING
	// baseline (see adequacy.Report.BaselineOutput). Pointer-shared so a value
	// copy of this struct still reports it — reposcan.CheckBaselineStable
	// takes the runner as an interface and calls it repeatedly.
	lastOutput *string
	// flaky is every test any PASSING baseline run passed only on a retry
	// (adequacy.Report.BaselineFlaky) — the UNION over the runs
	// CheckBaselineStable makes, not the last run's list: a test that needed
	// a retry in run 1 and not in run 2 still leaned on the retry policy, and
	// keeping only run 2 would erase that. Pointer-shared for the same reason
	// lastOutput is.
	flaky *[]string
	// timedOut reports that the most recent run was killed at bound, the
	// bound on one run of the suite (adequacy.Report.BaselineTimedOut).
	// Pointer-shared for the same reason lastOutput is.
	timedOut *bool
	bound    time.Duration
}

// BaselineTimedOut reports whether the most recent baseline run was killed
// at its bound rather than finishing.
func (b jailBaselineRunner) BaselineTimedOut() bool { return b.timedOut != nil && *b.timedOut }

// BaselineBound is the bound on one baseline run.
func (b jailBaselineRunner) BaselineBound() time.Duration { return b.bound }

func (b jailBaselineRunner) RunBaseline() (bool, error) {
	rep, err := b.scorer.ScoreReport(b.ctx, b.codeKey, b.code, b.devTest, nil, b.testCmd)
	if err != nil {
		return false, err
	}
	// Keep the runner's own words on a FAILING baseline. This is the string
	// that turns "baseline does not pass unmutated" — the least debuggable
	// outcome an audit can produce — into an actionable error.
	if !rep.CompliantPass && b.lastOutput != nil {
		*b.lastOutput = rep.BaselineOutput
	}
	if b.timedOut != nil {
		*b.timedOut = rep.BaselineTimedOut
	}
	if rep.CompliantPass && b.flaky != nil {
		*b.flaky = unionTestNames(*b.flaky, rep.BaselineFlaky)
	}
	return rep.CompliantPass, nil
}

// BaselineOutput reports the most recent failing baseline's output, if any.
// Satisfied by the value receiver above via the shared pointer.
func (b jailBaselineRunner) BaselineOutput() string {
	if b.lastOutput == nil {
		return ""
	}
	return *b.lastOutput
}

// BaselineFlaky is every test a passing baseline run passed only on a retry,
// across all the runs this runner made, in first-seen order (see
// adequacy.Report.BaselineFlaky); nil when there were none.
func (b jailBaselineRunner) BaselineFlaky() []string {
	if b.flaky == nil {
		return nil
	}
	return *b.flaky
}

// baselineRunnerFor builds the baseline-only runner for one job — honesty
// invariant 2's input: a suite that does not agree with itself across repeated
// unmutated runs cannot produce a meaningful kill rate, so the scan reports it
// as ungradable rather than scoring a coin flip.
//
// It returns a cleanup the caller MUST call once it is done with the runner
// (it releases any Go-vendor staging dir the jail bind-mounts). The brief's
// signature is widened by that cleanup and an error: building the jail can
// fail (missing toolchain, unreadable subject), and swallowing either would
// mean reporting a stable baseline that was never actually run.
func baselineRunnerFor(ctx context.Context, in localAuditInput) (reposcan.BaselineRunner, func(), error) {
	noop := func() {}
	plug, err := resolveAuditPlugin(in)
	if err != nil {
		return nil, noop, err
	}
	if in, err = scopeAuditInput(in, plug); err != nil {
		return nil, noop, err
	}
	timeout := in.timeout
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	prep, err := prepareAuditJail(ctx, in, plug, timeout, io.Discard)
	if err != nil {
		prep.cleanup()
		return nil, noop, err
	}
	return jailBaselineRunner{
		ctx:     ctx,
		scorer:  prep.wiring.scorer,
		codeKey: prep.wiring.codeKey,
		code:    string(prep.code),
		devTest: string(prep.devTest),
		// ShellJoin, not strings.Join: under test selection checkArgv carries
		// pytest node ids, and a parametrized id
		// (tests/test_a.py::test_x[hello world]) contains a SPACE. A plain
		// join is not reversible, so the re-split downstream would tear that
		// id in two and the baseline would fail on a test that does not
		// exist — surfacing as COULD-NOT-GRADE, blamed on the project. Same
		// joiner newAuditRunSpec already uses; pairs with adequacy.ShellSplit.
		testCmd: adequacy.ShellJoin(in.checkArgv),
		// Fresh per runner: two files' baseline failures must never be
		// attributed to each other.
		lastOutput: new(string),
		flaky:      new([]string),
		timedOut:   new(bool),
		bound:      timeout,
	}, prep.cleanup, nil
}

// auditRoles is the resolved role→model assignment for one run, plus the
// role→backend router that will actually execute each seat.
type auditRoles struct {
	assign                 advpool.RoleAssignment
	shadow                 string
	writer, mutant, critic string
	// shadowWriter is the CHALLENGER writer model, carried here for the SAME
	// reason shadow is: resolveRoleModels resolves it, but the only consumer
	// that can act on it is the RunSpec, and a field that stops at the
	// RoleAssignment never reaches advpool's driver. Dropping it here is
	// precisely how --shadow-writer-model came to force a cache miss, demand a
	// credential, and name a seat in the SIGNED record while never enqueueing
	// one line of challenger work — see newAuditRunSpec.
	shadowWriter string
	chatterFor   func(role string) agentworker.Chatter
	// meters is ONE agentbackend.UsageMeter PER ROLE this run actually
	// dispatches — built by auditRoleMeters and never populated for a role
	// left empty or resolved to "off". An audit's cost is O(mutants x suite
	// runtime) on the execution side and O(tokens) on the model side; the
	// ledger already records the first half (per file, per phase), and this
	// is the second (per file, per ROLE — see modelCallsFromMeters, which
	// turns this map into the []advpool.ModelCall a Verdict carries).
	meters map[string]*agentbackend.UsageMeter
	// tools is each agent seat's tool and version (agentbackend.SeatTool),
	// by role — see seatToolProbe.toolsFor. Carried to the RunSpec so the verdict's
	// SeatTools records what sat in each seat besides its model.
	tools map[string]string
	// providers is each seat's provider as the seat resolver decided it
	// (seatSet.providers), by role. Carried to the RunSpec so the verdict's
	// SeatProviders records where each seat's model was served from.
	providers map[string]string
}

// herdNotConfiguredErr refuses a run whose grading seats have no model, and
// says what to do about it.
//
// This is the failure a stranger meets first, so it is the most important error
// message in the tool. It does two things a bare "flag required" cannot: it
// names WHICH seats are empty, and it reports which provider credentials are
// actually visible in this environment — because the usual cause is "I have a
// key, I just don't know what corral wants from me."
//
// It deliberately does NOT suggest a model name. Naming one would reintroduce
// the default through the error message, and the vendor whose key happens to be
// present is not our choice to make. It names the provider and lets the
// operator pick from that provider's own catalogue.
//
// criticRaw is the --critic-model flag AS TYPED. An unnamed critic used to
// resolve silently to "off", and the verdict then printed "no test-critic
// was assigned (--critic-model off)" as if the operator had chosen it — the
// one seat the no-defaults rule forgot. Off is a legitimate choice; it has
// to be typed.
//
// toolOnly is whether the operator TYPED --mutant-model off with
// --mutants-from, so the tool's mutants are the whole exam: then the empty
// mutant-generator seat is a choice, and legal (TM-R2). A seat left UNNAMED
// is never excused by a tool source — that would be a default by omission,
// and the router would answer the empty seat with its own base backend. It
// never excuses the writer either, because proving a survivor is the point.
func herdNotConfiguredErr(cmdName, writer, mutant, criticRaw string, toolOnly bool) error {
	var empty []string
	if writer == "" {
		empty = append(empty, "--writer-model (test-writer)")
	}
	mutantEmpty := mutant == "" && !toolOnly
	if mutantEmpty {
		empty = append(empty, "--mutant-model (mutant-generator)")
	}
	if strings.TrimSpace(criticRaw) == "" {
		empty = append(empty, "--critic-model (test-critic — a model, or \"off\" to run without one)")
	}
	if len(empty) == 0 {
		return nil
	}
	cmd := orDefault(cmdName, "corral certify --local")

	// Resolved through the credential store's whole chain, not os.Getenv: a key
	// saved with `corral secret set` lives in the keyring or the age file, and
	// an env-only probe told its owner they had none. Only the env-var name and
	// vendor are printed, never a value.
	var seen []string
	var storeNote string
	if st, err := creds.Open(); err != nil {
		storeNote = fmt.Sprintf(" (credential store unreadable: %v)", err)
	} else {
		present, perr := st.PresentProviders()
		for _, p := range present {
			seen = append(seen, fmt.Sprintf("%s (%s)", p.Env, p.Vendor))
		}
		if perr != nil {
			storeNote = fmt.Sprintf(" (credential store partly unreadable: %v)", perr)
		}
	}
	credLine := "none — no provider credential is set in this environment"
	if storeNote != "" {
		// An unreadable store means we could not look everywhere, which is not
		// the same as nothing being set.
		credLine = "none found"
	}
	if len(seen) > 0 {
		credLine = strings.Join(seen, ", ")
	}
	credLine += storeNote
	if b := strings.TrimSpace(os.Getenv("MODEL_BACKEND")); b != "" {
		credLine += fmt.Sprintf("; MODEL_BACKEND=%s", b)
	}

	return auditUsageErr(
		"no model is assigned to %s.\n"+
			"corral has no default models on purpose — it is model-agnostic, so every seat is yours to name.\n"+
			"credentials visible here: %s\n"+
			"assign each seat a model; a hosted one names its vendor (anthropic, google or openai), e.g.:\n"+
			"  %s --writer-model <vendor>/<model> --mutant-model <vendor>/<model> --critic-model <vendor>/<model>\n"+
			"a seat may instead be a .corral/models.json alias, a model your OLLAMA_URL daemon lists, or a coding-agent seat (see -h); corral never guesses a vendor from a bare name.\n"+
			"the only rule is that the critic must differ from the writer (that is the decorrelation the verdict rests on);\n"+
			"--critic-model off drops the critic entirely — it is advisory and never gates the verdict.\n"+
			"%s"+
			"`corral doctor` checks a herd, and its credentials, for free before you spend anything",
		strings.Join(empty, " and "), credLine, cmd, mutantOffLine(mutantEmpty))
}

// mutantOffLine is the refusal's line on the other way to fill the mutant
// seat, printed only when that seat is the one left empty.
func mutantOffLine(mutantEmpty bool) string {
	if !mutantEmpty {
		return ""
	}
	return "--mutant-model off is allowed only with --mutants-from <tool>:<report>, which grades a mutation tool's mutants instead of a model's.\n"
}

// resolveRoleModels is the naming half of resolveAuditRoles: it applies the
// defaults and the "off" spellings, and does nothing else — no decorrelation
// check, no credential requirement, no backend construction.
//
// It exists separately because the cache key needs the RESOLVED model names on
// the free `--dry-run` path too, where there is no key to check and nothing to
// spend. Keeping one spelling of "what model does this role actually use"
// stops the key and the preflight from ever disagreeing.
func resolveRoleModels(in localAuditInput) (writer, mutant, critic, shadow, shadowWriter string) {
	// No defaults behind any seat — corral has none. "off" resolves to "" for
	// the optional seats, and an empty grading seat is refused by the
	// caller (herdNotConfiguredErr) rather than filled.
	//
	// This is the ONE place a seat's model is resolved, so the cache key and
	// the run always agree about which models an audit used. They must: the
	// key records the herd, and a key derived from a different resolution than
	// the run would let a verdict be reused across a model change.
	//
	// "off" in the mutant seat is the EMPTY seat, never a model named "off":
	// it is legal only when --mutants-from supplies the mutants, which
	// herdNotConfiguredErr decides.
	generator := strings.TrimSpace(in.mutantModel)
	if mutantSeatOff(generator) {
		generator = ""
	}
	return strings.TrimSpace(in.writerModel),
		generator,
		advpool.ResolveOptionalModel(in.criticModel, ""),
		resolveShadowModel(in.shadowModel),
		advpool.ResolveOptionalModel(in.shadowWriterModel, "")
}

// modelSetKey is the canonical KeyInputs.ModelSet for a resolved role set.
//
// Role names are the wire names used everywhere else in this codebase
// (test-writer, mutant-generator, critic, shadow) so a ledger row is legible
// without a decoder ring. A disabled role keeps its resolved value ("off")
// rather than being dropped: "the critic was deliberately disabled" and "the
// critic ran" are different audits and must key differently.
func modelSetKey(writer, mutant, critic, shadow, shadowWriter string) string {
	return modelSetKeyWith(nil, nil, writer, mutant, critic, shadow, shadowWriter)
}

// modelSetKeyWith is modelSetKey with the scan's tool probe, so the version
// in the key is the version every verdict of the scan records, and with each
// seat's provider (seatSet.providers, keyed by advpool role), so the key
// names where each seat was served from.
//
// The provider is in the key because the seat value is the BARE model (a
// vendor/model seat is rewritten to its model by the resolver): without it a
// file audited with ollama's gpt-x and a later run naming openai/gpt-x share
// a key, the later run is served the cached verdict, and one signed entry
// says ollama in the file's verdict and openai on its row. A seat with a
// provider keys as "<provider>/<keyName(spec)>"; a seat with none (off, an
// empty seat, an operator-defined agent that declares no maker) keys as the
// spec alone, never with a guessed provider.
func modelSetKeyWith(probe *seatToolProbe, providers map[string]string, writer, mutant, critic, shadow, shadowWriter string) string {
	name := func(role, spec string) string {
		k := probe.keyName(spec)
		if p := strings.TrimSpace(providers[role]); p != "" {
			return p + "/" + k
		}
		return k
	}
	kv := map[string]string{
		"test-writer":      name(advpool.RoleTestWriter, writer),
		"mutant-generator": name(advpool.RoleMutantGenerator, mutant),
		"critic":           name(advpool.RoleTestCritic, critic),
		"shadow":           name(advpool.RoleMutantGeneratorShadow, shadow),
	}
	// Omitted when off, DELIBERATELY breaking the keep-disabled-seats-in-the-key
	// convention the other optional seats follow. The critic's on/off changes
	// what an audit MEASURES, so it must key differently. The challenger writer
	// cannot change the verdict at all — a run with it off is byte-identical to
	// a pre-feature run, so including an empty entry would invalidate every
	// cached verdict in existence on upgrade, for no change in meaning.
	//
	// Naming a challenger DOES add the entry, which is required: without it,
	// enabling the challenger would hit a cached verdict, skip the run, and
	// silently collect no measurement at all.
	if shadowWriter != "" {
		kv["test-writer-shadow"] = name(advpool.RoleTestWriterShadow, shadowWriter)
	}
	return reposcan.CanonicalKV(kv)
}

// resolveAuditRoles resolves the role models, enforces decorrelation, requires
// the provider credential, and builds the role→backend router. It is pure of
// jail/store I/O on purpose so a caller can run it ONCE as a preflight — a
// repo scan must discover a missing key before it fans out, not once per file
// after each has already run its baseline in the jail.
func resolveAuditRoles(in localAuditInput, stderr io.Writer) (auditRoles, error) {
	var r auditRoles
	if stderr == nil {
		stderr = io.Discard
	}
	// Resolve the models and enforce decorrelation BEFORE doing any I/O — an
	// operator override that collapses critic==writer must fail fast, not after
	// opening stores and a jail.
	writer, mutant, critic, shadow, shadowWriter := resolveRoleModels(in)
	if err := herdNotConfiguredErr(in.cmdName, writer, mutant, in.criticModel, in.toolSources.toolOnly()); err != nil {
		return r, err
	}
	assign := advpool.RoleAssignment{
		advpool.RoleMutantGenerator: mutant,
		advpool.RoleTestWriter:      writer,
		advpool.RoleTestCritic:      critic,
	}
	if shadow != "" {
		// Additive only: CheckDecorrelation compares critic vs writer alone, so
		// a shadow model equal to the critic's (the stock default) is expected
		// and must NOT error — it is a measurement seat, never a grading one.
		assign[advpool.RoleMutantGeneratorShadow] = shadow
	}
	if shadowWriter != "" {
		assign[advpool.RoleTestWriterShadow] = shadowWriter
	}
	if shadow != "" && shadow == mutant {
		// A head-to-head of a model against ITSELF is not a comparison — it
		// would be silently recorded as one, and read later as evidence about
		// two models. Not fatal (an operator may want the same-model variance
		// baseline on purpose), but never silent.
		fmt.Fprintf(stderr, "%s: warning: --shadow-model %q is the same model as the mutant-generator — the recorded head-to-head compares a model against itself, not two models\n", orDefault(in.cmdName, "corral certify --local"), shadow)
	}
	if err := advpool.CheckDecorrelation(assign); err != nil {
		return r, auditUsageErr("%v — pass distinct --writer-model / --critic-model", err)
	}

	// Provider-aware decorrelation, DISCLOSED not enforced. The guard above
	// compares MODEL NAMES and always has: two distinct names pass it, even
	// when both come off the same vendor's training pipeline. That refusal is
	// deliberately left exactly as it is — tightening it would break every
	// single-vendor run in existence — but the fact it cannot see is now
	// available as data (the registry declares `provider`), and a fact corral
	// knows and does not say is the shape of bug this project exists to find.
	//
	// Said once, at the seam where decorrelation is decided, so the operator
	// reads it before spending rather than inferring it from two model names
	// afterwards.
	if v := sharedSeatProvider(in.seats.providers(), writer, critic); v != "" {
		fmt.Fprintf(stderr, "%s: decorrelation: test-writer (%s) and test-critic (%s) are different models from the SAME provider (%s) — the critic is an independent MODEL but not an independent VENDOR. Point one seat at another provider for a cross-vendor read.\n",
			orDefault(in.cmdName, "corral certify --local"), writer, critic, v)
	}
	// The spec's other half of that disclosure: a seat whose vendor corral
	// cannot tell makes the check above silent, and silence reads as "two
	// vendors". Said once, naming the seat(s).
	if seats := untellableAgentSeats(in.seats.providers(), writer, critic); len(seats) > 0 {
		fmt.Fprintf(stderr, "%s: decorrelation: the vendor of %s cannot be told — an operator-defined agent declares no maker and corral will not guess — so the same-vendor check could not compare it.\n",
			orDefault(in.cmdName, "corral certify --local"), strings.Join(seats, " and "))
	}

	// There is no default vendor and no whole-run backend: each seat was
	// resolved on its own (resolveSeats), so the credential a seat needs is the
	// one ITS provider names, and building the router below is what asks for
	// it. This block used to infer a single MODEL_BACKEND from the assigned
	// models and export it into the process, which a mixed herd could not
	// use and which named the wrong vendor in its refusal.
	//
	// What is checked here is that every assigned seat WAS resolved. A role
	// with a model but no seat would get no chatter and fail mid-run, so it
	// is refused now, naming the role.
	for _, role := range []string{
		advpool.RoleMutantGenerator, advpool.RoleTestWriter, advpool.RoleTestCritic,
		advpool.RoleMutantGeneratorShadow, advpool.RoleTestWriterShadow,
	} {
		m := strings.TrimSpace(assign[role])
		if m == "" || strings.EqualFold(m, "off") {
			continue
		}
		if _, ok := in.seats.byRole(role); !ok {
			return r, auditErr("seat %s (%q) was never resolved to a provider — a caller built the audit input without resolving its seats (resolveSeats)", role, m)
		}
	}

	// Resolve the role→backend router NOW, before opening the jail or any
	// store: a cross-vendor critic (e.g. a Gemini critic against a Claude
	// writer) needs its own vendor's key, and a missing key must refuse the
	// run here — fail closed at the top, not mid-run after jails, stores and
	// mutants are already in flight.
	meters := auditRoleMeters(assign)
	chatterFor, err := localChatterFor(in.seats, meters, in.tokenBudget)
	if err != nil {
		return r, auditUsageErr("%v", err)
	}

	return auditRoles{assign: assign, shadow: shadow, shadowWriter: shadowWriter, writer: writer, mutant: mutant, critic: critic, chatterFor: chatterFor, meters: meters, tools: in.toolProbe.toolsFor(assign), providers: in.seats.providers()}, nil
}

// runSubject is the FILE-and-repo half of a RunSpec: everything
// prepareAuditJail and the git lookups resolved, as distinct from the
// flag-and-model half that localAuditInput and auditRoles already carry.
// Grouping it keeps newAuditRunSpec to three parameters instead of eleven.
type runSubject struct {
	repo, commit         string
	codePath, code       string
	devTestPath, devTest string
	lang, importPath     string
	// landing is the wiring's AuthoredLanding — the same value the scorer
	// and validator write with (jailWiring.landing).
	landing advpool.AuthoredLanding
	// authoredTestPath is where the wiring's scorer writes the authored
	// test (JailScorer.AuthoredTestPath), so the verdict judges that file.
	authoredTestPath string
	// inv is the resolved test command (auditJailPrep.inv).
	inv lang.Invocation
}

// orArgv returns a when it has words, else b. The narrowed and the base
// command are two different things and only one caller ever sets both; this
// keeps "unset means the base IS the check command" in one place.
func orArgv(a, b []string) []string {
	if len(a) > 0 {
		return a
	}
	return b
}

// newAuditRunSpec assembles one file's RunSpec from the resolved flags, the
// resolved role models, and the prepared subject.
//
// It is a FUNCTION, not the inline literal it used to be, because the
// CLI→RunSpec seam had no test at all — and that is exactly what hid the
// challenger writer being resolved, credential-checked, written into the cache
// key and into the signed record's ModelsByRole, and then never placed on the
// RunSpec any consumer reads. Every seat model this run will use is now
// assembled in one testable place.
// normalizedConcurrency turns the workspace substrate's raw probe answer
// into the Concurrency a Verdict carries.
//
// A nil pointer, or any Trees < 1, is the ONE "not recorded" state and stays
// the zero value — it is NOT rounded up to 1. The jail substrate never sets
// in.concurrency at all (it scores in N disposable jails, not trees), so a
// normalized "1" there would print, store and SIGN a measurement nothing
// made. A real workspace measurement of one tree IS Trees 1 and is disclosed
// like any other; what is never disclosed is the absence of a measurement.
func normalizedConcurrency(d *adequacy.Disclosure) advpool.Concurrency {
	if d == nil || d.Trees < 1 {
		return advpool.Concurrency{}
	}
	// Shared rides along with the count: the dep dirs every tree links are
	// half the disclosure, and a reader told "6 trees" without them cannot
	// see the one channel between those trees.
	return advpool.Concurrency{Trees: d.Trees, Note: d.Note, Shared: d.Shared}
}

// mutantRoundCost is the measured cost of one round of Trees mutants, and
// the run it was measured on (advpool.RunSpec.MutantRoundCostFrom). It is
// the pool's rebuild run where one was made: one run of the file changed so
// it must recompile and relink, in a tree the baseline-stability runs
// warmed, which is the cost a mutant pays. It is measured alone, so Trees
// mutants at once can each take longer; the fit plans only half the
// deadline for the dev pass (advpool's fitShare). Without a rebuild run it
// is half the concurrency probe, which ran the file's command in every tree
// at once twice (baseline, canary): one round under the dev pass's
// contention where a tree's first run is warm, but half a cold build where
// it builds from scratch, as every Swift tree does. That was the only
// measure until 2026-11-30, and on taplin/Lariat it said 52 s a round where
// mutants took a median 7-8 s. 0, "" whenever neither ran or there is one
// tree.
func mutantRoundCost(d *adequacy.Disclosure) (time.Duration, string) {
	if d == nil || d.Trees < 2 {
		return 0, ""
	}
	// The rebuild run first: it is what a mutant pays. Half the probe was
	// half a cold build wherever a tree's first run builds from scratch
	// (TestTheBudgetIsFittedToTheRebuildRunNotTheColdProbe).
	if d.RebuildDuration > 0 {
		return d.RebuildDuration, advpool.RoundCostRebuildRun
	}
	if d.ProbeDuration <= 0 {
		return 0, ""
	}
	return d.ProbeDuration / 2, advpool.RoundCostProbe
}

// poolDuration is what the workspace substrate spent before it could score
// anything: copying the checkout into N private trees, probing them with the
// baseline and the canary, and the rebuild run that floors the per-mutant cap
// (rebuildFloor). All three come from the ONE Disclosure the job's pool
// wrote, so the number on the verdict is the number the pool actually
// measured, not a second derivation.
//
// nil is the jail substrate, which builds no trees and has nothing to
// disclose; a pool of one copies and probes nothing, and a language with no
// rebuild run runs none, each reporting zero. A phase that did not happen is
// stored as NULL.
func poolDuration(d *adequacy.Disclosure) time.Duration {
	if d == nil {
		return 0
	}
	return d.CopyDuration + d.ProbeDuration + d.RebuildDuration
}

// measureRebuild is the rebuild run's seam, a variable for the reason
// newWorkspacePool is one: a test counts the runs and stands in the outcomes
// a real run cannot cheaply produce.
var measureRebuild = (*adequacy.WorkspacePool).MeasureRebuild

// rebuildFloor gives the file's grading runs a measured rebuild run to floor
// the per-mutant cap on (adequacy.WorkspacePool.MeasureRebuild), in every
// language: the run is made on lang.RebuildProbe's change to the file, and
// the pool keeps that probe for the re-probe that confirms a timed-out
// mutant's kill (adequacy.RebuildProbeJail). It runs nothing when the
// operator named --test-timeout (testTimeout), a cap no floor reaches.
//
// took is the run's wall clock (0 when none ran), for the pool phase of the
// file's timing. record is the file row's CapFloor: the run that set the
// floor (capFloorOf), "none: <why>" when a run was due and gave no floor, ""
// when none was due. A run that gave no floor is said by the scan, from that
// record (capFloorNoneLine, in localExecutor.Execute: only certify --repo
// builds a workspace pool, and a file's own stdout is discarded there), and
// the audit goes on with the cap it would have had. An error is returned, and
// the file is not graded, only when the floor is over the ceiling (a run cut
// off at its timeout included: it is slower than any that finished) or the
// checkout was not put back.
func rebuildFloor(ctx context.Context, pool *adequacy.WorkspacePool, plug lang.Plugin, codeKey string, code []byte, cmd []string, testTimeout time.Duration) (took time.Duration, record string, err error) {
	if !adequacy.CapFloorApplies(testTimeout) || len(cmd) == 0 {
		return 0, "", nil
	}
	probed, perr := lang.RebuildProbe(plug, string(code))
	if perr != nil {
		return 0, "none: " + perr.Error() + ", so no rebuild run was made", nil
	}
	took, err = measureRebuild(pool, ctx, map[string]string{}, codeKey, string(code), probed, cmd)
	var re *adequacy.RestoreError
	switch {
	case err == nil:
		return took, capFloorOf(pool), nil
	case errors.As(err, &re):
		return took, "", fmt.Errorf("the rebuild run of %s could not put the checkout back: %w", codeKey, err)
	case errors.Is(err, adequacy.ErrRebuildOverCeiling):
		return took, "", fmt.Errorf("%s cannot be graded: %w", codeKey, err)
	default:
		return took, "none: " + err.Error(), nil
	}
}

func newAuditRunSpec(in localAuditInput, roles auditRoles, subj runSubject) advpool.RunSpec {
	// 0 is not "5": it is "derive the budget from the file's complexity" —
	// see advpool.PlanShards. Only an operator who typed --n-mutants sets
	// the per-seat number by hand, and the verdict says which it was.
	n := in.nMutants
	if n < 0 {
		n = 0
	}
	rs := advpool.RunSpec{
		Repo: subj.repo, Commit: subj.commit, Goal: strings.TrimSpace(in.goal),
		CodePath: subj.codePath, Code: subj.code,
		DevTestPath: subj.devTestPath, DevTestCode: subj.devTest,
		Landing: subj.landing, AuthoredTestPath: subj.authoredTestPath,
		// Quoted, not space-joined: TestCmd is a STRING that gets re-split
		// downstream, and a plain Join is not reversible — an argument
		// containing a space (an inline -e script, --filter="a b") comes back
		// as several arguments and the command that runs is not the one the
		// operator typed. Pairs with adequacy.ShellSplit.
		// The BASE command, never the narrowed one: the run's Selection is
		// applied downstream, per pass (advpool.DevCommand at the driver's
		// dev and shadow call sites; JailScorer.authoredCmd for the authored
		// pass), so narrowing here would narrow twice and would drop the
		// authored test from the pool's own pass. Empty baseArgv is the
		// `--local` path, where checkArgv IS the base.
		TestCmd: adequacy.ShellJoin(orArgv(in.baseArgv, in.checkArgv)),
		// What lang.Resolve found about that command, so the driver's
		// one-test and list commands go through the same package script.
		Invocation: subj.inv,
		Selection:  in.selection,
		// The map the Selection was made from, and the checkout it was made
		// for: the same two values the scorer carries (buildJailWiring), so
		// the dev pass and the authored pass build from one row and one
		// grain.
		SelectionMap: in.selectionMap,
		RepoDir:      in.repoDir,
		// Concurrency carries the workspace substrate's probe answer onto
		// the RunSpec the driver actually reads — the ONLY hop that does,
		// so every verdict, report line and ledger row can disclose how
		// many trees scored this file, or why it only got one. Normalized
		// here, not left to the reader: a nil pointer (the jail substrate,
		// which builds no trees at all) or a zero Trees (never a fact the
		// probe itself asserts) both mean "one tree, no note" — writing
		// that out as Trees 1 is what keeps a signed record from ever
		// reading "trees: 0", a claim nothing measured.
		Concurrency: normalizedConcurrency(in.concurrency),
		// The two phases the DRIVER cannot time, measured by the code that
		// ran them: the scan's one instrumented selection pass, and the
		// workspace pool's copies plus its concurrency probe. Both are zero
		// for a caller that did neither, and zero reaches the ledger as NULL
		// — see advpool.RunSpec.SelectionDuration.
		SelectionDuration: in.selectionDuration,
		PoolDuration:      poolDuration(in.concurrency),
		// The clock the budget is fitted to (advpool.PlanShards): the
		// per-file deadline, and a MEASURED cost of one round of mutants —
		// half the probe, which ran this file's own selected command in
		// every tree twice. 0 when no probe ran (a pool of one, the jail),
		// and then nothing is fitted and nothing claims to have been.
		Deadline:  in.timeout,
		NMutants:  n,
		Lang:      subj.lang,
		MaxShards: resolveMaxShards(in.maxShards),
		// Both challenger seats, from the SAME resolved struct the
		// RoleAssignment was built from — so a seat that is named, paid for and
		// recorded is also a seat the driver can actually run.
		ShadowModel:       roles.shadow,
		ShadowWriterModel: roles.shadowWriter,
		ShadowSelection:   in.shadowSelection,
		SeatTools:         roles.tools,
		SeatProviders:     roles.providers,
		SeatedBy:          in.seating.SeatedBy,
		SeatEvidence:      in.seating.SeatEvidence,
		// HOW the writer attacks. The CLI's default is per-survivor; an
		// EMPTY value here means batched, which is what a caller outside the
		// CLI (the brain, a test) gets — see RunSpec.WriterMode.
		WriterMode: in.writerMode,
		Matrix:     in.matrix,
		ImportPath: subj.importPath,
		// nil = generate, exactly as every caller did before --mutants existed.
		PresetMutants: in.presetMutants,
	}
	if in.prior != nil {
		// SAME BYTES ONLY: a prior recorded against other bytes describes
		// another file. Refused per file, said on the report, never applied.
		sum := sha256.Sum256([]byte(subj.code))
		tried, perr := in.prior.For(subj.codePath, hex.EncodeToString(sum[:]))
		switch {
		case errors.Is(perr, prior.ErrDifferentVersion):
			rs.PriorSource = in.prior.Source + " (refused: recorded against a different version of this file)"
		case errors.Is(perr, prior.ErrNoVersion):
			rs.PriorSource = in.prior.Source + " (refused: recorded with no version of this file to match against)"
		case len(tried) > 0:
			rs.Prior = prior.Render(tried)
			rs.PriorsApplied = len(tried)
			rs.PriorDigest = prior.Digest(tried)
			rs.PriorSource = in.prior.Source
		}
	}
	rs.MutantRoundCost, rs.MutantRoundCostFrom = mutantRoundCost(in.concurrency)
	return rs
}

// auditRunSubject is the subject a run's verdict names: the caller's own
// when it already resolved one (localAuditInput.subjectResolved: the repo
// scan, and certify --local), else resolveSubject's rule over the flags as
// typed.
func auditRunSubject(in localAuditInput) (repo, commit string, err error) {
	if in.unattributed {
		return "", "", nil
	}
	if in.subjectResolved {
		return strings.TrimSpace(in.repo), strings.TrimSpace(in.commit), nil
	}
	repo, commit, _, err = resolveSubject(in.repo, in.commit, in.repoDir)
	return repo, commit, err
}

// auditOneFile runs ONE file's complete adversarial-pool audit in-process and
// returns the converged verdict. This is the whole of what `corral certify
// --local` does between parsing its flags and writing its --out/--record
// files, extracted so the repo scan (and later a hosted worker) drives the
// SAME implementation rather than a second copy that would drift.
//
// It prints the run's human-readable progress and the rendered verdict to
// in.stdout, but never prints its errors: those come back typed (see
// localAuditError) so each caller can prefix and exit as its own mode
// requires.
func auditOneFile(ctx context.Context, in localAuditInput) (advpool.Verdict, error) {
	stdout, stderr := in.stdout, in.stderr
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	var zero advpool.Verdict

	// Budget defaults — the same values `certify --local`'s flags carry, kept
	// here so every caller of the seam (scan job, hosted worker) inherits them
	// rather than each re-deciding what "no budget given" means.
	timeout := in.timeout
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	poll := in.poll
	if poll <= 0 {
		poll = 2 * time.Second
	}

	plug, err := resolveAuditPlugin(in)
	if err != nil {
		return zero, err
	}
	if in, err = scopeAuditInput(in, plug); err != nil {
		return zero, err
	}

	// Resolve the models, enforce decorrelation, and prove the provider key is
	// present BEFORE doing any I/O — an operator override that collapses
	// critic==writer, or a missing key, must fail fast, not after opening
	// stores and a jail.
	roles, err := resolveAuditRoles(in, stderr)
	if err != nil {
		return zero, err
	}
	assign, shadow := roles.assign, roles.shadow
	writer, mutant, critic := roles.writer, roles.mutant, roles.critic
	chatterFor := roles.chatterFor

	// Read the subject + its dev test and build the jail-backed wiring for
	// them. Single-file mode keys by BASENAME (a flat scaffold; the adequacy
	// jail refuses absolute/`..` keys); repo-aware mode seeds the jail with
	// the whole cloned tree and keys the file under audit by its
	// REPO-RELATIVE path, so a mutant overwrites the real file in context and
	// the project's own tests (which import the package) resolve.
	prep, err := prepareAuditJail(ctx, in, plug, timeout, stdout)
	if err != nil {
		prep.cleanup()
		return zero, err
	}
	// Release any Go-vendor staging dir once the run completes (the jail
	// bind-mounts vendor/ from it, so it must outlive scoring).
	defer prep.cleanup()
	tp, code, devTest := prep.testPath, prep.code, prep.devTest
	scorer, validator, jailEnum := prep.wiring.scorer, prep.wiring.validator, prep.wiring.jailEnum
	codeKey, devTestKey := prep.wiring.codeKey, prep.wiring.devTestKey

	// Open the ephemeral queue — one run, one claimant, discarded on return.
	qdir, err := os.MkdirTemp("", "corral-local-queue-")
	if err != nil {
		return zero, auditErr("temp queue dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(qdir) }()
	q, err := queue.Open(filepath.Join(qdir, "queue.sqlite3"))
	if err != nil {
		return zero, auditErr("opening queue: %v", err)
	}
	defer func() { _ = q.Close() }()

	// Build the pure driver over the REAL jail-backed scorer/validator and the
	// REAL certify-chain signer.
	d, err := advpool.NewDriver(q, scorer, validator, assign, localCertifyThreshold)
	if err != nil {
		return zero, auditErr("%v", err)
	}
	// A nil openStore means UNSIGNED on purpose: the repo scan (H1a) produces
	// a report, not a sealed statement — signing/anchoring is H1c. Never
	// half-sign: no store, no Signer at all.
	if in.openStore != nil {
		st, k, serr := in.openStore()
		if serr != nil {
			return zero, auditErr("%v", serr)
		}
		d.Signer = interruptGuardSigner{advpool.CertSigner{Key: k, Store: st, Witness: nil}}
	}
	d.Enumerator = jailEnum
	// --record-mutants: nil leaves the driver recording nothing, which is
	// every pre-existing caller's position.
	d.MutantSink = in.mutantSink

	// --record: the tape sink is the driver's EventSink (pool reasoning beats)
	// and is also fed the task lifecycle + findings from the drive loop below,
	// so one ordered stream is the tape. nil = no tape (rec.add is nil-safe).
	rec := in.record
	if rec != nil {
		d.Events = rec
	}
	// `certify --repo`'s position: no tape, but the scan's own event sink —
	// see localAuditInput.eventSink's doc for why the two are mutually
	// exclusive in practice.
	if in.eventSink != nil {
		d.Events = in.eventSink
	}
	actorFor := func(role string) string { return recordActor(role, assign[role]) }
	// The wall-clock backstop: a run that hasn't converged by --timeout is signed
	// as a needs-review verdict and returned, so the CLI always gets an answer.
	//
	// When a shadow model is configured, RunDeadline itself must carry the SAME
	// allowance the outer context bound gets below (see outerBound) — NOT just
	// the scoring-side credit runShadowPass already gives back (see
	// advpool.ShadowTimeBudget). The challenger's mutant-GENERATION LLM calls
	// happen in runReadyTasks, entirely outside the driver, so nothing credits
	// that wall-clock to the deadline the way runShadowPass credits shadow
	// SCORING. With the swarm auto-sized to localSwarmAutoCap and shadow
	// roughly doubling generator calls, that uncredited generation time can by
	// itself push a run's elapsed wall-clock past RunDeadline before it
	// converges — and Tick's timeout path (see timeoutVerdict) then forces
	// StatusNeedsReview. That is shadow work changing the verdict's Status,
	// the exact breach the shadow budget exists to prevent, just via the
	// generation channel instead of the scoring one. Widening RunDeadline
	// itself closes it: see resolveRunDeadline.
	d.RunDeadline = resolveRunDeadline(timeout, shadow)

	// Resolve repo/commit for the signed subject. An explicit --repo/--commit
	// wins; otherwise git is asked about --repo-dir (see localSubject), NOT the
	// process cwd. What git cannot answer stays "" — the old "local" literal
	// was an invented identity that the store rows and the signed subject then
	// carried as if it were a repository. Both callers that write a ledger
	// entry (certify --local and the repo scan) resolve the subject before
	// calling here (subjectResolved), and the identity word with it, so this
	// only hands their decision on.
	repo, commit, serr := auditRunSubject(in)
	if serr != nil {
		return advpool.Verdict{}, auditUsageErr("%v", serr)
	}
	// What the finished run measured, handed to the caller's own destination
	// (see localAuditInput.telemetry).
	d.Telemetry = in.telemetry

	// The bug-catching scorecard feed — the ONLY thing that makes the shadow
	// head-to-head durable: BugCatch was previously wired solely in the brain,
	// and the brain never sets a ShadowModel, so on the only path where a
	// challenger actually runs, every comparison row was computed and
	// discarded. Opening it is best-effort on purpose: metrics are NOT the
	// gate, so a store that will not open must warn and let the audit run,
	// never abort it.
	// An empty bugCatchDB means the caller wants no scorecard feed at all (the
	// repo scan's position: N concurrent audits must not contend on one
	// single-process DuckDB file).
	var shadowRowsRecorded *int64
	if strings.TrimSpace(in.bugCatchDB) != "" {
		var closeBugCatch func()
		closeBugCatch, _, shadowRowsRecorded = wireLocalBugCatch(d, in.bugCatchDB, repo, commit, stderr)
		defer closeBugCatch()
	}
	// The critic feed, on the same terms. Wired here for the same reason the
	// scorecard feed is: the brain was the only place CriticFindings was ever
	// attached, so on the path everyone actually runs, every critic finding was
	// computed, printed once and discarded — leaving `corral scorecard`'s
	// C-PREC column permanently empty for anyone without a brain.
	var criticRowsRecorded *int64
	if strings.TrimSpace(in.criticScoreDB) != "" {
		var closeCritic func()
		closeCritic, _, criticRowsRecorded = wireLocalCriticScore(d, in.criticScoreDB, repo, commit, stderr)
		defer closeCritic()
	}
	_ = criticRowsRecorded

	// The writer-seat correlation feed, on the same terms. Wired ONLY here
	// because `certify --local` is the only command that can set
	// RunSpec.ShadowWriterModel — and until this existed, advpool computed the
	// pair, found d.MutantAttempts nil, and threw every row away.
	var attemptRowsRecorded *int64
	if strings.TrimSpace(in.mutantAttemptsDB) != "" {
		var closeAttempts func()
		closeAttempts, _, attemptRowsRecorded = wireLocalMutantAttempts(d, in.mutantAttemptsDB, repo, commit, stderr)
		defer closeAttempts()
	}

	rs := newAuditRunSpec(in, roles, runSubject{
		repo: repo, commit: commit,
		codePath: codeKey, code: string(code),
		devTestPath: devTestKey, devTest: string(devTest),
		lang: plug.Name(), importPath: prep.importPath,
		landing:          prep.wiring.landing,
		authoredTestPath: prep.wiring.scorer.AuthoredTestPath(codeKey),
		inv:              prep.inv,
	})

	// Signatures are best-effort (mirrors the brain's StartRun): a failure just
	// degrades the prompt to no signatures, never refuses the run. serr is
	// kept for regionsLine, which says why when the grammar did not read the
	// whole file.
	sigs, serr := repoindex.ExtractSignatures(rs.Code, rs.Lang)
	if serr != nil {
		sigs = nil
	}

	// --mutants-from: this file's tool mutants, capped by the SAME budget the
	// generator seats are asked for (PlanShards is pure, and the driver
	// calls it again on this spec, so the two cannot disagree), decided
	// before the run starts so they join the exam the dev pass grades.
	toolShares := map[string]int{} // the exam's tool mutants beside a generator seat, by tool label
	if len(in.toolSources) > 0 {
		_, toolBudget := advpool.PlanShards(sigs, rs)
		tms, terr := in.toolSources.forFile(codeKey, code, toolBudget.Total)
		if terr != nil {
			// terr's RecordedDetail (the report by sha256) rides on causes.
			return zero, auditUsageErr("%v", terr)
		}
		for _, tm := range tms {
			fmt.Fprintln(stdout, tm.line)
			if in.toolNote != nil {
				in.toolNote(tm.line)
			}
			if in.toolSink != nil {
				in.toolSink(tm.counts)
			}
			if !in.toolSources.toolOnly() {
				toolShares[tm.src.label] += len(tm.fm.Taken)
			}
		}
		if aerr := applyAll(&rs, tms); aerr != nil {
			return zero, aerr
		}
	}

	if err := d.StartRun(localMissionID, rs, sigs); err != nil {
		return zero, auditErr("starting run: %v", err)
	}

	// Exactly what sits in the seat: the model, or off when the tool is the
	// only source (the herd check refuses an empty seat in every other case),
	// and the tool beside a model when both grade.
	generatorSeat := mutant
	switch {
	case in.toolSources.toolOnly():
		generatorSeat = "off (" + in.toolSources.names() + " mutants only)"
	case len(in.toolSources) > 0:
		generatorSeat = mutant + " + " + in.toolSources.names() + " mutants"
	}
	fmt.Fprintf(stdout, "auditing %s against its own tests — mutant-generator=%s test-writer=%s test-critic=%s\n",
		in.codePath, generatorSeat, writer, critic)

	// The outer context bound is slightly beyond the driver's own RunDeadline
	// (which already carries the shadow allowance — see resolveRunDeadline) so
	// the driver gets the chance to emit its signed timeout verdict before ctx
	// cancels the loop. Layered on the CALLER's ctx, so a scan-wide cancel
	// still reaches every in-flight file.
	outerBound := resolveRunDeadline(timeout, shadow) + 30*time.Second
	ctx, cancel := context.WithTimeout(ctx, outerBound)
	defer cancel()

	// Size the concurrent audit swarm and say so out loud — the "won't bankrupt
	// me / won't melt the box" bound made visible. Independent role tasks run in
	// parallel up to this bound; it's clamped to the host's cores (auto) or the
	// operator's --swarm budget.
	swarm := resolveModelConcurrency(in.swarm)
	d.MatrixWorkers = swarm
	if in.swarm > 0 {
		fmt.Fprintf(stdout, "swarm: %d concurrent model calls (--swarm budget)\n", swarm)
	} else {
		fmt.Fprintf(stdout, "swarm: %d concurrent model calls (default; --swarm overrides)\n", swarm)
	}
	shards, budget := advpool.PlanShards(sigs, rs)
	fmt.Fprintln(stdout, regionsLine(shards, sigs, serr))
	// A replay grades a recorded exam, so it has no budget to disclose; a
	// tool-only exam does, because the budget capped the tool's sample.
	if rs.PresetMutants == nil || len(in.toolSources) > 0 {
		fmt.Fprintf(stdout, "mutants: %s\n", budget.WithTools(toolShares))
	}
	// len(shards) is the shadow seat count too — one challenger per PRIMARY
	// region, never a separate partition (see RoleMutantGeneratorShadow).
	// BuildDAG only fans the challenger out alongside a SHARDED run, so an
	// unsharded file gets no shadow seat at all: say nothing rather than
	// announce "0 challenger seats", which is noise about work that was never
	// going to happen. The claim that anything was actually RECORDED cannot
	// be made yet — see the print after driveLocalRun below.
	if shadow != "" && len(shards) > 0 {
		fmt.Fprintf(stdout, "shadow: %d challenger seat(s) (%s) — a head-to-head measurement, never gating\n", len(shards), shadow)
	}

	// PREFLIGHT, before a single model call: would the project's own test
	// command actually RUN the test this audit is going to author?
	//
	// If it would not, everything downstream still happens — mutants get
	// planted, the suite gets scored, money gets spent — and the verdict comes
	// back with proven_missed: 0 plus a note telling the operator to widen
	// their command and run the whole thing again. The check costs one jail
	// execution and no inference, so paying for it afterwards was never a
	// trade, just an ordering mistake. Refuse here, and name the fix.
	//
	// Asked about the command the AUTHORED PASS actually runs, not rs.TestCmd
	// (the base): under selection that pass NAMES the authored test's own
	// path, so a project whose discovery config would never find it collects
	// it anyway. Checking the base command refused those audits for a problem
	// the run had already solved.
	//
	// Each unreached outcome is refused for what it is (preflightRefusal):
	// only a control run that PASSED shows the command does not run the test.
	authoredArgv := scorer.AuthoredCommand(rs.CodePath, adequacy.ShellSplit(rs.TestCmd))
	if scorer.BaseFiles != nil {
		if reach, cerr := scorer.AuthoredTestReach(ctx, rs.CodePath, rs.Code, authoredArgv); cerr == nil {
			if rerr := preflightRefusal(reach, rs.Landing, rs.CodePath, rs.DevTestPath); rerr != nil {
				return zero, rerr
			}
		}
	}

	verdict, err := driveLocalRun(ctx, d, q, localMissionID, chatterFor, poll, time.Sleep, stdout, rec, actorFor, swarm)
	if err != nil {
		// The meters are exercised INSIDE driveLocalRun — a seat can dispatch
		// several calls before an infrastructure failure (a closed queue, a
		// marshalling error) aborts the run partway through. That spend
		// already happened and already cost money; losing it from the
		// returned verdict is how a scan's totals would undercount a file
		// that errored after spending, not before. Stamped on the zero
		// verdict this returns — the failure state, not a fabricated success
		// — so the caller's scan-wide total (built by summing every file's
		// own ModelCalls) still includes it.
		zero.ModelCalls = modelCallsFromMeters(roles.meters)
		return zero, auditErr("%v", err)
	}
	// Carried onto the verdict from the SAME meters localChatterFor wrote
	// into — never re-derived — so the ledger and warehouse (once --record
	// or --push carry this verdict onward) match exactly what this run's
	// stdout line reports below.
	verdict.ModelCalls = modelCallsFromMeters(roles.meters)

	av := advVerdictFromPool(*verdict)
	renderAdvVerdict(stdout, in.codePath, av)
	renderModelSpend(stdout, verdict.ModelCalls)
	if line := budgetLine(in.tokenBudget, 0); line != "" {
		fmt.Fprintln(stdout, line)
	}

	// --matrix: print the per-test adequacy summary + delete-candidate list.
	// st.Matrix is nil unless --matrix was set AND the phase actually ran
	// (see advpool.RunState.Matrix's doc comment) — the summary is entirely
	// opt-in and silent otherwise.
	if st, ok := d.RunStatus(localMissionID); ok && st.Matrix != nil {
		renderMatrixSummary(stdout, *st.Matrix)
		rec.add("pool_matrix", "corral-advpool", in.codePath, matrixTapeDetail(*st.Matrix))
	}

	// The "recorded to the scorecard" claim can only be made in PAST TENSE
	// once it is actually true: printing it unconditionally whenever shadow is
	// enabled was false in three cases — the metrics store failed to open (and
	// that warning goes to stderr BEFORE this line ran, so stdout alone read
	// as an unqualified false claim), the run hit its deadline (the timeout
	// path signs a verdict but never calls the metrics sink), or every shadow
	// seat ended unmeasured (a provider failure, or the shadow budget skip —
	// NOT a parse failure, which is deliberately recorded as measured=true,
	// dropped=true and DOES emit a row). shadowRowsRecorded is nil (metrics store never
	// opened) or 0 (opened, but nothing landed) in exactly those cases, so
	// this only fires once rows are actually sitting in the store.
	if shadow != "" && len(shards) > 0 && shadowRowsRecorded != nil {
		if n := atomic.LoadInt64(shadowRowsRecorded); n > 0 {
			fmt.Fprintf(stdout, "shadow: recorded %d row(s) to the scorecard\n", n)
		}
	}

	// Same PAST-TENSE discipline for the challenger WRITER's head-to-head, and
	// the same silence when nothing landed: a challenger that was named but
	// ended unmeasured, or a primary that never genuinely graded, writes no
	// rows PAIR-OR-NOTHING and must not be reported as if it had.
	if rs.ShadowWriterModel != "" && attemptRowsRecorded != nil {
		if n := atomic.LoadInt64(attemptRowsRecorded); n > 0 {
			fmt.Fprintf(stdout, "shadow-writer: recorded %d per-mutant outcome(s) for the two writer seats\n", n)
		}
	}

	// The readout after the verdict: the baseline's flaky tests and the
	// pool's authored test(s), with where they go.
	if st, ok := d.RunStatus(localMissionID); ok {
		printLocalReadout(stdout, *verdict, st, tp)
	}

	return *verdict, nil
}

// printLocalReadout is certify --local's readout after the verdict, every
// line of it through a rendering certify --repo shares: the tests the dev
// pass's baseline passed only on a retry (flakyBaselineNote, as --repo's
// scan line), then the pool's authored test and every proven part that
// would not merge, each with where it goes (authoredTestDestination — read
// off the verdict's AuthoredLanding, the field --repo prints and the ledger
// keeps). tp is the dev test, the target for a test that is a file of its
// own.
func printLocalReadout(w io.Writer, v advpool.Verdict, st advpool.RunState, tp string) {
	if note := flakyBaselineNote(v.BaselineFlaky); note != "" {
		fmt.Fprintf(w, "%s\n", note)
	}
	appendTo := v.AuthoredLanding
	if strings.TrimSpace(st.AuthoredTest) != "" {
		fmt.Fprintf(w, "\nthe herd authored a test that catches a gap your suite missed — %s:\n\n", authoredTestDestination(appendTo, tp))
		fmt.Fprintln(w, strings.TrimRight(st.AuthoredTest, "\n"))
	}
	// And every proven part the language's concatenator would not fold into
	// that file. Each is a test that was written, compiled and RUN to kill
	// the survivor it names, so it must reach the operator whole — see
	// reposcan.WeakFile.AuthoredExtra.
	for _, p := range st.AuthoredExtra {
		fmt.Fprintf(w, "\nproven test for survivor %s — %s:\n", p.MutantID, authoredExtraDestination(appendTo, "a SEPARATE file, it cannot be merged with the one above"))
		if r := strings.TrimSpace(p.Reason); r != "" {
			fmt.Fprintf(w, "  why: %s\n", r)
		}
		fmt.Fprintln(w, "")
		fmt.Fprintln(w, strings.TrimRight(p.Source, "\n"))
	}
}

// jailWiringInput bundles the inputs buildJailWiring needs. It is a params
// struct only to keep the signature readable — every field is a plain input,
// none optional.
type jailWiringInput struct {
	// landing is the checked landing (auditLanding); the repo branches turn
	// it into the wiring's AuthoredLanding.
	landing     pairing.Landing
	iso         sandbox.Isolator
	timeout     time.Duration
	testTimeout time.Duration
	codePath    string
	testPath    string
	repoDir     string
	langName    string // resolved language plugin name — drives dependency vendoring
	fsPath      func(string) string
	code        []byte
	devTest     []byte
	checkArgv   []string
	baseArgv    []string
	// inv is the resolved test command (auditJailPrep.inv); zero answers
	// as a bare checkArgv.
	inv            lang.Invocation
	selection      lang.Selection
	selectionMap   testmap.Map // localAuditInput.selectionMap
	bindDirFlag    []string
	noBindDepsFlag bool
	seedLimit      int64 // localAuditInput.seedLimit
	stdout         io.Writer
	seed           *repoSeed        // non-nil: use this prebuilt, SHARED seed instead of building one
	seedSink       func([]seedSkip) // localAuditInput.seedSink
	substrate      string           // "" or substrateJail = the bwrap jail (today's behavior); substrateWorkspace = mutate repoDir in place, no jail
	// mutantConcurrency is how many mutants this file scores at once — on
	// the jail substrate, that many disposable jails; on the workspace
	// substrate, that many PRIVATE TREES in the pool. See
	// localAuditInput.mutantConcurrency.
	mutantConcurrency int
	// noFailFast mirrors localAuditInput.noFailFast.
	noFailFast bool
	// concurrency is localAuditInput.concurrency, threaded through: the
	// workspace branch writes the probe's answer there. nil records nothing.
	concurrency *adequacy.Disclosure
	// pool is localAuditInput.pool, threaded through: the job's one pool,
	// filled in here on first use and closed by the job's owner. nil means
	// this wiring builds and owns a pool of its own.
	pool *workspacePool
	// runCache is localAuditInput.runCache, threaded through: where the
	// wiring records what it decided about the run cache. nil records nothing.
	runCache *string
	// capFloor is localAuditInput.capFloor, threaded through. nil records
	// nothing.
	capFloor *string
}

// Substrate names for jailWiringInput.substrate / localAuditInput.substrate,
// assigned (not re-spelled) from reposcan's constants so the value that
// selects which substrate RUNS and the value that later gets recorded as
// what ran (reposcan.KeyInputs.Substrate) can never drift apart. "" is
// equivalent to substrateJail — the zero value must be today's shipped
// behavior so every existing caller (which never sets this field) is
// unaffected.
const (
	substrateJail      = reposcan.SubstrateJail
	substrateWorkspace = reposcan.SubstrateWorkspace
)

// workspaceFromSeed returns a private copy of the seed's workspace text with
// overlay applied. The seed is SHARED across concurrent jobs and must never be
// mutated; this copies string headers, not bytes, so it is cheap even for a
// large tree.
func workspaceFromSeed(seed repoSeed, overlay map[string]string) map[string]string {
	w := make(map[string]string, len(seed.files)+len(overlay))
	for k, v := range seed.files {
		w[k] = v
	}
	for k, v := range overlay {
		w[k] = v
	}
	return w
}

// workspacePool is ONE file-job's pool of private trees, threaded through
// the job the way repoSeed is threaded through a scan's language: built and
// PROBED exactly once, then shared by everything that grades that file.
//
// It has to be a box around the pointer rather than the pointer itself
// because localAuditInput travels BY VALUE from the executor down to
// buildJailWiring, so a pool constructed at the bottom could never be seen at
// the top. That mattered: the first cut built and probed one pool for the
// baseline-stability check and a SECOND for the audit, which is two copies of
// the whole checkout and four probe rounds per file where the design priced
// one — and left the printed disclosure and the recorded one free to
// disagree, since two probes of a flaky suite can answer differently.
//
// Whoever creates the box owns Close: buildJailWiring fills it in and does
// NOT hang the pool off jailWiring.cleanup, because that cleanup is released
// between the baseline and the audit. `certify --local`, which passes no box,
// keeps the old ownership (the wiring's cleanup closes the pool).
type workspacePool struct {
	pool *adequacy.WorkspacePool
	// rebuildDue is set by armRebuild and cleared by the wiring that makes
	// the job's rebuild run (jobRebuildFloor).
	rebuildDue bool
}

// armRebuild asks the job's next wiring to make the pool's rebuild run.
// Execute calls it once the baseline-stability runs have passed, so the run
// is timed on a tree they warmed. Nil-safe: a jail-substrate job has no box.
func (h *workspacePool) armRebuild() {
	if h != nil {
		h.rebuildDue = true
	}
}

// takeRebuild reports whether the rebuild run is due, and clears it.
func (h *workspacePool) takeRebuild() bool {
	due := h.rebuildDue
	h.rebuildDue = false
	return due
}

// jobRebuildFloor makes the file's rebuild run on pool (rebuildFloor) and
// records it: its time in the pool phase of the disclosure, and the floor it
// set, or why it set none, as the file's CapFloor. An error stops the file.
func jobRebuildFloor(ctx context.Context, in jailWiringInput, pool *adequacy.WorkspacePool, codeKey string) error {
	plug, ok := lang.ByName(in.langName)
	if !ok {
		return nil
	}
	// The run goes through the rewrite every grading run on this pool takes
	// (workspaceGradingRewrite, the one the scorer and the validator are
	// handed): a door that runs a command on the grading jail must, or the
	// floor is timed on a command no mutant runs. It was built here by hand
	// without the no-replay half, so on a second audit with the same GOCACHE
	// go replayed a stored result and the floor was the time that took
	// (CR-20261214-12).
	cmd := in.checkArgv
	if rewrite := workspaceGradingRewrite(in); rewrite != nil && len(cmd) > 0 {
		cmd = rewrite(cmd)
	}
	took, record, err := rebuildFloor(ctx, pool, plug, codeKey, in.code, cmd, in.testTimeout)
	if in.concurrency != nil {
		in.concurrency.RebuildDuration = took
	}
	if in.capFloor != nil {
		*in.capFloor = record
	}
	return err
}

// close releases the trees. Nil-safe on both levels: a jail-substrate job has
// no box, and a job that failed before wiring has a box with no pool.
func (h *workspacePool) close() {
	if h == nil || h.pool == nil {
		return
	}
	h.pool.Close()
	h.pool = nil
}

// workspaceRunnerOpts is the option list a workspace pool of trees trees on
// the checkout at repoDir is built with, for the language plug: its per-run
// env, and when there is more than one tree its per-tree env, the lockfile
// every tree must hold when the language declares one (lang.LockfileFor, for
// the audited file codePath; asked only then, since Rust's asks cargo),
// and the language's build directories (lang.BuildDirer).
func workspaceRunnerOpts(plug lang.Plugin, trees int, repoDir, codePath string) []adequacy.WorkspaceOption {
	opts := []adequacy.WorkspaceOption{adequacy.WithPerRunEnv(plug.WorkspaceRunEnv), adequacy.WithSourceMtimeGrain(lang.SourceMtimeGrain(plug))}
	// WithTreeEnv is per-TREE and therefore only meaningful once there is
	// more than one: it gives a copy its own import path (Python) and its
	// own SHARE of the box (Go). The share is DIVIDED — N trees each
	// assuming all cores thrash the machine and can fail the probe on
	// contention alone, downgrading a suite that is perfectly safe. A
	// plugin that implements no lang.TreeEnver gets no tree env, which is
	// the honest answer for a language whose toolchain neither records an
	// absolute import path nor fans out by itself. A pool that downgrades
	// to the checkout itself drops the tree env entirely — see
	// adequacy.NewWorkspacePool.
	if te, ok := plug.(lang.TreeEnver); ok && trees > 1 {
		share := runtime.NumCPU() / trees
		if share < 1 {
			share = 1
		}
		opts = append(opts, adequacy.WithTreeEnv(func(tree string) []string {
			return te.TreeEnv(tree, share)
		}))
	}
	if trees > 1 {
		if rel, ok := lang.LockfileFor(plug, repoDir, codePath); ok {
			opts = append(opts, adequacy.WithLockfile(rel))
		}
	}
	// The audited language's build directories, and only its own: see
	// adequacy.WithBuildDirs. A language that declares none passes none.
	if b, ok := plug.(lang.BuildDirer); ok && trees > 1 {
		opts = append(opts, adequacy.WithBuildDirs(b.BuildDirs()))
	}
	return opts
}

// newWorkspacePool and probeWorkspacePool are the pool's construction and
// probe seams. They exist as variables ONLY so a test can count them: "the
// pool is built once and probed once per file" is a property no assertion
// about the pool itself can see, and the duplicate-construction bug above was
// invisible to every test that looked only at the result.
var (
	newWorkspacePool = adequacy.NewWorkspacePool

	probeWorkspacePool = func(ctx context.Context, p *adequacy.WorkspacePool, base map[string]string, codePath, compliantCode string, testCmd []string) (*adequacy.WorkspacePool, adequacy.Disclosure) {
		return p.Probe(ctx, base, codePath, compliantCode, testCmd)
	}
)

// jailWiring is what buildJailWiring resolves: the jail-backed
// scorer/validator/enumerator, the workspace keys for the code + dev-test files,
// and the read-only dependency binds (empty in single-file mode).
type jailWiring struct {
	scorer    advpool.JailScorer
	validator advpool.JailValidator
	// landing is the ONE AuthoredLanding the scorer, the validator and the
	// RunSpec all carry (see advpool.AuthoredLanding): set once here, read
	// into all three, so they cannot disagree about where the test goes.
	landing    advpool.AuthoredLanding
	jailEnum   advpool.JailEnumerator
	codeKey    string
	devTestKey string
	depBinds   []adequacy.DepBind
	// runCache is the file row's RunCache (see gradingRunCache.Record): what
	// newGradingJail decided about sharing a tool cache among this file's
	// grading runs. "" on a substrate with no jail and for a runner with no
	// run cache.
	runCache string
	// cleanup releases any temp staging dir created for dependency vendoring
	// (see ensureVendored). Always non-nil; a no-op when nothing was staged.
	// The caller MUST defer it after the run completes — the jail bind-mounts
	// vendor/ from the staged copy, so it has to outlive scoring.
	cleanup func()
}

// buildJailWiring resolves the jail-backed scorer/validator/enumerator and the
// workspace keys for a --local run, branching on whether --repo-dir was set.
// Single-file mode keys by BASENAME (a flat scaffold; the adequacy jail
// refuses absolute/`..` keys, so an absolute --code must be normalized here).
// --repo-dir mode seeds the jail with the whole cloned tree and keys the file
// under audit by its REPO-RELATIVE path, so a mutant overwrites the real file
// in context and the project's own tests (which import the package) resolve.
//
// On error, the returned err is already a fully-formatted "corral certify
// --local: ..." message ready to print as-is; the caller always exits 2 for
// a non-nil error from this function (every failure path here is a usage/
// input error, never an internal one).
func buildJailWiring(ctx context.Context, in jailWiringInput) (w jailWiring, err error) {
	w.cleanup = func() {}
	// The source's own tests, read once for all three scorer doors below.
	evidence, err := inlineTestLines(in.codePath, in.langName, in.code)
	if err != nil {
		return w, err
	}
	// If wiring fails AFTER a vendor staging dir was created, release it here —
	// the caller only defers cleanup on the success path.
	defer func() {
		if err != nil && w.cleanup != nil {
			w.cleanup()
			w.cleanup = func() {}
		}
	}()
	// WHICH TEST WAS AWAKE. The test command's runner either can read its
	// failure summary or it cannot; there is no middle answer, and a runner
	// with no FirstFailure (lang.FailureParserFor is nil) leaves every killed_by NULL
	// rather than having an id guessed for it. Resolved ONCE here, off the
	// same in.langName every other plugin lookup in this function uses, and
	// handed to all three scorer wirings so no substrate silently drops the
	// column.
	var failureParser lang.FailureParser
	// A KILL IS CONFIRMED BEFORE IT IS CREDITED (spec 2026-11-02 §5). The
	// runner row that names the failing test is also the one that can run it
	// alone, so the confirmer is resolved here, off the same plugin and
	// invocation, and handed to the same three scorer wirings. A runner with
	// no KillerCmd row leaves it nil, and adequacy confirms by repeating the
	// grading run instead: never an unconfirmed kill.
	var killerCmd adequacy.KillerCmdFor
	if plug, ok := lang.ByName(in.langName); ok {
		failureParser = lang.FailureParserFor(plug, in.inv.WithArgv(in.checkArgv))
		if f := lang.KillerCmdFor(plug, in.inv.WithArgv(in.checkArgv)); f != nil {
			killerCmd = adequacy.KillerCmdFor(f)
		}
	}

	// A KILLED MUTANT NEEDS ONE FAILING TEST. Resolved off the same plugin,
	// in the same place, for the same reason: the flag belongs to the RUNNER
	// (see lang.FailFastArgsFor), and adequacy re-proves the healthy suite still
	// passes with it before a single mutant is graded with it. nil under
	// --no-fail-fast, which is byte-for-byte what corral always did.
	var failFast adequacy.FailFastFor
	if !in.noFailFast {
		if plug, ok := lang.ByName(in.langName); ok {
			failFast = func(cmd []string) (adequacy.FailFastRun, bool) {
				out, stop, ok := lang.FailFastFor(plug, in.inv.WithArgv(cmd))
				return adequacy.FailFastRun{Cmd: out, StopAt: stop}, ok
			}
		}
	}

	if in.substrate == substrateWorkspace {
		// The runner IS the isolation boundary — an ephemeral VM with the repo
		// checked out and the toolchain installed. Nothing to seed, nothing to
		// vendor, nothing to bind: skip the jail entirely.
		if in.repoDir == "" {
			return w, fmt.Errorf("--substrate workspace needs --repo-dir: it mutates a real checkout")
		}
		if len(in.checkArgv) == 0 {
			return w, fmt.Errorf("--repo-dir requires the project's own test command after `--`, e.g. `-- python3 -m pytest tests/test_recipes.py`")
		}
		// Keys first: the concurrency probe below needs the repo-relative
		// path of the file under audit, because what it PROVES is that each
		// tree runs the suite against ITS OWN copy of that file.
		//
		// Same key computation as the jail's repo-aware branch: the mutant
		// overlay must target the repo-relative path adequacy.Score writes.
		ck, rerr := filepath.Rel(in.repoDir, in.fsPath(in.codePath))
		if rerr != nil || strings.HasPrefix(ck, "..") {
			return w, fmt.Errorf("--code %s is not inside --repo-dir %s", in.codePath, in.repoDir)
		}
		dk, derr := devTestKeyIn(in)
		if derr != nil {
			return w, derr
		}
		w.codeKey, w.devTestKey = filepath.ToSlash(ck), dk
		if w.landing, err = authoredLandingFor(in.landing, in.repoDir, in.fsPath, w.codeKey, w.devTestKey); err != nil {
			return w, err
		}

		// EMPTY but NON-NIL. scoreWorkspace (internal/advpool/gate.go:143)
		// branches on BaseFiles != nil: non-nil takes the repo-aware path and
		// uses the run's own TestCmd; nil rebuilds a synthetic single-file
		// scaffold. Empty-non-nil therefore yields a base of {}, so only the
		// mutant is overlaid — the rest of the repo is already on disk and
		// must NOT be rewritten over itself.
		base := map[string]string{}

		// ONE pool per file-job. The job's baseline-stability runner and its
		// audit both come through here, and building a second pool for the
		// second of them would copy the checkout twice and probe it twice —
		// paying 4N suite invocations for a design that priced 2N, and
		// letting the printed disclosure and the recorded one disagree. When
		// the caller supplied a box (localExecutor.Execute, which owns Close
		// for the whole job) the pool is built into it once and reused after.
		var pool *adequacy.WorkspacePool
		if in.pool != nil && in.pool.pool != nil {
			pool = in.pool.pool
		} else {
			// How many mutants this file may score at once — and therefore
			// how many PRIVATE TREES to copy. resolveMutantConcurrency is the
			// only place that number is decided; 1 (every caller that does
			// not set it, `certify --local` included) makes NewWorkspacePool
			// return exactly the WorkspaceRunner on the real checkout this
			// branch has always built: no copy, no probe, no behaviour
			// change.
			trees := in.mutantConcurrency
			if trees < 1 {
				trees = 1
			}

			// WithPerRunEnv wires the resolved language plugin's own
			// per-run environment (e.g. python.go's fresh __pycache__
			// redirect) into EVERY baseline/canary/mutant/authored-test
			// invocation this runner makes — see WithPerRunEnv's and
			// lang.Plugin.WorkspaceRunEnv's doc comments for why this
			// substrate specifically needs it (it mutates the SAME real
			// checkout across every one of those calls, unlike the jail).
			// in.langName was set from the already-resolved plugin's own
			// Name() (see buildJailWiring's caller), so ByName here can only
			// fail if the registry itself changed between resolution and
			// this call — never in practice — and degrades to no extra env
			// rather than failing the whole audit over it.
			var runnerOpts []adequacy.WorkspaceOption
			if plug, ok := lang.ByName(in.langName); ok {
				runnerOpts = workspaceRunnerOpts(plug, trees, in.repoDir, in.codePath)
			}

			built, disc, perr := newWorkspacePool(ctx, in.repoDir, trees, in.timeout, runnerOpts...)
			if perr != nil {
				return w, perr
			}
			if verr := built.Verify(); verr != nil {
				built.Close()
				return w, verr
			}
			// THE PROBE, run before a single mutant is scored and on exactly
			// the files the scorer's own baseline uses: the unmutated subject
			// in every tree at once (does this suite survive N of itself?)
			// and adequacy.CanaryCode in every tree (does each tree import
			// its OWN copy, or did an editable install point them all back at
			// the original checkout?). Either answer being no returns a
			// ONE-tree pool on the real checkout — today's behaviour — with
			// the reason attached, never a parallel run that grades one
			// tree's mutant with another tree's suite.
			//
			// It costs two extra ROUNDS per file — the baseline in all N
			// trees at once, then the canary in all N at once, so 2N suite
			// invocations but only two suite runtimes of wall clock — which
			// is the price of not signing a kill rate the substrate cannot
			// support. A pool of one skips it entirely (Probe returns
			// immediately), so nothing that runs serially today pays for it.
			built, disc = probeWorkspacePool(ctx, built, base, w.codeKey, string(in.code), in.checkArgv)
			if in.concurrency != nil {
				*in.concurrency = disc
			}
			// A pool no box holds is this wiring's alone: no later wiring
			// will use it and nothing warms it first, so its rebuild run is
			// made here. No verb builds one on this substrate.
			if in.pool == nil {
				if err := jobRebuildFloor(ctx, in, built, w.codeKey); err != nil {
					built.Close()
					return w, err
				}
			}
			pool = built
			if in.pool != nil {
				// The job owns it from here: NOT hung off w.cleanup, which is
				// released between the baseline check and the audit.
				in.pool.pool = pool
			} else {
				w.cleanup = pool.Close
			}
		}
		// THE REBUILD RUN of a job's pool, once Execute has armed it
		// (workspacePool.armRebuild), which it does after the file's
		// baseline-stability runs pass and before the audit: those runs have
		// warmed the tree by then, so the run times a rebuild, not a cold
		// build. Made where the pool is built it was, on a pool of one tree,
		// the job's first ordinary run (the probe runs nothing on one tree,
		// and the evidence pass builds elsewhere), and a cold build was
		// recorded as the floor. A discarded warm-up run before it was the
		// other fix; it would add a run to every file, including those whose
		// tree an earlier file had already warmed, where this adds none, and
		// a file whose baseline is not stably green now pays for no rebuild
		// run at all. The floor every cap of this file's grading is derived
		// over (see rebuildFloor), once per file-job.
		if in.pool != nil && in.pool.takeRebuild() {
			if err := jobRebuildFloor(ctx, in, pool, w.codeKey); err != nil {
				return w, err
			}
		}

		// Concurrency is the pool's REAL tree count, read back after the
		// probe rather than the count that was asked for: a downgraded pool
		// has ONE tree, and a scorer told to run six mutants at once against
		// it would queue five of them behind the borrow channel for the whole
		// audit. The number that scores must be the number that exists.
		// The workspace shares no cache of corral's making, but every run
		// uses the operator's own tool cache (GOCACHE), so it takes the
		// runner row's no-replay rewrite (workspaceNoReplay) and then the
		// report flags, through the same door the jail's commands take.
		rewrite := workspaceGradingRewrite(in)
		w.scorer = advpool.JailScorer{Jail: pool, RepoDir: in.repoDir, BaseFiles: base, MutantTimeout: in.testTimeout, DevTestPath: w.devTestKey, Landing: w.landing, Concurrency: pool.Trees(), Lang: in.langName, Selection: in.selection, SelectionMap: in.selectionMap, FailureParser: failureParser, KillerCmd: killerCmd, FailFast: failFast, EvidenceLines: evidence, CommandRewrite: rewrite}
		w.validator = advpool.JailValidator{Jail: pool, RepoDir: in.repoDir, BaseFiles: base, DevTestPath: w.devTestKey, Landing: w.landing, CommandRewrite: rewrite}
		w.jailEnum = advpool.JailEnumerator{Jail: pool, BaseFiles: base}
		// w.depBinds stays nil: there is nothing to bind read-only when the
		// real tree is already present.
		return w, nil
	}
	if in.repoDir != "" {
		if len(in.checkArgv) == 0 {
			return w, fmt.Errorf("--repo-dir requires the project's own test command after `--`, e.g. `-- python3 -m pytest tests/test_recipes.py`")
		}
		var seed repoSeed
		if in.seed != nil {
			// Shared across a scan's jobs: use as-is, and do NOT take ownership
			// of its cleanup — the seedCache owns that for the whole scan.
			seed = *in.seed
		} else {
			// Provision external Go deps for the offline jail (no-op for other
			// langs, non-modules, or already-vendored repos). Seed from the
			// returned dir.
			var serr error
			seed, serr = buildRepoSeed("corral certify --local", in.repoDir, in.langName, in.iso, in.bindDirFlag, in.noBindDepsFlag, in.seedLimit, in.stdout)
			if serr != nil {
				return w, serr
			}
			w.cleanup = seed.cleanup
		}
		if in.seedSink != nil {
			in.seedSink(seed.skipped)
		}
		depBinds := seed.binds
		w.depBinds = depBinds
		ck, rerr := filepath.Rel(in.repoDir, in.fsPath(in.codePath))
		if rerr != nil || strings.HasPrefix(ck, "..") {
			return w, fmt.Errorf("--code %s is not inside --repo-dir %s", in.codePath, in.repoDir)
		}
		dk, derr := devTestKeyIn(in)
		if derr != nil {
			return w, derr
		}
		w.codeKey, w.devTestKey = filepath.ToSlash(ck), dk
		if w.landing, err = authoredLandingFor(in.landing, in.repoDir, in.fsPath, w.codeKey, w.devTestKey); err != nil {
			return w, err
		}
		// The just-read code/test are authoritative in the map (identical to the
		// on-disk copy, but explicit so a mutant overlay targets the right key).
		// A private copy: the seed may be SHARED across concurrent jobs and must
		// never be mutated in place.
		authoritative := map[string]string{w.codeKey: string(in.code)}
		if w.devTestKey != "" {
			authoritative[w.devTestKey] = string(in.devTest)
		}
		repoFiles := workspaceFromSeed(seed, authoritative)
		jail, gc := newGradingJail(in.iso, in.timeout, depBinds, gradingPlugin(in.langName), in.inv.WithArgv(in.checkArgv), in.checkArgv, adequacy.TreeFileReader(repoFiles, depBinds))
		w.closeWithCleanup(jail, in.runCache, in.capFloor, gc, in.testTimeout)
		// enumerator backs the tests×mutants matrix's test-listing step
		// (--matrix). Wired unconditionally off the SAME backend/timeout/binds
		// as jail (bwrapJail satisfies both interfaces) — a nil
		// advpool.Driver.Enumerator makes tickMatrix always skip regardless of
		// RunSpec.Matrix, so wiring it here costs nothing when --matrix is off
		// (the flag is the real gate).
		enumerator := newRunEnumerator(in.iso, in.timeout, depBinds)
		rewrite := gradingRewrite(gradingPlugin(in.langName), in.inv, in.checkArgv, gc.Rewrite)
		w.scorer = advpool.JailScorer{Jail: jail, RepoDir: in.repoDir, BaseFiles: repoFiles, MutantTimeout: in.testTimeout, DevTestPath: w.devTestKey, Landing: w.landing, Concurrency: in.mutantConcurrency, Lang: in.langName, Selection: in.selection, SelectionMap: in.selectionMap, FailureParser: failureParser, KillerCmd: killerCmd, FailFast: failFast, EvidenceLines: evidence, CommandRewrite: rewrite, WarmCheck: warmCheckFor(gradingPlugin(in.langName), in.inv, gc)}
		w.validator = advpool.JailValidator{Jail: jail, RepoDir: in.repoDir, BaseFiles: repoFiles, DevTestPath: w.devTestKey, Landing: w.landing, CommandRewrite: rewrite}
		w.jailEnum = advpool.JailEnumerator{Jail: enumerator, BaseFiles: repoFiles}
		if len(depBinds) > 0 {
			names := make([]string, 0, len(depBinds))
			for _, b := range depBinds {
				names = append(names, b.Rel+" ("+depMountWords(in.iso, b.Host)+")")
			}
			fmt.Fprintf(in.stdout, "deps: bound %d dir(s), never changed on the host — not copied into the jail seed: %s\n", len(depBinds), strings.Join(names, ", "))
		}
	} else {
		w.codeKey = filepath.Base(in.codePath)
		w.devTestKey = filepath.Base(in.testPath)
		// The single-file scorer runs the plugin's own command when the run
		// names none (scoreWorkspace), so that is the warming command here.
		plug := gradingPlugin(in.langName)
		warm := gradingBase(plug, "", in.checkArgv)
		// The single-file scaffold holds the code and its test, and no
		// manifest or dependency directory a cache's refusal could read.
		jail, gc := newGradingJail(in.iso, in.timeout, nil, plug, in.inv.WithArgv(warm), warm, lang.NoTree)
		w.closeWithCleanup(jail, in.runCache, in.capFloor, gc, in.testTimeout)
		enumerator := newRunEnumerator(in.iso, in.timeout, nil)
		rewrite := gradingRewrite(plug, in.inv, warm, gc.Rewrite)
		w.scorer = advpool.JailScorer{Jail: jail, MutantTimeout: in.testTimeout, Concurrency: in.mutantConcurrency, Lang: in.langName, Selection: in.selection, SelectionMap: in.selectionMap, FailureParser: failureParser, KillerCmd: killerCmd, FailFast: failFast, EvidenceLines: evidence, CommandRewrite: rewrite, WarmCheck: warmCheckFor(plug, in.inv, gc)}
		w.validator = advpool.JailValidator{Jail: jail, CommandRewrite: rewrite}
		w.jailEnum = advpool.JailEnumerator{Jail: enumerator}
	}
	return w, nil
}

// gradingBase is the command a file's grading runs as its baseline: the
// operator's, or, in single-file mode (no repoDir) when they gave none, the
// plugin's own (scoreWorkspace runs it then). The one answer behind the
// single-file wiring's warming command and the scan line's disclosures.
func gradingBase(plug lang.Plugin, repoDir string, checkArgv []string) []string {
	if len(checkArgv) == 0 && repoDir == "" && plug != nil {
		return plug.TestCmd()
	}
	return checkArgv
}

// gradingPlugin is the language plugin for a wiring's langName, nil when the
// name resolves to none (a run with no plugin has no run cache).
func gradingPlugin(langName string) lang.Plugin {
	p, ok := lang.ByName(langName)
	if !ok {
		return nil
	}
	return p
}

// closeWithCleanup files gc's decision on the wiring and makes the file's
// cleanup remove the jail's cache directory, after whatever cleanup the
// wiring already holds (a vendor staging dir). buildJailWiring's own deferred
// cleanup covers a wiring that fails after this point, and the caller defers
// w.cleanup on every other path, so the directory is removed on success,
// COULD-NOT-GRADE, timeout, cancel and panic alike.
func (w *jailWiring) closeWithCleanup(jail adequacy.Jail, sink, floorSink *string, gc gradingRunCache, testTimeout time.Duration) {
	w.runCache = gc.Record
	if sink != nil {
		*sink = gc.Record
	}
	prev := w.cleanup
	w.cleanup = func() {
		prev()
		// The file's run has ended: record what the jail did, then (and only
		// then) close it, which removes the cache the answer comes from.
		if sink != nil {
			*sink = gc.final(jail)
		}
		if floorSink != nil {
			*floorSink = jailCapFloor(jail, gc, testTimeout)
		}
		closeGradingJail(jail)
	}
}

// depMountWords is how iso mounts the dependency directory at host, for the
// deps line and review's jail note: one copy-on-write overlay (the run may
// write, the writes are discarded with it), read-only per entry because the
// directory's filesystem cannot be an overlay's lower layer although this
// bwrap overlays, or read-only (a backend that does not overlay). A
// directory that cannot be listed comes first: every dependency bind is
// PerEntry, its per-entry binds expand to nothing, and bwrap does not
// overlay it (sandbox.OverlaysDir needs its listing for the cache masks), so
// no backend mounts it and the line must not name a mount.
func depMountWords(iso sandbox.Isolator, host string) string {
	if _, err := os.ReadDir(host); err != nil {
		return "not mounted: it could not be read"
	}
	switch {
	case sandbox.OverlaysDir(iso, host):
		return "copy-on-write, writable in the run only"
	case sandbox.Overlays(iso):
		return "read-only, bound per entry: its filesystem cannot be overlaid"
	default:
		return "read-only"
	}
}

// localSwarmAutoCap keeps a default (no --swarm) run polite: even on a
// many-core box, auto-sizing won't spawn an absurd worker count for what is,
// today, a handful of independent role tasks. The cap lifts naturally as the
// fan-out slices land (per-region generators, the tests×mutants matrix).
//
// STILL THE RIGHT NUMBER FOR JAILS, which is all resolveSwarm now sizes: a
// concurrent jail run is a whole test suite executing, and those really are
// bounded by the box. It is NOT the right number for model calls — see
// resolveModelConcurrency, which is what the local driver's task pool uses now.
const localSwarmAutoCap = 8

// defaultModelConcurrency bounds how many role tasks — which are LLM CALLS —
// the local driver runs at once.
//
// WHY IT IS NOT resolveSwarm. That function sizes the budget by the host's
// cores, which is correct for jails (a concurrent jail run is a whole test
// suite executing) and a category error for model calls: an API request does
// not consume a core. Its cap of 8 was written when a run had "a handful of
// independent role tasks" and said so, promising to lift "as the fan-out
// slices land". Per-region generators landed, the matrix landed, and
// per-survivor writer fan-out landed — and the cap did not move, so a file
// with 13 survivors ran 13 independent LLM calls 8 at a time on a 24-core box.
//
// MEASURED, on afero's memmap.go replayed against a recorded mutant set so the
// exam was identical: 1428s at 8, 1259s at 16 — 11.8% against a noise floor of
// ~2.5% (two identical runs came in at 616.78s and 632.42s). Both proved all 13
// survivors, so the wider pool changes the clock and not the answer, which is
// the property that mattered before touching it.
//
// 16 rather than "unbounded": the real ceiling on this axis is the provider's
// rate limit and the burst spend of a run someone may want to cancel, neither
// of which the box knows anything about. 16 is one measured step past the old
// cap, not an extrapolation. An operator with a wider fan-out or a more
// generous key raises it with --swarm.
const defaultModelConcurrency = 16

// resolveModelConcurrency sizes the local driver's role-task pool: the
// operator's --swarm budget if set, else defaultModelConcurrency.
//
// Deliberately NOT derived from NumCPU. See defaultModelConcurrency.
func resolveModelConcurrency(flag int) int {
	if flag > 0 {
		return flag
	}
	return defaultModelConcurrency
}

// resolveSwarm sizes the concurrent audit swarm — the first, honest cut of the
// resource-aware optimizer. The operator's --swarm budget wins if set; else it
// auto-clamps to this host's cores (minus one for the driver/OS, capped). This
// is the cost/resource bound the swarm answers "no, it won't bankrupt or melt
// you" with; RAM and yield-weighted allocation land in a later slice.
func resolveSwarm(flag int) int {
	if flag > 0 {
		return flag
	}
	n := runtime.NumCPU() - 1
	if n < 1 {
		n = 1
	}
	if n > localSwarmAutoCap {
		n = localSwarmAutoCap
	}
	return n
}

// resolveMaxShards resolves the generator fan-out width: the operator's
// --max-shards budget, else the stock default.
func resolveMaxShards(flag int) int {
	if flag > 0 {
		return flag
	}
	return advpool.DefaultMaxShards
}

// resolveRunDeadline sizes the driver's own wall-clock backstop
// (advpool.Driver.RunDeadline). When a shadow model is configured it widens
// the deadline by advpool.ShadowTimeBudget(timeout) — the SAME allowance the
// outer context bound (outerBound, below) gives itself — so that shadow work
// can never change the run's Status by pushing it past RunDeadline into a
// timeout needs-review verdict (see timeoutVerdict).
//
// This closes a gap the existing scoring-side credit does not: runShadowPass
// already credits back the wall-clock it spends SCORING shadow mutants (see
// advpool.ShadowTimeBudget's doc comment), advancing run.startedAt so scoring
// alone cannot exhaust the deadline. But the challenger's mutant-GENERATION
// LLM calls happen in runReadyTasks, entirely outside the driver — nothing
// credits that time back the way runShadowPass does for scoring. With shadow
// on (the default) roughly doubling generator calls, that uncredited
// generation wall-clock can by itself carry a run past RunDeadline before it
// converges. Widening the deadline itself, rather than trying to credit
// generation time after the fact from inside cmd/corral (which has no
// equivalent hook to the driver's tick loop), gives generation the same
// headroom scoring already has.
func resolveRunDeadline(timeout time.Duration, shadow string) time.Duration {
	return advpool.ResolveRunDeadline(timeout, shadow)
}

// writeLocalRecordFile exports the signed --local verdict as a self-contained
// record file in the SAME shape `corral certify verify` reads (certRecord) and
// the daemon's `certify --out` writes, so a --local record round-trips through
// the identical offline verifier. It reconstructs the file from the signed
// record persisted in the local ledger (the CLI never sees the DSSE envelope
// itself — CertSigner signs and stores it inside the driver): buildstore.Get
// layers steps/signature/rekor/anchored onto the statement map, and the ledger
// head comes from the verdict. Statement is cosmetic (verify checks the
// envelope's own embedded statement), so the extra layered keys are stripped
// only for a clean human-readable file.
func writeLocalRecordFile(path string, bs *buildstore.Store, key ed25519.PrivateKey, v advpool.Verdict) error {
	if v.RecordID <= 0 {
		return fmt.Errorf("no signed record was produced (signing skipped or failed)")
	}
	m, ok, err := bs.Get(v.RecordID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("record %d not found in the local ledger", v.RecordID)
	}
	sig, _ := m["signature"].(string)
	rekor, _ := m["rekor"].(string)
	anchored, _ := m["anchored"].(bool)
	// steps comes back as an untyped decoded value; round-trip through JSON to
	// land it as the []map[string]any certRecord.Steps expects.
	var steps []map[string]any
	if sb, e := json.Marshal(m["steps"]); e == nil {
		_ = json.Unmarshal(sb, &steps)
	}
	stmt := make(map[string]any, len(m))
	for k, val := range m {
		switch k {
		case "steps", "signature", "rekor", "anchored",
			"commit_message", "commit_author", "commit_date", "commit_signature", "pass":
			// layered-on columns, not part of the human-readable statement
		default:
			stmt[k] = val
		}
	}
	rec := certRecord{
		Statement: stmt,
		Signature: sig,
		Steps:     steps,
		Head:      v.RecordHead,
		PublicKey: hex.EncodeToString(key.Public().(ed25519.PublicKey)),
		Rekor:     rekor,
		Anchored:  anchored,
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600) // #nosec G306 -- a signed record is public artifact; 0600 is conservative
}

// advVerdictFromPool converts a concrete advpool.Verdict to the advVerdict wire
// shape renderAdvVerdict prints (the same type the --adversarial path decodes
// off the brain), so both certify modes render identically.
func advVerdictFromPool(v advpool.Verdict) advVerdict {
	out := advVerdict{
		Repo: v.Repo, Commit: v.Commit, Lang: v.Lang,
		DevKillRate: v.DevKillRate, MutantsTotal: v.MutantsTotal,
		MutantsInvalid: v.MutantsInvalid, MutantsUnmeasured: v.MutantsUnmeasured,
		Survivors: v.Survivors, ProvenMissed: v.ProvenMissed,
		ModelsByRole: v.ModelsByRole, SeatTools: v.SeatTools, SeatProviders: v.SeatProviders, Status: v.Status,
		RecordID: v.RecordID, RecordHead: v.RecordHead,
		RegionsTotal: v.RegionsTotal, RegionsProbed: v.RegionsProbed,
		DroppedRegions:   v.DroppedRegions,
		DuplicateMutants: v.DuplicateMutants,
		MutantsDistinct:  v.MutantsDistinct, MutantsDistinctSurvived: v.MutantsDistinctSurvived,
		TestWriterFailed: v.TestWriterFailed,
		PoolTestUnsound:  v.PoolTestUnsound,
		BaselineFailed:   v.BaselineFailed,
		BaselineOutput:   v.BaselineOutput,
		// Field-by-field converters here have now dropped a field twice in one
		// day. Anything added to advpool.Verdict must be added here too.
		AuthoredTestNotCollected: v.AuthoredTestNotCollected,
		SuiteIgnoresFile:         v.SuiteIgnoresFile,
		TimedOut:                 v.TimedOut,
		DevScored:                v.DevScored,
		PoolScored:               v.PoolScored,
		WriterSeatsUngraded:      v.WriterSeatsUngraded,
		MutantBudget:             v.MutantBudget,
		ToolShare:                advpool.ToolShare(v),
		ToolShares:               advpool.ToolShares(v),
		ExamCoverage:             v.ExamCoverage,
		ExamIndicative:           v.ExamIndicative,
		IndicativeReason:         v.IndicativeReason,
		CriticIncomplete:         v.CriticIncomplete,
		CriticNotRun:             v.CriticNotRun,
		AuthoredTogether:         v.AuthoredTogether,
		AuthoredTogetherOutput:   v.AuthoredTogetherOutput,
		DevKilledMutants:         v.DevKilledMutants,
		DevSurvivedMutants:       v.DevSurvivedMutants,
		ConfirmDuration:          v.ConfirmDuration,
	}
	for _, f := range v.VacuousFindings {
		out.VacuousFindings = append(out.VacuousFindings, advFinding{
			Type: f.Type, Severity: f.Severity, Target: f.Target,
			Evidence: f.Evidence, ReporterModel: f.ReporterModel,
		})
	}
	for _, f := range v.RefutedFindings {
		out.RefutedFindings = append(out.RefutedFindings, advFinding{
			Type: f.Type, Severity: f.Severity, Target: f.Target,
			Evidence: f.Evidence, ReporterModel: f.ReporterModel,
		})
	}
	return out
}

// orDefault returns v trimmed, or def when v is empty.
func orDefault(v, def string) string {
	if s := strings.TrimSpace(v); s != "" {
		return s
	}
	return def
}

// resolveShadowModel resolves the challenger model: the operator's
// --shadow-model, "off" to disable, else the stock default. The disable words
// are matched case-INSENSITIVELY — `--shadow-model OFF` plainly means off, and
// silently treating it as a model name would send every challenger seat to a
// provider that has no such model.
func resolveShadowModel(flag string) string {
	return advpool.ResolveShadowModel(flag)
}

// renderModelSpend reports what the run actually consumed from the
// providers, broken out by role — see costLine, the one place this format is
// spelled out, shared with `corral scans show --timing`.
//
// An audit costs O(mutants x the target's suite runtime) in execution and
// O(tokens) in model calls, and until now corral reported neither half at the
// end of a run — so "what did that cost me" had no answer, from the tool whose
// central caveat is that audits are expensive.
func renderModelSpend(w io.Writer, calls []advpool.ModelCall) {
	if line := costLine(calls); line != "" {
		fmt.Fprintln(w, line)
	}
}

// noFailFastHelp is the ONE wording for the escape hatch, shared by
// `certify --local` and `certify --repo` so the two can never drift.
const noFailFastHelp = "grade every mutant with the WHOLE selected test set instead of stopping at the first failing test. " +
	"By default a killed mutant stops at the one test that killed it (pytest -x, go test -failfast, jest --bail, phpunit --stop-on-failure), " +
	"which is most of the per-mutant cost on a repo with a real suite; the verdict is identical either way, and the baseline always runs everything. " +
	"COSTS: turning this off makes each killed mutant pay for its whole selected set again — on a 77s suite that is the dominant term in the audit. " +
	"Use it only if your suite is order-dependent or flaky in a way that makes an early stop misleading."

const runnerHelp = "the test runner behind the test command, when corral cannot read it from the command or its package script " +
	"(a runner id: go-test, pytest, jest, vitest, mocha, node-test, rspec, phpunit, cargo-nextest, ...; docs/corral/language-support.md lists them). " +
	"Overrides detection; corral still runs your command as given, and adds a runner's own arguments (fail-fast, one-test runs) only where the command or its script names that runner"

// defaultRunTimeout is the wall-clock budget one file's run gets before it is
// stopped and banked as a TIMEOUT verdict.
//
// RAISED FROM 10 MINUTES ON MEASUREMENT, not on taste. afero's memmap.go,
// replayed against a recorded mutant set so the exam was fixed:
//
//	13 survivors, 13 PROVEN, 1428s at --swarm 8
//	13 survivors, 13 PROVEN, 1259s at --swarm 16
//	                          ~616s at the old 10m default, and the verdict
//	                          read "proven_missed: (not run — pool did not
//	                          converge)"
//
// The run was making steady, productive progress throughout. Ten minutes did
// not save that spend — it spent it and discarded the proving half, keeping
// only the dev kill rate. A file with MANY survivors needs the most time and
// has the most to prove, so the old default failed hardest exactly where the
// tool is most valuable.
//
// 30 minutes clears the measured case with headroom rather than fitting it
// exactly, because a slower suite or a wider fan-out moves the number and a
// default tuned to one observation would be its own kind of wrong. An operator
// who wants the old behaviour still has --timeout.
const defaultRunTimeout = 30 * time.Minute

// regionsLine is the run's account of its generator seats. With no symbol
// surface the budget falls to the floor, so when the reason is that the
// grammar set code aside between functions (repoindex.ErrIncompleteParse) the
// line names the lines; for a language with no reader it says what it always
// said.
func regionsLine(shards []advpool.Shard, sigs []repoindex.Signature, serr error) string {
	switch {
	case len(shards) > 0:
		packed := 0
		for _, sh := range shards {
			packed += len(sh.Symbols)
		}
		return fmt.Sprintf("regions: %d generator seats over %d functions", len(shards), packed)
	case len(sigs) == 0 && errors.Is(serr, repoindex.ErrIncompleteParse):
		return fmt.Sprintf("regions: 1 generator seat (whole file — no symbol surface: %v)", serr)
	case len(sigs) == 0:
		return "regions: 1 generator seat (whole file — no symbol surface extracted)"
	default:
		return "regions: 1 generator seat (whole file — too few functions to split)"
	}
}
