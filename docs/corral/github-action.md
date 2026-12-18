# github-action

`action.yml` at the repo root wraps `corral certify --repo` as a GitHub composite
action, so a PR gets an adversarial test audit without anyone standing up a
jail: the runner is already an ephemeral, isolated VM with your toolchain on it,
so corral mutates your real checkout in place and runs your own test command
against it, then restores the tree.

## What it does

The action runs one command:

```
corral certify --repo "$GITHUB_WORKSPACE" --substrate workspace \
  --owner <github.repository_owner> --commit <github.sha> \
  --diff-base <base> -- <test-command>
```

- `--substrate workspace` (`internal/reposcan/cachekey.go`'s `SubstrateWorkspace`)
  tells corral to mutate the workspace checkout directly and grade each mutant with
  your own test command — no bubblewrap jail, no tree copy, no `go mod vendor`
  seed. **The runner is the isolation boundary, not corral.** Point this action
  only at a checkout you're fine seeing mutated mid-run — a throwaway CI
  checkout, never a working tree with uncommitted changes you care about.
  Mutations are applied and reverted in place; corral never commits and never
  pushes, but a crash mid-mutation on a machine you also use for other work is
  not a risk worth taking outside CI.
- `--diff-base <base>` scopes the audit to files the change touched, instead of
  the whole repo. **This is the default** — see below.
- `--owner` and `--commit` name the record. The report header is
  `Repo adequacy — <owner>/<repo> @ <commit>`, built from those two plus the
  basename of `--repo`; the action fills all three from what GitHub already
  knows (`github.repository_owner`, `github.sha`, and `$GITHUB_WORKSPACE`, whose
  basename is the repository name). A record that names nothing is not a record.

## Inputs never become script text

Every `${{ inputs.* }}` / `${{ github.* }}` value the action needs travels
through the step's `env:` block and is read back as an ordinary quoted shell
variable (`"$DIFF_BASE"`, `"$TEST_COMMAND"`, etc.) — never interpolated
directly into a `run:` script. This matters because GitHub expands `${{ }}`
into the script's literal text **before** bash ever sees the line; an input
interpolated that way is not data, it's code, and a value containing shell
metacharacters (`;`, backticks, `$( )`) executes. `env:` values don't have
that problem — GitHub still expands `${{ }}` there, but into an environment
variable's *value*, which the shell never re-parses as script.

The one deliberate exception is `test-command`: it's still meant to split
into argv the way a real shell parses a command line (`go test ./...`
becomes three separate arguments to `corral -- `, and `pytest -k "not
slow"` keeps `"not slow"` — quotes removed — as one argument, not two), so
the run step parses it with `xargs`, which does shell-style quote handling
*without being a shell*: it understands single and double quotes, but it
never evaluates `$( )`, backticks, `;`, `&&`, redirection, or globs. (`xargs
-d` is deliberately not used — that flag turns the quote handling off,
which is exactly the part being relied on.) An unmatched quote makes
`xargs` fail, and the step fails with it rather than silently parsing a
different command than the one written. A `test-command` containing an
embedded newline (the shape a YAML block scalar, `test-command: |`,
produces) is rejected up front for the same reason: quietly running only
its first line would grade a different, truncated command than the one in
the workflow file.

An **empty or whitespace-only** `test-command` is rejected the same way,
even though the input is declared `required: true` — GitHub does not
actually enforce that on composite-action inputs, and a reusable workflow
can still resolve `test-command` to `""`. Without a check, GNU `xargs`
runs its command once even on empty input unless told not to, producing a
one-element argv holding `""`, which corral would treat as an explicit,
empty test command and try to exec — every candidate fails its baseline
for an opaque reason, the exact undiagnosable shape this whole section
exists to prevent, arriving through a different door than the newline
case. `xargs -r` (no-run-if-empty) is also passed, as defense in depth.

This door has reopened four times now, each through a different INPUT
shape:

- A whitespace-only pre-parse check (above) catches the bare-empty and
  whitespace-only cases with a clear message, but not a literal
  empty-quoted value: `test-command: '""'` or `"''"` is not whitespace, so
  it survives that check, and is then reduced to a single zero-length word
  by `xargs`'s own quote removal — the exact mechanism that makes
  `pytest -k "not slow"` work. Reachable via a generated or reusable
  workflow that defensively quotes an interpolated value
  (`test-command: '"${{ inputs.cmd }}"'`) whose inner value resolves
  empty.
- A guard written as "reject an argv with zero elements, or exactly one
  element that's empty" is *still* a shape special-case, and
  `test-command: '"" ""'`, `"'' ''"`, and `'"" pytest'` all walk straight
  through it — two-or-more elements, first one empty. `certify_repo.go`
  honours any non-empty argv as an explicit test command and execs
  `argv[0]` — empty — for every candidate.

Guarding a shape of the input loses this game structurally: there is no
way to enumerate every shape that can become an unusable command, and each
attempt so far was walked around by the next one. The actual invariant is
about what corral *needs*, not what the input looked like: **there must be
at least one argv element, and the first one — the program name corral is
about to exec — must not be empty.** Nothing else about the argv's shape
matters; an empty argument anywhere *other than* the first position is
completely legitimate (`pytest ""`, `pytest -k ""` — see below). Stated
that way, over the value corral actually receives, the check holds
regardless of which input shape produced the argv, including shapes
nobody has constructed yet:

```bash
if [ "${#TEST_ARGV[@]}" -eq 0 ] || [ -z "${TEST_ARGV[0]}" ]; then
  echo "::error::test-command has no command to run (the program name is empty or missing)." >&2
  exit 1
fi
```

The pre-parse checks above are kept for their clearer error messages on
the common cases, not because they are what makes this safe — the
`argv[0]` check is.

The split itself is NUL-delimited (`xargs ... printf '%s\0'` into
`mapfile -d ''`), not newline-delimited, so a **trailing empty argument**
survives: `pytest ""` becomes two words, and `pytest -k ""` keeps the
empty value rather than silently dropping it. A newline-delimited version
(piping through `$( )` command substitution) would strip exactly that
trailing empty field, since `$( )` always strips trailing newlines — the
same ambiguity a plain `echo` has for a value that legitimately ends in
blank lines. Non-trailing empty arguments (`pytest -k "" -x`) round-trip
correctly either way, which is what makes the trailing case easy to miss.

`cmd/corral/action_test.go` covers all of this:
`TestActionTestCommandWordSplitNotEvaluated` proves a `test-command`
containing `;`, backticks, and `$( )` arrives as literal argv words instead
of running; `TestActionTestCommandStillSplitsAnOrdinaryCommand` and
`TestActionTestCommandPreservesQuotedWords` pin the two splitting shapes
above; `TestActionTestCommandUnmatchedQuoteFailsClosed`,
`TestActionTestCommandRejectsEmbeddedNewline`, and
`TestActionTestCommandEmptyFailsClosed` (bare-empty, whitespace-only, both
literal-quoted-empty shapes, and multi-element argvs whose first element
is empty — `'"" ""'`, `"'' ''"`, `'"" pytest'`) cover the failure modes;
`TestActionTestCommandPreservesEmptyArguments` pins the trailing/leading/
middle empty-argument cases, which must keep working precisely because
only `argv[0]` is checked.

What this does **not** give you is full shell fidelity: pipes (`|`), `&&`
/ `||` chaining, output redirection, and glob expansion in `test-command`
are not supported — `xargs`'s quote parsing covers quoting only. Write
`test-command` as a plain invocation (`go test ./...`, `pytest -k "not
slow"`), not a shell one-liner that chains multiple commands.

## Usage

```yaml
- uses: actions/checkout@v4
  with:
    fetch-depth: 0
- uses: pdbethke/corralai@v1.0.0-rc.39
  with:
    test-command: "go test ./..."
    anthropic-key: ${{ secrets.ANTHROPIC_API_KEY }}
    # corral has no default models: name every seat you want filled.
    # These are an example — use whichever provider you supplied a key for.
    derive-model: anthropic/claude-sonnet-5
    writer-model: anthropic/claude-sonnet-5
    mutant-model: anthropic/claude-sonnet-5
    critic-model: anthropic/claude-haiku-4-5
    top: "3"                 # audit at most three changed files, highest-ranked first
    max-tokens: "3000000"    # a hard cap on the audit's spend, every audit seat
```

**A Python or JavaScript project needs its dependencies on the runner first.**
The action runs your suite on the runner itself, so install what your tests
need before the corral step:

```yaml
- uses: actions/checkout@v4
  with:
    fetch-depth: 0
- uses: actions/setup-python@v5
  with:
    python-version: "3.12"
- run: pip install -e ".[dev]" pytest pytest-cov   # pytest-cov lets corral pick tests per file
- uses: pdbethke/corralai@v1.0.0-rc.39
  with:
    test-command: "python -m pytest -q"
    gemini-key: ${{ secrets.GEMINI_API_KEY }}
    derive-model: google/gemini-3.8-flash
    writer-model: google/gemini-3.8-flash
    mutant-model: google/gemini-3.8-flash
    critic-model: google/gemini-3.7-flash
    top: "3"
    max-tokens: "3000000"
```

For JavaScript, use `actions/setup-node`, run `npm ci`, and set
`test-command: "npm test"`. corral reads which runner that runs from
`package.json`'s `scripts.test`, and when the script is one jest, mocha,
vitest or `node --test` command it gets that runner's test list, one-test runs
and salvage (jest and mocha also get a fail-fast flag; see
[language support](language-support.md)); a compound script
(`jest && eslint .`) is graded by exit code alone. **On a public repository,
a pull request from a fork gets no secrets**, so the audit fails for lack of a
key (exit 2) unless the job is guarded; see
[who pays](#who-pays-and-how-not-to-pay-for-a-strangers-pull-request) below.

**There is no `v1` tag, but there are pinnable release tags.** `v0.1.0` and
`v0.2.0` predate the action and carry no `action.yml`; **`v0.3.0` and later do**
(`v1.0.0-rc.39` is current). Prefer `pdbethke/corralai@v1.0.0-rc.39` over `@main` — pinning
a tag means a push to `main` cannot change what runs in your CI. Pin the commit
SHA you reviewed (`pdbethke/corralai@<sha>`) if you want an immutable reference
that a re-tag also cannot move. `@main` still works and tracks the newest
action.

That's the whole workflow — you don't install `corral` yourself. The one
requirement is a `go` binary on the runner's `PATH`; GitHub-hosted runners
ship one, and this action installs `corral` with it (see below). A
self-hosted runner with no Go toolchain at all will fail fast on a clear
error rather than a bare "command not found".

## Installing `corral`

The action installs `corral` itself — there is nothing to add before it. Its
first step runs `go install github.com/pdbethke/corralai/cmd/corral@<ref>`
into a private `GOBIN` under `$RUNNER_TEMP`, then prepends that directory to
`$GITHUB_PATH` so the second step finds `corral` on `PATH`. This deliberately
does **not** use `actions/setup-go`: that action replaces the toolchain on the
runner, and for a Go project this action is auditing that would silently
change the toolchain the project's own test suite runs under — corrupting the
very thing corral is measuring. Instead it uses whatever `go` binary the
runner already has. If `go` is not on `PATH` at all, the step fails fast with
a message telling you to add `actions/setup-go` yourself, rather than dying
deep inside on a bare "command not found".

`<ref>` defaults to `${{ github.action_ref }}` — the ref the action itself was
resolved at — so the installed binary always matches the action version you
pinned in `uses:`. Override it with the `corral-version` input if you need a
different `corral` release than the action's own ref (rare). If
`github.action_ref` is empty — this happens for a local `uses: ./` reference
(not exercised by this repo's own CI today; nothing in `.github/workflows/`
currently references this action that way) — the install step falls back to
`corral@main` and logs a warning saying so.

`go install <path>@<version>` has been module-independent since Go 1.16: it
builds the requested module in its own module cache, not against your
project's `go.mod`. The audited checkout's `go.mod` and `go.sum` are
untouched — verified by diffing them byte-for-byte before and after a real
`go install` of this repo's `cmd/corral` in this project's own tree.

## `fetch-depth: 0` is required

`--diff-base` computes the changed-file set with a **three-dot** git range
(`<base>...HEAD`, i.e. against the merge base), because that's what "what this
PR changed" means — a two-dot compare would also catch files that changed on
the base branch after the fork point. GitHub's default checkout is
**depth 1**, which has no merge base to find. On a shallow checkout the diff
computation fails closed (exit 1, not a silent full-repo scan) — so the
single most common way this action breaks on a first run is a missing
`fetch-depth: 0` on the checkout step above it. Set it.

When `diff-base` is left empty on a `pull_request` event, the action fetches the
base branch itself before computing the diff:

```
git fetch --no-tags origin "+refs/heads/$GITHUB_BASE_REF:refs/remotes/origin/$GITHUB_BASE_REF"
```

Both halves of that are load-bearing. The **explicit refspec** is what actually
creates `refs/remotes/origin/<base>`; a bare `git fetch origin main` updates only
`FETCH_HEAD`, and `actions/checkout` configures a single-ref refspec that does not
cover the base branch — so `origin/main` would simply not exist and the run would
die on `unknown revision`. And there is deliberately **no `--depth`**: a shallow
fetch writes `.git/shallow` and truncates the base's ancestry, which destroys the
very merge base `fetch-depth: 0` was set to provide (`no merge base`, exit 1).

## Audited files are graded one at a time

On this substrate the scan runs **one worker**, whatever `--swarm` says, and the
run's readout says so. There is exactly one checkout, and every job mutates it in
place: two jobs at once would mean one job's suite running while the other job
has a mutant — or corral's deliberately non-compiling canary — written into a
file, which silently records surviving mutants as killed and can fail a healthy
baseline. Files therefore stay serialized.

The mutants **within** one file are a different question. corral scores them in
private copies of the checkout — one "tree" per mutant in flight, sized at a
quarter of the run's budget (`--swarm`, or the host's cores when it is unset).
Each file's pool is probed first by running that file's own baseline command in
the copies at once; a suite that fails under concurrency is downgraded to a
single tree and the `concurrency:` line on that file's report says why. On a
GitHub-hosted runner (GitHub lists 4 vCPUs for `ubuntu-latest` on a public
repository and 2 on a private one) that budget works out to one tree, so
**nothing about a CI run changes** — expect the same wall clock. Combined with `--diff-base`
scoping (the default on a pull request), it is a cost measured against the handful of files a PR
touched.

## Why scoped by default, and why whole-repo is opt-in

Auditing one file runs a full adversarial herd against it — generate mutants,
run the project's real suite against each one, repeatedly — between 5 and 40 suite
runs per audited file (one per mutant, the count sized to the file's complexity),
against CI's one. That's a normal cost for the three
files a PR actually touched; it is not for every file in the repo. On a pull
request, leave `diff-base` empty and the action audits only what changed
against the PR's base branch.

**On any other event an empty `diff-base` audits the whole repository.** A
`push`, `schedule`, `workflow_dispatch` or `merge_group` run has no base branch
to compare with, so nothing narrows it. That is expensive: corral's default of
the 25 highest-ranked files is the only bound, and a `goals` file lifts it. Give
`diff-base` a ref on those events, or set `top` to what you mean to pay for.

A file the diff didn't touch is still counted in the report's denominator, as
`not-selected` — a scoped run reports a genuinely low coverage fraction of the
repo, on purpose. It's telling you what it covered, not claiming the whole
repo passed.

A diff that changes nothing corral audits (a docs-only PR) is a legitimate
pass: the action prints `NOTHING IN SCOPE:` and exits 0. A diff that changed
source files corral could not pair with a test, or deleted the test that paired
one, is **not** a pass: the
report prints `NOT AUDITED: … NOT a clean bill of health` and the run exits 1,
because a gate that goes green on exactly the change it could not inspect has
failed open. Pair them with the `tests` input.

## Coverage pre-flight (`--preflight`) — CLI only, not yet an Action input

`corral certify --repo` has a separate `--preflight` flag this action does
not expose (there is no `preflight` `with:` input yet — pass it by invoking
`corral` yourself instead of through the composite action, if you want it in
CI today). It answers a different question than the audit above: not "how
adequate are this repo's tests" but "which files does the suite ever touch
at all" — useful on its own, especially for a repo where the audit's own
test-pairing finds almost nothing (a common state for a JS/TS project — the
coverage pre-flight described below is what answers it).

It runs the project's test suite **one extra time**, instrumented for
coverage, and reports three buckets, printed only when the flag is given:

- **executed** — files the instrumentation recorded at least one executed
  statement in. Not a finding; the point of the flag. **On Go this is
  broader than "a test ran against it"** — see the limitation below.
- **measured and never executed** — files the instrumentation watched and
  recorded zero executions for. This is the actual finding, and the only
  bucket printed **by name**.
- **not measured at all** — files outside the instrumented run's own scope,
  or with nothing measurable in them (e.g. a genuinely empty `__init__.py`
  the run legitimately never records either way). Printed **only as a
  count**. A file lands here for reasons that have nothing to do with
  whether it's tested — coverage.py's own `[tool.coverage.run] source =`
  scoping is one; a zero-statement file is another — so naming one would be
  an accusation about a file the run never actually looked at.

**Coverage-grade evidence, not proof.** A `measured and never executed`
verdict means the instrument saw nothing; it cannot see everything —
subprocess calls, dynamic imports, and native extensions are common blind
spots for both `coverage.py` and Go's own instrumentation. Treat a finding
here as "worth a look", not as a certified defect the way a killed mutant is.

**A known limitation on Go: "executed" can mean "imported", not "tested".**
`-coverpkg=./...` (required — see the false-accusation section below) makes
every test binary that *imports* a package instrument it, and Go runs a
package's `init()` functions and package-level variable initializers at
**import time**, before any test executes. A file whose only reachable
statements live in an `init()` or a var initializer therefore shows up
**executed** the moment anything imports it — even if the actual test run
executes zero tests. Measured directly: on gin, `go test -run
zzzNoSuchTest ./...` (a test selector that matches nothing, so zero tests
run) still reports 1 file executed without `-coverpkg` and 3 with it — pure
import-time execution, no test involved. On a larger repo the effect is
larger: `-run zzzNoSuchTest` against grpc-go clears 71 files without
`-coverpkg` and 135 with it. This means a **cleared** file (absent from the
"measured and never executed" list) is a weaker claim on Go than it looks —
it can mean "a test exercises this file's logic" or it can mean "something,
somewhere, imports this package", and the pre-flight cannot currently tell
you which. Distinguishing import-time execution from test-time execution
properly needs different instrumentation (e.g. running with `-run
^$` first to get an import-only baseline, then subtracting it) and is
**not implemented on this branch** — noted here rather than fixed, so this
doc does not overclaim what a Go "executed" verdict is worth.

**Python's version of this is broader, not narrower.** In Python every
module-scope `def` and `class` is itself a counted statement, so **merely
importing a module clears it** — no `init()` equivalent required. Measured:
a module containing one class (two methods) and two module-level functions,
none of which any test calls, imported only transitively via its package
`__init__.py`, reports **6 of its 12 statements covered** and lands in the
**executed** bucket. Go's case needs the file's reachable statements to be
specifically an `init()` or a var initializer; Python's fires on any
imported module unconditionally. So on both languages a *cleared* file is a
weaker claim than it looks, and on Python it is weaker still. The
`--min-kill-rate` gate is unaffected — it grades measured kill rates, not
this bucket.

**A file exercised only by benchmarks reads as a finding.** `go test` does
not run benchmarks, so a Go file reachable solely from a `Benchmark…`
function is genuinely never executed by the suite and is reported as such.
Literally accurate, occasionally surprising: `rs/zerolog`'s
`diode/internal/diodes/poller.go` is reached only from a benchmark and is
correctly named.

**A repo where test-pairing finds nothing still gets a pre-flight.** The
language set is derived from every enumerated *source* file, not from the
paired-test candidate set — otherwise the pre-flight would inherit the exact
limitation it exists to route around. Verified on
`python-jsonschema/jsonschema`, which yields **0** audit candidates and 31
Python files excluded as `no-paired-test`: the pre-flight runs.

**Six of the seven languages.** Rust has no coverage pre-flight yet
(`cargo llvm-cov` is not wired; see [language support](language-support.md)).
The pre-flight is implemented for Go
(`go test -coverpkg=./... -coverprofile=…`), Python (`pytest`/`coverage run` +
`coverage json`), Ruby (the stdlib `Coverage` module via `RUBYOPT`),
JavaScript/TypeScript (`NODE_V8_COVERAGE`, built into Node) and PHP (pcov or
Xdebug, injected with `PHP_INI_SCAN_DIR`). None of them asks the audited project
to install anything — no SimpleCov, no c8 or nyc, no phpunit.xml edit, no change
to the tree under audit — because an auditor that requires a dependency before
it will look at your repo is not much of an auditor.

Ruby, Node and PHP are also more precise than Go and Python on one axis. Go and
Python count statements, so *importing* a module can clear it; the other three
count METHODS and NAMED FUNCTIONS, so a module that is required and never called
comes back as `measured and never executed` rather than as covered. Measured on
the committed fixtures: that file reports `lines_hit 2/3` and
`methods_called 0/1`, and pcov additionally reports a hit for PHP's implicit
include marker one line past the end of the file.

**PHP carries one condition, and it is disclosed rather than worked around:** it
is the only one of the six that needs a runtime *extension*, so a machine
without pcov or Xdebug cannot be instrumented at all. The run then fails and the
pre-flight says so, naming zero files.

The same fail-closed report is what you get when the coverage
tool itself isn't installed on the runner (`coverage`/`pytest-cov` missing
from the Python environment, for example) — `--preflight` never treats "the
tool didn't run" as "nothing is covered".

**A repo whose candidates span more than one language is not an automatic
refusal.** One instrumented run genuinely cannot cover two languages, so
with no explicit `-- <test-command>` (nothing to disambiguate with), or when
the command given could plausibly belong to more than one of the candidate
languages, the scan still declines the same way it always has. But
`andrewyng/aisuite` — the repo this feature was built to help, and one this
project got wrong in an earlier draft of this doc — has Python **and**
TypeScript candidates, and `-- pytest -q` is not actually ambiguous just
because the repo has files in a language nothing here can instrument:
TypeScript's reporter DECLINES a pytest command — each language's CoverageCmd
accepts only its own runners, in command position — so Python is the *only*
candidate that claims this command, not merely the likeliest one. (TypeScript
did once have no reporter at all; that was the original reason, and it stopped
being true when every language then supported got one.)
Given that command, this repo now runs the pre-flight; its TypeScript files
simply never enter `CoverageMap.Executed` and land in "never measured" —
the same tri-state contract every other out-of-language file already gets,
never a name, never an accusation. Go's `CoverageCmd` claims only `go test
…` and `gotestsum … -- …` — the shapes that pass its coverage flags to `go
test` — so a repo with Go and Python files given `-- pytest -q` runs the
Python pre-flight the same way. Languages that would run the identical
instrumented command are one run, not a choice: JavaScript and TypeScript
share theirs, so a repo with both runs the pre-flight. A command claimed by
more than one language that would instrument it differently still declines
as genuinely ambiguous — this is a narrowing of the refusal, not its
removal.

**Cost: one suite run, but "one run" is not "instant".** The design's claim
is O(1) in the number of source *files* — one instrumented invocation
classifies every file in the repo, instead of the 5 to 40 suite runs per
file the adversarial audit costs (one per mutant). That held on every repo in the foreign-repo
sweep this flag was proven against: exactly one suite invocation regardless
of file count. But the flag's wall clock is still bounded below by however
long the project's *own* test suite takes to run once — a repo with a large,
network-heavy suite pays that cost every time, independent of how many
source files it has (`psf/requests`: 174 files walked, coverage pre-flight
wall clock ≈80s, dominated by tests that make real network calls; `pallets/
flask`: 321 files walked, ≈3s, because its suite itself runs in under a
second). And on Go, closing a real false-positive found during that same
sweep (below) required adding `-coverpkg=./...`, which makes the *profile
size* — not the wall clock — scale with how many tested packages import a
given file, not just with repo size; it is bounded the same way the rest of
the pre-flight's output is (a hard cap, reported as `could not run:
…truncated…` rather than a silently partial result, never a partial finding
list).

**A false accusation this flag caught in itself, on this sweep.** Proving
this flag against `gin-gonic/gin` surfaced a real bug, not a documentation
gap: without `-coverpkg=./...`, `go test -coverprofile=… ./...` only
instruments each package's *own* tests, so a package with no `_test.go`
files of its own always reports synthetic all-zero coverage — even when its
exported code runs constantly via a shared interface from another package's
tests. `codec/json/json.go` was reported `measured and NEVER executed` under
the old command; the root package's own `errors_test.go` calls
`json.API.Marshal`, which dispatches straight into that file, every run.
Fixed by adding `-coverpkg=./...` (`internal/lang/go.go`); re-verified on
the same repo, same commit, same suite — the finding disappears, because it
was never real. This is the standard this feature is held to: a false
`measured and never executed` verdict is worse than no pre-flight at all,
and the fix belongs in the code, not a caveat in these docs.

## Inputs

| Input | Required | Default | Meaning |
|---|---|---|---|
| `test-command` | yes | — | The command that runs your tests, as a single-line invocation (e.g. `go test ./...`, `pytest -k "not slow"`). Quoting is honoured; pipes, `&&`/`\|\|`, redirection and globs are not — see "Inputs never become script text" above. |
| `diff-base` | no | `""` (the PR's base ref on a pull request; the whole repository on any other event) | Audit only files changed against this ref. Left empty on a `pull_request` event, the action falls back to `origin/$GITHUB_BASE_REF` (the PR's own base). On any other event (e.g. a push to `main`), there is no base ref to fall back to, so an empty `diff-base` means a whole-repo audit. |
| `goals` | no | `""` | Optional JSON file of per-file goals. Omitted means goals are derived per file by a model. |
| `tests` | no | `""` | Optional JSON file mapping repo-relative **source** paths to their test files, consulted before filename convention. Needed whenever your project names tests after behaviour rather than after source files — common in JS/TS, where convention can pair *nothing* and the gate would then have no file to audit. A mapping to a file that does not exist is refused, not silently ignored. |
| `timeout` | no | `""` (corral's own default, 30m) | Per-file budget, a Go duration. The default is sized for a PR author who did not choose to start an hours-long job, not for a whole audit: every mutant re-runs your suite, so one large file on a hosted runner is hours. Raise it (and the job's `timeout-minutes`) when you want the complete audit rather than a bounded sample. |
| `max-tokens` | no | `""` (no cap) | Cap on model tokens for the audit — input + output, every audit seat, every file. The review step is not capped: `corral review` has no token cap. Checked before each call and charged after it; past the cap no further model call is made, and the cost line says so. The money bound, beside `top` (files) and `timeout` (clock). |
| `ledger` | no | `""` | A directory inside the checkout that is the repository's **hash-linked ledger** — see "The ledger branch" below. This run's record is written as one JSON entry in `<ledger>/scans/` (naming the previous entry's hash, signed with a certify key when one is configured, else keylessly on a public repository whose job grants `id-token: write`, else unsigned — see "Signing the ledger without a key" below) and its graded mutants to `<ledger>/mutants/<commit>.json`; earlier entries are handed to the generator as a **prior** (same-bytes files only; the report says which). Commit the directory back to the `corral/ledger` branch after the step. |
| `top` | no | `""` (no bound on a pull request; 25 on a whole-repository run) | Audit at most this many of the highest-ranked candidate files. On a pull request the diff is the bound, and corral's default of 25 does not apply to it: left empty, every changed file that pairs with a test is audited. Set it to cap a PR; the changed files it cuts are listed as not audited. An audit costs roughly (mutants × your suite's **whole** runtime) **per file**, and the file count comes from the PR's diff — a number the author picks, not you. See "What one run costs" below before raising it. |
| `path` | no | `""` (the whole repository) | Audit only the files under this directory, keeping the checkout whole: one package of a monorepo, such as a crate of a Cargo workspace. Tests are still found anywhere in the repository, the build still sees the root's files, and the ledger entry records the scope. |
| `min-kill-rate` | no | `""` (unset) | Fail the run (exit 1) if **any individual audited file's** kill rate is below this value. Range 0.0-1.0 inclusive; a *minimum*, so a file exactly at the value passes. Opt-in — leave empty to keep the pre-`min-kill-rate` behaviour, where a weak-but-gradable suite still exits 0. See "Failing on a weak kill rate" below. |
| `max-proven-missed` | no | `""` (unset) | Fail the run if any audited file has *more* than this many PROVEN-MISSED gaps — survivors the herd itself then killed with a test it wrote and ran. Prefer this to `min-kill-rate` as the merge gate: a kill rate is a proportion of freshly generated mutants and moves between runs on unchanged code, while a proven gap is a specific planted fault the suite misses, with a test shown by execution to catch it. `0` means any demonstrated gap fails the build. Fails **closed** when the herd had survivors but authored no test that graded — a `0` there means nothing was proven, not that the suite is clean. |
| `record-every-file` | no | `"false"` | Record one ledger row for every file the scan walked. By default the entry counts files in skipped or gitignored directories (one row per directory) and test files (one row per language) instead of listing each, which keeps an entry small; the totals are the same either way. A counted directory row's path is a directory, not a file (loose gitignored files whose directory is not ignored are counted under `<parent>/*`), the count is in `corral_audits.files` (NULL means one file) so a query counting files uses `SUM(COALESCE(files, 1))`, and an older corral reading a new entry shows a counted row as one file. Set `"true"` for the full listing. Ignored when there is neither a `ledger` directory nor a `push` target, since nothing is recorded then. |
| `push` | no | `""` | Append this run's per-file audit verdicts (the review step does not push) to a DuckDB *you* own — a path, or `md:<db>` for MotherDuck. Append-only; every row carries the run URL, and — only when `attest` is also set — the sha256 of the signed statement it came from. See `docs/corral/actions-as-swarm.md` for a full per-PR workflow and `docs/design/cost-model.md` for what a pushed row's timing and cost columns mean. |
| `push-source` | no | `"false"` | With `push`, also send the SOURCE BYTES corral holds — the pool's authored test and the full verdict JSON — to the warehouse. Default `false`: those bytes quote your audited code, so with it off the pushed rows carry only numbers, hashes, reasons, and model names, and no source leaves the runner. Mutant code is **never** carried by either setting — corral keeps no mutant source at rest. The scan row records which setting was used. |
| `motherduck-token` | no | `""` | MotherDuck token, exported as `motherduck_token`, for a `md:<db>` `push` target. Pass as a secret, never inline. Not needed for a local DuckDB path. |
| `attest` | no | `""` (off) | Write the scan's verdict as an in-toto Statement and publish it as a GitHub artifact attestation (`gh attestation verify`) — a receipt a reviewer can check without trusting the run that produced it. Set to `"true"` to enable. Requires `permissions: { id-token: write, attestations: write, contents: read }` on the calling job; works on public repositories at no cost; signing is keyless through the workflow's own OIDC identity. `action.yml`'s remaining steps (gated on `attest`) upload the statement as a `corral-audit-statement` artifact and print how to `gh attestation verify` it. |
| `anthropic-key` | no | `""` | Anthropic API key, supplied to the run as `ANTHROPIC_API_KEY`. |
| `gemini-key` | no | `""` | Gemini API key, supplied as `GEMINI_API_KEY`. |
| `openai-key` | no | `""` | OpenAI (or OpenAI-compatible) key, supplied as `OPENAI_API_KEY`. |
| `claude-code-oauth-token` | no | `""` | Login for a `claude-code` agent seat, supplied as `CLAUDE_CODE_OAUTH_TOKEN` (create one with `claude setup-token`). The `claude` CLI must be installed on the runner. Not yet run on a runner. |
| `codex-api-key` | no | `""` | API key for a `codex` agent seat, supplied as `CODEX_API_KEY`. The `codex` CLI must be installed on the runner. An API key bills per token, unlike a subscription login. Not yet run on a runner: the variable name comes from the codex binary's own error text, not its `--help`. |
| `model-key` | no | `""` | Generic escape hatch for a credential the three named inputs do not cover (e.g. `OPENROUTER_API_KEY`, or a gateway reading its own variable). Prefer the named inputs. |
| `model-key-env` | no | `""` | Which environment variable `model-key` becomes. Must be a plain environment variable name. **Required when `model-key` is set** — it no longer defaults to `ANTHROPIC_API_KEY`, because corral has no default models and guessing a vendor here puts the key in the wrong variable. Naming a variable a named input already fills, with a *different* value, is refused. |
| `derive-model` | **yes**, unless `goals` is set | `""` | Model that derives a goal per file. `goals` skips derivation entirely and needs no model or key. **corral has no default models** — see "Naming the herd" below. |
| `writer-model` | **yes** | `""` | Model for the test-writer role — the half that authors a test to prove a survivor is a real gap. |
| `mutant-model` | **yes** | `""` | Model for the mutant-generator role. |
| `critic-model` | no | `""` | Model for the test-critic role, which must **differ** from the writer's. `off` disables it entirely — it is advisory and never gates the verdict, so a single-vendor run with only one usable model can drop it. No default. |
| `shadow-model` | no | `""` (OFF) | Challenger model that attacks every region a second time. Recorded for comparison, never gates the verdict. Off unless named. The CLI also takes `--shadow-pool`, a comma-separated pool drawn from per run; the action does not expose it as an input. |
| `reviewer-model` | no | `""` (off) | Also run `corral review` on the change with this model in the reviewer seat — see "The review, on a pull request" below. An API model name, or an agent seat (see "Seats on a runner" below). |
| `verifier-model` | no | `""` (off) | With `reviewer-model`, a third model (never the reviewer's) that tries to refute every finding by the same rules. |
| `review-scope` | no | `""` (the change itself) | What the reviewer is handed. Empty: the top-level directory of every file changed against `diff-base`, one review per directory. |
| `review-max-scopes` | no | `"5"` | How many changed directories to review before refusing and asking for an explicit `review-scope`. |
| `review-fail-on` | no | `"reproduced"` | `reproduced`: the step fails (exit 3, after the entry is written) when a REPRODUCED finding stands. `never`: recorded and reported, never fails the step. |
| `corral-version` | no | `""` (falls back to the action's own ref, `github.action_ref`) | Which `corral` to `go install`, as a version suffix (a tag, branch, or commit). Leave it empty unless you deliberately want a different `corral` release than the action you pinned in `uses:`. |

**The provider keys are additive, not alternatives.** Set as many as your role
routing needs; pass every one as a secret and never inline. The step never
echoes a key value, and an unset key is never exported as an empty variable
(which would blank a credential the runner already had).

## The ledger branch — what a runner remembers

A runner forgets everything when the job ends, so on its own an Action run
cannot know what an earlier run tried. GitHub has no database to offer; what
it has is a branch. The recipe: keep an **orphan branch `corral/ledger`** that
holds nothing but corral's own record, check it out into a directory before
the audit, hand that directory to the `ledger` input, and commit it back
after. Zero signup: the repository's own permissions are the auth, branch
protection keeps a fork's pull request from writing to it, and the git
author of each commit is the principal. The files are the repository's own
code and numbers; nothing leaves that was not already there.

**What the branch holds is a hash-linked ledger, signed when keyed, in plain text.**
Every scan is one JSON file under `scans/` — the same five grains a
warehouse push writes (scan, files, mutants with span/shape/outcome, model
calls, events) — that names the previous entry's hash and, when the run has
a certify key, carries an Ed25519 signature over its own. Editing an entry
breaks its hash until someone re-hashes and re-links the chain, which needs
no key for unsigned entries and only the signing key for signed ones (the
ledger's root key, or a signer the root registered in the chain — `corral
ledger signer list`);
removing or reordering an interior entry breaks the next entry's link;
`corral verify --ledger <dir>` walks the whole chain and names the entry
that fails. It reports an unsigned entry among signed ones as a note, not
a failure, and dropping the newest entries (tail truncation) leaves a valid
chain; only an external anchor, a Rekor receipt or a published chain head,
detects a re-signed chain or a missing tail. It is the part of a blockchain
that was always a good idea — an append-only log where each entry names its
predecessor —
with one writer per branch and, when a stranger must trust it, Sigstore's
public log as the witness instead of consensus. And it is just text: `cat`
it, diff it in a pull request, `jq` it, or read the whole branch with
DuckDB — corral is needed to *write* an entry, never to read one. Entries
are gzipped (a scan with its events grain is ~550 KB of text and ~21 KB on
disk, measured on a psf/requests run) and DuckDB reads `.json.gz` natively.
"Which shapes does the generator plant, and which does this suite let
through", straight over the branch:

```sql
SELECT e.scan_uid[1:8] AS entry, m.Shape, count(*) AS planted,
       sum(m.Outcome = 'survived') AS survived, sum(m.Proven) AS proven
FROM read_json_auto('scans/*.json.gz') AS e, unnest(e.bundle.Mutants) AS t(m)
GROUP BY ALL ORDER BY entry, planted DESC;
```

**Without a checkout.** A public branch can be read where it is, over
HTTPS: GitHub's tree API lists the entries and DuckDB's `httpfs` extension
reads them. Every audited file on corral's own branch, most proven missing
tests first:

```sql
INSTALL httpfs; LOAD httpfs;
SET VARIABLE files = (
  SELECT list('https://raw.githubusercontent.com/pdbethke/corralai/corral/ledger/' || t.path)
  FROM (SELECT unnest(tree) AS t FROM read_json(
    'https://api.github.com/repos/pdbethke/corralai/git/trees/corral/ledger?recursive=1'))
  WHERE t.path LIKE 'scans/%.json.gz');
SELECT f->>'Repo' AS repo, f->>'Path' AS path,
       round((f->>'KillRate')::DOUBLE, 2) AS kill_rate,
       (f->>'ProvenMissed')::INT AS proven_missing_tests
FROM (SELECT unnest(json_extract(json, '$.bundle.Files[*]')) AS f
      FROM read_json_objects(getvariable('files'), maximum_object_size = 67108864))
WHERE f->>'Disposition' = 'audited'
ORDER BY proven_missing_tests DESC;
```

Put another branch's owner and repository in both URLs to read it, or pass
`read_json` a list of tree URLs to read several at once. This reads the
entries as written: it checks no hash, link or signature, and it does not
apply a later `retract` entry or adjudication, so a finding that has since
been refuted or retracted still appears. `corral verify --ledger <dir>` and
`corral scans` on a checkout are what apply those rules. GitHub allows 60
unauthenticated API requests an hour, one per listed branch. Measured
2026-11-24 on one machine, before those branches were checkpointed the
same day: reading the 18 entries of corral's and three campaign forks'
branches (about 810 KB) took a median of 200 ms with DuckDB 2.0.1 and 242 ms
with 1.4.1, over 15 interleaved runs each, the list fetched once beforehand.

**Publish the root key on the branch.** An ed25519-signed ledger publishes
its root public key as `LEDGER_PUBKEY` (the hex key, one line) at the
branch root, beside `scans/`. Nothing that writes or reads entries looks
outside `scans/` and `mutants/`, so the file disturbs neither. The results
page at corralai.dev/results/ verifies a ledger's entries against the key
that ledger publishes there; a ledger with no `LEDGER_PUBKEY` has its
signed entries shown as failed, naming the missing key, and an unsigned or
keyless ledger needs none. corral's own branch carries it (byte-identical
to the repository's `LEDGER_PUBKEY`). The key on the branch proves only
that the branch is internally consistent; trusting that the key is the
project's is a separate step (a key published elsewhere, or keyless
signing's repository identity).

The same entries a laptop run writes into its own
ledger directory; a local run and an Action run are one writer with two
places to put the file, and DuckDB (or MotherDuck) is the query surface
over both, not the store.

The recipe: check the branch out before the corral step, run the audit
with `ledger:` pointing at it, attest the new entry, and commit the branch
back, re-linking the entry if another run pushed first.

```yaml
      # The job needs: permissions: { contents: write, id-token: write, attestations: write }
      # — write to push the ledger branch, the other two for the attestation.
      - uses: actions/checkout@v4
        with: { fetch-depth: 0 }
      - name: Check out the ledger branch (create it on first use)
        run: |
          if git ls-remote --exit-code --heads origin corral/ledger >/dev/null 2>&1; then
            git fetch --no-tags origin corral/ledger
            git worktree add .corral-ledger origin/corral/ledger
          else
            git worktree add --detach .corral-ledger
            (cd .corral-ledger && git checkout --orphan corral/ledger && git rm -rfq . && echo "corral's record — see docs/corral/github-action.md" > README.md)
          fi
      - uses: pdbethke/corralai@v1.0.0-rc.39
        with:
          test-command: pytest -q
          ledger: .corral-ledger
          derive-model: google/gemini-3.6-flash
          mutant-model: google/gemini-3.6-flash
          writer-model: google/gemini-3.6-flash
          critic-model: anthropic/claude-haiku-4-5
          gemini-key: ${{ secrets.GEMINI_API_KEY }}
          anthropic-key: ${{ secrets.ANTHROPIC_API_KEY }}
      - name: Attest this run's ledger entry (keyless, via the workflow's identity)
        if: always() && github.event_name != 'pull_request'
        # attest-build-provenance, not actions/attest: an entry has no
        # predicate of its own, and actions/attest refuses a subject without
        # one ("predicate-type must be provided"). Entries are gzipped.
        uses: actions/attest-build-provenance@v2
        with:
          subject-path: .corral-ledger/scans/*.json.gz
      - name: Commit the ledger back
        if: always() && github.event_name != 'pull_request'
        run: |
          cd .corral-ledger
          git add -A
          git -c user.name=corral -c user.email=corral@users.noreply.github.com commit -qm "corral: ${{ github.sha }}" || exit 0
          # A chain is one writer at a time. If another run pushed first,
          # our entry names a head that is no longer the head — and a git
          # rebase moves the commit, not the link. So the retry re-LINKS:
          # keep our entry and our mutants file, fetch the branch,
          # `corral ledger append` the entry (re-hash, re-sign, place at the
          # new head), put the mutants file back, commit, push again.
          # `git show HEAD` lists our files even when our commit is the
          # branch's first, where HEAD~1 does not exist.
          keep="$RUNNER_TEMP/corral-keep"
          for i in 1 2 3; do
            git push origin HEAD:corral/ledger && exit 0
            rm -rf "$keep" && mkdir -p "$keep/mutants"
            cp "$(git show --name-only --format= HEAD -- scans/ | head -1)" "$keep/entry.json.gz"
            git show --name-only --format= HEAD -- mutants/ | while read -r f; do cp "$f" "$keep/mutants/"; done
            git fetch --no-tags origin "+refs/heads/corral/ledger:refs/remotes/origin/corral/ledger" && git reset -q --hard origin/corral/ledger
            corral ledger append "$keep/entry.json.gz" . || exit 1
            mkdir -p mutants && { cp -n "$keep"/mutants/* mutants/ 2>/dev/null || true; }
            git add -A && git -c user.name=corral -c user.email=corral@users.noreply.github.com commit -qm "corral: ${{ github.sha }} (re-linked)"
          done
          exit 1
```

Three honesty notes. **A runner has no certify key of its own.** Give it
one — the hex-encoded 32-byte Ed25519 seed, stored as a secret and set as
`CORRALAI_CERTIFY_KEY` in the corral step's `env:` (a composite action reads
the step's environment) — and its entries are signed with it. Without one,
on a public repository whose job grants `id-token: write` (as this recipe
does, for the attestation), the Action signs each entry keylessly with the
repository's GitHub identity instead ([below](#signing-the-ledger-without-a-key-on-a-public-repository));
anywhere else the entries are written unsigned, with a notice. The attest
step separately attests the entry file through the workflow's identity,
which is what `gh attestation verify` checks; the chain's hashes and links
hold either way, and `verify --ledger` says which entries are unsigned
rather than calling them verified. **A primed run sits a
different exam** — the generator was
told what survived last time and asked to plant elsewhere — so its kill rate
is not comparable to an unprimed run's, and every verdict, ledger row and
signed statement carries `priorsApplied` and the prior's digest. And **only a
file whose bytes match exactly** what the prior was recorded against is
primed; a changed file sits the plain exam and the report says so. The
branch grows by one small text file per run — append-only, never rewritten,
which is the shape git holds well; when the record outgrows a branch, point
`push` at MotherDuck too — the same entries, the same query surface, shared.

**A laptop writes the same entries.** `corral certify --repo .` writes its
entry into `.corral/ledger/` under the repository by default (`--ledger
<dir>` to move it, `--no-ledger` to skip) and reads the entries already
there as its prior. Make that directory a worktree of the `corral/ledger`
branch — `git worktree add .corral/ledger corral/ledger` — and a local run
and an Action run are one writer with two places to put the file: `git
push` carries your entry up, the next run on either side links to it.
The same run also keeps a copy of its entry in the machine ledger under
corral's state directory (`CORRALAI_MACHINE_LEDGER` moves it; `--no-ledger`
skips it too; a machine ledger inside the audited repo is not written), so the
box keeps a record whether or not the repository does. A tree with no commit
writes neither entry.
If the branch moved under you, `git fetch` and `corral ledger append
<your entry> .corral/ledger` re-links it to the new head before you push.

The commit step is skipped on `pull_request` events on purpose: a fork's
pull request must not be able to write the repository's record, and
`GITHUB_TOKEN` on a fork PR cannot push anyway.

**Carrying the branch to a warehouse.** `corral ledger push .corral/ledger
md:<db>` appends every scan, review and adjudication the branch holds to
a warehouse, skipping what is already there by entry hash — the way to
fill a MotherDuck database from runs that had no `push` input, or to
carry a branch pulled later. Source only with `--push-source`; `--dry-run`
plans and writes nothing.

**Taking something back, without deleting it.** An interior entry cannot
be removed without a trace — delete one and the next entry's link breaks, and
`verify --ledger` names it (dropping the newest entries is not detectable
from the chain alone; see above) — so the record has two verbs for the two
honest cases. A run that should not count (a broken environment, a suite that
did not import, a scan of the wrong commit) is **retracted**: `corral
ledger retract .corral/ledger <hash> --reason "…"` appends an entry that
names it and says why. The retracted scan stays in the chain — it
happened — and stops being the record: the DuckDB view, `--prior`, the
verdict cache and `corral scans` skip it from then on, `scans list` marks
it `RETRACTED: <reason>`, and the verifier reports the retraction as one
more intact entry. When a branch's history should stop being carried,
**checkpoint** it: `corral ledger checkpoint .corral/ledger` replaces
every entry with one genesis that names the head it replaced, how many
entries, and through when; the chain restarts there, and the verifier says
"chain begins at a checkpoint; N earlier entries not present" rather than
pretending it was always that short. Neither verb rewrites an entry. The
one case that needs a rewrite — a secret that leaked into an authored test
inside a signed entry — is a `git` rewrite of the branch, and the chain
will report the gap forever; a retraction beside it can say why.

**The auditor's report.** The same branch, read the other way: `corral
brief --changed origin/main` (or `--scope <path>`, repeatable) renders
what the record says is still open on the files you are about to touch —
the newest scan's verdict on each, every fault the suite missed with the
authored test that closes a proven gap, every review claim that stands
with the verifier's verdict and any ruling — and counts, without listing,
the claims that did not hold. It is for whoever writes next, a person or
a coding agent; `--json` is the same report as one document. It reads the
ledger only and writes nothing, and it bounds itself (`--max-items`) by
naming the cut rather than hiding it.

```bash
git worktree add .corral-ledger corral/ledger   # once
corral brief --ledger .corral-ledger --changed origin/main
```

### Signing the ledger without a key, on a public repository

A runner cannot keep a certify key, so on a **public** repository the Action
signs each entry keylessly: when the job has `permissions: id-token: write`,
the repository is public and no certify key is configured, it sets
`CORRALAI_LEDGER_SIGNER=sigstore`. corral then obtains a short-lived Sigstore
certificate bound to the run's GitHub OIDC identity and signs the entry with
it. The entry is written as `corral-ledger-6` with key id `sigstore`.

```yaml
permissions:
  contents: write
  id-token: write   # lets the job ask GitHub for an OIDC token
```

What this puts on the record, in public, permanently:

- **Each entry's hash, the repository and the workflow identity are written to
  Sigstore's public Rekor log.** Every keyless entry is one Rekor entry, and
  Rekor cannot be edited or deleted. That is the point (it is the external
  witness a self-signed chain lacks) and the cost.
- **The identity is the repository, not a workflow, until you pin one.** Any workflow in the
  repository that is granted an OIDC token, including a `pull_request_target`
  run, can sign entries that verify as this repository's. The signature
  proves "a workflow in this repository wrote this", not "the audit workflow
  wrote this". Do not grant `id-token: write` to workflows that run code you
  do not trust.
- **How strong a keyless entry is, said on the entry.** Every verified entry
  carries one of five levels, in the same words in `corral verify`,
  `corral ui`, the public site and the derived JSON the site reads:
  - `unsigned`: nothing shows who wrote it
  - `keyless-unpinned`: signed keylessly by a GitHub Actions workflow of this
    repository, on the ref it names; any branch could have signed, because no
    workflow is pinned
  - `keyless-pinned`: signed keylessly by the workflow and ref this ledger's
    root pinned
  - `keyless-pinned-unchecked`: signed keylessly by the workflow and ref this
    ledger's pin names; the pin was not checked against a root key you named
  - `key`: signed by a key this ledger's root holds or registered

  A keyless entry also records, from its certificate, the workflow, ref and
  trigger that signed it, so even an unpinned entry says which workflow on
  which branch wrote it. Every keyless entry now reads `keyless-unpinned` until
  its ledger pins a workflow; nothing that verified before stops verifying.
- **Opt in to a pin with one command.** The ledger's owner names the workflow
  and the full ref it runs on, once:

  ```bash
  corral ledger signer pin .corral-ledger --ledger-repo owner/name \
      --workflow .github/workflows/corral.yml --ref refs/heads/main \
      --new-root --root-key-out ~/corral-ledger-root.seed
  ```

  Name the branch your ledger is written from; corral does not choose it.
  `--new-root` is for a ledger no key has signed yet (it makes the root and
  writes `LEDGER_PUBKEY`; store the seed offline); for a ledger that already
  has a root, put its seed in `CORRALAI_LEDGER_ROOT_KEY` and drop `--new-root`. The command writes one
  root-signed entry and prints the git commands that publish it; it runs none.
  While the pin is on the chain, an entry signed from any other workflow or
  ref fails verification, and entries written before the pin keep the level
  they were signed at. `corral setup` prints this command, filled in with the workflow it
  finds, when the checkout's workflow uses the Action with a ledger; it writes
  nothing. `corral ledger signer unpin` withdraws a pin.
- **`keyless-pinned-unchecked` means the pin was read but not verified against
  a root key you named.** Pass the root public key with `--pub` (or
  `CORRALAI_LEDGER_PUBKEY`) to get `keyless-pinned`.
- **The pin holds only while the ledger branch cannot be force-pushed or
  deleted.** The pin is an entry on that branch. Whoever can rewrite it can
  cut the chain before the pin and append a keyless entry past it; the shorter
  chain verifies, and its entries read `keyless-unpinned` with no problem
  reported, even under the right `--pub`. corral does not detect that from
  inside the directory. Protect the ledger branch with a branch ruleset that
  blocks force pushes and deletion, and hold an anchor outside it: a removed
  pin is detected only by `corral ledger verify --ledger-repo <owner/name> --pub <root-key-hex> --expect-head <hash> <dir>`
  with a head hash you kept elsewhere.
- **The pin's root key is trust on first use.** `LEDGER_PUBKEY` is published on
  the ledger branch, so anyone who can push that branch could root it first or
  rewrite it, installing their own root and pin. Verifiers should take the
  root public key from outside the ledger branch: publish it somewhere else as
  well (for example at your repository root on the default branch) and pass it
  with `--pub` or `CORRALAI_LEDGER_PUBKEY`. The public results page reads
  `LEDGER_PUBKEY` from the ledger branch itself, so it is only as strong as
  that branch's protection.
- **A pin narrows who could forge; it does not remove the workspace exposure.**
  It limits signing to code that ran in the pinned workflow on the pinned ref.
  That is not the same as code that was merged: the trigger is recorded, not
  pinned, so a pinned workflow that also runs on `pull_request_target` or
  `workflow_dispatch` runs on the pinned ref and can run unmerged code (a
  `pull_request_target` job that checks out the PR's head, or an input a
  dispatcher chose). Give such a workflow no such trigger, or do not pin it.
  The `/proc` exposure below still applies to that workflow.
- **The pin has been tested, not run in a real Action.** It is exercised only
  against an in-process test Sigstore; no real GitHub Actions keyless run has
  been pinned yet. That run is owed.
- **Private repositories are not signed keylessly.** The public log would name
  the repository and workflow, so the Action writes the entry unsigned and
  prints a notice. It also writes unsigned, with a notice, when the event does
  not say whether the repository is public (`github.event.repository.private`
  is empty) or when the job has no OIDC token. Give a private repository a
  certify key (`CORRALAI_CERTIFY_KEY` in the step's `env:`) to sign its
  entries; a key configured in the step's environment is never overridden by
  keyless signing.
- **A pinned ledger refuses those unsigned fallbacks.** Once a root has signed
  a pin into the ledger, the ledger accepts keyless entries (the
  `id-token: write` path above) or entries signed by its root key (or a key
  the root registered), and an unsigned append is refused, so a run that
  would have fallen back to unsigned (no OIDC token, a private or unknown
  visibility) fails to write its entry instead. Keep `id-token: write` on the
  pinned workflow.
- **The token request credentials are removed from the environment of
  everything the audit runs, and that is not isolation.**
  `ACTIONS_ID_TOKEN_REQUEST_URL`, `ACTIONS_ID_TOKEN_REQUEST_TOKEN` and
  `ACTIONS_RUNTIME_TOKEN` are read only by corral's own signer. The audited
  suite, model-written tests, review reproductions, agent seats and the
  Python preflight probe all start without them in their environment. But the
  Action audits with `--substrate workspace`: that code runs as the same user
  in the same process namespace as corral and the step that started it, so it
  can still read the credentials from a parent's `/proc/<pid>/environ` and
  mint a certificate for the repository. A certify key in the environment is
  exposed the same way. Read a signed Action entry as "this repository's
  workflow published this", not as "the audited code could not have touched
  it". The jail substrate runs the suite in its own process namespace and
  does not have this exposure. A step of *your* workflow that runs untrusted
  code is outside corral and sees them too.
- **One entry per run.** The Action points `CORRALAI_MACHINE_LEDGER` at the
  ledger directory, so the runner's machine-ledger copy and the repository
  entry are the same write. Without that a keyless run would log a second
  Rekor entry for a copy the runner throws away. If your workflow sets
  `CORRALAI_MACHINE_LEDGER` itself to a different directory, you get that
  second entry.
- **The choice lasts for the rest of the job.** The Action writes
  `CORRALAI_LEDGER_SIGNER=sigstore` and `CORRALAI_MACHINE_LEDGER` to
  `GITHUB_ENV`, so every later step sees them. In the recipe above that
  includes the retry's `corral ledger append`, which re-signs the re-linked
  entry keylessly: each push race costs one more public Rekor entry.
- **Give a certify key through the environment.** The Action decides by
  looking for `CORRALAI_CERTIFY_KEY` or `CORRALAI_CERTIFY_KEY_FILE` in the
  step's environment. A key it cannot see there (one corral would find on
  its own, in its state directory) loses to keyless signing, and corral prints
  one line saying the key was not used. To opt out of keyless signing,
  configure a certify key in the step's `env:`, or do not grant the job
  `id-token: write` (the recipe grants it for the attestation step; without
  it, drop that step too). Setting `CORRALAI_LEDGER_SIGNER` to any value other
  than `sigstore` is refused by corral, not read as "off".
- **Repository names are compared exactly.** `--ledger-repo` is matched,
  case and all, against the repository URI in the signing certificate, which
  is the name as GitHub spells it (`Acme/Widgets`, not `acme/widgets`, if that
  is how the repository is named). Pass it as GitHub shows it.

To verify, name the repository the entries must have been signed for:

```
corral verify --ledger <dir> --ledger-repo owner/name
```

`--ledger-repo` is required when the chain holds a keyless entry: corral never
guesses the repository from the scan, the directory or git config, because the
repository the entries claim is the thing being checked.

**Status: signing in GitHub Actions has not yet been run end to end in GitHub
Actions.** The keyless path has been exercised against an in-process Fulcio
and Rekor, not against GitHub's OIDC issuer and the public Sigstore
instance. Treat it as unproven until a run is recorded here.

## Where the report shows up

The run writes corral's report to the job summary — the page you land on when
you click the check on a PR — as well as to the step's log. It is the report
**verbatim**, not a rendering of it: the kill rate, the weakest files, and the
lines that qualify what those numbers mean (`NOT AUDITED`, `DID NOT FINISH`,
`WRITER FAILED`, `TEST UNSOUND`) are the same bytes corral printed. A second
renderer would be free to drift from the first, and drift in a summary always
flatters the run, because the lines that get dropped are the qualifying ones.

This uses `$GITHUB_STEP_SUMMARY`, which needs no `permissions:` block and works
on pull requests from forks, where a PR-comment token does not exist. Re-runs
replace the summary rather than stacking up.

Two things worth knowing:

- **The report reaches the summary even when the run fails.** A red X whose
  reason was discarded is the problem this exists to fix.
- **The exit status is corral's own, not the reporting's.** GitHub caps a
  summary at 1MiB and rejects an oversized one outright, so a very long report
  is cut down — and says where it was cut, in the summary itself. A silently
  truncated report reads exactly like a short one.

## Naming the herd

**corral has no default models.** Every grading seat is named by you, from
whichever provider you supply a key for — the action fails fast if a seat is
empty rather than picking a vendor on your behalf. This is the same rule the CLI
follows, and it is why `writer-model` and `mutant-model` are required above.

**A key alone is not enough, and neither is a model alone.** corral routes each
*role* to its own backend from that role's model name, so a Gemini model with
only an Anthropic key configured is a 404 from Anthropic, not a Gemini call.
Both halves have to move together:

```yaml
- uses: pdbethke/corralai@main
  with:
    test-command: "go test ./..."
    top: "1"
    gemini-key: ${{ secrets.GEMINI_API_KEY }}
    derive-model: google/gemini-3.6-flash
    writer-model: google/gemini-3.6-flash
    mutant-model: google/gemini-3.6-flash
    critic-model: "off"
```

### The critic needs a second model — and that is what more than one key is for

corral refuses a run whose **test-critic shares a model with its test-writer**
(`CheckDecorrelation`): a critic judging tests written by its own model is the
same failure mode grading its own homework, not an independent check.

The guard compares **model names, not vendors**, so there are two honest ways
to satisfy it, and one dishonest one:

```yaml
    # Two models, one key — satisfies the guard.
    writer-model: google/gemini-3.6-flash
    critic-model: google/gemini-3.7-flash

    # Two vendors — genuine independence. Keys are additive; set both.
    gemini-key:    ${{ secrets.GEMINI_API_KEY }}
    anthropic-key: ${{ secrets.ANTHROPIC_API_KEY }}
    writer-model: google/gemini-3.6-flash
    critic-model: anthropic/claude-haiku-4-5

    # Turning the independence check off because the plumbing was in the way.
    critic-model: "off"
```

`off` is legitimate — the critic is advisory and never gates the verdict, so
dropping it costs nothing the verdict depends on. But reach for it because you
chose to, not because you could only supply one credential.

This is also the configuration corral's own published measurements come from
(five replicates on flask, `ProvenMissed` non-zero in every one), and it is
markedly cheaper per call — which is not a rounding error when one audited file
is an hours-long run.

## What one run costs

An audit costs roughly **mutants × the runtime of the tests that execute the
file**, per audited file: corral runs your suite once with coverage
instrumentation (Python), or each test unit alone under coverage (every other
language; unreleased), and grades each file against only the tests that
execute it. A unit that reported no evidence runs for every file, and a runner
with no one-unit form (mocha, minitest) costs **mutants × the whole suite**.
(Until this branch, only Python selected and everything else cost the whole
suite.) Either way it
is not proportional to the size of the diff; it is proportional to how long
the graded tests take, multiplied by how many files the PR touched. The step
summary's per-file line says which measurement produced its number.

Corral's own repo is a worked example, and it is a **measured** one rather than
an estimate: auditing `cmd/corral/main.go` on a GitHub-hosted `ubuntu-latest` runner took
**11m12s** end to end (run `30846983897`, 40 mutants planted, kill rate 0.25).

An earlier version of this document predicted "in the region of two hours" for
that same file. That prediction was wrong by roughly ten times, and it was wrong
in the direction that would have talked you out of trying it. The number above is
what a run actually took; treat the multiplier — your suite's runtime × how many
files the PR touched — as the thing to reason from, and your own first run as the
only timing that really applies to your repo.

So:

- Set `top` to bound what one PR can cost. The diff already narrows the
  candidate set, but nothing else bounds it: on a pull request corral's
  default of 25 does not apply, so with `top` empty every changed file that
  pairs with a test is audited.
- Scope the workflow with `paths:` so a docs-only PR does not spend an hour
  printing `NOTHING IN SCOPE`.
- Reach for `min-kill-rate` only once you have real timings from your own repo.
  A required check that can take hours is not a merge gate anyone will keep.

### Who pays, and how not to pay for a stranger's pull request

The bill lands on the repository that runs the workflow: your runner minutes,
your API key. On a public repo that means **an outside contributor's pull
request would spend your money**, once per push, for as long as they keep
pushing.

GitHub withholds secrets from fork pull requests, so a fork's pull request
cannot spend your key — but the action does not skip on its own: with the
models named and no key, corral refuses (`needs a Google key`, exit 2), and
the contributor sees a red check that is your configuration, not their code.
It still costs runner minutes up to that point. Guard the job, as below, so a
fork PR is skipped on purpose. And do not rely on the missing secret alone —
it is a platform default doing the work silently, and the specific way it gets
undone is someone reaching for `pull_request_target` to make fork PRs run.
**That trigger runs with your secrets while checking out the contributor's
code, so it does not just spend your key, it exposes it.** If fork PRs
skipping looks like a bug, it is the feature.

Say it in the workflow instead, and add an opt-in so no pull request — yours
included — starts an hours-long paid job merely by existing:

```yaml
on:
  pull_request:
    types: [opened, synchronize, reopened, labeled]   # `labeled` makes the opt-in usable
    paths: ["**.go"]
  workflow_dispatch:

jobs:
  audit:
    if: >-
      github.event_name == 'workflow_dispatch' ||
      (github.event.pull_request.head.repo.full_name == github.repository &&
       contains(github.event.pull_request.labels.*.name, 'audit'))
```

`.github/workflows/self-audit.yml` in this repository is this shape —
non-blocking, `top: "1"`, Go-only paths, fork-guarded and label-gated — plus a
step that checks the key secret is present and skips the audit with a notice
when it is not. Copy that step too if the workflow can run anywhere the secret
is absent.

## Failing on a weak kill rate

By default, a scan that successfully grades a file exits 0 **no matter what
kill rate it measured** — a file with every mutant surviving (0.00) merges
exactly as cleanly as one with a perfect score. That is deliberate: this
input is opt-in, and giving it a default would silently change the exit code
of every existing caller of this action.

Set `min-kill-rate` (a number from `0.0` to `1.0`) to give the gate teeth:

```yaml
- uses: pdbethke/corralai@v1.0.0-rc.39
  with:
    test-command:  "go test ./..."
    gemini-key:    ${{ secrets.GEMINI_API_KEY }}
    mutant-model:  google/gemini-3.6-flash
    writer-model:  google/gemini-3.6-flash
    derive-model:  google/gemini-3.6-flash
    critic-model:  "off"
    min-kill-rate: "0.7"
```

The check is **per file, not on the aggregate**. If any one audited file
scores below the threshold, the whole scan exits 1 — a well-tested file
elsewhere in the PR cannot average out, or mask, a weak one. `0.7` here means
*at least* 70%: a file scoring exactly `0.70` passes (`min-kill-rate` is a
minimum, checked inclusively), and a file at `0.69` fails the run.

When a run breaches the threshold, the human-readable report names every
breaching file and by how much, on its own `KILL-RATE BREACH:` line —
distinct from `COULD-NOT-GRADE:`, which means something different (nothing
was measured at all, rather than measured and found weak):

```
  KILL-RATE BREACH: 1 file(s) below --min-kill-rate 0.70:
    0.40  pkg/widget.go (0.30 below threshold)
```

This is independent of, and decided after, the two existing zero-file
outcomes: an empty `--diff-base` scope (`NOTHING IN SCOPE:`, exit 0 — nothing
was ever meant to be measured) and a non-empty scope where nothing could be
graded (`COULD-NOT-GRADE:`, exit 1) both still take priority over the
threshold check, exactly as they did before this input existed. A threshold
can only fail a run that actually produced at least one real kill-rate
measurement.

## The review, on a pull request

The audit is the gate by execution. The review is the gate by adversary,
and the same step runs it when `reviewer-model` is named:

```yaml
      - uses: pdbethke/corralai@v1.0.0-rc.39
        with:
          test-command: "go test ./..."
          mutant-model: google/gemini-3.6-flash
          writer-model: google/gemini-3.6-flash
          critic-model: off
          derive-model: google/gemini-3.6-flash
          reviewer-model: google/gemini-3.6-flash
          verifier-model: anthropic/claude-haiku-4-5
          gemini-key: ${{ secrets.GEMINI_API_KEY }}
          anthropic-key: ${{ secrets.ANTHROPIC_API_KEY }}
          ledger: .corral-ledger
```

A model that has never seen the repository is handed the change and told to
assume it is wrong: every claim comes with a script, corral runs the scripts
in a detached worktree on the runner (`--substrate workspace`, as for the
audit: the runner is the isolation boundary), a claim that does not reproduce is demoted on the
record, the verifier tries to refute what stands, and the review is one
signed entry in the same `ledger` directory the audit writes to — so the
pull request's record holds both verdicts, in one chain. Each review is
mirrored into the step summary beside the audit's report.

**What "the change" is.** With `review-scope` empty, the reviewer gets the
top-level directory of every file the pull request changed against its base
(`diff-base`, or the PR's base branch), one review per directory, at most
`review-max-scopes` of them; a change to root-level files alone is a review
of the whole repository. Name `review-scope` to hand it one directory or
file instead. There is no base on a plain push without `diff-base`, so a
review there needs `review-scope`.

**The gate.** `review-fail-on: reproduced` (the default) fails the step with
exit 3 when a REPRODUCED finding stands at the end — its script ran and
exited 0, and neither a reproduced refutation nor a person's adjudication
overturned it. The entry is written before the gate fires: a verdict you
only keep when it flatters you is not evidence. (The step does not push a
review to a warehouse; the ledger directory carries it.) `never` records
and reports and lets the step pass. The audit's own status wins when the
audit failed.

**Seats on a runner.** A seat may be an API model (its key through the
`*-key` inputs) or an agent seat (`claude-code`, `codex`, `antigravity`,
`copilot:<model>`, or
one you define as `CORRALAI_AGENT_<NAME>` in the job's `env`; see
[agent-seats.md](agent-seats.md)). An agent seat needs its CLI installed on
the runner and a login. A GitHub-hosted runner has neither by default:
install the CLI in an earlier step, and pass a login through
`claude-code-oauth-token` or `codex-api-key`. The step keeps no list of seat
names. corral refuses a seat whose CLI is not on `PATH` before it spends
anything. Which later failures corral can tell apart from a model's answer is
in agent-seats.md, "Failures are not the model's". The decorrelation rule
still holds: the verifier must be a different model from
the reviewer.

(This paragraph used to say the step refuses `claude-code` and `codex` by
name. That list missed `antigravity` and every operator-defined agent, and
refused self-hosted runners that do have the CLI, so it was removed.)

## Exit codes

- **3** — `review-fail-on: reproduced` and a REPRODUCED finding stands at the
  end of the review (the entry was written first). Distinct from 1 and 2 so a
  gate can tell "the review found something that reproduced" from "the review
  did not happen".

- **0** — the scan ran and graded at least one file, and every audited file
  met `min-kill-rate` and `max-proven-missed` (when given); or nothing corral
  audits changed (a docs-only PR is a legitimate green). **With both gates left
  unset**, a weak-but-gradable suite still exits 0 regardless of its score —
  read the report for the number, or set a gate if you want CI to block on it.
- **1** — a real failure. Any of:
  - the diff changed source files corral could not pair with a test, or
    deleted the test that paired one (`NOT AUDITED:`);
  - files were in scope and *none* of them could be graded
    (`COULD-NOT-GRADE:`, e.g. every candidate's baseline suite was already
    broken or flaky), including every audited file UNCOVERED by the suite
    (`NO GRADED FILE`) and per-file goal derivation that came back empty for
    every file;
  - every audited file hit its `timeout` before the pool finished;
  - enumeration failed (a shallow checkout with no merge base, for one);
  - `min-kill-rate` was given and a file scored below it (`KILL-RATE BREACH:`);
  - `max-proven-missed` was given and a file has more proven gaps than it
    allows, or the question could not be answered for a file that had
    survivors (`PROVEN-GAP UNMEASURED`: the writer failed, its test was
    unsound, or the file timed out before the pool scored), or no mutant of a
    file could be graded at all.
- **130** — the run was interrupted (Ctrl-C or SIGTERM): nothing was
  recorded. No ledger entry, attestation,
  `--record-mutants` set or push; the step fails as it does on 1. A review
  interrupted after its ledger entry was written, but before its push, also
  exits 130 and says so.

- **2** — the run never started: a usage error (bad flags, including a
  `min-kill-rate` that doesn't parse or falls outside 0.0-1.0), a seat left
  unnamed (`writer-model`, `mutant-model`, and `derive-model` unless `goals`
  is set — corral has no default models), or a named seat with no key for its
  provider (`needs a Google key`, which is what a fork's pull request sees,
  since it gets no secrets). Distinct from exit 1: nothing was attempted, so
  nothing is being reported about your code.

  **Also exit 2: a `test-command` containing one of corral's own flag names.**
  Everything after `--` is your test command, and corral used to hand it
  through unexamined — which meant `-- pytest -q --min-kill-rate 0.5` ran with
  **no gate at all and no warning**, exiting green on a repo the threshold
  would have failed. A silent-no-gate is the worst outcome available to a merge
  gate, so corral now refuses instead, naming the offending token.

  The cost of that trade is real: test runners have flags spelled the same as
  corral's, with one dash or two. Five names that everyday runners use are let
  through — `all`, `tests`, `timeout`, `json` and `path` — because misplacing
  one of them cannot switch a gate off or lift a spending cap (it can widen the
  scan or the clock, never the money): corral uses its own default for that
  flag and the runner gets an argument it understands. So
  `cargo test --all`, `cargo test --tests`, `go test -timeout 5m ./...`,
  `go test -json ./...` and `pytest --timeout=30` all work. Every other name is
  refused, including any flag added to corral later, until someone decides it
  is safe. Whole flag names only, so `--recorder`, `--top-level` and
  `--substrate-foo` are untouched, and both `--flag value` and `--flag=value`
  are caught. If your test command genuinely needs a colliding flag, wrap it in
  a script and pass the script as `test-command`.
