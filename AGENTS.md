<!-- SPDX-License-Identifier: Elastic-2.0 -->

# AGENTS.md — operating instructions for AI agents working in this repository

This file is for an AI coding agent working **on corral itself**. It is not
about using corral; that is [`CORRAL.md`](CORRAL.md) and
[`docs/corral/`](docs/corral/), which are the corpus corral ships to *your*
project.

Everything here was learned by getting it wrong first. If a rule seems
arbitrary, the paragraph under it is why.

## What this project is

A Go CLI that audits whether a test suite actually tests anything: one model
plants deliberate, goal-violating faults in a file, the project's **real** test
command runs against every fault inside a sandbox, and the kill rate is what
execution measured — never what a model reported. A second, decorrelated model
reads the suite and flags tests that assert nothing; its opinion is advisory and
**can never gate a verdict**.

The single invariant behind all of it: **a claim is worth nothing until
something executed it.** Most defects in this codebase are violations of that
invariant hiding as ordinary bugs — see "The bug shape that keeps recurring".

## Build, test, and the gates that will fail your PR

Go 1.27.5 (see `go.mod`). There IS a `Makefile` (`build`, `install`, `test`, `vet`, `tidy`, `clean`) — it wraps the version stamping — but nothing depends on it and the Go toolchain directly is equally fine.

```bash
go build ./...
go test ./...           # full suite; must be green
go vet ./...
gofmt -l ./cmd ./internal   # MUST print nothing
bash scripts/check-security.sh
```

`scripts/check-security.sh` is the same script CI runs. It asserts, in order:
**gofmt** on every tracked `.go` file, **gosec** with zero MEDIUM-or-higher
findings, and **govulncheck** (non-fatal if not installed locally).

`gofmt` has failed a PR here for a one-line import ordering slip. Run it before
you push; it costs nothing and the CI round trip costs minutes.

Four drift gates bite agents specifically, because their files look
hand-written and are not, plus the licensing gate:

- `bash scripts/gen-cli-docs.sh --check` — the CLI reference is **generated
  from the binaries' own `-h` output**. Never hand-edit it; regenerate.
- `bash scripts/sync-site-assets.sh --check` — the site's vendored replay
  player must not drift from source.
- `bash scripts/gen-language-support.sh --check` — the language-support page
  is rendered from the runner table; regenerate, never hand-edit.
- `cmd/corral/printed_metrics_test.go` walks every function in the packages a
  corral run links: a function that prints a number needs a row naming the
  ledger field that holds it, or a written exemption. Add the row when you add
  a printing function.
- `bash scripts/gen-record-fields.sh --check` — the record-fields page is
  rendered from the tier table (`internal/ledger/tiers.go`); a new field on any
  recorded type needs a tier row there (`TestEveryRecordedFieldHasATier`),
  then regenerate, never hand-edit.
- `bash scripts/check-licensing.sh` — every tracked `.go` file carries the
  Elastic-2.0 SPDX header, and LICENSE/NOTICE/README still say what they must.
  `scripts/add-spdx.sh` fixes the header half. **This one and the
  language-support and record-fields checks run on EVERY change, docs-only included**, as do the
  `^TestDocs` tests, because all of them grade Markdown as well as Go.

### CI workflows

| workflow | what it does |
|---|---|
| `deploy.yml` (`validate`) | the doc gates and the licensing gate ALWAYS; then, only when something other than Markdown changed: vet, provision language toolchains, `go test -v` with a SKIP census, the drift checks, gosec, security gate |
| `foreign-sweep.yml` (`sweep`) | `certify --repo --dry-run` over SHA-pinned third-party repos, diffed against `testdata/foreign-sweep-expected.tsv` |
| `self-audit.yml` | corral auditing corral. Non-blocking, label-gated, all-Gemini, `top: "1"`; provisions and checks the pinned Swift as `validate` does |
| `release.yml` | on a `v*` tag: refuses a tag on an unmerged commit, verifies the console signature for the tag's version, publishes the GitHub Release once `validate` is green on the tag's commit or on a `main` that contains it |
| `deploy-site.yml` | on `site/**` changes: site tests, Playwright, then deploys corralai.dev to Cloudflare Pages |
| `cla.yml` (`cla`) | on every pull request, `scripts/clacheck`: whoever opened it and every commit's author has an entry in `signatures/cla.json`, or is one of the three exempt accounts. An agent never signs for a person |
| `sbom.yml`, `scorecard.yml` | SBOM, supply-chain scorecard |

The test step runs `go test ./... -v` **on purpose**: plain `go test` never
prints SKIP markers, and a sandbox test that silently skips is indistinguishable
from one that passed. A skipped jail test proves nothing about the jail, which is
what the whole product rests on. If you change that step, keep the census.

The sweep's golden file **fails hard when missing** — it must never bootstrap
itself green. Regenerating it is a deliberate act with a human reading the diff.

## Merging

**Always merge through a pull request.** Branch protection has
`enforce_admins: false`, so a direct push to `main` silently **bypasses every
gate above**. The gate existing is not the same as the gate running.

Commit messages here are full sentences explaining *why*, not just what. Look at
recent history before writing one — that convention is load-bearing for a
codebase whose comments carry most of its institutional memory.

## Where corral writes, and the one mode that touches your checkout

**By default corral never runs a mutant against your repository.** Both
`certify --local` and `certify --repo` run on the `jail` substrate: the tree is
copied into a disposable bwrap sandbox, dependency dirs are read-only to the
host (bound read-only, or, on a bwrap with `--tmp-overlay`, overlaid
copy-on-write so a run's writes vanish with it), and every mutant is applied to
the COPY. The unit evidence pass writes that copy once and overlays it for each
unit the same way. `certify --local` has no `--substrate` flag
at all, so it cannot select anything else. What corral does write is its record,
and exactly where is below.

**Where each verb's record goes.**
- `certify --repo` writes one entry to the repo ledger (`<repo>/.corral/ledger`,
  or `--ledger` / `$CORRAL_LEDGER`) and a copy to the **machine ledger**
  (`statedir.MachineLedger`: the state directory's `ledger`, override
  `CORRALAI_MACHINE_LEDGER`; `corral state paths` prints it). Its rows count files in skipped or gitignored directories and test files (one row per directory, one `<parent>/*` row for loose gitignored files, one per language) instead of listing each; `--record-every-file` restores one row per file. A `--repo` tree
  with no commit writes neither entry.
- `corral review` does the same: repo ledger entry plus the machine copy.
- `certify --local` writes its entry to the machine ledger by default, plus
  `--ledger <dir>` if given. It writes nothing under the repository.
- `corral demo` runs `certify --local` and has no opt-out: its entries go to
  the machine ledger, so its measurements are not left only in DuckDB. They
  record no repo identity (empty repo and commit, identity `none`) even when
  the demo directory sits inside a git checkout: a demo is never a project's record.
- `--no-ledger` skips the machine copy on `--repo`/`review` (and the repo entry);
  on `--local` it skips the machine ledger and an explicit `--ledger` is still
  written.
- No verb puts the MACHINE COPY inside the checkout it audits (the repo ledger
  is a separate write that does land in the repo by default): a machine ledger
  that resolves inside it, unless it is the repo ledger itself (that directory
  IS written, as the primary entry, and no skip is printed), is not written (not even created) and the skip is
  printed (`machineLedgerOutsideCheckout`, one helper for all three verbs).
- A failed machine copy is printed and never changes an exit code; a signing
  key the operator cannot use writes nothing (as it does for the repo entry).
- `review adjudicate` and the `ledger` verbs never write the machine ledger;
  they write the ledger directory (and any `--push` target) they are given.

**One substrate mutates the real checkout, and it is opt-in:**
`certify --repo --substrate workspace`. That is what the GitHub Action uses
(`action.yml`), and it is correct there for the reason the flag's own help
gives — an ephemeral CI runner IS the isolation boundary. `--repo-dir` is a
*precondition* of that substrate, not a trigger for it.

Under the workspace substrate the apply/restore ledger is defended: writes go
through `os.OpenRoot` so a symlink cannot escape the root, originals are
journaled, files that did not exist are removed rather than left as strays, and
restore runs via `defer` — covering a failing command, a timeout, and a panic,
each asserted by its own test.

**The residual risk, stated exactly:** `cmd/corral` DOES handle SIGINT/SIGTERM
(`cmd/corral/signalctx.go`), so an interrupt unwinds rather than abandoning the
tree. What remains is narrower: nothing detects a stale mutant left by a
process that died without unwinding at all — a kill -9, an OOM, a runner
reclaimed mid-step — on a `--substrate workspace` run. That is a real gap on
the opt-in path. It does not apply to jailed runs, which is every default
invocation.

(This paragraph said there was no handler at all, for as long as it took to
add one and not come back here. An outside reviewer found it, 2026-09-08.)

So: run `--substrate workspace` only where the caller is the isolation boundary
(CI, a scratch copy, a tree with no uncommitted work), and never on someone
else's machine or checkout.

**Auditing public code is a public service, and its findings are public.** If
it is in a public repository, it is public: it may be audited, and the results
go into the ledger at run time — no embargo, no advance notice to the project,
no courtesy hold. A bug is a bug; corral's own ledger records corral's. The
limits are about conduct, not disclosure:

- mutate only your own clone (the jail, or `workspace` on a scratch copy);
- an agent never pushes to, files issues on, or comments in another project —
  upstream contributions go through that project's own process, in the
  founder's words;
- findings are stated plainly as what execution measured, with no commentary
  on the project;
- an exploitable security vulnerability — not a missing test, not an ordinary
  bug — follows coordinated disclosure on Project Zero's terms: the founder
  reports it privately (the project's `SECURITY.md` or GitHub private
  vulnerability reporting), and the full finding is published when a fix
  ships or at 90 days, whichever comes first (7 days if it is being exploited
  in the wild). The delay protects the project's users, not the project.
  The ledger has no commit-now-reveal-later entry yet, so until it does the
  signed entry is kept locally and pushed at the deadline.

(This said "never audit a repository belonging to someone who has not agreed
to it" until 2026-10-19. It contradicted the ledger's practice of publishing
third-party findings at run time, and it would have ruled out the public
benchmark of real fix commits.)

**`corral ui --write` writes verdicts in the operator's name.** It prints a
launch-token URL that lets the page adjudicate findings as the OS user who
started it. An agent may start it, open it and drive it when the person asks
(to check the page, say). A click on Confirm or Refute is an adjudication, so
the rule for `corral review adjudicate` applies unchanged: record one only for
a finding whose verdict the person has named. Never pass the URL anywhere but
the browser on this machine, and never put a test verdict in a published
ledger; use a scratch copy. The token narrows who can write from any local
process to whoever launched the server, and no further: it is no stronger than
the terminal it was printed in. (Until 2026-10-20 this said an agent must never
start it. That added no protection, since an agent that can run
`corral review adjudicate` can already write, and it left the page's browser
check undone.)

## Running an audit: the traps, in the order you will hit them

Every one of these cost real runs, and none of them announce themselves.

**`--repo-dir` is required for any multi-file project.** The bare
`--code FILE -- <cmd>` form is the *single-file* shape: it seeds only that file
and its test into the sandbox, so a real project's imports and config are absent
and the baseline fails with a build error. Quickstart examples show the short
form; it does not work on a real repository.

**The test command's first token is resolved on the HOST, but the command runs
in the JAIL.** So `./node_modules/.bin/vitest` is refused host-side, while a
bare `vitest` is not on the jail's PATH. What works is a host-resolvable
interpreter with a workspace-relative script: `node ./node_modules/vitest/vitest.mjs`.

**The test command must be broad enough to collect the AUTHORED test.** corral
writes its killing test as a *new file* beside the developer's. Pin the command
to one file (`vitest run path/to/one.test.ts`) and the run grades perfectly and
reports **`proven_missed: 0` forever**, because the authored test is never
collected. Scope to a directory or a prefix. This one has silently under-reported
the tool's best result more than any other.

**Toolchains must be visible to the jail.** Install language test frameworks
system-wide (`/usr`), not `--user`: the sandbox binds `/usr` and will not see a
user-local install.

**The jail is offline.** Anything needing the network fails inside it, by design.

**A Go file's grading runs share a build cache, and one rule keeps that safe.** A
cache shared among runs also holds test RESULTS, and `go` replays one instead of
running the test. So `newGradingJail` (`cmd/corral/jail.go`, the ONE place a grading
jail is built) shares the cache only when the command that warms it (the baseline on
the unmutated code) comes back `lang.RunCacheRewritten` from `lang.RunCacheCmd`
(`-count=1`, added only when the operator gave no `-count` of their own: any explicit
`-count` already stops go storing or replaying a result, and is kept as given); a shell wrapper, an env prefix or an unlisted flag is `unreadable` and
gets no cache and no rewrite. Every command the grading jail is handed is rewritten
through `JailScorer.CommandRewrite` / `JailValidator.CommandRewrite`: `adequacy.Score`
by `baseScoreOpts`, the other doors (`CompliantRun`, the positive control, the compile
check) by `rewriteCmd`. A new door that runs a command on that jail must call it. Only
ONE run ever has the cache writable: the dev pass's baseline, the developer's own
tests on the unmutated tree (`JailScorer.ScoreDevReport` adds
`adequacy.WithWarmBaseline`, only when `WarmCheck` clears that pass's exact baseline
command as `RunCacheRewritten`). `adequacy.Score` never warms unasked, `baseScoreOpts`
must not carry the option, and a jail warms at most once, so a run that includes a test
corral wrote (authored, salvage, critic checks, matrix) can never write what later runs
read. Only bwrap that can overlay a directory shares a run cache (`makeSharedCacheDir`
asks `sandbox.OverlaysDir`). With it, a jailed run sees its workspace at the fixed path
`/corral-work` (`sandbox.WorkTarget`) whatever host directory holds it, and because Go
keys the project's own packages and its vendored dependencies on their directory, the
shared cache serves them as well as the standard library. A bwrap that overlays but
fails the start-up probe of overlaying at a target (`probeOverlayAt`) keeps each run's
host path, and its shared cache reuses only the standard library; the scan header
says so once. The container backend places the workspace at `/corral-work` (checked on
its command line only, never executed) and shares no build cache; macOS
`sandbox-exec` keeps the host path and shares none. A placed run's `TMPDIR` is the
jail's own `/tmp`, not the host's, which names a directory the jail does not have;
the sandbox withholds it (`dropsHostVar`), for every caller. Because a frozen run of
unchanged code is then a full cache hit while a mutant rebuilds what it changed,
every per-mutant time cap is floored at three times the warming run
(`adequacy.mutantTimeoutCap`, which reads the floor through `adequacy.WarmDurationJail`;
`RunCacheJail` embeds it, and `WorkspacePool` implements it with its measured rebuild
run, see the Swift traps below). An authored test that names
`/corral-work` is refused at every writer door (`advpool.checkAuthoredTest`): it would
pass in every jailed run and fail on the developer's machine. A shared cache costs one build cache's worth
of temporary disk space per file being audited at once, removed when that file's run
ends; a corral process killed outright (kill -9, out of memory) can leave
`corral-cache-*` directories in the temporary directory, which nothing removes. The
file's row records `RunCache`, read when the file's run ends and from what the jail did
(`gradingRunCache.final`, `RunCacheJail.Warmed`): `shared` only if a warming run ran on
the cache, `unshared: never warmed (<why>)` if it was mounted and never filled,
`unshared: <reason>` otherwise, `""` for a file not graded. It is a field of the file's
result and not of the `Verdict`, whose shape is pinned to the verdict cache. `internal/adequacy/run_cache_replay_test.go`
runs the safety argument against the real jail. The workspace substrate has no cache of corral's making, but its
runs use the operator's own `GOCACHE`, so the same row rewrite is applied there to every
command (`lang.NoReplayCmd`, via `workspaceNoReplay` in `cmd/corral/jail.go`), whether
or not anything is shared: without it the baseline, its stability runs and a timed-out
kill's re-probe replayed `(cached)` results, and a timeout was confirmed as a kill
(`TestAWorkspaceGoBaselineThatReplaysCreditsAFalseKill`).

**A Rust file's grading shares cargo's target directory by the same mechanism, and its trap is mtimes, not results.**
The cargo rows declare `CARGO_TARGET_DIR` as their cache (`cargoRunCache` in `internal/lang/rust_units.go`). cargo stores no
test result, so their `RunCacheArgs` rewrite nothing: a `cargo test` or `cargo nextest run` corral can read is
`RunCacheRewritten` as it stands, and anything else is `unreadable` and shares nothing, as for go. What a shared target/
holds is build output, and cargo decides a path crate's build is still good by comparing its source files' mtimes with
the build's. So `runInJailCache` takes the cache BEFORE it writes a run's workspace: a frozen run's files are then always
newer than the warm build, and the project's own crates are rebuilt in every run while the vendored dependencies are not.
Before that order, a mutant written while the warm build was still running was graded as the original
(`TestACargoRunIssuedDuringTheWarmBuildIsGradedOnItsOwnCode`; the backdated-mutant control beside it shows the hazard).
A command naming its own `--target-dir`, which cargo prefers to the variable, shares none. `internal/adequacy/run_cache_cargo_test.go`
runs this argument against the real jail.

**jest shares its cache directory by the same mechanism, named on the command, and its traps are `--onlyFailures` and ts-jest.**
jest reads no environment variable for its cache, so its `EvidenceCache` has no `Env` and declares `Args`
(`--cacheDirectory=<dir>`), which `lang.RunCacheCmd` adds to every command the row reads as `RunCacheRewritten`
(`jestRunCache` in `internal/lang/jest_cache.go`); `WithRunCache` takes the `*lang.EvidenceCache`, as `Seed` does, and the
jail sets a variable only for a cache that has one. jest keeps no test result, only transforms keyed by each file's bytes,
mtime-keyed module metadata (safe by the cache-before-workspace order above) and per-file timings, and those timings are what
`--onlyFailures` selects by: on a warm cache a mutant's run ran no test. So a command that sets the cache or selects tests
from jest's records or version control shares none (`jestCacheUnsupported`). A transform is keyed by its own file's bytes,
not the files it imports, and ts-jest compiles an import's value (a const enum member) into the importer, so over a warm
cache a mutant of the imported file was graded as the original (ts-jest 26.5.6): a project whose package.json names ts-jest
or whose node_modules holds it shares none either. That refusal reads the TREE, so `lang.RunCacheFor` takes a reader
(`adequacy.TreeFileReader` over the seed and the dependency binds in `newGradingJail`; the checkout on disk for the scan
header) and has no default one; `lang.NoTree` is the explicit "no tree". The unit evidence pass asks for an `Args` cache
only when `RunCacheCmd` reads the operator's command, as grading does (`askedCache`): through a package script its words
were appended after the script's own and Unsupported never saw them. `internal/adequacy/run_cache_jest_test.go`
runs the argument against the real jail with jest from `CORRALAI_JEST_NODE_MODULES` (CI installs the runner-fixture pins,
which include the Babel presets its TypeScript case compiles with).

## Trying it quickly

`corral demo --writer-model <m> --mutant-model <m> --critic-model <m>` writes a
self-contained Go package and audits it with the real `certify --local`. Use it
to check a change end to end without needing a cooperative target repo — five of
six audits on real third-party code died on the ENVIRONMENT, not on the tool.

`corral doctor` checks sandbox, toolchain-inside-the-sandbox, credentials and
test pairing for free, before any spend. It cannot check whether the suite passes
on unmutated code inside the jail, which is the most common way an audit dies —
run the target's own test command by hand first.

A run echoes the pool's beats to stderr as they happen (`--quiet` disables), and
`certify --local` ends with the tokens it consumed.

## Model routing and spend

**corral has NO default models.** `--writer-model` and `--mutant-model` are
required on `certify --local` and `--repo`; `--critic-model` has no fallback
(`off` disables the critic); `--derive-model` is required on `--repo` unless
`--goals` is supplied. A run with an unnamed grading seat is refused before any
jail, store or spend, and the refusal reports which provider credentials it can
actually see. The brain is the same: with no `CORRALAI_ADVPOOL_MODELS` the
pool is DISABLED rather than cold-starting on something nobody chose, and the
leaderboard can only re-seat a role to a model the operator named in that herd
(with an evidence floor) — never to one a worker's self-report introduced.

This is deliberate. corral claims to be model-agnostic, and a binary that names
one vendor's models when the operator named none is making an exception to that
claim. We run Claude; we do not make anyone else.

**`--models a,b,c` lets the record propose seats, from models the operator
named on that run. A pool is not a default.** `certify --local`, `certify
--repo`, `doctor`, `demo` (which forwards it to `certify --local`) and `review`
take it. Every member is resolved and credential-checked before anything is
proposed (`certify --repo --dry-run` checks no member's credential, as it
checks none for any seat); a seat named by its own flag is a pin and wins; the measured seats
(mutant-generator, test-writer, reviewer, verifier) take the best-ranked pool
member with at least `modelrank.DefaultMinRuns` (5) observations in that seat's
own unit; the goal-deriver takes the first member in the order the operator
typed, and the critic, unless it has such a row, the first member that is not
the writer, preferring one from a different provider. Pins are resolved by the
same resolver as the members (`resolvePins` in `models_pool.go`), so the hard
rule (critic is not writer, verifier is not reviewer) and the provider
preference compare resolved models, pins included; comparing the typed text let
`anthropic/claude-sonnet-5-5` and `claude-code:claude-sonnet-5-5` sit in both
seats. A seat nothing
qualifies for is refused with the flag that would fill it, never filled from
outside the pool and never by lowering the floor. The plan is printed and
nothing runs until the operator answers `y` or `yes` with both stdin and stdout
on a terminal (anything else declines, exit 0); otherwise it prints the
equivalent seat flags and a last line saying nothing was run, and exits 0,
so a pipeline must pass the seat flags itself. There is no `--yes`. `doctor` and
`certify --repo --dry-run` print the plan and ask nothing. The evidence is
the machine ledger only, with no fallback to another source. The proposer is
`internal/autoseat` (a pure function) and it is the one door:
`TestOnlyAutoseatDecidesASeatFromEvidence` fails any other file in `cmd/corral`
that imports it, or that uses `modelrank.Rank` or an evidence reader
(`defaultRankLoader`, `machineLedgerRankEvidence`, `scorecardRankEvidence`,
`bugcatchRankEvidence`, `warehouseRankEvidence`) outside the files it lists, `TestEveryDoorWithSeatFlagsRegistersModelsFlags` fails a door
that registers `--models` and never calls `seatFromPool` (or forwards it, for
`demo`), and `models_pool.go` is the only caller. How each seat was
chosen is recorded on the entry as `SeatedBy` (`operator`, `evidence` or
`order`, keyed by role) beside `SeatEvidence` (what the ranking read, named
without the ledger's directory: the entry is signed and may be published),
both tier DECLARED; `SeatEvidence` is kept only while a seat the entry records
was seated by evidence (`autoseat.EvidenceFor`). A seat filled by an accepted
proposal is recorded as `evidence` or `order`, never as `operator`, because a
person pressing `y` did not choose the model. `seatFromPool` measures the plan
interval (evidence load to the answer) as `poolSeating.PlanWait` and pauses the
door's host sampler across it; the doors subtract it from `total_millis` and
keep `started_at` at the run's real start, so a `--models` entry's figures are
comparable with any other entry's. The ranking reads no critic adjudications from the machine
ledger, so the critic is always seated by order unless pinned.
`corral models rank` itself still seats nothing. `--autoseat` (seat without
asking) and exploration (seating below-floor members in the shadow seats) are
NOT built; do not document them as features.

**The shadow challenger is OFF unless named**, and it doubles the mutant count
when on. It used to default to a Claude model and be on, which quietly kept an
Anthropic seat alive through an otherwise all-Gemini run.

**Any seat can run on a SUBSCRIPTION, through one resolver.** `agentbackend.ForSeat`
(`internal/agentbackend/agentseat.go`) resolves every CLI seat — `certify`,
`demo`, `doctor`, goal derivation, shadow seats and `review` — either to a
coding-agent CLI in `agent:model` form (`--writer-model codex`,
`--reviewer-model claude-code:claude-sonnet-5`, a bare name for the tool's
default model) or to an API model. `claude-code`, `codex`, `antigravity` and
`copilot` (GitHub Copilot's CLI, which must be pinned: `copilot:<model>`)
come defined; any other agent is the operator's own, defined as
`CORRALAI_AGENT_<NAME>="<command line>"` with an optional
`CORRALAI_AGENT_<NAME>_WIRE` (`claude-json`, `codex-jsonl`, `text`). The agent
brings its own auth, so a seat costs nothing per token on a Pro/Max/Plus plan
— a run with no API key in the environment was executed for `claude-code` and
`codex` (2026-10-13) and for `antigravity` (2026-10-17, mutant and critic
seats; its headless tool denial sometimes leaves an empty reply, see
`docs/corral/agent-seats.md`).
Three properties are deliberate. Seats **start cold**: the built-in `claude-code`
definition loads no settings sources, MCP servers, skills or session file (a
one-line prompt measured 561 input tokens, against about 108,740 with no flags),
so an audit never sees the operator's own CLAUDE.md or memory. They are
**metered by their wire**, not by their name: `claude-json` and `codex-jsonl`
report tokens, and a `text` seat (antigravity, or any definition that
declares no wire) prints `not metered` and is refused under `--max-tokens`,
because a cap that cannot see a seat is not a cap. And an environment failure
is a seat-environment failure, never charged to the model: a missing binary
(refused by `ForSeat` before anything runs), claude's `is_error` /
`terminal_reason`, codex's `error` / `turn.failed`. A subscription limit has
not yet been observed on either CLI, and a `text` wire cannot tell a limit
notice from a reply (`docs/corral/agent-seats.md`). The agent CLI inherits
corral's environment, so an exported vendor API key may bill instead of the
subscription; and `codex`'s read-only sandbox still lets it read the host. (This paragraph said `review` could run on
a subscription and `certify` could not, and pointed at
`cmd/corral/review_agent.go`, which no longer exists. The brain's Pro/Max line in
`docs/corral/brain.md` is a separate thing: that is the frozen brain's harness.)
`ollama` is local and free, the other zero-cost way to run seats. It is a
daemon you declare (`.corral/models.json`, `OLLAMA_URL`, or a pinned
`MODEL_BACKEND` gateway), never a default: there is no default backend, model or
address.

**No vendor is ever guessed from a model's name.** A hosted seat is named
`vendor/model` (`anthropic/claude-sonnet-5`, `google/gemini-3.6-flash`,
`openai/gpt-6`; a closed set), a registry entry, or a model a declared daemon
serves; a bare `claude-sonnet-5` is refused. The guess used to decide where the
audited source and a credential went: a local `gpt-oss:20b` was routed to OpenAI
by its `gpt-` prefix (founder ruling 2026-11-12). The prefix table
(`apiVendorOf`) survives only to LABEL recorded entries and agent seats, and
`TestNoRoutingPathReachesTheNamePrefixTable` fails any function returning a
Backend that reaches it. A key alone does not move providers either: set the
seat *and* the matching key. An explicit `MODEL_BACKEND` pointing at a gateway
(OpenRouter, Ollama) receives every seat verbatim and is never re-routed.

`CheckDecorrelation` enforces only **critic ≠ writer** — a property, not a
vendor, so any two distinct models satisfy it. It is legal to run every seat on
one vendor — which satisfies the letter
of "decorrelated" and not its point. Prefer genuinely different vendors.

## Adding or changing a language plugin

Plugins live in `internal/lang/` (`go.go`, `python.go`, `ruby.go`,
`javascript.go`, `typescript.go`, `php.go`, `rust.go`, `swift.go`). A plugin declares detection, test-path
convention, test command, compile check, the role system prompts, and
`TestNamesInSource` (the static test list the critic must judge, in every language;
it returns nil — no list — whenever it cannot name every test exactly).

**A fact about a test RUNNER goes in its row, not in a plugin.** Fail-fast
flags, listing tests, running one test, naming the failing test, salvage,
flaky reporting and run disclosures are one row per runner in
`internal/lang/runner.go`; callers ask through `lang.RunnerFor` and the thin
functions beside it, never the plugin. A new runner is a new row, ordered
before any more general row whose word its command also contains. Two gates
follow every change there: `TestEveryLanguageHasEveryCapabilityOrSaysWhy`
(`internal/lang/parity.go`: a language lacking a capability needs a written
exemption, and an exemption for a capability it now has fails), and
`bash scripts/gen-language-support.sh --check`, which renders the public
support page from the same table. `testdata/runner-golden.json` is what the
per-plugin methods answered before the table replaced them; it is never
regenerated, and the table may only ADD an answer where it records none
(`goldenDiffs`). A runner capability ships with its runner's real output
under `internal/lang/testdata/runners/` (`scripts/capture-runner-fixtures.sh`).

Two rules, both learned expensively:

**A compile check must be scoped to the audited file and its test — never
project-wide.** A whole-project type-check fails on any pre-existing error
anywhere in the repository, so a perfectly good authored test is rejected for
reasons the audit never touched, and every survivor is reported unproven while
the run still looks healthy. Go scopes `go vet` to the audited package;
TypeScript names the two files explicitly; Swift builds the one SwiftPM target
the test belongs to (`swift build --target`). The mutant compile gate hands the
check the developer's test beside the source (`JailScorer.mutantGateTestPath`),
so a mutant that breaks only the tests' build is invalid rather than a kill, and
falls back to the source alone when the check already rejects the unmutated code
with that test (`adequacy.WithMutantCompileFallback`; the run's log says so). A
plugin's check must therefore accept a test path that is the developer's, not
only the authored one.

**Swift: the traps adding it hit.** Each cost a run or a wrong conclusion.

- **Swift does not run in corral's sandbox.** `swiftPlugin.JailPreflight`
  refuses every jailed run (declared by `lang.SandboxRefuser`, whose refusal
  its `JailPreflight` returns): the seed leaves `.build` out, which holds
  SwiftPM's resolved dependency checkouts, and the jail is offline. A Swift
  audit exists only on `certify --repo --substrate workspace`, so every rule
  above about that substrate applies to every Swift run: a scratch clone,
  never someone's working checkout. A dry run builds no sandbox and is not
  refused. `corral doctor`'s sandbox and toolchain checks rehearse a jailed
  run and it has no `--substrate` flag, so for a Swift `--code` file it fails
  the toolchain check (or the sandbox check) with Swift's refusal and says
  what it cannot check; run the suite by hand in the clone instead.
- **A warm `.build` copied to another path did not build.** A warm tree
  copied to another path and built again failed (`error: cancelled`, once, on
  taplin/Lariat with Swift 6.3.2; the cause was not diagnosed) rather than
  rebuilt. That one run is why the workspace pool never copies or links a
  build directory into a tree, so each tree builds its own from scratch (a
  `.build` git does not ignore makes the pool one tree), and why sharing a
  warm build between trees is not built.
- **The Swift grammar sets aside code it cannot parse, often.** tree-sitter
  wraps what it cannot place in an ERROR node and goes on; with the Swift
  grammar corral links (smacker's copy of alex-pinkus/tree-sitter-swift
  0.5.0) 15 of the 68 Swift files under taplin/Lariat's `Sources/` (at
  be0c5fd) had one, and in
  `Sources/LassoParser/LassoParser.swift` it was lines 14-312, a whole struct,
  set aside at a string holding `/*` followed by a negated call on one
  holding `*/`. A parse that set code aside outside every function it read is
  no reading of the file (`repoindex.ErrIncompleteParse`, a rule shared by
  every language): the file gets one generator seat and the default budget,
  never a surface missing the set-aside functions. That grammar's 0.7.4
  (`0.7.4-with-generated-files`, ABI 14, loads in smacker's runtime) set
  aside code in 5 of those 68, that one included; it was
  not adopted: `go mod tidy` failed in a scratch module that required it
  (its binding's test imports a module path that does not resolve), it
  does not link beside smacker's copy (both define `tree_sitter_swift`), and
  it would not have read that file either.
- **swift-testing matches `--filter` against the test id followed by its
  source location** (`/<file>:<line>:<column>`). A `$`-anchored id selected
  nothing, and the run exited 0 with `Test run with 0 tests`
  (`testdata/runners/swift-filter-dollar.txt`). The row anchors with
  `^<id>(?:/|$)`. Nothing shared yet catches a one-test run that ran zero
  tests and passed, in any language; each of the four id shapes in the
  runner fixture was run to show it selects exactly one test.
- **`swift test` has no fail-fast, its failure lines arrive late, and its test runner escapes a group kill.**
  corral stops a Swift mutant's run itself at the first line that says a test failed (the row's
  `FailureLine`, `adequacy.FailFastRun.StopAt`, honoured by the workspace runner only, as
  `StopAtLineJail`). Two traps made the first version useless or unsafe. Piped, both frameworks'
  lines reached corral only when the run ended (Swift 6.3.2 and 6.4.3; `NSUnbufferedIO=YES` changed
  nothing on Linux), so the run goes through `stdbuf -oL -eL`, and a host without `stdbuf` uses no
  stop line. And `swift test` starts each test runner in a process group of its own, so killing the
  run's group left the runner going on in the tree; the group kill (`killProcGroup` in
  `internal/sandbox/proc_unix.go`, which a timeout uses too, and `sandbox.StopRun`, the watch's) now
  also stops and kills every descendant it finds in `/proc`. Without `/proc` (macOS) it cannot, so
  there the workspace stops no run at a line (`sandbox.KillsWholeTree`). A killed run's wrappers
  never reach their EXIT traps, so on the workspace substrate they make their temporary files in a
  directory the runner makes for each run and removes from Go (`lang.RunTmpDirVar`); `stdbuf` gets
  that directory as its TMPDIR, and `env` puts the command's own back (the Rust coreutils' `stdbuf`,
  Ubuntu 26.04's, leaves a directory in TMPDIR on every run). The suite's own TMPDIR is never
  changed: jest keeps its cache under it. And a stopped run is short, which exposed a third trap: Swift 6.3.2's driver judges a
  source unchanged when it is rewritten within the same whole second, so the original restored at
  once after a stopped mutant ran the mutant's code on the next build. A Swift workspace's every write
  and restore now waits out the file's second (`lang.SourceMtimeGrainer`, `adequacy.WithSourceMtimeGrain`,
  `waitOutGrain`); declared per language because applied to all it pushed corral's own test suite
  past its 10-minute limit. A stopped run
  writes no swift-testing record, so its kill is named from the printed line and confirmed by a
  repeat, never by confirm-alone. `adequacy.TestScoreStopsARealSwiftMutantAtItsFirstFailingTest`
  runs it against the real toolchain.
- **A trailing comment measures nothing; a leading one measures a mutant.**
  On the workspace substrate every run rewrites the audited file, the baseline
  included, so SwiftPM recompiles it every time, and what a mutant pays beyond
  that is the relink. A comment added at the end relinked nothing; a comment
  put first moves every later line, which changes the compiled object, and
  relinked the same six products a mutant relinked (measured on
  taplin/Lariat). That is the rebuild
  probe (`lang.RebuildProbe`, every language's since 2026-11-26). An unused `private func`
  was tried too and rejected: it changes the module's interface and rebuilds
  every dependent target, far past what a body mutant costs.
- **`--enable-code-coverage` in the default build directory evicts the
  ordinary build, and back again.** Coverage therefore builds in
  `.build/corral-coverage`.
- **SwiftPM's own coverage export is not whole under `swiftbuild`, so corral
  merges and exports the profiles itself, and CI pins the toolchain per
  Ubuntu release.** Swift 6.4 made `swiftbuild` the default build system;
  under it each test target is its own product and SwiftPM's export covered
  one of them, so on 6.4.2 the XCTest target's files were missing from the
  report (CI's first run on `ubuntu-latest`, Ubuntu 26.04, which ships Swift
  6.4.2, failed `TestCapturedCoverageReportsMatchALiveRun/swift` on it).
  Pinning `--build-system native` fixed that, and 6.4.2 warns native is
  deprecated. Swift's `CoverageCmd` now runs the merge-and-export Rust's
  coverage shares (`llvmCovMergeExportShell`) with the toolchain's own
  `llvm-profdata` and `llvm-cov` (only beside the resolved `swift`; missing is
  unavailable), under whatever build system the operator's command uses.
  **The objects are the products whose build ID this run's profiles name**
  (`llvm-profdata show --binary-ids`, `readelf -n`), not every product with
  a coverage map: `.build/corral-coverage` outlives a run, and a removed test
  target's product stays there under swiftbuild, so the first version read
  the removed target's file and a removed function's lines (Calc.swift 3 of
  6 where a fresh directory gives 3 of 3; `TestSwiftCoverageReadsOnlyThisRunsProducts`).
  Every ID the profiles name must be found, or coverage is unavailable.
  Measured 2026-11-20 on 6.3.2 and 6.4.2, native and swiftbuild: the fixture,
  a library variant and that rerun all gave a fresh directory's report. An
  unchanged rerun rewrites no product, so "newer than the run" cannot pick
  them. A run that does not pass is not read: a test that traps leaves no
  profile for its process, and the exit status does not tell that from a
  failing test. The capture of `swift-codecov.json` runs the plugin's own
  script through `scripts/swiftcoverageexport` (`lang.SwiftCoverageExportCmd`),
  not a copy of it.
  swift.org publishes no 6.3.x for Ubuntu 26.04, so the provisioning script
  pins 6.3.3 on 24.04 and 6.4.3 on 26.04 (6.3.2 and 6.4.2 until 2026-11-28, the releases the committed runner captures were made on; the new pins printed the same, but for timings, build progress and backtrace addresses), puts links to the pinned toolchain's
  `swift` and `swiftc` first on PATH, and `deploy.yml` and `self-audit.yml`
  fail the job when `swift` is anything else (one script,
  `scripts/ci-check-pinned-swift.sh`). Both workflows cache the Swift tarball
  with `actions/cache` under the key `ci-provision-test-toolchains.sh
  --swift-cache-key` derives from its own pins; the signature is still fetched
  and checked on every run, cached or not, before anything is unpacked. (Its whole `usr/bin` first on PATH put Swift's
  `llvm-profdata` ahead of the one Rust's coverage finds there, and the three
  real-toolchain Rust coverage tests failed in CI on a raw profile format
  mismatch; Swift's coverage finds its tools beside `swift` through those
  links, never on PATH.) Swift
  6.4.2 also changes what `swift test` prints (one XCTest and one
  swift-testing summary per test product, a `--filter` matching nothing
  prints only `warning: No matching test cases were run`, colour codes in
  build errors when not a TTY); the committed runner captures are 6.3.2's.
  A count of the tests a run executed must therefore sum every summary, not
  read the last: the capture script's `swiftran` and the test helper
  `swiftRan` add every swift-testing `Test run with N tests` and the
  `Executed N tests` that closes each outermost XCTest suite (reading the
  last of each counted 5 where 8 ran on 6.4.2).
- **Swift 6.5 renames the coverage flags corral passes, and adds a build cache.** On the
  6.5-dev `nightly-main` build (2026-11-28) `--enable-code-coverage` and `--show-codecov-path`
  still work and corral's Swift tests pass, but each prints a warning that it is deprecated and
  "will be removed in a future release". The new names are `--enable-coverage` (not in 6.4.3, so
  `CoverageCmd` cannot switch before 6.5 is the oldest Swift it runs, or it reads the version)
  and `--show-coverage-path [<mode>]` (already an alias on 6.4.2). The same build adds
  `--enable-build-caching` with `--enable-build-cache-prefix-mapping`, "allowing copies of a
  package at different paths to share cached outputs", which is what the Swift run-cache
  exemption and the warm-`.build` trap above are about; nothing is built on it until it ships.
- **`( set -e; … ) || echo …` makes `set -e` inert inside the subshell**: bash
  ignores errexit in a command whose status is tested by `||`. In the CI
  provisioning script that shape would have linked a partly unpacked Swift
  onto PATH, and it ran as root a `rustup-init` whose checksum had failed
  (reproduced in a container with a tampered download). The script now runs
  the subshell on its own and reads `$?` on the next line; its header says
  why.

**A plugin's system prompt pins ONE harness, and real projects pick their own.**
That is correct in single-file mode, where corral owns the harness, and wrong
against a real repository. The writer is shown the project's existing test file
and told, with explicit precedence, to match it. If you edit a
`TestWriterSystem`, do not re-introduce a hard "builtin modules only"-style rule
without a way to rank it below the project's own conventions.

## The bug shape that keeps recurring

**A real measurement, correctly computed, then dropped on the floor.** It has
appeared as: a failing baseline's output computed and never printed; that same
string dropped again at a struct-to-struct copy that simply omitted the field; a
kill rate fabricated as `0.00` when nothing had been graded; and a per-role model
scorecard the router could act on for one role in three.

The standing answer is two gates, not vigilance: the reflection gate in
`internal/ledger/tiers.go` (`TestEveryRecordedFieldHasATier`) fails a recorded
field with no trust tier, and `cmd/corral/printed_metrics_test.go` fails a
printed number that reaches no ledger field and has no written exemption.

When touching anything that computes a number or a diagnostic, ask what reads it
and follow the value all the way to the surface. **A field-by-field converter
fails open on whatever field nobody remembered to add** — prefer a test that
asserts the value survives the boundary.

Related: never let a could-not-measure outcome render as a measured zero. A
`COULD-NOT-GRADE` that explains itself is worth more than a number that is wrong.

## Claims reviewers keep getting wrong

Four independent AI reviews of this repository (2026-09-01) produced eight
confident false claims between them. Every one had the same shape: **the
evidence was read correctly and the state of the world was inferred wrongly** —
which is precisely the failure this project exists to refuse. The list below is
here so the ninth reviewer does not spend an afternoon on the same ground.

Before reporting any of these, run the check named beside it.

- **"`Verdict` is constructed in two places, so a new field can be dropped."**
  **THIS ONE IS TRUE, and it was wrongly listed here as false.** The two sites
  are `tickAggregate` (`internal/advpool/driver.go`) and `timeoutVerdict` in the
  same file, whose own comment says it "is the second Verdict construction site
  in this package, and it has now been the place a field was forgotten more than
  once." Both route through `verdictFromSpec`, which is why a `grep 'Verdict{'`
  finds one literal and looks reassuring — the literal is shared, the field
  ASSIGNMENTS are not. The drift this entry was written to record —
  `timeoutVerdict` carrying `ProvenMissed` without `ProvenMutantIDs` or
  `AuthoredTest` — is FIXED, along with the missing `PoolScored` discriminator
  that made the count unreadable. The two paths remain two paths, so the
  hazard stands: a new scored field must be added to both.

  The entry is left here, corrected rather than deleted, because of HOW it got
  here: the reviewer was overruled on a `grep -rn "func tickAggregate"`, which
  cannot match a method with a receiver. A search that cannot find the thing is
  not evidence the thing is absent. **Grep for the bare identifier before
  concluding a symbol does not exist**, and prefer `go doc` or a compile error
  to a pattern you wrote yourself.
- **"GitLab and Gitea are stubs."** Both providers are complete implementations.
  Exactly two methods return `errors.ErrUnsupported` — `ListOpenPRs` and
  `SetCommitStatus`. The true, narrower claim: **the gate is GitHub-only.**
- **"The workspace substrate has no signal handling."** `cmd/corral/signalctx.go`
  cancels (never exits) so deferred restores run. What is genuinely missing is
  crash *detection* — see `WorkspaceRunner.Verify`'s doc comment for why that
  needs a durable journal rather than a check.
- **"Add a fast/deep tiered mode."** It exists: the driver cancels the
  test-writer outright when a run has no survivors. Pass 2 is already
  conditional on Pass 1. `grep -n 'moot test-writer' internal/advpool/driver.go`
- **"`0 proven gaps` is reported as a pass."** `TestWriterFailed` and
  `PoolTestUnsound` are distinct verdict fields and both force `needs-review`
  unconditionally. Whether the CLI *renders* them legibly is a fair question;
  the scoring is not.
- **"CheckDecorrelation is blind to vendors — two models from one provider
  pass."** The FUNCTION compares names, but corral is not blind: same-vendor is
  detected and reported twice — at seat resolution (`certify_local.go`, "an
  independent MODEL but not an independent VENDOR") and on the verdict itself
  (`certify_adversarial.go`, "every graded seat is google"). It WARNS rather
  than refuses, deliberately, because refusing strands a single-vendor
  operator. Reported as a missing capability twice; it is a product decision.
  `grep -rn "independent VENDOR\|every graded seat is" --include=*.go .`
- **"Pair tests to sources by parsing imports."** Pairing already uses execution
  coverage (`evidence-paired` on the scan line), which proves a test exercises a
  file. An import proves only that it mentions one. Import parsing is a
  downgrade.
- **"Run-to-run kill rates swing wildly."** The measured spread on an unchanged
  diff is **0.85 → 0.90**, and it is documented in `CHANGELOG.md` and the
  `--push` help. Variance is real; do not invent a magnitude for it.
- **"`go test ./...` is red, so the repo is not green."** Check whether the
  offending file is tracked first — `git check-ignore -v <path>`. A gitignored
  local draft under `docs/launch/` or `docs/superpowers/` is not part of this
  repository. (The doc gates now filter ignored paths themselves; this note is
  for every *other* test that walks the tree.)

The general rule this list is an instance of: **this repository documents its
tradeoffs in the comment above the code that makes them.** When something looks
like an oversight, read the doc comment on the function before reporting it —
several of the misses above are explained ten lines from where the reviewer was
looking.

## Documentation rules

Docs are part of the product's argument, so they are held to the product's
standard.

- **Never state a number nobody ran.** An estimate is labelled as an estimate.
  A cost figure in these docs was once off by roughly ten times, in the direction
  that would have talked a reader out of trying the tool.
- **Never claim support that has not been executed** against a real repository.
  A tool arguing for execution over self-report cannot claim a capability on the
  strength of a passing unit test.
- Corrections stay visible where they illustrate the point, rather than being
  quietly edited away.

## Where things live

- `cmd/corral/` — the CLI; `certify_local*.go` is the headline audit path
- `internal/advpool/` — the adversarial pool: roles, prompts, the driver
- `internal/adequacy/` — scoring, the bwrap jail, the workspace runner
- `internal/sandbox/` — the isolation boundary and bind construction
- `internal/lang/` — language plugins
- `site/` — the Astro site (docs included, under `src/pages/docs`) (`npm run build` in `site/`).
  Astro 7.3.3+ starts `astro preview` as a *background* server when it sees an
  AI-agent variable (`CLAUDECODE` and friends), so under an agent Playwright's
  webServer "exits early" and `npm run test:e2e` fails before any test runs.
  Run it as `env -u CLAUDECODE -u CLAUDE_CODE_ENTRYPOINT npm run test:e2e`, and
  clear a leftover server with `npx astro preview stop`. CI does not set these.
- `docs/corral/` — the public knowledge corpus that ships to users
- `docs/reviews/` — dated project reviews and their finding-status index. For
  periodic reviews, start with the index, keep finding IDs stable, and append
  verified resolutions without rewriting the original observations.
- `scripts/` — the gates; read the header comment before changing one. Internal
  build tooling goes here and **never in `cmd/`**: `scripts/gen-cli-docs.sh`
  derives its binary list from `cmd/*/` and publishes a public CLI reference page
  for each, so a tool placed there ships a doc page for something no user runs.
- **`corral/ledger` — a BRANCH, not a directory.** The record is not in the
  worktree: it is 100+ signed, hash-linked, gzipped JSON entries under `scans/`
  on its own branch. Read it without disturbing your checkout:
  `git fetch origin corral/ledger && git archive origin/corral/ledger | tar -x -C <tmp>`.
  Every rule about what the record MEANS lives in `internal/ledger` —
  `Verify` (chain + signatures), `Adjudications`, `Retracted`, `LiveEntries`,
  `ParseEntry` — which builds for the browser too. `internal/auditpush` keeps
  the directory I/O (`ReadLedgerDir`, `VerifyLedgerDir`, the writers). Do not
  re-derive any of them; read the directory with `auditpush.ReadLedgerDir`.
  (This paragraph used to say `ReadLedgerDir` returns an unexported type and
  to walk `scans/*.json.gz` yourself. That was wrong — its element type is an
  alias of the exported `LedgerEntry` — and it told agents to rebuild the
  reader that `scripts/ledgersite` now shares with the CLI. The rules moved
  from `auditpush` to `ledger` on 2026-10-22; `auditpush` keeps one-line
  wrappers under the old names.)
- `scripts/ledgersite/` + `scripts/gen-ledger-site.sh` — writes the public record
  page into `site/public/ledger/` (gitignored; generated at site-deploy time)
  using `internal/recordview`, the one renderer `corral ui` serves too. Needs **only Go and git** — no key, no jail, no bwrap — so it
  runs in the container environments where corral itself cannot start.
- `private/` — **gitignored, never committed.** Machine-specific operator notes for
  whoever's box you're on (host setup, local GPU/model plans). This repo is public;
  nothing host-specific goes in a tracked path. If `private/local-gpu-plan.md` exists,
  read it before planning local-model work — the hardware it describes may be mid-change.
