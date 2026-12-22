# Evidence pairing: what ran on real repositories

Evidence pairing lists the test units the operator's command collects (a test
file for JavaScript, TypeScript, Ruby and PHP; a package for Go; a Cargo target
for Rust; a test target for Swift), runs each unit alone under coverage, and makes a candidate of any
source file a green unit executed and can land a test for (beside its tests,
or for Rust in the source itself). This page records
what that pass did on real third-party repositories. Every number below is what
the run printed. Nothing here is an estimate.

Every run below was a free dry run, `certify --repo . --dry-run --evidence`,
with no model and no key. Each target was a scratch clone at the commit named.
The binary was built from branch `feat/evidence-pairing` at `22f2719e`. The
runs marked **re-run** used the same branch after its fixes for what the first
runs found (commits `54e33acf` to `bad88e83`). The first results stay on this
page beside them. The
workstation ran Linux with bubblewrap 0.11.1, node 22.23.4, go 1.26.10,
ruby 3.3.8 with rspec-core 3.13.6, PHP 8.5.4 with pcov and phpunit 11.5.50,
and cargo 1.90.0 with `llvm-tools` from the user's rustup toolchain. Every run
also passed `--no-ledger` and a scratch `--cache-db`. Times are wall clock
for the whole dry run, measured with `/usr/bin/time`.

The **substrate** column matters. `jail` is the default bwrap sandbox. Where
a run says `workspace`, the jail run failed for the reason given in its
section, and the same command was run again with `--substrate workspace` on
the scratch clone, where the clone was the isolation boundary.

## Summary

| language | repository | substrate | units run / failed | evidence-paired | name-paired | time |
|---|---|---|---|---|---|---|
| Go | gin-gonic/gin | workspace | 6 / 0 | 19 | 29 | 4.31 s |
| Go | gin-gonic/gin (re-run) | jail | 6 / 0 | 19 | 29 | 42.4 s |
| JavaScript | tj/commander.js | jail | 109 / 4 | 7 | 0 | 19.33 s |
| JavaScript | tj/commander.js | workspace | 109 / 0 | 7 | 0 | 25.08 s |
| JavaScript | expressjs/express | jail | no unit form (mocha) | 0 | 0 | 0.05 s |
| TypeScript | morluto/rea | workspace | 25 / 25 | 0 | 564 | 110.55 s |
| TypeScript | morluto/rea (re-run, vm source maps) | workspace | 25 / 0 | 23 | 564 | 92.7 s |
| TypeScript | morluto/rea (re-run, vm source maps, review fixes) | workspace | 25 / 0 | 23 | 564 | 104.5 s |
| TypeScript | morluto/rea (re-run, landing map over the whole repository) | workspace | 25 / 0 | 238 | 564 | 104.9 s |
| Ruby | ku1ik/rainbow | workspace | 11 / 4 | 10 | 0 | 2.50 s |
| PHP | webmozart/assert | jail | 2 / 0 | 1 | 1 | 1.53 s |
| Rust | indexmap-rs/indexmap | workspace | 5 / 0 | 0 | 2 | 12.88 s |
| Rust | indexmap-rs/indexmap (re-run) | jail | 5 / 5 (coverage unavailable) | 0 | 2 | 9.50 s |
| Swift | taplin/Lariat | workspace | 5 / 0 | 0 | 9 | 14.3 s |

## Go: gin-gonic/gin

- Commit `34dac209ffb6ef85cc78c5d217bbb7ad001d68fd`.
- Command: `corral certify --repo . --substrate workspace --dry-run --evidence -- go test ./...`
- **Jail run:** the unit listing failed with
  `go: listing the test units of `go test ./...` exited 127 … exec: go: not found`.
  On this workstation `go` is installed under the home directory
  (`~/sdk/go`). The jail binds the toolchain of each interpreter its command
  names, and for the listing command it found only the words of the `sh -c`
  prelude (`printf`, `pwd`), not `go`. So the listing ran with no Go on its
  PATH. The scan stayed name-paired and printed that reason.
- **Workspace run:** 6 units listed, 6 run, 0 failed; +19 candidates.
- **Jail re-run** (commit `54e33acf`). The jail now binds the program the
  prelude runs through `exec "$@"`, and the quoted interpreter in each unit's
  coverage command. Before that fix, the unit runs failed next with
  `sh: 1: go: not found`. The result now matches the workspace run (the time
  includes `go mod vendor` in the sandbox):

```
  units: running 6 of 6 listed test unit(s) alone under coverage, 8 at a time, within 15m0s for the whole pass…
  units: 6 run, 0 failed (8 at a time)
  widened by evidence: +19 candidate(s); re-ranked by size-only under the same bound, auditing 25 of 48 candidate(s)
  131 file(s) walked; 48 candidate(s); 25 job(s); 106 file(s) excluded from the audit
  evidence-paired 19 · name-paired 29 · uncovered 0 · import-only 0
```

The workspace run's output:

```
  units: running 6 of 6 listed test unit(s) alone under coverage, 1 at a time, within 15m0s for the whole pass…
  units: 6 run, 0 failed (1 at a time)
  widened by evidence: +19 candidate(s); re-ranked by size-only under the same bound, auditing 25 of 48 candidate(s)
  131 file(s) walked; 48 candidate(s); 25 job(s); 106 file(s) excluded from the audit
  evidence-paired 19 · name-paired 29 · uncovered 0 · import-only 0
```

The 19 files evidence pairing added are `binding/{bson,form,header,plain,protobuf,query,uri}.go`
(landing beside `binding/binding_msgpack_test.go`) and
`render/{bson,data,html,json,msgpack,pdf,protobuf,redirect,text,toml,xml,yaml}.go`
(landing beside `render/reader_test.go`). Each one is executed by its own
package's unit. `render/json.go`, `render/html.go` and `binding/form.go`
reached the 25-file audit bound.

## JavaScript: tj/commander.js

- Commit `ba6d13ddb4243e5913367734f8c159089ffe7834`; `npm ci` before the run.
- Command: `corral certify --repo . --dry-run --evidence -- node --test`
- **Jail run:** 109 units listed and run, 4 failed (`run failed: exit 1`):
  `tests/command.default.test.js`, `tests/command.executableSubcommand.lookup.test.js`,
  `tests/command.executableSubcommand.signals.test.js` and
  `tests/command.exitOverride.test.js`. Each of those files passes when run
  alone on the host (`node --test <file>`), and all four ran green in the
  workspace run below. So they fail only inside the jail. Their output was not
  shown on the scan line.
- **Jail re-run** (commit `bad88e83`): the same 4 units failed, and each line
  now carries the tail of what the unit printed. The tails show stack frames
  from spawned child processes (`ChildProcess.exithandler`, the CJS module
  loader) and, in `command.executableSubcommand.signals.test.js`, the
  assertion `null !== 42` on a child's exit code. The other numbers were
  unchanged: 109 run, 7 promoted, 19.15 s.

```
  units: running 109 of 109 listed test unit(s) alone under coverage, 8 at a time, within 15m0s for the whole pass…
  units: 109 run, 4 failed (8 at a time)
  widened by evidence: +7 candidate(s); re-ranked by size-only under the same bound, auditing 7 of 7 candidate(s)
  219 file(s) walked; 7 candidate(s); 7 job(s); 212 file(s) excluded from the audit
  evidence-paired 7 · name-paired 0 · uncovered 0 · import-only 0 — unit evidence is partial: 4 of 109 unit(s) contributed none
```

commander's tests are named after behaviour (`tests/command.help.test.js`,
`tests/options.implies.test.js`), so name pairing pairs none of its sources.
Evidence pairing added all seven: `lib/command.js` (105 covering units),
`lib/option.js` (84), `lib/argument.js` (50), `lib/help.js` (49),
`lib/error.js` (30), `lib/suggestSimilar.js` (10) and `index.js` (2).

- **Workspace run** (same command, `--substrate workspace`): 109 run,
  0 failed, the same 7 files promoted, 25.08 s.

## JavaScript: expressjs/express

- Commit `a3714473feb3d2908add734d340e7755fd85e0a3`; `npm install` before the run, since the repository has no lockfile.
- Command: `corral certify --repo . --dry-run --evidence -- node ./node_modules/mocha/bin/mocha.js --require test/support/env --check-leaks test/ test/acceptance/`
- No unit pass ran. express uses mocha, and mocha has no one-file run: it adds
  its configured spec list to the files named on its command line. The runner
  table's mocha row therefore has no unit form, and the scan says so:

```
  units: javascript: `node ./node_modules/mocha/bin/mocha.js --require test/support/env --check-leaks test/ test/acceptance/` has no one-unit form corral can list and run, so no unit evidence
  213 file(s) walked; 0 candidate(s); 0 job(s); 213 file(s) excluded from the audit
  evidence-paired 0 · name-paired 0 · uncovered 0 · import-only 0 — pairing-only candidacy (no selection evidence: javascript: `node ./node_modules/mocha/bin/mocha.js …` has no one-unit form corral can list and run, so no unit evidence)
```

## TypeScript: morluto/rea

- Commit `87a5be3000b7cf4c3038277a7e809319c13cb2cd`; `npm ci` and
  `npm run test:prepare` before the run. The repository's `engines` field
  accepts node 22.23.4, the node installed here.
- Command: `corral certify --repo . --path src --substrate workspace --dry-run --evidence -- node ./node_modules/vitest/vitest.mjs run tests/composition`
  (vitest 5.0.3). The command is scoped to `tests/composition`, the directory
  where an authored test for `src/application/reverse/ReverseEngineeringService.ts`
  would land. The whole suite has 2,186 test files (`vitest list --filesOnly
  --json` on the clone).
- **Without `--path src`**, the scan spans Python and TypeScript, and an
  explicit test command is refused for a multi-language scan (exit 2).
- **Jail run** (with `--path src`): the jail could not be prepared:
  `repo has more than 64 MiB of text — too large to seed the jail workspace`.
  The checkout includes a 46 MB `dist/` produced by `test:prepare`.
- **Workspace run:** 25 units listed and run, **25 failed**. Every failure was
  `unparseable: … coverage report has a header but no file entries`, and each
  one listed the files its coverage reducer could not count. vitest executes
  transformed code under each source file's URL. For example,
  `src/application/reverse/ReverseEngineeringService.ts` was reported 9 times as
  `V8 ran 111533 characters under its URL and the file on disk has 41460 (transformed code, or a file changed since it ran)`.
  The JavaScript reporter refuses to count such a file, so no unit produced
  evidence:

```
  units: running 25 of 25 listed test unit(s) alone under coverage, 1 at a time, within 15m0s for the whole pass…
  units: 25 run, 25 failed (1 at a time)
  2812 file(s) walked; 564 candidate(s); 25 job(s); 2787 file(s) excluded from the audit
  evidence-paired 0 · name-paired 564 · uncovered 0 · import-only 0 — pairing-only candidacy (no selection evidence: no unit of 25 contributed evidence)
```

`ReverseEngineeringService.ts` was **not** evidence-paired. The scan's output
was 1.4 MB, because each failed unit's line carries its full list of uncounted
files.

- **Re-run** (commit `bad88e83`, same command, workspace): the same 25 of 25
  units failed. Each line now gives a count, for example
  `392 file(s) measured and not counted (listed in --dry-run --json)`, and
  the full lists are in the `--dry-run --json` inventory's `units` field. The
  scan output was 18,129 bytes; the first run's was 1,422,138. 1 m 51.9 s.
- Remapping vitest's transformed ranges through Node's own source-map cache
  (`--enable-source-maps`) was tried and does not work. On node 22.23.4 the
  coverage files' `source-map-cache` held only `node_modules` files Node
  loaded itself, never a project source. vitest 5.0.3 runs each project module
  through `vm.runInThisContext`, and Node did not cache a map for code compiled
  that way, even with an inline `sourceMappingURL`; a minimal `vm` script
  showed the same, so remapping through that cache leaves vitest-run files
  uncounted.
- **Re-run with corral's vm source-map preload** (founder's choice, commit
  `8d8c664f`). Each JavaScript/TypeScript unit
  run now loads a corral file through `NODE_OPTIONS=--require`, appended to any
  `NODE_OPTIONS` the operator set. The file records the inline source map of
  code evaluated through `node:vm`, and the reducer maps each V8 range through
  `node:module`'s `SourceMap` back onto the original file. Same command,
  workspace substrate:

```
  units: running 25 of 25 listed test unit(s) alone under coverage, 1 at a time, within 15m0s for the whole pass…
  units: 25 run, 0 failed (1 at a time)
  widened by evidence: +23 candidate(s); re-ranked by size-only under the same bound, auditing 25 of 587 candidate(s)
  2812 file(s) walked; 587 candidate(s); 25 job(s); 2787 file(s) excluded from the audit
  evidence-paired 23 · name-paired 564 · uncovered 200 · import-only 0
    src/application/reverse/ReverseEngineeringService.ts paired by evidence: 1 covering test unit(s), authored test lands beside tests/composition/reverseEngineering.test.ts
```

  `ReverseEngineeringService.ts` is now evidence-paired, landing beside
  `tests/composition/reverseEngineering.test.ts`, and it is among the 25 files
  the bounded audit would grade. The 200 `uncovered` files are files a unit
  loaded where no named function ran under any `tests/composition` unit. That
  is a statement about the command this run was scoped to, not about the whole
  suite. The output was 10,703 bytes; 1 m 32.7 s.
- **Re-run after the review's fixes** (commits `56c81ac7` to `e56612cc`), same
  command:

```
  units: running 25 of 25 listed test unit(s) alone under coverage, 1 at a time, within 15m0s for the whole pass…
  units: 25 run, 0 failed (1 at a time)
  widened by evidence: +23 candidate(s); re-ranked by size-only under the same bound, auditing 25 of 587 candidate(s)
  2812 file(s) walked; 587 candidate(s); 25 job(s); 2787 file(s) excluded from the audit
  evidence-paired 23 · name-paired 564 · uncovered 0 · import-only 200
    src/application/reverse/ReverseEngineeringService.ts paired by evidence: 1 covering test unit(s), authored test lands beside tests/composition/reverseEngineering.test.ts
```

  The previous run's "uncovered 200" was wrong. A unit had loaded every one of
  those files, and only their functions had not run, so they are import-only,
  the finding for that shape (`9515bf9e`). A unit pass that does find a file
  no unit loaded calls it `uncovered — no test unit this command runs executes
  this file`, scoped to the command's units. Python's whole-suite wording is
  kept for Python. On an intermediate run, `src/wasm/WasmGlueAdapter.ts` was
  disclosed as uncounted ("its source map points past the file on disk"). It
  holds a literal U+2028 in a string, and its map's lines are ECMAScript lines.
  Since `e56612cc` it is read that way, and no unit reports an uncounted file.
  The output was 10,717 bytes; 1 m 44.5 s.
- **Every run above under-counted** (fixed in `d812b60a`). The workspace
  substrate's landing map was built from the files inside `--path`, so a
  unit's test outside the scope did not exist as a landing. Under `--path src`
  only the `tests/composition` files some source had already name-paired were
  present. With `--path src/application/reverse`, all 25 units ran green and
  nothing was paired. The map now covers the whole repository, and the same
  command reads:

```
  units: 25 run, 0 failed (1 at a time)
  widened by evidence: +238 candidate(s); re-ranked by size-only under the same bound, auditing 25 of 802 candidate(s)
  2812 file(s) walked; 802 candidate(s); 25 job(s); 2787 file(s) excluded from the audit
  evidence-paired 238 · name-paired 564 · uncovered 0 · import-only 200
```

  `ReverseEngineeringService.ts` now has 8 covering units and lands beside
  `tests/composition/reverseEngineeringEdgeCases.test.ts`. That landing is
  the same under `--path src`, `--path src/application` and
  `--path src/application/reverse` (each with `--all`, reusing the one cached
  unit pass). It is no longer among the 25 files the size-ranked bound picks
  under `--path src`. The output was 11,155 bytes; 1 m 44.9 s.
- **Jail re-run** with `dist/` moved out of the clone: the jail still could not
  be prepared (`more than 64 MiB of text`).

### vitest and jest on the runner fixtures

These were measured beside the REA re-run, with the same preload, on scratch
repositories built from the runner-table fixture suites
(`internal/lang/testdata/runners/src`) with the real runners installed.

- **jest 30.5.2**, `node ./node_modules/jest/bin/jest.js jest`, with one jest
  unit that requires `lib/one.js`. Before the preload, in both the jail and the
  workspace, all 3 units read `unparseable … (the reducer disclosed N file(s)
  it could not count)`. With it, 3 run, 0 failed, and `lib/one.js` is paired
  by evidence (1 covering unit, landing beside `jest/c.jest.test.js`), on
  both substrates.
- **vitest 3.2.7** (`internal/lang/testdata/coverage/vitest`, a fixture with
  a called file, an imported-but-never-called file and a never-imported one):
  the captured report reads `4 8 lib/calc.ts`, `0 6 lib/dead.ts`, and has no
  line for `lib/unloaded.ts`. That fixture runs with `--pool=threads`. Under
  vitest 3.2.7's default pool, `forks`, the run wrote one V8 coverage file
  (the main process's), and no fixture source was in it, so a forks-pool
  vitest 3.2.7 suite gives no unit evidence with or without the preload.
  REA's composition tests run under `threads`. A forks-pool unit now says so
  on its line. On the runner fixture's vitest units, run in the jail under the
  default pool, each read `no worker coverage: the run's V8 coverage named no
  project file, which is what vitest's forks pool gives (measured on vitest
  3.2.7); run with --pool=threads`. The vitest row of the language-support
  page states the condition.
- **Correction, 2026-10-27: that line was not the whole of it.** A forks-pool
  unit whose test spawned a subprocess, or whose configuration the main
  process imported, did name project files: the ones those processes wrote,
  never the worker's. Such a unit passed as clean evidence. On REA (vitest
  5.0.3, a copy holding only these three test files, the jail, 3 workers),
  `hopperClient.protocol.test.ts`, `ciQualification.test.ts` and
  `ghidraEndpointLifetime.test.ts` executed 1, 4 and 13 source files under
  the forks pool their projects configure, and 40, 11 and 59 under
  `--pool=threads` (n=3 for threads, n=1 for forks). The unit evidence pass
  now runs every vitest unit with `--pool=threads` itself (the row's
  `EvidenceArgs`; grading is unchanged), and a unit that is red that way is
  reported with no evidence, naming the flag, rather than graded on partial
  evidence. The no-worker-coverage line above is what a unit reads when even
  that names no project file.
- After the review's fixes, jest (3 run, 0 failed, `lib/one.js` promoted, jail
  and workspace) and commander.js in the jail (109 run, 4 failed, 7 promoted)
  were re-run, with the same results.

## Ruby: ku1ik/rainbow

- Commit `c6fcabf39c2475dbdb219c23c24a1d8c9dbd4a28`. rainbow was chosen
  because it has no runtime dependencies and its spec helper needs only
  rspec, which this workstation has. rubocop, the sweep's Ruby repository,
  needs gems that are not installed here.
- Command: `corral certify --repo . --substrate workspace --dry-run --evidence -- ruby -S rspec`
- **Jail run:** the listing failed with `can't find gem rspec-core (>= 0.a) with executable rspec`.
  rspec-core is installed under `~/.local/share/gem`, which the jail does not
  bind. AGENTS.md asks for test frameworks under `/usr`.
- **Workspace run:** 11 units, 4 failed (`run failed: exit 1`). Run alone on
  the host, those spec files fail too. For example,
  `spec/unit/color_spec.rb` raises
  `uninitialized constant Rainbow::Color::X11Named::X11ColorNames`, because
  it depends on another spec file loading first. Their coverage was not used:

```
  units: running 11 of 11 listed test unit(s) alone under coverage, 1 at a time, within 15m0s for the whole pass…
  units: 11 run, 4 failed (1 at a time)
    spec/integration/rainbow_spec.rb: run failed: exit 1
    spec/unit/color_spec.rb: run failed: exit 1
    spec/unit/null_presenter_spec.rb: run failed: exit 1
    spec/unit/string_utils_spec.rb: run failed: exit 1
  widened by evidence: +10 candidate(s); re-ranked by size-only under the same bound, auditing 10 of 10 candidate(s)
  35 file(s) walked; 10 candidate(s); 10 job(s); 25 file(s) excluded from the audit
  evidence-paired 10 · name-paired 0 · uncovered 0 · import-only 0 — unit evidence is partial: 4 of 11 unit(s) contributed none
```

rainbow's specs live under `spec/unit/` and `spec/integration/`, a layout the
Ruby naming rule does not mirror, so name pairing pairs none of its 11 sources.
Evidence pairing added 10. Among them, `lib/rainbow/ext/string.rb` and
`lib/rainbow/refinement.rb` are executed only by integration specs.

## PHP: webmozart/assert

- Commit `2ccb7c2e821038c03a3e6e1700c570c158c55f70`;
  `composer --working-dir=tools/phpunit install` before the run (the project
  keeps phpunit under `tools/phpunit`).
- Command: `corral certify --repo . --dry-run --evidence -- php tools/phpunit/vendor/bin/phpunit`
- **Jail run:** 2 units, 0 failed; +1 candidate.

```
  units: running 2 of 2 listed test unit(s) alone under coverage, 8 at a time, within 15m0s for the whole pass…
  units: 2 run, 0 failed (8 at a time)
  widened by evidence: +1 candidate(s); re-ranked by size-only under the same bound, auditing 2 of 2 candidate(s)
  242 file(s) walked; 2 candidate(s); 2 job(s); 240 file(s) excluded from the audit
  evidence-paired 1 · name-paired 1 · uncovered 0 · import-only 0
```

The file evidence pairing added is `src/Mixin.php` (2 covering units, landing
beside `tests/AssertTest.php`).

## Rust: indexmap-rs/indexmap

- Commit `41a870887c4c77adf665886e63df08f406bfe37a`. indexmap was chosen
  because it is a pure-Rust crate with integration tests in `tests/` and two
  sources whose tests sit in separate files (`src/map.rs` declares
  `mod tests;` → `src/map/tests.rs`, and `src/set.rs` likewise). A Rust source
  is auditable only when its test lands in a separate file. The first
  candidate tried, `dtolnay/semver` (`280ebcb6`), has none. All 13 of its
  sources are excluded as `test-landing-not-built` before pairing, so it gives
  the unit pass nothing to run for (its scan printed no `units:` line). On the
  re-run (commit `65f13a47`) its summary line says why:
  `pairing-only candidacy (no selection evidence: no source file can be audited yet (13 rust source(s) test landing not built), so no evidence pass ran)`.
- Command: `corral certify --repo . --substrate workspace --dry-run --evidence -- cargo test`
- **Jail run:** the listing failed with `exec: cargo: not found`, for the same
  reason as Go: `cargo` lives in `~/.cargo/bin`. A second jail run named
  the system toolchain's `/usr/local/cargo/bin/cargo`, and its listing failed
  with ``could not execute process `rustc -vV` ``. The system toolchain also
  has no `llvm-tools`.
- **Jail re-run after `54e33acf`** (8.15 s): the listing ran. The jail now
  binds the program behind the prelude, and it reads cargo's listing even
  though cargo's progress lines share the jail's one output stream. All 5
  units then failed with the instrument's reason. The toolchain the jail
  resolved (`/usr/local/rustup/toolchains/1.92.0-x86_64-unknown-linux-gnu`)
  has no `llvm-tools`. That run's reason ended `install them with  for the
  toolchain the suite builds with`: the remedy was missing because the shell
  executed the backquoted command.
- **Jail re-run after `9aa2be49`** (binary at `f9ee65b0`, 9.50 s): 5 run,
  5 failed, each with the remedy printed as text:

```
  units: running 5 of 5 listed test unit(s) alone under coverage, 8 at a time, within 15m0s for the whole pass…
  units: 5 run, 5 failed (8 at a time)
    indexmap/lib: coverage unavailable: llvm-profdata and llvm-cov are in neither the toolchain's llvm-tools (/usr/local/rustup/toolchains/1.92.0-x86_64-unknown-linux-gnu/lib/rustlib/x86_64-unknown-linux-gnu/bin) nor PATH: install them with 'rustup component add llvm-tools' for the toolchain the suite builds with
  evidence-paired 0 · name-paired 2 · uncovered 0 · import-only 0 — pairing-only candidacy (no selection evidence: no unit of 5 contributed evidence)
```

  (The other four units' lines are the same reason.) A workspace run against
  the same system toolchain, through
  `RUSTUP_HOME=/usr/local/rustup` and `/usr/local/cargo/bin/cargo test`, also
  printed the remedy for all 5 units. Listed before and after that run, the
  toolchain's `lib/rustlib/x86_64-unknown-linux-gnu/bin` held the same four
  entries: `gcc-ld`, `rust-lld`, `rust-objcopy` and `wasm-component-ld`.
- **Workspace run:** 5 units (`indexmap/lib`, `indexmap/test:equivalent_trait`,
  `indexmap/test:macros_full_path`, `indexmap/test:quick`,
  `indexmap/test:tests`), 0 failed. Each unit's coverage carried real
  per-file line counts. For example, `test:quick` executed 13 files under
  `src/`, including `src/inner/extract.rs` (62 of 62 executable lines).

```
  units: running 5 of 5 listed test unit(s) alone under coverage, 1 at a time, within 15m0s for the whole pass…
  units: 5 run, 0 failed (1 at a time)
  47 file(s) walked; 2 candidate(s); 2 job(s); 45 file(s) excluded from the audit
  evidence-paired 0 · name-paired 2 · uncovered 0 · import-only 0
```

No file was promoted. The 28 sources without a separate test file are excluded
as `test-landing-not-built` before pairing, so the evidence never reaches
them. That holds even for `src/inner/extract.rs`, which `test:quick` executed
in full and whose integration-test landing (`tests/quick.rs`) exists. The two
auditable files were already name-paired. Promoting such a file on unit
evidence is not built. `certify --local --repo-dir . --code src/inner/extract.rs`
refuses the file before any spend, because the authored test's landing is
derived from the source and lands on the source itself. A promoted file would
therefore be listed by the scan and then refused by the audit.

**Since 2026-11-24 (reposcan generation 54) this has changed, and this page
has no run of it yet.** A Rust source whose tests are inline, or that
declares no test module, is no longer excluded before pairing: corral's
authored test is appended to the source itself, as a `corral_tests` module
added to the code each run writes, and a mutant that edits the file's own
test code (a test module or test item at any depth) is not graded; a file
where the parse set code aside where tests could sit is refused before any
spend (`own-tests-unreadable`). A source with an inline test module pairs to
itself by name; one with no test module, such as `src/inner/extract.rs`
above, is a no-paired-test file that a unit executing it adds to the audit,
and its authored test is appended to it (the scan says "authored test is
appended to the file itself", not "beside" `tests/quick.rs`). Its
developer's test is the file itself when it has an inline test module, and
none when it has none. Only a test module declared outside the repository,
and a build without cgo, are still refused. The numbers above are from
before it. A free dry run of indexmap at 41a8708 with it (2026-11-24, cargo
1.90.0, `corral certify --repo . --substrate workspace --dry-run --evidence
-- cargo test`, no model call) ran 5 units with 0 failed, widened the audit
by evidence from 7 to 19 candidates, and printed `src/inner/extract.rs
paired by evidence: 1 covering test unit(s), authored test is appended to
the file itself`. The appended block was run by the real `cargo test` and
`cargo nextest` on fixtures only (`scripts/capture-runner-fixtures.sh`, the
inline section); no audit with models has been run on such a file.

## Swift: taplin/Lariat

- Commit `be0c5fdc9e046b529bff2b588bf4cc2c32a2ff8a`. This run is not from the
  binary and workstation named at the top of this page: corral was built from
  branch `feat/swift-lang` at `e6d7cfe0` and run on 2026-11-19 in a Docker
  container (Ubuntu 24.04, Swift 6.3.2) with the network off, on one 32-core
  machine.
  It passed neither `--no-ledger` nor `--cache-db` (a dry run writes no
  entry; HOME and every state path pointed into the scratch directory), and
  was timed with bash's `time`.
- Command: `corral certify --repo . --dry-run --evidence --substrate workspace -- swift test`
- **Jail run:** not possible: corral's sandbox does not run Swift, and the
  container has no bwrap. The `e6d7cfe0` binary stopped at the sandbox with
  advice to install bubblewrap or use `--jail container`, neither of which
  runs Swift. With the change that followed (`62cdcb60`) the same run prints
  Swift's own refusal instead, which names `--substrate workspace`.
- **Workspace run:** 5 units, the package's 5 test targets, 0 failed: 1 m 17.8 s
  for the first coverage build, 14.3 s on a re-run with `--no-selection-cache`.

```
  units: running 5 of 5 listed test unit(s) alone under coverage, 1 at a time, within 15m0s for the whole pass…
  units: 5 run, 0 failed (1 at a time)
  selection: grading each swift file by the test units its evidence says execute it (5 of 5 unit(s) reported)
  173 file(s) walked; 9 candidate(s); 9 job(s); 164 file(s) excluded from the audit
  evidence-paired 0 · name-paired 9 · uncovered 0 · import-only 0
```

No file was promoted. `corral tests map` over the same evidence shows the
units executing 40 files under `Sources/LassoParser`, one of them paired by
name. A Swift unit is a test target, and which of its files an authored test
for a source would go in is not built, so none of them was added. That line
printed a bare 0. corral now says why on it (the same command re-run with
that change, 12.2 s with `--no-selection-cache`):

```
  evidence-paired 0 · name-paired 9 · uncovered 0 · import-only 0 — Swift: adding a file with no paired test by evidence is not built, so a file a test executes but no name pairs is not audited (see the language-support page)
```

The files themselves are now recorded as `evidence-pairing-not-built` rather
than `no-paired-test`: the same command with `--json`, on a binary with that
change (`143f4b98`'s code), lists 55 files under that reason and 4 under
`no-paired-test`.

## Swift: vapor/vapor

- Commit `e4a5b705`. Like the Lariat run, this is not from the binary and
  workstation named at the top of this page: corral was built from branch
  `feat/swift-evidence-promotion` (on `572bf7fb`) and run on 2026-11-21 in a
  Docker container with Swift 6.4.2 (vapor's manifest needs tools version
  6.4), on one 32-core machine, with the network on and `.build` already
  warm from one plain `swift test`. HOME and every state path pointed into
  a scratch directory. It was not timed.
- Command: `corral certify --repo . --substrate workspace --dry-run --evidence --top 3 <seats> -- swift test`
- Before the change, on `572bf7fb`, the units executed 174 files that no
  name paired, and none was added:

```
  units: 3 run, 0 failed (1 at a time)
  evidence-paired 0 · name-paired 1 · uncovered 12 · import-only 0 — Swift: adding a file with no paired test by evidence is not built, so a file a test executes but no name pairs is not audited (see the language-support page)
    swift        208 source file(s): 1 auditable, 207 with no paired test (+55 test file(s))
```

- With it, the same 174 are candidates, and `--top 3` picks three files
  where it had one:

```
  widened by evidence: +174 candidate(s); re-ranked by churn-x-size under the same bound, auditing 3 of 175 candidate(s)
  evidence-paired 174 · name-paired 1 · uncovered 12 · import-only 0
    swift        208 source file(s): 175 auditable, 33 with no paired test (+55 test file(s))
  would audit 3 file(s), in rank order:
    Sources/Vapor/Application.swift (swift) — graded against Tests/VaporTests/ApplicationTests.swift
    Sources/Vapor/Request/Request.swift (swift) — graded by the tests that cover it; a written test lands beside Tests/VaporTests/RequestTests.swift
    Sources/Vapor/HTTP/Headers/HTTPMediaType.swift (swift) — graded by the tests that cover it; a written test lands beside Tests/VaporTests/AddressConfigurationFlagTests.swift
```

(A dry run now says `paired with` where the first file's line says `graded
against`: which tests grade a file is decided on the real run.)

The last line shows the rule's limit: vapor has no `HTTPMediaTypeTests.swift`,
so the file named is the target's first in name order, which tests something
else. The authored test is still a file of its own in `Tests/VaporTests/`.

## Real audit

> **Correction (2026-10-26).** The 0.85 below is not a clean measurement.
> Besides the disabled compile gate it discloses, six of its authored tests
> failed their own type check and were excused by a corral defect (the
> authored-test check could not see a test named only inside TypeScript's
> `sh -c` script), so they were graded by execution alone. The result is
> left as it was run; the clean re-measure is the next section.

One real audit of `src/application/reverse/ReverseEngineeringService.ts`, the file this work was built to reach, on the founder's subscription seats (writer `codex`; mutant generator, critic and goal derivation `claude-code`), `--substrate workspace` on the scratch clone, recorded only to scratch ledgers:

```text
corral certify --repo . --path src/application/reverse --top 1 --substrate workspace --writer-model codex --mutant-model claude-code --critic-model claude-code --derive-model claude-code --ledger <scratch> --cache-db <scratch> -- node ./node_modules/vitest/vitest.mjs run tests/composition
```

- Paired by evidence: 8 covering test units; corral's authored test lands beside `tests/composition/reverseEngineeringEdgeCases.test.ts`.
- `kill rate 0.85 (6 survivor(s), 5 proven missed)`; `95% interval 0.70–0.93 (n=39 distinct)`; reached 16 of 21 symbols, 51 of 177 decision points.
- The per-survivor writer proved 5 of 6 survivors catchable by execution; the sixth's authored test ran soundly and did not kill it, so it stays unproven.
- Graded by the whole collected suite (`no selector for typescript`). The compile gate was disabled for this file and the run said so: corral's pinned TypeScript options (es2022) reject the project's own code (`TS2550: Property 'toSorted' does not exist`), so mutants were graded by execution only (vitest strips types without checking them).
- Cost: `0.6M tokens in / 24.9k out across 15 calls (0.4M cached)`; wall clock 6m21.6s.
- Two earlier attempts ended COULD-NOT-GRADE and are kept here because they found real defects, both fixed on this branch: the file was reported "ungoaled — purely declarative" with no model asked (the goal source was chosen before evidence widened the selection), then the TypeScript pre-check refused a project whose `tsc` lives in `node_modules/.bin`.

Capture: the controller's scratchpad `evidence-proof/fix/rea-audit-b7.out`.

## REA re-measured, and against Stryker (2026-10-26)

Getting the audit above ready to show found five more corral defects, each
by running it, and all fixed before the numbers below were taken:

- **The compile gate checked TypeScript with corral's own options.** Pinned
  `es2022` refused REA's `toSorted`; with target and lib carried over, REA's
  `exactOptionalPropertyTypes` was the next thing missing (TS2411 in a module
  the service imports). The check now extends the project's `tsconfig.json`
  and overrides only what keeps it scoped and emit-free. With it the gate
  stays on for REA and rejects the mutants that do not type-check (2 and 5
  in the two runs below).
- **An authored test with a type error was excused.** The gate's "does the
  unmodified source fail too?" re-run removed the test, `tsc` then failed on
  the missing file, and the failure was waived: 6 such tests in the run
  above, and 1 and 2 in the two runs that followed it. A failure the compiler reports against
  the authored test file is now never excused.
- **The proven tests merged into a file that did not parse.** A multi-line
  `import { … } from "…"` was hoisted by its first line only; the together
  check then blamed the tests for "shared state".
- **Proven tests that import different names from one module were kept in
  separate files** (5 of 6 in one run). Plain named imports are now unioned.
- **A failed writer seat's own error was discarded** under `certify --repo`;
  the log could only guess "unreachable, rate-limited, or a server error".

Two runs at the fixed head, same command and seats as above, scratch ledgers
only:

| | run A | run B |
|---|---|---|
| kill rate | 0.79 (30 of 38) | 0.69 (24 of 35) |
| 95% interval | 0.64–0.89 | 0.52–0.81 |
| mutants rejected by the compile gate | 2 | 5 |
| survivors proven catchable | 8 of 8 | 5 of 11 (4 tried and missed; 2 writer calls to `codex` failed) |
| proven tests in one merged file | all 8, passing together | 4 merged, 1 separate (a `type` import, since fixed) |
| cost | 0.9M in / 29.1k out, 21 calls (0.6M cached) | 1.3M in / 34.1k out, 27 calls (1.0M cached) |
| wall clock | 24m53s (21m21s authoring) | 29m24s (26m43s authoring) |

Run A's merged file was then dropped into REA beside its tests: vitest ran
all 8 tests together and passed, and `tsc` under REA's own `tsconfig.json`
reported no error.

**Against REA's own mutation-test set.** corral graded with
`vitest run tests/composition`. REA mutation-tests this file against a
different, hand-picked set: `vitest.reverse-tools.config.ts`, 37 files and
695 tests, 1m14s on unmodified code. (REA's full suite is 1,339 test files and
was still running after 26 minutes on one machine; `vitest related` on the
service did not finish in 15.) Each of run A's 8 proven mutants was applied to
the source and that set run against it: **7 passed all 695 tests**, and 1
(s0/m4) failed 2 of them. So 7 are gaps in the tests REA itself uses to
mutation-test this file, each with a corral test that kills it.

**Against Stryker on the same file and the same 695 tests** (Stryker 10.0.0,
`perTest` coverage, REA's typescript checker):

| | Stryker, REA's config | Stryker, whole file | corral, run A |
|---|---|---|---|
| mutants on this file | 417 (REA's selected ranges) | 966 | 40 |
| did not compile | 197 | 400 | 2, rejected by the gate |
| survived | 65 | 166 | 8 |
| survivors with a test that kills them | none written | none written | 8 |
| score | 67.27% | 68.55% | 0.79 |
| wall clock | 46m01s, concurrency 2, over 9 files (830 mutants) | 30m43s, concurrency 6 | 24m53s, 6 trees |

Where whole-file Stryker stands on the lines of corral's 7 gaps:

- 2 (s0/m15, lines 597–599; s4/m1, line 322): every Stryker mutant there
  that compiled was killed.
- 3 (s0/m8, 774–776; s0/m18, 675; s5/m2, 135–138): every Stryker mutant
  there failed to compile (9, 4 and 3), so Stryker says nothing about those
  lines.
- 2 (s0/m13, 607–608; s6/m1, 1015–1016): Stryker also has a survivor there.

What this does not show: Stryker's 166 survivors were not triaged, so how many
are real gaps and how many are equivalent mutants is not known, and corral
says nothing about most of them. This is one file in one repository, across
two corral runs whose kill rates differ by 0.10 with overlapping intervals.

Captures: the controller's scratchpad `evidence-proof/r27/` (`run-A.out`,
`run-B.out`, `survivor-check.json`, `stryker/rea-config.out`,
`stryker/wholefile.out` and their JSON reports).

## How the pass runs units, and REA's full map (2026-10-28)

Three changes to how the pass runs its units, each measured on a shared
24-core workstation, n=1 per run, with each run's load given:

- **vitest units run with `--pool=threads`,** replacing any `--pool` the
  operator wrote (see the correction above). Grading still runs the
  operator's command. The units line names the change once per pass. REA's
  full map (2,186 units, the jail, 8 workers) went from 763 units with
  evidence under forks to 1,640 under threads. A unit that is red under
  threads has no evidence and is selected for every file. All 154 units of
  REA's `cli-boundary` project are in that state, because its
  `execArgv: --max-old-space-size=384` is refused by a worker thread.
- **One seed per pass, and one overlay per dependency directory,** on a bwrap
  with `--tmp-overlay`. Before this, every unit got its own copy of the tree
  and 381 read-only binds for REA's `node_modules`. The same map took 36m54s
  before (load mean 10.0), and 29m22s and 30m45s after (load means 10.4 and
  11.2). One unit, `dependencyInstall.test.ts`, went from red to green,
  because the overlay shows `node_modules/.package-lock.json`, which the
  per-entry binds did not mount. Cache directories inside `node_modules`
  (`.vite`, `.cache`: every dot-directory that is not a symlink, except
  `.bin` and `.pnpm`) still start empty on every run. Where the bwrap or a
  dependency directory's filesystem cannot overlay, the old mounts are used,
  and the units line or the deps line says so. **The dependency overlay is
  not specific to this pass:** the baseline and every graded mutant run on
  such a bwrap mount `node_modules` the same way, so they too see its
  top-level dot-files and `.pnpm` store (so, read from the code and not yet
  run on a pnpm project, a package pnpm did not hoist now resolves), can write an existing dependency file for the rest
  of the run (it was EROFS), and follow a top-level symlink that leaves
  `node_modules` (an npm-workspace link such as
  `node_modules/pkg -> ../packages/pkg`, which the per-entry binds left
  out) to the workspace's copy of its target. That can move a verdict;
  `dependencyInstall.test.ts` is the measured case (in this pass). It is
  kept on purpose, because the jail should see the dependency tree the host
  has. (This bullet first read as if the overlay were the evidence pass's
  alone.)
- **Go units share one `GOCACHE` per pass and run with `-count=1`,** so a
  cached test result is never replayed as a run. Over corral's own map (99
  units, 8 workers), two runs took 60 s and 90 s (load means 9.0 and
  14.1) with edges identical to the build before the change. That build's
  run on the same copy took 480 s, but at a load mean of 93.3, so it is not
  a clean measure of the gain.

Reasons and rejected alternatives are in
[`docs/design/test-selection.md`](../design/test-selection.md#evidence-pass-mechanics),
including vitest's transform cache, which was measured slower on REA and
dropped.
