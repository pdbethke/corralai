// SPDX-License-Identifier: Elastic-2.0

// Command corral is the CorralAI "brain": an OIDC-authenticated, MCP-native
// coordination server that thin clients (coding agents on any machine) connect
// to over streamable-HTTP.
//
//	corral   # serves /mcp/ + /healthz on $CORRALAI_ADDR
//
// Env:
//
//	$STATE and $CACHE are corral's state and cache directories; `corral state paths` prints them.
//
//	CORRALAI_ADDR              listen address (default 127.0.0.1:9019)
//	CORRALAI_DB                coordination SQLite path (default $STATE/corralai_coord.sqlite3)
//	CORRALAI_MEMORY_DB         memory DuckDB path (default $STATE/corralai_memory.duckdb)
//	CORRALAI_RECORDINGS_DB     recordings DuckDB path for scrubbed replay exports (default $STATE/corralai_recordings.duckdb)
//	CORRALAI_MEMORY_DIR        where memory entries are written and indexed (default $STATE/memory)
//	CORRALAI_PROJECT_TIERS     optional path->tier rules "substr=tier,substr=tier"; front-matter project: wins, else "default"
//	CORRALAI_OIDC_ISSUER       OIDC issuer URL (any OIDC provider: Keycloak, Auth0, Okta, Dex, Authentik, …); empty => AUTH DISABLED (dev)
//	CORRALAI_ALLOW_INSECURE    set "1" to allow auth-disabled startup on a non-loopback CORRALAI_ADDR (refused otherwise, H-3)
//	CORRALAI_OIDC_AUDIENCE     expected token aud (the client_id)
//	CORRALAI_OIDC_CLIENTS      extra trusted clients "issuer|aud,issuer|aud"
//	CORRALAI_ALLOWED_PRINCIPALS day-0 SEED of member emails (DB is canonical after; empty => any authenticated)
//	CORRALAI_PRINCIPALS_DB     role/allowlist SQLite path (default $STATE/corralai_principals.sqlite3)
//	CORRALAI_MEMORY_OWNERS     comma list of emails allowed to read/write memory (empty => any authorized)
//	CORRALAI_ALLOWED_HOSTS     comma list of accepted Host headers (default: the brain's domains + localhost)
//	CORRALAI_CLIENT_IP_HEADER  trusted real-client-IP header for rate limiting (e.g. CF-Connecting-IP); empty => RemoteAddr
//	CORRALAI_RATELIMIT_IP_PER_MIN / _IP_BURST       per-IP rate limit (default 300/min, burst 100)
//	CORRALAI_RATELIMIT_USER_PER_MIN / _USER_BURST   per-principal rate limit (default 600/min, burst 200)
//	CORRALAI_MAX_BODY_BYTES    max request body size (default 1 MiB)
//	CORRALAI_TLS_CERT / _KEY   serve HTTPS with these PEM files (built-in TLS, no proxy needed)
//	CORRALAI_TLS_AUTOCERT_DOMAINS  comma list => auto Let's Encrypt certs (needs public reachability)
//	CORRALAI_TLS_AUTOCERT_CACHE    cert cache dir (default ~/.cache/corralai-autocert)
//	CORRALAI_ADMIN_PRINCIPALS  day-0 SEED of superuser emails (DB is canonical after; `corral createsuperuser` adds more)
//	CORRALAI_GATEWAY_DB        MCP-gateway registry SQLite path (default $STATE/corralai_gateway.sqlite3)
//	CORRALAI_ARTIFACTS_DB      fleet skill/hook sync SQLite path (default $STATE/corralai_artifacts.sqlite3)
//	CORRALAI_GATEWAY_ALLOWED_HOSTS  hosts the gateway may dial despite the SSRF block (private/internal targets); empty => block all private/loopback
//	CORRALAI_MOTHERDUCK                  fleet-sync target: "md:<db>" or a .duckdb path; empty => sync off
//	CORRALAI_MOTHERDUCK_TOKEN            MotherDuck token (exported as motherduck_token for md: attach)
//	CORRALAI_BRAIN_ID                    tag for this brain's rows (default hostname)
//	CORRALAI_SYNC_INTERVAL               fleet sync interval, seconds (default 30)
//	CORRALAI_FLEET_RETENTION_DISABLE     set "1" to disable the retention/compaction cycle entirely
//	CORRALAI_FLEET_RETENTION_DAYS        TTL window in days (default 90; 0 = TTL off, compaction still runs)
//	CORRALAI_FLEET_RETENTION_INTERVAL_SEC  how often (seconds) to run the retention cycle (default 3600)
//	CORRALAI_GIT_TOKEN         GitHub PAT for repo-work missions (clone + PR); empty => repo engine disabled unless CORRALAI_REPO_ENABLE=1
//	CORRALAI_GITHUB_API        GitHub API base URL (default https://api.github.com)
//	CORRALAI_REPO_WORKSPACE    root dir for per-mission working copies (default $TMPDIR/corral-repos)
//	CORRALAI_REPO_ENABLE       set "1" to enable the repo engine even without a token (anonymous / GitHub Apps token flow)
//	CORRALAI_REVIEW_POLL_SEC   how often (seconds) the brain polls open PRs for CHANGES_REQUESTED reviews (default 60)
//	CORRALAI_BRAIN_KEY         base64-encoded Ed25519 seed (32 bytes) for cross-swarm brain identity; takes priority over key file
//	CORRALAI_BRAIN_KEY_FILE    path to persist the brain key seed (default $STATE/corralai_brain_key); created 0600 on first run
//	CORRALAI_BRAIN_PEERS       optional allowlist "brain_id:pubB64" entries (comma or newline separated); empty => TOFU mode
//	CORRALAI_LEARN_DB          learning-loop proposals SQLite path (default $STATE/corralai_learn.sqlite3)
//	CORRALAI_LEARN_SWEEP_SECONDS  how often (seconds) the learn sweep clusters findings/lessons into proposals (default 60)
//	CORRALAI_BUILD_DB          `corral certify` signed build-record ledger DuckDB path (default $STATE/corralai_build.duckdb)
//	CORRALAI_CERTIFY_KEY       hex-encoded Ed25519 seed (32 bytes) `corral certify` build attestations are signed with; takes priority over key file
//	CORRALAI_CERTIFY_KEY_FILE  path to persist the certify signing key seed (default $STATE/corralai_certify_key); created 0600 on first run
//	CORRALAI_LEDGER_SIGNER     how ledger entries are signed: "sigstore" signs keylessly with the GitHub Actions run's own identity
//	                           (needs "permissions: id-token: write"; the certify key is then not used for ledger entries);
//	                           unset keeps the certify key; any other value is refused
//	CORRALAI_BRAIN_TOKEN       `corral certify`'s bearer token to authenticate to a brain (via `corral secret set`); distinct
//	                           from CORRALAI_BRAIN_KEY above (that's an Ed25519 IDENTITY SEED, not a bearer token — do not reuse it)
//	CORRALAI_REKOR_URL         Sigstore Rekor instance report_build anchors signed build attestations to (default https://rekor.sigstore.dev);
//	                           `corral certify verify` checks the same default unless --rekor-url overrides it
//	CORRALAI_GATE_POLICY_<NAME> repo merge gate: ONE policy per variable, "repo=owner/name,base=main,net=false,timeout=600,cmd=go test ./...";
//	                           cmd= MUST be last — everything after it is the command VERBATIM to the end of the
//	                           value: commas, semicolons, quotes and newlines included, so nothing can truncate it
//	                           into a weaker command that exits 0 and posts a wrongful success;
//	                           timeout= is seconds, defaults to gate.DefaultGateTimeout (600s) when omitted;
//	                           net= is exactly true, false, 1 or 0 — anything else refuses the policy;
//	                           a field written after cmd= (",<field>=" in any case, or a lowercase "<field>="
//	                           at the start of a line) refuses the policy rather than vanishing into the command;
//	                           two policies that would answer the same pull request under the same context=
//	                           (default corral/gate) are REFUSED — the second would never run — so give one
//	                           a distinct context=;
//	                           no such variable => the repo gate is OFF (no poller starts); GitHub-only for v1.
//	                           Replaces CORRALAI_GATE_POLICIES, which is REFUSED: its ";" separator collided with
//	                           commands containing ";"
//	CORRALAI_GATE_DB           repo gate dedupe/index store DuckDB path (default $STATE/corralai_gate.duckdb)
//	CORRALAI_GATE_POLL_SECONDS how often (seconds) the repo gate polls covered repos for new PR heads (default 120)
//	CORRALAI_GATE_EXEC_BACKEND / _EXEC_UNSAFE_HOST  same jail backend used by the independent verify-gate (see below);
//	                           the repo gate reuses it — a missing backend disables the repo gate too, loudly, never unsandboxed
//	CORRALAI_CONTROL_GATE     control gate: ";"-separated "repo=owner/name,owner=<principal>,lang=go,base=main"
//	                          — owner= MUST equal the control owner's authenticated principal (the identity they
//	                          author controls under), else the gate finds no vetted controls
//	                           — runs the owner's VETTED tests against PR heads, posts corral/control-gate
//	CORRALAI_CONTROL_GATE_SPEC_DB  control-gate vetted-tests store (default $STATE/corralai_control_spec.duckdb)
//	CORRALAI_CONTROL_GATE_DB       control-gate dedupe/index store (default $STATE/corralai_control_gate.duckdb)
//	CORRALAI_CONTROL_GATE_POLL_SECONDS  how often the control gate polls for new PR heads (default 120)
//	CORRALAI_BUGCATCH_DB       adversarial pool's bug-catching scorecard store DuckDB path
//	                           (default $STATE/corralai_bugcatch.duckdb); also read by `corral scorecard`
//	CORRALAI_CRITICSCORE_DB    adversarial pool's critic-accuracy store DuckDB path (default
//	                           $STATE/corralai_criticscore.duckdb); the scorecard's C-PREC column and
//	                           `corral criticscore` read it over the API — see CORRAL_BRAIN below
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/pdbethke/corralai/internal/bugcatch"
	"github.com/pdbethke/corralai/internal/buildinfo"
	"github.com/pdbethke/corralai/internal/criticscore"
	"github.com/pdbethke/corralai/internal/eval"
	"github.com/pdbethke/corralai/internal/statedir"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// subcommand reports which known corral subcommand args (shaped like
// os.Args[1:]) names, or "" if none. It is checked BEFORE showVersion/
// showHelp scan every arg for -v/-h/version: those scans previously ran
// first and saw INTO the checked command's own argv, so `corral certify --
// go test -v ./...` matched the -v after "--" and printed the version,
// exiting 0 WITHOUT ever running the check — a silent false pass. Dispatch
// by args[0] alone sidesteps that: only the subcommand name itself is
// examined, never anything after it.
func subcommand(args []string) string {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") || args[0] == "version" || args[0] == "help" {
		return ""
	}
	// The bare name, whatever it is: the switch in main decides what is
	// known, and an unknown name is refused there by name. This used to be
	// a second, hand-maintained allowlist of the same names — and the
	// failure mode of a name missing from it was quiet: `corral ledger
	// append` fell through to booting the coordination server, and the
	// gate that was meant to catch that enumerated the same list.
	// TestDocsEveryDocumentedVerbIsDispatched derives the names from the usage
	// text and the switch instead.
	return args[0]
}

// showVersion reports whether the args ask for the version.
func showVersion(args []string) bool {
	for _, a := range args {
		if a == "--version" || a == "-version" || a == "version" || a == "-v" {
			return true
		}
	}
	return false
}

// printVersion writes the version banner to OUT, not to stderr. It used to go
// through log.Println (stderr), so `corral version | grep`, `$(corral version)`
// and any CI step capturing a version got an empty string while the text still
// scrolled past on the terminal looking correct — a failure invisible exactly
// where someone would look for it. stderr is for diagnostics; the answer to a
// question the user asked is stdout, which is what `corral -h` already does.
//
// errOut is taken (and left unused on the success path) so the signature says
// plainly that nothing about a successful version query belongs on stderr.
func printVersion(out, errOut io.Writer) {
	_ = errOut
	fmt.Fprintln(out, "corral", version)
}

// showHelp reports whether the args ask for usage. Checked before the server
// starts: without it, `corral -h` fell through into main()'s server startup
// and hung forever instead of exiting — the exact "docs generator can't
// capture text a binary refuses to print" bug the CLI reference generator
// exists to catch, just with a hang instead of empty output.
func showHelp(args []string) bool {
	for _, a := range args {
		if a == "-h" || a == "--help" || a == "help" {
			return true
		}
	}
	return false
}

// usageText is a short summary plus a pointer to the full env-var reference
// already documented in this file's top-of-file doc comment (kept there as
// the single source of truth scripts/gen-cli-docs.sh extracts from).
func usageText() string {
	return `corral — finds the bugs your tests miss, and hands you the tests that catch them

Start here:
  corral demo --writer-model <m> --mutant-model <m> --critic-model <m>
                                  audit a small bundled Go package end to end (2 minutes)
  corral doctor [flags] [-- <test cmd>]
                                  check sandbox, toolchain and keys for free before a paid run
  corral setup                    wire corral's MCP server and skill into your coding agents
                                  (shows the plan, asks first; --dry-run writes nothing)
  corral certify --repo . --dry-run
                                  list what corral can audit in this repo (no key, no money)
  corral certify --repo . --top 3 --max-tokens 3000000 <seats> -- <test cmd>
                                  audit the top 3 files; proven missing tests print at the end
  There are no default models: name --writer-model, --mutant-model, --critic-model and,
  for --repo, --derive-model. https://corralai.dev/docs/getting-started/

Usage:
  corral                          with no verb, exits 2: the optional daemon is
                                  ` + "`corral-wrangler serve`" + `. No audit needs it.
  corral secret set|get|list|rm   manage provider keys + tokens in the secure keystore
                                  (env → OS keyring → age-encrypted file; set reads stdin, never argv)
  corral state paths              print where each corral file lives and which variable moves it
  corral state migrate [--from DIR] [--dry-run] [--resume]
                                  move corral's files out of the pre-1.0 location into the
                                  state and cache directories; prints each key's public key
                                  before and after, refuses on a conflict or while the daemon
                                  is running
  corral control seed [flags]     seed one vetted control test into the control-gate store
                                  (--spec-db --owner --goal --target --code-path --test-path --test-file)
  corral certify [<ref>] [--out <file>] [--net] [--produced-by a,b] -- <check-cmd>...
                                  certify a change by execution: check out <ref> (default
                                  HEAD) into a jail, run <check-cmd> there, and write a
                                  signed, offline-verifiable record; exits with
                                  <check-cmd>'s own exit code
                                  signs locally (no server) unless --brain is given
                                  flags: --produced-by a,b   --out <file>
                                         --net (give the check the network; off without it)
                                         --repo/--commit/--branch (default: read via git)
  corral certify --brain <url> [flags] -- <check-cmd>...
                                  a different path from the one above, with no jail: run
                                  <check-cmd> directly in the current checkout, on this
                                  machine, with your network and environment, and post
                                  the result to a brain (report_build), which signs it as
                                  a tamper-evident build attestation. Setting $CORRAL_BRAIN
                                  selects this path too. <ref> and --net are not used.
  corral certify --adversarial --code <path> --goal "<text>" [--test <path>] -- <test cmd>
                                  grade a change's own tests: fire the adversarial pool on the
                                  brain, poll to a signed verdict
  corral certify --repo <dir> [--top n|--all] [--goals <file>] [--dry-run] [--swarm n] [-- <test cmd>]
                                  fan the --local audit out over a WHOLE repository: enumerate
                                  every source file with a paired test, rank them by churn x size,
                                  audit the top --top (default 25, --all for every one) through a
                                  bounded swarm, and print a repo report whose kill rate is over
                                  the AUDITED surface only, with every excluded file accounted for
                                  by reason — including the ones the bound left out
                                  each file's goal is DERIVED from its source by --derive-model;
                                  --goals <file> instead takes goals from a JSON map and makes no
                                  model call
                                  --dry-run stops after enumeration (no jail, no LLM calls)
                                  an explicit -- <test cmd> grades EVERY file, so it is refused
                                  when the scan spans more than one language (omit it and each
                                  file is graded with its own language's stock command)
                                  the run's record is a ledger entry, signed when a certify key
                                  is configured; --attest also writes a signed in-toto statement
  corral certify verify <record-file> [--pubkey <hex>|--brain <url>] [--allow-unanchored]
                                  independently verify a --out (or report_build) record: the
                                  Ed25519 signature, the ledger's hash chain, and that the
                                  statement is bound to that exact ledger head — requires a
                                  trusted key via --pubkey or --brain (a record's own
                                  embedded public_key is never a trust anchor); prints
                                  "verified" and exits 0, or names the failing check on
                                  stderr and exits non-zero
  corral certify pubkey           print the local signing pubkey (for --pubkey trust anchors)
  corral scorecard [--json]       show the bug-catching scorecard (recall/precision per model×role,
                                  plus a C-PREC column: the test-critic role's execution-checked
                                  precision from criticscore adjudications);
                                  table by default, or the raw cells as indented JSON with --json
  corral models rank [flags]      rank the models that have sat in each seat by corral's OWN recorded
                                  evidence — a DIFFERENT metric per seat: the writer by proven gaps
                                  per survivor attempted, the generator by valid mutants the dev
                                  suite missed per run, the critic by precision against human
                                  adjudication; the goal-deriver is reported as not scored rather
                                  than given an invented number. A model below --min-runs (default 5)
                                  is printed with its real numbers, marked insufficient, and never
                                  preferred. DISCLOSURE; SELECTION ONLY THROUGH --models, AMONG MODELS
                                  THE OPERATOR NAMED ON THAT RUN: this command writes no config,
                                  changes no default and staffs no seat — corral has no default
                                  models.
                                  flags: --db <dsn> (a ledger directory or pushed warehouse
                                  instead of this machine's ledger; unreachable REFUSES, never
                                  falls back)  --source ledger|scorecard (without --db: this
                                  machine's ledger, or the old local bug-catching store)
                                  --seat <role>  --lang <name>  --min-runs n  --json
  corral criticscore list         list execution-checked test-critic findings still awaiting human
                                  adjudication — the local store certify --local writes, or a
                                  running brain's when CORRAL_BRAIN is set
  corral criticscore show <id>    print one finding in full (model, target test, evidence)
  corral criticscore confirm <id> record a human "confirmed" verdict — the finding was real
  corral criticscore refute <id>  record a human "refuted" verdict — the finding was wrong
                                  (confirm/refute permanently override the pool's own auto-adjudication;
                                  this IS the human gate the critic-precision column measures)
  corral matrix list [--json]     show the tests×mutants matrix (swarm slice 5): per-test
                                  execution-proven adequacy against a run's own mutant set, plus a
                                  safe-to-delete candidate list — populated only by runs opted in via
                                  certify --local --matrix (requires CORRAL_BRAIN — no offline mode)
  corral scans list|show [flags]  read the record certify --repo writes — the ledger directory,
                                  one signed entry per scan: list shows recent scans (an id is
                                  the entry's position in the chain, oldest = 1), show <id>
                                  their per-file dispositions — including WHY a proven-gap
                                  count of 0 is 0 (writer failed / test unsound / tried and
                                  missed), which the bare number cannot say. show <id>
                                  --evidence prints the pool's own authored test, kept even
                                  when it proved nothing — that is the case worth reading.
                                  Plain files, no brain, no database:
                                  --ledger <dir> (default $CORRAL_LEDGER, else ./.corral/ledger),
                                  --limit n, --json
  corral verify --ledger <dir>    walk a ledger directory's chain: every entry's hash against its
                                  bytes, every link against its predecessor, every signature
                                  against --pub, else $CORRALAI_LEDGER_PUBKEY, else NOT CHECKED
                                  (never the local certify key); one line per entry,
                                  an edited or removed entry named; unsigned said, never "verified"
  corral ledger append <entry> <dir>
                                  re-link an entry to <dir>'s current head (re-hash, re-sign, place)
                                  — the verb a fetch → append → push loop runs, since a chain is
                                  one writer at a time and a git rebase moves the commit, not the link
  corral ledger retract <dir> <hash> --reason "…"
                                  append an entry retracting an earlier one: the retracted scan stays in
                                  the chain and stops being the record (the view, the prior, the verdict
                                  cache and scans skip it). Deleting it would break the next link
  corral ledger checkpoint <dir>  prune: one genesis naming the head it replaced (hash, count, date)
                                  stands in for everything before it; the verifier says the chain begins there
  corral ledger push <dir> <dsn>  append the directory's record — scans, reviews, adjudications — to a
                                  warehouse or md:<db>, skipping what it already holds by entry hash;
                                  retracted scans left out; source only with --push-source; --dry-run
  corral ledger verify <dir>      the same walk as corral verify --ledger
  corral review --scope <dir> --reviewer-model <m> [--verifier-model <m2>] [--repo <dir>]
                                  a cold model reviews the scope, told to assume the code is wrong;
                                  every REPRODUCED finding's sh script is run against a detached
                                  worktree at HEAD (a script that does not hold demotes the finding,
                                  out loud); the review — opinion, findings, sound list, the
                                  reproductions — is one ledger entry beside the audits. Not a gate.
                                  --verifier-model: a third model, never the reviewer's, tries to
                                  refute every finding by the same rules; a refutation whose script
                                  holds demotes the finding, and is itself on the record.
                                  --attest <path>: the reproductions as a signed in-toto statement,
                                  the opinion bound by its hash; the entry names the statement, and
                                  corral verify --attest <path> --db <ledger dir> cross-checks them
  corral review plan [--repo <dir>] the round planner: scopes reviewed and not, changed since, findings
                                  by outcome, and a proposed next scope — a person names it
  corral review show <dir> <hash> print a review with its adjudications applied
  corral review adjudicate <dir> <hash>#<Rn> --confirm|--refute --reason "…"
                                  a person's verdict on one finding, as its own entry
  corral review recheck <dir> <hash>#<Rn>
                                  re-run a finding's reproduction on HEAD: still, no longer, or could not run
                                  refused when the ledger does not verify, or when this run
                                  holds a key or a root key and cannot check who signed the entry
  corral brief --scope <path> [--changed <base>] [--ledger <dir>] [--json]
                                  the auditor's report: what the record says is still OPEN on
                                  these files, for whoever writes next — the newest scan's
                                  verdict, each fault your tests missed (with the test that
                                  closes a proven gap), each review claim that stands and what
                                  a person ruled; claims that did not hold are counted, not
                                  listed. Reads the ledger only; writes nothing. --changed
                                  <base> takes the files changed since a ref; --max-items
                                  bounds it and names the cut
  corral tests map --repo-dir <dir> [--jail bwrap|container] [--workers N] [--out <file>] -- <test cmd>
                                  the test map certify --repo grades by — which test units execute
                                  which source files — built through the same evidence path with no
                                  model call: sources, units, the ones no unit executes and each unit
                                  that contributed no evidence, with why. --out writes it as JSON
  corral verify --attest <path> [flags]
                                  the checker for a certify --repo --attest statement: verifies
                                  its DSSE signature (against --pub or the local certify key,
                                  reporting who signed either way), and — opted in per flag —
                                  recomputes the pushed warehouse rows' hash from a --db and
                                  confirms a Rekor entry (--rekor-index, or read from --db)
                                  matches the envelope on disk. Prints check marks and one
                                  plain sentence per check; exits 1 only on a real mismatch.
                                  Different from "corral certify verify", which checks a
                                  corral certify BUILD record, a different artifact.
                                  flags: --db <dsn>  --rekor-index <n>  --pub <hex>
  corral ui [flags]              the record in a browser, read-only, loopback by default: the seal
                                  (newest verdict per file), the CHAIN (every entry, its kind, its
                                  signature checked, retractions named) and the REVIEWS — each
                                  finding with its tier, the scripts, the verifier's answer and the
                                  person's verdict. No brain, no writes.
  corral seal [flags]            the repo's CURRENT state as the union of still-valid verdicts,
                                  read from a certify --repo --push warehouse (many audits, one
                                  current state — not one scan's snapshot). Reads corral_seal
                                  (latest kill-rate-bearing row per path), creating the view if
                                  a writer never has. With --repo <dir>: judges each of the
                                  repo's churn x size top-N ("hot") files live (bytes unchanged
                                  since the audit), stale (changed since), never audited,
                                  unreadable, or unknown (the row recorded no validity key) —
                                  and prints "coverage: N of M hot files carry a live verdict",
                                  which counts the live ones only.
                                  Without --repo: the warehouse's latest verdict per path, no
                                  live/stale judgement. Read-only — never writes a row.
                                  flags: --db <dsn> (a ledger directory, a warehouse file or
                                  md:<db>; default $CORRAL_LEDGER, else ./.corral/ledger)
                                  --repo <dir> --top n (default 20) --json
  corral demo [flags]             a complete audit of a tiny project, in ONE command: writes a
                                  small Go package with a five-clause password rule and a test
                                  that checks only two of them, then audits it with the real
                                  certify --local. Needs a Go toolchain (you installed corral
                                  with one) and a provider key — no venv, no database, no
                                  fixtures. The fastest honest answer to "what does this do?"
                                  flags: --writer-model/--mutant-model (required; corral has no
                                         default models) --critic-model --dir
  corral setup [--client <id>]... [--all-detected] [--dry-run] [--yes] [--skill=false]
  corral setup --uninstall [--client <id>]... [--all-detected] [--dry-run] [--yes]
                                  register "corral mcp" as the MCP server "corral" in your coding
                                  agents (claude_code codex gemini_cli cursor opencode antigravity
                                  copilot_cli vscode) through each agent's own commands, and copy
                                  corral's skill where the agent reads skills. Nothing is written
                                  until the plan is printed and approved; --uninstall removes only
                                  what setup added. No default selection: --client, --all-detected,
                                  or pick on a terminal. Exits 0 when every selected agent verified
                                  (or dry run, or nothing to do), 1 declined or unverified, 2 usage.
  corral mcp                     serve corral's findings corpus over stdio MCP, so an editor
                                  or agent can read what past audits found. READ-ONLY and
                                  local: no brain, no writes, no network listener.
  corral doctor [flags] [-- <test cmd>]
                                  check the environment BEFORE paying for a run: does the
                                  sandbox start, is your test command's toolchain reachable
                                  INSIDE it, has every grading seat been given a model (corral
                                  has no defaults) with a credential for it, and does the file
                                  you named have a test corral can pair with. Every check is free — no model is ever called — and
                                  they run in the order an audit would hit them, so the first
                                  FAIL is the first thing to fix. Exits non-zero if any failed.
                                  flags: --code <path> --test <path> (adds the pairing check)
                                         --jail <backend> (default: auto-detect)
                                         --mutant-model/--writer-model/--critic-model <name>
                                  It does NOT check two things that need a real seeded
                                  workspace: whether your suite passes on UNMUTATED code inside
                                  the sandbox (the most common way an audit dies), and whether a
                                  multi-file project needs --repo-dir. Its sandbox and toolchain
                                  checks rehearse a jailed run, so they cannot check certify
                                  --repo --substrate workspace, which builds no sandbox; its seat,
                                  credential and pairing checks apply to that run too. A --code
                                  file in a language the sandbox never runs fails the sandbox or
                                  toolchain check with that language's refusal.
  corral eval [flags]             run the adversarial pool across the versioned eval corpus and
                                  print a soundness report (does the recall metric catch known gaps?)
                                  NEEDS A BRAIN: this is the optional daemon's calibration
                                  harness, not part of an audit. certify and review never
                                  contact one. Its corpus has known defects (a target whose path
                                  escapes the workspace; fixtures that do not implement the same
                                  rule across languages) — treat its numbers as indicative until
                                  those are fixed.
                                  flags: --corpus <path> (default eval/corpus/manifest.json)
                                         --iterations <n> (default 1)   --only <id,id,...>
                                         --brain <url> (or $CORRAL_BRAIN)
                                         --progress <path> (default eval/.eval-progress.json)
  corral --version                print the build version and exit
  corral -h                       print this help and exit

Configuration is entirely environment variables — see CORRALAI_ADDR,
CORRALAI_DB, and the rest of the // Env: block at the top of this binary's
main.go (also reproduced in the generated CLI reference).
`
}

// version is the build's reported version: the -ldflags stamp if any, else the
// module version Go embeds for a `go install` — see buildinfo.Version.
var version = buildinfo.Version(stampedVersion)

// stampedVersion is what -ldflags "-X main.stampedVersion=..." writes. It stays
// "dev" for any build that does not pass it, which includes the one that
// matters most: `go install <module>/cmd/corral@latest`, the install line in
// the README and the one every first-time reader uses. Before this, every such
// user's `corral version` said "dev" and no bug report could name a build.
var stampedVersion = "dev"

func main() {
	// Dispatch known subcommands BEFORE the version/help scan — see
	// subcommand's doc comment for why the order matters (silent-green fix).
	switch subcommand(os.Args[1:]) {
	case "secret":
		if err := runSecret(os.Args[2:], os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "corral secret:", err)
			os.Exit(1)
		}
		return
	case "certify":
		os.Exit(runCertify(os.Args[2:], realRunner{}, mcpPoster{}, realJail{}, loadLocalCertifyKey, os.Stdout, os.Stderr))
	case "control":
		if err := runControl(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "corral control:", err)
			os.Exit(1)
		}
		return
	case "scorecard":
		// -h MUST NOT OPEN A STORE. Both stores below are created lazily by
		// the runs that write them, so a new operator has neither — and
		// `corral scorecard -h` answered them with a DuckDB IO error instead
		// of usage. Asking a command what it does is the one thing that can
		// never require state to already exist.
		//
		// Caught by CI: gen-cli-docs.sh captures each subcommand's real -h,
		// and on a fresh runner the captured "help" was that error. The
		// generated reference is host-dependent exactly when help is.
		if wantsHelp(os.Args[2:]) {
			os.Exit(runScorecard(os.Args[2:], nil, os.Stdout))
		}
		// The bugcatch DuckDB file is single-process: corral.service (the
		// running brain) already holds it read-write, and DuckDB refuses a
		// second concurrent open — even read-only (verified: PID conflict
		// error, not silent success). So whenever a brain is configured,
		// read the scorecard over HTTP from its /api/bugcatch instead of
		// touching the file; only fall back to the local DuckDB file when
		// no brain is configured (the offline/standalone case).
		if brainURL := strings.TrimSpace(os.Getenv("CORRAL_BRAIN")); brainURL != "" {
			token, err := brainToken()
			if err != nil {
				fmt.Fprintln(os.Stderr, "corral scorecard:", err)
				os.Exit(1)
			}
			os.Exit(runScorecard(os.Args[2:], newHTTPScorecardReader(brainURL, token), os.Stdout))
		}
		bugCatchDB, err := statedir.PathForWrite(statedir.BugCatchDB)
		if err != nil {
			fmt.Fprintln(os.Stderr, "corral scorecard:", err)
			os.Exit(1)
		}
		bugCatchStore, err := bugcatch.Open(bugCatchDB)
		if err != nil {
			if strings.Contains(err.Error(), "Conflicting lock is held") {
				fmt.Fprintln(os.Stderr, "corral scorecard: the bugcatch DB is held by the running brain — set CORRAL_BRAIN (and CORRALAI_BRAIN_TOKEN via `corral secret`) to read it over the API, or stop the brain first")
			} else {
				fmt.Fprintln(os.Stderr, "corral scorecard: open bugcatch store:", err)
			}
			os.Exit(1)
		}
		defer bugCatchStore.Close()
		// Best-effort critic join: a nil store just leaves C-PREC empty, which
		// is the pre-existing behavior. Refusing to print a scorecard because
		// the critic file is held elsewhere would trade the whole table for
		// one column.
		localCritic, closeCritic := openCriticStoreBestEffort("corral scorecard", os.Stderr)
		defer closeCritic()
		os.Exit(runScorecard(os.Args[2:], localScorecardReader{store: bugCatchStore, critic: localCritic}, os.Stdout))
	case "models":
		// Read-only disclosure over the stores certify already writes. It
		// opens nothing writable, changes no default, and cannot influence a
		// run — see models_rank.go.
		os.Exit(runModels(os.Args[2:], ".", defaultRankLoader, os.Stdout, os.Stderr))
	case "demo":
		// The two-minute first run: a self-contained project plus the REAL
		// certify --local, so nothing about the environment can spoil a
		// newcomer's first impression of what the tool does.
		os.Exit(runDemo(os.Args[2:], os.Stdout, os.Stderr))
	case "doctor":
		// Fast, BEFORE any spend, and free unless --derive-model is named (one
		// call): see doctor.go for why the checks
		// are ordered the way the audit itself would hit them.
		os.Exit(runDoctor(os.Args[2:], os.Stdout, os.Stderr))
	case "mcp":
		// -h HANGS WITHOUT THIS. The server reads stdio forever, so `corral mcp
		// -h` never returned — the same failure the CLI reference generator was
		// built to catch ("a docs generator cannot capture text a binary
		// refuses to print"), which is why this subcommand had no reference
		// section and no manifest rows until now. Handled before the store is
		// opened, for the same reason as scorecard and criticscore above.
		if wantsHelp(os.Args[2:]) {
			fmt.Print(mcpUsage)
			os.Exit(0)
		}
		// Serve the findings to a coding agent over stdio, read-only, from the
		// same local store `certify --local` writes. See mcp_findings.go for
		// why adjudication is deliberately absent from that surface, and
		// storeFindings for why the store is opened read-only per call rather
		// than held: every agent session runs one of these at once. Path, not
		// PathForWrite: a reader creates no directory.
		criticPath, err := statedir.Path(statedir.CriticScoreDB)
		if err != nil {
			fmt.Fprintln(os.Stderr, "corral mcp:", err)
			os.Exit(1)
		}
		os.Exit(runFindingsMCP(context.Background(), storeFindings{path: criticPath}, os.Stderr))
	case "criticscore":
		// -h must not open a store; see the scorecard case above.
		if verbWantsHelp(os.Args[2:]) {
			os.Exit(runCriticScore(os.Args[2:], nil, nil, os.Stdout, os.Stderr))
		}
		// With CORRAL_BRAIN set, show/confirm/refute go through the brain's
		// ADMIN-gated MCP tools, which need the caller's bearer identity for
		// the isHumanAdmin check and the audit trail. Without one, they run
		// against the local store `certify --local` writes — see
		// localCriticScore for why a single-operator DuckDB file under $HOME
		// does not need that gate to mean something.
		brainURL := strings.TrimSpace(os.Getenv("CORRAL_BRAIN"))
		if brainURL == "" {
			// No brain: fall back to the LOCAL store that `certify --local`
			// now writes. Without this the findings corpus was unreachable for
			// everyone who is not running a daemon — which is everyone the
			// quickstart talks to — and scorecard's C-PREC column could never
			// be filled by them. See localCriticScore's doc comment for why
			// this does not weaken the brain's admin gate.
			criticPath, err := statedir.PathForWrite(statedir.CriticScoreDB)
			if err != nil {
				fmt.Fprintln(os.Stderr, "corral criticscore:", err)
				os.Exit(1)
			}
			cs, err := criticscore.Open(criticPath)
			if err != nil {
				fmt.Fprintf(os.Stderr, "corral criticscore: opening the local critic store: %v\n", err)
				fmt.Fprintln(os.Stderr, "corral criticscore: (or set CORRAL_BRAIN to adjudicate against a running brain instead)")
				os.Exit(1)
			}
			defer func() { _ = cs.Close() }()
			local := localCriticScore{store: cs}
			os.Exit(runCriticScore(os.Args[2:], local, local, os.Stdout, os.Stderr))
		}
		token, err := brainToken()
		if err != nil {
			fmt.Fprintln(os.Stderr, "corral criticscore:", err)
			os.Exit(1)
		}
		os.Exit(runCriticScore(os.Args[2:], newHTTPCriticScoreLister(brainURL, token), mcpCriticScoreAdmin{brainURL: brainURL}, os.Stdout, os.Stderr))
	case "state":
		os.Exit(runState(os.Args[2:], os.Stdout, os.Stderr))
	case "matrix":
		os.Exit(runMatrixCommand(os.Args[2:], os.Getenv, os.Stdout, os.Stderr))
	case "scans":
		// Unlike criticscore/matrix above, this needs NO brain: the record
		// is the ledger directory `certify --repo` writes on this same
		// machine (or the branch it is a worktree of), so the read side is
		// deliberately offline too — plain files, no lock to wait out.
		os.Exit(runScans(os.Args[2:], openScanStore, os.Stdout, os.Stderr))
	case "ui":
		// The same reader `seal` uses, and nothing else — see runUI on why this
		// is not internal/ui. openSealDB only ever SELECTs, so `corral ui -h`
		// needs no store: the help guard above applies here for the same reason
		// it applies to scorecard and criticscore.
		if wantsHelp(os.Args[2:]) {
			os.Exit(runUI(os.Args[2:], func(string) (sealReader, error) { return nil, nil }, os.Stdout, os.Stderr))
		}
		os.Exit(runUI(os.Args[2:], openSealDB, os.Stdout, os.Stderr))
	case "seal":
		// Also fully offline: a `--push` warehouse is any DuckDB the
		// operator owns, and this reader only ever SELECTs from it (and, on
		// a first read, creates corral_seal if a writer never has).
		os.Exit(runSeal(os.Args[2:], openSealDB, os.Stdout, os.Stderr))
	case "eval":
		os.Exit(runEval(os.Args[2:], func(brainURL, corpusVersion string) eval.PoolRunner {
			return mcpPoolRunner{client: mcpAdvClient{}, brainURL: brainURL, corpusVersion: corpusVersion,
				poll: 5 * time.Second, timeout: 15 * time.Minute}
		}, os.Stdout, os.Stderr))
	case "ledger":
		os.Exit(runLedger(os.Args[2:], os.Stdout, os.Stderr))
	case "review":
		os.Exit(runReview(os.Args[2:], os.Stdout, os.Stderr))
	case "setup":
		os.Exit(runSetup(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	case "brief":
		os.Exit(runBrief(os.Args[2:], os.Stdout, os.Stderr))
	case "tests":
		os.Exit(runTests(os.Args[2:], os.Stdout, os.Stderr))
	case "verify":
		// `corral verify` — the checker for a `certify --repo --attest`
		// AUDIT statement (signature + --db warehouse rows + Rekor
		// inclusion). Distinct from `corral certify verify`, which checks
		// a `corral certify` BUILD record — see verify_attest.go's doc.
		os.Exit(runVerifyAttest(os.Args[2:], os.Stdout, os.Stderr))
	}
	if showVersion(os.Args[1:]) {
		printVersion(os.Stdout, os.Stderr)
		return
	}
	if showHelp(os.Args[1:]) {
		fmt.Print(usageText())
		return
	}
	if name := subcommand(os.Args[1:]); name != "" {
		fmt.Fprintf(os.Stderr, "corral: unknown subcommand %q — `corral -h` lists the audit verbs\n", name)
		os.Exit(2)
	}
	// The bare binary used to BE the brain. It is the audit CLI; the daemon
	// is corral-wrangler's, and a unit that still invokes this argv is told
	// where to point (exit 2, never a silent server start). The one unit
	// that ran it this way (corralai's own) was moved first.
	fmt.Fprintln(os.Stderr, "corral: no subcommand. The coordination server is `corral-wrangler serve`; `corral -h` lists the audit verbs.")
	os.Exit(2)
}

// wantsHelp reports whether argv is asking what a command does rather than
// asking it to do something.
//
// It exists because a subcommand that opens its data store before parsing
// answers `-h` with an IO error for anyone who has not run it yet — which is
// everyone, the first time. Help is the one request that must work on a bare
// machine.
func wantsHelp(args []string) bool {
	for _, a := range args {
		switch a {
		case "-h", "--help", "help":
			return true
		}
	}
	return false
}

// verbWantsHelp is true when the verb or the argument right after it is a help
// token. It deliberately does NOT scan every argument: `criticscore confirm X
// --why help` is an adjudication whose reason happens to be the word "help",
// and reading it as a help request exited 0 having adjudicated nothing — a
// silent success on a no-op in a tool that records human verdicts. A leaf
// flag's -h (`list --json -h`) is the flag package's to answer (flagParseExit).
//
// This is the ONE predicate for verb-style commands: criticscore and matrix
// both ask it from their dispatch AND from their run function. They used to
// ask different questions (every argument vs the first), so `matrix list help`
// passed the dispatch guard and then reached the run function with a nil reader.
func verbWantsHelp(args []string) bool {
	n := len(args)
	if n > 2 {
		n = 2
	}
	return wantsHelp(args[:n])
}

// mcpUsage is what `corral mcp -h` prints. The subcommand takes no flags: it
// speaks MCP over stdin/stdout and is configured entirely by where the local
// findings store lives.
const mcpUsage = `corral mcp — serve corral's findings corpus over stdio MCP.

Usage:
  corral mcp

Speaks the Model Context Protocol on stdin/stdout so an editor or agent can
read what past audits found. READ-ONLY and local: no brain, no writes, no
network listener, and no adjudication surface (see mcp_findings.go for why).

Takes no flags. Reads the same local findings store ` + "`corral certify --local`" + ` writes.
`

// runMatrixCommand is the `matrix` dispatch, lifted out of main so a test can
// drive it with a fake environment.
//
// The matrix store is a single-process DuckDB file the running brain already
// holds read-write, and matrix data only exists at all from a brain-run (or a
// --local run's own signed ledger, which this command does not read) — no
// offline mode. Same reasoning as criticscore.
//
// The brain is required LAZILY: runMatrix is handed a reader factory and calls
// it only after the arguments have parsed, so a help request anywhere (the
// verb position, or a leaf `-h` among the flags) is answered with no brain, no
// token and no keystore. The generated CLI reference captures every
// subcommand's real -h, and a help that needs a brain documents the
// missing-brain error instead. A dispatch-time help predicate cannot do this:
// it sees only the first arguments, and `list --json -h` hides -h behind a flag.
func runMatrixCommand(args []string, env func(string) string, stdout, stderr io.Writer) int {
	return runMatrix(args, func() (matrixReader, error) {
		brainURL := strings.TrimSpace(env("CORRAL_BRAIN"))
		if brainURL == "" {
			return nil, errors.New("set CORRAL_BRAIN (and CORRALAI_BRAIN_TOKEN via `corral secret`) — matrix has no offline mode")
		}
		token, err := brainToken()
		if err != nil {
			return nil, err
		}
		return newHTTPMatrixReader(brainURL, token), nil
	}, stdout, stderr)
}

// flagParseExit maps a failed flag.Parse to an exit status. -h makes the flag
// package print usage and return flag.ErrHelp; that is a successful answer to
// a question, not a usage error, so it exits 0. Everything else is a genuine
// misuse and stays 2. One function, because ~25 subcommands each returned a
// literal 2 here and scripts/gen-cli-docs.sh (which refuses any -h that exits
// non-zero) found every one of them.
func flagParseExit(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	return 2
}
