// SPDX-License-Identifier: Elastic-2.0

package agentbackend

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/pdbethke/corralai/internal/clip"
	"github.com/pdbethke/corralai/internal/seatrecord"
)

// Agentic seats: a coding agent as the reviewer or the verifier. The seat
// is an AGENT DEFINITION — a command line, run in a disposable worktree at
// the commit with the brief on stdin; what it prints (or writes to `{out}`)
// is the reply. It reads the tree itself — no byte cap — and it hands back
// scripts; corral runs them. This is what the five cold reviews of corral
// were, by hand: a coding agent handed a checkout and told to break it.
//
// Three agents are defined here because we have run them; ANY agent is
// defined the same way by the operator, in the environment:
//
//	CORRALAI_AGENT_<NAME>="<command line>"
//	CORRALAI_AGENT_<NAME>_WIRE=claude-json | codex-jsonl | text   (optional; default text)
//
// with NAME the seat name upper-cased (`-` → `_`), and these words
// substituted: `{dir}` the worktree, `{out}` a file the agent may write its
// reply to, `{model}` the pinned model (`<name>:<model>` — required when
// the word is present, refused when it is absent), and `{model:FLAG}`
// which becomes `FLAG <model>` when pinned and nothing otherwise, and
// `{tools:FLAG}`, which becomes `FLAG <a,b,c>` for the tools the caller
// grants (SeatOptions.Tools) and `FLAG ""` — no tools — when it grants none.
// The wire (agentwire.go) is how corral reads the reply, the token usage and
// a response schema; a definition the operator writes is read as plain text
// unless it declares a wire, because corral cannot know what it prints.
// Corral does not confine what the command does; the definition is the
// operator's, and the record carries it — verbatim, in SeatTools, the signed
// verdict and review's ReviewerTool. So a definition must never carry a
// credential: reference an environment variable the CLI reads instead.
//
// The command inherits corral's environment, less the run's GitHub Actions
// identity (sandbox.CIIdentityTokens, removed in agentCommand): the CLI
// needs PATH, HOME and its own token variables. The cost is that a
// vendor API key exported for corral's API seats reaches the CLI too, and a
// CLI that prefers an API key over its subscription login will bill it.
var builtinAgents = map[string]builtinAgent{
	// The certify form is COLD: no settings sources (the operator's
	// CLAUDE.md, memory, hooks), no MCP servers, no slash commands or skills,
	// no session file, and no tools unless the caller names them. Unflagged,
	// a one-word call carried 108,740 input tokens of the operator's own
	// configuration; this form measured 620 at fixture capture (testdata/agentwire/README.md; TestBuiltinSeatsStartCold holds the current figure).
	// `--bare` would be leaner still but refuses subscription (OAuth) auth,
	// which is the point of an agent seat. --system-prompt REPLACES Claude
	// Code's default system prompt (2,972 tokens without it): corral's role
	// prompt arrives as the message, and the seat needs nothing else.
	"claude-code": {
		def:         `claude -p --output-format json --setting-sources "" --strict-mcp-config --disable-slash-commands --no-session-persistence --system-prompt "Follow the instructions in the user's message exactly." {tools:--tools} {model:--model}`,
		wire:        "claude-json",
		maker:       "anthropic",
		binary:      "claude",
		coldCeiling: 5000,
	},
	// codex's input for a one-line prompt is its own agent prompt (~14.7k
	// tokens at fixture capture, mostly cached; TestBuiltinSeatsStartCold
	// holds the current figure). The measured machine had no codex AGENTS.md,
	// so that run could not show whether codex would have loaded one;
	// --ignore-user-config and --ignore-rules make sure it does not, and
	// --ephemeral keeps no session.
	//
	// It has no tool switch: --sandbox read-only is its only confinement, in
	// every verb. That stops writes, not reads — its shell can still READ the
	// host filesystem outside {dir}. A certify prompt carries the audited
	// source, which could carry instructions aimed at the seat.
	"codex": {
		def:         "codex exec --json --ignore-user-config --ignore-rules --sandbox read-only --ephemeral --skip-git-repo-check -C {dir} -o {out} {model:-m} -",
		wire:        "codex-jsonl",
		maker:       "openai",
		binary:      "codex",
		coldCeiling: 20000,
	},
	// antigravity (`agy`) takes its prompt as a FLAG VALUE, not on stdin, so
	// the brief is read in by a shell wrapper; the model pin rides through
	// "$@" because {model:FLAG} is only substituted as a whole word.
	//
	// --dangerously-skip-permissions is load-bearing for review and weaker
	// than the two seats above, which are read-only (--tools Read,Grep,Glob;
	// --sandbox read-only). Headless agy auto-DENIES every tool permission it
	// cannot prompt for, so without it a review seat cannot read the tree and
	// returns an empty reply. It runs in a disposable worktree and nothing it
	// does itself reaches the record — only the scripts it hands back, which
	// corral runs. Stated here rather than left to be discovered.
	//
	// agy has no tool switch, so {tools:tools} is not passed to it: the
	// wrapper reads only whether the caller granted ANY tool ($2 non-empty)
	// and adds the flag then. A certify seat is granted none — its prompt
	// carries the code — so it runs without the flag, and the auto-deny is
	// its confinement. Run in certify 2026-10-17: the denial holds, and a call
	// whose model reached for a tool exits 0 with an empty reply and a stderr
	// line naming the denied permission, which Chat carries on its error.
	//
	// Its JSON mode has not been measured, so it is a text wire (unmetered)
	// and has no cold ceiling yet (spec open question 2).
	"antigravity": {
		def:    `sh -c 'skip=; [ -n "$2" ] && skip=--dangerously-skip-permissions; shift 2; exec agy --output-format text --sandbox $skip --print-timeout 15m "$@" -p="$(cat)"' sh {tools:tools} {model:--model}`,
		wire:   "text",
		maker:  "google",
		binary: "agy",
	},
	// GitHub Copilot's CLI (`copilot`), on a Copilot subscription. It reads
	// the brief on stdin under -s (silent: the reply alone).
	//
	// Cold, measured 2026-11-25 on Copilot CLI 1.0.115: by default it loads
	// the operator's ~/.copilot (user MCP servers, skills, plugins), its
	// built-in MCP servers and AGENTS.md from the working directory (a
	// planted AGENTS.md changed its reply). COPILOT_HOME pointed at a fresh
	// directory inside {dir}, --no-custom-instructions and
	// --disable-builtin-mcps left none of them loaded. The login is not kept
	// in COPILOT_HOME: an empty one, with no token in the environment, still
	// authenticated.
	// --no-auto-update keeps the CLI version the record names.
	//
	// No tools: its read tools (glob, view) ran without asking even with an
	// empty --available-tools, so the definition names a tool that does not
	// exist (`none`), which leaves the model none. A certify seat needs none
	// (its prompt carries the code). A model that reaches for one prints the
	// call as text instead of an answer (seen with a prompt that asked for a
	// tool), rather than reading the host. review, whose seats read the tree,
	// has not been run on it, and {tools} is not passed.
	//
	// It REQUIRES a pin (`copilot:<model>`; a bare `copilot` is refused when
	// the seat is built, before any spend) and declares no maker: unpinned,
	// Copilot's Auto routing picks the model (Microsoft's mai-code-2-flash for
	// a short prompt, measured), so no one vendor is true of the CLI, and a
	// maker of "github" would make Copilot running Claude look like a second
	// vendor beside a Claude writer. A pinned model's vendor comes from its
	// name, or is unknown and said so. Its JSON output
	// reports premium requests rather than tokens and has no wire here, so
	// it is a text wire (not metered) with no cold ceiling.
	"copilot": {
		def:    "env COPILOT_HOME={dir}/.copilot-home copilot -s --no-custom-instructions --disable-builtin-mcps --no-auto-update --available-tools=none --model {model}",
		wire:   "text",
		binary: "copilot",
	},
}

// builtinAgent is one agent corral has run and therefore defines itself.
type builtinAgent struct {
	def string // the command line, placeholders intact
	// wire names how the reply, usage and a schema travel (agentWires).
	wire string
	// maker is the vendor of the models the CLI runs when it is not pinned.
	maker string
	// binary is the CLI the definition actually runs. It is data because a
	// definition may wrap the CLI in a shell (antigravity), where the first
	// word of the command line is the shell and says nothing about whether
	// the CLI is installed.
	binary string
	// coldCeiling is the input-token ceiling a one-line prompt must stay
	// under for the seat to count as cold; 0 = not yet measured.
	coldCeiling int
}

// agentEnvPrefix is where the operator's own agent definitions live.
const agentEnvPrefix = "CORRALAI_AGENT_"

// agentWireSuffix marks the variable that declares an operator agent's
// wire. A key ending in it is never itself an agent definition, so an agent
// cannot be named `<anything>-wire`.
const agentWireSuffix = "_WIRE"

// agentEnvKey is the variable that defines the seat called name.
func agentEnvKey(name string) string {
	return agentEnvPrefix + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
}

// agentDefinition is the command line for a seat name: a built-in, or the
// operator's, which wins over a built-in of the same name.
func agentDefinition(name string) (def string, builtin, ok bool) {
	key := agentEnvKey(name)
	if strings.HasSuffix(key, agentWireSuffix) {
		return "", false, false
	}
	if name != "" && !strings.ContainsAny(name, " \t/") {
		if v, set := os.LookupEnv(key); set && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), false, true
		}
	}
	if b, isBuiltin := builtinAgents[name]; isBuiltin {
		return b.def, true, true
	}
	return "", false, false
}

// agentWireFor is the wire a defined seat speaks: what its _WIRE variable
// declares, else the built-in's own when the definition IS the built-in's,
// else text. An operator who redefines a built-in's command line gets text,
// because their command need not print what the built-in's CLI prints.
func agentWireFor(name string, builtin bool) (string, agentWire, error) {
	key := AgentWireKey(name)
	wireName := "text"
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		wireName = v
	} else if builtin {
		wireName = builtinAgents[name].wire
	}
	w, ok := agentWires[wireName]
	if !ok {
		return "", nil, fmt.Errorf("agent %s: %s=%q names no wire (want one of %s)", name, key, wireName, strings.Join(wireNames(), ", "))
	}
	return wireName, w, nil
}

// Note: an Ollama tag such as `codex:latest` reads as the codex agent seat
// pinned to the model "latest" — the first word wins, so a local model whose
// name collides with a defined agent must be renamed or the agent undefined.
//
// AgentSeat splits "claude-code:claude-sonnet-5" into agent name and
// model; ok is false for an API model name (a spec whose first word names
// no agent).
//
// The agent name is case-insensitive and returned lower-cased: its variable
// is upper-cased anyway (agentEnvKey), so `MINE` and `mine` are one seat and
// must compare as one (SameSeat).
func AgentSeat(spec string) (name, model string, ok bool) {
	name, model, _ = strings.Cut(strings.TrimSpace(spec), ":")
	name = strings.ToLower(strings.TrimSpace(name))
	if _, _, defined := agentDefinition(name); !defined {
		return "", "", false
	}
	return name, strings.TrimSpace(model), true
}

// SeatModelOf is the model a seat spec resolves to for the decorrelation
// rule: an API seat is its own name; an agentic seat pinned to a model is
// that model; an unpinned agentic seat is the agent.
func SeatModelOf(spec string) string {
	if name, model, ok := AgentSeat(spec); ok {
		if model == "" {
			return name
		}
		return model
	}
	return strings.TrimSpace(spec)
}

// SameSeat is the decorrelation comparison, the ONE both doors use: certify's
// CheckDecorrelation (critic vs writer) and review's verifier vs reviewer.
// It compares SeatModelOf without regard to case. Agent names are
// case-insensitive by construction; for a model name, folding case can only
// refuse a pair a case-sensitive endpoint would have told apart, which is the
// safe direction for a rule whose failure is a model grading its own work.
// The two doors used to differ (== against EqualFold), so `MINE` against
// `mine` was refused by review and let through by certify.
//
// It also compares the model's own name, without the route in front of it
// (routeless): under a pinned gateway a seat keeps the gateway's id,
// `anthropic/claude-sonnet-5`, where the vendor's own route records
// `claude-sonnet-5`, so the same model reached as `claude-code:claude-sonnet-5`
// passed as another and graded its own work (CR-20261214-16). The cost is the
// same safe direction as the case rule: two different models that two
// publishers gave one name (`a/llama-3`, `b/llama-3`) are refused as one.
func SameSeat(a, b string) bool {
	return strings.EqualFold(routeless(SeatModelOf(a)), routeless(SeatModelOf(b)))
}

// routeless is a model's name without what says how it is reached: the words
// before its last slash, a vendor (`anthropic/`), a gateway's publisher
// (`meta-llama/`) or a registry path (`hf.co/user/`).
func routeless(model string) string {
	return model[strings.LastIndexByte(model, '/')+1:]
}

// SeatNamesAModel reports whether spec identifies an actual MODEL, or only
// the tool that ran one. An API seat is its own model name. An agentic seat
// is one only when pinned (`agent:model`); unpinned, the CLI chooses its own
// model and corral is not told which, so the record must not claim to know.
//
// This is deliberately NOT SeatModelOf's question. That one asks "what does
// the decorrelation rule compare", and answering "the agent" is right there —
// two unpinned claude-code seats ARE correlated. This one asks "may a
// per-model analysis use this row", where the same answer is a no.
func SeatNamesAModel(spec string) bool {
	if _, model, ok := AgentSeat(spec); ok {
		return model != ""
	}
	return strings.TrimSpace(spec) != ""
}

// SeatTool is what sat in a seat besides its model, for the record: the
// agent's version (AgentVersion) for an agent seat, "" for an API seat. It
// is the ONE helper both verbs call — review's ReviewerTool/VerifierTool and
// certify's Verdict.SeatTools — so the two records cannot describe the same
// seat two ways.
func SeatTool(spec string) string {
	name, _, ok := AgentSeat(spec)
	if !ok {
		return ""
	}
	return AgentVersion(name)
}

// RecordedSeatNamesAModel is SeatNamesAModel for a seat that was RECORDED:
// it reads the record — the spec and the tool beside it — and never the
// environment (the same reason RecordedVendorOf exists). The rule itself is
// seatrecord.RecordedSeatNamesAModel, kept there so a browser-safe reader can
// apply it; this wrapper keeps the backends' callers where they were.
func RecordedSeatNamesAModel(spec, tool string) bool {
	return seatrecord.RecordedSeatNamesAModel(spec, tool)
}

// agentBackend runs the agent's command once per Chat.
type agentBackend struct {
	name, model, dir string
	argv             []string // the definition, split; placeholders intact
	wire             agentWire
	tools            []string // what {tools:FLAG} grants; nil = none
	timeout          time.Duration
}

// AgentVersion is what the agent's binary prints for --version, for the
// record: an agent's row in models rank is a tool AND a version AND a
// model. An operator-defined agent's record also carries its definition,
// since that is what sat in the seat.
func AgentVersion(name string) string {
	def, builtin, ok := agentDefinition(name)
	if !ok {
		return ""
	}
	argv, err := splitWords(def)
	if err != nil || len(argv) == 0 {
		return ""
	}
	// The binary probed is the CLI's, never a wrapper's: putting a wrapper's
	// version on the record would make a signed entry name the wrong thing
	// as the seat. A built-in declares its CLI (binary), whatever its
	// definition starts with (copilot's starts with env, antigravity's with
	// sh). An operator definition's CLI is its first word after an `env`
	// and its NAME=value assignments; when that is a shell, which a seat
	// must use when its CLI takes the brief as a flag value rather than on
	// stdin, the CLI cannot be found from the words, so no version is
	// reported rather than a wrong one, and the definition speaks.
	probe := ""
	if builtin {
		probe = builtinAgents[name].binary
	} else if w := afterEnv(argv); len(w) > 0 && !isShell(w[0]) {
		probe = w[0]
	}
	version := ""
	if probe != "" {
		ctx, cancel := context.WithTimeout(context.Background(), agentVersionTimeout)
		defer cancel()
		var out bytes.Buffer
		cmd := agentCommand(ctx, []string{probe, "--version"})
		cmd.Stdout = &out
		if err := runAgent(cmd); err == nil {
			version = strings.TrimSpace(strings.SplitN(out.String(), "\n", 2)[0])
		}
	}
	if builtin && version != "" {
		return version
	}
	return strings.TrimSpace(version + " [" + def + "]")
}

// agentVersionTimeout bounds the --version probe: it is provenance for the
// record, and an agent that hangs on it must not hang the run. A var so a
// test can shorten it.
var agentVersionTimeout = 10 * time.Second

// ErrBinaryNotChecked is AgentBinary's answer for an operator definition that
// wraps its CLI in a shell: the CLI is inside a script corral does not parse,
// so it cannot say whether it is installed, and says so rather than looking
// at the shell and reporting that.
var ErrBinaryNotChecked = errors.New("binary not checked (shell-wrapped definition)")

// AgentBinary checks, without running anything, that the agent's CLI can be
// found. ForSeat runs it on every agent seat it resolves — so every verb
// refuses a missing CLI before any jail, store or spend — and `doctor` reports
// it. A built-in definition names its real binary (builtinAgent.binary); an
// operator's own definition is checked by its first word, unless that word is
// a shell, in which case ErrBinaryNotChecked, which is NOT a refusal. A
// binary that is not found is ErrSeatEnvironment: the seat's setup failed,
// not a model.
func AgentBinary(name string) error {
	def, builtin, ok := agentDefinition(name)
	if !ok {
		return fmt.Errorf("agent %q is not defined (define it as %s=\"<command line>\")", name, agentEnvKey(name))
	}
	prog := ""
	if builtin {
		prog = builtinAgents[name].binary
	}
	if prog == "" {
		argv, err := splitWords(def)
		if err != nil || len(argv) == 0 {
			return fmt.Errorf("agent %s: its definition %q does not parse", name, def)
		}
		if isShell(argv[0]) {
			return ErrBinaryNotChecked
		}
		prog = argv[0]
	}
	if _, err := exec.LookPath(prog); err != nil {
		return fmt.Errorf("agent seat %s: binary %q not found (%w): %v", name, prog, ErrSeatEnvironment, err)
	}
	return nil
}

// isShell reports whether a definition's first word is a shell rather than
// the agent itself, so its --version is not mistaken for the seat's.
// afterEnv is argv without a leading `env` and the NAME=value assignments
// after it: the command env runs. argv unchanged when it does not start
// with env. An env option (`env -i …`) is left in place, so a definition
// using one is probed by that word and names no CLI version rather than a
// guessed one.
func afterEnv(argv []string) []string {
	if len(argv) == 0 || filepath.Base(argv[0]) != "env" {
		return argv
	}
	i := 1
	for i < len(argv) && strings.Contains(argv[i], "=") && !strings.HasPrefix(argv[i], "-") {
		i++
	}
	return argv[i:]
}

func isShell(prog string) bool {
	switch filepath.Base(prog) {
	case "sh", "bash", "zsh", "dash", "ksh", "fish":
		return true
	}
	return false
}

// expandAgentArgv substitutes the placeholders. A bare {model} with no
// pinned model, or a pinned model with no {model} word to carry it, is a
// refusal by name — corral never guesses what an agent runs.
//
// A pin that starts with `-` is refused too: {model:--model} would hand it to
// the CLI as a flag of its own (`claude-code:--dangerously-skip-permissions`).
func expandAgentArgv(name string, argv []string, model, dir, out string, tools []string) ([]string, error) {
	if strings.HasPrefix(model, "-") {
		return nil, fmt.Errorf("agent %s: the pin %q starts with '-', so it would reach the CLI as a flag, not a model — pin a model name", name, model)
	}
	carries := false
	var expanded []string
	for _, w := range argv {
		switch {
		case w == "{model}":
			carries = true
			if model == "" {
				return nil, fmt.Errorf("agent %s takes a model ({model} in its definition) — pin one as %s:<model>", name, name)
			}
			expanded = append(expanded, model)
		case strings.HasPrefix(w, "{model:") && strings.HasSuffix(w, "}"):
			carries = true
			if model != "" {
				expanded = append(expanded, w[len("{model:"):len(w)-1], model)
			}
		case strings.HasPrefix(w, "{tools:") && strings.HasSuffix(w, "}"):
			// Always the flag, so "no tools" is SAID: a CLI left to its own
			// default would hand the seat every tool it has.
			expanded = append(expanded, w[len("{tools:"):len(w)-1], strings.Join(tools, ","))
		default:
			expanded = append(expanded, strings.NewReplacer("{dir}", dir, "{out}", out).Replace(w))
		}
	}
	if model != "" && !carries {
		return nil, fmt.Errorf("agent %s takes no model (no {model} in its definition) — %s:%s pins one it cannot carry", name, name, model)
	}
	if len(expanded) == 0 {
		return nil, fmt.Errorf("agent %s has an empty definition", name)
	}
	return expanded, nil
}

// Chat runs the agent once. The wire supplies the schema flag (when the
// caller asked for constrained output — found by splitFormat, exactly as the
// API backends find it) and reads the reply and usage back. A failure the
// CLI REPORTS (an error record, a missing binary) is ErrSeatEnvironment; any
// other failure is a plain error naming the seat. Neither is ever content.
func (a agentBackend) Chat(messages []Message, tools []any) (Message, error) {
	var prompt strings.Builder
	for _, m := range messages {
		if prompt.Len() > 0 {
			prompt.WriteString("\n\n")
		}
		prompt.WriteString(m.Content)
	}
	_, format := splitFormat(tools)
	// The call's own scratch — {out} and any schema file — kept apart from
	// the seat's directory, which a certify seat sees empty.
	scratch, err := os.MkdirTemp("", "corral-agent-*")
	if err != nil {
		return Message{}, err
	}
	defer os.RemoveAll(scratch)
	outFile := filepath.Join(scratch, "out.txt")
	if err := os.WriteFile(outFile, nil, 0o600); err != nil {
		return Message{}, err
	}
	dir := a.dir
	if dir == "" {
		d, err := os.MkdirTemp("", "corral-seat-*")
		if err != nil {
			return Message{}, err
		}
		defer os.RemoveAll(d)
		dir = d
	}
	argv, err := expandAgentArgv(a.name, a.argv, a.model, dir, outFile, a.tools)
	if err != nil {
		return Message{}, err
	}
	extra, err := a.wire.args(format, scratch)
	if err != nil {
		return Message{}, fmt.Errorf("%s: %w", a.name, err)
	}
	argv = withWireArgs(argv, extra)
	ctx, cancel := context.WithTimeout(context.Background(), a.timeout)
	defer cancel()
	cmd := agentCommand(ctx, argv)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(prompt.String())
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := runAgent(cmd)
	if errors.Is(runErr, ErrInterrupted) {
		// Killed before it could report usage: it ran, and is not metered —
		// never a measured zero.
		return Message{Usage: Usage{Unmetered: true}}, fmt.Errorf("%s: %w", a.name, runErr)
	}
	if errors.Is(runErr, exec.ErrNotFound) || errors.Is(runErr, os.ErrNotExist) {
		return Message{}, fmt.Errorf("%s: %w: %v", a.name, ErrSeatEnvironment, runErr)
	}
	out, _ := os.ReadFile(outFile) // #nosec G304 -- our own temp file
	content, u, metered, perr := a.wire.parse(stdout.Bytes(), out)
	// Carried on the reply, success or failure: a call the wire could not
	// meter ran all the same, and a meter that saw zeros without this flag
	// would record a measured free call.
	u.Unmetered = !metered
	if runErr != nil {
		tail := clip.Tail(strings.TrimSpace(stderr.String()), 800)
		if errors.Is(perr, ErrSeatEnvironment) {
			return Message{Usage: u}, fmt.Errorf("%s: %w (%v): %s", a.name, perr, runErr, tail)
		}
		return Message{Usage: u}, fmt.Errorf("%s: %v: %s", a.name, runErr, tail)
	}
	if perr != nil {
		// A CLI that exited 0 with no usable reply usually said why on
		// stderr (antigravity names the tool it auto-denied); carry it.
		if tail := clip.Tail(strings.TrimSpace(stderr.String()), 800); tail != "" {
			return Message{Usage: u}, fmt.Errorf("%s: %w: %s", a.name, perr, tail)
		}
		return Message{Usage: u}, fmt.Errorf("%s: %w", a.name, perr)
	}
	return Message{Role: "assistant", Content: content, Usage: u}, nil
}

// withWireArgs places a wire's extra flags: before a trailing `-` (the
// stdin marker, which must stay last), else at the end.
func withWireArgs(argv, extra []string) []string {
	if len(extra) == 0 {
		return argv
	}
	if n := len(argv); n > 1 && argv[n-1] == "-" {
		return slices.Concat(argv[:n-1], extra, []string{"-"})
	}
	return slices.Concat(argv, extra)
}

// newAgentSeat is the backend for an agentic seat in dir ("" = a fresh empty
// directory per call), or nil, false for an API seat. A definition that does
// not split, or that cannot carry the pin, is an error by name.
func newAgentSeat(spec string, opt SeatOptions) (Backend, bool, error) {
	dir, timeout := opt.Dir, opt.Timeout
	name, model, ok := AgentSeat(spec)
	if !ok {
		return nil, false, nil
	}
	def, builtin, _ := agentDefinition(name)
	argv, err := splitWords(def)
	if err != nil {
		return nil, true, fmt.Errorf("agent %s: %v in its definition %q", name, err, def)
	}
	// The CLI must be installed. Checked HERE, where every verb resolves a
	// seat, so a missing binary refuses the run before any jail, store or
	// spend instead of surfacing mid-run as a failed writer. A definition
	// corral cannot check (shell-wrapped) proceeds; doctor says "not checked".
	if err := AgentBinary(name); err != nil && !errors.Is(err, ErrBinaryNotChecked) {
		return nil, true, err
	}
	if _, err := expandAgentArgv(name, argv, model, dir, "out", opt.Tools); err != nil {
		return nil, true, err
	}
	_, wire, err := agentWireFor(name, builtin)
	if err != nil {
		return nil, true, err
	}
	if dir != "" {
		dir = filepath.Clean(dir)
	}
	if timeout <= 0 {
		timeout = defaultSeatTimeout
	}
	return agentBackend{name: name, model: model, dir: dir, argv: argv, wire: wire, tools: opt.Tools, timeout: timeout}, true, nil
}

// Metered reports whether b reports the token usage of its calls, which is
// what a --max-tokens cap needs before it can bound a seat. An API backend is
// taken to: its wire has a usage block, and an endpoint that leaves it out is
// only found out by its first reply (TokenBudget.Settle, which then stops the
// capped run). An agent seat does exactly when its WIRE carries usage: the
// same agent name is metered on claude-json or codex-jsonl and not on text,
// so the wire answers, never the agent's name.
func Metered(b Backend) bool {
	if a, ok := b.(agentBackend); ok {
		return a.wire.reportsUsage()
	}
	return true
}

// AgentWireKey is the variable that declares the agent NAME's wire, for an
// error that tells the operator where to change it.
func AgentWireKey(name string) string {
	return agentEnvKey(name) + agentWireSuffix
}

// defaultSeatTimeout bounds one agent call when the caller names none.
const defaultSeatTimeout = 15 * time.Minute

// SeatOptions are how a caller places an agent seat. They mean nothing to an
// API seat.
type SeatOptions struct {
	Dir     string        // the agent's working tree; "" = a fresh empty temp dir per call, removed after
	Timeout time.Duration // per call; 0 = 15m
	// Tools are what a definition's {tools:FLAG} grants the agent; nil =
	// none. A certify seat's prompt carries the code and needs none;
	// review grants read-only tools because its seat reads the tree.
	Tools []string
}

// ForSeat builds a seat from a spec that is either an agent seat (`codex`,
// `claude-code:claude-sonnet-5`, any CORRALAI_AGENT_<NAME>) or a hosted model
// in the explicit vendor/model form (`anthropic/claude-sonnet-5`). An agent
// seat is driven as a CLI; a vendor/model spec goes to ForVendor, so a model
// whose key is missing returns the actionable credential error and is never
// quietly re-served by something else (certify's up-front credential check
// relies on that).
//
// Anything else is REFUSED, a bare cloud name included. ForSeat used to route
// claude-/gemini-/gpt- names by their prefix, which is how a local gpt-oss:20b
// came to be sent toward OpenAI; whether a name is hosted, local, or behind a
// gateway is a declaration the seat resolver reads, never a guess from the
// spelling.
//
// An agent seat does not implement ModelSwitcher: it is one tool and one
// model, and WithModel would silently change what sat in the seat.
func ForSeat(spec string, opt SeatOptions) (Backend, error) {
	if b, isAgent, err := newAgentSeat(spec, opt); isAgent {
		if err != nil {
			return nil, err
		}
		return b, nil
	}
	if vendor, model, ok := SplitVendorModel(spec); ok {
		return ForVendor(vendor, model)
	}
	return nil, fmt.Errorf("agentbackend: %q is neither an agent seat nor a hosted model in vendor/model form (%s) — corral does not infer a vendor from a model's name", spec, vendorForms())
}

// vendorForms is "anthropic/<model>, google/<model>, openai/<model>", for
// refusals that teach the form.
func vendorForms() string {
	forms := make([]string, len(HostedVendors))
	for i, v := range HostedVendors {
		forms[i] = v + "/<model>"
	}
	return strings.Join(forms, ", ")
}

// DefinedAgents lists the seat names an operator can use right now — the
// built-ins and everything CORRALAI_AGENT_* defines — for help and errors.
func DefinedAgents() []string {
	seen := map[string]bool{}
	for n := range builtinAgents {
		seen[n] = true
	}
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, agentEnvPrefix) && !strings.HasSuffix(k, agentWireSuffix) && strings.TrimSpace(v) != "" {
			seen[strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(k, agentEnvPrefix), "_", "-"))] = true
		}
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// splitWords splits a command line the way a POSIX shell would split
// words: whitespace separates, single quotes are literal, double quotes
// and backslashes escape. No expansion — the definition is argv, not a
// script; an agent that needs a pipeline gets a wrapper script.
func splitWords(s string) ([]string, error) {
	var words []string
	var cur strings.Builder
	inWord, single, double := false, false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case single:
			if c == '\'' {
				single = false
			} else {
				cur.WriteByte(c)
			}
		case c == '\\' && !single:
			if i+1 >= len(s) {
				return nil, fmt.Errorf("trailing backslash")
			}
			i++
			cur.WriteByte(s[i])
			inWord = true
		case double:
			if c == '"' {
				double = false
			} else {
				cur.WriteByte(c)
			}
		case c == '\'':
			single, inWord = true, true
		case c == '"':
			double, inWord = true, true
		case c == ' ' || c == '\t' || c == '\n':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteByte(c)
			inWord = true
		}
	}
	if single || double {
		return nil, fmt.Errorf("unterminated quote")
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words, nil
}
