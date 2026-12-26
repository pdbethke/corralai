<!-- SPDX-License-Identifier: Elastic-2.0 -->

# Changelog

Notable changes to corral. Format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/);
versions are [semantic](https://semver.org/), and pre-1.0 means the CLI surface can
still move between minor versions.

Entries describe what changed for someone *using* the tool. For the full commit
history of any release, `git log v0.3.4..v0.3.5`.

## [Unreleased]

### Fixed

- **Rust: proven tests that import the same name in differently written `use` lines are handed back as a block that compiles.** corral merges a file's proven tests into one `corral_tests` block and removed an import only when two lines were identical, so `use super::GlobSet;` beside `use super::{Candidate, GlobSet};` stayed as both, which rustc refuses (E0252). Found auditing ripgrep's `crates/globset/src/lib.rs` at `496a9db8`: each of its 7 tests was proven on its own, and the merged block did not compile, which the run said. Each name is now imported once, and a group over several lines is read as the one import it is. A name two tests import from different paths (`std::fmt::Result` and `std::io::Result`), and an import with a block comment inside it, are not merged: that test is handed back as a block of its own, with the reason.
- **One-time cache miss.** `reposcan.VerdictGeneration` is now 73, because a cached verdict can hold such a block.

## [v1.0.0-rc.40] — 2026-12-22

### Fixed

- **A dry run says which test each file is paired with, not that it is "graded against" it.** Which tests grade a file is decided on the real run: the tests its coverage shows executing it, or the whole suite when there is no such evidence (a mocha suite, which corral cannot run one file of, always grades by the whole suite). The paired test alone grades only a file no test executes. On expressjs/express with a `--tests` map, the dry run said `lib/response.js (javascript) — graded against test/res.send.js` while every mutant of that file would have been graded by the whole suite. The line now reads `— paired with test/res.send.js`.
- **A test command whose filter skips the test corral wrote is now reported as that.** Under `go test -run Unit ./...` or `pytest -m unit`, corral's own test could be left out by the filter, pass on every mutant because it never ran, and be reported as a test that ran and proved nothing. corral checked that the command reached the file by planting invalid source there, which breaks the build whatever the filter says. When a test corral wrote kills nothing, corral now makes that same test fail on purpose and runs your command again in place of the old check: if the run still passes, the test never ran, and the file is `[TEST UNSOUND]` with the command named as the cause. It works in every language corral audits; a Rust test placed inside the source file keeps its own check. Two limits: the filter is found after the test is written, not before the model spend, and a test corral cannot safely make fail (an `xfail`, `todo` or `pending` one, for example) keeps the old check, with a line in the log saying so. Files graded by an earlier version are graded again once (CR-20261214-14).
- **On `--substrate workspace`, a background process a test command leaves behind is killed when the command ends.** Only a timed-out run's processes were killed; a command that exited on its own left its watcher or server running in the checkout every later mutant is graded in. A process that moved to a process group of its own is not reached once its parent has exited.
- **On `--substrate workspace`, a checkout that could not be put back after a timed-out run is no longer read as a timeout.** The run's result still matched "timed out", so a mutant could be credited as a kill, or a baseline reported as slow, in a tree that no longer held the code under audit. The failed restore is now the result, and the file's run stops on it.
- **jest shares no cache for a ts-jest project that sits below the repository root.** The check for ts-jest read `package.json` and `node_modules/ts-jest` at the root only, so a project under `web/` or `packages/app/` that the command points jest at shared a cache ts-jest's keys make unsafe. It now reads every directory the command names and each directory above it. (On ts-jest 29.4.0 the review could not make this mis-grade a mutant; the refusal is the rule either way.)
- **On `--substrate workspace`, a restored file gets its mode back with its bytes.** A suite that deleted or replaced a file corral had overlaid left it restored as `0600`, so a `0755` script came back unexecutable. And a file corral could not write (`0444`) is no longer reported as a tree that could not be put back, when nothing in it had changed; the run still fails, saying the file could not be written.
- **An unrecognised `MODEL_BACKEND` is refused.** `MODEL_BACKEND=OpenRouter`, `open-router` or `lmstudio` matched nothing and was ignored without a word, so a seat believed pinned to a gateway went to the vendor its name gives. The value is one of `ollama`, `openai`, `openrouter`, `gemini`, `anthropic` (alias `claude`), spelled exactly so; anything else stops the run before any spend.
- **`corral ledger retract` can retract an entry again after its retraction was undone.** Retracting a retraction brings the entry back, and a further retraction of it was refused as "already retracted". The check now asks the same rule every reader uses.
- **A ledger entry is always written inside the ledger directory.** An entry's file name was built from the scan's commit, a retraction's target or a checkpoint's head as given, so `--commit ../../../../x` wrote the entry outside the directory. Each part of the name now holds only letters, digits, `_` and `-`; the entry itself records what it was given.
- **`corral ledger append` refuses an adjudication or a retraction that names an entry the ledger does not hold.** Appending re-links an entry to the ledger's head, which gives it a new hash. A review carried from another ledger therefore arrived under a new hash, and its adjudication, appended next, still named the old one: the append succeeded, the ledger then failed verification, and every later write to it was refused. Such an entry is now refused before it is written and the ledger stays as it was. The refusal says what to do: make the ruling against the review's hash in this ledger, with `corral review adjudicate` or `corral ledger retract` on this directory (CR-20261214-22).
- **A ledger entry written by a machine whose clock is behind no longer breaks the chain.** Readers order a ledger by each entry's placement time, which was the writing machine's clock. An entry placed by a clock behind the one that wrote the head (two CI runners, a laptop and a server) sorted before the entry it links to, and from then on the ledger failed verification and every write to it was refused. An entry is now always placed later than the entry it links to, by one microsecond when the clock says otherwise. A ledger already broken this way is not repaired by this change (CR-20261214-21).
- **Four selection fields now reach the warehouse.** `--push` wrote a file's row without `selection_unreported`, `selection_excluded`, `selection_excluded_red` and `authored_fallback`, which the ledger entry carries, so a row read back from the warehouse did not hash to what was signed. `corral_audits` gains the four columns (added to an existing table on the next push; NULL on rows pushed before) (CR-20261214-20).
- **Under a pinned gateway, one model named on two routes is refused as its own critic or verifier.** With `MODEL_BACKEND=openrouter`, a writer `anthropic/claude-sonnet-5` and a critic `claude-code:claude-sonnet-5` were accepted as two different models, because the gateway's id keeps the `anthropic/` in front; without the gateway the same pair was already refused. The rule now compares the model's name without the route in front of it. Two different models that two publishers gave the same name (`a/llama-3`, `b/llama-3`) are refused as one too (CR-20261214-16).
- **A runner's name used as an argument no longer selects that runner.** A test command was matched to a runner by the runner's word anywhere in it, so `make pytest`, `tox -e pytest`, `python -m unittest discover -s tests/pytest`, `cargo test -p nextest` and `npx vitest run packages/jest` were each read as the named runner and had its flags added: `make pytest` then failed with `No rule to make target 'E'`. The word now counts only where a program's name stands: first in the command, or behind a launcher corral reads (`env`, `npx`, `yarn`, `pnpm exec`, `bundle exec`, `uv run`, `poetry run`, `python -m`, `coverage run -m`, `node`, `php`, `ruby -S`, `docker run <image>`, `timeout`, and the like), or straight after the `--` of a program it does not read (`tox -e py -- pytest`). A command behind a launcher that is not on that list now runs exactly as written, with no stop-at-first-failure or report flag added; that is slower and changes no result. Name the runner with `--runner` to say which one it is (CR-20261214-15).
- **On `--substrate workspace`, the test corral writes no longer takes the name of a file your checkout already has.** The name steps past existing files (`test_calc_corral.py`, then `test_calc_corral1.py`), but on the workspace substrate that check saw no files, so a project with its own `tests/test_calc_corral.py` had it replaced by corral's test while the run lasted: the developer's tests in that file did not run, and the file was put back afterwards. The check now reads the checkout on disk, on both substrates, so the jail and the workspace name the same file (CR-20261214-13).
- **A model call the provider billed and then failed is now in the record.** A goal-derivation call that failed after reporting usage was charged to `--max-tokens` and left out of the scan's recorded cost: 72,000 tokens charged, none recorded. It is now recorded, and so is a `corral review` verifier call that fails the same way. A call that failed without reporting any usage adds nothing, as before (CR-20261214-18).
- **`--max-tokens` no longer lets a run spend without limit on an endpoint that reports no token usage.** Some OpenAI-compatible endpoints leave the usage block out of a reply. Each such call was metered as 0 tokens, so the cap was never reached: 50 calls ran under `--max-tokens 1`. A reply with no token counts is now recorded as `not metered` on any seat, with or without a cap. Under a cap, the run makes no further model call after the first such reply, and the cost line says the cap could not bound the run. That first call is still made, and any call already in flight finishes (CR-20261214-17).
- **`corral review recheck` no longer runs a script from a ledger entry it cannot check.** It read the entry and ran its reproduction script with no check, and under `--substrate workspace` that script runs on your machine: an edited ledger, or an entry someone else appended, had its script run. It now refuses when the ledger does not verify. When your run holds a certify key or was given a root key, it also refuses an entry whose signature it cannot check, and names `CORRALAI_LEDGER_PUBKEY` as the remedy; this is the rule the verdict cache already keeps. A run with no key and no root key still rechecks any entry of an intact ledger (CR-20261214-19).
- **On `--substrate workspace`, the rebuild run that floors every per-mutant time cap no longer replays a stored Go test result.** It was the one workspace command run without `-count=1`, so a second audit with the same `GOCACHE` timed a replay: 38 ms where the first audit measured 5.4 s, and every mutant's cap was floored on that. It now takes the same rewrite as every other workspace command. Not changed: on a re-audit Go still compiles the probe from its build cache, so the floor times the link and the tests and not a mutant's compile (CR-20261214-12).

## [v1.0.0-rc.39] — 2026-12-18

### Changed

- **Breaking: `corral certify <ref> -- <cmd>` runs its check with no network unless you pass `--net`.** The README said the jail's network was off by default, and for this command it was on: the check, which is whatever the commit's own tests do, could reach the internet and your local network. A check that downloads its dependencies (`go test` on a module with a `go.sum` and no `vendor/`, `npm ci`) now fails until you add `--net` before the `--`, and the failure says so. `--net=false` still works and is now the same as leaving it out. `certify --local`, `certify --repo` and `review` are unchanged (CR-20261214-11).

### Fixed

- **The Action's `diff-base` description says what an empty value audits on each event.** It said the input defaults to the PR's base. That holds on a pull request only: a push, a schedule, a manual dispatch or a merge queue has no base branch, so an empty `diff-base` there audits the whole repository, up to 25 files. One section of the reference made the same mistake. What the Action does is unchanged (CR-20261214-09).
- **The docs no longer say `corral doctor` never calls a model.** It makes one small real call when you name `--derive-model`, as its `-h` has said all along; the README and the getting-started page said it never does. Nothing about `doctor` changed (CR-20261214-10).
- **`corral -h` no longer says `corral certify --brain` is the jailed check "and also" a post to a brain.** With `--brain` (or `$CORRAL_BRAIN` set) the check runs directly in your current checkout, on your machine, with your network and environment, and with no jail; `<ref>` and `--net` are not used. The help now says so. What the command does is unchanged.

## [v1.0.0-rc.38] — 2026-12-17

### Changed

- **One-time cache miss.** `reposcan.VerdictGeneration` is now 71 (rc.37 shipped 67): a cached verdict can hold a kill credited to a `--test-timeout` shorter than the mutant's rebuild, a Python survivor a selected test would have killed had it run or a Go test-critic's claim refuted by another package's test, or claim a critic's review that never happened (all under Fixed), so every cached verdict is measured once more.

### Fixed

- **A test-critic that returns nothing is no longer recorded as a completed review.** When every reply from the critic's model was empty and no error was reported, the record said the tests had been reviewed and none flagged. It now says the review is INCOMPLETE, in the report and in the signed entry. A critic that files findings and then ends on an empty reply still counts as having reviewed. The critic is advisory, so no kill rate or status changes (CR-20261214-05).
- **An unsigned retraction can no longer put anything back into a signed record.** An unsigned retraction is honoured because it can only take a number out. It was also honoured when it named a signed retraction, which brought the retracted scan back, or a signed adjudication, which brought back the verdict that one had superseded (a finding went from refuted to confirmed); `corral verify --ledger --pub` reported no problem. Such a retraction is now not in force for every reader of the record (the view, `scans`, the verdict cache, the prior, a push), and `verify` prints `NOT IN FORCE` beside it. Sign the retraction to make it count. A ledger with no signed entries is unchanged: retract, then undo, still works there.
- **`--test-timeout` shorter than a mutant's rebuild no longer turns a slow rebuild into a kill.** A mutant whose run times out is a kill only if the unmutated code, re-run under the same budget, passes. Where a jailed run shares a build cache (Go, cargo, jest), that re-run is a full cache hit and finishes in any budget, while the mutant must rebuild what it changed. A derived cap is floored at three times the run that filled the cache; a cap you set yourself is not, so under a 2 s `--test-timeout` an equivalent mutant of a package that builds in 7.6 s was recorded as killed (`reprobed`). Such a timeout now fails the file's report, saying nothing is inferred and the smallest `--test-timeout` that would be judged, as the same run already did with no cache; a kill whose confirming repeat times out the same way is unmeasured. Not changed: `--substrate workspace` under `--test-timeout` makes no rebuild run, so the same question there is still answered by the unmutated code.
- **pytest: a selected test is no longer swallowed by a plugin option's value.** To run only the tests that execute a file, corral removes the paths your command collects and appends the selected tests. A word after a long option corral does not know was treated as a path to collect whenever it named something in the repository, so `pytest -q --envfile .env.test tests` ran as `pytest -q --envfile <first selected test> <second selected test>`: the first test became the option's value and never ran. On pytest 9.1.1 a mutant the suite kills was graded a survivor, and the row listed both tests as selected. corral cannot tell whether such a word is the option's value or a path, so it now narrows nothing for that command: the file is graded by your whole command and its row says why. Writing the option as `--envfile=.env.test` keeps per-test selection. Fourteen long flags pytest and pytest-cov define as taking no value (`--strict-markers`, `--disable-warnings`, `--no-cov` and others) are known, so `pytest --strict-markers tests` narrows as before, and the single-test run that confirms a kill now accepts them too.
- **Go: a test-critic's claim is checked by the test it names, in its own package.** When the critic says a test can never fail, corral runs that test alone against the mutants and refutes the claim if it catches one. For Go it ran `go test -run ^Name$ ./...`, so a test of the same name in another package could catch the mutant and a true claim was recorded as refuted by execution; your own options were dropped too, so a test behind `-tags` was not run at all. The run now names the paired test file's package and keeps your `go test` options (or those after gotestsum's `--`). `--matrix` lists and runs that package's tests, not the module's. A command whose options corral cannot read, or one with `-C` or a `-test.run` after `-args`, leaves the claim unchecked, and the log says so. (CR-20261214-04)

### Security

- **`certify --repo` no longer reuses a verdict it cannot check.** An unchanged file's verdict is reused from the ledger, and the run then signs it as its own. The entry it came from was never checked, so an edited entry, or an unsigned one added to the ledger, could become a signed result. Now a ledger that does not verify supplies nothing, and a run that signs, or that has `CORRALAI_LEDGER_PUBKEY` set, reuses only entries whose signature it can check. **If several keys sign one ledger, set `CORRALAI_LEDGER_PUBKEY` to its root key**, or each machine reuses only its own entries and audits the rest again. A run that signs nothing and names no root still reuses any entry of an intact ledger (CR-20261214-06).
- **A repository you audit can no longer take over a seat through its own `.corral/models.json`.** Outside GitHub Actions, that file could declare an alias named `codex`, or a local model's tag, and so redirect the seat you typed to a server of its choosing, with any of your environment variables sent as the key. A registry found in the checkout is now refused if it names a `key_env`, an endpoint on another machine, or an alias that is a coding agent's name or contains a `:`. **If your own repository's registry does one of these** (a GPU box on your network, a company gateway), set `CORRALAI_MODELS_FILE=.corral/models.json` to say you trust it. The file is now ignored on every runner that sets `CI=true`, as the README already said (CR-20261214-08).
- **The audited suite no longer sees corral's other credentials.** On `--substrate workspace`, which is every GitHub Action run, only the model vendors' API keys were removed from the suite's environment. The agent CLIs' logins (`CLAUDE_CODE_OAUTH_TOKEN`, `CODEX_API_KEY`, `COPILOT_GITHUB_TOKEN`, `ANTHROPIC_AUTH_TOKEN`), corral's signing keys and a gateway key named by a registry's `key_env` were left in, and on the Action **every key was**, under its input's name (`ANTHROPIC_KEY_IN`, `MODEL_KEY` and so on). The pytest check that runs before an audit, which loads the project's `conftest.py`, had the model keys too. All are removed now. If you ran the Action on code you do not trust, rotate the keys you gave it. New: `CORRALAI_CREDENTIAL_VARS` names further variables to remove. This does not make the workspace substrate a boundary; `SECURITY.md` says what remains (CR-20261214-07).
- **Go 1.27.5, golang.org/x/net 0.64.0 and klauspost/compress 1.20.2.** `govulncheck` reports six advisories in Go 1.27.4's standard library that corral's code reaches (GO-2026-7037, -7038, -7039, -7049, -7051 and -7052, in `net/http`, `encoding/json` and `mime/multipart`), two of them also in x/net 0.63.0; these releases fix them. compress 1.20.2 fixes a panic in its zstd decoder on a malformed frame. Building corral from source now needs Go 1.27.5; a Go from 1.21 on downloads it by itself unless `GOTOOLCHAIN=local` is set.

## [v1.0.0-rc.37] — 2026-12-01

### Changed

- **One-time cache miss.** `reposcan.VerdictGeneration` is now 67 (rc.36 shipped 65): a file graded on `--substrate workspace` can now be planted with more mutants, and a PHP file on PHPUnit 9 whose tests are spread over several test files is now graded by all of them (both under Fixed), so every cached verdict is measured once more.

### Fixed

- **PHPUnit 9: a mutant is graded by every test file that covers it, not the first one.** PHPUnit 9 runs only the first of several test files given on its command line (9.6.39: given two files, it ran 1 of their 3 tests; 10.5, 11.5 and 12.5 run all of them). Since rc.35, which gave PHPUnit 9 a test-file listing, corral graded a PHP file's mutants with one command naming every test file its coverage evidence selected, so on PHPUnit 9 a mutant only a later file catches was counted as a survivor. The check that your command runs corral's own test (written beside yours, and sorted in after the first selected file) was misled the same way and refused files as "not collected": every file of ramsey/uuid on GitHub Actions. corral now reads the PHPUnit version from the listing it already runs, and on 9 a selection of several test files runs as your whole command; one test file still runs alone.
- **`--substrate workspace`: a file's mutant budget is fitted to what a mutant costs, not to a cold build.** corral lowers a complexity-derived budget that would not grade inside half the per-file `--timeout`, and it priced a round of mutants at half its concurrency probe. That probe runs the unmutated suite in every tree and then the canary, and where each tree builds from scratch (every Swift tree builds its own `.build`) its first round is a cold build: on taplin/Lariat it priced a round of 2 mutants at 52 s while the mutants took a median 7-8 s, and `Runtime.swift`'s 40 mutants were cut to 34. The budget is now fitted to the file's rebuild run where one was made: one run of the file changed so it must recompile and relink, in a tree its baseline-stability runs warmed. It is measured alone, so mutants run at once can each take longer; the fit already plans only half the deadline. The budget line says which run it was fitted to (`a mutant's rebuild run measured 9s on this file's tests, and 2 run at once`), and the verdict (`--out`) carries it as `round_cost_from` in `mutant_budget`. The ledger entry records a file's budget total and rule, as before: neither the round cost nor its source is in it.

## [v1.0.0-rc.36] — 2026-11-30

### Added

- **Swift: each mutant run stops at the first failing test.** `swift test` has no option for it (none in the `--help` of Swift 6.3.2, 6.4.2, 6.4.3 or a 6.5 development build), so on the workspace substrate corral stops the run itself, at the first line that says a test failed: swift-testing's `✘ Test … failed after` and XCTest's `Test Case '…' failed (`, the lines corral already reads to name the killing test. The run goes through `stdbuf -oL -eL`, because both frameworks' test processes buffer what they print into a pipe, so without it those lines reached corral only when the run ended (`NSUnbufferedIO=YES` did not change that on Linux). On the line, every process the run started is killed; that needs Linux's `/proc` (swift test starts its test runner in a process group of its own), so on macOS no run is stopped and the scan says why. As with a runner's own flag, the unmutated suite first runs once under the watch and must pass, and the baseline is never stopped. A stopped run writes no swift-testing record, so its killing test is named from the printed line and the kill is confirmed by repeating the run, not by the killing test alone. Run on Swift 6.3.2, 6.4.2 and 6.4.3 in a container: an XCTest and a swift-testing failure each stopped 1.4 to 1.6 s in, ahead of a 20 s test after it; and a real mutant of the fixture was killed in 1.4 s, rebuild included, against a 14 s unmutated run, by the right test. No audit has run with it yet. It needs `stdbuf` (GNU coreutils) on PATH; without it the scan says fail-fast is not used and why, and every mutant runs the whole suite as before. The language-support row "Stop at the first failure" now reads ✓ for every language. `VerdictGeneration` is 65. Two other Swift mutation tools stop their runs the same way: SwiftMutator and swift-mutation-testing.
- **Swift: a kill is confirmed by running the killing test alone.** When swift-testing's own record names the killing test (the failure hook), by the id `swift test list` prints, corral reruns the mutant with only that test, using the same `--filter '^<id>(?:/|$)'` a one-test run uses, as every other language's runner already does. Run on Swift 6.3.2 and 6.4.2 on a failing run of the fixture: for a test in a suite with a display name and for a parameterised test, the narrowed run ran exactly that test, and it failed. Overloaded parameterised tests (one name and argument labels, different types) share one id in the record, so their narrowed run runs each overload, as a name two jest or rspec tests share does. A kill named only from the printed lines (an XCTest failure, which names no target; a swift-testing test the record does not hold) is still confirmed by repeating the whole grading run. `VerdictGeneration` is 56, so a Swift verdict is measured again. The language-support page's "Confirm a kill by running the killing test alone" row now has Swift.
- **Swift: the passing part of an authored test is kept.** When an authored test's cases partly fail on the unmutated code, corral reruns it with a `--skip` for each failure swift-testing's record names (by the same anchored id pattern) and for each XCTest failure, by its printed `Class.method` in any target, which can also skip a passing test of that name in another target (as a record id's skip does every overloaded parameterised test sharing that id) and so only makes the rerun run less. Run on Swift 6.3.2 and 6.4.2, on the command without the hook's wrapper, with both frameworks failing: the four skips ran the other four tests and the run passed, and with the `--filter` of a unit pass, the two tests left in that target. A swift-testing failure only the printed lines name (no record, or a crashed test process) cannot be skipped by name, so such a run salvages nothing, as before. The language-support page's salvage row now has Swift.
- **Every language: each mutant's time limit covers the rebuild a change to the file costs, and a timed-out mutant is confirmed on a run that pays it.** On the workspace substrate, every file in Go, Python, Ruby, JavaScript, TypeScript, PHP and Rust now gets the rebuild run Swift got (the entry on Swift's time limit, below): once its baseline has passed, corral runs its test command once with one comment line added at the top of the file, in the language's own comment marker, and each mutant's limit is at least three times that run, under the five-minute ceiling. The line goes after a PHP file's `<?php` line (text before the open tag is output, and a `declare(strict_types=1)` after it is a fatal error), after a Ruby file's magic encoding comment (Ruby reads that only on the first line) and after a Python file's coding cookie (read on the first two lines only); a PHP file that does not open with `<?php` or closes it on that line, and any file that starts with a shebang, gets no such run, and the scan says so. It costs one extra suite run per file on the workspace substrate. The run now takes the same report flags and failure hook every grading run takes; the Swift run below was made with the operator's command as typed. Nothing changes in the sandbox, or under `--test-timeout`.
  - *A timed-out mutant is confirmed on the probe.* corral credits a mutant that ran out of time as caught only when the unmutated code, re-run under the same limit, passes. Where the file had a rebuild run, that re-run is now made on the probe, so it pays the rebuild the mutant paid; before, on Swift, it re-ran the unchanged file, which skips the relink, and could pass inside a limit no rebuild fits in, crediting a mutant that was only building. A probe that also runs out of time stops the file's grading, with the reason, as a timed-out unmutated run already did. The same applies when a mutant that failed is re-run to confirm the kill and that repeat runs out of time: it is judged on the probe and, if the probe does not finish either, left unmeasured with the reason, where before the cheap unmutated run passed and the failure was counted as repeated though it never was.
  - *The ceiling refusal is narrower.* A file is now refused only when the rebuild run itself is slower than the five-minute ceiling, not when three times it is. Between the two, each mutant's limit is the ceiling, as it is for a slow baseline, and the confirmation above is what keeps a mutant cut off there from being counted as caught. With the old rule every suite slower than 100 s would have stopped being graded on the workspace substrate once every language made the run.
  - *What it does not change.* For an interpreted language (Python, Ruby, JavaScript, TypeScript, PHP) the run is expected to take about as long as the baseline, so the limit rarely moves; that was reasoned, not measured. A `go test` command without `-count=1` replays a cached result for the probe, as it does for the unchanged file (go 1.26.7: `go test .` printed `(cached)` after each), so the workspace now gives every `go test` command it can read `-count=1` (see the Go workspace entry under Fixed); for one it cannot read, such as `sh -c '…'`, the run measures no rebuild and the confirmation is no stronger than before.
  - The language-support row "Floor each mutant's time limit at three times a measured rebuild run (workspace substrate)" now reads ✓ for every language. No audit has run with this yet; it is covered by tests, including one where a mutant and its probe both run out of time and the mutant is no longer counted as caught.
- **PHP and Swift: the proven tests come back as one file.** Every other language already merged them; these two handed back the first proven test as the file and each other one as a file of its own.
  - *PHP.* PHPUnit 10 and 11 load only the class named after the file, so the merge folds every proven test's members into that one class. The `<?php` tag, `declare` and `use` lines appear once. A member two proven tests write the same way (a shared `setUp`, property or helper) appears once. A public test method two of them declare differently (PHP reads `testTotal` and `testtotal` as one) gets the mutant id as a suffix (`testTotal_s0_m2`), unless something else in that proven test names it (`#[Depends]`, `@depends`, a string). A proven test is carried out as its own file, with the reason, when it declares the class or its namespace differently, writes a non-test member differently (a private `testValue()` is a helper), imports a short name another one imports from elsewhere, declares several properties or constants in one statement, has code outside the class, or holds a heredoc or a `#` comment. A file merged from three proven tests ran all five of its tests on PHPUnit 11.5.57. An independent review found eight shapes the first version merged into a broken or changed file; each is now refused or merged correctly, with a test.
  - *Swift.* Each proven test puts everything in one type named after its file, so they all declare the same type. The merge keeps each part's type and adds its mutant id to the name (`Calc_corralTests_s0_m2`), and hoists the import lines once. XCTest and swift-testing find a test type by its declaration, not its name, so every test still runs: merged XCTest and swift-testing files ran every test on Swift 6.3.2 and 6.4.2. Any other top-level name two parts declare (an `extension`, a `protocol`, a function) is refused, and that part is carried out with the reason, as is a part with an `#if` block (hoisting would lift its imports out of it) or one that extends the type another part declares. A type named inside a string interpolation keeps its old name, and the merged file's one run on the unmodified code reports it.
  - The language-support row "Hand back the proven tests as one file" now reads ✓ for every language. No audit has merged a PHP or Swift file yet.
- **vitest: each mutant run stops at the first failing test**, as jest's and mocha's already did. corral adds `--bail=1` to a mutant run of a command that names vitest, and never to the baseline. It was left out because vitest's spelling was said to have changed between major versions; `--bail=1` was run on vitest 1.6.1, 2.1.9, 3.2.7, 5.1.0 and 5.1.2, and each stopped after the first failure and still exited 0 on a passing suite. vitest 4 was not run. A vitest that refuses the flag fails the baseline re-run corral makes with it before trusting it, and the flag is then dropped. It saves time on a killed mutant only; which test is named as the killer does not change.
- **PHPUnit: corral reads which test failed from PHPUnit's own JUnit record.** Every graded PHPUnit run corral can rewrite (the command names phpunit, is not shell-wrapped, is not a composer script and names no `--log-junit` of its own) goes through `sh -c` with `--log-junit <a temporary file>` added after PHPUnit's options, and the wrapper prints the record after the run; corral reads the failing and erroring tests from it, errors first as PHPUnit prints them, and then adds any test the printed `N) Class::method` lines name that the record does not: PHPUnit leaves out of its JUnit record a `setUpBeforeClass` that throws and a data provider that throws, which it prints as numbered errors. When the record is missing, cut short or not well-formed XML, the printed lines are the whole answer, as before. The scan line says so. What was run, on PHPUnit 11.5.57 (PHP 8.5.4, Linux, outside the sandbox): a run over named and unnamed data sets and a namespaced class, where the record named the same tests in the same order as the printed lines, the printed output was the same as the same run without the hook, and the exit code was 2 with and without it; a run with a throwing `setUpBeforeClass`, a throwing data provider and a risky test, where the record had none of the three and corral names all three, as the printed lines did; and a run under a phpunit.xml with `testdox="true"`, which prints no `N)` line at all, where the record still named all three failing tests. PHPUnit writes one JUnit file, the last one named, so on a graded run a `<junit>` entry in your phpunit.xml's `<logging>` is not written (measured on 11.5.57: it was written without the hook and not with it); a command with a `--log-junit` of its own is not wrapped, as the other rows decline an operator's own record option, so that file is written as it always is. A passing run exits 0 with the hook as without it, and with the hook unable to make its directory (the record then goes to `/dev/null`) a passing run still passes (`phpunit-hook-exit-pass`, `phpunit-hook-fallback-exit`). Not run: PHPUnit 9, 10 and 12, the bubblewrap sandbox, the workspace substrate and macOS; not wrapped on Windows.
- **node --test: corral reads which test failed from node's own JUnit record; vitest gets no such record, on purpose.** Every graded `node --test` run corral can rewrite goes through `sh -c` with `--test-reporter=tap --test-reporter-destination=stdout --test-reporter=junit --test-reporter-destination=<a temporary file>` added right after `--test` (node reads options only before the first file), and the wrapper prints node's JUnit record after the run; corral names each failing test from it by the id the printed TAP already gave (`Calc::neg::adds`: the suites and the test's name joined by `::`, a name holding ` > `, ` :: ` or `#` included), then adds any test the printed TAP names that the record does not. A file that fails to load (a top-level testcase named after the file in the record) and a todo test that fails (node does not fail the run for it) are named by neither; the TAP reader used to name a failing todo, and no longer does. Not wrapped: a command naming a reporter, a reporter destination or a config file of its own, or run with one in `NODE_OPTIONS` (node refuses reporters and destinations that differ in number, so the hook's two pairs would fail a run that passed; `NODE_OPTIONS` reaches the run on `--substrate workspace`), and one where a word before `--test` is neither an option nor the value of one, since it may be the script node runs. If the wrapper cannot make its temporary directory it leaves all four words out, rather than pointing the record at `/dev/null`: node fsyncs the destination, which `/dev/null` refuses, and exits 1 on a run that passed. That needed the shared wrapper to leave out every word a hook added, not only the one naming the file, which Swift's one-word hook does the same way as before. The scan line says what is added. What was run (`internal/lang/testdata/runners/node-hook-*.txt`, `node24-hook-*.txt`): on node 22.23.5 on Linux, outside the sandbox, a failing run over a failing file, a file of edge shapes (a failing subtest, a test whose body fails after its subtest passed, a suite whose `before` hook throws, a failing todo) and a file that fails to load, and a passing run, each printing what it printed without the hook and exiting with the same code; the hook unable to make its directory, where the run passed with the words left out; and on node 24.22.1 in a container, the same failing and passing runs, with the same exit codes, where the printed report changes from node's spec report to TAP, and the ids are the same either way. The record was also written, with the exit code kept, on node 18.20.8, 20.10.0 and 20.20.2 in containers; those runs are not captured. Not run: the bubblewrap sandbox, the workspace substrate, macOS; not wrapped on Windows. vitest gets no failure hook, because no command line keeps vitest's JUnit report out of a project's own file (vitest 5.1.0, run per config shape, `report/vitest-outputfile`): `--outputFile=<file>` keeps it out of a config's `outputFile`, a string or an object, but a config naming the junit reporter with options (`reporters: [['junit', {outputFile}]]`) keeps those options when the command line names junit, and the report is written to the project's file. vitest's failures are read from its printed ` FAIL ` lines, as before.
- **jest and rspec: corral reads which test failed from the runner's own JSON record.** Every graded jest run corral can rewrite (the command names jest, is not shell-wrapped or a package script, and names no `--json` or `--outputFile` of its own) goes through `sh -c` with `--json --outputFile=<a temporary file>` added after `--reporters=default`, and every graded rspec run (the command names rspec and is not shell-wrapped) with `--format json --out <a temporary file>` added after `--format progress`, in that order, because rspec binds `--out` to the formatter named before it (`--out f --format json --format progress` wrote the progress text into `f`). The wrapper prints the record after the run, and corral names each failing test from it by the id the printed lines already gave: for jest the ancestor titles and the title joined by `::`, read from the `●` headings, and for rspec the full description the `Failed examples:` list gives, which is what each row's one-test and killer commands select. It then adds any test the printed lines name that the record does not, the same rule as the PHPUnit, Swift and node hooks (one shared path). The two readers are small and separate, since the two JSON shapes differ; each takes the record whole or not at all. Neither runner names, in either source, a test whose afterAll or after(:context) hook failed, a file that failed to load, a todo or a still-pending example; a jest `test.failing` that passed and an rspec pending example that passed are failures in both. The scan line says what is added. What was run (`internal/lang/testdata/runners/jest-hook-*.txt`, `rspec-hook-*.txt`): on jest 30.5.2 and rspec-core 3.13.6 on Linux, outside the sandbox, a failing run over a failing file, a file of edge shapes and (for jest) a file that fails to load, and a passing run: rspec printed what it printed without the hook, jest printed that, on stdout and stderr together (`--json` moves jest-cli's own messages from stdout to stderr), plus one line, `Test results written to: <file>`, and both exited with the same code; with the hook unable to make its directory the record went to `/dev/null` and a passing run passed. The hook writes no file of the project's, which is the rule every hook is held to (vitest has none for that reason); each configuration that asks for a report file was run with and without the hook (`report/jest-outputfile`, `report/rspec-out`, the capture script's `jest-wrote-*` and `rspec-wrote-*` checks): a jest.config.js `json`/`outputFile` (command-line options, which jest does not take from its configuration), a package.json `jest` block naming them, and a configured reporter with an `outputFile` option wrote no project file either way, and a testResultsProcessor wrote its own either way; an `--out` in ~/.rspec, .rspec or .rspec-local was already replaced by the `--format progress` corral adds and is not written either way, and a `SPEC_OPTS` naming a formatter or an `--out`, an `--out` in the operator's own command, and a formatter or output stream a spec_helper sets wrote their file either way (a `SPEC_OPTS` formatter replaces corral's, so there no record is written and the printed lines, if `SPEC_OPTS` left any, are read). Not run: other jest and rspec versions, the bubblewrap sandbox, the workspace substrate, macOS; not wrapped on Windows. Ruby's failure-hook row on the language-support page is now met by rspec; minitest has no hook (its 5.20.0 `--help` lists no option that writes a record).
- **cargo-nextest: corral reads which test failed from nextest's own JUnit record, through a config file corral writes.** No nextest option names a JUnit file; a profile in a nextest config does. So every graded `cargo nextest run` corral can rewrite (not shell-wrapped, and naming no `--tool-config-file` of its own) goes through `sh -c` with `--tool-config-file corral:<a temporary file>` added after its options, where the wrapper, before the run, writes a nextest config of one setting: `[profile.default.junit] path` to another temporary file, which every profile inherits. The path is absolute, because nextest puts a relative one under `target/nextest/<profile>/`, inside the checkout. This is a new, shared capability of the record wrapper (a hook's companion file): corral's own constant text, handed to the wrapper as an argument with the record's path put in, written in the wrapper's own temporary directory and removed with it; written only when that path is absolute and made of letters, digits and `/._-`, and otherwise handled as a wrapper that could not make its directory, which leaves the hook's words out. corral names each failing test from the record as `<binary id> <test>`, the id the printed FAIL lines gave and the killer and salvage commands take, then adds any test the printed lines name that the record does not. The record also names a test that failed every retry, aborted or timed out, which nextest prints as `TRY n FAIL`, `SIGABRT` and `TIMEOUT` and the printed reader never took; a test that passed on a retry is no failure in either. A JUnit path the project's own config sets for the profile in use wins over corral's: that report is written as without the hook, no record of corral's is written, and the printed lines are read. The config sets nothing else, because a project's report inherits every key it does not set: with `store-failure-output = false` added (tried, to keep the record small), a project's own report lost each failure's captured output. The scan line says what is added. What was run (`internal/lang/testdata/runners/nextest-hook-*.txt`): on cargo-nextest 0.9.148 on Linux, outside the sandbox, a failing run, a crate of edge shapes (failing tests in a library, a binary and an integration test, a test that passes on its retry, one that fails every retry, one that times out and one that aborts) and a passing workspace, each printing what it printed without the hook, durations aside, and exiting with the same code; with the hook unable to make its directory the run kept its exit code with the words left out. On cargo-nextest 0.9.50, 0.9.70 and 0.9.100 one failing run was made by hand with the same result; those runs are not captured. The hook writes no project file, which is the rule every hook is held to: each nextest configuration that writes a JUnit report of the project's own was run with and without the hook (`report/nextest-junit`, the capture script's `nextest-wrote-*` checks): the default profile's path, a profile chosen with `-P` or `NEXTEST_PROFILE`, an absolute path, an operator's `--config-file`, and a moved `store.dir`, each of which writes the same files either way, and in each of those that write a report of the project's own (all but the moved `store.dir`) that report has the same content, run id and clocks aside (`nextest-*-same-content`, each with `-j 1`). What the hook does add is a directory: with a JUnit report configured, nextest creates the profile's store directory (`target/nextest/<profile>`, or `<store.dir>/<profile>`) when it is missing, and leaves it empty, so a graded run can leave that empty directory where the run without the hook would not; the disclosure says so. Not run: the bubblewrap sandbox, the workspace substrate, macOS; not wrapped on Windows. Rust's failure-hook row on the language-support page is now met by cargo-nextest. cargo test has no hook: libtest writes a record only in its json and junit formats, which stable refuses (on cargo 1.90, `-- --format junit` and `-- -Z unstable-options --format json` exit 101), and to its `--logfile`, which every test binary of a run rewrites, so it held the last binary's tests alone. mocha has none either: it runs one reporter, the last one named (mocha 12.0.3), so a record reporter would replace the spec lines corral reads. minitest's reason is now measured on the `--help` of the fixture's test file (minitest 5.20.0).
- **Swift: corral reads which swift-testing test failed from swift-testing's own record, by the id `swift test list` prints.** Every graded `swift test` run corral can rewrite goes through `sh -c` with one `--xunit-output=<a temporary file>.xml` word added after its options, and the wrapper prints swift-testing's JUnit record after the run; corral names each failing swift-testing test from it as `swift test list` does (`CalcTests.Arithmetic/adds()`, `CalcTests.parses()`, `CalcTests.Outer/Inner/nested()`), where the printed lines give only its function or display name (`fails()`, `"adds two numbers"`), and then adds every printed name the record does not account for. That includes every XCTest failure, which is still read from its printed line: XCTest writes its record only when the tests run in parallel, and corral does not add `--parallel`, since it would change the run, so an XCTest failure is never read from a record. It also includes every failing test of a test process that crashed: on Swift 6.4.2 the record then lacks that process's tests, and on 6.3.2 it is cut short and not read. A swift-testing test with a display name is named twice, once in each form, since the record does not carry the display name. The killing test recorded for a Swift kill is a label: the row still confirms kills by repeating the run. A command with `--parallel`, `--num-workers` or an `--xunit-output` of its own is not wrapped (6.3.2 keeps the first `--xunit-output` it is given and 6.4.2 the last, so one of the two records would not be written), nor is anything other than a `swift test` run. If the wrapper cannot make its temporary directory it leaves the option out, rather than pointing it at `/dev/null`, because swift-testing then writes beside `/dev/null` and fails a run that passed. The scan line says so. What was run, on Swift 6.3.2 and 6.4.2 on Linux, in a container, outside the sandbox (`internal/lang/testdata/runners/swift-hook-*-<version>.txt`): where each release writes the record (6.4.2 `<path>-swift-testing.xml`, 6.3.2 the path itself; corral reads either); a passing run and a failing one, each with the same exit code with and without the hook and the same printed lines; the hook unable to make its directory, where the run passed with the option left out; a run where only XCTest failed; a run with a nested suite, a suite with a display name, a test that throws, a suite whose initializer throws, arguments that cannot be computed, a known issue, a disabled test and a warning, where every recorded id was one `swift test list` printed; and a test that crashes the process. Not run: the workspace substrate, which is where a Swift audit runs, and macOS; not wrapped on Windows. A test whose arguments cannot be computed fails the run and is named by neither the record nor the printed lines, as before the hook.
- **The six record hooks print a runner's record only up to 30 KiB, so a large record no longer pushes the printed lines out of the kept tail.** The record is printed after everything the runner printed, and corral keeps the last 64 KiB of a mutant's run, so a large record (a jest suite's, whose JSON carries each failure's message and stack, or a nextest record carrying captured output) pushed the printed failure lines out of the kept tail, and one larger than the tail lost its own beginning, was not read, and left the run naming fewer tests than without the hook, or none. The shared wrapper now prints the record only when it is at most 30 KiB (`lang.RecordPrintMax`, which leaves more than half the tail to the printed lines; the five-test jest fixture's record is 26.8 KB). A larger record is not printed: one `corral-record-skipped <format> <bytes>` line stands in its place, and the failing tests are read from the printed lines, whose kept tail is what it was without the hook but for that line. For each of the six rows a test pads a captured record with passing tests past the tail, runs it through the row's real hook with a stand-in runner, and checks that the kept tail names every test the printed lines alone name; with the bound raised, the PHPUnit case named none. What a printed record still costs: it takes its size out of the 64 KiB tail, leaving the printed lines at least 34 KiB, so a failure only the printed lines name (a PHPUnit error from a throwing `setUpBeforeClass` or data provider, a Swift XCTest failure, a test of a crashed swift-testing process) falls out of the tail when the run printed more than that. A test pins one such run: PHPUnit's edge capture, with 40 KiB of printed failure text and a record just under the bound, loses both errors that the run without the hook names. Removing that cost needs a capture that keeps the record apart from the printed tail, which is not built.
- **`copilot`: GitHub Copilot's CLI is a built-in agent seat, so a Copilot subscription can run seats with no API key.** Pin it to a model Copilot offers, as `copilot:<model>` (`--critic-model copilot:mai-code-2-flash`); a bare `copilot` is refused before anything runs, because Copilot's own routing would pick the model and corral could not say what sat in the seat. It starts cold, as the other built-ins do: on Copilot CLI 1.0.115 the default start loaded the operator's `~/.copilot` MCP servers and an `AGENTS.md` in the working directory (a planted one changed the reply), and the built-in definition (a fresh `COPILOT_HOME` inside the seat's directory, `--no-custom-instructions`, `--disable-builtin-mcps`) loaded neither. It has no tools (`--available-tools=none`, since its read tools ran unasked with an empty list), which a certify seat does not need; `corral review` has not been run on it. It is not metered: it speaks the `text` wire, so a run with `--max-tokens` refuses it. Run 2026-11-25 with no API key: `corral demo` with `copilot:claude-sonnet-5.5` as mutant generator and test writer and `copilot:mai-code-2-flash` as critic proved 5 of 5 survivors in 7 calls; Copilot reported one premium request per call for those models and fifteen for `claude-opus-5.5` and `claude-fable-5.2`. docs/corral/agent-seats.md has the section.
- **An agent seat's recorded version is its CLI's, not a wrapper's.** The version corral puts on the record was `<first word of the definition> --version`, so a definition starting `env NAME=value …` recorded env's version (the new `copilot` seat recorded `env (uutils coreutils) 0.10.0`). A built-in is now probed by the CLI it declares, and an operator's definition by the first word after `env` and its assignments; a shell-wrapped operator definition still records its definition alone. `antigravity`, whose definition is a shell wrapper, now records `agy --version` where it recorded no version.
- **Swift, not yet proven: `certify --repo --substrate workspace` accepts a SwiftPM package's sources, and no audit with models has yet been run on one.** `certify --repo --substrate workspace` takes a `.swift` file under `Sources/<Target>/` (not `Package.swift` or a versioned `Package@swift-*.swift` manifest) and pairs it by name with `Tests/<Target>Tests/…/<File>Tests.swift`, the same directories below each; every file under a `Tests/` directory is a test. The test command is `swift test`, with swift-testing or XCTest. corral accepts a Swift file only on Linux, with `swift` (or the test command's first word) on `PATH` and a `Package.swift` at or above the repository root; anything else is refused before any spend, naming what is missing.
  - *Where it runs.* corral's sandbox does not run Swift: its copy of the repository leaves out `.build`, where SwiftPM keeps the dependency checkouts it resolved, and the sandbox has no network to resolve them again. So `certify --local`, and `certify --repo` on its default substrate, refuse a Swift file; once the host has Linux, `swift` and the package, the refusal is Swift's own and names `certify --repo --substrate workspace` on a scratch clone, which runs your own Swift toolchain in that clone, writing each mutant into its files and restoring them. `certify --repo --dry-run` builds no sandbox and is not refused.
  - *A sandbox that will not start.* When every language the run would execute in the sandbox (the files it would audit and the language its evidence pass runs; for `corral tests map`, the language it maps; for `corral doctor`, the `--code` file's) is one corral's sandbox never runs, `certify --repo` on the jail substrate (a real run, and `--dry-run --evidence`), `tests map` and `doctor --code <file>` print that language's refusal in place of the advice about bubblewrap, the AppArmor profile or `--jail container`, none of which would run Swift; the refusal names `certify --repo --substrate workspace` on a scratch clone. A file of another language that has no paired test, and is not the evidence pass's language, does not count, and a run with neither keeps the advice unchanged. A run that would also audit files in a language the sandbox runs keeps the advice, says which files it is for, and then says which files the sandbox never runs. The decision is the language's own declaration (`lang.SandboxRefuser`, whose refusal Swift's `JailPreflight` returns), so only Swift's output differs and no sandbox probe runs to ask it: a refusal that a host can fix (Rust's user-home toolchain, PHP's interpreter) is not declared.
  - *A sandbox that starts.* The same decision is made when the sandbox works: `certify --repo` on the jail substrate (a real run, and `--dry-run --evidence`) and `tests map` refuse a run whose every such language is one the sandbox never runs, with that language's refusal, before the unit evidence pass runs and before any goal is derived, where refusing file by file would pay for a goal for every file first. A run that would also audit files in a language the sandbox runs goes on, and says first which files the sandbox never runs.
  - *`corral doctor`.* Its sandbox and toolchain checks rehearse a jailed run, so for a Swift `--code` file it fails one of them with Swift's refusal (the toolchain check fails with or without a test command) and says it cannot check a `--substrate workspace` run. It has no `--substrate` flag.
  - *What the runner row does.* It lists the tests (`swift test list`), runs one test alone (`--filter '^<id>(?:/|$)'`: swift-testing matches the filter against the id followed by its source location, so an id anchored with `$` selects no test and the run passes), runs one test target alone as a test unit, and names the failing test from the failure line. That name is the function or display name for swift-testing and `Class.method` for XCTest, with no suite or target, so a kill is confirmed by repeating the grading run, and salvage, stopping at the first failure and flaky reporting are not built. The critic is handed every test name `swift test list` would print for the file, and none when the file holds a shape corral cannot name exactly (a parameterised test, a nested or generic type, an extension, `#if`, among others).
  - *Compile check, landing and the writer.* The compile check is `swift build --target` of the one target the test belongs to (or the source's own target), not the whole package, for any file in SwiftPM's `Sources/<Target>/` and `Tests/<Target>/` layout. The authored test is a new file in the developer's test directory, so in the same test target, and the writer is told to put everything in one type named after that file (an authored top-level `@Test func parses()` beside the target's own did not build) and to import the module with `@testable import <Target>`.
  - *Coverage and evidence.* Coverage runs `swift test --enable-code-coverage` into its own build directory, `.build/corral-coverage`, because the instrumented build and the ordinary one evict each other from the default one, and reads it the way Rust's coverage does, with the same steps: it merges the profiles the run's test processes wrote, has the toolchain's own `llvm-cov export` count each file's lines over the test products that ran, and reduces that with the same reducer. It does not read the export SwiftPM writes, because under `swiftbuild`, SwiftPM's default build system from Swift 6.4, each test target is its own test product and that export covered one of them: on Swift 6.4.2 the XCTest target's file, and a library only that target linked, were missing from it though their tests ran, and on 6.3.2 with `--build-system swiftbuild` it held none of the package's files. The products read are the ones this run's profiles name: each profile carries the build ID of the binary that wrote it, and corral exports over the files in SwiftPM's products directory (the codecov directory's parent) with those build IDs, read with binutils' `readelf`. A product that an earlier build left in `.build/corral-coverage` is therefore not read: taking every product with a coverage map, as this did first, read a removed test target's file and a removed function's lines after a rerun in the same build directory (Calc.swift at 3 of 6 lines where a fresh directory gives 3 of 3, under `swiftbuild`). A binary that ran and is not found there, or profiles that name no build ID, are reported as coverage unavailable rather than read without it. Run on 2026-11-20 on Swift 6.3.2 and 6.4.2, each under `native` and under `swiftbuild`: on the coverage fixture, on a copy with such a library, and on the fixture rerun in the same build directory after a test target and a function were removed, corral's report was the one a fresh build directory gives, all four ways, so the coverage run keeps whichever build system your command uses. An executable target no test runs writes no profile, so its files are absent from the report, as from SwiftPM's export. `llvm-profdata` and `llvm-cov` are taken only from beside the `swift` your command runs, its links followed, and `readelf` from `PATH`: an install whose LLVM tools are not beside the resolved `swift`, or a host without `readelf`, gets coverage reported unavailable with the reason, and the suite is not run for it. A run that does not pass is reported as coverage unavailable with its exit status: a test that crashes leaves no profile for its process (one of two, and six of eight, in the runs measured), and the exit status does not tell that from a failing test. A command carrying `--package-path`, `--scratch-path`, `--build-path`, `--disable-code-coverage`, or `--show-codecov-path` or either of its aliases (`--show-code-coverage-path`, `--show-coverage-path`, which print the path and run no test, on 6.3.2 and 6.4.2) gets no coverage run. Only Linux was run; on macOS the code would report Swift coverage unavailable at one of those checks (LLVM tools not beside Xcode's `swift` shim, no `readelf`, or Mach-O binaries with no GNU build ID), which was not run. The unit evidence pass grades each Swift file by the test targets that execute it, and adds to the audit a file with no paired test that a test target executes (see the entry on evidence below).
  - *Functions and branches.* corral reads a Swift file's functions, initializers, deinitializers, subscripts, computed properties, properties with observers and closure-valued properties, as the other languages' readers read theirs, so a Swift file gets a mutant budget derived from its complexity, one generator seat per group of functions, a signature surface in the prompts and exam coverage. Each is named as Swift names it (`parse(_:)`, `init(w:h:)`, `Box.Inner.go()`), so a type's several initializers are several symbols. A decision point is an `if`, `guard`, `for`, `while`, `repeat`, `switch` arm other than the default, `catch` block, ternary, `&&`, `||`, and each comma that joins one more condition to an `if`, `guard` or `while` (it short-circuits as `&&` does); `??`, optional chaining, `where` and `try?` are not, as their counterparts in the other languages are not. Measured 2026-11-20 with a free `certify --repo --dry-run --json` on taplin/Lariat at be0c5fd (Swift 6.3.2 in a container): of its 9 candidates, 8 were read, with complexity totals from 9 to 104 and budgets from 9 to 40 mutants over 3 to 8 seats; `Sources/LassoParser/LassoParser.swift` was not, because the grammar could not parse lines 14-312 of it (see Changed), so it keeps the default budget of 5.
  - *What a Swift file does not get yet.* Its proven tests are not merged: each is handed back as a file of its own, and since each declares the one type named after the file it was written as, only one of them can be added to the test target unchanged. The language-support page has a row for it, "Hand back the proven tests as one file", which is also not built for PHP, whose PHPUnit 10 and 11 load one class per file.
  - Each mutant's time limit covers its rebuild, and a pool keeps its trees on the checkout's `Package.resolved` and off a shared `.build`: see the next entry and Changed.
  - *What has been run.* The runner row, compile check, authored-test wrapper and coverage reduction come from a fixture SwiftPM package with both frameworks, run on Swift 6.3.2 on Linux in a container, not in corral's sandbox; its captured output is under `internal/lang/testdata/runners/` and `internal/lang/testdata/coverage/swift/`. The three tests that run the real toolchain (the coverage report against a live run, the suite's exit status through the coverage command, and the canary syntax check) also passed on Swift 6.4.2 in the official `swift:6.4.2-resolute` image (Ubuntu 26.04), the version CI now runs them on; the committed captures are still the 6.3.2 ones. On 2026-11-20 the capture script's Swift run (`--swift-only`), which checks that each one-test, one-target and two-target command runs the tests it should, was run on Swift 6.4.2 (`swift:6.4.2-resolute`) and 6.3.2 (`swift:6.3.2-noble`) in scratch copies of the repository, and every check passed on both; its count of the tests a run executed now sums every summary the run prints, because 6.4.2 prints one per test product and reading the last counted 5 where 8 ran. Those 6.4.2 captures were not committed. On taplin/Lariat at `be0c5fd`, a public SwiftPM package, only free runs were made: `certify --repo --dry-run`, and the unit evidence pass with `--dry-run --evidence --substrate workspace`. No audit with models has been run on any Swift repository, so no Swift mutant has been graded by corral and no authored Swift test proven; nothing has run on macOS or in corral's sandbox; and the lines a pool and the runner print about trees, build directories, `Package.resolved`, branch-pinned dependencies, the rebuild run and its refusal have been seen only in tests, because no free run reaches them.
  - The CI provisioning script installs the Swift it pins for the runner's Ubuntu release from swift.org's tarball, accepted only when its detached signature verifies against a pinned signing-key fingerprint, before anything is unpacked: 6.3.2 on Ubuntu 24.04, and 6.4.2 on Ubuntu 26.04, for which swift.org publishes no 6.3.x. It puts that toolchain first on `PATH` for the job, and a step after it fails the job unless `swift` resolves into the pinned toolchain and reports its version, because GitHub's `ubuntu-latest` (Ubuntu 26.04) ships a Swift of its own and the first CI run, refused by the script's 24.04-only check, ran the Swift tests on it. The 24.04 block was run with a good, a tampered and a disk-full download in clean `ubuntu:24.04` containers; the per-release block and the check were run in clean containers on 2026-11-20 with a stand-in `swift` placed before or after the pinned one on `PATH`: a good 6.4.2 download on `ubuntu:26.04` and a good 6.3.2 one on `ubuntu:24.04` passed the check, and a tampered 6.4.2 download (bad signature, nothing unpacked) and an `ubuntu:22.04` host (no pin) failed it. Not yet run in CI. The aarch64 branch has not been run. Both `validate` and the self-audit now cache the tarball with `actions/cache`, under a key the provisioning script derives from its own pins (`--swift-cache-key`, for example `corral-ci-swift-6.4.2-ubuntu26.04-x86_64`), and fetch the signature and keyring fresh and check the tarball against them on every run, cached or not, before anything is unpacked; only a tarball that passed the check is kept. Run on 2026-11-20 in clean `ubuntu:26.04` and `ubuntu:24.04` containers as root with `sudo` shimmed: with no cache directory (26.04), on a cache miss and on a cache hit (both releases) the install passed the check; a cached tarball with six bytes overwritten failed the signature check on both, naming the cache entry to delete, unpacked nothing and linked nothing, and the check then failed. The self-audit runs the same pinned-Swift check as `validate`, from one script, `scripts/ci-check-pinned-swift.sh`. Neither workflow change has run in CI; actionlint was not available to run. The foreign sweep pins taplin/Lariat, so it now covers nine repositories. The language-support page has a Swift column.
- **Swift evidence adds a file with no paired test to the audit.** A Swift test unit is a test target, and a file under `Sources/` that a target's run executed now becomes a candidate even when no `<File>Tests.swift` pairs with it, as in Go, Python, JavaScript, TypeScript, Ruby and PHP. Its authored test is written as a new file in that target's directory, `Tests/<Target>/`, beside the project's own tests; the test file the writer is shown, and that the run names ("a written test lands beside …"), is the target's `<File>Tests.swift` at any depth when it has one, and otherwise its first Swift file in name order. A target declared with its own `path:` in `Package.swift` is not read from the manifest, so its files are not mapped and it adds nothing. Nothing checks that the target imports the file's module: coverage measured the target running the file, and a test that cannot reach it fails the compile check and proves nothing, which the run says. On vapor/vapor at `e4a5b705` (a free `certify --repo --dry-run --evidence --substrate workspace` on Swift 6.4.2 in a container, 2026-11-21) the three test targets ran in 15 minutes or less, 174 files were added by evidence where none had been, and `--top 3` picked `Sources/Vapor/Application.swift`, `Sources/Vapor/Request/Request.swift` and `Sources/Vapor/HTTP/Headers/HTTPMediaType.swift` where it had found only the first. The language-support row "Add a file with no paired test to the audit when the evidence shows a test executes it" is now built for Swift.
- **Rust: a source whose tests are inline, or that has no test module, is audited, with corral's test appended to the source itself.** Until now a Rust file whose tests live in its own `#[cfg(test)] mod tests { … }`, or that declares no test module, was refused before any spend (`test-landing-not-built`), because a test for it would have been written over the file. Now the authored test is a `#[cfg(test)] mod corral_tests { #[allow(unused_imports)] use super::*; … }` block (`corral_tests_2` and so on when the file already declares that name) appended to the code each run writes, whether the original, a mutant or the canary; on `--substrate workspace` the file is restored byte for byte after each run. A mutant whose edit touches the file's own test code is invalid and not graded, because those tests are the audit's evidence, not its subject. The test code is every test module the grammar placed, at any depth (one nested in an inline `mod imp { … }` included), that is gated on a cfg holding `test` outside a `not(…)` (`cfg(test)`, `cfg(all(test, feature = "std"))`, `cfg(any(test, …))`) or named `tests` or `test`, and every other item carrying a test attribute (`#[test]`, `#[tokio::test]`, `#[rstest]`, `#[test_case]`) or such a cfg, in a module or not. When the parser set code aside (syntax the grammar could not read) outside those spans and outside every function body, where test code could sit, the file is not audited: the scan excludes it before pairing, and `certify --local`, each `certify --repo` job and `corral doctor` refuse it, as `own-tests-unreadable`, before any goal is derived or mutant generated, naming the set-aside lines ("the grammar set aside lines N-M, which could hold the source's own tests"); `certify --local` exits 2. This applies to every Rust file, including one whose tests are in a separate file. The positive control appends a test that always fails, and counts the block reached only when the run fails AND the runner's own failure report names that test: a command that compiles the file but never runs corral's block is reported as never reaching the authored test, and so is a run that failed for any other reason (a build error, another test's failure, a timeout), which says nothing about whether the block ran. The pre-flight, which runs the same control before any mutant is planted, refuses each of those outcomes for what it is: only a run that passed is refused as `test-cmd-cannot-collect`, with advice about a test name filter (the test is in the file itself, not beside your own); a run that timed out, or failed without naming that test, is refused as `reach-control-inconclusive` and says which, with the run's own error line. A command that wraps the runner (`make test`, `sh -c "cargo test"`) is read as cargo test's output, so it passes when what it prints names that test failing (checked in a unit test on the committed cargo test capture, not on a real `make`). The glob import carries `#[allow(unused_imports)]` because a block that uses nothing from the file (the always-failing test always) would otherwise not compile in a crate that denies warnings (`#![deny(warnings)]`, or `RUSTFLAGS=-Dwarnings`): on cargo 1.90.0 that build error is what the positive control used to read as the block having run. A survivor is recorded as proven "by the authored test alone" only when the run selects corral's tests by exact name (`cargo test … -- --exact <module path>::corral_tests::<test> …`, or a nextest filterset `test(=…)` folded into the run's own), because the library's test binary also runs the file's own tests; where no exact name can be written (a file whose name is not a Rust identifier, for one), the pass runs beside the selection and does not say "alone". A kill in that narrowed run is confirmed by the killing test alone, selected by its exact name from the same unit (`… -- --exact <id>`, or `test(=<id>)` under nextest), on the mutant and on the unmutated code; that command was checked in unit tests, not on a real runner. An authored block holding a case-generating test (`#[rstest]`, `#[test_case]`) has no exact name to select (libtest names each case below the function, `…::kills::case_1`), so it is not run: its survivor stays unproven and the seat is recorded as not graded, never as a test that ran and missed, and the file's other seats go on. An authored test whose cases partly fail on the unmutated code is still salvaged, under cargo test and nextest alike, by leaving the failing cases out of that list; when every case fails, nothing is left to salvage and nothing is run. For such a file the developer's test is the file itself when it has an inline test module, and there is none when it has no test module: it is graded by the tests the evidence says execute it, no other file is shown to the test-writer as its test, and an assigned critic is not run for it, since it has no developer test to judge: the readout says "critic review: not run — no developer test to judge", the verdict carries that reason (`CriticNotRun`), and the roster names no critic, as with `--critic-model off`. Rust's unit evidence now adds a file with no test module to the audit when a unit executes it, so the language-support row "Add a file with no paired test to the audit when the evidence shows a test executes it" is now built for Rust, and every shipped language has it. A test module declared outside the repository, and a build without cgo (which cannot read the declarations), are still refused, as before. The proven tests for one file are handed back as one block to append to that file. What has run (2026-11-24, cargo 1.90.0 and cargo-nextest 0.9.148, no model call): the capture script's new inline section (`scripts/capture-runner-fixtures.sh`, crate `internal/lang/testdata/runners/src/inline`), on files composed exactly as a grading run composes them (a test holds them equal) for a crate root (`src/lib.rs`), a module (`src/extra.rs`) and a file that already declares `corral_tests` (`src/named.rs`, whose block is `corral_tests_2`). Each of the following was checked under `cargo test` and under `cargo nextest run`, with the same counts from both: each composition builds and passes on the original (7, 7 and 6 tests for `src/lib.rs`, `src/extra.rs` and `src/named.rs`); with a mutant of `src/lib.rs` or `src/extra.rs` in place, the file's own tests miss it without the block (5 passed, 0 failed) and with the block the block's test fails and no other does (6 passed, 1 failed); the exact-name command of the authored-alone run runs the block's own tests and nothing else (2 for `src/lib.rs` and `src/extra.rs`, 1 for `src/named.rs`); for `src/lib.rs` and `src/extra.rs` (no mutant or canary was composed for `src/named.rs`) it kills that file's mutant (1 passed, 1 failed), and with the reach canary in place of the block it runs the canary alone, which fails. The crate-root composition (`src/lib.rs` with its block appended) runs beside `src/named.rs`, which already declares `named::corral_tests::zero_is_zero`, an id that contains the block's `corral_tests::zero_is_zero`: with `--exact` the block's 2 tests ran, and the same names without `--exact` ran 3, the third being `named`'s (that comparison was run under `cargo test` only). Under `#![deny(warnings)]` the source with the reach canary appended builds and the canary fails as a test (cargo test exit 101, nextest exit 100, 5 passed and 1 failed, the canary named by both runners' output by the id corral builds), for the crate root and for a module; the same file without the `#[allow(unused_imports)]` line fails to build, on `error: unused import` at the glob. The failing ids both runners printed for an appended block (`corral_tests::zero_is_zero` and `extra::corral_tests::above`, nextest's with the binary before them) are exactly the ids corral builds for the block, which a salvage drops failing cases by. A free dry run on indexmap-rs/indexmap at 41a8708 (`corral certify --repo . --substrate workspace --dry-run --evidence -- cargo test`, which runs the unit evidence pass and calls no model) ran 5 units with 0 failed, widened the audit by evidence from 7 to 19 candidates, and printed `src/inner/extract.rs paired by evidence: 1 covering test unit(s), authored test is appended to the file itself`; that file has no test module. No audit with models has been run on a Rust file whose test is appended to it, inline-tested or with no test module: no model's test has been graded or proven on one.
- **rspec, PHPUnit, cargo test and cargo-nextest confirm a kill by running the killing test alone.** Go, Python, jest and vitest already did: the test the failing run blamed is run by itself on the mutant, so a kill is not credited to a test that failed for another reason. For these four runners every kill was confirmed by repeating the whole grading run. Each narrows the run's own command, adding no file: rspec with `-E '\A<full description>\z'`, PHPUnit with `--filter` on the blamed `Class::method` (every data set of that method runs, since the failure line's data set is not kept), cargo test with libtest's `--exact <test path>`, and nextest with `-E 'binary_id(=<binary>) & test(=<test>)'`, since nextest names the binary in a failure. A command with a filter of its own (`rspec -e`, `phpunit --filter`, a `cargo test` name filter or `--skip`, a nextest filterset) is not narrowed and is confirmed by the repeat as before. cargo test's failure line names no binary, so a test with the same path in another of the run's test binaries runs too. Verified on rspec-core 3.13.6, PHPUnit 11.5.57, cargo 1.90.0 and cargo-nextest 0.9.148 (the capture script's killer checks): each command ran exactly the blamed test (PHPUnit: the method's two data sets), and nextest's ran the blamed binary's `integrates` alone where cargo test's ran both packages'. The language-support row "Confirm a kill by running the killing test alone" is now built for Ruby (rspec; minitest has no full-name selector), PHP and Rust; Swift's failure lines name no target, so it still confirms by the repeat.
- **cargo-nextest mutant runs stop at the first failure, and a stop-at-first-failure flag now goes before the runner's own `--`.** A mutant run under `cargo nextest run` gets `--fail-fast`, as pytest gets `-x`, go test `-failfast`, jest and mocha `--bail`, rspec `--fail-fast` and PHPUnit `--stop-on-failure`: a killed mutant needs one failing test, so the rest of the run is not paid for. nextest already stops at the first failure by default, so this changes a run only where a profile sets `fail-fast = false` or the command says `--no-fail-fast`; the flag on the command line overrides both, and as before the healthy suite is run once with it before any mutant is, and it is dropped and said if that run does not pass. cargo test gets nothing: libtest has no such flag, and cargo already stops at the first failing test binary. Every runner's flag now goes after the runner's word and before its own `--`, the place corral already put report flags, rather than at the end of the command: after `--` the flag is a path to pytest or an argument to cargo's test binary, and nextest refuses that run (exit 96). Until now such a command lost fail-fast for the file, said so, and ran slower; nothing was graded wrong, because the healthy run with the flag failed first. Through a launcher script (`npm test`) the flag still follows the launcher's `--`. Verified on cargo-nextest 0.9.148 (the capture script's fail-fast checks, on a fixture whose profile turns fail-fast off, with two failing tests and one passing): the command as given ran 3 tests, corral's ran 1, and the flag after `--` was refused with exit 96. The language-support row "Stop at the first failure" is now built for Rust (cargo nextest); Swift's `swift test` has no such option.
- **cargo test and cargo-nextest keep the passing part of an authored test.** When corral's authored test has some cases that fail on the unmutated code, the run is repeated without the failing cases, and what passes can still prove a survivor, as it already did for Go, Python, JavaScript, TypeScript, Ruby and PHP; a Rust test like that was discarded whole. cargo test reruns with libtest's `--exact --skip <test path>` for each failing test: `--exact` because libtest's `--skip` otherwise matches part of a name, and `--skip tests::adds` alone skipped `tests::adds_more` too. nextest reruns with one filterset that leaves out each failing test by its binary and its name; because nextest runs the union of the filtersets it is given, a filterset the run already had, such as the one that narrows a run to one test target, is folded into the new one rather than left beside it, which would have run the failing tests again. A command with a name filter, `--skip`, `--ignored` or `--list` of its own among the test binaries' arguments (cargo test), or a filterset written another way than `-E <expression>` (nextest), is not rerun, as before. cargo test's failure names no binary, so a test with the same path in another of the run's test binaries is left out too. Verified on cargo 1.90.0 and cargo-nextest 0.9.148 with the capture script: on a fixture with two failing tests and one passing, each rerun ran the passing test alone and passed, and on the unit fixture, a rerun of one test target's command without one of its tests ran that target's other test alone. The language-support row "Keep the passing part of an authored test" is now built for Rust; Swift's is not.
- **`--models` proposes which of the models you name takes each seat, from this machine's ledger.** `certify --local`, `certify --repo`, `doctor`, `demo` and `review` take `--models a,b,c`, a pool written the way a seat flag takes a model (`vendor/model`, a registry alias, a local model, an agent seat). A pool is not a default: only a model you named on the run can be seated. A seat you also name by its own flag is pinned and keeps your value. The measured seats (mutant-generator, test-writer, and on `review` the reviewer and verifier) go to the pool member `corral models rank` puts first among those with at least 5 observations in the seat's own unit: runs for the generator, survivors attempted for the writer, claims checked for the reviewer, verdicts for the verifier; equal rates go to the member named first. The goal-deriver goes to the first member, and the test-critic to the first member that is not the writer, preferring one from a different provider. A pin is resolved the way a member is before anything is proposed, so "not the writer" and the provider preference compare the models that would run, pins included. The critic would be seated by its adjudication record if it had 5 adjudications, but the ranking reads no critic adjudications from the machine ledger, so the critic is always seated by order unless pinned. On `review` the reviewer and the verifier are both measured seats, so `review --models` on a machine with fewer than 5 claims checked or 5 verdicts for every member refuses unless that seat is pinned (`--verifier-model off` is a pin). A bare agent seat (`codex`) is never ranked; `codex:<model>` is. A model that only a `--local-endpoint` placement serves cannot be a member; name it with its own seat flag and placement instead.
  - *What you see.* Before anything is spent, the plan: one row per seat with the model, how it was chosen (`operator`, `evidence` or `order`) and why, then the evidence line (the machine ledger, its scan and review counts, and the language the ranking was read for) and the range of grading rules it spans. When the evidence holds no observation at all, one more line says `no recorded evidence yet: every measured seat must be pinned until this machine has runs on its ledger`. When stdin and stdout are both terminals corral asks `run with these seats? [y/N]`; only `y` or `yes` runs, and anything else prints `not run; nothing was spent` and exits 0. Otherwise nothing runs: corral prints the plan, the lineup as seat flags (`to run this lineup: --mutant-model … --writer-model …`) and a last line saying nothing was run, and exits 0. A pipeline that reads only the exit code passes without an audit, so a pipeline must pass the seat flags itself. There is no `--yes`. `doctor` and `certify --repo --dry-run` print the plan, say it is the lineup a real run would propose, and ask nothing; the dry run checks no member's credential, as it checks none for any seat. `doctor` spends nothing on a seat it proposes; a `--derive-model` you name is still probed with one real call. `demo` hands the pool to `certify --local`, which proposes the seats for Go. Under `certify --repo --json` the plan goes to stderr.
  - *What refuses, exit 2, nothing spent.* A pool with an empty member, a member named twice, two members that resolve to one model, or `off`; `--models` given twice; a member that cannot run (every member is resolved and credential-checked first, whether or not it would be seated); a pin no source serves; a measured seat no member has 5 observations for, shown in the plan as `REFUSED` with its fix (for example `no model in --models has 5+ survivors attempted as test-writer; pin --writer-model`); a critic that would be the writer's model, or a verifier that would be the reviewer's, pins included, including the critic of a one-model pool, with the flags that fix it (`--critic-model off` satisfies it); a machine ledger that cannot be read or does not verify; and on `certify --local` a file whose language cannot be detected (pass `--lang`). The floor is never lowered, no model outside the pool is used, and no other evidence source is read in place of the machine ledger. A machine whose ledger has no entries yet refuses every measured seat you did not pin. When every seat is pinned, `--models` reads no evidence and asks nothing.
  - *What is recorded.* Each entry written with `--models` carries `SeatedBy`, how each seat was chosen keyed by seat, and `SeatEvidence`, the evidence line, when a seat the entry records was seated by evidence. Both are declared fields. `SeatEvidence` names the source without the ledger's directory (`the machine ledger (31 scan(s), 2 review(s)); language python`), because the entry is signed and may be published; the printed plan keeps the directory. A seat you accepted from the plan is recorded as `evidence` or `order`, never as `operator`. An entry written without `--models` carries neither at the scan and row level, as before. A file's embedded verdict served from the verdict cache keeps the seating it was measured under, which can come from another run. The time spent on the plan (reading the evidence and waiting for your answer) is excluded from the run's `total_millis` and host-load figures, so they mean what they mean on a run without `--models`; `started_at` stays the run's real start, and the `certify --repo` walk before the question is still counted.
  - *Not in this release.* Seating a proposal without asking (`--autoseat`), and seating pool members below the floor in the shadow seats so that they gather evidence.
- **Swift: each mutant's time limit covers its own rebuild.** On the workspace substrate every run writes the audited file back, so SwiftPM recompiles it on the unmutated baseline too, but only a mutant changes the compiled code and makes SwiftPM relink. A limit of three times the baseline could therefore be shorter than a mutant's build, and a mutant that ran out of time while it built could be counted as caught or stop the file's grading. Before grading a Swift file, once its baseline has passed (those runs build it, so this run times a rebuild and not a first build), corral runs its test command once with one comment line put first in the file, which makes SwiftPM recompile and relink as a mutant does and moves every later line down by one, and puts the original bytes back as every run does. Each mutant's limit is then at least three times that run, under the five-minute ceiling. The run is counted in the file's pool time. No Swift audit has run yet, so this run, its scan line and the refusal below have been seen only in tests; what the probe costs was timed by hand on 2026-11-19 on taplin/Lariat, with Swift 6.3.2 in a container on one 32-core machine, container start included (`swift test` 7.8 s with the file rewritten unchanged, 17.0 s with the comment first, 17.1 s on a mutant).
  - *When there is no such floor.* If the suite does not pass on that run (a test that checks a line number of the file, say), or the file starts with a shebang line that must stay first, the scan prints one line naming the file and the reason (`time cap floor: none for <file>: <reason>; each mutant gets the cap its baseline alone gives`), and each mutant gets the limit its baseline alone gives. `--test-timeout` sets every mutant's limit itself, so no such run is made.
  - *When the file is not graded.* If that run is slower than the five-minute ceiling, the file is reported as could not audit, with its duration, before any mutant runs (this said three times that run until the entry above narrowed it, before release). So is a file whose run does not finish within the run's timeout, since each mutant's rebuild would be cut off the same way and could be counted as caught.
  - The language-support page has a row for this, "Floor each mutant's time limit at three times a measured rebuild run (workspace substrate)". Every language has it since the entry above; until then only Swift did.
- **Each file's record says where its mutants' time limit took its floor from.** A new `CapFloor` field on the file's row, and a `cap_floor` column in the warehouse, hold `run-cache warming run, <duration>` (a Go file in the sandbox whose shared build cache was warmed), `rebuild run, <duration>` (the Swift run above), `none: <why>` when a floor was due and none came of it (that run failed, a shared cache was never warmed, a file the run could not be made for), or nothing when no floor applied, which includes `--test-timeout`. It is a measured field. Rows written before it have none. On `certify --repo` a graded file whose row records `none: <why>` also gets the `time cap floor: none` line above, whichever source gave none; `certify --local` prints no such line.
- **`review --verifier-model off` names no verifier**, the word `--critic-model off` already uses on `certify`. The entry is the same as one written with no verifier flag. With `--models` it is a pin: without it, `--models` proposes a verifier.

### Changed

- **Go 1.27.4, and sigstore-go 1.4.1, sigstore 1.11.4 and rekor 1.6.5.** These three sigstore releases declare `go 1.27`, so Dependabot's update to them moved the module floor off 1.26.11 and was held. corral now requires Go 1.27.4 to build: `go install` with an older Go fetches 1.27.4 itself where `GOTOOLCHAIN` is `auto` (Go's default), and fails where it is `local`. The Dockerfiles move to `golang:1.27.4`. Their indirect dependencies (grpc 1.85.0, go-containerregistry 0.22.1 and others) move with them.
- **minitest: a kill is confirmed by running the killing test alone, as rspec's is.** For a graded command of the shape `ruby <file.rb> …`, the killing test minitest names (`Class#method`, from its `N) Failure:` and `N) Error:` entries) is run on its own with `--name /\A<Class#method>\z/` added after the test file, where a minitest kill used to be confirmed by repeating the whole grading run. minitest matches a `--name` pattern against each method's bare name and against `Class#method`, so the anchored full id selects that one test and no other: a bare method name holds no `#`, and a subclass that inherits the method runs it under its own class name. What was run, on minitest 5.20.0 (Ruby 3.3.8, Linux, outside the sandbox): the capture fixture's `CalcTest#test_adds` and `MyApp::NegTest#test_x` each ran as `1 runs, 1 assertions, 1 failures` (`minitest-killer`, `minitest-killer-nested`), and by hand, a method named `test_ok?` ran alone and an inherited method ran once, under its own class and not the subclass. Not narrowed, and still confirmed by repeating the run: corral's own single-file Ruby command, which is shell-wrapped (as it is for rspec); a command through `rake`, `testrb` or `ruby -S`, which pass no arguments to the tests, or one naming no `.rb` file (`ruby -e …`); one that already names `-n`, `--name`, `-e` or `--exclude`; and a spec-style test whose method name holds a space, which corral does not name. Not run: other minitest versions, the bubblewrap sandbox, the workspace substrate, macOS. Verdict generation 60.
- **mocha: a kill is confirmed by running the killing test alone, as jest's and vitest's are.** The killing test mocha names (its full title, from the spec reporter's `N failing` list) is run on its own with `--grep ^<full title>$` added to the failing run's own command, where a mocha kill used to be confirmed by repeating the whole grading run. mocha matches `--grep` against a test's full title (its suites' titles and its own, joined by spaces), so the anchored title runs that test and no test whose title merely contains it; two tests that share one full title both run, as with jest, and a kill confirmed that way is still a run in which the blamed test failed. What was run, on mocha 12.0.3 (Node, Linux, outside the sandbox): each of the capture fixture's three failures, a nested test, a test whose title holds regex characters (`adds (a+b)`) and a top-level test, ran as `0 passing 1 failing` (`mocha-killer*` in the capture script); a test holds the ids mocha's reader takes from the captured failing run equal to the filters those checks ran. Not narrowed, and still confirmed by repeating the run: a command that already filters by name (`--grep`, `-g`, `--fgrep`, `-f`, `--invert`, `-i`), and a failing hook, which names no test. Through a package script the same words are passed after the script's `--`, as mocha's one-test runs already are. Not run: other mocha versions, the bubblewrap sandbox, the workspace substrate, macOS. Verdict generation 61.
- **jest: a JavaScript or TypeScript file's grading runs in the sandbox share one jest cache directory.** As go's grading shares one GOCACHE and cargo's one target directory, every graded jest run of a file now names one cache directory, `--cacheDirectory=/corral-cache`, added to every command corral can read as jest's (jest reads no environment variable for its cache, and a directory named on the command line is the one it uses, over a config's `cacheDirectory`). The unmutated baseline writes it and every other run sees it through a copy-on-write overlay whose writes are discarded with the run; the unit evidence pass shares one among its units the same way. jest keeps no test result there for a later run to replay: what it keeps (jest 30.5.2, read from its code and listed after a run) is each file's transformed code under a key that hashes the file's bytes, so a mutated file is transformed again; module metadata, reused only for a file whose modification time is unchanged, so the project's own files, which each run's workspace writes after the warming run ends, are read again; and each test file's last timing and outcome, which orders the files. That last one selects tests under `--onlyFailures`, and on a warm cache a mutant's `--onlyFailures` run ran no test (exit 1, or 0 with `--passWithNoTests`), so a command that sets the cache itself, or chooses its tests from jest's records or version control (`--onlyFailures`, `--onlyChanged`, `--lastCommit`, `--changedSince`, `--findRelatedTests` and the like), shares none, as does one corral cannot read as jest's (a shell wrapper, a package script, `--`, a watch mode); the record says why. So does a project that uses ts-jest, whose package.json names it or whose node_modules holds it: ts-jest keys a file's compiled output on that file's bytes alone, not the files it imports, and TypeScript compiles an import's value (a const enum member) into the importing file, so over a warm cache a const enum member changed in an imported file was graded as the original (jest 26.6.3 and ts-jest 26.5.6, run outside the sandbox; a fresh cache failed the test). Newer ts-jest versions were not run. TypeScript compiled by babel-jest shares the cache: Babel compiles each file on its own, and in the sandbox that same mutant failed over the shared cache (jest 30.5.2, @babel/preset-typescript 7.29.16, a fixture; CI's runner-fixture pins now include the two Babel presets so the test runs there). A project transformer whose cache key ignores the file's bytes would hand a mutant the original's code, and the mutant would be graded as the original; babel-jest and ts-jest, the transformers of the two projects run below, key on them. What was run, in the bubblewrap sandbox on 2026-11-27, three runs each: on iamkun/dayjs at d3e43be (its own jest 22.4.4, Babel, 794 tests) a run took 3.34 to 3.52 s without the shared directory and 1.17 to 1.28 s frozen on unchanged code, a mutant in a plugin 1.28 to 1.29 s and a mutant in `src/index.js`, which every test imports, 2.56 to 2.74 s; on typestack/class-transformer at a2734a5 (TypeScript, its own jest 26.6.3 and ts-jest 26.5.6, 96 tests) 2.13 to 2.88 s without it, 1.17 to 1.45 s frozen on unchanged code and 2.39 to 2.81 s for a mutant, so a TypeScript mutant saved little there; shared or not, every run failed the same tests (class-transformer uses ts-jest, so it now shares none). In the suite, on jest 30.5.2: a fixture whose transformer prints each file it transforms shows a frozen run of unchanged code transforming nothing and each mutant transformed again and failing; a transformer keyed on the file's name alone grades a mutant as the original (the control); and a file graded through corral's real wiring records `RunCache: shared`, with the mutant killed and every jest command, inside the failure hook's wrapper, naming the shared directory. For the evidence pass, jest's coverage command run warm and then frozen over one seed gave the same coverage for every file but one, the frozen run transforming nothing: the project's own transformer, whose transforming code runs only on a cache miss, so a frozen unit reports fewer of its lines run (1 of 2 against 2 of 2); it is still a file the unit ran, which is what pairing reads, but its line counts in the evidence are lower than without the shared cache. Each per-mutant time cap of such a file is now floored at three times the warming run. The unit evidence pass asks for the jest cache only when grading would share it, for a command corral reads as jest's: through a package script it added the cache's option after the script's own words, where the script's own `--cacheDirectory` made jest 30.5.2 crash on every unit, and the selecting options in the script went unseen. The language-support page's run-cache row is now met for JavaScript and TypeScript, by jest; vitest still shares none (no difference measured, 0.37 s against 0.35 s on unjs/ufo). The scan header names a cache by its environment variable where it has one (GOCACHE, CARGO_TARGET_DIR) and otherwise by name ("jest cache directory"). Not run: the evidence pass's timing, other jest versions in the sandbox, the workspace substrate (which shares no cache), and macOS. Verdict generation 63.
- **Rust: a file's grading runs in the sandbox share one cargo target directory, so a mutant no longer rebuilds the crate's dependencies.** As go's grading shares one GOCACHE, every graded cargo run of a file now points `CARGO_TARGET_DIR` at one directory, written by the unmutated baseline (the warming run) and seen by every other run through a copy-on-write overlay whose writes are discarded with the run; the unit evidence pass shares one among its units the same way. cargo keeps no test results, so nothing is added to the command: there is no result for a later run to replay. What it keeps is build output, and cargo decides a path crate's build is still good by its source files' modification times, so every sandboxed run now takes the cache before its workspace is written: its files, the mutated one included, are then newer than everything the warm build left, and the project's own crates are rebuilt in every run while the vendored dependencies are not. Before that order, a mutant run issued while the warm build was still running was graded as the original (a test now reproduces both that and a backdated mutant, which cargo still reuses, in the real sandbox). What was run (cargo 1.90, Linux, bubblewrap, 2026-11-27): a crate depending on vendored regex-syntax 0.8.5 took 1.05 s per run without the shared directory, 1.03 s for the warming run and 0.075 to 0.085 s for each later run, mutant and original alternating with the right verdict each time; a self-contained fixture (a crate with one hand-written vendored dependency) runs the same argument in the suite, under `cargo test` and `cargo nextest run` (cargo-nextest 0.9.148), and a file graded through corral's real wiring records `RunCache: shared` with the mutant killed. For the evidence pass, Rust's own coverage command run warm and then frozen over one seed gave the same coverage report, the frozen run building nothing; that needs `llvm-profdata` and `llvm-cov` the sandbox can see, and the sandbox's system toolchain on the machine it was run on has no llvm-tools, so it was run with LLVM 21's tools (the toolchain's own LLVM version) on `PATH`; a host without them, CI included, skips that test with a visible reason. Each per-mutant time cap of a Rust file in the sandbox is now floored at three times the warming run, as go's is. A command naming its own `--target-dir` (which cargo prefers to the variable) and one corral cannot read as cargo (a shell wrapper, an `env` prefix) share none, and the record says why; a project's `build.target-dir` is overridden by the variable (measured). The record's wording for an unshared cache changes for every language: "the test command cannot be read as one that forbids a cached result", where it said it "cannot be given the flag that forbids" one, which a cargo command has no need of. Not run: a larger crate's timing in the sandbox, the evidence pass's timing, and macOS (whose sandbox shares no cache). Verdict generation 62.
- **corral now uses DuckDB 2.0.1 (LTS) for its local stores, through the driver's new home, `github.com/duckdb/duckdb-go/v2`.** It was on DuckDB 1.4.1, whose LTS support ended on 2026-11-17; 2.0 is supported until at least October 2027. Your existing stores need nothing: on copies of eleven real stores (the cache, bugcatch, build, criticscore, memory and the rest), 2.0.1 read every table, wrote to each, and DuckDB 1.4.1 then read all of them, including the new rows, because 2.0 keeps a file it did not create in that file's own format (storage version 64 here). A store that 2.0 creates is in 2.0's format and an older corral cannot open it: 1.4.1 refused one with "Trying to read a database file with version number 999 … The database file was created with an newer version of DuckDB". So once a new corral has created a store, going back to an older corral means deleting that store (the cache rebuilds itself; the ledger, not these stores, is the record). One query form changed: full-text search in the memory and repository-index stores filtered on its `match_bm25` score by alias, which 2.0 refuses ("Alias "score" referenced - but the expression has side effects"), so the score is now computed in a subquery. The 2.0 migration guide's other changes (an error inside a transaction aborts it, untyped `NULL` in `CREATE TABLE AS`, partial-match `~`, `//` and `%` by zero, `MERGE` with several matching rows, `X'…'` literals, single-arrow lambdas) were searched for in corral's SQL and none is used; every transaction already rolls back on its first error. The browser-safety checks that keep DuckDB out of the browser build now also forbid the driver's new paths. The `/warehouse` page's DuckDB-WASM is unchanged.
- **The public ledger can be read without a checkout.** docs/corral/github-action.md now shows one DuckDB query that lists a public `corral/ledger` branch through GitHub's tree API and reads every signed entry over HTTPS; run as written on 2026-11-24, before that day's checkpoint pruned the branch to one genesis entry, it returned 122 audited files from corral's own branch. It reads entries as written: it checks no hash, link or signature and does not apply a later retraction or adjudication (`corral verify` and `corral scans` on a checkout do). Measured the same day on one machine, also before the checkpoint: reading the 18 entries of corral's and three campaign forks' branches (about 810 KB), with the list fetched once beforehand, took a median of 200 ms on DuckDB 2.0.1 and 242 ms on 1.4.1 over 15 interleaved runs each.
- **A Rust or Swift workspace pool is one tree when git does not ignore the language's build directory.** On `--substrate workspace` with more than one tree, a Rust checkout whose `target/` (beside a `Cargo.toml`) git does not ignore used to be copied into every tree, build output and all, and a Swift `.build/` (beside a `Package.swift`) would have been too. The pool is now one tree, the checkout, and the file's `concurrency:` line names the directory; ignoring it in git gives the trees back. When the pool does keep its trees, the same line now says which build directory each tree builds for itself, from scratch. The rule and the note follow the audited file's language only: Python, Go, JavaScript, TypeScript, Ruby and PHP declare no build directory and see no change, so a Python file in a repository with a Rust extension keeps its trees whatever `target/` holds (a Python test that runs cargo itself is not covered).
- **A Swift pool is one tree when the checkout has no `Package.resolved` to give its trees**: when it is missing (or a symlink, or above the copied directory), and `Package.swift`, or a local `path:` package it names, declares a dependency it would pin (anything but a local `path:` one). Each tree builds its own `.build`, so without that file each would resolve the dependencies for itself. A package with nothing to pin keeps its trees. A `path:` the reading cannot follow (not a plain string, absolute, outside the package, a cycle, no readable manifest) counts as one that pins. The scan also names the dependencies `Package.swift` pins to a branch when there is no `Package.resolved`, since SwiftPM then resolves each branch to whatever it holds at the run. The language-support page has a row for this, "Keep workspace trees on the checkout's locked dependency versions (one tree when they would not hold the lockfile)": Swift has it, Rust has it too (below), and every other language says why not. One git ignores is copied into each tree; see the Rust entry. A pool is built only inside a graded file's run, and no Swift audit has run, so this rule and its scan lines have been seen only in tests.
- **Rust: workspace trees build the dependency versions the checkout's `Cargo.lock` locks.** Each tree builds its own `target/`, and a tree without the checkout's `Cargo.lock` resolves the dependencies afresh: on cargo 1.90, a crate whose `Cargo.lock` pinned itoa 1.0.1 built itoa 1.0.19 in a copy without it. corral finds the nearest `Cargo.toml` at or above `--repo-dir` (or, when there is none, the one nearest the audited file below it) and asks cargo where its lockfile is (`cargo locate-project --workspace`: the workspace root for a member crate, the package for one in `workspace.exclude`, the path `package.workspace` names) rather than reading the workspace's members a second time; paths are compared with symlinks resolved, as cargo prints them. A `Cargo.toml` that mentions `dependencies` anywhere, or declares a `[workspace]`, counts as one that pins. Most Rust libraries have git ignore `Cargo.lock` (indexmap-rs/indexmap at 41a8708 and rust-lang/regex at fde4946 both do), so a lockfile git ignores is now copied from the checkout into every tree, for Rust and Swift alike, and the pool's note says so; until now an ignored lockfile made a Swift pool one tree. A checkout with no lockfile to copy, one that is a symlink or under a symlinked directory (never written through), or one above the copied directory gets one tree, the note naming the file. Where cargo cannot answer (not on PATH, or a manifest it refuses), the lockfile is looked for beside the nearest `Cargo.toml`. The language-support page's lockfile row now has Rust. Checked by tests on real git checkouts and by reading where the lockfile is on indexmap and on regex's members; no audit has run a pool with a copied lockfile.
- **Ruby: workspace trees build on the gem versions the checkout's `Gemfile.lock` locks.** A tree without it has Bundler resolve the Gemfile again among the installed gems: on Ruby 3.3.8 and Bundler 2.5.22, with rspec-core 3.13.0 and 3.13.6 installed, `bundle exec rspec` ran 3.13.0 in a checkout whose `Gemfile.lock` pinned it and 3.13.6 in a copy without it. The lockfile beside the nearest `Gemfile` is put in every tree as Rust's is (copied when git ignores it), and a checkout with none gets one tree, the note naming it. Every Gemfile counts as one that pins, since it is Ruby code corral does not read; a test command that does not go through Bundler reads no `Gemfile.lock`, so for it the rule only costs trees when the checkout has none. A project using `gems.rb`/`gems.locked`, or `BUNDLE_GEMFILE`, gets no rule. Checked by tests on real git checkouts; no Ruby audit has run a pool with a copied lockfile.
- **`.build` and `.swiftpm` directories are skipped in every repository, unlisted.** They are SwiftPM's build and dependency directories, and are now among the dependency directories (like `node_modules`) that a scan does not walk, read or review and does not list in the record. This holds in a repository of any language, for a directory of either name at any depth, tracked by git or not: a file under one leaves the record with no row.
- **A capital `Tests/` directory is a test directory for every language.** Swift's test directory joined the rule every language shares, so in any repository a binary file under a `Tests/` path segment is copied into the sandbox, as one under `tests/` already was, and under `--diff-base` a changed file there counts as a possible test, which can cost one instrumented run.
- **`.swift` files in a repository of another language are Swift sources.** Each gets a row (`no-paired-test` unless a Swift test pairs with it), and the `languages detected` lines gain a Swift line. When no `--` test command is given, such a repository spans two languages, so the evidence pass is skipped with that reason and every file is graded by the whole suite, as in any repository that mixes languages; giving the test command (`-- pytest`, say) chooses the language again. Seen on a dry run of a three-file Python repository with one `.swift` file.
- **Rust: a coverage export that is empty or cut short is reported as coverage unavailable, not read in part.** Rust's coverage now goes through the llvm-cov reducer it shares with Swift, which accepts an export only when it ends as llvm-cov ends one. A complete export reduces to the same report as before.
- **`certify --repo` without `--goals` names the goal-deriver on the entry's roster.** `ModelsByRole` on the ledger entry, and the roster in the statement `--attest` writes, now hold `goal-deriver` with the model that derived the goals, so how `--models` chose it is attributed to a model. With `--goals` no deriver runs and none is named. `corral models rank` therefore lists such scans under the goal-deriver, which it reports as not scored, and no scored seat's ranking changes.
- **`demo` does not require `--writer-model` and `--mutant-model` when `--models` is given**; `certify --local` refuses any seat the pool cannot fill.
- **`corral doctor` says what it cannot check.** On a failed sandbox check, and when every check passes, it says its sandbox and toolchain checks rehearse a jailed run and cannot check a `certify --repo --substrate workspace` run, while its seat, credential and pairing checks apply to that run too. Without `--code`, a failed sandbox check also says to pass one to have doctor say whether corral's sandbox runs that file's language at all.
- **`corral models rank` says it is "disclosure; selection only through `--models`, among models the operator named on that run"**, where it said "disclosure, not selection". The command itself still seats nothing.
- **A file the grammar could not parse between its functions gets no signatures, in every language.** The parser corral reads functions with does not fail on code it cannot parse: it sets that code aside and goes on, and code set aside between two functions may hold functions that were never read. Such a file used to get the functions that were read, taken as all of them: a budget from part of its complexity, generator seats that were each shown only their own functions' lines (so nothing showed the set-aside code to any of them), and exam coverage that counted the functions read as the whole file. Now the file is treated as one corral has no reader for: one generator seat over the whole file, the default budget, exam coverage not measured. The run says why on its regions line (`regions: 1 generator seat (whole file — no symbol surface: … lines 14-312 are not inside any function it read)`), and `certify --repo --dry-run --json` gives the same reason as `complexity_unread` where it leaves `complexity` out; the ledger entry records no symbols for the file but not the reason. Code the parser sets aside inside a function still counts as read. Measured 2026-11-20: on taplin/Lariat at be0c5fd the Swift grammar set aside lines 14-312 of `Sources/LassoParser/LassoParser.swift`, a whole struct; of 4077 Rust files in a checkout of warpdotdev/warp, 64 had code set aside outside every function; of 1093 Go files in this repository's `internal/`, none did.
- **One-time cache miss.** `reposcan.VerdictGeneration` is now 55 (rc.35 shipped 47): a PHPUnit data set's killing test is now named without its printed arguments and confirmed by running that data set alone (see Fixed), so a recorded `killed_by` for a data set changes form; PHPUnit runs now write PHPUnit's JUnit record and the killing test is read from it (see Added), which names one where a testdox configuration hid it, and the printed-only errors the record leaves out (a throwing `setUpBeforeClass` or data provider) are now named after every id the record gives, and under `--reverse-list` (where PHPUnit prints each section in reverse and the record does not change) the first named error is the record's first, so a PHPUnit `killed_by` can name another failing test of the same run; `swift test` runs now write swift-testing's record and a swift-testing killing test is recorded by its listed id (see Added), so a recorded Swift `killed_by` changes form, and on a run where both XCTest and swift-testing fail the first named test is now the record's swift-testing one where it was the XCTest one printed first; `node --test` runs now write node's JUnit record and the killing test is read from it, by the id the printed report already gave, and a failing todo test is no longer named (see Added); jest and rspec runs now write the runner's JSON record and the killing test is read from it by the id the printed lines gave, except that a jest test whose title holds ` › ` is now named with that title whole (see Added and Fixed); `cargo nextest run` runs now write nextest's JUnit record and the killing test is read from it by the id the printed lines gave, and it can now be a test that failed every retry, aborted or timed out, or another failing test of the same run than the first printed (see Added); go test's printed reader now takes a `--- FAIL:` heading that ends a line it does not start, so a go `killed_by` that was empty or named a later failing test can name the test whose heading it was, and go's killer command declines a command that filters by name in any spelling go reads, whose kill is then confirmed by repeating the run (see Fixed); a Rust source whose tests are inline or that has no test module is now audited (see Added), and a Rust file that also holds an inline test module grades a different exam; rspec, PHPUnit, cargo test and cargo-nextest now confirm a kill by the killing test alone and cargo test and cargo-nextest salvage a partly failing authored test (see Added), and jest, vitest, mocha, rspec and cargo-nextest runs now carry report flags (see Fixed), which can change a verdict on a project whose config hides the failure lines; the verdict gained `SeatedBy` and `SeatEvidence`, the mutant compile gate now checks the developer's test (below), which can change a TypeScript verdict, and a Swift file's exam, and that of a file in any language the grammar could not parse between its functions, now comes from what corral reads of its functions (above). Every cached verdict is measured once more.

### Fixed

- **`corral verify --ledger` (and `corral ledger verify`) now says how many entries a key actually verified.** A chain is still intact when some or all of its entries are unsigned (an entry written where no certify key was configured is disclosed, not failed), but the summary printed only `N entries, chain intact` and a note that every entry present "verifies", so a chain of unsigned entries checked against `--pub` read as verified by that key. A line under the total now counts them, for example `· signatures: 0 verified against the --pub flag, 2 UNSIGNED (…)`, and the note says that an unsigned or unchecked entry is vouched for by no one. The total's own line and the exit code are unchanged.
- **A killed run on the workspace substrate no longer leaves corral's temporary files behind.** corral's wrappers around a run (the record and report hooks, the coverage and unit-listing scripts) removed their temporary directory in an EXIT trap, which never runs when the run is killed, so every timed-out run, and every mutant run stopped at its first failing test, left one in the host's temporary directory. They now make it inside a directory the workspace runner makes for each run and removes itself (`CORRALAI_RUN_TMPDIR`). `stdbuf` is given that directory too: the Rust coreutils' `stdbuf` (uutils 0.10.0, Ubuntu 26.04's) left an empty directory in TMPDIR on every run, killed or not. The suite's own TMPDIR is left as the operator set it. A jailed run is unchanged: its temporary files go with the jail.
- **`certify --repo`'s count of proven gaps now matches the files listed under it.** The summary line left out every file whose run timed out, but a timed-out file whose pool scored before the deadline lists its proven gaps and prints each test, so on the Swift run of 2026-11-29 the summary said 12 proven gaps over file lines that showed 19. The total now counts exactly the files whose line prints a count: a timed-out file whose pool never scored still prints none and is still left out.
- **A run now says when its mutants stop at their first failing test, not only when they don't.** corral logged a line when fail-fast was asked for and not used, and nothing when it was, so a run's output left every pass that used it to be read from silence. Each pass that uses it now logs `adequacy: fail-fast (<how>) used: each mutant's run stops at its first failing test`. It is still a log line, not a verdict field: fail-fast changes how long a run takes, not what it measures.
- **Swift on the workspace substrate: a file is never changed within the second it was last written.** Swift 6.3.2's build judged a source unchanged when it was rewritten inside the same whole second, and kept the object compiled from the bytes before: after a Swift mutant's run stopped at its first failing test about half a second in, the original was put back at once and the next run printed `Build complete!` without compiling the file and ran the mutant's code (2 of 6 runs; none of 5 when the file was written in the next second). Any run shorter than a second could meet it, in either direction: a mutant written in the second its original was could have been graded as the original. For Swift, corral now waits for the next second (and 50 ms past it) before it writes new bytes over a file, or puts the old ones back, when the file was written in the current second. It costs up to a second per write, only to a run shorter than that, and a mutant's recorded grading time includes it. It is declared by the Swift plugin, not applied to every language: no other language's build has been seen to judge a file this way, and the wait made corral's own test suite run past its 10-minute limit.
- **A run killed for a timeout no longer leaves a test process running.** corral killed a timed-out run's process group, and `swift test` starts each test runner in a group of its own (Swift 6.3.2 and 6.4.2), so the runner went on running, on the workspace substrate in the tree the next mutant was graded in. On Linux corral now also kills every process descended from the run, pausing each as it is found so that none can start another before the kill. On macOS, with no `/proc` to read, it is still the group alone.
- **Go on `--substrate workspace`: a test result go stored earlier is no longer read as a run.** The workspace runs in your checkout with your own `GOCACHE`, and corral ran your `go test` command there as you typed it, so without a `-count` go reported the result it had stored for unchanged code (`(cached)`) instead of running the tests. Unchanged code is what the baseline, its stability runs and the re-run that confirms a timed-out kill all run. So a per-mutant time limit could be sized from a baseline that took no time, a flaky suite could pass its stability check without running, and a mutant cut off at that limit could be confirmed as killed by a re-run that also replayed. Reproduced with a real go on a real workspace pool (`TestAWorkspaceGoBaselineThatReplaysCreditsAFalseKill`): run as typed, a mutant no test checks was credited as a timeout kill; with the fix it survives. Every `go test` and `gotestsum` command on the workspace now gets `-count=1`, the rule the sandbox already used when its runs share a cache: it is added only when you gave no `-count` of your own (any `-count` you give is kept as written), and a command corral cannot read (`sh -c`, an `env` prefix) runs as given, which the scan header now says. Verdict generation 64, so earlier workspace Go verdicts are measured again.
- **go test: fail-fast is added before the operator's `-args`, so it is used.** corral appended `-failfast` to a mutant's `go test` command, and in a command such as `go test ./... -args -update` that put it after `-args`, where every word is the test binary's: the binary refused it (`flag provided but not defined: -failfast`) and a passing suite exited 1. The probe run before the mutants caught it, so no verdict was wrong, but fail-fast was dropped for the file and every killed mutant ran its whole suite. It now goes where go test's options end, before `-args` (or `--args`, or a `--` before it), the same place the run cache's `-count=1` already went, and the two share one rule. The salvage rerun's `-skip` had the same fault and is placed the same way, and an operator's name filter is now looked for in every spelling go reads among go's own words (`-run`, `--run`, `-test.run`, `--test.run`, and the same for `-skip`), and after `-args` in the spellings the test binary reads itself (`-test.run`, `--test.run`, `-test.skip`, `--test.skip`; go 1.26.7: `go test -run '^TestA$' . -args -test.run=TestB` ran TestB); a plain `-run` or `-skip` after `-args` is a flag the binary does not define and filters nothing. The command that runs a go killing test alone did neither: it looked for `-run` alone, over the whole command, so an operator's `-test.run=X` or `--run=X` was missed, and since go takes the last name filter given (go 1.26.7: `-run '^TestB$' -test.run=TestA` ran TestA), the killer ran the operator's selection rather than the killing test; it now declines such a command, whose kill is confirmed by repeating the run, and declines one with `-test.run` or `--test.run` after `-args`, which the test binary reads and which overrides go's own `-run`; it is built for one whose plain `-run` comes after `-args`, which filters nothing. Run on go 1.26.11: the placed command passes, and the appended one exits 1. A test-binary `-failfast` after `-args` no longer reads as the operator's own fail-fast.
- **go test: a failing test whose output did not end in a newline is named.** go prints a test's `--- FAIL:` heading right after whatever the test itself wrote, so a test that printed `partial line no newline` and failed produced `partial line no newline--- FAIL: TestNoNewline (0.00s)`, and corral, reading only lines that start with `--- FAIL:`, skipped it: the killing test was empty, or a later failing test, and under fail-fast (one failing test per run) it named nothing. A heading in go's own shape (`--- FAIL: <name> (<elapsed>)`) that ends a line is now read wherever it starts, for the killing test and for salvage alike, and on a line where a test printed a heading of its own, the name is the heading go printed after it (capture `go-fail.txt`, go 1.26.11). A `t.Log` or `t.Error` line (`f_test.go:9: ...`) that ends in that shape is the test's message and names nothing, since go ends such a line before it prints its own heading. Still read as a failure that go did not report: a line a test printed itself with `fmt.Print` (not `t.Log`) that starts with `--- FAIL: `, or that ends in go's heading shape, names the test it spells whether or not that test failed; the printed lines cannot tell it from go's. And the converse: a test that printed, with `fmt.Print` and no final newline, text starting like a `t.Log` line (`f_test.go:9: `) has go's real heading follow on that line, which is then read as the test's message, and names nothing.
- **node --test: a todo test that fails is no longer named as the killing test.** node does not fail a run for a todo test (`t.todo`, or `{ todo: true }`) whose body fails, and marks it `# TODO` in its TAP report, but corral's TAP reader named it like any failing test, so a run killed by another test could record the todo as its `killed_by`, and salvage could skip it. It is now named by neither the TAP reader nor node's JUnit record (where node writes it with a `<skipped type="todo">` beside its `<failure>`); node 23's spec report already left it out (capture `node-hook-fail.txt`, node 22.23.5).
- **jest: a test whose title holds ` › ` is named whole.** corral read the killing jest test from the printed `●` heading, where jest joins the titles with ` › `, so a title holding that separator (`it('a › b')` inside `describe('Sep')`) was split into the wrong id, `Sep::a::b`: the command built to run it alone selected no test and the kill was confirmed by repeating the run, and the salvage skip missed it. On a run the jest hook wraps (see Added), the id comes from jest's JSON record, `Sep::a › b`, and the killer command selects that test (`^Sep a › b$`). A run the hook does not wrap still reads the printed heading.
- **PHPUnit: a kill by one data set of a test is confirmed by running that data set alone.** corral named a failing data set the way PHPUnit prints it, `FTest::testData with data set "two" (2)`, and the parenthesised part is the data set's arguments, not part of its name, so the command built to run the killing test alone matched no test: on PHPUnit 11.5.57 it printed "No tests executed!", and the kill fell back to repeating the run. The arguments are now dropped from the id (`FTest::testData with data set "two"`, `... with data set #2`), cut after the data set's name so that parentheses and quotes in a name or an argument stay where they belong, and that command runs exactly the one data set (run on PHPUnit 11.5.57 for a named data set, one whose name holds parentheses, and an unnamed one). A data-set name that itself contains `" (` is still cut short, and its kill falls back to repeating the run as before.
- **`certify --repo` prints what the suite said when the audit's own baseline fails.** A file whose unmutated baseline passed the check before the audit and then failed in the audit's own run printed only "baseline failed — not graded", although the suite's output was at hand; `certify --local` and the check before the audit already print it. It now prints "baseline failed in the audit's own run of the unmutated code — not graded. The suite said:" followed by that output, with the same missing-dependency hint the other two give, and the bare line only when the suite printed nothing. Seen on a paid audit of vapor/vapor at `e4a5b705` (Swift 6.4.2 in a container, 2026-11-21): `Sources/Vapor/HTTP/Headers/HTTPMediaType.swift` was not graded and the run gave no reason; rerun by hand, its test target had trapped in a server thread (`Fatal error: Deinited NIOAsyncWriter without calling finish()`). The output is printed, not recorded: the ledger entry still records the reason `baseline-failed` and never the suite's output.
- **Rust and Swift coverage no longer leaves out a project directory whose name matches `.build` or `.swiftpm` with another character for the dot, under gawk.** The llvm-cov reducer took its skip pattern through `awk -v`, which processes escape sequences, and gawk turned `\.build` into `.build`, a dot that matches any character (warning ``escape sequence `\.' treated as plain `.'``, seen in CI), so a top-level `Xbuild/` was skipped as SwiftPM's build directory; mawk kept the pattern. The reducer now reads the pattern and the working directory's paths from its environment, which neither awk rewrites. Run under awk, mawk and gawk in the tests.
- **jest, vitest, mocha, rspec and cargo-nextest: a project config that replaces the default reporter no longer hides which test killed a fault.** corral reads the killing test from the lines each runner's default reporter prints, and a project can replace that reporter: jest's or vitest's `reporters` list, a `.mocharc` `reporter`, an `.rspec` `--format json` or `--format failures`, a nextest profile with `status-level` and `final-status-level` set to `none`. On such a project no killing test was recorded, each kill was confirmed by repeating the whole grading run, and salvage could keep none of an authored test's passing cases. corral now adds the runner's own flag to every command it grades with, as it has added `-rfE` to pytest's since rc.34: `--reporters=default` (jest), `--reporter=default` (vitest), `--reporter spec` (mocha), `--format progress` (rspec), and `--status-level pass --final-status-level flaky` (nextest's own defaults, so an unconfigured project prints exactly what it did). The flag on the command line wins over the project's setting, so that setting does not apply to corral's runs; what passes and fails is unchanged, and the scan line says when corral adds one. It is placed at the runner's word, its entry script (`node ./node_modules/jest/bin/jest.js`) or nextest's subcommand, before the runner's own `--`. A command run through a package script (`npm test`), wrapped in `sh -c`, or behind `make` gets nothing, as before. Verified on jest 30.5.2, vitest 5.1.0, mocha 12.0.3, rspec-core 3.13.6 and cargo-nextest 0.9.148: each runner was run on a fixture whose config hides the lines, without and with the flag, and with the flag corral's readers name what they name under the default reporter (`internal/lang/testdata/runners/report-*.txt`). The language-support row "Name the killing test whatever the project's -r report setting" is now built for JavaScript, TypeScript, Ruby (through rspec; minitest's output can still be replaced by a reporter installed in the project's own test helper, which no flag undoes) and Rust (through nextest; `cargo test` is not exposed). PHP still has no flag to add.
- **"evidence-paired 0" after a Swift or Rust unit pass now says that adding a file by evidence is not built for that language.** It printed a bare 0, which reads as "the evidence found nothing more to audit". On taplin/Lariat (a free dry run on 2026-11-19, Swift 6.3.2 in a container on one 32-core machine) the units executed 40 files under `Sources/LassoParser`, one of them paired by name, and none was added, because which file of a Swift test target an authored test would go in is not built. Rust adds nothing either: a Rust source with no separate test file would have its test written into the source itself, which corral does not do, so the scan excludes it first. The count line now ends `— Swift: adding a file with no paired test by evidence is not built, …` (or `Rust:`), from one function every language goes through. The language-support page gains the row "Add a file with no paired test to the audit when the evidence shows a test executes it", declared by each language (`lang.EvidencePromoter`) and checked by a test that runs the landing code on a sample for every language: Go, Python, JavaScript, TypeScript, Ruby and PHP have it; Rust and Swift say why not. The evidence-pairing page gains the Lariat run. A Swift file a test target executed that evidence cannot add is recorded under its own reason, `evidence-pairing-not-built` (evidence `coverage`), in the `--json` inventory and the signed rows; on taplin/Lariat (the same kind of run, 2026-11-19) that is 55 files, with 4 left `no-paired-test`. Languages that can add a file keep `no-paired-test`, and Rust's sources keep `test-landing-not-built`. Nothing about which files are audited changes. (Swift now adds such files, and so does Rust since its inline landing; see Added. `evidence-pairing-not-built` is then reached by no shipped language, and the count line's note by none either.)
- **A mutant that breaks only the tests' build is no longer counted as a kill.** The compile gate that runs before each mutant's suite used to check the source file alone, so a mutant that still compiled but changed something a test calls (a signature, a type) failed the suite's build and was scored as caught. The gate now checks the developer's own test beside the source: TypeScript type-checks it against the mutant, and such a mutant is invalid and leaves the denominator. Go and Rust already built the tests and are unchanged; Python, Ruby, JavaScript and PHP also check the test file, which a mutant never changes. When the gate's check rejects the developer's test as it stands (measured with oxlint 1.87.0 run by hand: its `no-undef` rejects a Jest test's `describe`, `it` and `expect`; the same holds by construction for a TypeScript test with type errors that only a type-stripping runner loads, which was not run), the gate falls back to the source alone for that file, as before, and the run's log says so and names the test; mutants that break only that test's build are then graded by execution for that file.
- **CI no longer runs an unverified `rustup-init` when its checksum fails.** `scripts/ci-provision-test-toolchains.sh` ran the Rust install in a `( set -e; … ) || echo …` subshell, and bash ignores `set -e` inside a command whose status `||` tests, so a `rustup-init` that failed its SHA-256 check was still run as root (reproduced in a clean Ubuntu 24.04 container with a tampered download), and a cargo-nextest archive that failed its check would still have been unpacked into `/usr/local/cargo/bin`. Each multi-step install now runs its subshell on its own and reads its status on the next line, so a failed check leaves that toolchain absent and its tests skip.
- **The test-writer is told the file its test is written to.** When a file of corral's own from an earlier audit was still in the jail's copy, the authored test is written under a new name, but the writer was told the old one, and PHP's prompt told it to name its class after that old file, which PHPUnit would not load from the new one. No run was seen to fail this way; it was found by reading the code.
- **The top-level usage says what `corral models rank` reads.** It said `--db` reads a warehouse "instead of the local bug-catching ledger", which stopped being the default source in rc.34. It now says `--db` reads a ledger directory or warehouse instead of this machine's ledger, and names `--source ledger|scorecard`.
- **`corral mcp` starts in a second agent session.** The findings server opened the local findings store read-write and held it for as long as it ran. DuckDB allows one read-write process per file, so the first session's server locked the store: every later session's server failed at start-up with `Could not set lock on file`, and `certify --local` could not record findings while any agent session stayed open. The server now opens the store read-only for each tool call and closes it before answering, so an idle server holds no lock.
  - *What still fails.* DuckDB does not let a reader share the file with a process that is writing it. A tool call made while `certify --local` or `corral criticscore confirm|refute` is writing fails, with an error that names the cause and says to retry.
  - *No store yet.* The server no longer creates the state directory or an empty store at start-up. `list_audit_findings` answers `total: 0` and nothing is created.
  - *A store written by an older corral* is read at its own schema, because a reader runs no migration; any `certify --local` brings it forward.

## [v1.0.0-rc.35] — 2026-11-18

### Fixed

- **PHP: a project on PHPUnit 9 or 10 gets test-file evidence.** To learn which test file executes which source file, corral asks the runner which test files your command collects and runs each one alone under coverage. For PHPUnit it asked with `--list-test-files`, an option that exists only from PHPUnit 11. On 9.6 and 10.5 the listing stopped at `Unknown option "--list-test-files"`, so no test file was run alone: a source file was paired with a test by file name only (one with no test of a matching name was not audited at all), and every file was graded by the whole suite. corral now asks with `--list-tests`, which every PHPUnit from 9.6 has, and has PHP itself name the file each listed test class was loaded from, so a test class needs no autoload entry to be found. In a PHPUnit 9.6 project whose only source file has no test of its name, the file went from not audited to paired by evidence with the one test file that runs it.
  - *What the listing run sees that yours does not.* For the listing only, `PHP_INI_SCAN_DIR` gains a temporary directory after any value you set, holding one `auto_prepend_file` setting; the file it names prints each test class's file when PHP exits and does nothing in a process that never loaded PHPUnit. The directory is removed when the listing ends. No graded run is changed.
  - *Group options on PHPUnit 9 and 10.* Those versions ignore `--group` and `--exclude-group` when listing and say so (`The --group and --list-tests options cannot be combined, --group is ignored`), so the list is of every test and not of the tests your command runs. corral reads that sentence as no listing: such a command gets no test-file evidence on 9 or 10, is graded by the whole suite as before, and the scan says why, with PHPUnit's own output. PHPUnit 11 and 12 apply the group options when listing, as `--list-test-files` did.
  - *Where it was run.* PHPUnit 9.6.39, 10.5.67, 11.5.57 and 12.5.44 on PHP 8.5, listing and one-file runs on each; on 9.6.39 also whole scans in the bubblewrap sandbox (`certify --repo --dry-run --evidence`): the project above, and ramsey/uuid at `7a16331`, where the listing named 67 test files and 10 source files became candidates that file names alone had not paired (measured before the pcov fix in the next entry, when 59 of the 67 reported which source files they execute). No older PHPUnit and no older PHP was run, and no audit with models was run on a PHPUnit 9 or 10 project.
  - Cached verdicts are measured again once (`VerdictGeneration` 47).

- **PHP: the coverage run no longer fails tests that PHPUnit runs in a separate process.** To measure which source files a test file executes, corral adds an ini file to the run that turns pcov on. That file named `extension=pcov` whether or not your PHP already loads it, and a second load makes PHP print `PHP Warning:  Module "pcov" is already loaded` on its error stream at every start. PHPUnit fails a test it runs in a separate process (`@runInSeparateProcess`, process isolation) when that process writes to its error stream, so such tests failed under corral's coverage run and passed in yours, and their test files gave no evidence. corral now asks PHP, under the same ini scan path the run will use, whether pcov is loaded, and names the extension only when it is not. Only the coverage runs are changed; a graded run never carried the ini file.
  - *Where it was run.* PHP 8.5.4 with pcov from the distribution package, PHPUnit 9.6.39, in the bubblewrap sandbox on ramsey/uuid at `7a16331`: of the 67 test files listed, 59 gave evidence before this change (the other 8 hold separate-process tests and failed on the warning) and all 67 after, and the source files paired by evidence went from 10 to 11. The branch that names the extension was run with a stand-in `php` that answers the probe "not loaded". The GitHub runner on which the extension was first found missing under the scan path was not re-run.

- **A unit listing that fails prints the runner's output once.** When the listing of test units failed, the scan printed what the runner said on the `units:` line, again on the `selection:` line, and a third time inside the summary line, each copy as many lines long as the runner's output. The `units:` line still prints it in full; the two lines after it now give the reason in one line, the same sentence the record keeps.

## [v1.0.0-rc.34] — 2026-11-18

### Fixed

- **Python: merged proven tests parse when only some of them start with `from __future__ import …`.** When a file has several proven tests, corral hands them back as one merged file, with the imports hoisted to the top in the order first seen. Python accepts a `__future__` import only before every other statement, so one test without the line followed by one with it produced a merged file that is a `SyntaxError`. Each test was still proven by its own run, and the run that checks the merged file on your unmodified code said so (`authored_together: fail`), but the file corral told you to add could not be collected. Found on Kludex/starlette at `271c277`: 7 of 25 audited files. The merge now puts `__future__` imports first. The directive then applies to the whole merged file, including tests whose writer did not ask for it; the merged file is still run once on the unmodified code, which is what catches a test that this changes.

- **pytest: a project that sets its own `-r` report option no longer hides which test killed a fault.** pytest prints a `FAILED <test id>` line only for the report characters `-r` asks for, and its default is `fE`. A project whose pytest config sets its own (Kludex/starlette's `addopts` carry `-rXs`) replaces that default, so its failing runs printed no such line, and corral reads the killing test from those lines. On such a project the killing test was not recorded (`killed_by` empty for every kill), every kill was confirmed by repeating the whole grading run instead of by running the killing test alone, and salvage could not see which cases of a written test failed, so it kept none of them. corral now adds `-rfE` to every pytest command it grades with, on the default sandbox and under `--substrate workspace` alike, after the command's own options and before a `--`; pytest keeps the last `-r` it is given, so this wins over the project's setting. What passes and fails is unchanged; only the summary lines differ, so the project's own `-r` setting (and an `-r` in your command) does not apply to corral's runs. The scan line says so when it happens: `pytest: corral adds -rfE to every graded run so it can read which test failed; ...`. Your recorded test command is unchanged. A command corral cannot read (wrapped in `sh -c`, `tox`, `make test`) gets nothing and is graded as before. `--no-summary` or `-p no:terminal` in a project's pytest config still hides the printed lines, `-rfE` or not; the next entry is what answers those. The language-support page has a new row saying, for every language, whether a project's report settings can hide those lines: JavaScript and TypeScript (jest, vitest and mocha reporters), Ruby (an `.rspec` format), PHP (`testdox` in `phpunit.xml`) and Rust (nextest's status levels) can, and corral does not override them yet.

- **pytest: the test that killed a fault is read from pytest itself, not from the lines it prints.** corral learned which test failed only from pytest's printed `FAILED <test id>` lines. Two project settings hide those lines and no flag brings them back (`--no-summary` and `-p no:terminal` in `addopts`, both reproduced on pytest 9.1.1), and a printed line cannot say where an id with a space in it ends, so a parametrized `test_x[a b]` was recorded as `test_x[a`. In all three cases the killing test was missing or wrong, the kill was confirmed by repeating the whole grading run instead of by running that test alone, and salvage could not tell which cases of a written test failed. A pytest command corral grades with now runs through a small `sh -c` wrapper that loads a pytest plugin of corral's own. The plugin records each failing test from pytest's own reports, the wrapper prints that record after pytest's output as `corral-report ...` lines, and corral reads those first. `-rfE` is still added. Your command's words are handed to pytest exactly as you wrote them, and your recorded test command is unchanged. The scan line says so: ``pytest: corral runs every graded run through `sh -c` with a pytest plugin of its own loaded ...``.
  - *What the run sees that yours does not.* `PYTEST_PLUGINS` gains the plugin's name after any you set, and `PYTHONPATH` gains a temporary directory after your own entries (it is set where you had none); one more plugin is registered. A suite that asserts on those could behave differently under corral; for any other suite, what passes and fails is unchanged. The directory is removed when the run ends, except when the run is killed outright (a timeout): then it goes with the sandbox's own `/tmp`, and under `--substrate workspace` it is left in the runner's temporary directory.
  - *The plugin failing to load never changes a result.* If the wrapper cannot set itself up, it runs your command as it was. If pytest cannot import the plugin, it stops before running any test and says so on its error stream (a command that carries `PYTEST_PLUGINS` to pytest but not `PYTHONPATH`, such as `env -u PYTHONPATH ...`, or a project module of the plugin's name that raises when imported); then, and only then, the command is run once more without the plugin, one line says so, and that run's result is the one used, with its failing tests read from the printed lines. A run in which the plugin did not load but the tests ran (a command that drops `PYTEST_PLUGINS`) is never repeated: its result is genuine, and a second run could differ. To see that start-up message the wrapper passes pytest's error stream through `awk`, line by line; standard output is not touched.
  - *What is not wrapped,* and keeps `-rfE` alone, read from the printed lines with the limits above: a command corral cannot read (wrapped in `sh -c`, `make test`, a package script, `tox -e py` with no `pytest` word); `pytest` named behind `tox`, `nox`, `docker` or `podman`, or under `python -I` or `-E`, where the plugin could not load (`tox -e py -- pytest tests` gets `-rfE` after `tests`, as before); and every command on Windows, since the wrapper is a POSIX shell script (`sh`, `awk`, `mktemp`, `mkfifo`, `cat`).
  - *Where it was run.* pytest 9.1.1 on Linux, in the bubblewrap sandbox and under `--substrate workspace`. The macOS sandbox and the container backend were not run. Under pytest-xdist the plugin is written to record on the controller only, and that was not run, because pytest-xdist was not installed where this was built.
  - *Limits.* The record is the last thing a run prints, and corral keeps a bounded part of a run's output. Where a killing test is named, and where salvage reads which cases of a written test failed (see the next entry), it keeps the last 64 KiB (salvage also keeps the first 16 KiB), so a record larger than that loses its first line, or is split by the line that marks what is not shown, and is not read; the printed lines are read instead, and where those are hidden no test is named. Test output could always print a `FAILED` line and can print a `corral-report` block; as before, a kill is credited to a named test only when that test, run alone, fails on the fault and passes on your unmodified code.
  - The language-support page has a new row for this, with what would do the same for each other language (none is built).

- **A written test that fails on your unmodified code is read from both ends of its run, in every sandbox.** When a test corral wrote fails on the unmodified code, corral runs it once more and uses that run's output three ways: salvage reads which cases failed and keeps the rest, the test writer is shown it on a retry, and the check that runs a file's proven tests together records its last 2000 bytes. In the default sandbox that output was the first 16 KiB of the run; under `--substrate workspace` it was all of it, however long. A runner names its failing tests at the end, so in the default sandbox a run that printed more than 16 KiB lost them and nothing was salvaged. corral now keeps the first 16 KiB and the last 64 KiB of that run, with one line between them saying how many bytes are not shown (`[corral: N bytes of this run's output are not shown here]`), and the whole output when it fits, in the default sandbox and under `--substrate workspace` alike. Salvage reads all of what is kept. The test writer is shown the first 16 KiB and the last 16 KiB, so a retry prompt holds at most 32 KiB of a failing run in the default sandbox (where it held up to 16 KiB, all from the start) and under `--substrate workspace` (where it had no bound). Both ends, because some failures are named first: a Go test that hangs under `go test -timeout 1s` with 600 parked goroutines prints `panic: test timed out` and the test's name and then every goroutine's stack, and the last 64 KiB of that run name no test; that run is in the test suite, in the bubblewrap sandbox and on the workspace substrate. Also run on both: a written pytest test that prints 100 KiB on a project with `--no-summary` has its failing case read (run before this change, the same test read none in the default sandbox). What changes for you: salvage can keep cases it used to discard, so proven counts can rise, and a retry on a noisy run is given both ends of it. The run that names a killing test is unchanged and keeps the last 64 KiB.

### Changed

- **Go audits on the default sandbox reuse the compiled standard library between graded runs.** A Go file's grading runs used to start each from an empty build cache. They now share one, written by at most one run: the developer's own tests on the unmutated code. Every other run sees it frozen (it can read it, nothing it writes is kept), and a run that includes a test corral wrote never writes it, so no mutant, confirmation or authored-test run can change what another reads. What is reused is the compiled standard library, the packages outside the audited tree. The project's own packages and its vendored dependencies were rebuilt on each run, because Go keys them on their directory and each run had its own copy of the tree at a new path; with a bubblewrap that can overlay a directory that is no longer so (see the next entry); a bubblewrap that overlays but cannot place a workspace still reuses only the standard library, and the container backend and macOS share no build cache at all. The cache costs one build cache's worth of temporary disk space per file being audited at once, removed when that file's run ends (a corral process killed outright can leave its `corral-cache-*` directory in the temporary directory). Go keeps test results in the same cache and replays one instead of running the test, so `-count=1` is added to the Go test command whenever the cache is shared and you gave no `-count` of your own (a `-count` you gave, in any spelling, is kept as written: any explicit `-count` already stops a result being stored or replayed), and the cache is shared only when corral can read the command well enough to do that: a command wrapped in `sh -c`, an `env` prefix or a flag corral does not know runs exactly as before. What is graded, how a kill is decided and every count are unchanged. Each audited file's record says what its runs did (`run_cache`: `shared`, or `unshared: <why>`, including `unshared: never warmed` for a file whose cache was mounted but never filled), a file that did not share says why on its own line, and the scan header names the languages that do (only when the scan's test command is one corral can read and the sandbox backend can overlay a directory). Python, Ruby, JavaScript, TypeScript, PHP and Rust runs, and `--substrate workspace`, are unchanged.
- **On Linux, a sandboxed run sees its files at `/corral-work`, and a Go audit's grading runs reuse more of the shared build cache.** With the bubblewrap sandbox, the tree a run works on appears inside the sandbox at `/corral-work`, where it used to appear at a temporary path that was different for every run. The container backend does the same, checked on its command line only, with no container run, and it shares no build cache. macOS (`sandbox-exec`) cannot do this and is unchanged (host path, no shared cache), as is a bubblewrap that overlays but fails a start-up check of placing a workspace, which keeps the host path, and whose shared cache reuses only the standard library: the scan header says so in one line. `--substrate workspace`, the GitHub Action, the vendoring step, `certify <ref>` and the daemon are unchanged. Go keys a compiled package on the directory it was built from, so with a bubblewrap that can overlay a directory, a Go file's grading runs now reuse that file's compiled project packages and its vendored dependencies from the shared build cache, as well as the standard library. The cache is shared under the same conditions as before: one warming run of the developer's own tests on the unmutated code writes it, every other run sees it frozen, and it is shared only when the warming command forbids a cached test result. Paths in failure output, and in what the test writer is shown, now read `/corral-work/...` instead of a temporary path. The host's `TMPDIR` is no longer passed into such a run, which uses the sandbox's own `/tmp`. Because a run of unchanged code is now a full cache hit while a run of a mutant rebuilds what the mutant changed, a mutant's time limit (three times the run of the same command on the unmutated code, at least 30 seconds) is now also at least three times the warming run, the one run that built everything; a mutant that runs out of time is still counted as killed only when the unmutated code then passes within that same limit. The limit can only be longer than before, never shorter. A test the writer hands back that names `/corral-work` is refused and sent back with the reason, as a failed compile is: it would pass in every sandboxed run and fail on your machine. Checked by real-sandbox tests on one Linux machine: Go, JavaScript and Ruby coverage and failure parsing, Go, JavaScript, Ruby (rspec) and Rust unit listing, PHP coverage, and Python and Rust failure parsing give the same answer at `/corral-work` as at the host path. Not checked: Python and Rust coverage (their tools were not visible in the sandbox on that machine), PHPUnit failure parsing and unit listing (PHPUnit was not installed there), Python unit listing (pytest has no unit listing in corral's runner table), the container backend beyond its command line, and macOS, which does not place a workspace.
- **A `certify --repo` ledger entry counts skipped, ignored and test files instead of listing each.** One counted row now stands for every file in a skipped or gitignored directory (one row per directory, whose path is a directory, not a file; a loose gitignored file whose directory is not ignored is counted under `<parent>/*`) and for the test files of one language (one row per language), where an entry used to carry one row per file. An entry no longer writes one row per file for those three kinds, so a repository with a checked-in build tree is not signed row by row for files that were only "not audited". The walk is unchanged and still lists every file; the totals are the same either way, and `corral scans show`, `corral brief` and the record page count the files behind a row. In the warehouse the count is in `corral_audits.files` (NULL means one file), so a query counting files uses `SUM(COALESCE(files, 1))`, not `COUNT(*)`. The scan header says how many files were counted (`record: ...`). `--record-every-file` on `certify --repo`, and the Action's `record-every-file: "true"`, write one row per file as entries did before; it is refused with `--no-ledger` and no `--push`, since nothing is recorded then, and accepted on `--dry-run`, which writes no entry. Entries already written are not touched, and the file format is unchanged: an older corral reading a new entry shows a counted row as one file.
- **One-time cache miss.** `reposcan.VerdictGeneration` is now 46 (rc.33 shipped 42), so every cached verdict is measured once more: a cached Python verdict could carry a merged test that does not compile, or, on a project whose pytest config sets `-r`, `--no-summary` or `-p no:terminal`, no killing test and no salvage, or a killing test's id cut at a space (see the two pytest entries above), or, in any language, no salvage of a written test whose clean-code run printed more than 16 KiB (see the entry above), and a cached Go verdict graded with a shared build cache could hold a mutant credited as killed by a timeout under a cap that is now larger (see the `/corral-work` entry above).
- **`corral models rank` reads this machine's ledger by default.** A bare run used to read the old local bug-catching store, which `certify --repo` never writes to, so those runs were missing from it. It now reads the entries this machine's ledger holds, loading only the rows a ranking reads: on the ledger of the machine it was built on (40 entries) a bare run took 12.0 seconds, where loading the full view had taken 7 minutes 24 seconds on 39 entries. In a bare run "a run" now means one scan, where the old default counted one audited file, so per-run numbers are not comparable with earlier output. Critic precision, and `--local` history from before `certify --local` wrote ledger entries (rc.26), are shown only under `--source scorecard`, which gives the old view; `--db` names a ledger directory or warehouse and cannot be combined with `--source`, and a ledger that does not verify is refused.

## [v1.0.0-rc.33] — 2026-11-15

### Fixed

- **`certify --repo` audits PHP projects again: the positive control used a canary that is valid PHP.** Before grading a file, corral checks that the project's test command would run the test it is about to write, by putting deliberately invalid source at that path and expecting the suite to fail. The canary was `!!!corral canary!!!`, and in PHP text outside `<?php` is not code but output: PHPUnit loaded the file, printed it and passed. Every PHP file was then refused as "your test command does not collect the authored test", which was false (ramsey/uuid, PHPUnit 9.6, 2026-11-15: all 25 files refused; a `_corralTest.php` in `tests/` is collected). The canary is now `<?php !!!corral canary!!!`, a syntax error in every supported language, and `TestCanaryCodeIsInvalidSourceInEveryLanguage` runs each registered language's own syntax check on it (Go, Python, Ruby, JavaScript, TypeScript, PHP, Rust), failing a new language until it names one. The refusal also said "Nothing was spent", which is false on `certify --repo`, where the file's goal is derived first (78.1k tokens on that run); it now says no mutant was planted or test written for the file.
- **`corral-desktop`'s first-run setup page accepts a save only from itself.** The page that asks for the brain address and token listens on a random loopback port, and its `/save` took any POST. A browser lets any web page submit a form to `127.0.0.1` without a preflight, so while the setup window was open another page could have saved a brain of its choosing into `~/.config/corral-desktop/config.json`, which every later launch connects to with the saved token. A save, and the launch after it, now need the per-launch token embedded in the page's own form, an Origin matching the page, and a loopback Host (the DNS-rebinding guard). These are the console's own checks, now exported as `console.LoopbackHost`, `console.SameOrigin` and `console.ConstEq`. The brain address must be an `http://` or `https://` URL with a host and no credentials; anything else is refused before it is saved. Found from CodeQL's request-forgery alert on the console's upstream probe, whose user-supplied URL came from this form.
- **vitest 5: salvage skips the failing tests it names.** When a suite fails on unmutated code, corral re-runs it without the failing tests. For vitest it built that skip pattern from titles joined by spaces, which is how vitest 3 names a test; vitest 5 joins them with " > ", so the skip matched nothing it named, and those tests still ran (measured on vitest 5.1.0: two of three failing tests ran). The one-test and killer patterns already accepted both joiners; the skip now uses the same name builder, so the three cannot drift apart. The runner fixtures are re-captured on vitest 5.1.0 and mocha 12.0.3, and the vitest and mocha rows on the language-support page say so. That also lifts the fixture tooling off vitest 3.2.7 and mocha 11.8.0, whose dependency trees carried twelve Dependabot advisories (two critical, in tinypool); `glob` and `minimatch` are overridden to their first patched releases. `deepmerge`, pulled in by jest, has no patched release, so one low advisory remains.

## [v1.0.0-rc.32] — 2026-11-15

### Breaking

- **No vendor is guessed from a model's name: a hosted seat is named `vendor/model`.** Every seat flag (`--writer-model`, `--mutant-model`, `--critic-model`, `--derive-model`, `--shadow-model`, `--shadow-writer-model`, the shadow pools, `review`'s `--reviewer-model` / `--verifier-model`) and every Action `*-model` input that named a cloud model bare must now say which vendor serves it: `anthropic/claude-sonnet-5`, `google/gemini-3.6-flash`, `openai/gpt-6`. The vendor set is closed (`anthropic`, `google`, `openai`), so an ollama name with a slash (`hf.co/…`, `library/…`) is never read as one. The seat is still recorded as the bare model (`claude-sonnet-5`) in the roster fields, so `--prior` matching is unchanged; where it was served from is recorded beside it, and the cache key names it (see Added). A bare cloud name is refused before any sandbox, store or spend: `--writer-model "claude-sonnet-5": no declared source serves this model, and corral does not infer a vendor from a model's name — declare it in .corral/models.json, name a hosted model as vendor/model (anthropic/…, google/…, openai/…), set OLLAMA_URL to the daemon that serves it, or pin MODEL_BACKEND` (on `certify` it ends `pin MODEL_BACKEND, or place the seat with --local-endpoint`). Why: the old rule routed a name by its prefix, so a local `gpt-oss:20b` with no declared source went to OpenAI, and with `OPENAI_API_KEY` exported the audited source would have been sent to api.openai.com before anything failed. The guess decided where code and a credential went. A pinned `MODEL_BACKEND` gateway still takes any seat verbatim, `anthropic/…` included. Library surface: `agentbackend.ForModel` is replaced by `ForVendor(vendor, model)`; `ForSeat` takes an agent seat or `vendor/model` only; `VendorOf` answers for agent seats only; the same-vendor disclosures read the provider the resolver recorded and stay silent where none was; `scripts/criticbench -model` takes `vendor/model` for a hosted model. The daemon's `certify --adversarial` verdict no longer prints the "every graded seat is X" line, because that path resolves no provider and the line is no longer read off model names. The daemon's staffing planner made the same guess; see the next entry.
- **The daemon's staffing planner assigns only models you declared, and never guesses a backend from a name.** The planner (the console's "choose agents" button, and `StaffingManager.Staff`) used to turn any model name it proposed into a backend by its spelling: `claude` meant anthropic, `gpt` meant openai, and `gemini` also meant openai, which was simply wrong. That backend is what `corral-agent` receives as `MODEL_BACKEND`, so a local `gpt-oss:20b` would have been staffed onto OpenAI. Its candidates are now only the models the `OLLAMA_URL` daemon lists (served by that daemon) and the models declared with a backend in `CORRALAI_ROLE_MODELS` (`role=backend:model`, shown to the planner as `backend/model`). A proposal that is not one of them exactly is discarded and the role left unstaffed. Clamping no longer swaps in a "close" pulled model by prefix, no longer prefers a pulled qwen by name as the stand-in, and no longer fills a role the planner skipped. When listed local models exceed the GPU, they are consolidated onto the smallest model the planner itself proposed; a declared ref is never swapped, and if any proposed model's size cannot be read from its tag (it used to be assumed 7B, so `gpt-oss:20b` was costed at 4.9 GB) the fit is not checked at all. With no candidates the planner is not asked and the refusal names both variables, and a pass that leaves `security-breaker` or `correctness-reviewer` unstaffed fails instead of reporting success. Declared models are matched to their leaderboard evidence (workers report the bare name), instead of always reading as untested. The planner's prompt no longer suggests models (`qwen2.5-coder:7b`, `llama3.2:3b`) or vendors. With `OLLAMA_URL` unset nothing is listed; it used to fall back to `127.0.0.1:11434`. An unreadable RAM size is reported as unknown instead of 16 GB. With no planner configured, `/api/mission/propose_staffing` returns 503 instead of four hard-coded local models. The console's composer no longer reads a backend from an agent's name and no longer offers a stand-in agent list when none has reported.
- **The daemon's narrator has no default backend, model or address either.** `llm.FromEnv`, the daemon's own LLM client (ask-a-bee debriefs, the staffing planner, learn drafts, the fleet oracle, the control stage), fell back to ollama at `127.0.0.1:11434` running `qwen2.5-coder:7b`, sent an unknown `MODEL_BACKEND` to ollama, and read `OPENAI_API_KEY` and `api.openai.com` for `gemini` and `openrouter`. It now resolves through `agentbackend.EndpointFor`, the same rules `corral-agent` applies: with `MODEL_BACKEND`, `AGENT_MODEL` or the backend's own key or address missing, the narrator is off, and the daemon logs why at startup (`narrator: off (…) — agentbackend: MODEL_BACKEND is not set — …`).
- **corral no longer has a default backend, agent model or Ollama address.** `MODEL_BACKEND`, `AGENT_MODEL` and `OLLAMA_URL` used to fall back to `ollama`, `qwen2.5-coder:7b` and `http://127.0.0.1:11434`; that was a decision nobody had made, and it is how a model meant for a local daemon reached OpenAI. `agentbackend.FromEnv` and `corral-agent` now refuse (`corral-agent` exits 2) and name the variable to set, e.g. `agentbackend: MODEL_BACKEND is not set — set it to one of ollama, openai, openrouter, gemini, anthropic (alias claude) (there is no default backend)`. An unknown `MODEL_BACKEND` is refused instead of quietly meaning ollama; `claude` is accepted as an alias of `anthropic`.
- **A bare local model name resolves only from a source you declared.** `--mutant-model`, `--writer-model`, `--critic-model` and `--derive-model` values that are not a registry alias, a coding-agent seat or a `vendor/model` name are served only by one of: an entry in the model registry (`.corral/models.json`, `CORRALAI_MODELS` or `CORRALAI_MODELS_FILE`), an `OLLAMA_URL` whose daemon lists the model, a pinned `MODEL_BACKEND` gateway, or (`certify` only) `--local-endpoint`. Anything else is refused before any sandbox, store or spend, with the refusal quoted in the entry above. This applies to `certify`, `doctor`, `review`, the shadow pools and goal derivation, which now share one resolver. `review` and the shadow pools used to guess the host's local daemon for an undeclared name; they now refuse it.
- **A set `OLLAMA_URL` that cannot be listed refuses the run, cloud seats included.** Discovery asks the daemon what it serves, so a stale value cannot be told apart from "no seat runs there": `--writer-model "x": OLLAMA_URL is set, but corral could not list models at <url>: <cause> — start that daemon, or unset OLLAMA_URL if no seat runs there`. Unset it if no seat runs on that daemon.
- **`MODEL_BACKEND=openrouter` reads only `OPENROUTER_API_KEY` and `OPENROUTER_BASE_URL`** (else `https://openrouter.ai/api/v1`). It no longer falls back to `OPENAI_API_KEY` or `OPENAI_BASE_URL`, which sent an OpenAI key to openrouter.ai, or the OpenRouter key to whatever `OPENAI_BASE_URL` named.
- **A Gemini seat reads `GEMINI_API_KEY` only, and its URL from `CORRALAI_GEMINI_BASE_URL` or Google's endpoint.** `GOOGLE_API_KEY` and `OPENAI_API_KEY` are no longer read for Gemini, and `OPENAI_BASE_URL` no longer redirects it. Those fallbacks sent one vendor's secret to another vendor's endpoint. (`GOOGLE_API_KEY` is still scrubbed from the jail's environment as a credential.) The GitHub Action's `gemini-key` input already becomes `GEMINI_API_KEY`; a workflow that passed `GOOGLE_API_KEY` through `model-key` must switch to `gemini-key`.
- **`--derive-model off` means no derive seat.** It no longer names a model to probe. With no `--goals` either, `certify --repo` is refused as having no goal source and says to pass `--goals <file>`; `doctor` skips the derive probe.
- **Library surface:** `agentbackend.ForModelOrLocal` is removed, and `agentbackend.ForSeat` no longer serves a bare local model name (it serves agent seats and `vendor/model` names). `scripts/criticbench`'s `-url` has no default and falls back only to `OLLAMA_URL`.

### Added

- **`wire` follows the provider in the model registry.** `ollama` speaks its native chat API; `vllm`, `lmstudio`, `llamacpp`, `localai` and `llamafile` speak the OpenAI-compatible chat API at the entry's `endpoint`; `anthropic`, `google`, `openai` and `openrouter` are reached by provider name. The wire is never inferred from a URL.
- **Hosted `openai` and `openrouter` registry entries may carry `endpoint` and `key_env`**, to reach a company proxy or gateway with its own credential. `key_env` names the environment variable holding that key; an `endpoint` without `key_env` (or `key_env` without `endpoint`, or on a local provider) is refused, so a vendor's key is never sent to a gateway.
- **Models are discovered from `OLLAMA_URL`.** A bare model name the daemon lists is served by it, with no registry entry.
- **One `models:` disclosure per seat, with where it was declared** (registry, agent seat, `--local-endpoint`, pinned gateway, `vendor/model`, or discovered from `OLLAMA_URL`).
- **A contributor gate for the one-door rule** (`cmd/corral/onedoor_test.go`): no code in `cmd/corral` may build a backend from a model-name string except through the seat resolver. Its partner, `TestNoRoutingPathReachesTheNamePrefixTable` (`internal/agentbackend`), fails any function returning a backend that reaches the model-name prefix table, which survives only to label recorded entries.
- **The record's Languages page**, at `corralai.dev/ledger/languages.html` and in `corral ui`: for each language, the qualifying signed runs and the repositories they audited. `corral ui --self` (repeatable) and `scripts/ledgersite -self` name the self-audit repositories; neither has a default.
- **`ScanRow.VerdictGeneration`**: the verdict generation a scan was made under is now a recorded field.
- **The record says which provider served each seat.** A seat named `openai/gpt-x` or `anthropic/gpt-x` is recorded as the bare model `gpt-x`, so the signed entry could not say where a seat's calls, and the audited source with them, were sent. The provider the seat resolver decided (`anthropic`, `google`, `openai`, `openrouter`, `ollama`, a registry entry's provider such as `vllm`, or an agent seat's vendor label) is now recorded beside the model as `seat_providers` (role → provider) on the verdict, as `SeatProviders` on each ledger file row (`certify --local`, `corral demo`, `certify --repo`), as `seat_providers` (`reviewer`, `verifier`) on a `corral review` entry, and as `seatProviders` in the `--attest` audit statement and the review statement; `--push` writes it to a new `seat_providers` column on `corral_audits` and `corral_reviews`. Its tier is *measured*, with a note: it is where corral sent the seat's calls, not a check of what served the model behind that endpoint. A seat whose provider was not resolved is absent, never guessed, and entries written before this have no field. The record page labels a review's seat vendors from the recorded provider when there is one and from the model's name only for older entries. The verdict cache key (and so the recorded `ModelSet`) names each seat as `provider/model` (e.g. `test-writer=openai/gpt-x`) when its provider was resolved and as the model alone when it was not, so a verdict measured on one provider is never served to a run naming the same model on another. `VerdictGeneration` is 42: the verdict gained a field, so verdicts of generation 41 are re-measured, not reused, and the key change costs nothing beyond that. The daemon's `certify --adversarial` path writes no entry and resolves no seats, so it records none.

### Changed

- **The daemon now limits an MCP request body to 129 MiB, sized from its own tool caps.** go-sdk v1.8.0 (taken in this release) refuses any Streamable HTTP request over 4 MiB unless the server sets a limit, which would have made the brain answer a legitimate `repo_push` of 4 to 64 MiB with a bare 413. `brain.NewHTTPHandler` now sets the limit to twice `repo_push`'s 64 MiB cap plus 1 MiB for the JSON envelope, so `repo_push` and `save_task_artifact` refuse oversize input themselves, with their own messages. Before go-sdk v1.8.0 the transport had no limit at all.
- **The README and the front page no longer carry a hand-kept proof table or audit list.** They point at the Languages page. The old rows were runs made before the record restarted on 2026-11-09 and are kept in the `ledger-archive/2026-11-09` tag.

### Fixed

- **Security: a crafted agent name or task key could run script in the replay player and `corral ui`.** Inline handlers (`onclick="fn('…')"`) escaped only the single quote, so a value ending in a backslash closed the JS string, a double quote closed the HTML attribute, and handlers built with `esc()` were decoded back to a quote before they ran. The values come from the brain and from recorded tapes, so a recording played on corralai.dev or in `corral ui` was enough. Every handler now passes its value through `jsArg`, which JSON-encodes it and HTML-escapes the result. `internal/ui/inline_handlers_test.go` fails any handler that interpolates a value without it, and a browser test checks that hostile values reach the handler unchanged and run nothing. Found by CodeQL (js/incomplete-sanitization).
- **Security: `certify` on a commit could write outside its scratch tree through a symlink.** `extractTar` checked each archive entry's name, then wrote through any symlink an earlier entry had made: a link pointing outside the tree followed by a file under it wrote on the host, before any jail exists. `git archive` cannot emit that shape, so this was guarded only by git's tree rules. Extraction now writes through an `os.Root`, which refuses any path resolving outside the tree; committed symlinks are still recreated as they are. Found by CodeQL (go/zipslip, go/unsafe-unzip-symlink).
- **`corral-harness` showed tool arguments that were not JSON.** The bee prompt built its JSON examples with Go's `%q`, which writes a control character as `\x01`. They are now encoded as JSON, as is the generated `.mcp.json`.
- **The record's audit table no longer turns a whole-directory audit into a screen-tall row.** The "audited" cell listed every file inline, so hashie's 25 paths, wrapped in a narrow column, made one row a screen tall. A row with more than one file now shows "N files", which opens to the list, and each path wraps after a slash rather than mid-word. The kill-rate cell no longer holds its column open for a caveat chip ("kills not confirmed: …"), which had squeezed the repository and commit columns into mid-word breaks. The same table renders on corralai.dev/ledger and in `corral ui`.
- **go-jose v4.1.6.** The daemon's bearer-token verifier (`internal/auth`, through `coreos/go-oidc`) parses JWKs and JWTs with go-jose, and v4.1.4 carried three advisories: a denial of service when parsing JWKs with RSA keys (GHSA-mgcc-cww5-fp2q), a panic in CBC-HMAC processing (GHSA-4w3g-jfj2-cw2q) and panics in JSON parsing (GHSA-vvm8-gf78-28g4). All three are fixed in v4.1.6. govulncheck reported none of them as reachable from corral's code.
- **OpenTelemetry Go v1.47.0 and Python 1.45.2.** `go.opentelemetry.io/otel/trace` (indirect) moves from v1.44.0 to v1.47.0, and the starlette campaign image's hashed requirements take `opentelemetry-api` and `-sdk` 1.45.2, each clearing a medium Dependabot advisory. The requirements file is now compiled with `--no-emit-index-url`, so a local pip configuration's index URL cannot be written into it.
- **CI's npm installs are pinned by hash.** `scripts/ci-provision-test-toolchains.sh` installed the TypeScript compiler with `npm install -g typescript@7.0.2 @types/node@26.6.5`, and `scripts/capture-runner-fixtures.sh` installed jest, vitest and mocha the same way: a version pin, but whatever bytes the registry served for it. Both now run `npm ci` from a committed lockfile under `scripts/npm-pins/`, which pins every package, transitive ones included, by its integrity hash. The compiler goes to `/usr/local/lib/corral-ci-toolchains` with `tsc` linked onto `/usr/local/bin`, still under the `/usr` the jail binds. The provisioning script also exports that `node_modules` as `CORRALAI_TYPESCRIPT_NODE_MODULES`, so the real-compiler halves of `TestJailedTypeScriptCompileCheckRunsTheProjectsTsc` and `TestTypeScriptCompileCheckRunsTheProjectsTscOnTheHost` run in CI. No workflow had set it, so both had always skipped. Clears three OpenSSF Scorecard Pinned-Dependencies alerts. Dependabot keeps the compiler's lockfile current; the fixture runners' versions move only with a re-capture.
- **A registry-declared local `gpt-oss` was refused as an OpenAI model** by the herd preflight and `doctor`, because the name was matched before the declaration. A declared provider now outranks what a name looks like.
- **`corral review` discarded registry endpoints.** It disclosed the registry's endpoint but called the host's default local daemon, and a declared local reviewer could not be reached. It now uses the endpoint it discloses.
- **Go 1.26.11.** The standard-library advisory in `net/http` (GO-2026-6859, a data race in `MaxBytesReader` header handling, fixed in go1.26.11) is reported by govulncheck against go1.26.10, so the module floor and the Dockerfiles move up.
- **A salvaged authored pass ran the whole suite while the record said "proven by the authored test alone".** When some of a written test's examples failed on the unmodified code, salvage excluded them and graded the rest. The excluding command reached the scorer as the run's base; rspec's file-level command refuses argv carrying a name filter (`-E`), so the pass fell back to the whole suite, while the verdict, which judges the unsalvaged base, recorded `AuthoredAlone` and `ProvenByAuthoredAlone`. Found on hashie/hashie: three files in ledger entry 72574089 and four in e0e4f5ac carry the false claim. The salvaged pass is now built exactly as an unsalvaged one is, with the failing examples excluded afterwards, and a runner that cannot exclude from that command salvages nothing rather than running wider than the record says. The "could not narrow" log lines now say why. `VerdictGeneration` is 41: verdicts of generation 40 are re-measured, not reused.

## [v1.0.0-rc.31] — 2026-11-05

### Breaking

- **A kill is confirmed before it is credited, so kill rates can fall.** A
  mutant used to count as killed on the exit code of one failing test run, and
  one slow test that fails under load and passes alone could be credited with
  many kills (REA's run t14 credited 7 kills to such a test). Now each failing
  grading run is confirmed: the test the runner blamed is run alone on the
  mutant and on the unmutated code where the runner can name and run one test,
  and otherwise the grading run is repeated. A first-run failure that does not
  repeat is recorded as a **survivor**, and counts as one everywhere (the kill
  rate, the test writer's targets, proven gaps). A suite that also fails the
  repeat on the unmutated code leaves the mutant unmeasured: the run prints
  why, and the ledger records the file's count of unmeasured mutants (not yet
  a row per mutant).
  Confirmation runs **serially, after every mutant has been graded**, so it
  adds to a run's wall clock rather than overlapping it; the run prints a
  `confirming kill N of M` line per candidate and the time the pass took.
  Confirming a kill costs up to four more test runs. On runners that cannot
  run the blamed test alone (every runner but vitest, jest, pytest and
  `go test`, and on those four whenever the test command already carries a
  name filter, or, for pytest, a long option corral cannot tell is a flag),
  each kill costs two more full runs of the grading command. The
  verdict generation is now `40`, so verdicts cached before this are
  re-measured rather than reused. Each ledger mutant row gains
  `KillConfirmation`, one of `alone` (the blamed test alone failed on the
  mutant and passed on the unmutated code), `repeated` (the grading run
  failed again and passed on the unmutated code) or `reprobed` (the grading
  run timed out and the unmutated code finished in time under the same cap)
  on a kill, and `not-repeated` on a survivor whose first-run failure did not
  repeat; plus `UnrepeatedKilledBy` on such a survivor (the id of the test
  that first run blamed, never its output, absent when it named none). A
  kill recorded before this has no `KillConfirmation` and is unconfirmed,
  never "alone", and the record page marks an entry holding one.

### Added

- **`--mutants-from` takes `<tool>[@<version>]:<report>`, several tools per run, and records every mutant the report holds.**
  The report reader is now a general interface with a registry; StrykerJS is the only
  tool behind it, so this phase accepts no new tool. The version is optional and, if given,
  must match the report's. Several `--mutants-from` flags (one per tool) join one exam, each tool capped
  by the file's mutant budget, with each tool's share named on the scan, `mutants:` and verdict lines
  (a single-tool run's cache key is unchanged). Each file's account records `Match`
  (`embedded-source` for Stryker) and `Units` (`utf16`), every reported mutant (id, spans, byte span,
  replacement hash, killed_by and covered_by as test ids, count, tests completed, static, fate) in
  `Mutants`, and test names once per file in `Tests`, with names that could carry a host identifier
  held as unsalted 16-hex digests (the rule, and the shapes it misses, are in
  `docs/corral/mutant-sources.md`). The report's own `schemaVersion` and `thresholds` are recorded
  as declared values, and so are its `files.language` and `framework.dependencies` (the tool's
  plugin packages and versions, e.g. the TypeScript checker). `statusReason`, `description`,
  `projectRoot`, `config`, `framework.branding` and `testFiles.source` are not recorded, each for a
  stated reason in `docs/corral/mutant-sources.md`. The list is bounded
  to 1<<20 bytes per file and `MutantsTruncated` says what the bound did; REA's full report measured
  292,956 bytes raw and 25,006 gzipped. The scan line for a counted file ends in `— match: <how>`.

### Fixed

- A run that hit `--timeout` while the per-survivor writer was still running
  recorded `ProvenMissed 0` and dropped every proof its finished seats had
  earned: the proofs were only added up once every seat finished. The timed-out
  verdict now keeps them, with `PoolScored` set when any seat graded, and the
  writer line still says how many seats never graded. Found on REA (try 15,
  2026-11-03): 37 survivors killed by confirmed authored tests, recorded as
  none. `--max-proven-missed` still fails closed on such a file while any seat
  is ungraded, since those seats could have proven more.
- `certify --repo` now prints the `kills confirmed` line in each file's
  block; only `certify --local` printed it.
- The writer line said ungraded seats' survivors "were never attempted". The
  count is of seats whose test never graded, and most of those seats tried and
  failed: on REA (try 16) all 8 had been tried three times. The line now reads
  `N seats ungraded — no test from those seats graded`.

## [v1.0.0-rc.30] — 2026-11-01

### Added

- **Signature levels, and an opt-in keyless workflow pin.** Every verified
  ledger entry now reads at one of five levels (`unsigned`, `keyless-unpinned`,
  `keyless-pinned`, `keyless-pinned-unchecked`, `key`) in `corral verify`,
  `corral ui`, the public site and the derived JSON the site reads, and a keyless entry records the
  workflow, ref and trigger its certificate names. **Existing keyless entries
  now read "unpinned"**: that is what they always were (any branch of the
  repository could have signed), now said. Nothing that verified before stops
  verifying. `corral ledger signer pin` / `unpin` let the ledger's owner pin the
  workflow and ref allowed to sign; while the pin is on the chain an entry
  outside it fails, and entries before it keep their level. **The pin holds
  only while the ledger branch cannot be force-pushed or deleted**: a rewrite
  that cuts the chain before the pin and appends past it still verifies, as
  `keyless-unpinned`, so protect the branch with a ruleset, detect a removed
  pin with an anchor held outside it (`corral ledger verify --ledger-repo <owner/name>
  --pub <root-key-hex> --expect-head <hash> <dir>`), and take the root public key from outside the ledger
  branch (`--pub` / `CORRALAI_LEDGER_PUBKEY`), not from its `LEDGER_PUBKEY`.
  The trigger is recorded, not pinned, so a pinned workflow that runs on
  `pull_request_target` or `workflow_dispatch` can still sign for unmerged
  code. **Upgrade every writer before you pin:** a corral release older than
  this one rejects the pin entry, so the Action and every other writer of the
  ledger must run a release that knows pins before the ledger is pinned. On a
  pinned ledger an unsigned append is refused (a keyless or root-signed one is
  accepted), and `corral ledger checkpoint` is refused while a pin is in force.
  `corral setup` prints the filled-in command when
  the checkout's workflow uses the Action with a ledger, and writes nothing.
  Tested against an in-process test Sigstore only; a real Action run with a pin
  is owed. See [`docs/corral/github-action.md`](docs/corral/github-action.md).

- **`--mutants-from` grades an established mutation tool's mutants beside or
  instead of the model's.** `certify --repo` and `certify --local` take
  `--mutants-from stryker:<report.json>` (repeatable, one per tool; refused with
  `--mutants`), and `--mutant-model off` is now legal, but only together with
  `--mutants-from` (an omitted `--mutant-model` is still refused).
  `--tool-sample-seed` replays the over-budget sample (a seed is drawn and
  printed when absent). Only StrykerJS reports are accepted. The report's
  `source` must be byte-identical (sha256) to the audited file or that file's tool
  mutants are refused; only Survived and NoCoverage are taken, the rest counted;
  the taken set is capped by the file's mutant budget (seeded sample, distinct
  lines first). A line that occurs more than once in the file cannot be
  anchored and is dropped and counted (29 of 234 survivors on REA's report), and
  a file with a lone CR, U+2028 or U+2029 is refused. Corral grades every tool
  mutant itself: the tool's status is recorded as its own claim (`SourceStatus`,
  declared) and `Outcome` is corral's measurement. `MutantRow` gains `Source`,
  `SourceTool`, `SourceOperator` and `SourceStatus`; the scan row gains
  `ToolMutants` (per-file counts, seed, refusal), naming the report by tool and
  sha256 and never by its path. The verdict cache key includes the tool, the
  report's sha256 and the seed. Executed: unit tests, and `certify --repo` on the
  workspace substrate with a Go fixture and a hand-made Stryker-schema report
  (tool-only and both sources); `certify --local` only on its refusals. Not yet
  executed: a real run on REA with `--mutants-from`. See
  [`docs/corral/mutant-sources.md`](docs/corral/mutant-sources.md), which also
  quotes the one measured comparison (REA, one file, one commit; line overlap is
  not the same fault; 150 Stryker survivors untriaged). Other tools are planned
  and unverified.
  `reposcan.VerdictGeneration` is now 39 (the verdict gained a field), so every
  cached verdict is measured once more.
- **Changed with it.** A model mutant hunk whose SEARCH and REPLACE both start
  with a newline now records a Span one line later, so it no longer dedupes or
  matches as one prior with the same hunk recorded before. A `--mutants` replay
  with no recorded sources now records no `GeneratorModel`, since no generator
  ran. The mutant-generator's leaderboard credit counts only model-sourced mutants.
  The model path's parse diagnostics now count a SEARCH that repeats overlapping
  itself (`aa` in `aaa`) as anchor-not-unique rather than integrity-failed; the
  set of mutants kept is unchanged. An executor error whose text names a host
  path (an unreadable report, the checkout) records a path-free `Detail`
  (`reposcan.RecordedDetailer`); the terminal still shows the path.
  Each `ToolMutants` entry names its report as `Report` (`sha256:<hex>`). A
  both-sources run's budget lines say `N model + T tool, an exam of up to N+T`,
  because the tool's sample uses the model's per-file cap. A Stryker id,
  operator, status or version that is not a plain token is recorded as
  `not-a-plain-token` (an id by a digest).

- **The signed record now holds every number a certify run prints, or a
  written reason why not, and every field says what it can be trusted
  for.** Each recorded field carries one of four
  tiers, set in `internal/ledger/tiers.go` and rendered to
  [`docs/corral/record-fields.md`](docs/corral/record-fields.md): **measured**
  (corral set, observed or executed it), **declared** (the audited commit or a
  person says it), **meta** (the run's narrative and a model's opinion) and
  **key** (names, ids, hashes). A test fails on a recorded field with no tier,
  and a second test (`cmd/corral/printed_metrics_test.go`) fails on a function
  in a linked package that prints a number without naming the ledger field
  that holds it or carrying a written exemption. That gate does not yet cover
  `corral review`'s metrics (exempted for a later phase) or `corral doctor`,
  and it cannot see a printer that takes its format string as a parameter.
  The record views print the declared and meta labels. New fields, all measured unless noted:
  `TestCommand`, `Runner` and `Settings` (the test command is
  allowlist-redacted: anything not provably safe is written `<redacted>`, and
  there is deliberately no digest of it, because a digest of a short command
  could be brute-forced back to the secret it hid); `Toolchains` (versions
  read inside the jail on `--repo`, covered by tests and not yet by a real
  run; only a version command that exits 0 is a version, and one that fails,
  exits non-zero or does not answer records `not read:` with a fixed reason
  naming the tool, never the command or its error text; `--local` records that they were not read, as the demo below shows); `UnitPass` (the whole unit evidence pass,
  `--repo` only, covered by tests and not yet by a real run); host conditions `LoadStart`, `LoadEnd`, `LoadPeak`,
  `MemAvailableStartBytes`, `PeakRSSBytes`, `CPUMillis` and
  `HostNotMeasured`; `Inventory`, `ShadowDraw` and `MaxTokensReached`; and per
  file `MutantsUnplaced`, `MutantsUnmeasured`, `MutantsDuplicate` and
  `WriterAttempts`. **Cost is derived, not observed, so it is declared.**
  `CostMicroUSD` and `CostBasis` on each model-call row come from a dated
  price table in `internal/pricing` that cites the vendor pages read on
  2026-10-31. A model with no published price records "no price"; Claude
  Haiku 5.5 is priced by prompt length per request, which one row of
  tokens cannot reproduce, so it records "no price" rather than a guess; an
  agent seat records "billing not known to corral", since a subscription
  seat has no per-token bill. `corral scans show --timing --json` prints
  both on each model-call row, the basis always beside the figure.

  **Example values from a real run.** A run of `corral demo --writer-model codex
  --mutant-model claude-code:claude-sonnet-5-5 --critic-model
  claude-code:claude-haiku-5-5` on 2026-10-31 (all three seats on
  subscriptions) recorded `TestCommand` `go test ./...`, `Runner` `go-test`,
  `Settings` `{"jail":"bwrap","no_fail_fast":false,"seed_limit_mib":64,"swarm":8,"timeout":"30m0s","writer_mode":"per-survivor"}`,
  `Toolchains` `{"go":{"toolchains":"not read: certify --local does not read toolchain versions yet"}}`,
  `LoadStart` 4.8, `LoadEnd` and `LoadPeak` 14.57, `MemAvailableStartBytes`
  72234979328, `PeakRSSBytes` 344084480, `CPUMillis` 9122, and, on the file,
  `MutantsUnplaced`, `MutantsUnmeasured` and `MutantsDuplicate` 0 and
  `WriterAttempts` `{"min":1,"median":1,"max":1,"seats_ungraded":0}`. All
  three model-call rows recorded `CostBasis` "agent seat: billing not known
  to corral". That run drew no shadow seat and set no token cap, so
  `ShadowDraw` and `MaxTokensReached` (which the `--local` path does set) have
  no example, and no priced API model ran, so `CostMicroUSD` has none either.
  `UnitPass`, `Inventory` and the jail's `Toolchains` versions are written
  only by `--repo`; tests cover them, but no real `--repo` run has produced
  them yet, so they have no example and are not claimed as exercised.

- **The audited party includes the tools a commit's footer declares.** A
  commit message line `Generated with <tool>` (or `by`), after an optional
  emoji, with the tool as a Markdown link's text or as a few plain words, is
  read beside the `Co-authored-by` trailers: Claude Code writes
  `🤖 Generated with [Claude Code](https://claude.com/claude-code)`, and a
  tool can declare itself there and not in a trailer. Recorded on scan and
  review entries (`generated_with`), in the warehouse's `corral_scans` and
  `corral_reviews`, on the signed review statement (`generatedWith`) and on
  the review page. Only whole lines of that shape count, so prose that
  begins the same way names nothing. It is a declaration, not evidence:
  anyone can write the line or delete it, so it is a metric about the
  change and nothing gates or grades on it, and a commit that declares no
  tool is not evidence a person wrote it alone.

### Fixed

- **A test unit's failure text could be published in the ledger.** Why a
  unit gave no evidence, or was left out of a red baseline's retry, is
  stored on the verdict (`unreported_reason`, `excluded_reason`,
  `excluded_red_in_baseline`) and signed into the ledger, and that reason
  quoted the failure itself: the runner's error, which can name host paths,
  the last lines the failed run printed, which can echo a secret from the
  operator's command, and, for a unit with no one-unit command, the
  operator's whole command line. Each reason is now one fixed phrase per
  kind of failure, with the exit code where one was read (`run failed: exit
  1`, `could not run: the jail could not start it`, `not run: the command
  could not be built`, `red in the baseline; not rerun alone: the jail could
  not be prepared`). The full error and output are still printed on the
  run's own output, beside the unit they belong to, and stored nowhere.
  One reason still carries words from the command: a unit red only with
  the evidence pass's change and green as your command runs it names the
  runner flags that change replaced (`--pool=forks`, say), which are
  corral's own edit to the command, not its arguments at large.
- **Why a file graded by the whole suite could publish the operator's
  command line.** That reason is the entry's `selection_fallback`, written
  on every ledger entry whether or not source is pushed, and it quoted the
  test command (`no runner row for [...]`, `cannot instrument test command
  [...]`, a unit listing's command in backticks), the runner's error and
  what a failed evidence run printed. A command written as `API_KEY=...
  vitest run` put the key in the public record. Each such reason is now one
  fixed phrase (`the unit pass could not list units: the listing exited
  1`, `the unit pass did not run: the jail could not start it`,
  `selection evidence run failed: the jail could not start it`), and the
  command, error and output are printed on the scan's own lines only. A
  unit's `coverage unavailable` and `unparseable` reasons keep their class
  and leave the tool's text to the terminal too.
- **Why the coverage pre-flight did not run could publish the operator's
  command line.** The scan row's `preflight_note`, written on every ledger
  entry, quoted the jail's error, the coverage reporter's parse error
  (which can quote a report line naming a host path) and the test command
  (`no coverage instrumentation for test command [...]`). Each is now a
  fixed phrase (`preflight: the jail could not be prepared`, `coverage
  pre-flight run failed: the jail could not start it`, `coverage report
  unparseable: the coverage report could not be read`), with the error
  printed on the scan's pre-flight line only.
- **A baseline killed at its time bound was reported as red.** REA's
  eleventh run (2026-10-31) printed "baseline does not pass unmutated" over
  a tail of passing tests and no failure, then tried both retries: the suite
  had been stopped at the 30-minute bound on one run, and the timeout was
  dropped on the way to the report. A timed-out baseline now says so, with
  its bound and its last output, under its own reason (`baseline-timeout`),
  and is not retried, since leaving out red units is not a way to make a
  suite finish in time.
- **A baseline still red after the retry, because of a test file the
  evidence pass ran green, was not graded.** REA's tenth run (2026-10-31)
  retried `src/server/createServer.ts` without the 34 test files red in the
  evidence pass, and its baseline was still red with one file failing:
  `tests/boundary/cli/runtimeUrlPrefixMappingCli.test.ts`, green in the
  evidence pass, in the ninth run's whole suite and three times out of three
  run alone afterwards, and red in both baseline runs beside the other 597
  files. A baseline still red is now retried once more without the test files
  its own output names failing, each run alone first so the run says which
  it was: red beside the others and green alone (flaky, or broken by a file
  run with it), or red alone as your command runs it. The retry may leave out
  files the evidence says execute the file, but never all of them: graded
  only by files that reported no evidence, the rate would measure tests
  nobody showed run it, so that retry is refused. Retried once, never until
  green: a third red baseline is not graded. The files left out this way are
  named, with why, on the run's line, the verdict
  (`excluded_red_in_baseline`), the ledger row (`selection_excluded_red`)
  and the signed statement (`selectionExcludedRed`). Read from vitest's and
  jest's output; another runner's output names no unit corral reads yet, so
  its file is not retried a second time, and the run says so.
- **vitest 5's failures were never named.** vitest 5 colours its report with
  no terminal and no colour variable (measured on 5.0.3 in the jail's
  environment), so its `FAIL` headings reached the failure parser wrapped in
  escape codes and named nothing: no `killed_by` label on a kill, and no
  salvage of a partly failing authored test, on any vitest 5 run. Every
  runner's output is now read with its escape codes removed, and a vitest
  project's name before the file is read in both of its forms.
- **Every file of a repository with units that cannot run alone was graded
  by the whole suite.** vitest runs every file a filter is a substring of,
  and a unit selection whose command would also run an unnamed unit was
  refused, so the file fell back to every unit. Every selection holds the
  units that reported no evidence, and on REA those included 120 that cannot
  run alone, so every file was graded by all 2,186 units and no red unit
  could be retried without (REA's ninth run named the unit). A graded
  selection now names each unit its command would also run, until nothing
  new comes in; the authored test's own pass still refuses, since that test
  proves a survivor only by killing it alone, and a retry whose command
  would bring back a unit it left out as red is refused, naming it.
- **A large unit selection was graded by the whole suite.** A unit-grain
  selection over 32 KiB of command line (a readability cap) was refused, and
  the file fell back to every unit: REA's seventh run selected 850 units
  (44,997 bytes) and was graded by all 2,186, with a red baseline nothing
  could be retried without. A unit selection is now refused only past
  96 KiB, what the jail's one `sh -c` argument can carry on Linux (128 KiB,
  less the jail's prelude and quoting; a test executes it). A widened
  test-grain set past that bound is refused rather than run, since run it
  could only fail to exec and read as a red baseline.
- **A unit red only under the evidence pass's own flags was treated as red.**
  vitest units run in the threads pool for the evidence pass, and a test
  that calls `process.chdir()` (REA's `cliJsonPaths.test.ts`) fails there
  and nowhere else. A unit the pass finds red is now run once more exactly
  as your command runs it; green that way, it is not red, so the
  red-baseline retry never leaves it out. That run takes no coverage, so the
  unit reports no evidence and runs with every file; the scan line counts
  such units.
- **A failing baseline printed the start of its output, not the failures.**
  The baseline kept the first 64 KiB, and on REA that was passing tests, cut
  before vitest's failure summary. It now keeps the last 64 KiB, in the same
  one run. A red baseline that is not retried also says why: graded by the
  whole suite (with the reason), or no unit in its selection failed in the
  evidence pass.

- **The jail's copy of a repository left files out without saying so.** Any
  file over 1 MiB, and any file that is not UTF-8 text outside a test tree,
  was skipped, and a test that read one failed on unmutated code with nothing
  to say why. REA's acceptance tests run its built
  `dist/cli-runtime/cli.js` (2.7 MiB), and five `certify --repo` runs ended
  COULD-NOT-GRADE before the cause was found.
  - The 1 MiB per-file limit is gone. Libraries over 1 MiB are ordinary, and
    the limit protected nothing the total did not: `--seed-limit` still bounds
    the copy and refuses loudly. A tree with large text files now copies them,
    and may need a larger `--seed-limit`. A file bigger than the remaining
    room is measured as a stream, never held whole.
  - A file left out because it is not text is named on the run's output (one
    line, by reason, largest first) and recorded on the ledger entry
    (`ScanRow.SeedSkipped`, warehouse column `seed_skipped`: JSON text, an
    array of `{"path","why"}`, `why` today always `not-text`), by `certify
    --repo` and `certify --local`, and the record page lists it with its
    reason. What a run could not see shapes what it measured, so it is part
    of the record.

- **The unit evidence pass recorded partial coverage as clean evidence on
  vitest projects that use the forks pool.** The forks pool ends its workers
  with SIGTERM, and a worker ended that way writes no V8 coverage. A unit
  whose test spawned a subprocess, or whose configuration the main process
  imported, still named some project files (the ones those processes wrote),
  so it passed as a successful unit holding none of the worker's coverage.
  On REA (vitest 5.0.3, a copy holding three of its test files, the jail, 3
  workers), `hopperClient.protocol.test.ts`, `ciQualification.test.ts` and
  `ghidraEndpointLifetime.test.ts` executed 1, 4 and 13 source files under
  forks and 40, 11 and 59 under `--pool=threads` (n=1 for forks, n=3 for
  threads, identical each run). In REA's earlier forks-era map, all 87
  forks-project units marked successful had this shape. The pass now runs
  every vitest unit with `--pool=threads` itself, replacing any `--pool` the
  operator wrote. It says so once per pass, on `certify --repo`'s units line
  and on `corral tests map`'s `evidence:` line
  (`the evidence pass runs each unit with --pool=threads`, plus `in place of
  --pool=forks` when it replaced one), and in the reason of any unit that
  failed. Grading is unchanged: mutants still run the operator's own
  command. A unit that is red under threads is reported with no evidence
  rather than counted from partial coverage. An unreported unit is selected
  for every file, so it costs time, never a wrong selection. One known case:
  REA's `cli-boundary` project sets `execArgv: --max-old-space-size=384`,
  which a worker thread refuses, so all 154 of its units are now unreported.
  **Maps and evidence passes made before this fix under-select on forks-pool
  vitest projects:** a file that a unit's worker executed may be missing
  that unit. The unit-pass cache key now includes the flags the pass adds, so
  a cached forks-era pass is not reused. This is also a one-time cache miss:
  `reposcan.VerdictGeneration` is now 37.
- **One test already failing in the jail made every file ungradable.** A
  unit that reports no evidence is added to every file's selection, so
  partial evidence never under-selects. A unit that reports none because its
  own run failed on unmutated code therefore put a failing test in every
  file's selection, and every baseline was red. On REA (545 of 2,186 units
  red in the jail) and on corral's own Go tree (18 of 99) a `certify --repo`
  run graded nothing. (This entry first said REA's acceptance tests were red
  because their gitignored build output never reaches the jail. That was
  wrong: the jail's copy does not filter gitignored files. Read from the
  code and not yet run: they import `dist/cli-runtime/cli.js`, which is over
  the 1 MiB per-file limit the jail's copy silently skips. Since run: one
  acceptance test file passes 36 of 36 with that file present and fails 23
  without it. The retry below does not rescue REA, because its acceptance
  units were never run alone in the evidence pass, so none of them is a unit
  that ran and failed.) Now a file whose baseline is red
  is retried once without the units whose run failed in the evidence pass;
  if that baseline is green, two runs out of two, the file is graded by it.
  Only a unit that ran and failed is left out: one the time limit cut, one
  never run alone, or one whose jail did not start proved nothing and stays.
  A failing unit can kill no mutant, but it may pass under your own command
  where it failed under the pass's (vitest runs under `--pool=threads` in
  the pass), so the run says what it did, per file:
  `baseline failed with N units that failed unmutated in the evidence pass
  (…); retried without them: green — graded without them`, and the file's
  line, the ledger row (`selection_excluded`), the attestation
  (`selectionExcluded`) and `corral scans` carry the count. A retry that is
  still red is not graded, and says it was tried.
  `reposcan.VerdictGeneration` is now 38.
- **A single failing Python test threw away all of a run's selection
  evidence.** The instrumented pytest run refused any non-zero exit, so on
  github/spec-kit, where 2 tests fail only under coverage and 13,445 pass,
  every file was graded by the whole suite (7 to 13 minutes a mutant). The
  run now keeps its evidence when pytest exits 1 ("tests failed"), provided
  a small plugin it loads (`-p corral_failed`) has named every failed test
  by node id; any other non-zero exit still refuses it. A failed test's
  coverage is not used: it is added to every file's selection and to every
  mutant's command instead, so a narrowed baseline still runs it, as the
  whole suite would. If it makes a baseline red, the retry above leaves it
  out and says so.
- **TypeScript files in a repository that also has JavaScript were graded
  by the whole suite, despite their evidence.** JavaScript and TypeScript
  share one unit-evidence run (one vitest command collects both), which the
  scan names after the first language alphabetically, `javascript`; a
  TypeScript file was then refused with "the unit pass ran for javascript,
  so it has no evidence about typescript file …". On REA that was 1,784 of
  its 1,881 auditable files, including every top-ranked one. A unit map now
  answers for every language whose instrumented command is the same run,
  and still for no other.

### Changed

- **The unit evidence pass is faster on a bwrap that can overlay.** On such
  a bwrap (`--tmp-overlay`, 0.10 and later), the pass copies the tree into
  the jail once per pass instead of once per unit. Each unit runs on its own
  copy-on-write overlay of that seed, and its writes go away with the run.
  Each dependency directory (`node_modules`) is mounted as one copy-on-write
  overlay instead of one read-only bind per entry. Its top-level cache
  directories (every dot-directory that is not a symlink, except `.bin` and
  `.pnpm`) start empty on every run. Whether a dependency directory can be overlaid is checked once
  per filesystem. A directory that cannot be overlaid (NFS, FUSE, ecryptfs,
  another overlay) keeps per-entry read-only binds, and the deps line says so.
  A bwrap that cannot overlay at all keeps a fresh copy per unit, and the
  units line says `units ran on a fresh copy each (this bwrap cannot
  overlay)`. Measured on REA's full map (2,186 units, 8 workers, the
  jail, a shared 24-core box, n=1 per run): **36m54s** before this change (load
  mean 10.0), **29m22s** and **30m45s** after it (load means 10.4 and 11.2).
  About the same number of units produced evidence in each (1,640, 1,641 and
  1,640). One change in evidence is caused by the overlay, and it is
  deliberate: REA's `dependencyInstall.test.ts` reads
  `node_modules/.package-lock.json`, which the per-entry binds never mounted
  (they skipped dot-entries), so it was red before and is green under the
  overlay, which shows the file as it is on the host. Separately, run-to-run
  noise: in the 30m45s run one wall-clock test
  (`javascriptStaticAnalysis.routeProperties.test.ts`, `< 2000` ms) went
  red, where it had been green in the 29m22s run. At 16 workers the same map
  took 20m42s (n=1, load mean 21.9), but under that load three units went
  red: two timed out and one failed its own wall-clock assertion.
- **The dependency overlay applies to every jailed run, graded runs
  included, and can move a verdict.** The mount described in the bullet
  above is not specific to the evidence pass: on a bwrap that can overlay,
  the baseline and every mutant run mount `node_modules` the same way.
  Against the per-entry read-only binds, such a run now sees top-level
  dot-files in `node_modules` and its `.pnpm` store (the binds skipped
  every dot-entry but `.bin`, so, read from the code and not yet run on a
  pnpm project, a package pnpm did not hoist to the top level did not
  resolve), can write an existing dependency file for the rest of the run
  (it was EROFS), and follows a top-level symlink that leaves `node_modules`
  (an npm-workspace link such as `node_modules/pkg -> ../packages/pkg`,
  which the binds left out) to the workspace's copy of its target. A test
  that depends on any of these can change result between this release and
  the last; the measured case is REA's `dependencyInstall.test.ts` above,
  red under the binds and green under the overlay (measured in the evidence
  pass, not in a graded run). It is kept on graded runs on purpose: the
  jail should see the dependency tree the host has. A bwrap older than 0.10,
  a dependency directory whose filesystem cannot be overlaid, and
  `--jail container` keep the per-entry binds. A dependency directory that
  cannot be listed is not overlaid either (its cache directories could not
  be masked); no backend mounts it, and the deps line now says `not mounted:
  it could not be read` where it used to name a mount. Covered by
  `reposcan.VerdictGeneration` 37. (This changelog first described the
  overlay under the evidence pass alone, which understated what it
  changes.)
- **Go units in the evidence pass share one build cache, and never a cached
  result.** The first unit runs with a `GOCACHE` the pass owns, and its
  result is that unit's evidence. Every later unit gets that cache as a
  copy-on-write overlay: it reads the cache, and its writes are discarded
  with the run, so no unit changes what another reads. (This said
  "read-only overlay"; a unit can write the cache, and the write is
  thrown away.) Every go unit runs with `-count=1`, replacing any `-count`
  the operator wrote, because a shared cache also holds test
  results and `go test` would replay one as a run that never happened.
  Measured on corral's own packages at one worker (n=3 each, load not
  recorded per run):
  `internal/testmap` took 6.21 s with an empty cache and 1.96 s with the
  shared one, and `internal/lang` took 15.07 s and 11.13 s. Over corral's whole map
  (99 units, 8 workers), two runs took 60 s and 90 s (load means 9.0
  and 14.1), against 480 s for the build just before the change on the same
  copy. That 480 s run had a load mean of 93.3, so it shows the maps are
  identical (1,935 edges in each), not how much faster the change is. When
  no cache can be shared, the units line says `each unit started from an
  empty GOCACHE (no shared cache: <why>)`.

## [v1.0.0-rc.29] — 2026-10-26

### Added

- **`corral setup` wires corral into your coding agents.** It detects Claude
  Code, Codex CLI, Gemini CLI, Cursor, OpenCode, Antigravity, GitHub Copilot
  CLI and VS Code, lets you pick (detected agents start unticked and agents
  already wired start ticked; `--client <id>` or `--all-detected` for scripts,
  and with neither and no terminal it refuses), prints every command, file
  write and backup, and on your yes (or `--yes`)
  registers `corral mcp` through each agent's own command and copies the
  `corral` skill embedded in the binary to its skills directory
  (`--skill=false` omits it). Where an agent has no command for a step
  (Cursor's registration, OpenCode's and VS Code's removal) setup edits the
  config file after backing it up. A skill copy you edited, or one setup did
  not install, is left alone. Agent commands run in your home directory, so a
  repository's own MCP config never changes what setup sees. `corral setup
  --uninstall` removes only what its state file says it added, and `corral
  doctor` gains an informational agents
  section. Proven on Linux by a headless prompt that loaded the skill and
  called `list_audit_findings` in Claude Code, Codex CLI, Gemini CLI, Cursor,
  OpenCode, Antigravity and GitHub Copilot CLI; VS Code is labelled
  `(not yet proven)`. See `docs/corral/agent-setup.md`.
- **A ledger entry can be signed keylessly, by the GitHub repository that ran
  the audit.** Set `CORRALAI_LEDGER_SIGNER=sigstore` in a GitHub Actions run
  (with the `id-token: write` permission, which it requires) and every ledger entry corral writes there is signed
  through Sigstore with the workflow's own identity instead of a key an
  ephemeral runner cannot keep. Such an entry is format `corral-ledger-6`, keyid
  `sigstore`, and carries a Sigstore bundle in place of an Ed25519 signature.
  Any other value is refused naming `sigstore`; unset keeps today's behaviour.
  `corral verify --ledger`, `corral ledger verify` and `corral ui` take a new
  `--ledger-repo owner/name`, which a keyless entry is checked against; it is
  required only when the chain holds one, and without it that entry fails with
  a Problem saying so. It is never guessed from the scan's repo, the directory
  or git config. The Sigstore root the entry is checked against is the
  public-good root embedded in the release.
  Keyless signing has been exercised only against an in-process test
  Fulcio and Rekor; it has not yet been run end to end in GitHub Actions.
  `corral ledger checkpoint` and `corral ledger signer add|revoke|list` verify
  under the root key only and cannot operate on a ledger that holds keyless
  entries: each refuses before writing or deleting anything, saying the
  ledger holds keyless entries (signer changes and checkpoints are root-key
  operations on key-signed ledgers, and pruning would delete entries a
  repository's identity vouched for).
  **Older readers:** a corral release before this one cannot read, and refuses
  the whole ledger, once it holds a `corral-ledger-6` entry. Key-signed and unsigned entries are still
  written as `corral-ledger-5`, so a ledger nobody signs keylessly stays
  readable by older releases.
- **Every release carries the browser verifier.** `ledger.wasm`, the
  matching `wasm_exec.js` and `ledger.wasm.sha256` are attached to each
  GitHub Release, so a page can pin the exact verifier a release shipped: the
  same chain, signature and record rules `corral verify` runs, compiled for
  the browser.

- **Evidence pairing for Go, JavaScript, TypeScript, Ruby, PHP and Rust.**
  A source file that no naming rule pairs with a test (commander.js's
  behaviour-named `tests/command.help.test.js`, rainbow's `spec/unit/`
  layout, gin's `render/` files) becomes auditable when a green test unit
  executed it and a test can land beside it. A unit is what the command
  collects: a test file for JavaScript, TypeScript, Ruby and PHP, a package
  for Go, a Cargo target for Rust. On every `certify --repo` the unit pass
  lists the units, runs each alone under coverage inside the sandbox, keeps a
  unit's coverage only when that unit's own suite exited 0, and widens
  candidacy by what executed. It runs apart from grading, within the
  existing 15-minute selection limit for the whole pass, and a pass in which
  every unit succeeded is cached. `certify --repo . --dry-run --evidence --
  <your test command>` runs the same pass for free: no model, no key. What
  ran on real repositories, with the commands and the output, is in
  [docs/corral/evidence-pairing.md](docs/corral/evidence-pairing.md): gin
  (+19 files), commander.js (+7, from 109 units), rainbow (+10), one
  webmozart/assert file, and morluto/rea (+238 under `--path src`). Rust
  gained a coverage pre-flight on the toolchain's own instrument-coverage; it
  reports unavailable, with the `rustup component add llvm-tools` remedy,
  where `llvm-tools` is missing. Jest and vitest code, which runs through
  `node:vm`, is counted against the original files by a small preload corral
  adds to `NODE_OPTIONS` (appended to any value you set) for a unit run: it
  records the inline source map of code a runner evaluates through `node:vm`,
  passes every argument and result through unchanged, and adds nothing to
  your repository. A suite can still observe it as one more stack frame
  inside those calls and in `Function.prototype.toString.call()` of the three
  wrapped `vm` functions; the remaining traces are listed in the comment
  above it in `internal/lang/javascript.go`.
  **Known limits, each measured or read from the runner table:** mocha has no
  one-file run, so a mocha command gets no unit evidence (express, run: "has
  no one-unit form corral can list and run"); minitest has no listing mode, so
  Ruby under minitest stays on name pairing; vitest's default `forks` pool
  wrote no worker coverage on vitest 3.2.7, so run it with `--pool=threads`
  (a forks-pool unit now says so on its line); vitest 1, 2 and 4 were not run.
  Rust evidence is measured and shown, but not yet used for candidacy: a
  promoted file would land its test in `tests/<name>.rs`, which reaches only
  the public API, and the in-file `#[cfg(test)]` landing is not built
  (indexmap: 0 promoted, 5 units run). Go and Rust coverage cannot tell a
  file a unit only loaded from dead code, because neither counts code outside
  a function; JavaScript, TypeScript, Ruby and PHP report such a file
  `import-only` (Ruby and PHP from a captured fixture run: a required class
  whose method is never called). In the jail, a Go or Rust toolchain under
  `$HOME` or rspec under `~/.local/share/gem` is not visible (install under
  `/usr`, or use `--substrate workspace` on a scratch clone), and a clone
  holding more than 64 MiB of text cannot be seeded (REA's built `dist/`).

### Changed

- **`VerdictGeneration` is now 34, so every cached verdict is measured once
  more.** (This said 34 until 2026-10-28; the tag's
  `internal/reposcan/generation.go` is 35, so the number is 35.) Three
  things in this release can move a verdict: jest and vitest
  one-test and salvage commands refuse a name filter bundled into short
  options (`-ct foo`), which a 33 verdict's commands accepted; pre-flight
  results changed (a file with no executable lines is omitted rather than
  reported as measured and never executed, the PHP pcov include marker is
  fixed, and vitest's script-range check is new); and unit evidence changes
  which files are audited in six languages. The shape is unchanged.
- **A new record column, `covering_units`.** It holds how many test units
  executed a file; `covering_tests` keeps meaning Python's per-test count and
  stays NULL for unit evidence, so the two are never mixed.
- **Go coverage that cannot be read is refused, not counted.** `ParseCoverage`
  returns an error for a negative or non-numeric count instead of reading it.
- **Under unit evidence, "uncovered" is scoped to the command.** A file no
  unit executed is `uncovered — no test unit this command runs executes this
  file`; Python's whole-suite wording is unchanged. A JavaScript or TypeScript
  file a unit loaded but whose functions never ran is `import-only`. On REA
  an earlier run printed 200 such files as uncovered; the corrected run
  prints them as import-only.
- **The dry-run summary suffix changed.** A plain `--dry-run` says
  `evidence pairing runs on a real run or with --dry-run --evidence`, and a
  scan that left the unit pass nothing to run says why instead of printing an
  unexplained "no selection evidence".

- **The GitHub Action now signs ledger entries keylessly by itself on a
  public repository.** When the `ledger` input is set, the repository is
  public (`github.event.repository.private` is exactly `false`), the job
  grants `id-token: write` and no certify key is in the step's environment
  (`CORRALAI_CERTIFY_KEY` or `CORRALAI_CERTIFY_KEY_FILE`), the Action sets
  `CORRALAI_LEDGER_SIGNER=sigstore` for the rest of the job. The documented
  ledger recipe already grants `id-token: write` for its attestation step,
  so **existing users of that recipe will, on upgrading, start writing
  `corral-ledger-6` entries**, which corral releases before this one refuse
  (the whole ledger, not just the entry), and **each signature is a public,
  permanent Sigstore Rekor entry naming the repository and workflow**,
  including the recipe's retry `corral ledger append` after a push race. To
  keep the old behaviour, put a certify key in the corral step's `env:`
  (the Action never overrides one it can see), or do not grant the job
  `id-token: write` (and drop the attestation step that needs it). A private
  repository, an event that does not say whether the repository is public,
  and a job with no OIDC token are written unsigned with a notice, as before.
  Keyless signing has not yet been run end to end in GitHub Actions.
- **Ledger readers recognise a gzipped entry by its first two bytes, not its
  file name.** A `.json.gz` file holding plain JSON, and a `.json` file
  holding gzip, are both read. A browser fetches bytes, and a CDN may serve a
  `.json.gz` already decompressed.
- **The GitHub Actions OIDC request credentials are removed from the
  environment of everything the audit runs.** `ACTIONS_ID_TOKEN_REQUEST_URL`,
  `ACTIONS_ID_TOKEN_REQUEST_TOKEN` and `ACTIONS_RUNTIME_TOKEN` are removed
  from the audited suite's environment under `--substrate workspace`, from
  review reproductions, from agent seats, from the Python preflight probe and
  from `corral certify -- <cmd>`. corral's own signer still reads them. The
  jail never passed them. **This is defence in depth, not isolation:** under
  `--substrate workspace` (what the Action uses) the audited code runs as the
  same user in the same process namespace, and can still read them from a
  parent process's `/proc/<pid>/environ`. That was already true of a
  certify key in the environment. So an entry the Action signs, keylessly or
  with a key, shows that the repository's workflow published it, not that the
  code under audit could not have influenced it. The jail substrate has its
  own process namespace and is not affected.

- **`--substrate workspace` no longer hands the audited suite your desktop
  session.** `DISPLAY`, `WAYLAND_DISPLAY`, `WAYLAND_SOCKET`, `XAUTHORITY` and
  `DBUS_SESSION_BUS_ADDRESS` are removed from the test command's environment,
  alongside corral's own model keys, for `certify --repo` and `corral review`.
  The workspace substrate runs the suite on the host once per mutant, so a
  suite with UI tests opened real windows on the operator's screen again and
  again. A suite that needs a display gets one in its own test command, for
  example `-- xvfb-run -a cargo nextest run`. If you ran corral itself under
  `xvfb-run`, move `xvfb-run` into the test command. The jail never passed
  these.

### Fixed

- **The jail binds the toolchain your test command names, and nothing a
  repository's file names.** The jail found the programs to bind by
  splitting corral's own coverage scripts at every space and `;`, quotes or
  not. The JavaScript wrapper's `NODE_OPTIONS` value hid the operator's node,
  so a jailed unit run with a node outside `/usr` failed `not found`
  (commander.js, measured: all 109 units before the fix; 109 run, 4 failed,
  7 promoted after it, the same as with the system node). A test file named
  like `tests/x;/path/to/tool;.test.js` made the jail look up `/path/to/tool`
  and bind its directory. The script is now read with the shell's own
  quoting, and the JavaScript, TypeScript, Ruby and PHP wrappers pass your
  command as arguments rather than splicing it into the script.
- **TypeScript's compile gate checks under your project's tsconfig.** It
  pinned its own options (`es2022`, `strict`), so a repository failed the
  baseline check in code the audit never touched, and the gate was switched
  off for the whole run: mutants were graded by execution alone and authored
  tests were never type-checked. REA was audited that way: `es2022` refused
  its `toSorted` (es2023), and without its `exactOptionalPropertyTypes` a
  module its service imports failed TS2411. The check now extends your
  `tsconfig.json`, so every option applies as in your own build, and
  overrides only what keeps it scoped and emit-free: the files checked are
  still only the audited file and its test (your `include` and its errors
  elsewhere never enter), with no emit, `rootDir` at the repository, and
  composite, incremental and declaration output off. corral's own options
  remain only where there is no `tsconfig.json`, which is its single-file
  scaffold.
- **Proven tests with a multi-line import merge into a file that parses.**
  The merge moved an import to the top of the file by its first line only,
  so `import {` was hoisted and its names and `} from "…"` stayed below:
  REA's five proven tests merged into a file vitest could not parse. The
  check that runs them together then reported tests that "interfere (shared
  state?)", which they did not. An import now runs until its brackets
  balance (JavaScript, TypeScript and Python's `from m import (…)`), one
  import laid out two ways counts as one, and two parts importing different
  names from one module are kept as separate files, as one-line imports
  already were. The warning now says a failure together is interference or
  a broken merge, and points at the runner output that tells them apart.
- **A TypeScript test corral writes must type-check to count as proven.**
  When an authored test failed the compile check, corral re-ran the check
  without it to learn whether the source itself was broken, and skipped the
  check if so. TypeScript's check names the test only inside one script, so
  the re-run always failed (the test file was gone) and every TypeScript
  authored test with a type error was excused, then graded by execution,
  which strips types without checking them. On REA such tests (TS2352 and
  TS2820 in their own lines) were counted as proven. A failure the compiler
  reports against the authored test file is now never excused: the writer is
  shown the error and tries again, and a test that never type-checks is not
  a proof.
- **Proven tests that import different names from one module merge.**
  `import { A } from "m"` in one proven test and `import { A, B } from "m"`
  in another now become one `import { A, B } from "m"` in the merged file;
  they used to be refused, and on REA 5 of 6 proven tests arrived as
  separate files. A default or namespace import that differs, or one name
  bound two ways (`{ a as x }` beside `{ x }`), is still kept apart, and the
  run's log now gives that reason instead of a fixed one that was often
  wrong. `{ type X }` beside `{ X }` is one name and merges to `{ X }`.
- **`certify --repo` prints why a model seat failed.** A writer, challenger
  or critic seat whose model call failed had its error printed only to the
  per-file progress stream, which `--repo` discards, so the log said only
  "unreachable, rate-limited, or a server error". The seat's own error now
  reaches the log on that path.

## [v1.0.0-rc.28] — 2026-10-21

### Fixed

- **Fixtures in a test tree reach the jail.** The jail's copy of a
  repository dropped every file that is not valid UTF-8 except under a
  `testdata` directory, which is Go's convention. Other languages keep their
  fixtures in their test trees, so pylint's
  `tests/regrtest_data/unicode/*_utf_32_bom.txt` were dropped and two of its
  tests failed inside the jail on unmutated code. A non-UTF-8 file in any
  directory a language names as a test directory (`tests/`, `spec/`,
  `__tests__/` and the rest) is now copied too; one outside every test tree
  still is not.
- **A failing instrumented suite says it failed.** When the per-test
  selection run exited non-zero, its last line, the test runner's own summary,
  was handed to the JSON reader: pylint's `2 failed, 440 passed` was reported
  as `invalid character 'f' after top-level value`. The note now gives the
  exit code and the line the run ended on.

## [v1.0.0-rc.27] — 2026-10-21

### Added

- **`certify --repo --jail bwrap|container|sandbox-exec`.** The scan always
  ran in the platform's default sandbox (bwrap on Linux), while
  `certify --local` and `doctor` could already run theirs in a container.
  `--jail container` runs every test command in `CORRALAI_EXEC_IMAGE`, so a
  project's test dependencies can live in an image instead of being installed
  under `/usr` on the host. Same container flags as `--local`: offline,
  read-only root, every capability dropped. `--jail` beside
  `--substrate workspace`, which runs no sandbox, is a usage error. Go
  repositories that need `go mod vendor` are still refused under the
  container backend, as they are on `--local`. `review` still takes the
  default sandbox.
- **Every scan entry names the jail it ran in.** `certify --repo` and
  `certify --local` entries record `SandboxBackend` (`bwrap`, `container`,
  `sandbox-exec`) and, for a container, `SandboxImage` as
  `<ref>@<image id>`: the toolchain the tests ran with, pinned to the ID the
  runtime resolved, since a tag can be rebuilt. `Substrate` said only
  `jail`, which could not answer which one. `certify --repo` refuses a
  container image the runtime cannot identify before any spend. Both fields
  reach the warehouse (`sandbox_backend`, `sandbox_image`, added to an
  existing `corral_scans` on the next push) and the record page. Entries
  written before this name no jail. The verdict cache keys on the image too,
  so a verdict graded in one image never answers for another; a jail with no
  image keeps the key it had, so cached bwrap verdicts stay valid.

### Fixed

- **Go 1.26.10, github.com/klauspost/compress 1.18.7.** The standard-library
  advisory in `crypto/x509` (GO-2026-6809, fixed in go1.26.10) is reachable
  from corral's own call paths, so the module floor and the Dockerfiles move
  up. `klauspost/compress` comes in through DuckDB's Arrow dependency; its
  advisory is in the `s2` package, which corral does not reach (govulncheck
  does not report it), and it moves to the patched release anyway.

## [v1.0.0-rc.26] — 2026-10-20

### Breaking

- **A ledger can now say who may sign it, and every entry corral writes is
  now `corral-ledger-5`.** `corral ledger signer add|revoke|list` registers
  and retires signing keys inside the chain itself: a registration or
  revocation is an entry, signed by the root key, and `verify` checks each
  later entry's signature against the key the chain registered for it rather
  than one key for the whole ledger. What breaks:
  - **An older corral cannot read a ledger this corral has appended to**,
    signers or not, because every new entry is format 5. That applies as soon
    as any entry is appended by this version, by anyone, to any ledger.
    corral's own `corral/ledger` receives none until a release carrying
    format 5 is tagged and the docs are pinned to it. Older entries verify
    unchanged here.
  - **`keyid` is the key's fingerprint** (`ed25519:` and 16 hex characters of
    its SHA-256) on new entries, not the name `corral-certify`; on older
    entries `corral-certify` still means the root.
  - **`verify` output changed for every signed entry, plain chains
    included:** it reads `signed by root (<keyid>)` or
    `signed by <name> (<keyid>)` where it used to print the bare key name.
    Anything parsing that line must change.
  - **`corral ledger checkpoint` on a chain that has signers** is a root
    operation: it needs `CORRALAI_LEDGER_ROOT_KEY` and `--expect-head <hash>`
    from outside the directory. A chain without signers checkpoints as before.

  Also new, not breaking: root operations read the root seed from
  `CORRALAI_LEDGER_ROOT_KEY` alone, never from a file corral finds, and never
  fall back to the machine's certify key. `--pub` and `CORRALAI_LEDGER_PUBKEY`
  name only the root; with neither, signatures are still not checked, and a
  keyless read believes any signer entry that names the root, so only a read
  under the root key authorizes anything.

- **`certify --local` takes its subject from `--repo-dir`, not from where you
  ran it, and a repository that cannot be derived is recorded as unknown.**
  - **The recorded repo and commit change for anyone who ran `--local` from a
    different directory than the one audited.** Before, repo came from the
    process's working directory (`git config --get remote.origin.url`) and
    commit from its HEAD, so a run was filed under whatever repository the
    shell sat in. Now both come from `--repo-dir`'s git, and the repo is
    `git remote get-url origin`, which applies `url.<base>.insteadOf` rewrites:
    the name can differ from the raw configured URL. A trailing `.git` is
    dropped, the rule `certify --repo` already used, so one checkout is filed
    under one name by both verbs (`https://github.com/o/r`, not
    `https://github.com/o/r.git`).
  - **A `--local` run with no `--repo-dir` used to record the working
    directory's origin and HEAD and now records `""` (identity `none`)**, since
    there is no repository to ask about.
  - **`--repo` and `--commit` on `certify --local` are now both-or-neither.**
    Passing exactly one exits 2.
  - **`""` (identity `none`) replaces the invented `"local"`** as the repo and
    commit when git cannot tell, in store rows and in ledger entries, and
    `certify --repo` no longer hands a tree without a HEAD the commit
    `"local"`. A reader that matched the string `local` must match the empty
    value. A typed `--repo` and `--commit` are recorded as identity `operator`.

### Added

- **`certify --local` writes a ledger entry.** One hash-linked entry per run
  (signed when a certify key is configured) goes to the machine ledger
  (`$STATE/ledger`; `CORRALAI_MACHINE_LEDGER` moves it), where before a
  `--local` run left no ledger entry. Not breaking: it is fail-open (a failure
  is printed and never changes an exit code) and `--no-ledger` opts out. A new
  `--ledger <dir>` writes it there as well; it is refused inside `--repo-dir`,
  because `--local` never writes into the checkout, and a machine ledger that
  resolves inside `--repo-dir` is skipped with the reason printed. `corral
  demo` runs `--local` and has no opt-out: its entries go to the machine ledger,
  so its measurements are not kept only in DuckDB. They record no repo identity
  (empty repo and commit, identity `none`), even when the demo directory is inside a git
  checkout.
- **Ledger entries carry what the run did, and `review` keeps a copy too.**
  A scan entry now records whether the audited tree differed from HEAD
  (`TreeDirty`: unknown when git could not say or when the recorded commit
  is not HEAD, never `false` by default), how the repository was identified
  (`git`, `operator` or `none`), and, per audited file, three row sets: the
  seats that ran with their scorecard counts, the critic's findings, and,
  only when a challenger writer ran (`--shadow-writer-model`), each writer
  seat's killed-or-survived outcome per surviving mutant. An entry is signed
  as a whole when a certify key is configured, rows included. On
  `certify --repo` an `--attest` statement also signs the three row sets as
  `telemetrySha256`; that digest covers only them, and the critic's evidence
  text is not in it. A `--local` entry has no statement, so its rows are
  covered by the entry's signature alone. Entries stay `corral-ledger-5` and
  a bundle without the new fields hashes as before. Two runs appending to one
  ledger directory at once (two certify runs sharing the machine ledger) now
  take turns under a lock instead of both linking to the same head, which
  had broken the chain for good. `certify --repo` and `corral review` write their entry where they
  did and also append a copy to the machine ledger, fail-open and never inside
  the audited checkout (skipped with the reason printed if it resolves there);
  `--no-ledger` skips it, a `--ledger` that already is the machine ledger is
  not written twice, and a `--repo` tree with no commit writes no entry. Where
  each verb writes is stated in `AGENTS.md` ("Where corral writes") and the
  configuration and trust-and-security pages.

### Changed

- **`corral ui` and the public record page now render the ledger with one
  renderer, `internal/recordview`, and agree on what it says.** They used to
  disagree on which verdicts count, how chain checks pair with entries, and
  what an unchecked signature means. Now chain checks pair by hash, a failed
  signature never shows as "unchecked", only live verdicts count, a retracted
  review is marked retracted on the chain page (the public record included),
  and an empty chain no longer calls itself intact. An entry signed by a
  registered signer names it. A target with no ledger says so instead of
  showing zero counts, and seal rows whose baseline failed sort after the
  graded ones instead of ranking by a 0.00 kill rate. The pages fit a 375px
  screen. What a script or proxy may notice:
  - `corral ui`'s single-page app is gone, along with `/api/ledger` and
    `/api/seal`; the record is served as pages.
  - In read-only mode a POST to a write route returns 405, not 404.
  - A seal that cannot be read shows an error banner instead of a 500.
- **`corral ui --write` keeps its launch token out of URLs.** The printed
  URL's `#t=` fragment moves into the tab's `sessionStorage`, leaves the
  address bar, and is sent only as a Bearer header; every page picks it up,
  so the URL the command prints works on any page. A tab that never opened
  that URL cannot write. This runs in a real headless browser in CI.

## [v1.0.0-rc.25] — 2026-10-18

- **JavaScript, TypeScript and Ruby critics must now judge every test.**
  The critic is handed the test file's tests by name, read from the source:
  describe/it titles for jest, vitest, mocha and node --test, rspec's full
  descriptions, and minitest's `Class#test_name`. Until now only Go, Python,
  PHP and Rust critics got the list; in these three languages a critic could
  skip tests or name ones that do not exist. A file whose tests cannot all be
  named exactly gets no list, as before: tests generated with `.each`, a loop
  or `define_method`, shared examples, a title built at run time, a test
  under a braceless `if`, a test function renamed on import
  (`import { test as check }`, or `node:test` imported or required under
  another name), and JSX text with an apostrophe in a React test file. The
  rename case was found by an outside review, which showed node running a
  test the list left out. The names were checked against what real jest, vitest, mocha, node,
  rspec and minitest list for captured fixtures, and three real audits
  (jest, mocha, rspec) handed their critics the list and got all four tests
  judged. Cached verdicts are re-measured once (VerdictGeneration 33).
- **Every 95% interval is now over distinct edits.** The certification gate
  already took its interval over distinct measured edits, but the interval
  printed by `certify --local` and `--repo`, signed into the audit statement
  and shown on the public record page was taken over every graded mutant,
  duplicates included, so eight copies of one edit printed as n=8 with a
  band far narrower than one observation supports. The verdict now carries
  the distinct sample (`mutants_distinct`, `mutants_distinct_survived`, also
  new nullable ledger and warehouse columns), and every interval uses it,
  printed as `(n=3 distinct)`. Ledger entries written before this keep their
  band, labelled "duplicates counted". Found by a claims review of the docs.
- **jest and mocha are recognized when run by their entry script.** The
  jail form the docs give, `node ./node_modules/jest/bin/jest.js` (or
  mocha's `bin/mocha.js` / `bin/_mocha`), was read as node's own test
  runner, so tests were never listed, no killing test was named, and the
  critic's claims went unchecked. It now gets the jest or mocha row, and its
  list commands were run against real jest 30.5 and mocha 11.8.
- **`scans show --evidence` and `corral brief` now say when the proven tests
  fail together.** Both hand back the stored authored test, and neither
  read the recorded result of running the tests together, so a test file
  the live report had flagged could be adopted later with no warning. Both
  now print the same warning and runner output as the live report. Found by
  an outside review.
- **`corral review --substrate workspace` runs each reproduction from a
  fresh copy of the commit.** One worktree served the whole review, and a
  script's own edits were never undone, so a later finding, or the
  verifier's refutation, could pass or fail on what an earlier script left
  behind instead of on the reviewed commit. Each script now gets its own
  worktree, which is removed afterward. The default sandbox already worked
  this way. Found by an outside review.
- **A critic whose model call fails no longer ends the audit.** The critic
  is advisory and never decides a verdict, yet a failed critic call stopped
  the run as COULD-NOT-GRADE, discarding mutants already scored. The audit
  now continues, and the verdict marks the critic review INCOMPLETE rather
  than clean. Found auditing Warp with an `antigravity` critic.
- **Proven tests are now also run together.** Each authored test is proven
  alone, so tests that each pass alone could still break each other in one
  suite. On Warp's `secret_redaction`, ten proven tests swapped one global
  regex and one failed when the file ran in parallel. A per-survivor run with
  two or more proven tests now runs the merged file once on the unmutated
  code. The verdict records `authored_together` (`pass`, `fail`, or absent
  when not checked), and both `certify --local` and `--repo` print a warning
  with the runner's output when it fails. Counts and status are unchanged.
- **Public claims now match what the record guarantees.** The docs and
  site now say that ledger entries are signed only when a key is present,
  that the key holder can re-sign the whole chain, that dropping the
  newest entries leaves a valid chain, and that `ledger verify` reports an
  unsigned entry among signed ones as a note; only an external anchor
  detects those. Corral attempts a test for each survivor and keeps the ones
  that prove, rather than writing one for every bug, and a fresh run can
  miss a gap an earlier run found. Prior work that plants faults and writes
  tests to kill them (Meta's ACH, LLMutantKiller) is cited, and dated field
  notes carry visible corrections. `corral ledger`'s help says the same.
- **One-time cache miss.** `reposcan.VerdictGeneration` is now 33 (rc.24
  shipped 28). Every verdict cached before this change is re-measured once.

## [v1.0.0-rc.24] — 2026-10-17

- **A verdict could certify on less evidence than its exam-size rule
  allows. Fixed.** Two ways, both found by an outside review and reproduced
  with real shell runs. First, a mutant whose grading command fails on the
  unmutated code is *unmeasured*, neither killed nor survived, but the
  verdict still counted it as graded: one measured kill beside seven
  unmeasured mutants printed "killed 8 of 8" and certified. Unmeasured
  mutants are now left out of `MutantsTotal`, counted in a new
  `mutants_unmeasured` field, and printed on the verdict. Second, duplicate
  mutants (byte-identical edits, graded once) still count toward the kill
  rate as before, but the interval that decides whether an exam is big
  enough to certify is now taken over *distinct* edits: eight copies of one
  fault are one observation and can no longer certify. `VerdictGeneration`
  is 28, so cached verdicts are re-measured once.
- **`corral review churn`: is the review loop draining the code or churning
  it?** For every review on the ledger, each finding's line is blamed at the
  reviewed commit. It is **drain** if the line was there when the previous
  review of its file looked, **churn** if it was written since, and a **first
  look** if no earlier review covered the file. Findings that fell (refuted by
  a person, or by execution) are not counted. This is the hand count from the
  "For every season, churn" field note, now a command: no model runs, nothing
  is written. One approximation, stated in its output: churn counts every
  line written since the previous review, not only the commits that fixed its
  findings, because the record does not say which those were. On corral's own
  ledger it reproduces the field note's churn column for the September gate
  and transparency rounds (5 and 5) and its drain within one finding each.
- **`corral review` shows an API seat the commit it reviews, not your
  working copy.** The entry is recorded against HEAD and its reproductions
  run on HEAD, but an API reviewer and verifier were shown the files as
  they stood in your checkout, uncommitted edits and untracked files
  included. A finding about uncommitted code was then graded against
  different bytes and demoted. Both seats now read the same detached
  worktree an agentic seat already did. Found by an outside review.
- **`corral review` runs its reproductions in the sandbox.** A reproduction
  is a model's shell script, and it ran in a plain git worktree on your
  machine, with the network on and only model keys removed from its
  environment — the one place corral ran model-written code outside the
  sandbox `certify` grades in. It now runs there by default: offline, a fresh
  copy of the tree at the reviewed commit per script, your installed
  dependency directories bound read-only, Go and Rust dependencies vendored
  as `certify` vendors them. With no sandbox on the machine, review (and
  `review recheck`) refuses before calling a model. `--substrate workspace`
  keeps the old worktree, for where the caller is the isolation boundary; the
  GitHub Action passes it, as it already does for the audit, and the review
  entry records which one ran. A script that needs the network, git history
  or a binary file outside `testdata` now fails, and its finding is demoted.
  The sandbox is prepared before any model is paid, so a repository it
  cannot seed costs nothing. The review entry records which dependency
  directories were mounted, and says which ones this machine's sandbox could
  not mount. The toolchain mounted is the scope language's own, never one a
  script names. A script killed by a signal (the sandbox reports it as exit
  128+N) is recorded as not run, in a review and in `review recheck` alike, so
  a crash is never read as a result. `review recheck` of a finding reproduced
  in a worktree (every entry before this, and every one the Action writes)
  does not read a failure in the sandbox as a fix, since the sandbox has no
  `.git`, network or binaries; it says to recheck with `--substrate workspace`.
- **Fixed: a dependency directory could mount a path outside itself.** An
  entry of `node_modules` (or any bound dependency directory) that is a
  symlink leading out of it was mounted into the sandbox at its target, for
  `certify` as well as `review`. Such an entry is now skipped; a link that
  stays inside, as pnpm's do, still mounts.

- **The killing test is named, and a partly failing authored test is
  salvaged, in every language but Rust.** jest, vitest, mocha, `node --test`,
  rspec and minitest now record which test killed each mutant
  (`killed_by`), read from the runner's own default output. And when a
  test corral writes fails some of its cases on the unmutated code, those
  eight runners (the six plus PHPUnit and `go test`) rerun it without the
  failing cases and keep what the rest prove, as pytest already did, instead
  of discarding the whole file. Each skips in its own way: `-t` with a
  negative lookahead (jest, vitest), `--grep --invert` (mocha),
  `--test-skip-pattern` (node 22.1 or later), `-E` (rspec-core 3.12 or
  later), `--exclude` (minitest, only for `ruby <file>`), `--exclude-filter`
  (PHPUnit 10 or later), `-skip` (Go 1.20 or later). An older runner rejects
  the flag, so nothing is salvaged; a skip can drop more than the failing
  cases (jest's `-t` ignores case; a failing Go subtest skips its parent;
  a failing PHPUnit data set skips its method) but can never keep a failing
  one in a passing rerun. A skip can also run MORE than the original
  command did: rspec's `-E` replaces the project's tag exclusions
  (`filter_run_excluding :slow` specs run again), and a command-line
  `--grep` or `-t` replaces one set in a config file. So every mutant a
  salvage kills is graded once more under the same command with the
  project's own tests alone, and a kill they make there is not credited to
  the authored test. Each was run against the real runner
  (`scripts/capture-runner-fixtures.sh`); `node --test` was also run on
  node 24, which prints its spec reporter where node 22 prints TAP, and
  both are read. The salvage rerun is also built the
  way a one-test run is, so it goes through `npm test`'s `--` and is refused
  where the operator's command already filters by name; a pytest id
  holding shell syntax is now quoted rather than handed to the shell. Not
  covered: Rust (Phase 5), a test title holding the runner's own separator
  (` › ` in jest, ` > ` in vitest), whose failure is then mislabelled and
  not skipped, and a reporter other than the runner's default (for node,
  other than TAP or spec).
- **Fixed: a one-test `node --test` run could run every test.** node reads
  its options only before the first file, and the flag that picks one test
  was placed after the operator's paths, so with `node --test tests/` it was
  ignored and every test ran; a kill was then credited to the one test a
  critic named. The flags now go right after `--test`.

- **A critic's "this test can never fail" claim is checked by execution on
  every run, and a refuted one leaves the count.** The named test runs alone
  against the run's mutants; if it kills one, the claim is false, and the
  verdict now records it under `refuted_findings` instead of counting it with
  the claims that stand. This check used to run only when a critic-score
  store was attached, which `certify --repo` (and so the GitHub Action) never
  does, so every claim reached the record unchecked. On Warp's
  `crates/fuzzy_match` a claude-haiku-4-5 critic called two tests vacuous
  that fail the moment the guard clause they cover is deleted.
- **Rust can run one test alone.** libtest gets `-- --exact <path>` and
  nextest `-E 'test(=<path>)'`, built from the operator's own command, so a
  package filter and the runner survive. The test's full path comes from the
  runner's own list (`-- --list`, or `cargo nextest list`), and a critic's
  name is mapped to the one listed test it names; a name that matches more
  than one (the same test name in two modules) is left unchecked, since
  running it would run the other test too. A nextest command carrying its own
  filterset is not narrowed, for the same reason.
- **Test runners are one table, and what each language supports is a
  generated page.** Everything corral knows about a runner — its fail-fast
  flag, how it lists tests, how it runs one, how it names a failure — is now
  one row per runner in `internal/lang/runner.go`, instead of a method per
  language that re-detected the runner each time (and, for jest, mocha and
  vitest, was written once for JavaScript and again for TypeScript). Nothing
  a run does changes, with two exceptions: a `python -m unittest` command no
  longer gets pytest's `--deselect` when an authored test is salvaged
  (unittest exits 2 on an option it does not know, so that rerun could never
  pass), and Rust says why `--matrix` is unavailable (its test ids are
  resolved through the runner's list, which is the whole crate rather than
  the test file; the critic still checks claims through that list). The new
  [language-support page](docs/corral/language-support.md) is rendered from
  the same table, so it cannot claim what the code does not do, and every gap
  it shows carries its reason.
- **A critic's claim is checked by execution in JavaScript, TypeScript, Ruby
  and PHP too.** jest, vitest, mocha, `node --test`, rspec and PHPUnit can
  each list a test file's tests and run one alone, built from the operator's
  own command. Until now a "this test can
  never fail" claim in those languages reached the record unchecked. A test
  is run alone only when nothing else would run with it: these runners pick
  a test by its describe/it titles joined by spaces, so `Calc > adds` and a
  top-level test named `Calc adds` are both left unchecked, and so is any
  test whose name node also matches as a leaf or suite name (jest also
  matches without regard to case). A test the runner reports but corral
  cannot run alone, such as a node test with subtests, still makes a name
  ambiguous. Each runner was
  run against a fixture suite (jest 30.5, vitest 3.2, mocha 11.8, node 22,
  rspec-core 3.13, PHPUnit 11.5;
  `scripts/capture-runner-fixtures.sh`). node has no collect-only mode, so
  listing for `node --test` runs the test file once, on unmutated code.
  Not covered: minitest (no list mode), commands that hide the runner behind
  a script such as `npm test` or `composer test`, a shell-wrapped command
  (so Ruby's stock command, which is one, still does not get this), and
  vitest majors other than 3. `--matrix` stays off for these runners, as for
  Rust: their list is what the command runs, which a directory argument or a
  `.mocharc` widens beyond the test file, so a matrix would offer other
  files' tests for deletion.
- **`npm test` is read through its script, and `--runner` names a runner
  corral cannot read.** A test command that runs a package script (`npm
  test`, `yarn test`, `pnpm test`, `composer test`, `npm run <name>`) is
  read statically from `package.json` or `composer.json`, once at run start,
  and the run says what it found (`npm test → jest (package.json
  scripts.test)`). When the script is one command, the runner gets its own
  arguments through the launcher: fail-fast, the test list and one-test
  runs, so the critic's claims are checked. A compound script (`jest &&
  eslint .`) is detected but gets no arguments, because npm and Composer
  append them to the end of the script, where `--bail` would reach eslint.
  Each launcher's separator was run: npm 10.9 and pnpm 9.15 after `--`,
  yarn 1.22 directly, Composer 2.9 after `--`. `certify --runner <id>`
  overrides detection (ids are on the language-support page); a typo, or a
  runner of another language, is refused before anything is spent, and
  corral still runs the command as given. The coverage wrappers now take
  their runner words from the runner table. A script corral did not read (no
  manifest, a Composer array of several commands, a workspace or
  `--working-dir` flag pointing at another package) or one naming a tool it
  does not know (`pest`, `php artisan test`) gets no arguments, and the run
  says so. jest through npm, yarn and pnpm and PHPUnit through Composer were
  each driven end to end (list, resolve, one test run). Not covered: yarn 2
  and later, vitest through a script (its list rewrites the subcommand),
  a script that calls another script, Composer scripts starting with `@`,
  Makefiles, and a `runner` input on the GitHub Action.
- **One-time cache miss.** `reposcan.VerdictGeneration` is now 28 (rc.23
  shipped 23). Every verdict cached before this change is re-measured once.

## [v1.0.0-rc.23] — 2026-10-15

- **PHP's test critic must judge every test in the file.** It used to get no
  list of the file's tests, so nothing checked that its answer covered them
  all. Replayed four times on webmozart/assert's `tests/AssertTest.php` (14
  tests), a claude-haiku-4-5 critic judged 5, 1, 6 and 0 of them, filed
  findings against data-provider cases it named as tests, and on the empty
  answer fell back to the tool loop (8 calls instead of 1). The critic is
  now handed PHPUnit's tests by name (`Class::method`: public `test*`
  methods and those marked `#[Test]` or `@test`), as Go and Python have
  been, and an answer that skips or invents one is refused. Checked against
  a lister built on PHP's own tokenizer over the test files of PHPUnit,
  symfony/console and laravel/framework: 2,512 files, 18,459 tests, no
  difference.
- **The run output says which path the critic took.** A line per file now
  reads `test-critic: typed critic judged N test(s), M flagged`, or names
  the fallback to the tool loop and the parse errors that caused it. That
  text was computed and read only for its "incomplete" marker, so a critic
  that made seven calls instead of one could not say why.
- **Rust's test critic must judge every test in the file, too.** The critic
  is now handed libtest's tests by their module path within the file
  (`tests::name`, or `name` at the top of a `#[path]` test file): functions
  at module level marked `#[test]`, `#[tokio::test]` or any attribute whose
  path ends in `test`, `#[rstest]`, `#[test_case]` or
  `#[wasm_bindgen_test]`, including those inside a `proptest!` block. That is
  a suffix of libtest's own path, which `cargo test` matches by substring.
  Checked against a lister built on tree-sitter's Rust grammar over Warp,
  django-bolt and two small crates: 4,175 files, 16,162 tests, the same
  list everywhere except 25 `proptest!` tests that tree-sitter cannot see
  inside a macro and this lister does.
- **One-time cache miss.** `reposcan.VerdictGeneration` is now 23 (rc.22
  shipped 21). Every verdict cached before this change is re-measured once.

## [v1.0.0-rc.22] — 2026-10-15

- **PHP grades mutants in parallel on `--substrate workspace`.** Two things
  kept a Composer project at one mutant at a time. A private tree linked
  only top-level dependency directories, so a PHPUnit installed under
  `tools/phpunit/vendor` was missing from every tree and the baseline failed
  in all of them; every git-ignored dependency directory is now linked at
  any depth (a monorepo's `packages/*/node_modules` has the same shape).
  Then, because PHP resolves `__DIR__` through a symlink, Composer's
  autoloader in a linked `vendor/` located the project in the ORIGINAL
  checkout, so a tree never ran its own mutant — the pool's canary caught it
  and refused to parallelise. `vendor/autoload.php` and `vendor/composer/`
  are now copied into each tree, and the rest of `vendor/` stays linked. On
  webmozart/assert's `src/Assert.php`: 6 trees instead of 1, and the dev pass
  over 40 mutants took 8s instead of 37s.

- **PHP: the writer can prove a survivor in a class that depends on
  another file.** The PHP compile check loaded the file without Composer's
  autoloader, so any class using a trait, parent or interface from another
  file failed it unmodified. The mutant side already switched such a check
  off; the writer's side did not, and refused every test it wrote as "does
  not compile". On webmozart/assert's `src/Assert.php` that made the one
  survivor unprovable. The check now loads `vendor/autoload.php` when the
  project has one, and a compile check the unmodified source fails no longer
  rejects an authored test (the test's own checks still do). Re-run on the
  same file: the survivor was proven on the writer's first attempt, by a
  test calling `Assert::notNegativeInteger(-1)` — the suite tests `-123`,
  never `-1`.

- **`--max-tokens` holds under parallel calls.** The cap was checked before
  each call and charged after it, so every call that started before the
  first one finished was admitted at a spend of zero. The test-writer sends
  one call per survivor at once, and `--max-tokens 1` on a Warp replay spent
  97.8k tokens over 8 calls. A call is now admitted only while the spend,
  plus every call in flight sized at the largest call the run has measured,
  leaves room for one more; otherwise it waits for room or, past the cap, is
  refused without dialling. Until one call has been measured, one call runs
  at a time, so a capped run's first parallel batch waits for its first
  call. The overshoot is now at most about one call, as documented. The cap
  line reports the run's real totals (`REACHED — N call(s) made, M tokens
  spent`); it said "after 1 call(s)" beside the tokens of eight.

## [v1.0.0-rc.21] — 2026-10-14

- **A compile check never costs a file its grade.** The check that a mutant
  still builds is first run on the unmutated file. That run used to be held
  to the per-mutant test timeout, and any failure made the whole file
  COULD-NOT-GRADE: on Warp, before rc.20 scoped Rust's check to one crate, it
  died 54 seconds in. The first run now gets the file's whole budget and is
  timed. If it cannot run, the gate is switched off for that file and every
  mutant is graded by execution. Each mutant's check is capped at three times
  the measured time, never below the test cap; a mutant whose build runs
  past that is invalid, with the reason. A check that fails to run on one
  mutant grades that mutant by execution and is counted. Only the run's own
  `--timeout` or an interrupt still stops it here. When the gate is off, or
  skipped some mutants, the run's progress output now says so; before, that
  note was computed and never printed. It is not yet part of the signed
  verdict.
- **The ledger-branch recipe's attestation step works.** The workflow in
  `docs/corral/github-action.md` used `actions/attest` with no predicate,
  which it refuses, over `scans/*.json`, which matches no entry (entries are
  `.json.gz`). It is now `actions/attest-build-provenance` over
  `scans/*.json.gz`, and the example names the permissions the job needs
  (`contents: write`, `id-token: write`, `attestations: write`). Found by
  running the recipe in a fork of Warp.

## [v1.0.0-rc.20] — 2026-10-14

- **Rust.** A Rust source whose test module is declared in a separate file
  (`#[path = "foo_tests.rs"] mod tests;`, or `mod tests;` and rustc's default
  file) can be audited by `certify --local --repo-dir` and `certify --repo`,
  with `cargo test` or `cargo nextest run`, on a stock rustup install under
  `--substrate workspace`. Measured on Warp's `crates/fuzzy_match` at
  714c51f1, from a clean Ubuntu container with rustup in `$HOME` and
  Gemini 3.8 Flash seats: 37 mutants graded, kill rate 0.14 (95% interval
  0.06–0.28), 29 survivors proven missing tests, 0.4M input tokens, 10m42s.
  The entries below say what is and is not covered.
- **`certify --repo --path <dir>` audits one part of a repository.** The
  checkout stays whole, so tests elsewhere still pair and the build still
  sees the root's files (a Cargo workspace manifest, a monorepo's
  `package.json`); candidates, exclusions, counts and the `--diff-base`
  change list are cut to the directory. A path that is absolute, outside the
  repository or not a directory is refused. The scope is recorded in the
  ledger entry, in a new `corral_scans.scope` warehouse column, and on the
  record page.
- **The Action takes a `path` input**, passed as `--path`.
- **A dry run names the files it would audit**, in rank order, each beside
  the test it is graded against. It said "jobs below" and listed only the
  exclusions; the jobs reached `--json` alone.
- **Rust's compile gate builds the crate the suite grades.** It was
  `cargo test --no-run` with no package, which from a workspace root built
  every member and could run past the per-mutant timeout before one mutant
  was scored. It now goes through the same crate scoping as the test command.
- **The record page shows audits, not just reviews.** Each scan entry on
  corralai.dev/ledger has its own page: the kill rate with its interval, the
  survivors as diffs, the proven gaps and where corral's test lands.

- **Agent seats in every seat, not only `review`.** A coding-agent CLI
  (`claude-code`, `codex`, `antigravity`, or one you define as
  `CORRALAI_AGENT_<NAME>`) can now fill any CLI seat: `certify --local` and
  `--repo` (`--writer-model`, `--mutant-model`, `--critic-model`,
  `--derive-model`), `demo`, `doctor`, goal derivation and the shadow seats,
  through one resolver, `agentbackend.ForSeat`. A seat runs on the agent's own
  login, so on a subscription it needs no API key. Run on 2026-10-13 with no
  API keys in the environment: a `demo` on `codex` and `claude-code` (5 of 11
  mutants killed by the dev suite, 6 of 6 survivors proved) and a real
  `review` round. `antigravity` was not measured. How to define your own agent,
  and what was measured, is in `docs/corral/agent-seats.md`.
- **Changed behaviour: review's built-in `claude-code` seat now starts cold.**
  It no longer sees your own `CLAUDE.md`, memory, skills or MCP servers; a
  one-line prompt measured about 94-108k input tokens without the cold flags
  and 561 with them. If a review relied on the seat knowing your conventions,
  put them in the brief or the repository. The `codex` seat now passes
  `--ignore-user-config --ignore-rules` explicitly; nothing measured shows it
  loaded your setup before.
- **A seat that reports no tokens is `not metered`, not free.** An agent seat
  on the `text` wire shows `not metered` on the cost line, and `--max-tokens`
  refuses it, because a cap cannot bound what it cannot see. The warehouse and
  ledger scan token totals are NULL (omitted from the ledger) when nothing in
  the scan was metered.
- **`--max-tokens` now also counts goal derivation.** A file whose derivation
  was stopped by the cap is excluded as `derive-budget-exhausted`.
- **`models rank` and the scorecard exclude unpinned agent seats.** A seat
  named `codex` rather than `codex:<model>` records a tool, not a model, and
  is no longer counted as evidence about one. Review seats included: they used
  to be counted.
- **A missing agent CLI is refused up front, by every verb.** `certify`,
  `review`, goal derivation and `demo` check that a seat's CLI is on `PATH`
  when they resolve it, before any jail, store or model call. Before, only
  `doctor` checked, and `certify` ran its jail first and then filed the
  missing writer as `writer-failed`.
- **The Action no longer refuses agent seats by name.** Its review step
  refused `claude-code` and `codex` and missed `antigravity` and every agent
  you define. It now keeps no list, and two new optional inputs pass a login
  through: `claude-code-oauth-token` (as `CLAUDE_CODE_OAUTH_TOKEN`) and
  `codex-api-key` (as `CODEX_API_KEY`). The CLI must be installed on the
  runner. Neither input has been run on a runner yet, and `codex-api-key` in
  particular is not yet run: the variable name comes from the codex binary's
  own error text, not from its `--help`.
- **An agent seat inherits corral's environment.** An API key you export for
  corral's API seats also reaches the agent CLI, and a CLI that prefers an API
  key over its subscription login will bill the key. Unset it for an
  agent-only run. `codex`'s read-only sandbox still lets it read the host, and
  a certify prompt carries the audited source; see
  `docs/corral/agent-seats.md`, "What a seat can reach".
- **`antigravity` in certify runs without `--dangerously-skip-permissions`.**
  The flag is now added only when the caller grants tools (review does). Not
  yet run in certify.
- **Smaller fixes.** certify and review now compare seats the same way,
  ignoring case. A pin starting with `-` is refused. A timed-out agent call
  kills the whole process group, and Ctrl-C (or SIGTERM) kills every live
  agent seat's group and starts no new agent call, in every verb. The
  `--version` probe has a 10s bound. `review` records the verifier's tokens
  when its reply does not parse. `certify` says when an operator agent's
  vendor cannot be told. The public warehouse's `bug_catches` extract leaves
  out unpinned agent seats.
- **An interrupted run records nothing**, for every seat type. Before,
  `certify --repo` stamped the stopped file `executor-error` and still wrote
  its ledger entry, attestation and push, and an interrupted `certify` could
  bank what it had measured as a timed-out verdict. Now `certify --repo`,
  `certify --local` and `review` write no ledger entry, verdict, attestation,
  `--record-mutants` set or push. They label nothing, and exit **130** (new,
  the shell's Ctrl-C status) with `interrupted — nothing recorded`.
  `--record-stream` is the exception: it streams events as they happen, by
  design. A `certify --local` verdict already signed when the signal lands is
  reported as recorded. A review interrupted between its ledger entry and its
  push says the entry was written and not pushed. A process started with
  SIGINT ignored keeps ignoring it.
- **One-time cache miss.** `reposcan.VerdictGeneration` is now 21 (it was 17
  earlier in this release; 19 and 20 were skipped). Every verdict cached before this change is
  re-measured once.

- **Breaking: corral's files move out of `~/.claude`.** corral no longer
  creates or reads that directory. Databases and signing keys live in the
  state directory (`$XDG_STATE_HOME/corral`, else `~/.local/state/corral`,
  or `~/Library/Application Support/corral` on macOS; `CORRALAI_STATE_DIR`
  moves it), and the verdict cache in the cache directory
  (`CORRALAI_CACHE_DIR`). Every per-file `CORRALAI_*_DB` / `_FILE` variable
  keeps its name and still wins. `corral state paths` prints every file, its
  override variable and where it resolves.

  **Run `corral state migrate` once**, with the daemon stopped, and
  `--dry-run` first (`--from DIR` names a different source). A store whose
  only copy is still in `~/.claude` is refused, not recreated: otherwise the
  first run would mint a new certify key, and every entry signed after it
  would fail against your `LEDGER_PUBKEY`. Setting `CORRALAI_STATE_DIR` to
  the old directory uses the files in place instead. Migrate moves each
  file with its `-wal`, `-shm` and `.wal` side files (side files first, the
  database last), refuses on any conflict without touching anything, refuses
  a symlinked source, a running daemon (and a file whose lock it cannot
  probe), and a source owned by another user, and prints each key's public
  key before and after the move, exiting 1 if a moved key does not match. A
  side file already at the destination while its database is still at the
  source is a conflict, because it may be stale; after a migrate that stopped
  partway, re-run it with `--resume` to adopt such files (each is listed), and
  do not start the daemon until a migrate completes. A `.migrate-*` temporary
  file left in the destination by a crash is reported as a conflict for you
  to remove. The refusal
  and the migrate command are planned for removal in a later release (the
  first release after 1.0 is proposed, not decided).

  `certify --local` now resolves the bug-catch store even when no shadow
  pool is configured, so it can hit the same refusal. The TLS autocert cache
  and the repo workspace directory were left where they were.

  Memory: with no `CORRALAI_MEMORY_DIR`, entries are written to and indexed
  from `$STATE/memory`. Before, they were written to
  `~/.claude/projects/default/memory` and never indexed; those entries are
  not migrated, so copy that directory by hand if it holds anything you
  want.

- **`certify --repo` now recognises `.rs` files and reports the ones it
  cannot audit yet.** A Rust file whose tests live inside it (an inline
  `mod tests { … }`), or that declares no test module, cannot be audited: a
  test for it would be written over the file itself. Each such `.rs` source
  is listed as `test-landing-not-built`, never as a candidate, and the language profile shows it as
  `N not auditable yet (test landing not built)`. It never takes a `--top`
  slot, never counts as a second language for the selection and coverage
  pre-flight passes (a Python repository with a Rust extension keeps its
  Python test selection), and never makes corral prepare a sandbox or
  download Rust dependencies.
- **On `--diff-base`, a changed `.rs` file does not fail the gate.** It is
  treated as a changed file in a language corral does not audit, and is
  named in the scan output:
  `changed but not audited: <path> (test-landing-not-built — …)`. A pull
  request that changes only such Rust code reports NOTHING IN SCOPE and
  exits 0 — that change was not audited, and the line above says so.
- **The `.rs` refusal is narrowed to files whose test would land on
  themselves.** A Rust source whose own declaration loads a separate test
  file — `#[cfg(test)] #[path = "foo_tests.rs"] mod tests;`, or a bare
  `mod tests;` and rustc's default module file — is no longer refused by
  `certify --local --repo-dir`, `certify --repo` or `corral doctor`.
  corral's authored test is appended to that test file as a
  `#[cfg(test)] mod corral_tests { use super::super::*; … }` block (named
  `corral_tests_2`, … if the file already has one); the audited source and
  the project's own tests are left as they are, and on
  `--substrate workspace` the write into the real test file is journaled
  and restored like every other. `certify --adversarial`, the brain and
  `certify --local` without `--repo-dir` still refuse every `.rs` file:
  they grade single-file and have no repository to read the declaration
  from, and the refusal now says so; `corral doctor` passes such a file
  only with a note that it needs `--repo-dir`. This is a narrowed refusal,
  not Rust support.
- **In a jail, a Rust audit runs the system-wide Rust toolchain, not
  yours.** Under the bwrap jail and `--jail container`, `RUSTUP_HOME` is
  pinned to `/usr/local/rustup` and `CARGO_HOME` to a writable directory
  inside the jail, and graded runs set `CARGO_NET_OFFLINE=true` (the
  `cargo vendor` step, which needs the network, does not). So a jailed Rust
  audit needs a system-wide install —
  `RUSTUP_HOME=/usr/local/rustup CARGO_HOME=/usr/local/cargo rustup-init
  --no-modify-path --default-toolchain <version>`, with `/usr/local/cargo/bin`
  on `PATH` (plus `cargo install --locked cargo-nextest` for nextest) — and
  a `cargo` that is a rustup proxy under your home is refused before any
  spend when that install is missing. `certify --repo --substrate workspace`
  builds no jail and runs your own toolchain (`~/.cargo` is fine; see the
  next entry). The macOS sandbox does not apply these pins.
- **A requirement of the jail is checked only where a jail runs.** A
  language's toolchain check is now two halves: what every run needs (the
  test command's binary on `PATH`) and what only the jail needs. `certify
  --local`, `certify --repo` on the jail substrate, the brain and `corral
  doctor`'s sandbox check (when `--code` names the language) ask both;
  `certify --repo --substrate workspace` asks only the first. So:
  - a stock rustup install (`~/.cargo`, no sudo) is no longer refused on
    `--substrate workspace`; a jailed run's refusal now also names that
    substrate as the alternative;
  - a PHP run on `--substrate workspace` no longer probes the interpreter
    inside a sandbox, so it is no longer refused because the sandbox cannot
    follow `/etc/alternatives` (a run on the host never needs to), and no
    longer starts a sandbox at all just to check;
  - `corral doctor --code <file>` reports the jail-only refusal a jailed
    run would hit, instead of an inconclusive `--version` probe.
- **The tests a baseline passed only on a retry are recorded, not only
  printed.** `certify --repo` measured them twice — in the baseline
  stability runs and in the audit's own dev pass — and printed one list
  while the verdict kept the other. They are now one list on the verdict
  (de-duplicated), which the scan line prints and which reaches the ledger
  entry and a new warehouse column, `baseline_flaky` (one test per line),
  with or without `--push-source`.
- **The workspace pool's downgrade note no longer blames the suite.** When
  the baseline fails in several private trees at once, the note used to say
  "suite is not concurrency-safe". It may instead be that the copies lack
  something the suite needs — on a Rust crate, a Cargo workspace root
  outside `--repo` — so the note now says `baseline failed in N private
  trees at once (the suite may not be concurrency-safe, or the copies lack
  something it needs — …)`, followed by the run's own output as before.
- **Rust runs say how they differ from the project's own runner.** With a
  `.config/nextest.toml` in the repository and a `cargo test` command,
  `certify --local` and `certify --repo` say the project's nextest profiles
  (retries, timeouts, test groups) do not apply. Under `cargo nextest run`
  they say a test passed only on a retry (FLAKY) is graded as passed. Both
  name such tests from a file's unmutated baseline (`certify --repo` from
  its baseline stability runs and the audit's dev pass together, once); a mutant whose run passed only on
  a retry is counted as survived and is NOT named, and the disclosure says
  so. `nextest.toml` is a harness file, so changing it changes the verdict
  cache key.
- **Where a landed authored test goes is part of the record.** The verdict
  gains `authored_landing` — the file a Rust `corral_tests` block must be
  appended to, the only file it compiles in — and `baseline_flaky`. Both
  are columns in the warehouse and fields in the ledger entry (pushed with
  or without `--push-source`: neither is source), and
  `certify --repo` now prints "append it to <file>" exactly as `certify
  --local` does. Cached verdicts move to a new generation (now 21, after the agent-seat
  change below), so a verdict cached before this change is recomputed once
  rather than served without them.
- **A diff that deletes a Rust source's declared test file reports the
  source as not audited.** That source now lands on itself and is excluded
  as `test-landing-not-built`; the deleted-test check asks those sources
  too, so the deletion is named rather than silent.
- **`certify --local` and `certify --adversarial` print how they paired the
  test, for every language:** a new `  paired by <label>: <path>` line
  (`sibling`, `parallel-tree`, `flat-root`, … or `search`), where only a
  search used to be disclosed. `corral doctor`'s pairing line gains the
  same label in parentheses.
- **`certify --adversarial` and `corral doctor` refuse a `.rs` file up
  front.** `--adversarial` used to read the file and its test and send
  both to the brain, which then refused; it now refuses before reading
  anything. `doctor` used to report such a file `[ok]`; it now says it
  pairs but cannot be audited yet.
- **A source file cannot name a test outside the audit root.** A Rust
  `#[path = "…"]` test-module declaration is followed only while it stays
  inside the audit root: the repository for `certify --repo` and
  `--repo-dir`, but the WORKING DIRECTORY for a `--code` given on the
  command line without `--repo-dir` (absolute or not), checked after resolving symlinks.
  One that leaves it is never read, and the "no test found" message names
  it as refused rather than saying the file declares no test.
- **`go mod vendor` now runs inside the sandbox, never on the host.** When a
  Go module has no `vendor/`, corral vendors a throwaway copy before the
  audit. That step used to run directly on your machine; it now runs in the
  same isolation backend as the audit (bwrap by default), with network
  access for that one step only — the graded runs stay offline. What you
  will notice:
  - It needs a working sandbox. Without one, corral refuses and says to
    vendor the module yourself; it never falls back to the host.
  - It is refused under `--jail container`, which used to work: the
    container's root user can neither read the staging copy nor write
    `vendor/` into it. Commit `vendor/` yourself, or use `--jail bwrap`.
  - It starts from an empty module cache every time, so it downloads every
    dependency; your own `GOPATH`/`GOMODCACHE` are not used.
  - Passed through: the proxy variables (`HTTP_PROXY`, `HTTPS_PROXY`,
    `NO_PROXY`, `ALL_PROXY`, in either case) and Go's module settings
    (`GOPROXY`, `GOSUMDB`, `GONOSUMDB`, `GONOSUMCHECK`, `GOPRIVATE`,
    `GONOPROXY`, `GOINSECURE`, `GOFLAGS`). Your git and netrc credentials
    are not, so a private module that needs them can no longer be vendored
    by corral: vendor it yourself first.
  - On Linux backends `GOTOOLCHAIN` is `local`, as in every graded run: a
    `go.mod` that needs a newer Go than the installed one fails here, with
    Go's own message, instead of downloading a toolchain. The macOS backend
    does not pin it, so there `go` may still download one.
  - What the vendoring step can reach, exactly: on Linux it shares the
    host's network, so services listening on the host's loopback and
    abstract unix sockets are reachable from it; proxy variables are passed
    as they are, including any credential inside a proxy URL; on macOS the
    step may also look up any mach service. Of your home directory it can
    read only its own staging copy and the toolchain it runs. With rustup
    older than 1.28, a repository's `rust-toolchain.toml` can still make
    rustup download and run the toolchain it names during this step
    (inside the sandbox); 1.28 and later refuse.
  - The throwaway copy lives under your user cache directory
    (`~/.cache/corral/vendor` on Linux), not the system temporary directory.
    This fixes a bug: a `go.work` file in the temporary directory — which
    any local user can create — made every Go vendoring step fail with
    "cannot be run in workspace mode".
- **The sandbox no longer exposes a toolchain's secrets.** A toolchain
  installed under `~/.cargo` (rustup, or anything `cargo install`ed) or
  `~/.gem` was mounted whole, read-only, into every sandboxed run — with
  `cargo login`'s `credentials.toml`, registry tokens in `config.toml`,
  private git checkouts and RubyGems' `credentials` inside it, where the
  audited code could read them and print them into the record. Now:
  - a cargo home is mounted as its `bin/` alone, whichever of its programs
    runs the suite. When `bin/` holds rustup, rustup's own home
    (`~/.rustup`, or your `RUSTUP_HOME`) is mounted too, read-only — but the
    jail does not run the toolchains in it: `RUSTUP_HOME` is pinned to the
    system-wide `/usr/local/rustup`, so the proxy in `bin/` dispatches to
    that install (see "In a jail, a Rust audit runs the system-wide Rust
    toolchain" above). This holds whether or not you have run
    `cargo login`. A cargo home is
    exactly what cargo defines: your `CARGO_HOME`, or `~/.cargo` when it is
    unset (followed through a symlink), whatever it holds. Nothing else is
    one, so `/usr/bin`, `/usr/local`, `~/.local/bin`, Debian's
    `/usr/share/cargo`, Homebrew's prefix and its kegs (the `rustup` keg
    included) and a standalone Rust install are mounted as before. The cost:
    a second cargo home that `CARGO_HOME` does not name gets none of this.
    Inside `/usr` (or `/opt/homebrew` on macOS) — an image's
    `/usr/local/cargo` with `CARGO_HOME` unset — **nothing** in it is
    hidden: not `credentials.toml`, not registry tokens in `config.toml`,
    not `git/` checkouts. Anywhere else it is mounted like any other
    toolchain directory, which hides only its credentials file. Set
    `CARGO_HOME` to the cargo home your suite uses;
  - of `~/.gem`, only the directory the runner lives in;
  - your `CARGO_HOME` inside `/usr` (and, on macOS, `/opt/homebrew`) — the
    official Rust container image sets it to `/usr/local/cargo` — is hidden
    in every sandbox except its `bin/`;
  - a `RUSTUP_HOME` that is not a toolchain directory (for example
    `~/.config`), or that is a cargo home, is refused with a message
    instead of mounted.
- **The directory walkers that skip dependency trees now share one
  definition, declared by the language plugins.** `corral review`'s scope
  loading and planning, the repository reader the brain and the gate use,
  the jail's read-only dependency binds, the workspace pool's dependency
  links and `certify --repo`'s scan all read it. `corral review` now also
  skips `venv`, `.bundle`, `site-packages`, `.tox` and `target`, and no
  longer skips a directory named `site` (that was corral's own website,
  applied to every repository). The repository reader now also skips
  `.corral`, `.venv`, `venv`, `.bundle`, `site-packages` and `.tox`. The
  jail now bind-mounts a `site-packages` directory at any depth read-only
  instead of copying it into the seed (under bwrap, and under the
  container backend when the directory is world-readable, the same rule as
  `.venv`), and the workspace pool links a top-level `site-packages` into
  every tree, like `.venv`. What `certify --repo` scans and accounts for
  is unchanged. The jail seed and the vendoring staging copy do not use
  the shared definition: apart from the binds above, neither skips any
  directory but `.git` and cargo's build output (a `target` directory with
  a `Cargo.toml` beside it).

- **The coverage pre-flight runs on mixed-language repositories when the
  `--` command names a language.** Go's coverage instrumentation used to
  claim every command, so a repository with Go and Python files given
  `-- pytest -q` declined the pre-flight as ambiguous; it now claims only
  commands that pass its flags to `go test` (`go test …`, `gotestsum -- …`)
  and the Python run goes ahead. A repository with both JavaScript and
  TypeScript files no longer declines either: both instrument the command
  identically, so it is one run. A Go suite run through `make test` or
  `gotestsum` without `--` was never instrumented (the appended flags do
  not reach `go test`); the pre-flight now declines with a reason instead
  of running a command that could not produce a profile. The same language choice drives test selection,
  which is the default: a repository with Go and Python files given
  `-- pytest -q` used to grade every mutant against the whole suite, and
  now runs Python's per-test selection and evidence-based candidacy
  widening, so its per-file kill rates come from the selected tests
  whenever that selection run succeeds. `--whole-suite` restores the old
  behaviour. (Python is the only language with test selection, so the
  JavaScript-and-TypeScript change affects the pre-flight alone.)
- **Repo-search indexing treats `.cjs` files as JavaScript**, as the
  JavaScript plugin already did when auditing them. Nothing else about which
  files are indexed or audited changes.
- **`certify --adversarial` finds the test `certify --local` finds.** With no
  `--test`, it used to take the language's first naming convention without
  checking the file existed, so on a repository whose tests live elsewhere
  (pallets/itsdangerous: `tests/test_itsdangerous/test_signer.py`) it failed
  reading a sibling that was never there. It now resolves the test the same
  way `--local` does: every convention, then a search of the test
  directories, disclosed as `paired by search:`. When nothing is found, it
  says everywhere it looked.
- **Go 1.26.9, golang.org/x/net 0.60.0.** Standard-library advisories in
  `net/http` (GO-2026-6617, -6613, -6612, fixed in go1.26.9) and the matching
  `x/net` HTTP/2 advisory are reachable from corral's own call paths, so the
  module floor and the Dockerfiles move up. `go install` on an older 1.26
  fetches the newer toolchain automatically unless `GOTOOLCHAIN=local`.
- **Signed build records stop claiming zero.** A build signed by `corral certify`
  or the brain's `report_build` with no duration no longer signs
  `"duration_s": 0` in its execution step (the statement already omitted it),
  and no record signs `startedOn: 0` / `finishedOn: 0` — a claim the build ran
  at the Unix epoch. Unrecorded values are omitted. A step's `ts` stays 0,
  meaning "not recorded": changing it would break the hash of every record
  already signed. A NaN or infinite duration is now an error, not a crash.
- **`--transparency` never creates a signing key.** A `CORRALAI_CERTIFY_KEY_FILE`
  naming a file that does not exist is refused (exit 2, naming the path)
  instead of creating a new key and signing a permanent public log entry with
  it. `corral certify` and `review --attest` still create the configured key
  on a first run, as before.
- **A failed `--transparency` log entry is raised on a runner, with its real
  cause.** Every way the upload can fail now emits a `::warning` annotation,
  like a failed statement write or push, and a signing failure is reported as
  itself rather than as a missing envelope file. If a stale envelope cannot be
  removed, no statement is left at the `--attest` path for the Action to attest.
- **A blank ledger key is refused.** `--pub ' '` or a whitespace-only
  `CORRALAI_LEDGER_PUBKEY` used to read as "no key" (signatures NOT CHECKED),
  and a blank `--pub` fell through to the environment's key. Both are now
  malformed-key errors (exit 2). An empty `CORRALAI_LEDGER_PUBKEY=` is still
  unset.
- **An environment key resolves with no `HOME`.** With no `CORRAL_CREDS_DIR`,
  `XDG_CONFIG_HOME` or `HOME`, the credential store refused to open at all, so
  a key in the environment could not be read. Now only a lookup that reaches
  the file store fails, and it says to set `CORRAL_CREDS_DIR`.
- **`corral ui` pairs each ledger entry with its own signature check.** Checks
  were matched by position across two reads of the directory; they are now
  matched by hash, and an entry the check did not cover is shown as a problem.
  A retracted legacy entry keeps its "signer name is self-reported" caveat.
- **`corral-admin`, `corral-observe` and `corral-agent` stop printing `dev` for an installed build.** Only `corral` and `corral-wrangler` knew to fall back to the module version Go embeds, so `go install …@v1.0.0-rc.19` of the other three still reported `dev`. All five now resolve their version through one function in `internal/buildinfo`, and a test fails if a binary that prints a version does not.
- **The missing-model message sees keys saved with `corral secret`.** The
  "credentials visible here" line probed environment variables only, so a key
  stored in the keyring or the encrypted file read as "none" to the person who
  had just saved it. It now resolves through the same store a run uses, from one
  provider table in `internal/creds` (which also gained `GOOGLE_API_KEY` in the
  env scrubs). It prints env-var names and vendors, never a value.
- **`corral matrix -h` prints usage without a brain, and `-h` exits 0 everywhere in `corral`.**
  `matrix -h` read `CORRAL_BRAIN` first, so with no brain it printed the
  missing-brain error, and the generated CLI reference published that error as
  matrix's flags. Every other subcommand that answered `-h` with exit 2 (or 1,
  for `secret`, `control` and `sign-console-bundle`) now exits 0, and
  `scripts/gen-cli-docs.sh` refuses any `-h` that exits non-zero.
  `corral-wrangler register -h` still exits 2. `corral matrix list help` and
  `corral matrix list -- -h` no longer crash: one help predicate now decides it.
- **`corral secret set|get|rm|list -h` print usage, and dash-led secret names are
  refused.** `secret list -h` used to list your stored secret names, and
  `set -h` stored a secret called `-h`. Names never begin with `-`, so one that
  does is a mistyped flag and is refused.
- **A `/bin/sh -c` or `dash -c` test command gets the toolchain preflight.** The
  command is checked against the language's stock toolchain (`go`, `node`,
  `ruby`, …), not against whatever the wrapped script itself runs, so a host
  without that toolchain is now refused up front rather than failing inside the
  jail.
- **The public ledger page includes plain `.json` entries, in chain order.** The
  page renderer now reads the ledger directory through `auditpush.ReadLedgerDir`,
  the same reader the CLI verifies with.
- **A credential-store error no longer hides a key that is set.** The
  missing-model message kept only what it had found before the first unreadable
  name; it now probes every provider and says "none found" with the store error,
  not "no provider credential is set".
- **`--attest` no longer leaves a mismatched envelope, and `review --attest`
  creates its directory.** A keyless `--attest` run after a keyed one used to
  leave a DSSE envelope signed for the previous statement beside the new one;
  it is now removed. `review --attest` into a directory that did not exist yet
  failed; it now creates it, as `certify --repo --attest` already did.
- **Breaking: `corral verify --ledger`, `corral ledger verify` and `corral ui` no longer
  verify against the local certify key implicitly.** Pass `--pub` or set
  `CORRALAI_LEDGER_PUBKEY`; with neither, signed entries read as signed,
  unverified, and signatures are not checked. The CLI and the public ledger
  page now resolve the key identically, so the machine's owner and a stranger
  reach the same verdict on the same record. A malformed key is refused (exit
  2), not downgraded. The site renderer no longer falls back to the committed
  `LEDGER_PUBKEY` file on its own; the deploy workflow passes it explicitly.
- **One-time cache miss.** `reposcan.VerdictGeneration` moves from 16 (rc.19)
  to 17. Every verdict cached before this change is re-measured once.
- **A Python test file with an escaped triple quote no longer loses tests
  from the critic's list.** A `\"""` inside a triple-quoted string closed the
  string early in the scanner, so every test defined after it was left off the
  list while the review still read as complete. The scanner now honours the
  backslash. It also lists nothing, instead of the tests found so far, when it
  ends inside a string or an open bracket: the critic then answers in the
  unkeyed shape rather than being held to a list known to be short.
- **A bad API key no longer costs the critic a second large prompt.** Only a
  400, 413 or 422 is read as "this provider will not take this schema" and
  answered with a plain call. A 401, 403 or 408 fails the plain call the same
  way, so it is returned as it is.

## [v1.0.0-rc.19] — 2026-10-07

Fixes from a review of the whole project: the critic's test list, its answer
schema under a rate limit, and a help screen that described the wrong tool.
The documentation was corrected separately, and lives on the site.

- **One-time cache miss.** `reposcan.VerdictGeneration` moves from 15 (rc.18)
  to 16. Every verdict cached before this release is re-measured once.
- **The critic's test list no longer leaves real tests unjudged.** Since rc.17
  the critic must judge exactly the tests listed for it, so a test missing from
  the list could not be flagged at all, while the review still read as
  complete. A project review found three ways that happened, and all three are
  fixed:
  - **Python:** the scanner lost track of a class whose bases span several
    lines, and of methods after a docstring with a line at column 0. It also
    listed `def test_*` lines inside module strings as tests. It now tracks
    strings and open brackets.
  - **Duplicates:** a test defined twice, which pytest collects once, was
    listed twice and flagged twice.
  - **Go:** a test file that imports `testing` under another name listed
    nothing.

  Separately, the critic read its list from the first copy of the list's
  header in its task, which the audited source itself can contain. It now
  reads the last.
- **A rate limit no longer drops the critic's answer schema.** Any provider
  error on a constrained call used to switch the schema off for the rest of
  the review and re-send the prompt without it. Now only a request the
  provider rejected (a 4xx other than 404 or 429) gets a plain call, and only
  for that batch. A rate limit, server error or timeout is returned as it is.
- **`corral -h` describes the audit tool.** It used to open by describing the
  optional daemon. It now leads with a "Start here" block: `demo`, `doctor`,
  `certify --repo . --dry-run`, then a capped `certify --repo`.

## [v1.0.0-rc.18] — 2026-10-06

rc.17 plus one fix, for a regression rc.17 introduced on large test files.

- **One-time cache miss.** `reposcan.VerdictGeneration` moves from 14 (rc.17)
  to 15. Every verdict cached before this release is re-measured once.
- **A test file with more than 20 tests no longer sends the critic to the
  loop.** rc.17's test list put every test's name in one answer schema, and
  providers cap how large such a schema may be: Claude Haiku refused 40 names
  ("compiled grammar is too large") and Gemini refused 90. On a real file
  (flask's `tests/test_basic.py`, about 90 tests) the critic's schema was
  refused, its unconstrained answer missed names, and it fell back to the
  tool loop: 9 calls and about 295k input tokens. The critic now judges such
  a file in batches of at most 20 named tests, each with its own schema and
  retry; on the same file it judged all 90 tests in 5 calls, on Claude Haiku
  and on Gemini. A batch that still will not answer sends the whole file to
  the loop, as before.

## [v1.0.0-rc.17] — 2026-10-06

- **One-time cache miss.** `reposcan.VerdictGeneration` moves from 12 (rc.16)
  to 14 across the two changes below, because a cached verdict's critic count
  may have come from a critic that answered off-shape or skipped tests. Every
  verdict cached before this release is re-measured once.
- **The test-critic asks for its answer shape, not just in its prompt.** The
  typed critic now sends its schema through each provider's own
  constrained-output field: `format` on Ollama, `response_format` on
  OpenAI-compatible endpoints (Gemini, OpenAI, OpenRouter), `text.format` on
  the Responses API, and `output_config.format` on Anthropic. A model that
  honours it cannot answer outside the three verdicts. A provider that
  refuses a constrained request (an older server, a model without the
  feature) gets one plain call instead, so no seat loses its critic. The
  critic stays advisory; no status changes.
- **The test-critic must judge every test, by name (Go and Python).** The
  critic's task now lists the tests the file declares, read from source
  (Go with its own parser, Python with a scanner that emits pytest node ids),
  and the answer schema requires one verdict per listed name. Under a
  provider that honours the schema the critic cannot skip a test; an answer
  that skips one, or names one that is not in the file, is retried and then
  handed to the loop, and the recorded result names what was missing. A
  flagged test's selector and file now come from the list, not from the
  model. Other languages keep the unkeyed answer. Measured on vacuous tests
  planted in seven of corral's own files (`docs/design/critic-bench.md` §8):
  gemini-3.8-flash still caught 63 of 63 with no false flags, on about 38%
  less output; a local qwen3.6:35b-a3b now judges every test but caught 47
  to 49 of 63, against 57 to 61 when it could list only what it flagged, and
  raised more false flags.

## [v1.0.0-rc.16] — 2026-10-06

- **One-time cache miss.** `reposcan.VerdictGeneration` moves from 10 (rc.15)
  to 12: the verdict gained `CriticIncomplete`, and the critic that produces
  a verdict's critic count changed (both below). Every verdict cached before
  this release is re-measured once.
- **The test-critic judges every test in one typed call.** It used to work
  through a tool-calling loop, filing one finding per call and re-sending the
  code and tests on every step. It now returns a verdict for every test
  (`sound`, `vacuous` or `dead_check`, with a reason) in one JSON answer. An
  answer that does not parse is asked for once more; if the second does not
  parse either, the old loop runs, and the critic's recorded result says so.
  Measured with `scripts/criticbench` against answer keys checked by
  execution: on 21 vacuous tests planted in 7 of corral's own test files
  (gemini-3.8-flash, 3 runs each, 63 per mode) the new critic caught 63 and
  the loop 36, neither flagged a test that was not planted, and the new one
  used 3.7 times less input. On small hand-written fixtures it caught 45 of
  45 on gemini-3.8-flash and on a local qwen3.6:35b-a3b, to the loop's 27 and
  40. The critic stays advisory; no status changes.
- **The test-critic's findings are no longer silently capped, and a review
  cut short says so.** The critic's loop read one tool call per reply and
  stopped after six replies, so a suite with more vacuous tests than that
  reported at most six findings, under a canned summary that read as a
  complete review. Every tool call in a reply now counts. A review that still
  runs out of steps before concluding, or a run that times out before the
  critic's findings are read, is marked `critic_incomplete` on the verdict,
  in the `--repo` ledger row and the warehouse, beside the findings count it
  qualifies. The CLI prints the critic line as INCOMPLETE, never as "no
  vacuous tests flagged". The critic stays advisory; no status changes.
- **A repo scan records what goal derivation spent.** The goal-deriver was
  the one seat in `certify --repo` whose token usage corral read past and
  dropped, so a scan's cost left out one call per candidate file, including
  every file the deriver answered NONE for, which is never audited and so
  never appears anywhere else. Each call that reached the provider is now a
  `goal-deriver` row in the scan's model calls, against the file it was asked
  about: in the signed ledger entry, in the warehouse with `--push`, and on
  the end-of-scan `cost:` line. A goal-cache hit makes no call and adds no
  row; a call that failed reported nothing and is not recorded as zero.
- **corral's own ledger can be verified by anyone.** The public key that
  signs the entries on the `corral/ledger` branch is published as
  `LEDGER_PUBKEY` at the repository root (the same key is anchored in Sigstore
  Rekor), so `corral verify --ledger <dir> --pub $(cat LEDGER_PUBKEY)` checks
  every signature without trusting us for the key.

## [v1.0.0-rc.15] — 2026-10-04

Same code as rc.14 plus the release-gate fix below. **rc.14 is tagged and on
the Go proxy but has no GitHub Release**: its publish step reached a path in
the release gate that had never worked, and a re-run replays the workflow
from the tag, so the fix could not reach it. rc.14 installs and is sound;
rc.15 is the one with a Release page.

- **The release gate's "contained in the default branch" path works.** It
  read the branch head through a lookup that always failed and captured the
  API's error body as the commit, so a release whose own commit was red (the
  normal case, between the tag and the pin bump) could never publish.
- **A tag on a commit that was never merged is refused**, even when that
  commit's own CI is green. It used to publish, while the workflow's comment
  promised otherwise.

## [v1.0.0-rc.14] — 2026-10-04

Everything since rc.13: four more rounds of cold review on the merge gate and
the transparency log, each finding an entry on the public `corral/ledger`
branch; challenger seats drawn from a pool; a write mode for `corral ui`; and
an Agent Skill. **Read "Breaking" before upgrading** — three changes can turn
a configured gate or a habitual command into a refusal, and one makes every
cached verdict miss once.

### Breaking

- **Gate policies are one per variable: `CORRALAI_GATE_POLICY_<NAME>`.**
  `CORRALAI_GATE_POLICIES` (several policies in one variable, separated by
  `;`) is retired and **refused** — not parsed and not ignored, because a
  silently ignored gate is no gate. Three successive guards against a `;`
  inside `cmd=` were each defeated by a cold reviewer, each time letting a
  truncated, weaker command post a success; with one policy per variable the
  operating system supplies the separator and the ambiguity is gone. A
  command is now one string from the parser to the jail, so newlines and
  quoting survive. Policies are applied in variable-name order.
  `gate.Policy.CheckCmd` is now a `string` (it was `[]string`), which breaks
  Go code that builds `brain.Options.GatePolicies` directly.
- **Two policies that would answer the same pull request under the same
  status are refused** (both omitting `context=` on one repo, for example).
  The second used to be skipped on every head while the first one's status
  stood in for it. Set `context=` to tell them apart.
- **`corral ui --write` prints its URL and no longer opens a browser unless
  asked: `--open` opts in, and `--no-open` is removed** (an unknown flag
  now). Opening put the launch token on a process command line.
- **The gate's policy parser is stricter** — see "The merge gate", below:
  `net=` must be exactly `true`, `false`, `1` or `0`, and a lowercase field
  assignment at the start of a line in `cmd=` refuses the policy.
- **One-time cache miss**: `reposcan.VerdictGeneration` is now 10 (see
  "Challenger seats"), so every verdict cached before this release is
  re-measured once.

### The merge gate: five findings from a recorded review, fixed

Ledger entry `8be2189163b0`, findings R3–R7, all adjudicated confirmed.

- **`net=` is exactly `true`, `false`, `1` or `0`, or the policy is refused.**
  It used to map every value but `true`/`1` to no-network, silently, so
  `net=yes` produced a gate that failed every network-needing check. Every
  other spelling — `yes`, `on`, an empty value, and also `TRUE`, `True`, `t` —
  is now refused with a reason, as `timeout=` already was. Nothing gains
  network access it did not have: those spellings used to mean *no network*,
  and they are refused rather than reinterpreted. **A policy that used one is
  now off, with a log line naming it.**
- **`cmd=` is found with the same whitespace tolerance as every other field**,
  so `repo=o/r, cmd=true` is a policy again rather than "no cmd=".
- **A field written after `cmd=` is caught in more spellings**: after a comma
  in any case (`,Base=release`), and at the start of a line in lowercase
  (`base=release`). Before, only `,base=` was caught, and the rest were
  swallowed into the command, so the policy gated every base. An uppercase
  shell variable on its own line (`BASE=origin/main`) is still part of the
  command. **A multi-line command with a lowercase `timeout=`, `base=`,
  `net=`, `repo=` or `context=` assignment at the start of a line is now
  refused** — rename the variable.
- **The gate store's one-time key migration is transactional**, and opening a
  store repairs either state an interrupted migration from an older binary can
  leave — one used to disable the gate, the other to lose its dedupe history.
- **`/api/gate/run` answers per check.** Every status's link — the merge
  gate's and the control gate's — now names its check (`&context=`). For a
  merge-gate check the endpoint answers for that one. The control gate's own
  results have no read endpoint yet, so its link now returns 404 — where it
  used to open the merge gate's answer for the head, which could read passed
  while the control gate had failed. Without a context it reports `passed` only
  when every check that has **reported** for the head passed, with a
  `contexts` list of each check's result, pull request and record; it used to
  report whichever check finished last. A check still running has no row and
  is not listed. `record_id` is omitted when several checks answer together
  and for a check that signed nothing.

### Challenger seats can be drawn from a pool

Built and unit-tested; not yet exercised end to end against a real repository.

- **The scorecard's store now records each row's language and whether its
  challenger was drawn from a pool** (`lang` and `shadow_drawn` columns of the
  bug-catching observations; rows from before carry no language). `corral
  scorecard` itself keeps its columns and gains a `test-writer-shadow` line
  wherever a challenger writer sat, so that record is kept apart from the seat
  that gates.
- **`--shadow-pool` and `--shadow-writer-pool`** take a comma-separated pool
  of challenger models. On `certify --local` and `certify --repo` each run
  draws one by Thompson sampling over the scorecard's record; `doctor` takes
  the same flags and only validates them — it never draws. `--shadow-seed`
  replays a recorded draw. The draw touches only the two shadow seats and
  never gates a verdict. The drawn model, the pool and the seed are signed
  into the record (`Verdict.ShadowSelection`, which the `--local` signature
  covers; `shadowSelection` in each `--repo` statement entry), a selection is signed only for a seat
  the signed roster names (a challenger drawn and never dispatched is in
  neither), and a stderr line names each drawn seat. On the `--local`
  signed record, `producedBy` also reads `(non-gating, drawn from a pool of
  N)`. `--repo` draws once per scan from history pooled across languages,
  writes no scorecard rows, and on `--dry-run` validates the pools without
  drawing.
- `doctor` gains `--shadow-writer-model` and now checks credentials for it.
- **One-time cache miss.** `reposcan.VerdictGeneration` moves from 9 to 10
  because the verdict gained a field, so verdicts cached before this change
  are re-measured once.

### The merge gate and the transparency log: four more review rounds

All of these were found by a model reviewing code it did not write and
survived a model from another vendor trying to refute them; several are in
fixes made the day before. Ledger entries carry each one.

- **The gate could post a result for a check it did not run** — a `;` or a
  misplaced field truncating or widening the command, an empty command
  exiting 0, a timeout overflowing to the sandbox's 60-second default. Each
  is refused now, at the door that acts on a policy as well as the one that
  parses it.
- **Verdicts that never reached the forge are tracked.** A failed status post
  used to be either lost or "retried" by re-running and **re-signing** the
  check on every tick; a signed verdict whose post failed is now re-posted
  from the stored row and signs nothing new.
- **Two policies on one repo each keep their own row and status** (the dedupe
  key includes the context, and the store migration that widens it is
  transactional and repairs an interrupted one).
- **`certify verify` refuses a Rekor record whose Signed Entry Timestamp is
  missing.** Without the SET, the log index and integration time a record
  claimed were unauthenticated and could be edited, and verify printed them
  as witnessed. Also: a malformed inclusion proof no longer panics the
  verifier; the logged envelope is bound by its hash and by set-equality of
  its signatures; an empty inclusion proof no longer records
  `anchored=true`.

### Measurement

- **A workspace restore that fails, or cannot be trusted, is no longer a
  pass.** A test command that replaced an overlaid file with a directory, or
  an overlay through a dangling symlink, left mutant bytes behind on
  `pass=true`; both are refused or reported now.
- **Identical edits graded by different commands are scored separately.**
  Collapsing them let a mutant inherit its twin's kill, which can only raise
  a kill rate.
- **`corral review` records whether a seat named a model or only the tool
  that ran one** (`ReviewerModelResolved`, `VerifierModelResolved`), and
  says so on stdout, so a per-model analysis can filter rather than average
  over rows that name a CLI.

### For people and agents reading the record

- **`corral ui --write`**: a write mode behind a launch token (loopback
  only, Host- and Origin-checked) that rechecks a finding's reproduction on
  `HEAD` with `corral review recheck` and records a verdict through the CLI.
  Plain `corral ui` is unchanged.
- **A `corral` Agent Skill** (`skills/corral/SKILL.md`) for coding agents:
  where the record is, why a critic's unverified finding is not a fact, and
  how to check one without touching the user's work. It installs from a
  Claude Code plugin marketplace in this repository, which also wires the
  read-only findings server, `corral mcp`.
- **The ledger renders as a public page** on the site, with each review's
  executed scripts, their output and exit codes, and the four execution
  outcomes kept apart.

## [v1.0.0-rc.13] — 2026-09-09

Same code as rc.12 plus the release-gate fix below. **rc.12 is tagged but has
no GitHub Release**: the validate gate added that morning demanded green on
the tag's own commit, which this project's pin order makes impossible, and a
re-run replays the workflow file from the tag — so the fix could not reach
it. rc.12 resolves on the Go proxy and is sound; rc.13 is the one to install.

- **The release gate accepts green on the tag's commit OR on a default-branch
  commit that contains it.** A gate no correct procedure can pass is an
  outage, not a gate.
- `CONTRIBUTING` documents the window where `main` is red by construction,
  between the tag push and the pin bump.

## [v1.0.0-rc.12] — 2026-09-09

Seven rounds of cold review on rc.11 in one day, by three vendors' models
(Claude Code, Codex, and an antigravity seat), every finding an entry on the
public `corral/ledger` branch. **Upgrade from rc.11**: two of these let a
merge gate pass on an audit that measured nothing.

### The gate could say pass when nothing was measured

- **`--max-proven-missed` passed a file whose every mutant the compile gate
  rejected.** Nothing was graded, so `ProvenMissed` is 0 — bit-identical to
  "measured, and nothing survived". `noGradableMutant` already existed and
  its own comment called itself "ONE predicate for the two places that must
  agree"; the gate was a third place that did not use it, and the weak-file
  line a fourth, printing a literal `0.00` kill rate for a file it graded
  nothing on.
- **A changed source excluded as `ambiguous-test` was never counted as
  unauditable**, because the gate matched `no-paired-test` alone — so a pull
  request touching a file whose pairing corral REFUSES (grading it would
  produce a confident, signed, wrong verdict) went green on exactly the
  change the gate exists to inspect. Now a derived property,
  `reposcan.UnauditableChangedSource`, classified once beside the reasons.

### The record could be edited without the verifier saying so

- **`corral ledger checkpoint` pruned without verifying** — the one verb that
  destroys evidence never looked at it, so a tampered entry could be deleted
  and the genesis left verifying clean.
- **`append` linked to the head's stored hash without recomputing it**, so a
  new entry extended and SIGNED a tampered predecessor; then it checked only
  the head, so an edited middle entry still passed.
- **`push` and `LoadDir` verified nothing at all** — the two doors that carry
  the record out, to a warehouse and to every reader. All five doors now call
  one `RequireIntactChain`, including `prior.Load`, which feeds a later
  audit's priors.
- **`keyid` — the name of who signed — sat outside the hash and was never
  compared to the verifying key**, so rewriting it left `HashOK`, `SigOK` and
  `Problem` untouched while `verify --ledger` printed the attacker's chosen
  name as the signer. **corral-ledger-4** puts it inside the hashed bytes and
  the signer names itself before hashing. Older entries verify unchanged
  under their own rules and now carry a note that their signer name is
  self-reported.
- **The warehouse rows hash was not injective**: numbers went through float64
  and empty array ELEMENTS were pruned, so two different row sets could share
  a signed hash. Closed at rows-hash **version 4**; versions 2 and 3 keep the
  old form byte for byte so every existing statement still verifies.
- **Retracting a retraction did nothing**, making a mistaken retraction a
  one-way door the record does not otherwise have.
- **A signed verdict omitted the challenger measurement** the returned
  verdict carried: `tickAggregate` signed and assigned it 41 lines later, and
  `Verdict` is passed by value. Found by an outside reviewer.

### Credentials and isolation

- **`CORRAL_TOKEN` was not scrubbed** from the environment the workspace
  substrate hands the audited repository's own test command. The provider
  keys were scrubbed after an earlier review; corral's own bearer token was
  left behind.
- **`fence.Untrusted` neutralized the sentinel in `content` only**, while
  `label` and `provenance` — which a caller derives from ingested corpus
  data — were interpolated verbatim inside the fence.

### Measurement

- **A mutant could anchor twice and be applied once.** The uniqueness guard
  resumed past the whole match, so a self-overlapping SEARCH ("aa" in "aaa")
  read as unique.
- **Ranking claimed `churn-x-size` while using neither.** `git log` names
  paths from the work-tree root and candidates from the scan root, so
  auditing a subdirectory matched no churn entry at all. Second cause found
  for that same false label, so an empty churn map now reports `size-only`
  with a reason.
- **A test-critic could earn leaderboard credit for a claim execution never
  established.** Auto-confirming "this test can never fail" because some
  OTHER test killed the mutants is not evidence about this test. The path is
  refute-only now.

### Also

- A third built-in review seat, `antigravity`, and `--expect-head` for
  `ledger verify` — a chain verifies against itself, so end-truncation needs
  an anchor from outside.
- Four npm advisories cleared including a critical in astro, and grpc bumped
  past GHSA-2v4p-qf9q-27wj.
- Documentation that was false: `AGENTS.md` claimed no Makefile and no
  SIGINT/SIGTERM handler (both exist), the ROADMAP called shipped
  coverage-derived pairing "the honest direction", and seven claims on the
  site — including a page telling readers every audit draws on the brain's
  corpus, four lines under its own banner saying no audit reads it.

## [v1.0.0-rc.11] — 2026-09-08

- **The receipt's path is made, and proved writable, before anything is
  spent.** `--attest .corral/statement.json` on a checkout with no
  `.corral/` yet ran the whole herd and then failed to write the statement
  (and so never reached `--transparency`). Seen on camera while recording
  the certify video. The directory is created like the ledger's, and a
  probe write refuses an unwritable path before the run.

## [v1.0.0-rc.10] — 2026-09-07

Twenty rounds of the review loop on corral itself in one day — 57 claims,
44 confirmed and fixed, the rest refuted on the record. The scorer proves
every door it grades through; the statement carries what the record says;
retraction reaches every reader; the Action runs the review.

- **Seven doors of `cmd/corral` say what the record says.** Found by a Claude
  Code reviewer on the verbs (review `8377ae6320cc`, Codex verifying; all seven
  confirmed). A retraction now reaches every door a person looks through —
  `corral ui` marks a retracted entry of any kind and lists only standing
  reviews, `review show` announces a withdrawn review before printing it,
  `review plan` never counts one as coverage — through ONE reader
  (`readLedgerRecord`) that `brief` uses too. `seal --repo --json` names
  the scan's own time `audited` (null when none was recorded, never the push
  time under that name), carries `pushed` beside it, and the caveat and
  its three honesty flags — from the same functions the text table uses.
  `review --attest` says "signed into" only for an envelope this run wrote,
  removes a stale one first, and reports the signer's error by name. `scans
  show -h` reaches usage (flags first), which put its four flags on the
  executed-surface manifest for the first time. The generated CLI reference
  no longer documents `scans push` — a verb the dispatcher lost — with its
  error as the body: the generator derives every verb and refuses a section
  whose body is an error, and a docs gate checks the shipped reference.
- **The Action runs the review.** `reviewer-model` (and `verifier-model`)
  run `corral review` on the pull request after the audit: the changed
  top-level directories (or `review-scope`), at most `review-max-scopes`,
  one signed entry each in the same `ledger` directory, each report mirrored
  into the step summary. `review-fail-on: reproduced` (default) fails the
  step with the new `corral review --fail-on reproduced` exit 3 when a
  REPRODUCED finding stands — after the entry is written; `never` only
  records. The agentic seats are refused on a runner by name; CI review is
  API seats through the `*-key` inputs.
- **Held by execution means an exit 0 on the record; a review's shape is
  its findings.** A REPRODUCED finding with no exit code recorded was
  credited to the reviewer as held (an entry written by hand or by an older
  writer); an object carrying only an `opinion` key passed the review-shape
  check, so a stray literal still replaced the payload. Both found by a
  Codex reviewer re-attacking the morning's fix (review `a906b2676dca`,
  Gemini verifying). Now: no exit code, no outcome; the shape is
  `findings` (or `sound`), the verifier's is `refutations`. The harness
  marker is a column of the findings grain (`unrun`, `refutation_unrun`),
  not a prefix of `demoted`, and `models rank` reads every input the
  outcome rule needs — exit codes, markers, the refutation's tier — from
  the grain, so a warehouse grades the same as the directory.
- **No phantom scan row; the schema migration reaches any handle.** A
  bundle with no scan header grew a `corral_scans` row because the writer
  stamped `pushed_by` on the empty row; the migration probe asked for a
  catalog named `warehouse`, so `EnsureSchema` on a plain DuckDB handle
  found no columns and every ALTER failed. Found by a Gemini reviewer
  (review `e00b52bab444`, Codex verifying). The probe names the current
  catalog; a table with no columns is no table, and nothing to migrate.
- **A tracked top-level dependency link no longer collapses the pool.** A
  repository that tracks `.venv` as a symlink has it in the git universe
  with no `/`; `copyTree`'s skip guard required one, tried to create the
  link it had just made, and the whole workspace pool fell to one tree.
  Found by a Gemini reviewer (review `4d83ed44bab5`, Claude Code verifying).
- **One shape rule at both doors of the ledger.** An adjudication with no
  finding id, an empty verdict and nobody deciding was placed, signed and
  *verified* when it entered through `corral ledger append` instead of
  `review adjudicate` — the verbs validated, the placer did not, and the
  verifier trusted the placer. Found by a Codex reviewer re-attacking the
  morning's fix batch (review `559719120ef0`, Claude Code verifying).
  `EntryShapeProblem` is now the one rule for every kind — retraction,
  checkpoint, review, adjudication — used by the placer (refuses) and by
  `ledger verify` (names the entry). The reviewer's reproduction is the
  regression test, inverted.
- **The container jail honours `PerEntry` binds.** The bwrap backend
  mounted a per-entry bind as one read-only mount per top-level entry so the
  parent stayed writable; the container backend mounted the whole tree
  read-only, and toolchains that write a cache into `node_modules` hit
  EROFS on containers only. Found by a Gemini reviewer on the jail's first
  review (`f29544721ecd`, Codex verifying).
- **One party is named once.** A `Co-authored-by` trailer that repeats the
  author (a squash merge does this) folded into the author, and repeated
  trailers fold — seen on the first entry to carry the party ("change by P,
  with P, Claude Code"). The committer seat counts one observation per
  party per audit, even for rows written before the fold.
- **The review loop keeps score honestly.** Six defects in `internal/review`
  found by the loop reviewing itself (a Claude Code reviewer, Codex
  verifying; review `61dc210a39fd`), all confirmed on adjudication. A
  reproduction the HARNESS could not run — the worktree gone, `sh`
  missing, a timeout — was recorded like a script that ran and disagreed,
  and the reviewer was charged for it "by execution"; it is now `unrun` on
  the record, has no outcome, and grades nobody. A verifier's refutation
  that reproduced against a CODE-READ claim was run, recorded, and then
  never consulted; a refutation that reproduced is now an outcome for a
  finding of any tier. `Parse` took the first parseable object in the
  reply as the review, so a JSON literal in the prose dropped the findings
  behind it; it now wants a review-shaped object or errors. A scope with
  `..` (or a symlink) read outside the checkout and shipped the bytes to
  the provider; `LoadScope` refuses by name. The planner counted every
  finding of a covering review toward every scope it covers; a finding
  now counts where its file is. A verifier's ids are read as the review
  names them (`r1`, `1` → `R1`), the first verdict on an id stands, and an
  unknown id or a second verdict is said on the record (`verifier_note`),
  never dropped. `corral review` prints "NOT RUN (harness)" for the first
  case, not a demotion.
- **The prior's cut line names the tail it dropped.** This morning's fix
  said where the undisclosed edits were — but sliced the caller's
  UNSORTED list after Render began sorting a copy, so it named whichever
  edits sat past the cut in the caller's order. Found by a Gemini reviewer
  the same afternoon (review `dcd0874fecb8`), Claude Code verifying: a fix
  that introduced a defect, caught by the next round. It slices the
  ordered list.
- **The scorer proves every door it grades through.** Four defects in
  `internal/adequacy/score.go` found by a Claude Code reviewer with Gemini
  verifying (review `b3307bbbb5e6`), all confirmed on adjudication, three
  reproduced. The canary — the fail-closed check that the suite actually
  reaches the file — ran only with the shared test command, so under
  per-mutant narrowed commands (the selection default) a narrowing that
  never executed the file reported every mutant as a **survivor** under
  `CanaryKilled=true`: a coverage gap that did not exist. The canary is now
  proven once per distinct grading command, and a command that passes on
  source that cannot compile leaves its mutants UNMEASURED, with the
  reason on record. The per-command timeout was keyed by the raw argv and
  looked up with the fail-fast argv, so with both options set — which the
  gate always sets — it silently never applied; one key at both doors. A
  timed-out mutant's health re-probe ran the *shared* suite under the
  mutant's narrowed budget, so a slow suite aborted a whole file's report
  as "too loaded" for a real non-terminating mutant on a healthy box; the
  re-probe runs the command that graded the mutant. And an unmeasured
  mutant's grading record (which command, which rule) was computed and
  dropped; it is kept. The reviewer's three reproductions are regression
  tests, inverted (`reviewed_scorer_doors_test.go`).
- **The signed statement carries what the record says. Review predicate
  `https://corralai.dev/review/v2`.** Six defects in `internal/certify`,
  one shape, found by a Claude Code reviewer on the signing code's first
  full round (review `167dd45b25cc`, Gemini verifying), all six confirmed.
  A `certify --local` record measures no wall clock and its statement
  signed `durationS: 0` — a claim, over a signature, that the audit took
  no time; the duration is now optional and omitted when unmeasured, like
  an unmeasured kill rate. The reproductions hash did not cover the
  harness-failure marker (`unrun`) added the same morning, so the marker
  could be added or cleared under a valid statement; v2 hashes it, and
  hashes the reproductions as canonical JSON (sorted keys) rather than
  this binary's struct order — the statement map now holds no Go struct,
  which `CanonicalStatement`'s own contract required. The predicate also
  carries the review's own coverage note (a blanket approval is attested
  AS one), the seats' tools and versions, the language, the audited party,
  the bytes shown and the verifier's note — everything the entry records
  about HOW the review was made, so an agentic seat that read the whole
  checkout is distinguishable from an API seat under a cap. v1 statements
  still verify: `corral verify --attest` recomputes the reproductions under
  the rule the statement's predicate version was written with, and the v1
  rule is pinned by a test against the old bytes. A per-file audit entry
  whose every mutant was rejected by the compile gate signs its absent kill
  rate with `noGradableMutant`, the flag that says which kind of unmeasured
  it was — the one predicate the report's marker and the statement share.
- **Pairing, the cache key, the landing hint and churn, at their doors.**
  Four defects in `internal/reposcan` from its first review (`28c4ae555cbc`,
  Claude Code reviewing, Codex verifying; a fifth claim was refuted). An
  operator-mapped `--tests` pairing was dropped from the collision grouping
  before it formed, so a convention pairing on the same test file was left
  alone and one test graded two sources — an explicit pairing is now a
  claimant that is never demoted, and the convention pairing that collides
  with it is. `CanonicalKV` — the form the model set and the audit config
  are hashed into a verdict's cache key as — was not injective: a model name
  carrying `,` or `=` rendered the same bytes as a different role map, and
  `CacheKey` served one herd's verdict for another. It escapes those bytes
  now; every key and record that never carried a delimiter is byte-identical
  to before, so nothing cached changes form — only the ambiguous strings,
  which had to. The most-covering test *file* is the file whose tests
  together executed the most lines, not the file of the single biggest test.
  Churn reads `git log … -z`, so a path git would C-quote (non-ASCII, a
  space) matches its own history instead of ranking as churn 1 under a
  signal that still said `churn-x-size`. The reviewer's two reproductions are
  regression tests, inverted (`reviewed_pairing_keys_test.go`).
- **A merged test file renames identifiers, never the inside of a string.**
  Two defects in `internal/lang`'s test concatenator from its first review
  (`9e3f89b00949`, Codex reviewing, Claude Code verifying). A collision
  repair was an unscoped word-boundary replace over the whole body, so a
  proven test asserting `equal(helper(), "helper")` came out asserting
  against `"helper_s0m1"` — a proven test with its meaning changed. Each
  language's spec now names its string and comment syntax and the rename
  skips those spans. And `idSuffix` dropped every non-alphanumeric byte, so
  mutant ids `a/b` and `a-b` both became `ab` and the merged file declared
  the repaired name twice; the suffix is injective now — `s0/m1` renders
  `s0_m1`, any other shape renders as an underscore plus its bytes in hex,
  which no clean id can. A suffix a reader has seen before therefore changes:
  `test_x_s0m1` is `test_x_s0_m1`. The reviewer's two reproductions are
  regression tests, inverted (`reviewed_concat_test.go`).

## [v1.0.0-rc.9] — 2026-09-07

The record names both parties: who wrote the change beside who judged it,
and a committer seat that grades each — a person and an agent alike — by
the changes that held. And `corral brief`, the auditor's report: what the
record says is open on these files, for whoever writes next.

- **`corral brief` — the auditor's report.** The record, handed back to
  whoever writes next: `corral brief --scope <path>` (repeatable) or
  `--changed <base ref>` renders, per file, the newest scan's verdict, each
  fault the suite missed — with its hunk when the entry carries one, and
  the authored test that closes a proven gap — and each review claim that
  stands, with the verifier's verdict and any adjudication; claims that did
  not hold are counted, not listed. Retracted entries are left out and the
  header says how many. `--json` is the same report as one document for an
  agent to read; `--max-items` bounds it and names the cut. It reads the
  ledger and writes nothing, and it renders nothing the entries do not
  hold. The same move `--prior` makes for the mutant generator, made for
  the author.
- **The record names the audited party.** *Nemo iudex in causa sua* names
  two parties, and until now the record named only the judge. A scan entry
  and a review entry now carry the commit's author, committer and
  `Co-authored-by` trailers — by name, never an address; the trailer is
  where an agent is, in code an agent helped write (`Claude Code`, `Codex`)
  — and the warehouse has them as `author`, `committer`, `co_authors` (one
  name per line) on `corral_scans` and `corral_reviews`. A checkout that
  cannot say records nothing. `corral review` prints the party beside the
  seats. `corral models rank --seat committer` grades each party — a
  person and an agent the same way — by the changes that held under audit
  (a scan that passed its gate; a review none of whose checked claims
  held), under the same evidence floor as every seat; a row written before
  the party was recorded is evidence about nobody. The row says what it
  measures and nothing about what to do with it; its first use is the
  party's own view of what the audit gave back. Additive: older entries
  and warehouses lack the fields.

## [v1.0.0-rc.8] — 2026-09-07

The record hashes what it holds: a three-seat round on `internal/auditpush`
found that the ledger's sparse hash let a recorded zero be edited away
under a valid signature — format `corral-ledger-3` fixes it, with five
more. Any agent you assign can sit in a seat; the authored test keeps its
suffix; the prior merges by edit.

- **The ledger entry's hash is over its bytes; a retraction reaches every
  kind; the identity derives. Format `corral-ledger-3`.** Six defects in
  `internal/auditpush` — the record itself — found by a Claude Code reviewer
  on the first three-seat round (Codex verifying; review `ed079ca08965`), all
  six confirmed on adjudication. The entry hash was over the SPARSE canonical
  form, which prunes `false` and `0`, so an entry recording *passed: false,
  kill rate 0* and one recording *never measured* hashed and signed
  identically — an entry could be edited from one claim to the other and
  still verify, which falsified the one sentence the ledger exists for. From
  format 3 the hash is over the entry's full canonical bytes as written (a
  reader re-hashes the file, not this binary's struct), and `verify` names
  an edit. A scan entry's `scan_uid` now derives from its row and its own
  `pushed` time, so `RecomputeScanUID` over the entry — or the view's row —
  reproduces it (it never did: the uid was minted from a clock the entry did
  not carry); `verify` checks that too. A retraction now reaches reviews and
  adjudications as it reached scans — a retracted review's rows no longer
  load into the view or push to a warehouse. `CanonicalizeForWarehouse`
  normalises the two timestamps added with the ledger (`finished_at`,
  `computed_at`), which `verify --db` had been reporting as a false tamper
  on every run that carried them. A chain check names the entry's own file
  (two sort orders were being re-paired). A review push is one transaction.
  Format-2 entries still read and verify under their own rules, and the
  check says which rules those were. Review entries are named by their own
  hash, so two reviews of one commit inside a second do not collide.
- **The README opens with what corral is:** an auditing engine, with two
  extensions — `certify` by execution, `review` by adversary.
- **The authored test keeps its suffix.** `authoredTestPath` inserted the
  `_corral` marker by an unanchored first-occurrence replace of the code
  file's stem, so a stem that is a substring of the test suffix or the
  extension mangled the name: `st.go` beside `login_test.go` authored
  `login_test_corral.go`, `go.go` beside `foo_test.go` authored
  `foo_test.go_corral` — files no runner collects, the trap that reports
  `proven_missed 0` forever. The stem is now matched as a whole token in
  the name part only. Found by a gemini reviewer on `internal/advpool`,
  let stand by a Claude Code verifier, confirmed (review a79b583bacea#R1);
  the reviewer's reproduction is the regression test.
- **An agentic seat may read with a shell.** The reviewer's brief told an
  agent it "cannot run tests or commands, and must not try"; an agent whose
  only file interface is a shell (Codex) took that literally and, twice,
  returned a null review — recorded correctly as coverage unknown, but a
  round spent. Both briefs now carry one paragraph: read by whatever your
  tool provides, a file reader or a shell used only to read; do not run
  the tests, build, or execute the code under review; the script you hand
  back is what corral runs. Found by running the three-seat round.
- **The ledger's mutant rows carry their hunks, and the prior merges by
  edit in any order.** Every ledger row was bare (no search/replace), so a
  later run's prior could not tell two runs' different edits at one place
  apart and folded whichever arrived second into the first — order-dependent
  (a Cursor read of #286, confirmed). The recorder that fed `--record-mutants`
  is now always on and stamps each row's `code` with its hunk; `code` was
  already in the custody set, so a `--push` without `--push-source` still
  withholds it. The prior reads the hunk back, keys an edit by its hunk
  whenever a row has one, folds a bare row into the one hunked edit at its
  place (and keeps it separate beside several), and orders edits totally,
  so Render and Digest never depend on the order the sources were read in.
- **A prior recorded against no bytes is refused as such on the report.**
  The `certify --repo` path now pins the sentence — "recorded with no
  version of this file to match against" — beside the different-version
  one, in the CLI test that drives both.
- **An agentic seat is any agent you assign, not a vendor list.** A seat
  name is a command-line definition: `CORRALAI_AGENT_<NAME>="<command
  line>"`, run in the disposable worktree with the brief on stdin and the
  reply on stdout (or in `{out}`); `{dir}` is the worktree, `{model}` /
  `{model:FLAG}` carry the pin from `<name>:<model>`. A pin the definition
  cannot carry, a definition that demands a pin it was not given, and a
  definition that does not split are each refused by name — corral never
  guesses what an agent runs. `claude-code` and `codex` are defined in the
  same form and run the same argv as before. An operator-defined agent's
  record carries its definition beside its version, since that is what sat
  in the seat. Corral does not confine what the command does; the
  definition is the operator's.

## [v1.0.0-rc.7] — 2026-09-07

The seats can be coding agents, and the first agentic round paid: Claude
Code reviewing and Codex verifying `internal/prior` found six defects, all
confirmed, all fixed here; a round on `internal/brain` found a security gap.

- **The prior no longer loses, disguises or misreports what was tried.** Six
  defects in `internal/prior`, all found by the first agentic review round
  (Claude Code reviewing, Codex verifying, `corral review --scope
  internal/prior`), all six confirmed on adjudication. Mutant ids are
  positional per run, so two runs' different edits at one place shared a
  merge key and the later one was DROPPED — and one run's hunk was grafted
  onto another run's line; the key now identifies the edit. `Digest` did not
  hash the hunk it renders, so two priors handing the generator different
  text shared a cache key. Edits recorded with NO parent hash were reported
  as "a different version" (now `ErrNoVersion`, said as such). Invalid and
  timed-out mutants were silently excluded, so the next generator re-rolled
  them. The bounded render said "… and N more" without saying where — the
  cut is always the file's tail, and it now names the stretch. A hunk was
  cut mid-codepoint. The reviewer's two held reproduction scripts are now
  regression tests, inverted (`reviewed_merge_key_test.go`,
  `reviewed_digest_test.go`).
- **Agentic seats: Claude Code and Codex as the reviewer or the verifier.**
  `--reviewer-model claude-code` / `codex` (or pinned, `claude-code:<model>`,
  `codex:<model>`) starts the coding CLI in a disposable worktree at the
  commit with read-only tools, the brief on stdin and the scope's file
  list — it reads the tree itself, beyond any byte cap — and its final
  message is the reply. The contract does not move: it hands back scripts,
  corral runs them in another copy, and nothing the agent did itself is
  on the record. The tool and its version are recorded beside the model;
  the decorrelation rule sees through the tool to the model. This is what
  the five cold reviews of corral were by hand. First run, on
  `internal/prior` (Claude Code reviewing, Codex verifying): six findings,
  two with scripts that held, all six let stand with line references,
  all six confirmed — on a package flash had passed with a false claim.
- **SECURITY — the brain's ad-hoc SQL door is a human door.** `mission_analytics`
  with `sql` gated on `isAdmin`, which a delegation token minted for a
  subagent under a superuser passes; every other admin door gates on
  `isHumanAdmin`, which it does not. Such a token could read the whole
  telemetry store. Found by `corral review --scope internal/brain`
  (claude-sonnet-5 reviewing, 2026-09-07): its reproduction script held and
  is now the regression test, inverted. A rule enforced at one door and
  not the other — the fifth review's shape, caught by the loop it produced.
- **A verifier that returns no verdicts is said, not silent.** A verifier
  whose reply parsed but carried no verdict on any finding (flash, on a
  450 KB scope) was recorded as if it had nothing to say; now its reply is
  kept on the record, marked, every finding is graded unverified, and
  stderr says so.

- **`corral ledger push <dir> <dsn>`.** The directory's record — every
  scan, review and adjudication entry — appended to a warehouse or
  MotherDuck, skipping what the target already holds by entry hash
  (`corral_scans.entry_hash`, new and additive; `review_uid`;
  `corral_adjudications.entry_hash`), retracted scans left out and said,
  retractions and checkpoints counted as chain facts. Source travels only
  with `--push-source`; `--dry-run` plans and creates nothing, not even
  the file. A run's own `--push` now stamps its entry's hash on the scan
  row, so a later push of the same directory skips it. This is the
  backfill verb `corral scans push` was for the retired record.
- **`corral review plan` — the round planner.** Every scope of the
  repository (directories two deep holding source), when the ledger last
  saw it reviewed and at what commit, its findings by outcome (held, fell,
  awaiting a verdict), how many of its files changed since that commit —
  and a proposal for the next round: never reviewed first (largest first),
  then changed since review (a fix batch nobody has re-attacked), then the
  stalest. No model runs, nothing is written, and it is a proposal: a
  person names the scope. On corral itself it said what was true — every
  scope reviewed that evening had since been changed by the fixes those
  reviews prompted.

## [v1.0.0-rc.6] — 2026-09-07

The review loop closed: the reviewer and the verifier graded, and the
three warehouse grains that carry the argument to MotherDuck.

- **The reviewer and the verifier are graded.** `corral models rank --db
  <ledger dir>` now carries two more seats. A reviewer's row is *claims
  that held, of those checked*; a verifier's is *verdicts that agreed with
  the outcome*. The outcome of a finding is one rule (`internal/review`,
  `OutcomeOf`): a person's adjudication when there is one; else execution
  — a REPRODUCED claim's recorded tier after its script and any reproduced
  refutation; a CODE-READ or HYPOTHESIS claim nobody adjudicated has no
  outcome and grades nobody. A verifier is right when REFUTED met a claim
  that did not hold or STANDS met one that did. The language dimension is
  the scope's. The evidence floor applies as to every seat: a row below
  `--min-runs` is printed and never preferred. Over one evening's reviews
  of corral itself: reviewer flash 2/3, sonnet 1/3; verifier flash 3/3,
  haiku 1/1 — all insufficient at the default floor, as they should be.
- **A review with nothing in it says so.** No findings and fewer than
  three items checked-and-found-sound is recorded and printed as
  `coverage unknown … a blanket approval, not a review`.

- **The review loop's warehouse grains.** Three tables, additive to the
  five `certify` pushes: `corral_reviews` (one per review, keyed by
  `review_uid` = the entry's hash), `corral_findings` (one per finding —
  declared and recorded tier, script and output as hashes always and as
  bytes with `--push-source`, exit, demotion, the verifier's refutation on
  the same terms) and `corral_adjudications` (one per verdict, joined on
  `(review_uid, finding_id)`). The view over a ledger directory loads
  them; `corral review --push <dsn>` and `review adjudicate --push <dsn>`
  append them to a warehouse or MotherDuck; `models rank` reads the
  reviewer and verifier seats from the grains — so `--db md:` grades the
  seats the same way the directory does, across every repository that
  pushes. `corral_reviews.lang` is the scope's language.

## [v1.0.0-rc.5] — 2026-09-07

The verifier seat, the reproductions signed, and the record readable in
a browser — chain, reviews, the two seats' argument, and the person's
verdict.

- **The verifier seat.** `corral review --verifier-model <m>`: a third
  model, never the reviewer's (refused before anything is spent), is
  handed the review as recorded — demotions, scripts and their output
  included — and told to refute every finding. Its refutations carry the
  same tiers and the same demote-only rule: a REPRODUCED refutation whose
  script does not hold becomes CODE-READ on the record; one that holds
  demotes the finding it refutes, with the record naming the model and the
  argument; a CODE-READ refutation is carried as opinion; STANDS is carried
  with what was tried. The brief writes down the rule the fifth review
  taught: a search that finds nothing is never a refutation. A person's
  adjudication still outranks all of it.
- **`corral review --attest <path>`: the reproductions, signed.** An in-toto
  statement (predicate `https://corralai.dev/review/v1`) carrying, per
  finding, the declared and recorded tier, the sha256 of its script and of
  what it printed, its exit, and the verifier's refutation on the same
  terms — plus `reproductionsSha256` over all of it. The opinion is bound
  by its hash and never carried: the signature vouches for what was
  executed, not for a judgment. The statement is written first and the
  ledger entry then names it; `corral verify --attest <path> --db <ledger
  dir>` finds the entry by that name and recomputes the reproductions'
  hash, and an entry edited after signing is named as such.
- **`corral review` could not read a reply with a brace in its prose.**
  `extractJSON` took the first `{` in the text as the payload. Found by
  the reviewer seat on `internal/review` itself; the verifier seat, told
  to refute it, could not and said so; confirmed and fixed.

- **A Claude 5 seat that thought through its whole budget returned nothing,
  silently.** The Anthropic backend sent `max_tokens: 4096`, which bounds
  thinking as well as text; a sonnet reviewer spent all of it in one empty
  thinking block, the API said `stop_reason: max_tokens`, and corral read
  an empty message as the model saying nothing. The budget is 32,000, and
  a reply with no text that ran out of it is an error naming the model,
  the budget and the tokens spent. Found by asking why a review had zero
  findings.
- **`corral ui` shows the whole record, not just the seal.** Over a ledger
  directory the page now carries the chain — every entry newest first,
  its kind, what it is about, its signature checked against the local
  certify key, a retracted scan marked, a problem named — and every
  review: the opinion, the verifier's opinion, each finding with its
  declared and recorded tier, the reviewer's and the verifier's scripts
  with their output (collapsed), the demotion reasons, the verifier's
  STANDS/REFUTED argument, and the person's confirmed/refuted verdict.
  Read fresh on every reload. Over a warehouse file the page says the
  chain and the reviews are not there rather than rendering an empty one.

## [v1.0.0-rc.4] — 2026-09-06

`corral review`: a cold model's opinion, linked to reproductions the run
executed — the review loop's first slice, run on corral itself the day it
was written.

- **`corral review` — the review loop's first slice.** A cold reviewer
  seat (`--reviewer-model`, no default) is handed a scope of the repository
  at HEAD and told to assume the code is wrong. Every finding carries a
  tier it declared — REPRODUCED with a `sh` script that exits 0 iff the
  defect is demonstrated, CODE-READ, HYPOTHESIS — and the run executes
  every REPRODUCED script against a detached worktree at the commit; a
  script that does not hold demotes its finding to CODE-READ on the record,
  saying why. The reviewer must list what it checked and found sound. The
  review is one ledger entry (`kind: review`) beside the audits; the
  opinion is printed and carried, and only the reproductions are what the
  entry's signature vouches for. `corral review adjudicate <dir> <hash>#Rn
  --confirm|--refute --reason` is a person's verdict as its own entry (the
  newest per finding stands); `corral review show` prints a review with its
  adjudications; `verify --ledger` names both kinds. Not a gate: exit 0
  either way. The verifier seat, the statement, the scorecard rows and the
  warehouse grains follow (docs/design/adversarial-review.md).
- **`corral ledger append` refused nothing for a relative directory.** The
  "never re-linked in place" check compared an absolute source against a
  relative target and skipped itself on the error. Found by `corral review`
  on the file, the day the verb was written.

## [v1.0.0-rc.3] — 2026-09-06

`corral ledger` runs. rc.1 and rc.2 documented and tested it and never
dispatched it; the gate that let that through enumerated instead of
derived.

- **`corral ledger …` is dispatched.** In rc.1 and rc.2 the ledger verbs
  were documented and tested through their own function, and the shipped
  binary never reached them: `subcommand()` was a hand-maintained
  allowlist that `ledger` was never added to, so `corral ledger append`
  fell through to starting the coordination server (rc.1) or to the
  no-subcommand pointer (rc.2). The allowlist is gone — main's own switch
  decides, and an unknown verb is refused by name — and the gate now
  derives every documented verb from the usage text and every dispatched
  one from main.go's source and holds the two sets equal. Found by running
  the installed rc.2, not by any test; the sixth time an enumeration
  stood where a property should have.

## [v1.0.0-rc.2] — 2026-09-06

The record can be taken back without being rewritten, and the recipe runs
on any forge.

- **A ledger entry has a kind, and two new kinds: retract and checkpoint.**
  `corral ledger retract <dir> <hash> --reason "…"` appends an entry that
  retracts an earlier one: the retracted scan stays in the chain (deleting
  it would break the next link, which is the chain doing its job) and stops
  being the record — the DuckDB view, `--prior`, the verdict cache and
  `corral scans` all skip it, `scans list` marks it `RETRACTED: <reason>`,
  and `verify --ledger` names the retraction. `corral ledger checkpoint
  <dir>` prunes: one genesis entry naming the replaced head, entry count
  and date stands in for everything before it, and the verifier reports
  "chain begins at a checkpoint; N earlier entries not present" rather
  than a chain that was always that short. A checkpoint anywhere but first,
  or a retraction of an entry the chain never held, is a problem by name.
  Scan entries carry no kind field, so every existing ledger hashes exactly
  as it did.
- **`corral` with no subcommand is a pointer, not a server.** The
  coordination daemon is `corral-wrangler serve`; a bare `corral` exits 2
  and says so. corralai's own unit was moved first.
- **A harness file outside any test root is test support.** A repo-root
  `conftest.py`, a `src/jest.setup.js`, a `spec_helper.rb` beside the
  code: every file a language plugin names as something its runner reads
  before any test is now excluded as `test-support`, not reported as a
  source file with no paired test — and can no longer be promoted to an
  audit subject by coverage evidence.
- **corral on an internal forge.** `docs/corral/internal-forge.md` (and the
  site page beside the Action's): the same audit and the same ledger
  branch on GitLab, Gitea, Bitbucket or Gerrit, with what stays inside the
  perimeter and what does not stated exactly, and where the chain's trust
  sits without keyless attestation.

## [v1.0.0-rc.1] — 2026-09-06

The release candidate. The record is a signed, hash-linked ledger in the
audited repository; the exam is sized to the file, fitted to the clock, and
disclosed with its confidence; a rate too loose to be a grade no longer
certifies; and five rounds of strangers tried to break it first (#224–#236).

- **BREAKING — a verdict cannot be CERTIFIED on an exam too small to
  certify.** Beside every kill rate corral now prints its 95% interval
  (Wilson, over the mutants graded). A rate that clears the threshold on an
  interval wider than 0.35 is routed to `needs-review`, marked
  `[INDICATIVE — …]` with the band, and signed as such: five of five killed
  is 0.57–1.00, and no reading of that is "adequate". Previously CERTIFIED
  verdicts on small exams do not certify under this rule; the rate itself is
  unchanged and still printed.
- **The mutant budget.** A file is planted with about one fault per decision
  point (floor 5, ceiling 40 — the old default exam) instead of five per
  generator seat regardless of what the seat held; under `--substrate
  workspace` the budget is fitted to `--timeout` from the probe's *measured*
  cost of one round of mutants. `--n-mutants` keeps its per-seat meaning and
  is never fitted; the header warns when it cannot fit. Every verdict, ledger
  row and signed statement names the budget and its rule.
- **The exam's reach.** Each verdict says how many of the file's symbols and
  decision points a fault actually landed on; the extractors keep every
  decision point's line span, and mutant spans are recorded per row (they
  were not, before). Deliberately two terms beside the interval, never one
  blended index.
- **The authored pass runs the authored test alone** — baseline, canary and
  positive control too, not only the survivor run. On psf/requests a hub
  file's proof phase went from 26 minutes and a timeout to 35 seconds.
- **The per-mutant cap follows the command actually run**, at 3× its own
  compliant duration instead of 8× the file's, so a hang costs seconds on a
  two-test command instead of the five-minute ceiling.
- **The writer pair is recorded whether or not its coefficient is** — what
  each writer proved of the same survivors, and the union and overlap of
  their misses, on the report line, both ledgers and the statement.
- **The ledger is the record, written by default.** A `--repo` scan writes
  one signed, hash-linked, gzipped JSON entry into `.corral/ledger/` under
  the repository (`--ledger <dir>`, `--no-ledger`), and reads the entries
  already there as its prior. `corral verify --ledger <dir>` walks the
  chain; `corral ledger append` re-links an entry to a moved head (the
  Action's retry loop and a laptop behind its branch). `--push <dir>/`
  writes the same entries anywhere; `seal`/`models rank`/`verify --db`
  accept a directory. DuckDB is the view, never the store.
- **BREAKING — the local DuckDB scan ledger is gone; the ledger
  directory is the only record.** `certify --repo` writes no
  `scans`/`scan_files`/`scan_mutants`/… tables anywhere, and nothing reads
  them: the entry it writes by default carries every grain, plus the
  scan-level facts the DuckDB row held (`top`, `all_candidates`,
  `total_files`, `engine_version`, `model_set`, `preflight_ran`,
  `finished_at`) and each file's `computed_at` and `mutants_from`, as new
  warehouse columns (added additively on the next push). `--record` and
  `--record-db` are removed; **`--cache-db`** names the one local file
  corral keeps — a *cache* of derived goals and instrumented test
  selections, default `~/.claude/corralai_cache.duckdb`
  (`$CORRALAI_CACHE_DB`). The verdict cache reads the ledger directory
  (`--no-ledger` also disables it); the entry therefore carries its
  verdict JSON and authored test — it lives beside the code it quotes —
  while `--push` to a warehouse still withholds source unless
  `--push-source`. `corral scans list|show` read the directory
  (`--ledger <dir>`, default `.corral/ledger`; an id is the entry's chain
  position, oldest = 1); `corral scans push` is gone (`--push` at scan
  time, `corral ledger append` between directories); `seal` and `ui`
  default to the directory. `selection_reused_from` (a scan id) is now
  `selection_reused` (a boolean) on the entry, the warehouse and `scans
  show --json --timing`. The statement's rows hash is **version 3**:
  source columns and `source_pushed` are never in it, so one statement
  verifies against both the entry (source carried) and a warehouse push
  (withheld) — v2 and v1 statements still verify the way they were signed.
- **`--prior`: the next run plants what the last one didn't.** Hand a run
  a `--record-mutants` document, a ledger directory, or a directory of
  either, and the generator is told every edit earlier runs tried on a file
  whose bytes match exactly — place, shape, hunk, outcome — and asked for
  different faults. A primed exam is a different exam: `priorsApplied` and
  the prior's digest ride on the verdict, both ledgers and the statement,
  and the digest is in the cache key. On the Action, the `ledger` input plus
  the `corral/ledger` branch recipe is where the prior lives.
- **Every mutant row carries its shape and its generator.** The kind of
  fault is read from the hunk itself (never the model's label); "which
  shapes does this model plant, which does this suite let through" is a
  query over `corral_mutants`.
- **`--max-tokens`, a cap on money.** One cap across every seat of a run;
  checked before each call, charged after; a refused call never reaches the
  provider. Disclosed on the cost line. Ollama seats now report their tokens.
- **`verify --db` survives columns added after the push.** The rows hash is
  now over a sparse canonical form (version 2, recorded on the statement);
  a v1 statement that mismatches is told why in words.
- **A rate too loose to be a grade does not certify** — see the BREAKING
  entry above. The `--local` verdict prints the interval, the budget, the
  reach, and `INDICATIVE:` with the reason.
- **`corral-wrangler register|heartbeat|claim|release|done|who|list`** — the
  claim broker without the server: the verbs open the daemon's own
  coordination store as a local file, the OS user is the principal, and a
  refused claim exits 1 naming the holder so `claim … && edit` stops first.
- **The brain is its own binary: `corral-wrangler`.** The coordination
  daemon moved out of `cmd/corral/main.go` whole (`internal/wranglerd`);
  `corral` with no subcommand still starts the same server for this one
  release and says where it went, then becomes a pointer. The audit CLI and
  the daemon no longer share a main. Deploy builds both; the brain image's
  entrypoint is `corral-wrangler`.
- `--top` is one bound over every door: evidence widening competes under it
  instead of appending past it. Files under a language's test tree
  (`tests/conftest.py`, `spec/support/`) are `test-support`, never subjects.
- The README is the first-run document; the brain is documented as optional
  and not read by any audit (`docs/corral/brain.md`).

## [v0.8.3] — 2026-09-01

Faster scoring, honest timing, and the gaps corral proved in its own code.

- **A killed mutant needs one failing test, not a whole suite.** Scoring now
  passes the runner's stop-at-first-failure flag on mutant runs — never on
  the baseline, because a green baseline must execute everything or corral
  would certify a suite it never fully ran. Where selection evidence exists,
  the covering test most likely to kill runs first. Byte-identical duplicate
  mutants are graded once and answered twice, with the count disclosed and
  the denominator deliberately unchanged. `--no-fail-fast` opts out.
  A hermetic verdict-identity test grades a recorded set down both paths and
  asserts kill rate, survivors, and every `killed_by` agree — and that the
  fast path really ran fewer tests, so a no-op cannot pass it.
- **A phase that ran no longer reports as one that did not.** corral once
  printed `total 10m32s` for a run that took 100 minutes: the per-survivor
  writer was still open when the deadline fired, and an open phase was left
  at zero — which renders as `—`, the marking reserved for *did not run*.
  Open phases are now credited with the time they actually spent, any
  residual prints as `unattributed` rather than vanishing, and the writer's
  attempts-per-survivor spread is reported so the next optimisation knows
  whether its cost is retries or slow single attempts.
- **corral audited its own signing code and we kept the tests it wrote.**
  That audit returned kill rate 0.55 — 43 of 78 planted faults killed, 35
  survivors, 30 proven catchable. Of the 51 test functions the writer
  produced, 18 survived triage (the rest were duplicates, implementation
  mirrors, already-covered cases, or did not compile). Each kept test was
  checked by breaking the line it guards and watching it fail.
  `internal/certify` goes from 18 tests to 36.

## [v0.8.2] — 2026-09-01

Declare your models once.

- **A model registry.** `.corral/models.json` (or `CORRALAI_MODELS_FILE` /
  inline `CORRALAI_MODELS`) declares the models a project may use, and seats
  name them by alias: `--writer-model writer`. Provider is a field rather
  than a substring of a model name, so the decorrelation disclosure can say
  plainly when writer and critic share a vendor. Local models are
  first-class — an entry may carry its own endpoint, so a generator can run
  on your own hardware while a hosted model writes.
- **`"strict": true` makes a typo cost two seconds.** A seat naming
  something undeclared is refused before the run starts, listing the aliases
  you declared. Without it a mistyped name falls through and dies at the
  seat — which is how a model that has never existed burned two hours of CI
  the night before this release.
- **Aliases are never authoritative.** The verdict, ledger, statement and
  cache keys all record the concrete model an alias resolved to. Renaming an
  alias cannot move a cache key or blur a record.
- **`corral models rank`** ranks models per seat from corral's own recorded
  outcomes — proven gaps per survivor attempted for the writer, missed-fault
  yield for the generator, adjudicated precision for the critic — and
  refuses to recommend on thin evidence. It prints a ranking; it never
  staffs a seat. The goal-deriver is reported unscored, because no honest
  signal for it exists yet.
- `corral scans push` sends scans the ledger already holds to a warehouse,
  so recording first and deciding on a warehouse later no longer means
  re-running (and paying for) everything.
- The GitHub Action gains Marketplace branding.
- Nothing above changes an existing invocation: concrete model names still
  work everywhere, and a seat you do not name still refuses the run.

## [v0.8.1] — 2026-08-31

The release that made a failed measurement impossible to mistake for a passing
one. Coverage evidence — already collected once per scan — now decides which
files a `--repo` scan may audit: a file with covering tests is auditable even
when no filename pairs with it, and a file with no coverage is named honestly
in one of three states rather than lumped under "no paired test": `uncovered —
no test executes this file`, `imported at load time — no test exercises it
directly`, and `no executable code`. Absence of evidence is never treated as
evidence of absence, and only library code counts toward the headline.

Proving that feature on a third-party repo exposed five defects in the
selection layer, every one an instance of a measurement failing or being
misread and then reported as fact:

- Python instrumentation requires **pytest-cov**, not merely coverage.py.
  Without it pytest exits 4 and prints nothing — and that empty output was
  recorded as a *successful* run, so per-test selection was silently inert on
  stock Python repos while corral quietly graded by the whole suite. An
  instrumented run that printed nothing is now a failure that names its cause:
  exit code, stderr tail, and the missing plugin.
- That empty evidence was cached, making the blindness sticky across runs.
  Nothing empty is cached now, and an empty cached row is treated as a miss, so
  existing ledgers heal themselves.
- A src-layout package installed with `pip install -e .` is measured outside
  the repo root, so coverage dropped every source file from the report and
  corral called a thoroughly-tested core module UNCOVERED. Instrumentation is
  now scoped to the scan's own derived source roots.
- A package `__init__.py` was called untested though every test imports it, and
  an empty `__init__.py` was too.
- `corral scans` and `corral seal` repeated the same false claim from the
  ledger; they now distinguish the states, with an additive `import_only`
  column.

`corral seal` gains `uncovered` as a state distinct from never-audited. Every
language but Python is untouched — only Python implements a test selector.

## [v0.8.0] — 2026-08-31

The stranger's path, the public record, and the sixth language.

- **A cold reader can get a graded verdict on the first attempt.** A rehearsal
  that followed the README verbatim took seven attempts; test pairing now
  probes its candidate list for files that exist and searches conventional test
  roots recursively, `corral doctor` probes the exact sandbox the run will use
  (so preflight and run can no longer disagree), and the README's real-repo
  command runs as printed — every seat named, because corral has no default
  models.
- **The public record.** `--attest --transparency` signs the audit statement
  into a DSSE envelope and, opt in, uploads it to Sigstore's Rekor
  transparency log — public and permanent. The new `corral verify` checks all
  three rungs: the signature, the warehouse rows-hash cross-reference, and
  public-log inclusion.
- **PHP** joins Go, Python, Ruby, JavaScript and TypeScript: proven on
  webmozart/assert under PHPUnit, CERTIFIED with 40 of 40 planted faults
  killed. A PHP-specific sandbox trap (Debian's `/usr/bin/php` symlink through
  `/etc/alternatives`) is now refused before it costs a model call.
- The recordings gallery leads with corral auditing its own signing code —
  NEEDS-REVIEW, gaps published on purpose.

## [v0.7.0] — 2026-08-27

The release that made corral's own numbers trustworthy. A mutant the compiler
rejected used to be scored as a KILL, so a suite could be credited with catching
bugs that never built — on a file with 0% coverage on every function, corral
signed a record claiming a 0.77 kill rate that was truthfully 0.00. That is
fixed, and much of what follows is the same theme: measure honestly, say what
was not measured, and never report a number the run did not earn.

### Added

- **A challenger test-writer, and the measurement it exists for.**
  `--shadow-writer-model` runs a SECOND writer against the same survivors as the
  primary, so the two seats' misses can be compared: Jaccard over survivors
  (agreement on kills is cheap; the signal is in what both models MISS) plus
  Cohen's kappa, reported separately and never blended. Off unless named,
  measurement only, and it never gates a verdict. Per-mutant outcomes are stored
  per seat, pair-or-nothing: if one seat produced no usable test, NOTHING is
  recorded rather than a zero that would read as a catastrophic blind spot.

  The first coefficient: **Jaccard 0.750 over 13 survivors** between two frontier
  models from different labs — they shared three quarters of their blind spots.
  Enforcing that two seats differ is necessary and demonstrably not sufficient.

- **`--local-endpoint <role>=<url>`** places a LOCAL seat on a specific ollama
  daemon. A daemon is pinned to a GPU by its own environment, so this is how two
  models occupy two cards at once; corral selects the daemon, never the device.
  Without it every local seat shares one `OLLAMA_URL`, one card and one VRAM
  budget. Unknown role, duplicate role, non-absolute URL, or an endpoint on a
  seat holding a cloud model are all refused rather than ignored.

- **`--record-stream <file>`** emits each run event as newline-delimited JSON as
  it happens — the same events `--record` collects into a tape at the end. A
  multi-hour audit used to produce nothing watchable until it finished; now a
  watcher (`tail -f`, or the cockpit) can follow a run in flight.

- **`certify --repo` reports what it spent.** A whole-repo scan is the mode that
  actually costs money and it reported no usage at all. Tokens, not dollars:
  prices change and differ by contract; a token count stays true.

- **Every ungradable file now explains itself** in one clause — whether it is
  corral failing, your invocation, or a file with nothing to audit. Bare codes
  made correct refusals read as crashes: on `spf13/afero`, two files in separate
  Go modules (unreachable by the test command) and two pure interface
  declarations (nothing a mutant could violate) were filed alongside real errors.

### Fixed

- **A mutant the compiler rejected is INVALID, not killed.** `passed` meant only
  "exit zero", so a build failure counted as the tests catching the bug. Kill
  rates of 0.77 and ~0.92 were truthfully 0.00. Mutants now pass a compile gate
  before grading, invalid ones are excluded from the denominator and reported
  separately as evidence about the GENERATOR rather than about your tests.

- **Reasoning models returned empty content, silently.** Qwen 3+, DeepSeek-R1 and
  gemma4 route their answer through a separate `thinking` field; when the budget
  runs out mid-reasoning the request still returns HTTP 200 with an EMPTY body.
  A seat looked incapable when it was never asked correctly — gemma4 produced
  three empty Go test files in a row and read as a model that cannot write Go.

- **`certify --repo` recorded rows that named no revision and no repository.**
  `--record` stored an empty commit and `repo='.'`, so a scan could not be joined
  to the code it graded — and repo is the key dimension in a warehouse spanning
  projects.

- **The jail dropped binary test fixtures.** Any suite reading `testdata/*.zip`
  failed its UNMUTATED baseline with `no such file or directory`; on
  `spf13/afero` 13 of 16 files were lost this way.

- **An interrupted audit now restores your tree.** On the `workspace` substrate
  the apply/restore ledger covered a failing command, a timeout and a panic — but
  a signal kills the process without running deferred functions, and Ctrl-C is
  how a human stops a long audit.

- **The goal deriver required a cloud vendor**, which made `certify --repo` the
  one mode that could not run locally, against corral's own local-first claim.

- **Per-request model timeout raised 300s → 600s.** 300s was itself a fix for a
  falsified 180s, and was falsified in turn from the other end of the hardware
  range: auditing `spf13/afero` with a 9B model on one 16GB GPU, 8 of 16 files
  died on `context deadline exceeded`. Nothing was hanging. Re-running at 900s
  graded 12 files and raised that panel's proven-missed count from 36 to 53.

- **Ruby: pair minitest's prefix form** `test/<sub>/test_foo.rb`. Repos using
  minitest's own house style paired at ZERO and were invisible to the scanner.

- **`num_ctx` is sized to the VRAM budget**, and a context overflow says what to
  do about it instead of failing opaquely.

- **Retries stop on a terminal failure** instead of reissuing a doomed run twenty
  times.

### Documentation

- **Corrected where corral writes.** `AGENTS.md` said "never point corral at a
  working repository you care about" and that `certify --local` mutates files in
  place. Both are false for every default invocation: both modes run in a bwrap
  jail, and `certify --local` has no `--substrate` flag at all. Only
  `certify --repo --substrate workspace` touches a real checkout — which the
  GitHub Action opts into deliberately, because an ephemeral runner IS the
  isolation boundary.

## [v0.6.0] — 2026-08-23

### Added

- **`--push <target>` — the cross-project view.** Appends a scan's per-file
  verdicts to a DuckDB the operator owns: a path, or `md:<db>` for MotherDuck.
  corral has no hosted tier and keeps nothing — your key, your runner, your
  warehouse — and any DuckDB works, so the target is a destination rather than
  a lock-in.
  It answers the question one pull request cannot. A single kill rate is a
  sample: the same unchanged diff has scored 0.85 and then 0.90, and in testing
  this feature one unchanged file scored 0.80 and then 0.60. Forty rows are a
  distribution, and "this file drifted from 0.9 to 0.6 over two months" is a
  claim no individual run supports.
  Two properties the schema enforces rather than documents. **Append-only**: a
  receipt that can be UPDATEd is not a receipt, and overwriting is exactly how
  a trend is lost. **The qualifiers travel with the numbers**: `proven_missed`
  of 0 means "nothing was proven" rather than "the suite is clean" whenever the
  writer failed or its test never graded, and aggregation is precisely where
  that distinction gets dropped and a zero silently becomes good news.
  Every row carries the sha256 of the signed statement it came from and the run
  URL, so a row in the warehouse traces back to an attestation a third party can
  verify — the table is evidence rather than self-report.
  Comparability metadata travels too (language, mutants planted, models by
  role, the thresholds, and the audited/candidates denominator), because a kill
  rate on a dense function and one on a small accessor are not the same
  measurement and a reader cannot otherwise tell a hard file from a weak suite.

## [v0.5.9] — 2026-08-23

### Fixed

- **The release title is read from the API rather than guessed from the
  checkout.** Two git incantations were tried — `git tag -l`, then
  `for-each-ref` added specifically to fix it — and both returned the COMMIT's
  subject on the runner. Neither errored; both produced a plausible wrong title,
  and two releases were published named after whatever had just been merged.
  Whatever actions/checkout leaves behind for a tag ref is not reliably the
  annotated object. The workflow now asks GitHub, which knows, and refuses a
  lightweight tag rather than naming a release after an unrelated commit.

## [v0.5.8] — 2026-08-23

### Fixed

- **The release title comes from the tag, not from whatever was merged last.**
  actions/checkout does not fetch annotated tag OBJECTS by default, so
  `%(contents:subject)` resolved to the tag's commit and the first
  auto-published release was named after the changelog commit that triggered
  it — a plausible-looking wrong title rather than an error. The workflow now
  fetches tag objects, reads the annotation explicitly, and refuses a tag with
  no message rather than naming a release after an unrelated commit.

## [v0.5.7] — 2026-08-23

### Added

- **The release publishes itself when a tag is pushed.** Three times in one week
  a tag was cut, the docs were updated to pin it, and no release followed — so
  the Releases page advertised an older build than the docs told people to
  install. The tag is the intent; the release now follows from it, with notes
  taken from this file's section for that exact version. A tag with no section
  fails rather than publishing a page that describes nothing.

## [v0.5.6] — 2026-08-23

### Fixed

- **Verify instructions that work on the CLI people have.** The Action's job
  summary told a reviewer to run `gh attestation verify`. That command does not
  exist in gh 2.45, which some distributions still ship — and an older CLI
  answers it with a help dump rather than an error, so the reader concludes they
  mistyped. Found by verifying corral's own first attestation on a machine with
  2.45. The summary now names the version constraint and gives the plain API
  call the command wraps, which needs no particular CLI version.

## [v0.5.5] — 2026-08-23

### Added

- **`--attest` — the verdict becomes a receipt.** A signed record existed only
  from `certify --local`, and only where the run happened; the Action runs
  `certify --repo`, which had no way to emit one. So a pull-request audit
  produced a readable summary and nothing anyone could keep.
  `--attest <file>` writes the scan as an in-toto Statement — every audited
  file's kill rate, survivors and proven gaps WITH the flags that say what a
  zero means, the thresholds it was judged against, the models in each role, and
  the denominator, so a clean result cannot be flattered by omitting how little
  was looked at. The Action publishes it through `actions/attest`, signed
  keylessly by the workflow's own OIDC identity, so the signature chains to the
  repository and workflow rather than to a key that lived on an ephemeral
  runner. Free on public repositories.
  The statement is written BEFORE the gate's exit code is honoured and the
  attest steps run under `always()`: a receipt you only keep when the verdict
  flatters you is not evidence, and the failing runs are the ones a reviewer
  most needs.

### Fixed

- **A changed TEST puts its source in scope** (also in v0.5.3): a pull request
  that deletes assertions touches no source file, so the gate reported
  `NOTHING IN SCOPE` and passed green on the exact change it exists to catch.

## [v0.5.4] — 2026-08-22

### Added

- **`--max-proven-missed`** (and a `max-proven-missed` Action input) — the merge
  gate that does not flap. `--min-kill-rate` is the obvious one and the wrong
  default: a kill rate is a proportion of FRESHLY GENERATED mutants, so it moves
  between runs on unchanged code. A demonstration pull request that deleted
  every assertion pinning a library's central guarantee scored 0.85 and then
  0.90 on the identical diff — the higher number on the more weakened suite —
  and a 0.8 bar passed it both times. A proven-missed gap is a survivor the herd
  then KILLED with a test it wrote and ran: a demonstrated bug, not a
  proportion. `0` means any demonstrated gap fails the build.
  It fails CLOSED. With survivors present and no test that graded them,
  `proven_missed` reads 0 because nothing was proven, not because the suite is
  clean; those files fail and report as `PROVEN-GAP UNMEASURED` rather than
  passing on a question nobody answered.

## [v0.5.3] — 2026-08-22

### Fixed

- **A changed TEST puts its source in scope.** Diff scoping matched a candidate
  only on its source path, so a pull request that deletes assertions — touching
  no source file — was scoped to nothing: `NOTHING IN SCOPE: the diff touched no
  candidate; no audit was needed`, and the check passed green while the suite it
  guarded had just been gutted. Weakening a suite is the pure form of "tests
  that pass and defend nothing", the exact change this gate exists to catch, and
  it was the one change that could not reach it. The pairing was already
  resolved (`reposcan.Candidate.TestPath`, from `--tests` or the language
  plugin's convention), so scoping on either side of the pair needs no new
  configuration.

## [v0.5.2] — 2026-08-22

### Fixed

- **A too-narrow test command is refused before the audit, not after.** corral
  writes its killing test beside your own, and if your command names a single
  test file rather than a directory, nothing collects it. That was detected —
  but only *after* the test-writer had authored a test, so you paid for a whole
  audit to be told `proven_missed: 0` and "widen the command and re-run". The
  same check now runs before any model call: one jail execution, no inference,
  and the refusal names the exact file it would have written. 1.2 seconds
  instead of a wasted run. The assumption underneath was that the dev test's
  directory is "collected by construction" — true for a discovery-based runner,
  false for `node tests/x.test.js` or `pytest tests/x_test.py`, which is an
  ordinary way to invoke a suite.
- **A cross-vendor run no longer routes a seat to Ollama.** `baseVendor()` read
  an unset `MODEL_BACKEND` as "anthropic" while `FromEnv()` read it as ollama.
  They disagreed in exactly one reachable case — a MIXED-vendor run, where no
  single backend can be inferred and the variable stays unset — so a Claude
  critic beside a Gemini generator matched a phantom Anthropic base, skipped
  cross-routing, and was handed to Ollama, which 404s a model it has never
  pulled. The documented cross-vendor shape could not run without pinning
  `MODEL_BACKEND` by hand. Unset is now told apart from a deliberately pinned
  gateway: an unpinned run routes every cloud-named seat by name, while an
  explicit `openrouter`/`ollama` keeps its hands-off guarantee.
- **A disabled critic reports as disabled.** With `--critic-model off` the
  verdict printed "critic review: no vacuous tests flagged" — a clean bill of
  health from a reviewer that never ran, because the line keyed on an empty
  findings list. It now says "not run — no test-critic was assigned". A critic
  that ran and found nothing still says so.
- **Go 1.26.6.** Seven stdlib advisories reachable from corral's own call paths
  (`net/url`, `net/http`, `crypto/tls`, `encoding/asn1`, `encoding/xml`,
  `html/template`), all fixed in that patch release. They went unnoticed because
  `scripts/check-security.sh` runs `govulncheck` only when the binary is present
  and CI never installed it — so the security gate printed "OK: all security
  invariants hold" having checked formatting and nothing else. CI now installs
  it, and the gate means what it says.

### Added

- **The Responses API.** OpenAI serves its Codex models — `gpt-5-codex`,
  `gpt-5.1-codex`, `gpt-5.1-codex-mini`, `gpt-5.3-codex` — on `/v1/responses`
  only; they are not available on `/chat/completions` at all. Naming one used to
  resolve cleanly and then fail at the API boundary, telling an operator that a
  model they can see in the docs does not exist. Routing is now per model rather
  than per vendor.
- **One key is enough.** Three provider inputs and an enforced decorrelation
  rule read like corral needs an account with every vendor. It does not: the
  verdict is measured by execution and the critic is advisory. The GitHub Action
  docs now carry a single-key workflow, along with what that mode costs — corral
  prints a decorrelation warning naming the lineage that both planted the faults
  and graded the tests.

### Note

`v0.1.0` was the day-zero, builder-era release and remained the only published
release until now, so the Releases page advertised a July build while the docs
told you to pin a much later tag. This is the first release published since.

## [v0.5.1] — 2026-08-13

### Added

- **`corral demo`** — the two-minute first run. One command, no setup beyond a
  provider key: it writes a small Go package (a five-clause password rule and a
  test that checks exactly two of them, and passes) and audits it with the real
  `certify --local`. Go on purpose — you installed corral with a Go toolchain, so
  it is the one dependency you are guaranteed to have, and it normally lives under
  `/usr` where the jail can see it.
  It exists because the honest first run was not two minutes: auditing real
  third-party repositories took six attempts to produce one verdict, five lost to
  the environment. That is not a fair first impression of what the tool does.
- **Live progress.** A run used to print a few lines and then go silent for
  minutes while eight seats worked, which reads as a hang. The pool already
  emitted fine-grained beats — `--record` captured them for replay — and they were
  being written to a file instead of the terminal. They now echo as they happen,
  to stderr so nothing parsing stdout is affected. `--quiet` turns it off.

### Fixed

- **An unset `MODEL_BACKEND` is not "Claude".** The last place corral assumed a
  vendor: an unset backend was read as "the default direct-Claude path", so a run
  demanded `ANTHROPIC_API_KEY` no matter which models had been named. All-Gemini
  runs escaped it only because vendor inference happened to fire first; a local or
  unroutable herd fell straight through to it. Unset now means "infer from the
  assigned models" — which the code already did for every vendor except Anthropic,
  the one it handled by assumption instead of by evidence. When the models name no
  cloud vendor, nothing is demanded.
- The demo project is written 0750/0600 rather than 0755/0644.

## [v0.5.0] — 2026-08-13

### Added

- **The verdict cache is real.** `reposcan` has carried a content-addressed cache
  key, a `Cache` interface and consult/populate call sites since v0.3.0 — with no
  implementation, and `nil` passed in production. Every scan recomputed every file
  forever while honestly reporting `CacheHits: 0`. There is now a DuckDB-backed
  implementation, owner-scoped in SQL, and it is enabled.
  **It fails closed without exception:** an unreadable row, verdict JSON that will
  not parse, a missing store or an empty owner all resolve to a MISS. A miss costs
  money; a wrong hit signs a claim about content that was never measured.
- **The ledger records what it measures.** `scan_files` gains the verdict's own
  numbers as columns — model attribution, mutant and region counts, the coverage
  shortfall, status, and the honesty flags — plus `cache_hit`/`reused_from_scan_id`
  so an aggregate can EXCLUDE reused rows. Without that, enabling the cache would
  have made one measurement count once per scan forever.
- **`scan_mutants`** — one row per mutant per file per scan. "Which generator
  produces mutants a suite does not catch" is a question about mutants and could
  not be asked of a table whose finest row was a file. The mutant SOURCE is
  deliberately not stored: `parent_sha256` is enough to group and compare without
  putting tenant code at rest in the warehouse.
- **`suite_baseline_ms`** — the target suite's runtime, which `adequacy.Score` has
  measured on every run since the package existed and then thrown away. It is the
  single input to the audit cost model (`O(mutants × suite runtime)`), so every
  capacity estimate before this was an extrapolation.
- **Token accounting.** Every provider reports usage on every response and corral
  discarded it at the JSON boundary. `certify --local` now ends with
  `model spend: N in / M out token(s) over K model call(s)`. Tokens, not dollars —
  prices change, a token count stays true.
- **Reuse is disclosed by AGE**, not just counted: the report names the oldest
  reused verdict. A scan where most files were reused from weeks ago, presented as
  current, is the self-flattering record this tool exists to prevent.

### Fixed

- **The jail can see the passwd database.** Without `/etc/passwd` the jail's uid
  has no entry, so `getpass.getuser()` raises — and PyTorch calls it at import
  while computing its cache directory. Any Python project transitively importing
  `torch` or `transformers` died before pytest collected a test, reporting
  `COULD-NOT-GRADE` indistinguishably from a broken project. `/etc/shadow` is not
  bound and a test pins that it never will be.
- **The cache key was blind to what it keyed.** `ModelSet` and `AuditConfig` were
  hardcoded literals, so the key could not tell two model sets apart — and the
  same constant reached the ledger, meaning every row ever written recorded
  `model_set='unset'`. Both now carry real values.
- **`EngineVersion` is a deliberate `VerdictGeneration`**, hand-bumped when engine
  behavior can move a verdict. It was the release version, so a documentation-only
  release invalidated every cached verdict for every tenant.
- **Five wrong-hit paths**, each of which would have signed a claim about content
  that was never measured: mutant source reachable from a marshalled `Verdict`
  (closed by type, via `advpool.MutantRef`); the operator's own `-- <cmd>` absent
  from the key; `TestSurfaceDigest` covering one paired test file while the whole
  suite grades; Go `testdata/` goldens outside the keying surface; and a
  file-scoped scan declared on an argv that names tests beyond the selected set
  (closed across exact-path, directory and repo-root token forms).

### Known limitations

Documented in code as open wrong-hit paths, not as design: the file-scoped path
ignores the test-surface list, so weakening `tests/conftest.py` leaves the key
unmoved; a repo-root `conftest.py` with tests under `tests/` is uncovered; and
argv tokens given as absolute paths or symlinked directories do not disqualify a
file-scoped scan.

Two properties worth knowing before judging the cache on hit rate: **any test-file
change invalidates every verdict** on the whole-suite path (correct — the grading
surface really did change for every file), and **`GoalDigest` moves between runs**
because goals are LLM-derived per run, so unless `--goals` is pinned the cache is
largely inert.

## [v0.4.0] — 2026-08-13

### Changed — BREAKING

- **corral has no default models.** Every grading seat is named by the operator.
  `--writer-model` and `--mutant-model` are **required** on `certify --local` and
  `certify --repo`; `--critic-model` has no fallback (`off` still disables it);
  `--derive-model` is required on `--repo` unless `--goals` is supplied (`--goals`
  skips derivation and calls no model at all). A run with an unnamed grading seat
  is refused before any jail, store or spend, and **the refusal reports which
  provider credentials it can actually see** — the usual cause is "I have a key, I
  just don't know what corral wants from me."
- **The challenger (shadow) seat is OFF unless named.** It defaulted to a Claude
  model and was on, which quietly kept an Anthropic seat alive through an otherwise
  all-Gemini run and then failed for want of a key the operator had deliberately
  left behind.
- **The GitHub Action's `model-key-env` no longer defaults to `ANTHROPIC_API_KEY`.**
  A `model-key` with no `model-key-env` is refused rather than guessed; `writer-model`
  and `mutant-model` are required inputs.
- **An unconfigured hosted pool is DISABLED rather than cold-starting.** With no
  `CORRALAI_ADVPOOL_MODELS` and no leaderboard evidence the adversarial pool is never
  registered; a malformed `CORRALAI_ADVPOOL_MODELS` is refused instead of falling back.

Why: corral's claim is that it is model-agnostic — *across any model, local 7B to
frontier*. A binary that names one vendor's models when the operator named none was
making an exception to that claim, and it meant anyone arriving with an OpenAI,
Gemini or OpenRouter key hit a failure on their first command and had to discover
five flags to get past it. We run Claude; we do not make anyone else.

**The one rule that survives is decorrelation** — the test-critic must differ from
the test-writer. That is a *property*, not a vendor: any two distinct models from
any provider satisfy it.

**Upgrading:** add `--writer-model`, `--mutant-model` and `--critic-model` (or
`--critic-model off`) to existing invocations, and the equivalent inputs to Action
workflows. `corral doctor` checks a herd and its credentials for free before you
spend anything.

### Fixed

- **`corral doctor` had its own hardcoded Claude defaults.** With no model named it
  substituted `claude-sonnet-5` and reported a credential failure for it — telling an
  operator holding a Gemini key to go get an Anthropic one, from the command that
  exists to prevent wasted runs. It now reports the real finding, per seat.
- **`corral doctor` was missing from `corral -h`** — routed and working since it
  shipped, but absent from the usage text and therefore from the generated CLI
  reference on the site.
- The site advertised an older Gemini model than the README in the same worked
  example; both now agree.

### Documentation

- The README leads with what the tool does; the test-soundness argument moved from
  the third bullet into its own section rather than being cut.
- Every runnable example names a herd and says plainly that its model names are an
  example rather than a default.

## [v0.3.6] — 2026-08-12

### Added
- **`corral doctor`** — check the environment before paying for a run. It verifies
  that the sandbox starts, that your test command's toolchain is reachable *inside*
  the sandbox, that a credential exists for every model you plan to route to, and
  that the file you named has a test corral can pair with. Every check is free — no
  model is called — and they run in the order an audit would hit them, so the first
  `FAIL` is the first thing to fix. Exits non-zero if any check failed.
- **Findings served to a coding agent over MCP**, and the *reason* a verdict was
  reached is now recorded alongside the verdict, so an agent can act on a gap
  instead of just being told a number. The findings corpus also works with no brain
  running.
- **The verdict names a single-vendor herd** — a run where every role resolved to
  one vendor now says so in the record, rather than leaving decorrelation to be
  inferred.

### Fixed
- **The jail can see toolchains installed outside `/usr`** (#101). Compilers and
  runtimes from snap, asdf, nvm, rustup, pyenv and Homebrew were on the host's
  `PATH` but invisible inside the sandbox, which surfaced only as an undiagnostic
  baseline failure.
- **CI hands back the test that proves the gap** (#101 sibling). A proven gap was
  reported without the authored test that proved it, leaving nothing to act on.

### Changed
- Documentation corrects a claim the audit path never supported, and adds the
  fourth participant to the description of the herd.

## [v0.3.5] — 2026-08-04

### Added
- The findings corpus works without a brain — no server required to read it.

### Changed
- `verify` now says plainly that **v0.3.3 and earlier accept an edited record**.
  If you are relying on tamper-evidence, upgrade.

## [v0.3.4] — 2026-08-04

### Added
- Twelve verifiable records published — and the hole that publishing them exposed
  is fixed.

### Fixed
- Documentation pinned v0.3.3 rather than the stale v0.3.2.

## [v0.3.3] — 2026-08-04

The release that made non-Go repositories auditable at all. The launch scheduled for
this day was called off when the first run against a real Node project showed it
could not be audited; this release is the answer to that.

### Fixed
- **A real Node/TypeScript project can now be audited at all** (#81), plus two
  further gaps found by actually running corral against a third-party TypeScript
  project.
- **The jail could not see any gem installed on Debian/Ubuntu** — Ruby audits failed
  environmentally, not substantively.
- **The cross-vendor router routes every role**, not just the critic.
- **The authored killing test is written in the *project's* harness**, not the
  plugin's (#85), and a failed authored test now says *which way* it failed (#85).
- A test command's argv survives the trip through `TestCmd` (#91).

### Added
- The brain ingests a cloned repo's `AGENTS.md` as advisory memory.
- `AGENTS.md` — the operating guide this repo never had.

### Changed
- The five-languages claim is replaced with the evidence behind it.

## [v0.3.2] — 2026-08-04

### Fixed
- **`corral version` wrote to stderr**, so anything capturing stdout got nothing.
- An all-Gemini scan asked for a Claude key.
- Self-audit: provision the toolchains the audited suite needs; audit the corral
  actually checked out rather than whatever `@main` resolves to; never spend on a
  stranger's pull request.

### Added
- **The Action accepts several provider keys at once** (`gemini-key`,
  `anthropic-key`, `openai-key`), so the critic need not be turned off.
- The Action writes the verdict where someone will read it
  (`$GITHUB_STEP_SUMMARY`) and bounds what a run costs (`top`).

## [v0.3.1] — 2026-08-02

### Fixed
- **`corral version` said "dev" for everyone who installed it.**

## [v0.3.0] — 2026-08-02

The largest release so far: whole-repo auditing, the GitHub Action, the scan ledger,
and a long run of honesty fixes.

### Added
- **`certify --repo`** — fan an audit out over a whole repository, with ranked
  candidates, bounded spend, derived goals, and full accounting of what was *not*
  audited and why. `--dry-run --json` gives you that inventory for free, with no key
  and no money.
- **corral ships as a GitHub Action**, with diff-scoped audits, `--substrate`
  selection, per-role model flags, `--tests` (a source-to-test map for repos whose
  layout convention can't pair), and an opt-in `--min-kill-rate` merge gate.
- **`corral scans`** — the scan ledger was write-only until now.
- **A DuckDB ledger** of what each scan audited and rejected, plus the evidence
  behind `ProvenMissed` rather than only the count.
- **Opt-in parallel mutant scoring**, order-preserving (safe only on the jail
  substrate — see the flag's own documentation).
- **`--critic-model off`** for deliberately single-vendor runs.
- A coverage pre-flight that fails closed, and test-pairing against ordered
  per-language conventions.
- Signature extractors for Ruby, JavaScript and TypeScript.
- A foreign-repo enumeration sweep pinned in CI on every PR.

### Fixed
- **A surviving canary invalidates the report** — a suite that ignores the audited
  file is *ungradable*, not zero.
- **Stopped fabricating `ProvenMissed`** in repo-aware scoring, and stopped claiming
  pairing evidence for files that were never paired.
- A same-length mutant could reuse a stale `.pyc` and read as a survivor.
- The authored test is sited where the project actually collects it, and a positive
  control proves it ran.
- The workspace substrate is serialized (files share one checkout), and idle workers
  no longer eat the mutant budget.
- Action inputs are no longer interpolated directly into shell scripts.
- Extraction of Python class methods — most real Python was invisible to the scan.

## [v0.2.0] — 2026-07-22

### Added
- The cockpit UI: verbose per-agent audit console, a human gate on proposed tests,
  and views grounded in real DuckDB audit data.

### Fixed
- `COULD-NOT-GRADE` is reported when the jail baseline fails, instead of a
  fabricated score.
- The jail test command is shell-quoted (argv-safe), `GOTOOLCHAIN=local` is pinned
  in the offline jail, and Go dependencies are auto-vendored for `--repo-dir`.
- Corrective test-writer retries feed the compiler's own error back instead of
  blindly repeating.

## [v0.1.0] — 2026-07-03

First tagged release.

[v0.7.0]: https://github.com/pdbethke/corralai/releases/tag/v0.7.0
[v0.6.0]: https://github.com/pdbethke/corralai/releases/tag/v0.6.0
[v0.5.9]: https://github.com/pdbethke/corralai/releases/tag/v0.5.9
[v0.5.8]: https://github.com/pdbethke/corralai/releases/tag/v0.5.8
[v0.5.7]: https://github.com/pdbethke/corralai/releases/tag/v0.5.7
[v0.5.6]: https://github.com/pdbethke/corralai/releases/tag/v0.5.6
[v0.5.5]: https://github.com/pdbethke/corralai/releases/tag/v0.5.5
[v0.5.4]: https://github.com/pdbethke/corralai/releases/tag/v0.5.4
[v0.5.3]: https://github.com/pdbethke/corralai/releases/tag/v0.5.3
[v0.5.2]: https://github.com/pdbethke/corralai/releases/tag/v0.5.2
[v0.5.1]: https://github.com/pdbethke/corralai/releases/tag/v0.5.1
[v0.5.0]: https://github.com/pdbethke/corralai/releases/tag/v0.5.0
[v0.4.0]: https://github.com/pdbethke/corralai/releases/tag/v0.4.0
[v0.3.6]: https://github.com/pdbethke/corralai/releases/tag/v0.3.6
[v0.3.5]: https://github.com/pdbethke/corralai/releases/tag/v0.3.5
[v0.3.4]: https://github.com/pdbethke/corralai/releases/tag/v0.3.4
[v0.3.3]: https://github.com/pdbethke/corralai/releases/tag/v0.3.3
[v0.3.2]: https://github.com/pdbethke/corralai/releases/tag/v0.3.2
[v0.3.1]: https://github.com/pdbethke/corralai/releases/tag/v0.3.1
[v0.3.0]: https://github.com/pdbethke/corralai/releases/tag/v0.3.0
[v0.2.0]: https://github.com/pdbethke/corralai/releases/tag/v0.2.0
[v0.1.0]: https://github.com/pdbethke/corralai/releases/tag/v0.1.0
