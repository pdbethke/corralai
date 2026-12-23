<!-- SPDX-License-Identifier: Elastic-2.0 -->
# Corralai Roadmap

> **Directional, not committed.** Solo-maintained and moving fast
> (v1.0.0-rc.40). This is where corral is heading and *why*. No dates —
> priorities shift with what real use surfaces.

**Corral is an auditing engine.** It judges code it did not write — by execution
and by adversary — onto a signed, tamper-evident record. Accountability, paper trail,
analysis, certification: everything but building. Two extensions carry that rule
into practice, and both write to the same record:

- **`corral certify`** plants faults in the code and runs *your* suite against
  each one. The kill rate is an exit code, not an opinion.
- **`corral review`** hands a scope to a coding agent that has never seen the
  repository, told to assume the code is wrong. Every claim it calls reproduced
  must ship a script that exits 0 only if the defect is demonstrated, and corral
  runs the script rather than believing the claim.

A guiding invariant runs through all of it: **the one who wrote the code does not
judge it, and no self-report is ever the evidence.** Every step either runs
something or hands the result to a party that had nothing to do with producing
it — and the answer lands on a record the audited party does not own.

**What changed in September 2026, and why much of the detail below reads
older than the two bullets above.** This roadmap was written when a hosted
**brain** was the boundary every capability passed through. It is not any
more. `certify` and then `review` overtook it: the brain's state moved to the
ledger (below), its features became entries and verbs, and the daemon plus its
rendering clients are now **frozen as an optional Tier-2** — shipped, supported,
and no longer on the path any of this runs through. The Shipped section still
describes brain-era work in brain-era terms because that work did ship and the
history is worth keeping; read "the brain" there as "the optional daemon", and
see **The record** and **The review** immediately below for what actually
carries the product now.

## What 1.0 waits for

corral's rule is that no one judges their own cause, so we do not get to
declare 1.0 because it feels ready. On 2026-10-17 a v1.0.0 release was
prepared and held. That morning an outside review (Codex) had found two ways a
verdict could certify on less evidence than its own rule allows. Both were
fixed (#437), and the release went out as an rc instead. 1.0 is cut when each
of these has happened, with the evidence linked here:

1. **A stranger's run.** Someone outside the project audits their own
   repository from the public docs alone, with no help from us, and gets a
   verdict. Failed attempts are recorded too.
2. **The Action, cold.** The README's GitHub Action example, copied as
   published onto a fresh hosted runner, produces a verdict and an
   attestation that `gh attestation verify` accepts.
3. **A review round with no P1.** An outside review of the release
   candidate finds nothing that makes corral say something false about a
   suite. This is the same stopping rule the review loop already uses.
4. **No known defect in what a verdict or a review records.** None is open
   as of 2026-11-16. This item has reopened once since the hold: on
   2026-11-10 a salvaged authored pass was found to run the whole suite while
   the record said the gap was proven by the authored test alone (fixed in
   #519, shipped in rc.32). The one before it (workspace reproductions sharing
   a tree, so one script's edits could change the next one's result) was fixed
   in #440. A new finding of this kind reopens this item.

## Shipped

**The record — GitHub becomes the store.**
- **The ledger is the record.** A CI runner is a throwaway machine: when the job
  ends, whatever it measured is gone, and GitHub is not a database. Corral turns
  the two into one. Every verdict — an audit, a review, a human ruling — is one
  gzipped JSON entry committed to an **orphan branch**, `corral/ledger`, each
  entry carrying the hash of the one before it and signed: with the certify key
  when one is configured, or keylessly by the GitHub Actions workflow that ran
  the audit (rc.29). An entry written with neither is hash-linked and unsigned,
  and the verifier says so. The branch shares no history with `main`, never appears in a diff, and lives
  somewhere every runner already has credentials for. No server, no schema to
  adopt, no bill.
- **DuckDB reads it in place.** Any DuckDB opens the branch straight off GitHub
  over HTTPS as tables (`read_json_auto` + `httpfs`) — no clone, nothing running
  — so which files keep shipping demonstrated gaps, which model catches which
  kind of bug, and what an audit costs per file are one `GROUP BY` each.
  Honestly bounded: it is **unindexed and every query reads every file**, which
  is fine at one entry per audit and is the reason `ledger push` exists — the
  same rows go to a DuckDB file or to **MotherDuck** (`md:`) when the view needs
  to span repositories. DuckDB and MotherDuck are the *view*; the branch is the
  store.
- **Anyone can check it, including against us.** `corral ledger verify` walks the
  chain from a clean checkout, so a stranger verifies the record against its own
  signatures rather than against our word. A keyless entry is one **Sigstore
  Rekor** entry, and `--attest --transparency` logs a key-signed statement
  there too, so the walk can end in a transparency log corral does not run. An
  entry with neither has no outside anchor: a chain verifies against itself, so
  removing its newest entries leaves the rest valid, and `--expect-head` is the
  check from outside that catches it. `RequireIntactChain` is one shared
  guard and the doors that append, delete, push, load, or prime a later run all
  call it — a rule that took four doors and three cold-review rounds to arrive at
  as one function.
- **The next run reads it.** A runner that starts empty is handed the branch and
  the earlier entries become the run's memory: faults already planted on a file's
  exact bytes are shown to the generator as a **prior**, so it plants elsewhere
  instead of re-sitting the same exam; a verdict for unchanged bytes is reused
  and *marked* as reused; the review planner knows which scopes were reviewed and
  which changed since. Every verdict discloses whether it was primed.
- **Reading it back** — `corral scans list|show --ledger`, `corral verify --db`,
  `corral models rank --db` and `corral brief <scope>` all open a checkout of the
  branch as the same tables. A bare `corral models rank` reads this machine's
  ledger the same way, loading only the rows a ranking reads. *(This supersedes the local `--record` DuckDB scan
  ledger described further down; `--cache-db` is the only local file left.)*
- **Who may sign, and what each field is worth.** A ledger can register the
  keys and the GitHub workflows allowed to sign it, under a root key
  (`corral ledger signer`, rc.26 through rc.30), and every verified entry reports
  its signature level (rc.30). Signing proves who wrote an entry, not that its
  contents are true, so every recorded field carries a trust tier: measured,
  declared or meta (`docs/corral/record-fields.md`, generated from
  `internal/ledger/tiers.go`). The signed entry also holds every number a
  certify run prints (rc.30) and which provider served each seat (rc.32).
- **`certify --local` writes an entry too (rc.26)**, to the machine ledger in
  corral's state directory, never under the repository it audits.
  `certify --repo` and `review` keep a copy there as well.
- **One renderer for the record (rc.26).** `corral ui` and the public page at
  `corralai.dev/ledger` render the ledger with the same code
  (`internal/recordview`). The Languages page (rc.32) is derived from signed
  entries: a language with no qualifying run shows "—".
- **The public record restarted on 2026-11-09.** The branch was checkpointed
  to a new genesis entry. The 168 entries before it (27 scans, 55 reviews, 86
  adjudications) are kept in the tag `ledger-archive/2026-11-09`.

**Seats — the operator names every model.**
- **No default models, and no vendor guessed from a name.** An unnamed seat
  has been a refused run since v0.4.0. Since rc.32 a hosted seat is named
  `vendor/model` and a bare hosted name is refused, because a guess decides
  where the audited source and a credential go. There is no default backend,
  agent model or Ollama address either.
- **A model registry** (`.corral/models.json`, `CORRALAI_MODELS_FILE`,
  `CORRALAI_MODELS`) declares aliases once. The wire follows the provider, so
  an OpenAI-compatible local server is spoken to as one, and a hosted `openai`
  or `openrouter` entry may carry an `endpoint` and `key_env` to reach a
  company proxy (rc.32). The registry declares what is available, never what
  is chosen.
- **Any seat can be a coding-agent CLI (rc.20)**, in every verb that takes a
  seat: `claude-code`, `codex` and `antigravity` are defined, and
  `CORRALAI_AGENT_<NAME>` defines another. Seats start cold. A seat whose
  wire reports no tokens is `not metered` and is refused under `--max-tokens`.
- **`--max-tokens` caps a certify run** across every seat, goal derivation
  included (rc.20), and holds under parallel calls (rc.22). `corral review`
  has no token cap yet.
- **`--models` lets the record propose the seats (not yet in a release).** The
  operator names a pool; corral seats the measured seats from this machine's
  ledger and the others by the order the pool was named, prints the lineup,
  and runs nothing until the operator accepts it. Only named models can be
  seated, a measured seat no member has 5 observations for is refused, and the entry
  records how each seat was chosen (`SeatedBy`). Next, and not built: seating
  without asking (`--autoseat`), and seating members below the evidence floor
  in the shadow seats so that they gather evidence.

**The review — a stranger reads your code.**
- **`corral review --scope`.** A coding agent that has never seen the repository
  gets a disposable copy of the checkout and one instruction: assume this is
  wrong, find where, and prove it. Claims come back **tiered**, and the tier is
  not the reviewer's to award — a claim called *reproduced* must ship a script
  that exits 0 only if the defect is demonstrated, corral runs it in the same
  offline sandbox certify grades in (since rc.24; `--substrate workspace` runs
  it in a detached worktree on the host instead), and the harness is **demote-only**: it can take a tier away, never
  grant one. A reviewer that overclaims is recorded overclaiming, with
  `declared:` beside `tier:` on the entry.
- **A second seat argues the other side**, never the reviewer's own model, and a
  **verifier** seat rules on what the challenger disputes. Agent seats are named
  by the operator (`CORRALAI_AGENT_<NAME>`, with `{dir}`/`{out}`/`{model}`
  placeholders); Claude Code, Codex and Antigravity have built-in seats. There
  are no default models — an unnamed seat is a refused run.
- **A person outranks both.** An adjudication is its own signed entry and is the
  outcome of record, above execution, because a human looked. Reviews, findings
  and adjudications are ledger entry kinds and warehouse tables, so `models rank`
  grades a reviewer by claims that held of those checked and a verifier by
  verdicts that matched the outcome — every number from execution or a human
  ruling, never a model's account of itself.
- **Run on corral itself, repeatedly.** Seven rounds over 2026-09-08/09 found,
  among others, two ways the merge gate could report a pass on an audit that had
  measured nothing. Those reviews — including three claims a reviewer declared
  reproduced whose scripts did not hold up — are entries in the record, kept in
  the `ledger-archive/2026-11-09` tag since the public branch restarted.

**Certify by execution.**
- **`corral certify -- <check>`** — one line in a pipeline runs the check *itself*
  and mints a signed, tamper-evident, **independently-verifiable** record of what ran
  (a real exit code, not a self-report), in the in-toto/SLSA provenance format, with
  the models that produced the change carried as provenance materials. Stored in
  DuckDB (the same schema federates to MotherDuck by swapping the DSN). `corral certify
  verify` checks a record against the brain's **published** key, never one embedded in
  the record; the verify path refuses without an external trust anchor. Central-trust
  v1, since upgraded — the trustless tier is the next bullet. Adversarially reviewed —
  the review caught and closed a silent-pass and a circular-trust-anchor bug before merge.
- **The trustless tier — witness anchoring.** Every record the brain signs is anchored
  to an external, append-only transparency witness at signing time — Sigstore **Rekor**
  (`CORRALAI_REKOR_URL`, the public log by default) — and carries the inclusion-proof
  evidence inside the record itself. `corral certify verify` checks that proof
  **offline** against the TUF-rooted Rekor key — no round trip to the brain *or* the
  log — so tampering is detectable *even if you don't trust the brain*. Fail-closed in
  both directions: an unanchored record fails verification unless the operator
  explicitly passes `--allow-unanchored`, and a witness outage degrades honestly — the
  record signs with `anchored=false`, never a fabricated proof. Local, brain-less
  `corral certify` records are minted unanchored (that's what the quickstart's
  `--allow-unanchored` acknowledges). (Honest all the way: evident, never "proof" —
  you can't make a party's own machine tamper-proof, only detectable.)
- **`corral certify --local` — the adversarial testing pool in one command.** Given a
  code file and the developer's own tests, it **mutates the code** (seeded
  goal-violations), runs the **developer's own tests** against those mutants in the
  jail — the kill-rate is the suite's adequacy grade, never a self-report — then a
  **test-writer** authors a test targeting whatever survived (a survivor stays
  *disclosed, unadjudicated* until a compiling test actually kills it — corral never
  calls an unproven survivor a real bug), **feeding the compiler's own error back on a
  non-compiling attempt so it corrects rather than blindly repeats**, and a decorrelated
  **test-critic** returns one verdict per test (sound, vacuous, or a dead check; in
  every language it is handed every test name and must judge each, and a "this test
  can never fail" claim is checked by running that test alone) as **unverified advice
  that never gates** — and because it never gates, it can be turned off entirely
  (`--critic-model off`), which a deliberately single-vendor run needs whenever that
  vendor offers only one model worth running (the critic must otherwise differ from the
  writer). A run with no critic reports no advisory review at all, rather than an empty
  one that would read as a clean bill of health. A converged run (certified or
  needs-review) is signed via the same certify chain; a low kill-rate or a blocking
  finding always routes to needs-review, never auto-certified.
- **The authored test is sited where the project actually collects it — and that is
  *proven*, not assumed.** A compiling test that passes proves nothing if the
  project's own runner never collected it: writing it beside the code file is invisible
  to any project that confines discovery to a test root (flask's `testpaths =
  ["tests"]`). corral now writes its authored test into the directory the *paired
  developer test* already lives in — collected by construction, since running that
  suite is what produced the adequacy score — and derives the filename from the
  language plugin's own convention, so it never parses `testpaths`, jest `roots`, or a
  rake FileList (a per-language tail where every miss is a silent wrong verdict). A
  **positive control** then plants deliberately invalid source at that exact path and
  confirms the unmodified test command reacts; when it doesn't, the file is reported
  `[TEST UNSOUND]` and its proven count is withheld instead of printed as a clean
  zero. **Honest scope: this makes the authored test run and grade; it does not make
  proving a gap reliable.** On a real third-party file, paid runs have converted
  survivors into proven gaps in some runs and none in others — a genuinely-grading
  authored test that kills no survivor ("tried and missed") is the next open layer,
  and it was invisible while the test was never executing at all.
- **The swarm.** `--local` runs its role tasks through a **bounded concurrent worker
  pool** (`--swarm N`), and the mutant-generator is **sharded** — the file's functions
  are bin-packed (complexity-balanced, deterministic) into up to `--max-shards`
  (default 8) generator seats, so every function is probed, with per-shard retry/drop
  and the coverage shortfall carried into the **signed** verdict. A **shadow
  challenger** (`--shadow-model`, off unless named since v0.4.0) attacks every shard a second time for
  a region-controlled, execution-proven head-to-head between generator models,
  recorded to the scorecard — **it never feeds the kill-rate**. Wired for the hosted
  brain too (`start_adversarial_run`, `max_shards` ceilinged at 20, `shadow_model`
  daemon-defaulted via `CORRALAI_ADVPOOL_SHADOW_MODEL`); the daemon widens its run
  deadline when a shadow model is set, so shadow work can never force a timeout
  verdict. **The tests×mutants matrix** (`--matrix`, opt-in — T×M extra jail runs, so
  off by default): after the primary pass, every dev test is re-scored ALONE against
  the run's mutants for a per-test adequacy readout and an opinion-free "safe to
  delete" candidate list (a test that caught none of the planted mutants — relative to
  THIS run's mutant set, not proof the test is dead weight). `corral matrix list
  [--json]` reads it off the brain; persisted to DuckDB (`internal/matrixstore`),
  go + python only today. Wired for the hosted brain too (`start_adversarial_run`'s
  `matrix` param).
- **Dependency dirs bound, not copied (`--repo-dir`).** `node_modules`, `vendor`,
  `.venv`, `venv`, and `.bundle` are auto-detected and mounted **read-only** into the
  jail instead of copied into the workspace seed — they must already be present
  (vendored, the same way CI expects them); corral binds, it never installs.
  `--bind-dir <path>` (repeatable) covers dirs the auto-detected set misses;
  `--no-bind-deps` restores the copy-everything behavior. Only backends that can
  RELOCATE a dir into the jail workspace can bind: `bwrap` binds cleanly (no size
  limit); `--jail container` binds only world-readable dep dirs and copies the rest
  (subject to the size cap) — an honest, loud fallback, not silent. macOS
  `sandbox-exec` has no relocate primitive (it only grants read at a dir's original
  host path), so it always copies dep dirs into the seed, same as `--no-bind-deps`.
  Local-only today; the brain-gate path (hosted `start_adversarial_run`) is the
  remaining follow-up.
- **A kill is confirmed before it is credited (rc.31).** A mutant counts as
  killed only when the kill repeats: by running the killing test alone where
  the runner can (Go, Python, jest, vitest), otherwise by repeating the grading
  run. Kill rates can fall because of it. The killing test is named, a partly
  failing authored test keeps its passing part (rc.24), and proven tests are
  also run together once on the unmodified code (`authored_together`, rc.25).
- **An established mutation tool's mutants (rc.30, rc.31).**
  `--mutants-from <tool>[@<version>]:<report>` adds a StrykerJS report's
  mutants to the exam, or with `--mutant-model off` is the whole exam. corral
  re-grades every one itself. See `docs/corral/mutant-sources.md`.
- **Multi-language** — Go, Python, Ruby, JavaScript, TypeScript, PHP and Rust,
  the language inferred from the code path's extension, fail-closed on an
  unknown language or a failed preflight. Test runners are one table
  (`internal/lang/runner.go`): `go test`, gotestsum, pytest, unittest, jest,
  vitest, mocha, `node --test`, RSpec, minitest, PHPUnit, `cargo test` and
  `cargo nextest`. What each can do is generated from that table into
  `docs/corral/language-support.md`; what has been executed on real
  repositories is the record's Languages page. Rust audits only a source whose
  tests live in a separate file, and `certify --repo --path <dir>` (rc.20)
  scopes a scan to one crate or package. Swift has a plugin and a `swift test`
  row (swift-testing and XCTest) and is **proven by one local
  run, not by a CI run**: corral's sandbox does not run it, so only `certify --repo --substrate workspace` accepts a
  Swift file, and the only audits with models run on a Swift repository are the
  maintainer's two of taplin/Lariat at `be0c5fd` (2026-11-21 and 2026-11-29,
  three files each), the second on the public ledger (`corral/ledger`). What
  else has run is the runner fixtures (Swift 6.3.2, in a container), the free dry run and unit evidence pass on
  taplin/Lariat at `be0c5fd`, which the foreign sweep pins, and the CI
  provisioning block in clean `ubuntu:24.04` (Swift 6.3.2) and `ubuntu:26.04`
  (Swift 6.4.2) containers (CI has provisioned Swift since), and the three real-toolchain tests
  on Swift 6.4.2 in a container. Still
  ahead for Swift: running in the sandbox, whose copy of the repository leaves
  out the dependency checkouts SwiftPM resolved; adding a file to the audit by
  evidence; reading a Swift file's functions and branches, so its mutant
  generation splits by function and its prompts carry a signature surface;
  handing back a file's proven Swift tests as one file; and, for Rust and Swift alike, a warm build shared between runs,
  which first needs one mutant's build output kept from another's run, and for
  Swift's workspace trees a build that survives being moved to another path.
- **The bug-catching scorecard + eval harness** — which model actually *catches* bugs,
  execution-proven (recall from `ProvenMissed`, never a self-report), DuckDB-native;
  the eval harness runs the pool over a versioned known-adequacy corpus to give the
  scorecard volume and a soundness report (it says *do not publish* if the metric is
  miscalibrated).
- **Critic-accuracy metrics.** The test-critic's own findings are scored, the same
  execution-proven way: a whole-test finding is auto-refuted when the target test
  still kills its own seeded mutant (the finding was wrong), recorded to a mutable
  per-finding store (`internal/criticscore`) that a **human adjudication always wins**
  and can never be clawed back by a later auto pass. `list_pending_critic_findings` /
  `get_critic_finding` / `adjudicate_critic_finding` are admin-gated MCP tools; `corral
  criticscore list|show <id>|confirm <id>|refute <id>` is the CLI over the same brain
  API. `corral scorecard`'s **C-PREC** column shows the resulting per-model precision
  (confirmed/(confirmed+refuted)), marked provisional under a thin adjudicated sample
  even when the model has plenty of runs. Brain-path only, like the rest of the
  scorecard: `--local` shows the auto verdict on the run's tape but persists nothing.

**The gate — accountability, enforced.**
- **The repo (merge) gate — control-plane v1.** `corral certify`, *inverted*: the
  **brain** polls covered repos' open PRs and, on each new head commit, checks it out,
  runs the repo's declared check **in the jail** (untrusted PR code), signs the result,
  and posts `corral/gate = pass|fail` — a status branch protection **requires**, so a
  red or missing verdict blocks the merge. Fail-closed (a `success` is only ever posted
  on a real exit-0), and the gated SHA is provably the merged SHA. v1 is GitHub +
  opt-in (one `CORRALAI_GATE_POLICY_<NAME>` per repo).
- **The control gate.** The merge gate runs the *repo's own* check; the control gate
  runs the **control owner's independently-vetted tests** against each PR head — the
  person accountable for code they didn't write sets the bar, and the author can't
  grade their own homework. A distinct required `corral/control-gate` check,
  fail-closed. The owner's **authoring/vetting loop** is wired too — seven admin-gated,
  audited MCP tools (`import_control_bundle` ASVS→goals, `stage_control` which authors a
  test and scores its mutation-adequacy, `list_pending_controls`/`get_control`, and
  `promote_control` — the **recorded, attributed human approval**). A candidate is
  always stored unvetted; only a human admin's `promote_control` vets it into the store
  the gate runs. It maps corral onto the recognized GRC **owner → operator → assessor**
  separation of duties: *a judge may not certify herself.*
- **The GitHub Action — a second substrate, no brain required.** `certify --repo`
  gained `--substrate {jail|workspace}`: `workspace` (`adequacy.WorkspaceRunner`)
  mutates the CI runner's own checkout in place and grades each mutant with the
  project's own test command — no bwrap jail, no tree copy, no `go mod vendor` seed;
  the runner is the isolation boundary. `--diff-base <ref>` scopes a scan to the
  files a PR actually touched (a three-dot range against the merge base), so a normal
  PR audits the handful of files it changed rather than the whole repo — an
  auditor's-own-time cost the *unbounded* case is deliberately not: between 5 and
  40 suite runs per audited file, one per mutant, the count sized to the file's
  complexity (double with a shadow model named).

  **Measured, 2026-08-03, on this repo: 11m12s for one audited file** (40 mutants,
  `workspace` substrate, 2-core GitHub runner). The suite-run COUNT above is right;
  what a cold `go test ./...` costs is not what each of those runs costs, because
  the build cache is warm after the first — ~8s a run here, not the ~45s a cold
  suite takes. Price an audit on the repeat-run cost, never the cold one. A
  diff-scoped PR touching one to three files therefore lands around 11–35 minutes;
  a whole-repo scan of this repo's 205 candidates would be roughly 37 hours, which
  is why `top` exists.

  `action.yml` wraps this as `pdbethke/corralai@main` (tags are cut — `@v1.0.0-rc.40` is current; pin a commit SHA for immutability against a re-tag); it installs `corral` itself via
  `go install`, using whatever Go toolchain the runner already has (never
  `actions/setup-go`, which would swap out the toolchain the audited project's own
  tests run under). Check out with `fetch-depth: 0` (required — the diff needs the merge
  base), and one step audits the PR's diff in the runner that's already there.
  **`--min-kill-rate` (opt-in, `min-kill-rate` on the Action) gives the gate teeth**:
  unset, a file that grades at 0.00 still exits 0 (today's behavior, unchanged); set,
  ANY audited file scoring below it fails the scan (exit 1) — checked per file against
  `reposcan.RepoReport.Weakest`, never the aggregate, so one well-tested file can't mask
  a weak one. **`--max-proven-missed` (`max-proven-missed` on the Action) is
  the gate we now recommend instead:** it fails the run when an audited file
  has more proven missing tests than you allow. A kill rate is a proportion of
  freshly generated faults and moves between runs on unchanged code, so a
  threshold near a healthy value fails good work at random. The Action has
  since gained `path`, `max-tokens`, `timeout`, `ledger`, the review seats,
  and token inputs for agent seats, and it signs its ledger entries keylessly
  (rc.29).

  **Shipped 2026-08-03 (#66–#71), and it now audits this repo.** The run's verdict
  goes to `$GITHUB_STEP_SUMMARY` *verbatim* — chosen over a PR comment because it
  needs no `permissions:` block and works on fork PRs — so a red X carries its
  reason instead of burying it in a collapsed log; corral's own exit status
  survives the pipe, without which a `--min-kill-rate` failure would have exited 0.
  `top` bounds what one PR can cost. Role→model routing (`derive`/`writer`/
  `mutant`/`critic`/`shadow-model`) and **additive** per-provider keys
  (`gemini-key`/`anthropic-key`/`openai-key`) are exposed, so a genuinely
  cross-vendor writer/critic pair is expressible — one key structurally forces
  `critic-model: off`, i.e. disabling corral's own independence check for want of
  a credential.

  `.github/workflows/self-audit.yml` points corral at corral: non-blocking,
  `top: "1"`, fork-guarded and `audit`-label-gated so no pull request starts a
  paid job merely by existing. First execution-proven CI verdict, on `c64deb6`:
  `cmd/corral/main.go`, kill rate 0.25, 30 survivors, **1 proven missed** — the
  pool authored a test that killed a survivor by execution. Getting there took
  four fixes only a real run could surface, including an all-Gemini scan that
  demanded a Claude key and a self-audit that installed `corral@main` from the
  module proxy and so graded a *different* binary than the one under review.

  Docs: `docs/corral/github-action.md`.
- **Coverage pre-flight (`--preflight`, `certify --repo`; all six languages) — opt-in,
  CLI only.** Test-pairing finds *some* untested files by guessing paired test names;
  it finds nothing in a repo where that guess never lands (most JS/TS projects). The
  pre-flight answers a narrower, cheaper question instead: run the suite **once**,
  instrumented for coverage, and report which files it never executes at all — an
  inventory, not an audit, and honest about the difference. Three buckets: **executed**
  (not a finding), **measured and never executed** (the real finding, named), **never
  measured** (a count only — coverage-scope and zero-statement files alike, never
  named, never an accusation). Fails closed and says so — wrong language, an
  irreducibly ambiguous multi-language scan, or the coverage tool itself missing from
  the runner — and names zero files on any of those paths. A multi-language scan is
  no longer an automatic refusal: with an explicit `-- <cmd>` that unambiguously names
  one candidate language (Python + TypeScript with `-- pytest -q`: each reporter
  claims only its own runners, so pytest names Python alone), the pre-flight
  now runs instead of declining.
  Proven on a foreign-repo sweep (`pallets/flask`, `psf/requests`, `andrewyng/aisuite`,
  `gin-gonic/gin`, plus corral's own tree as the large-Go-module case): the design's
  O(1)-in-file-count claim held (one suite invocation per repo, independent of file
  count) but wall clock still tracks the *suite's own* runtime (flask ≈3s, requests
  ≈80s, both instrumented once). **A four-finding review round followed the first
  sweep and every one was closed before this shipped, not documented around:** (1) a
  real false accusation in the Go path — a package with no tests of its own always
  looked unexecuted, even when its code ran constantly via another package's tests —
  fixed with `-coverpkg=./...`; (2) that fix's own cost — the raw profile scales
  ~quadratically with package count (measured up to 253 MB on grpc-go, 53 MB on
  corral's own tree) — closed by reducing the profile to one line per file inside the
  same shell invocation before it ever reaches Go, verified byte-for-byte equivalent
  to the unreduced tri-state answer; (3) the workspace substrate (what the GitHub
  Action uses) had no output cap at all until this round — a 253 MB profile read
  fully into memory, 827 MB peak RSS — now bounded the same way the jail substrate
  always was; (4) a disclosed, not fixed, limitation — Go's `-coverpkg` makes
  `init()`/var-initializer code at import time count as "executed" even with zero
  tests run (measured: a test selector matching nothing still clears 3 of gin's files
  and 135 of grpc-go's), which the docs now say plainly rather than implying "executed"
  always means "tested" — and Python's version of that is **wider**, since every
  module-scope `def`/`class` is a counted statement, so importing a module clears it
  outright. All six of those languages have a reporter now, and Rust gained
  one with evidence pairing (rc.29; the generated
  `docs/corral/language-support.md` lists it). Not wired into the GitHub
  Action as an input — CLI flag only for now.

  A **final whole-branch review** then hunted a fifth false accusation across 15
  foreign repos and 3 synthetic ones, read every named file and grepped every suite,
  and found **none** — but did find that the pre-flight **derived its language set
  from the test-pairing candidate set**, so it declined outright on exactly the repos
  it exists for (`jsonschema`, `filelock`, `itsdangerous`, `markupsafe` — 0 candidates
  each, 31/35/10/7 unpaired Python files apiece). It now derives that set from every
  enumerated *source* file. The same round fixed an unbounded hang in
  `WorkspaceRunner` (no process group, `Cancel`, or `WaitDelay`, so a suite leaving a
  background worker holding stdout blocked `Wait` forever — reproduced at 20s against
  a 2s timeout, and hit for real on `python-dotenv` at 400s against a 5-minute bound),
  made the documented multi-language `--` path actually reachable, stopped Go
  discarding a usable profile whenever any test failed, and stopped a quoted or
  comment-suffixed `go.mod` module line from silently voiding the whole Go report.

- **The scan record (`certify --repo`).** *(Superseded: the DuckDB scan
  ledger this item added, `--record`/`--record-db`, was retired once the
  ledger directory became the record — see "The ledger is the record"
  above. The dispositions, the evidence classes and the fail-open rule all
  carried over; only the store changed.)* `certify --repo` computes a
  complete disposition for every file it walks — audited with a kill rate,
  or rejected with one of a dozen machine-stable reasons — and used to
  print it and throw it away. `--record` kept it: one header row per
  invocation and one row per file, in an embedded DuckDB ledger, so "why
  did file X get skipped on scan N" had an answer later. Fail-open, deliberately — this command's exit code is a CI
  merge gate, so a ledger write (a full disk, a locked file under a
  concurrent writer) can never flip the scan's own verdict; it prints loudly
  on stderr and the exit code stands, checked directly against a
  `COULD-NOT-GRADE` fixture so a hard-coded 0 in the record path can't
  masquerade as "preserved". `evidence` is first-class, not a detail:
  `paired` (filename pairing), `coverage` (the `--preflight` overlay),
  `proven` (real execution) — and it is NOT stamped on a file the check
  command never actually ran against (`prep-failed`, `cancelled`), which a
  review round caught as an early overclaim. A second review round closed a
  silent-no-gate this flag's own naming invites: `--record` here is a BOOL,
  while the sibling `certify --local --record <file>.json` takes a tape
  PATH — an operator typing the pattern they already know
  (`--record tape.json --min-kill-rate 0.5`) used to spill "tape.json" into
  an unconsumed positional, silently stop flag parsing, and drop
  `--min-kill-rate` — the merge-gate threshold — with no error at all; both
  that door and the sibling one (a `certify --repo`-only flag placed after
  `--`, handed to the check command instead of being parsed) are now hard
  usage errors (exit 2) naming the offending token.
- **The free look, before anyone spends (`--dry-run --json`).** Enumeration
  needs no key, no jail and no money, and it already knew far more than it
  reported. It now emits a per-language profile — auditable files, files with
  **no paired test at all**, ambiguous pairings — and a machine-readable
  inventory a UI or a tenant's own tooling can consume instead of scraping
  stdout. Per-file complexity rides along where corral can parse symbols
  (cyclomatic-style, the decision-point approximation gocyclo and radon use),
  and is **absent rather than zero** where it cannot: a `0` would read as "this
  code is trivial" when the truth is "never measured". There is deliberately no
  headline percentage — 6 of 130 walked is 4%, 6 of 6 candidates is 100%, and
  neither is the truth, so every term of the funnel is reported instead.
- **`--tests`: the tenant maps their own suite.** Pairing is convention-based,
  which cannot work on a project that names tests after behavior rather than
  after source files — `expressjs/express` tests `lib/response.js` from
  `test/res.send.js`, and no filename rule derives `response → res`. A rule
  loose enough to try would pair the WRONG files, which plants mutants in one
  file and grades them against another's tests. So the operator supplies the
  map, the same way `--goals` lets them supply goals; unmapped files fall
  through to convention, and a mapping to a file that does not exist is refused
  rather than silently ignored. **express went from 0 auditable files to 6 —
  corral's first JavaScript audit surface.** That mapped result is now pinned in
  the CI sweep as its own row (`express+tests`) alongside the unmapped zero,
  because the zero alone was one-directional: it catches JS pairing being loosened
  into false positives, but a vanished JS plugin or a dropped `.js` extension
  produces the same zero and would have kept the gate green. The mapped row is the
  positive assertion — verified by removing `.js` from the plugin and confirming
  only that row goes red.
- **Signatures and complexity for six languages.** Go, Python, Ruby,
  JavaScript, TypeScript and PHP. Python previously skipped class methods
  entirely and the other three had no extractor at all, which mattered more
  than it looks: the mutant-generator shards by SYMBOL, so a file that corral
  could not read symbols from collapsed to a single generator seat instead of
  up to eight — silently, on a run that still reported as complete. Measured:
  `requests/adapters.py` 1 symbol → 19, `rubocop` 729 of 736 files measured,
  `express/lib/response.js` 2 → 20. PHP's own extractor shipped later
  (2026-08-31), receiver-scoped to the enclosing class/trait from the start.
  Rust's followed with its plugin (`internal/repoindex/extract_rust_cgo.go`).
- **Coverage-guided test selection is the default in every language** (Python
  first; the generated language-support table lists the rest, Ruby under
  RSpec), replacing
  the paired-file scoping this section used to describe (`--scope-tests`,
  since removed): a file is graded by the tests execution evidence shows
  actually run it, not by a filename convention, with `--whole-suite` as the
  disclosed opt-out.
- **`corral scans list|show` — reading the ledger back.** For its whole life
  that ledger was write-only in practice: every scan and every per-file
  disposition was recorded, and nothing shipped could get any of it out. You
  needed a `duckdb` CLI (absent from the host that writes them) or a
  hand-written Go program. `scans list` shows recent scans; `scans show <id>`
  their per-file rows — and, crucially, **why a proven-gap count of 0 is 0**:
  writer-failed, test-unsound, or a genuine "tried and missed" where a sound
  test graded and proved nothing. The ledger stored the flags telling those
  apart from the start; nothing could say it out loud. It reads the ledger
  directory now (`--ledger <dir>`), not the retired DuckDB file: no brain and
  no database required, read-only by design (a scan ledger records what happened;
  it is not adjudicated after the fact the way critic findings are). NULL kill
  rates render `—`, never `0.00`, all the way to the terminal — the same
  discipline that governs the column type now governs the display.
- **The evidence behind `ProvenMissed`, not just its magnitude.** A count
  cannot be interrogated. The verdict and the ledger now also carry which
  survivors the authored test actually killed, and **the authored test itself
  — retained even when it proved nothing**, which is the only case it exists
  for. `scans show <id> --evidence` prints it. This was added the day a paid
  third-party audit produced a sound, collected, genuinely-grading test that
  killed 0 of 10 survivors and left no record of what it had tried, so the
  only way to ask was to pay for another run.
- **Honest evidence labels.** Reading the ledger for the first time
  immediately exposed a false claim written into every scan ever recorded:
  files rejected *before* any test-pairing was attempted (`no-language`,
  `is-test`) were still labelled `paired`. The label now turns on whether a
  pairing was actually attempted, and an unknown future reason falls back to
  "no claim" rather than inheriting one. A write-only store hides its own
  data-quality bugs; this one had also contradicted a contract written seven
  lines above it in the same file, for months, unnoticed.

**The substrate.**

*Most of this block is **Tier-2 and frozen**: it shipped, it is supported, and
`certify` and `review` no longer run through any of it. The engine is one Go
binary and the record is a git branch; a daemon is something you may run, not
something corral needs. Kept here because it shipped and the history is worth
keeping — not as a description of the path the product takes today.*

- **Multi-model, multi-forge; the `bwrap` + container jail; the attributed action
  ledger** — every consequential action recorded and attributed to a verified
  principal; the subject of the record doesn't control the ledger.
- **The learning loop** (findings → human-approved skills) and **shared memory +
  skills** (fleet-synced), all behind the human gate — a worker proposes, only a
  superuser publishes.
- **Model×role telemetry / the gate-earned leaderboard** — each model's per-role
  performance (sample-weighted, honest about thin data), the data layer routing reads
  from.
- **Shared reach — the MCP gateway.** Register any service (yours, wrapped as MCP)
  with the brain's gateway; the herd then shares *knowledge, behavior, context, **and
  reach*** — one uniform pattern, access shared, credential held brain-side. Governance
  is deliberate, to bound mischief: a personal endpoint is owner-scoped (one user's
  endpoint can never affect a teammate), only an admin promotes one to team-wide
  (optionally swapping in a team credential), the brain holds every upstream secret and
  never returns one, SSRF-guards every dial (resolve-and-pin), and appends every
  proxied call to the audit ledger attributed to the verified caller.
- **Portable credential keystore** — provider keys + the worker token, an embedded
  resolver (env → OS keyring → age-encrypted file) with a `corral secret` CLI; secrets
  never touch argv, logs, or plaintext-at-rest; the age identity fails closed.
  Security-reviewed adversarially before shipping.
- **Headless daemon + thin, release-signed rendering clients** — the brain emits no
  UI; it hosts the console as a versioned `/console` bundle each client
  (`corral-admin`, read-only `corral-observe`, `corral-desktop`) fetches, **verifies
  against a pinned key** before rendering, and reverse-proxies only `/api|/events|/mcp`
  with a bearer that **never crosses to the browser**. Guarded by a loopback host-gate,
  a same-origin check, and a `SameSite=Strict` session cookie — adversarially reviewed
  end-to-end.
- **Durable replay + the story engine** — every run's rows survive indefinitely and
  replay on the corral canvas at up to 16×; with reasoning capture on, the replay
  streams each model's *real, captured reasoning* alongside its commands, so you watch
  the herd **think**, not just move.
- **Fleet analytics to MotherDuck.**
- **The accountability warehouse, in the browser** — a public page
  (`corralai.dev/warehouse`, "DuckDB integration" in the nav) runs DuckDB itself,
  compiled to **WebAssembly, client-side in the browser**, over corral's *real* audit
  data: two self-hosted parquet extracts — the signed hash-linked verdict ledger
  (`audit_ledger`) and per-model×role execution telemetry (`bug_catches`) — with preset
  queries, a live query box, and `?q=<sql>` deep-links (a claim is one click from the
  SQL that grounds it). No backend to query; the same schema federates to MotherDuck
  for streaming-live.

## Ahead — the accountability plane

`corral certify` is the first brick of a second arc: corral not only *runs* the audit,
it becomes the way a team **accounts** for what its agents — the herd's, or a dev's
own — actually produced. The engine that already contains, certifies, and records is
exactly the engine that can *attest* and *federate*.

- **One-command agent onboarding.** The first half shipped as `corral setup`
  (rc.29): it detects your coding agents, shows the plan, asks first, and wires
  corral's read-only MCP server and skill into them. Still ahead, and not
  built: independent, dev-driven agents (starting with
  **Claude Code**, richest hooks) join with `corral hooks install` — deterministic
  passive telemetry to the brain via the agent's own hooks, no behavior change, no
  reliance on the model *choosing* to report. Capture is deterministic — the same
  principle as certify-by-execution: don't trust the agent's word, capture it.
- **The MotherDuck accountability warehouse.** The public browser-DuckDB page
  (Shipped, above) proves the model on one project's data; the next step federates
  signed records from every dev, CI runner, and project into one shared, queryable
  warehouse — the *same* DuckDB schema, a DSN flip. Read-only **shares** hand a client,
  an auditor, or a conference room a live, verifiable slice with zero infra. The
  firehose stays local and cheap; only signed summaries federate.
- **The shared corpus — the moat.** A blind-spot pattern proven once ("length-only
  validators miss the character-class rules") becomes a shared, versioned, **signed**
  skill every client's audit can pull — so a first-time client audits with the whole
  network's execution-proven experience, not from zero. Value prop: *corral makes your
  local tests stronger by pulling from a shared corpus of verified, signed findings.*
  Patterns, never code; execution-proven, human-gated, attributable — a data flywheel
  made of facts, not opaque weights. **Not near, and deliberately so:** today no
  audit reads shared memory or skills at all, and the docs say so plainly. An
  auditor that carries opinions in from elsewhere is harder to check than one that
  starts from the code in front of it, so the bar for this is a signed,
  execution-proven pattern that a reader can trace — never a corpus the audit
  quietly consults.
- **The swarm's remaining slices** — the resource-aware optimizer (size the fan-out
  from execution-proven yield × host resources) and per-region/per-complexity-band
  model effectiveness (the tests × mutants matrix itself SHIPPED — see above), plus
  widening the matrix beyond go + python.

## Ahead — the two things actually blocking whole-repo audits

Named plainly because they gate everything above them, and because measuring them
in August 2026 reversed an assumption this roadmap previously carried.

- **Widen what a scan can even see.** On `pallets/flask`, 236 files walked yields
  **9** auditable candidates: 153 aren't a language corral reads, 27 are tests, and
  **47 are source files whose tests convention could not pair**. That last number is
  the addressable one. Pairing is filename convention, which cannot work on a
  project that names tests after behavior rather than after source files — and a
  looser rule is strictly worse, because a wrong pairing plants faults in one file
  and grades them against another's tests, producing a confident signed wrong
  answer. The `--tests` map (Shipped) is the current lever and it is homework, not
  a product. Coverage-derived pairing, using the preflight's own instrumented run
  to observe which tests actually execute which files, SHIPPED: it is the
  `evidence-paired` count on the report's candidacy line, and it widens
  candidacy past filename pairing on a real run. Since rc.29 the pass runs on
  every real run with no flag, in all seven shipped languages (Swift's pass
  has run only as `--dry-run --evidence --substrate workspace`, on
  taplin/Lariat), and `--dry-run
  --evidence` shows its result for free. What is left: a Rust file whose tests
  are inline has nowhere to land a written test and is never audited, a Swift
  file no name pairs is not added by evidence (which file of a test target an
  authored test would go in is not built), and a
  suite the jail cannot run needs `--substrate workspace` for the pass to see
  anything (`docs/corral/evidence-pairing.md` records both on real repositories).
- **Make the substrate that works go faster.** An audit costs `O(mutants × the
  TARGET's suite runtime)` — measured at 1.46s/suite on flask but ~74s on
  `psf/requests`, a 50× spread between two ordinary Python projects. Parallel
  mutant scoring shipped (above), and it is **only safe on the jail substrate**.
  The catch, measured across three foreign repos: the jail could not run two of
  their suites at all (one wants a live server on a fixed port, one generates a
  TLS CA at test time), while the workspace substrate — which runs in the real
  checkout with the real environment — handled all three. **That unlock SHIPPED in #171:
  the workspace substrate scores mutants concurrently in private per-job trees,
  sized by `--swarm` (budget/4, min 1).** Measured on `psf/requests`: 48m56s
  sequential to 17m34s at six trees, with the two mutant sets identical (39/39) —
  which is the part that mattered, because a faster run that scores a different
  set is not the same run. #172 followed with the tracked-symlink copy bug that
  the first measurement had blamed on concurrency.
  Chasing foreign environments one repo at a time remains the same endless tail
  as parsing every ecosystem's test-discovery config, and is still rejected for
  the same reason.

  THIS PARAGRAPH SPENT DAYS SAYING THE OPPOSITE, and it is worth recording why.
  It called the sequential runner "the blocker" and the concurrency work "the
  unlock" after both had merged. Every outside reviewer who read this file then
  named an already-shipped feature as corral's number-one remaining task — a
  roadmap is the one document a reader trusts to be current, so a stale line here
  propagates further than a stale line anywhere else. The gates walk this file,
  but they check advertised refs and version pins; nothing mechanical notices that
  a paragraph contradicts a merged commit. That residue is real, so: when a claim
  here is superseded, edit it in the SAME pull request, because nothing downstream
  will.

  **And then it happened again, to the whole document.** That rule was written
  here and enforced nowhere, so through September 2026 this file went on opening
  on "(v0.1)" and naming the hosted brain as the guiding invariant, while
  `certify` and `review` overtook the brain, the ledger branch became the record,
  and v1.0.0-rc.13 shipped on both. Someone reading the roadmap to find out what
  corral is would have missed the two things it now leads with. Same defect,
  larger blast radius: a rule stated in one place and enforced at no door.

## Open question — is a proven gap the gap the goal named?

A proven gap is three facts, each checked by execution: the mutant survives
the suite, the authored test passes on the unmutated code, and the authored
test fails on the mutant. What is **not** checked is the fourth claim the
report implies — that the mutant breaks the clause of the goal it was planted
against. The generator is asked to violate the goal, and nothing verifies that
it did. A mutant that breaks the code some other way still yields a "proven"
gap, just not the one the goal named. Run with concern-style goals (Warp's
`secret_redaction`, 2026-10-17: "Enterprise outranks User"), that difference
is the whole claim: "these tests cover the stated concerns" currently rests on
the generator's word.

- **What we have not seen.** No run has yet shown an off-goal mutant. This is a
  gap reasoned to, not one observed, which is why it is written down rather
  than built.
- **The shape, if built.** Not a new opinion seat: a model saying "this mutant
  fits the goal" would be advisory, like the critic, and could never back the
  claim. Instead, point `corral review` at the audit's own output. For each
  proven pair, the reviewer must attach a reproduction that demonstrates which
  goal clause the mutant violates (a script corral runs), and the verifier tries
  to refute it. What reproduces is evidence; what does not is recorded as an
  unverified, off-goal-suspect pair. It never changes a count or a status.
- **Rejected.** A deterministic check that a mutant violates a goal written
  in prose does not exist in general. Restricting goals to executable
  properties would make the check possible and the goals useless to most
  operators.
- **Until then.** Read the proven tests against the goal by hand before they
  leave the building, which is what a reviewer receiving them does anyway.
- **What would move it up.** One observed off-goal proven pair, or a consumer
  (a paper, a contribution) that needs "covers the stated concern" as a
  checked claim rather than a read one.

## Ahead — operate the gate at scale

The reviewer's seat moves from *author* to *assessor*: set the model mix, watch the
board, approve the merges.
- **Model management.** The declared role→model policy already drives spawn-time model
  resolution and the console's topology view, and the earned per-role leaderboard is in
  (Shipped, above); still ahead: assigning models to roles from a **settings panel**
  instead of env config, and role→hardware scheduling driven by the measured fit.
- **Cross-model evaluation.** Accuracy is in — the eval harness benchmarks the pool
  over a versioned known-adequacy corpus, execution-proven (Shipped, above); still
  ahead: speed and cost alongside it, per role, in one controlled readout.
- **A review cockpit.** The demo cockpit shipped — per-agent audit consoles, the herd's
  proposed tests grounded in DuckDB, accept/reject at the human gate. Still ahead:
  verdicts and findings docked beside the diff in a **VS Code panel**, never reaching
  into the jail.

## Ahead — ready for teams
- **Cost governance.** A token cap (`--max-tokens`) and per-role token spend have
  shipped; still ahead: dollar estimates before a run, and caps per role or model.
- **Concurrency & multi-tenancy.** Many audits at once — scheduled, isolated, fair.
- **Memory hygiene.** The shared corpus stays *fresh*, not merely growing.

## The through-line
Every capability above is the **same pattern** — judged by a party that did not
produce the thing, human-gated, attributed, and written to a record the audited
party does not own. Increasingly it is all just a query over one signed, hash-linked
ledger that happens to live on a git branch. The moat isn't any single UI, and it
isn't the mutation technique, which is decades old and well served by PIT, mutmut
and Stryker. It is that the answers are *execution-proven, attributed, and kept* —
including the ones that were wrong. A record that only keeps what was confirmed is
a highlight reel.

---
*Want to shape this? Issues and verified-harness PRs are welcome — see the
[README](README.md) and [CONTRIBUTING](CONTRIBUTING.md).*
