# Agent seats: run a seat on a coding-agent CLI

Every model seat in corral can be a **coding-agent CLI** instead of an API
model: `claude-code`, `codex`, `antigravity` and `copilot` come defined, and any other
agent you can start from a shell is defined by you (see "Define your own agent"
below). One resolver, `agentbackend.ForSeat`, serves `certify --local`,
`certify --repo`, `demo`, `doctor`, goal derivation (`--derive-model`), the
shadow seats and `review`. The agent brings its own login, so on a
subscription plan a seat costs no per-token API bill.

```bash
corral demo --writer-model codex --mutant-model codex --critic-model claude-code
```

A seat is `<agent>` (the CLI picks its own model) or `<agent>:<model>` (you pin
one). An unpinned seat is recorded as the tool and its version, with the model
marked unresolved, because corral was not told which model the CLI ran. For
the decorrelation rule (critic is not the writer) an unpinned agent counts as
the agent itself. Agent names are case-insensitive, and certify and review
compare seats the same way, ignoring case. A pin that starts with `-` is
refused, because it would reach the CLI as a flag.

Every verb checks that the seat's CLI is installed when it resolves the seat,
so a missing binary is refused before any jail, store or model call, naming
the seat and the binary. A built-in definition is checked by the binary it
runs (`claude`, `codex`, `agy`), even though `antigravity`'s is shell-wrapped;
only an operator's own shell-wrapped definition proceeds unchecked.

## What was measured

All runs: 2026-10-13, one workstation, no API keys in the environment,
codex-cli 0.160.0, Claude Code 2.1.296. These are single observations, not
benchmarks.

| run | result |
|---|---|
| `corral demo --mutant-model codex --writer-model codex --critic-model claude-code` | the dev suite killed 5 of 11 mutants; 6 of 6 survivors were PROVED by an authored test. Cost line: 0.1M tokens in / 1.9k out across 8 calls (86.0k cached). The verdict's models line read `codex [codex-cli 0.160.0]` / `claude-code [2.1.296 (Claude Code)]`. |
| the same demo swapped (`claude-code` mutant and writer, `codex` critic) | the dev suite killed 2 of 11; 9 of 9 PROVED; 39.3k in / 6.1k out across 11 calls. |
| one `corral review` round (`claude-code` reviewer, `codex` verifier, scope `internal/seatrecord`) | completed. The record marks both unpinned seats model-unresolved. |
| `corral demo --mutant-model antigravity --writer-model codex --critic-model off` (2026-10-17, no API key) | the dev suite killed 2 of 11; 9 of 9 PROVED. The mutant seat's one call shows as `not metered`. |
| the same with `--critic-model antigravity` | the critic answered in the keyed JSON shape and judged both demo tests sound. The mutant seat returned an empty reply (below). |

`antigravity` speaks the `text` wire, so it is not metered (below). In 2 of
the 3 certify runs above its mutant seat answered; in the third, headless
`agy` exited 0 with nothing on stdout and said on stderr that the model had
reached for a tool needing the `command` permission, which it auto-denied. The
run stops on that reply rather than grading nothing; rerunning is the remedy.

## Seats start cold

A coding agent started with its defaults loads the operator's own setup. A
corral audit must not: the seat would be graded on instructions the audit's
reader never sees. The built-in definitions start cold. Measured input tokens
for a one-line prompt:

- **`claude-code`: 561** with the flags the built-in uses (no settings
  sources, no MCP servers, no slash commands or skills, no session file, no
  tools unless the caller names them). With no flags, about 108,740 in the
  first spike and 94,073 in the negative control that checked a seat does not
  carry the operator's own setup into an audit. `--bare` would be leaner but
  refuses subscription auth, so it is not used.
- **`codex`: 14,643.** That is codex's own agent prompt. No codex `AGENTS.md`
  exists on the measured machine, so this run could not show whether codex would
  have loaded one; the built-in definition passes `--ignore-user-config
  --ignore-rules` so it does not.

For `review`, this changes behaviour: a review seat no longer sees the
operator's own `CLAUDE.md`, memory, skills or MCP servers.

## Metering: `not metered` and `--max-tokens`

Whether a seat reports tokens depends on its **wire**, not on its name.
`claude-code` (wire `claude-json`) and `codex` (wire `codex-jsonl`) report
usage. A seat on the `text` wire prints a reply and nothing else, so its calls
are shown as `not metered` on the cost line, never as a measured zero. When
nothing in a scan was metered, the scan's token totals are null in the
warehouse and omitted from the ledger.

A `--max-tokens` cap cannot bound a seat it cannot see, so a run that names a
cap and an unmetered seat is refused before any jail, store or model call.
The cap also counts goal derivation, and a file whose derivation was stopped
by the cap is excluded as `derive-budget-exhausted`.

An API seat is assumed to report usage, and whether it does is only known
from its replies: some OpenAI-compatible endpoints leave the usage block out.
A reply with no token counts is recorded as `not metered`, on any seat. Under
`--max-tokens` the run makes no further model call after the first such
reply, and the cost line says the cap could not bound the run. That one call
has already been made, and any call in flight beside it finishes.

## Failures are not the model's

A seat that fails because of its environment is classified as a
seat-environment failure and is never charged to the model. What is
classified, by construction:

- **The binary is missing.** Refused when the seat is resolved, before
  anything runs.
- **`claude-code` (wire `claude-json`)** reports `is_error`, or a
  `terminal_reason` other than `completed`.
- **`codex` (wire `codex-jsonl`)** emits an `error` or `turn.failed` event.

The error records that were captured and tested were bad-model errors (a model
the account cannot use). A **subscription limit** has **not yet been
observed** on either CLI. If one arrives through those same fields, it is
classified the same way, but no captured limit notice shows that it does.

A seat on the **`text` wire** (antigravity, or any definition that declares no
wire) cannot make this distinction at all. It has no error field, so a limit
notice printed on stdout is indistinguishable from a reply and is handed on
as one. A CLI that exits non-zero still fails the call as a seat error.

## What a seat can reach

corral confines a seat only as far as its CLI lets it:

- **`claude-code`** is given no tools in certify, and only `Read`, `Grep` and
  `Glob` in review.
- **`codex`** has no tool switch. `--sandbox read-only` is its only
  confinement, in every verb. That stops writes, not reads, so its shell can
  still **read the host filesystem** outside its working directory.
- **`antigravity`** in review runs with `--dangerously-skip-permissions`,
  because headless `agy` denies every tool it cannot prompt for and a review
  seat must read the tree. In certify it is granted no tools, so it runs
  without the flag and relies on that denial. That denial was observed in
  certify (2026-10-17): it holds, and the call it denies returns an empty
  reply, which corral reports with `agy`'s own stderr line.

A certify prompt carries the **audited source**, and source can carry text
aimed at a model. A seat that can read the host could be steered by it. Audit
code you are willing to show a coding agent running as you.

**The CLI inherits corral's environment.** It needs `PATH`, `HOME` and
its own token variables, so corral strips only the GitHub Actions identity
(`ACTIONS_ID_TOKEN_REQUEST_URL`, `ACTIONS_ID_TOKEN_REQUEST_TOKEN`,
`ACTIONS_RUNTIME_TOKEN`), with which an agent could sign a ledger entry as
the repository. That means a
vendor API key you exported for corral's API seats (`ANTHROPIC_API_KEY`,
`OPENAI_API_KEY`, ...) reaches the agent CLI too. A CLI that prefers an API
key over its subscription login will **bill that key** instead of the
subscription. Unset the key for an agent-only run if you want the
subscription to pay.

## Interrupting a run

Each agent runs in its own process group, so a timeout kills everything the
agent started, a shell wrapper's children included. That takes it out of the
terminal's foreground group, so corral forwards the interrupt itself: Ctrl-C
or SIGTERM kills every live agent seat's process group at once, and no further
agent call is started in that run. This holds in every verb, including
`review`, which has no other signal handling.

**An interrupted run records nothing**, whatever its seats are (API models
included). `certify --repo`, `certify --local` and `review` write no ledger
entry, signed verdict, attestation, `--record-mutants` set or push, label no
file as failed, and exit **130** with `interrupted — nothing recorded`. That
includes a signal that lands after the last model call, right before the
writes. The one exception is `certify --local`'s live event stream, which
writes each event as it happens by design, so it holds the events up to the
interrupt.

Two cases are reported as what they are rather than as "nothing recorded":
- **certify --local, signal after signing.** certify --local signs its verdict
  inside the run, so a signal that lands after the verdict was signed found a
  complete, recorded run. It is reported as recorded.
- **review, signal between entry and push.** A review interrupted after its
  ledger entry was written, but before the push, says the entry was written
  and not pushed.

When no agent is running, Ctrl-C otherwise means what it always did.

A signal the process was started ignoring stays ignored: neither corral's own
handler nor the agent forwarding registers it. (A shell running a background
job without job control starts it with SIGINT ignored, for example; `nohup`
ignores SIGHUP.)

SIGHUP is not forwarded, and corral does not catch it. A terminal or SSH
hangup therefore kills corral by default, as it always has. An agent CLI in
its own process group does not receive that hangup; it dies on its next
write to the pipe corral held, or at its own timeout. Run long audits under
`tmux`, `screen` or `nohup` if a dropped session must not end them.

## Concurrency

Up to 10 agent calls ran at once on one subscription with no limit hit. That
was observed, not stress-tested. Default concurrency is unchanged.

## GitHub Copilot (`copilot`)

A Copilot subscription can run seats through GitHub Copilot's CLI, `copilot`.
Install it and log in once (`copilot`, then `/login`); the seat uses that
login and needs no API key. The login is not kept in the CLI's config
directory: with that pointed at an empty directory and no token in the
environment, the CLI still answered.

```bash
corral demo --mutant-model copilot:claude-sonnet-5.5 \
  --writer-model copilot:claude-sonnet-5.5 --critic-model copilot:mai-code-2-flash
```

**It must be pinned.** `copilot` alone is refused before anything runs
("agent copilot takes a model … pin one as copilot:<model>"). Unpinned, the
CLI's own Auto routing picks the model (Microsoft's `mai-code-2-flash` for a
short prompt), so corral could not say what sat in the seat or whose model
it was. A pinned model's vendor is read from its name (`claude-…` is
Anthropic); any other, `mai-code-2-flash` included, is recorded as an
unknown vendor, and corral then says it could not compare the critic's
vendor with the writer's.

**Model names are Copilot's, not the vendors'.** Copilot spells versions with
dots: `claude-sonnet-5.5`, not `claude-sonnet-5-5`. Which models a plan
offers is the plan's. On one Copilot Pro account on 2026-11-25, these answered:
`claude-sonnet-5.5`, `claude-haiku-5.5`, `claude-sonnet-5` and
`mai-code-2-flash`, each one premium request per call as Copilot reported
it, and `claude-opus-5.5` and `claude-fable-5.2`, fifteen each. A name the
plan does not offer exits 1 with no reply, which corral reports as a failed
seat, never as an answer. Mind the multiplier: the writer seat makes one call
per survivor, so a fifteen-request model there spends fast.

**It starts cold.** By default the CLI loads the operator's `~/.copilot`
(their MCP servers, skills and plugins), GitHub's built-in MCP servers and an
`AGENTS.md` in its working directory: with one planted there saying to end
every reply with a word, the reply ended with that word. The built-in
definition points `COPILOT_HOME` at a fresh directory inside the seat's
working directory and passes `--no-custom-instructions` and
`--disable-builtin-mcps`; with those, the planted file changed nothing and no
MCP server loaded. `--no-auto-update` keeps the CLI version the record names.

**It has no tools.** Copilot's read tools (`glob`, `view`) ran without asking
even with an empty `--available-tools`, so the definition names a tool that
does not exist (`--available-tools=none`), which leaves the model none. A
certify seat needs none: its prompt carries the code. A model that reaches
for a tool anyway prints the call as text instead of an answer (seen with a
prompt that asked for one); in the certify runs below no seat did.
`corral review`, whose seats read the tree with tools, has not been run on
Copilot.

**It is not metered.** It speaks the `text` wire, so its calls print
`not metered` and a run with `--max-tokens` refuses the seat. Copilot's JSON
output reports premium requests rather than tokens; corral does not read it
yet.

What ran, 2026-11-25, one workstation, GitHub Copilot CLI 1.0.115, no API key
in the environment:

| run | result |
|---|---|
| `corral demo --mutant-model copilot:claude-sonnet-5.5 --writer-model copilot:claude-sonnet-5.5 --critic-model copilot:mai-code-2-flash` | the dev suite killed 2 of 7 graded mutants (4 failed the compile check); 5 of 5 survivors were PROVED by an authored test; the critic judged both tests sound. 7 calls, all `not metered`. The verdict's models line read `copilot:claude-sonnet-5.5 [GitHub Copilot CLI 1.0.115.]`. |
| the same with `--mutant-model copilot` | refused before any seat started (exit 2), naming `copilot:<model>`. |

## Define your own agent

An agent is a command line in the environment. NAME is the seat name
upper-cased with `-` as `_`:

```bash
export CORRALAI_AGENT_MYAGENT='myagent --model-flag {model:--model} --cwd {dir}'
export CORRALAI_AGENT_MYAGENT_WIRE=text      # claude-json | codex-jsonl | text
corral certify --local ... --writer-model myagent:some-model
```

corral writes the brief to the command's **stdin** and reads the reply as the
wire defines (below): on `text`, the `{out}` file if the agent wrote something
non-empty there, otherwise stdout. The command runs in a disposable working
directory. These words are substituted:

| word | becomes |
|---|---|
| `{dir}` | the agent's working directory |
| `{out}` | a file the agent may write its reply to. The `text` and `codex-jsonl` wires prefer it, when non-empty, over stdout / the last agent message |
| `{model}` | the pinned model. The definition then requires a pin: with no `:model` the seat is refused by name |
| `{model:FLAG}` | `FLAG <model>` when pinned, nothing otherwise |
| `{tools:FLAG}` | `FLAG <a,b,c>` for the tools the caller grants, and `FLAG ""` (no tools) when it grants none |

A pinned model on a definition with no `{model}` or `{model:FLAG}` word is
refused, because corral will not claim a pin the agent cannot carry.
`{dir}` and `{out}` are substituted anywhere inside a word (`--cwd={dir}`
works); `{model}`, `{model:FLAG}` and `{tools:FLAG}` match only as a whole word
of the command line.

**Wires.** `claude-json` reads `claude -p --output-format json`;
`codex-jsonl` reads `codex exec --json -o {out}` and prefers the `{out}` file
over its last agent message; `text` reads no structure and takes the `{out}`
file if the agent wrote something non-empty there, else stdout (an empty reply
is an error). A definition you write is read as `text` unless
`CORRALAI_AGENT_<NAME>_WIRE` names another wire, because corral cannot know
what your command prints. A name that is not one of the three is an error.
Redefining a built-in's command line without a wire also gives `text`. A
`text` seat is **unmetered**: it shows `not metered` and is refused under
`--max-tokens`.

Your definition wins over a built-in of the same name. corral does not confine
what the command does: the definition is yours, and the record carries it,
beside the CLI's `--version` when corral can run it.

**Never put a credential in a `CORRALAI_AGENT_*` definition.** The definition
is published verbatim, in the verdict's `SeatTools`, in the ledger
entry and in review's `ReviewerTool`. Reference an environment variable the
CLI reads instead (for example `CLAUDE_CODE_OAUTH_TOKEN`), and set it outside
the definition. `corral doctor` checks the
binary is installed without making a call, and reports
`binary ok (<version>), definition ok, login not verified (no call is spent)`.
For a shell-wrapped definition (such as `sh -c`) it reports
`binary not checked (shell-wrapped definition)`. Every other verb runs the same
check when it resolves the seat: a missing binary is refused, and a
shell-wrapped definition proceeds unchecked.

An Ollama tag that starts with an agent's name, such as `codex:latest`, reads as
that agent pinned to the model `latest`; rename the model or undefine the agent.

## A pool of seats: `--models`

`--models` names a pool of models and lets corral propose which of them takes
each seat, from what this machine's ledger recorded about them.
`certify --local`, `certify --repo`, `doctor`, `demo` and `review` take it.
A member is written exactly as a seat flag takes it: `vendor/model`, a
registry alias, a local model, an agent seat (`codex`) or a pinned agent seat
(`codex:gpt-6`).

```bash
corral demo --models anthropic/claude-sonnet-5-5,anthropic/claude-haiku-5-5,codex:gpt-6
```

The models in that command are examples, not defaults. A pool is not a
default either: corral seats only models you named on the run.

How each seat is filled:

- A seat you also name with its own flag (`--writer-model`, `--critic-model off`
  and so on) is pinned, and the pin wins. A pin is resolved the way a member
  is, before anything is proposed, so the rules below compare the models that
  would run and not the words you typed: a critic pinned as
  `claude-code:claude-sonnet-5-5` beside a writer seated as
  `anthropic/claude-sonnet-5-5` is one model in both seats, and is refused. A
  pin no source serves is refused there, with the resolver's own message.
- The measured seats (mutant-generator, test-writer, and on `review` the
  reviewer and verifier) go to the pool member that `corral models rank` puts
  first among those with at least 5 observations in that seat's own unit:
  runs for the generator (in the machine ledger a run is one scan), survivors
  attempted for the writer, claims checked for the reviewer, verdicts for the
  verifier. Equal rates go to the member you named first. On `review` both
  seats are measured, so on a machine whose ledger has fewer than 5 claims
  checked or 5 verdicts for every member, `review --models` refuses unless
  you pin the seat it cannot fill (`--verifier-model off` is a pin).
- The goal-deriver (on `certify --repo` without `--goals`, and on `doctor`) is
  not measured, so it goes to the first member you named. The critic goes to
  the first member that is not the writer's model, preferring one from a
  different provider than the writer, whether the writer was proposed or
  pinned. An agent seat's provider is the vendor of its pinned model when
  corral's model-name table recognises that model (so `myagent:claude-…`
  has one), else, for a built-in agent whose definition you have not
  replaced with `CORRALAI_AGENT_<NAME>`, the maker declared on it. Any other
  agent seat (one you defined, or a built-in you redefined) that is unpinned
  or pinned to a model the table does not recognise has no known provider,
  and beside it there is no preference to apply. A critic is measured only by human adjudication, and the ranking
  reads no critic adjudications from the machine ledger, so the critic is
  always seated this way unless pinned.
- A bare agent seat (`codex`) names a tool, not a model, so nothing is ranked
  under it: it can take a seat by pin or by pool order, never by evidence.
  `codex:gpt-6` is ranked like any other model.
- A model that only a `--local-endpoint` placement serves cannot be a pool
  member: a placement belongs to one seat, and a member is not yet any
  seat's. Name it with its own seat flag and place it with `--local-endpoint`;
  the pin is then resolved with the placement.

Before anything is proposed, every member is resolved and its credential (or
its CLI) checked, whether or not it will be seated. `certify --repo --dry-run`
checks no member's credential, as it checks none for any seat. Then the plan is
printed on stdout (on stderr under `certify --repo --json`), one row per seat:
the seat, the model, how it was chosen (`operator`, `evidence` or `order`) and
why, then what the ranking read and, when the evidence records them, the
grading rules it spans. When the evidence holds no observation at all, one
more line says so: `no recorded evidence yet: every measured seat must be
pinned until this machine has runs on its ledger`. An illustration of a `certify --repo` plan for a
Python scan (the numbers are a test's fixture, not a measurement; `certify
--local` and `demo` have no goal-deriver row):

```
seats (from --models anthropic/claude-sonnet-5-5,anthropic/claude-haiku-5-5,codex:gpt-6):
  goal-deriver      claude-sonnet-5-5  order     no measurement for this seat: taken from the order you named
  mutant-generator  claude-sonnet-5-5  evidence  60 planted, 54 graded, 6 invalid, 24 survived over 6 runs
  test-writer       claude-sonnet-5-5  evidence  193/195 survivors proven over 6 runs
  test-critic       gpt-6 (codex)      order     no measurement for this seat: taken from the order you named
evidence: the machine ledger /state/ledger (31 scan(s), 2 review(s); a run is one SCAN); language python
grading rules: generations 40 to 43 across 6 scan(s) with evidence
```

When stdin and stdout are both terminals, corral then asks
`run with these seats? [y/N]`. Only `y` or `yes` runs; any other answer prints
`not run; nothing was spent` and exits 0. Otherwise (a pipe, a CI job, or
stdout redirected to a file, where a `y` would accept a plan nobody saw)
nothing runs: corral prints the plan, the same lineup as seat flags
(`to run this lineup: --mutant-model ... --writer-model ...`) and a last line
saying nothing was run, and exits 0. A pipeline that reads only the exit
code passes without an audit, so a pipeline must pass the seat flags itself,
not `--models`. There is no `--yes`. `doctor` and `certify --repo --dry-run`
print the plan, say it is the lineup a real run would propose, and ask
nothing. `doctor` spends nothing on a seat it proposes; a `--derive-model` you
name is still probed with one real call, as without `--models`.

What refuses, before anything is spent (exit 2):

- a pool with an empty member, a member named twice, two members that resolve
  to the same model, or `off` (pin a seat off with its own flag instead);
- `--models` given twice;
- a member that cannot run, for example a missing key;
- a measured seat no member has 5 or more observations for. The plan marks it
  `REFUSED` and names the fix, for example
  `no model in --models has 5+ survivors attempted as test-writer; pin --writer-model`.
  The floor is never lowered and no model outside the pool is used. A machine
  with no entries yet refuses every measured seat that is not pinned;
- a critic or verifier that would be the same model as its writer or reviewer,
  pins included and compared by the model each resolves to, including a
  one-model pool's critic. The plan names the pair and the flags that fix it
  (`--critic-model off` satisfies it);
- a pin no source serves;
- a machine ledger that cannot be read or does not verify. Nothing falls back
  to another source;
- on `certify --local`, a file whose language cannot be detected (pass `--lang`).

When every seat is pinned, `--models` seats nothing, reads no evidence and asks
nothing. On `review`, `--verifier-model off` pins no verifier.

The ranking is read for the audited file's language on `certify --local` and
`demo` (Go), for the scan's language on `certify --repo` when its walked
sources are in exactly one (across all languages when none is detected or
several are), for `--code`'s language on `doctor` (across all languages
without `--code` or when its language cannot be detected), and across all
languages on `review`. The evidence line says which, and why.

The entry records how each seat was chosen as `SeatedBy`, keyed by seat, and,
when a seat the entry records was seated by evidence, what the ranking read as
`SeatEvidence`; both are declared fields
([record-fields.md](record-fields.md)). `SeatEvidence` names the source
without the ledger's directory, for example
`the machine ledger (31 scan(s), 2 review(s)); language python`, because the
entry is signed and may be published and a home directory is not evidence;
the printed plan keeps the directory. A seat you accepted from the plan is
recorded as `evidence` or `order`, not `operator`. On `certify --repo` the
entry's roster also names the goal-deriver whenever `--goals` is absent,
including when every goal came from the goal cache, so its seating is
attributed to a model. A file's verdict served from the verdict cache keeps
the seating it was measured under, which can come from another run, because
the cache key does not name how a seat was chosen. The time spent on the
plan (reading the evidence and waiting for your answer) is excluded from the
run's `total_millis` and its host-load figures, so they mean what they mean
on a run without `--models`; `started_at` stays the run's real start, and on
`certify --repo` the repository walk before the question is still counted.
`corral models rank` itself still seats nothing.

Not in this release: seating a proposal without asking (`--autoseat`), and
seating members below the floor in the shadow seats to gather evidence on them.

## In analysis

`corral models rank`, the bug-catching scorecard and the public warehouse's
`bug_catches` extract leave out an unpinned agent seat, review included: a row
that names no model is not evidence about a model. Before this change they
counted such rows.

The Action keeps no list of seat names. An agent seat on a runner needs its
CLI installed and a login, which the `claude-code-oauth-token` and
`codex-api-key` inputs pass through; see [github-action.md](github-action.md).
(This section used to say the Action refuses `claude-code` and `codex` by
name. It no longer does.)
