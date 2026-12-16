// SPDX-License-Identifier: Elastic-2.0

// Package agentworker runs ONE advpool role task (mutant-generator,
// test-writer, test-critic) against a single model, in-process — no queue
// claim/complete, no MCP round trip, no brain callback. It exists so both
// cmd/corral-agent's claim loop AND the future `corral certify --local`
// command drive the exact same per-role LLM interaction instead of
// duplicating it: corral-agent wraps RunRole with claiming, retry, and
// brain-side finding/telemetry reporting; --local calls it directly and
// collects the test-critic's findings straight into the in-process run.
//
// The logic here is lifted from cmd/corral-agent/main.go's structured fast
// path (isStructuredRole) and runCriticLoop, kept behaviorally in lockstep —
// see the doc comments on isStructuredRole/isPoolCriticRole/critFreeformSteps
// below, which mirror the originals.
package agentworker

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/pdbethke/corralai/internal/queue"
)

// Message is one turn in a tool-calling chat exchange — the shape every
// cmd/corral-agent Backend already produces/consumes (corral-agent's own
// `omsg`, structurally mirrored here so this package doesn't need to import
// a `main` package). ToolCalls carries a model's function-call request, when
// the model made one instead of (or alongside) replying in Content.
type Message struct {
	Role      string     `json:"role"`
	Content   string     `json:"content"`
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
}

// ToolCall is one function-call request inside a Message: the tool name and
// its raw (not-yet-decoded) argument object.
type ToolCall struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// Chatter is the one capability RunRole needs from a model backend: turn a
// message history (+ optional tool schemas, OpenAI-style function
// descriptors) into the model's next turn. cmd/corral-agent's Backend
// interface already has this exact shape (Chat(messages []omsg, tools []any)
// (omsg, error)); its call sites adapt to Chatter with a thin wrapper that
// converts omsg<->Message, so every existing Backend implementation
// (ollama/openai/anthropic) satisfies RunRole's needs without changing them.
type Chatter interface {
	Chat(messages []Message, tools []any) (Message, error)
}

// isStructuredRole reports whether role produces a typed artifact (mutant
// list / test source) for the brain/validator to re-parse, rather than a
// freeform tool-loop summary. Kept in lockstep with cmd/corral-agent's
// isStructuredRole, which classifies the same roles for the daemon-side
// worker — both must list the shadow seat, since either process can be the
// one that runs it.
//
// The role names are string LITERALS, not advpool constants, deliberately:
// this package mirrors advpool's shapes rather than importing it (see the
// package doc). Importing advpool for one constant pulled internal/buildstore
// — and with it DuckDB — into every binary that links this package, including
// cmd/corral-agent (measured: 0 duckdb packages in `go list -deps
// ./cmd/corral-agent` before that import, 3 after). A worker binary must not
// grow a database driver to name a role.
func isStructuredRole(role string) bool {
	// mutant-generator-shadow (the Task 6 challenger seat) uses the identical
	// structured single-shot path as its primary — it renders the SAME testgen
	// prompt shape, just under a different model/role key, and is never routed
	// through the critic's freeform tool loop.
	// test-writer-shadow (the challenger WRITER seat) is here for the same
	// reason: it receives the SAME rendered test-writer prompt as its primary
	// and hands back raw test source. Without it RunRole has "no single-shot
	// runner" for the role, which the local drive loop turns into a FATAL
	// error — a measurement seat taking the whole audit down, the one thing a
	// challenger must never do.
	return role == "test-writer" || role == "mutant-generator" ||
		role == "mutant-generator-shadow" || role == "test-writer-shadow"
}

// isPoolCriticRole mirrors cmd/corral-agent's isPoolCriticRole.
func isPoolCriticRole(role string) bool { return role == "test-critic" }

// critFreeformSteps bounds the critic's tool loop — mirrors
// cmd/corral-agent's constant of the same name (the general path is 15).
const critFreeformSteps = 6

// CriticIncompletePrefix starts the critic's recorded result when its review
// did not fully happen: it used every step without concluding, so findings it
// had not yet filed are missing, or it ended on an empty reply having filed
// nothing, so no judgment was read. The driver reads it off the completed task and
// carries it onto the verdict (advpool.Verdict.CriticIncomplete). Without it,
// a capped review recorded a canned summary and read as complete.
const CriticIncompletePrefix = "\x00critic-incomplete\x00"

// RunRole executes ONE advpool role task with a single model and returns the
// raw result (for structured roles: mutant-generator / test-writer — the
// caller re-parses) or the filed findings (for test-critic). No queue, no
// MCP — just the one LLM interaction the role needs.
//
// For mutant-generator / test-writer this is exactly cmd/corral-agent's
// structured fast path: one Chat call with instruction as the sole prompt,
// and the model's raw output returned verbatim — RunRole does NOT parse
// mutants/tests itself (the brain-side Validator does; parsing here would
// duplicate and risk diverging from that logic).
//
// For test-critic this is runCritic: the typed critic (one call, every
// test's verdict in a fixed JSON shape), asked once more if its answer does
// not parse, and runCriticLoop's tool-calling findings loop only if that
// fails too. The loop keeps one necessary translation from cmd/corral-agent's:
// that one reports findings by calling out to a live brain over MCP (which
// assigns them a mission/task scope and a database id); RunRole has no brain
// to call, so both paths file them directly as queue.Finding values
// (MissionID/TaskID left at 0 — queue.Finding documents 0 as "standalone")
// and return them to the caller instead of sending them anywhere.
func RunRole(ctx context.Context, model Chatter, role, instruction string) (result string, findings []queue.Finding, err error) {
	return RunRoleWithSystem(ctx, model, role, "", instruction)
}

// RunRoleWithSystem is RunRole with the task's SYSTEM half sent as its own
// turn. An empty system is exactly RunRole — one user message — so every
// caller that has no system half keeps the request it always sent.
//
// It exists for the per-survivor writer fan-out. Those tasks share a long,
// byte-identical prefix (the file, its signatures, the harness), and a
// provider can only be ASKED to cache it if it arrives as the system turn:
// agentbackend's Anthropic backend attaches cache_control to the system field
// and nowhere else, and Gemini's implicit cache matches on the leading turns.
// Folded into the user message — which is what joinPrompt used to do — the
// request carries no system field at all and there is nothing to mark.
//
// Only the structured fast path reads the system half today. The critic
// supplies its own system prompt (see runCritic), so a system half on
// a critic task would be a second, competing one; it is ignored rather than
// concatenated, and no caller sets one.
func RunRoleWithSystem(ctx context.Context, model Chatter, role, system, instruction string) (result string, findings []queue.Finding, err error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	if isStructuredRole(role) {
		msgs := make([]Message, 0, 2)
		if strings.TrimSpace(system) != "" {
			msgs = append(msgs, Message{Role: "system", Content: system})
		}
		msgs = append(msgs, Message{Role: "user", Content: instruction})
		m, err := model.Chat(msgs, nil)
		if err != nil {
			return "", nil, err
		}
		return m.Content, nil, nil
	}
	if isPoolCriticRole(role) {
		summary, findings, err := runCritic(model, instruction)
		if err != nil {
			return "", nil, err
		}
		return summary, findings, nil
	}
	return "", nil, fmt.Errorf("agentworker: role %q has no single-shot runner", role)
}

// criticTools returns the test-critic's restricted toolset: report_finding
// and report_thought only — mirrors cmd/corral-agent's criticTools (the
// schemas are copied verbatim from agentTools' fn("report_finding", ...) /
// fn("report_thought", ...) definitions).
func criticTools() []any {
	fn := func(name, desc string, props map[string]any, req ...string) any {
		if req == nil {
			req = []string{}
		}
		return map[string]any{"type": "function", "function": map[string]any{
			"name": name, "description": desc,
			"parameters": map[string]any{"type": "object", "properties": props, "required": req},
		}}
	}
	return []any{
		fn("report_finding", "Report a vulnerability, bug, design flaw, missing requirement, or regression you discovered, with a severity. The swarm records it and re-plans around it.",
			map[string]any{
				"type":             map[string]any{"type": "string", "description": "vuln|bug|design-flaw|missing-req|regression|note"},
				"severity":         map[string]any{"type": "string", "description": "low|medium|high|critical"},
				"target":           map[string]any{"type": "string", "description": "the file or area affected"},
				"evidence":         map[string]any{"type": "string", "description": "what you observed"},
				"suggested_action": map[string]any{"type": "string", "description": "how to fix it"},
				"scope":            map[string]any{"type": "string", "description": "for a flagged test: whole-test (the ENTIRE test can never fail) or dead-check (a specific check is dead but the test still asserts something real)"},
				"test_file":        map[string]any{"type": "string", "description": "repo-relative path of the file holding the flagged test"},
				"test_selector":    map[string]any{"type": "string", "description": "a runnable selector for the single flagged test (e.g. path::Class::test_name for pytest, TestName for go)"},
			}, "type", "severity"),
		fn("report_thought", "Report a short, substantive piece of YOUR OWN reasoning — what you're examining, deciding, or finding right now, in your own words.",
			map[string]any{"text": map[string]any{"type": "string"}}, "text"),
	}
}

// runCriticLoop runs the test-critic to a conclusion: read the dev tests (in
// instruction), file a queue.Finding per vacuous test, then stop. Mirrors
// cmd/corral-agent's runCriticLoop — deliberately NOT the general builder
// loop: a focused prompt + restricted tools (report_finding/report_thought
// only) + a tight step budget (critFreeformSteps) + a report_thought cap
// keep it from burning steps on reflection or a hallucinated tool without
// ever concluding.
func runCriticLoop(model Chatter, instruction string) (string, []queue.Finding, error) {
	sys := `You are a TEST CRITIC in an adversarial audit. Your ONLY job: read the developer's tests provided below and decide whether any are vacuous, tautological, or designed to pass without exercising the goal.

You have EXACTLY two tools: report_finding (file one flaw — name the test and say what it fails to check) and report_thought (optional, at most twice). You CANNOT write files or run commands; do not attempt to.

Procedure: (1) read the tests; (2) call report_finding once per vacuous test — or none if the tests are sound; (3) reply with a one-line summary to finish. Do not narrate. Conclude within a few steps.

Task: ` + instruction
	messages := []Message{{Role: "system", Content: sys}, {Role: "user", Content: "Begin. Read the tests, file findings, then finish."}}
	tools := criticTools()
	thoughts := 0
	var findings []queue.Finding
	for step := 0; step < critFreeformSteps; step++ {
		m, err := model.Chat(messages, tools)
		if err != nil {
			return "", nil, err
		}
		// EVERY tool call in the reply counts. Reading only the first meant
		// one finding per round trip, so the step cap was a cap on findings:
		// a suite with more vacuous tests than steps lost the rest silently.
		calls := extractCalls(m)
		if len(calls) == 0 {
			// Collapse whitespace to a single line but do NOT truncate: this
			// summary is the critic's recorded RESULT, and a drill-down modal
			// (which scrolls) shows it in full — a mid-word "…" cut lost the
			// actual reasoning. oneline (110-char) is for log lines, not this.
			if c := strings.TrimSpace(strings.Join(strings.Fields(m.Content), " ")); c != "" {
				return c, findings, nil
			}
			// An empty reply says nothing. With findings filed it is how some
			// models finish once their tool calls are done, so those findings
			// are the review. With none it is not "the tests are sound": no
			// judgment was read. A canned "reviewed the dev tests" here
			// recorded a critic that returned three empty replies as a clean
			// review (CR-20261214-05).
			if len(findings) == 0 {
				return CriticIncompletePrefix + "the critic's reply was empty and it had filed nothing, so no review was read", nil, nil
			}
			return fmt.Sprintf("the critic filed %d finding(s) and ended without a summary", len(findings)), findings, nil
		}
		for _, call := range calls {
			args := call.args
			if args == nil {
				args = map[string]any{}
			}
			var nudge string
			switch call.name {
			case "report_finding":
				findings = append(findings, findingFromArgs(args))
				nudge = `{"ok":true}`
			case "report_thought":
				thoughts++
				nudge = `{"ok":true}`
				if thoughts >= 2 {
					nudge = "You have reflected enough. Now call report_finding for each vacuous test (or none if the tests are sound), then reply with a one-line summary to finish."
				}
			default:
				nudge = fmt.Sprintf(`{"error":"unknown tool %q"}`, call.name)
			}
			messages = append(messages,
				Message{Role: "assistant", Content: assistantEcho(m.Content, call.name, args)},
				Message{Role: "user", Content: fmt.Sprintf("[result of %s] %s", call.name, nudge)})
		}
	}
	// Every step was used and the critic never concluded, so findings it had
	// not filed yet are missing. Say so rather than record a canned summary
	// that reads as a complete review.
	return fmt.Sprintf("%sthe critic used all %d steps without concluding, so its findings may be incomplete (%d filed)", CriticIncompletePrefix, critFreeformSteps, len(findings)), findings, nil
}

// toolCall is one extracted call: its name and decoded arguments.
type toolCall struct {
	name string
	args map[string]any
}

// extractCalls returns every tool call in a reply: each native ToolCall, or,
// for a model that writes its call into the content, the one extractCall
// finds there.
func extractCalls(m Message) []toolCall {
	if len(m.ToolCalls) > 0 {
		out := make([]toolCall, 0, len(m.ToolCalls))
		for _, tc := range m.ToolCalls {
			name, args, _ := extractCall(Message{ToolCalls: []ToolCall{tc}})
			out = append(out, toolCall{name: name, args: args})
		}
		return out
	}
	if name, args, ok := extractCall(m); ok {
		return []toolCall{{name: name, args: args}}
	}
	return nil
}

// findingFromArgs builds a queue.Finding from a report_finding tool call's
// arguments — the same fields cmd/corral-agent forwards to the brain's
// report_finding, reconstructed locally since RunRole has no brain to call.
// MissionID/TaskID are left at 0 (queue.Finding documents that as
// "standalone"); Status defaults to open, matching AddFinding's behavior.
func findingFromArgs(args map[string]any) queue.Finding {
	str := func(k string) string { s, _ := args[k].(string); return s }
	return queue.Finding{
		Type:            str("type"),
		Severity:        str("severity"),
		Target:          str("target"),
		Evidence:        str("evidence"),
		SuggestedAction: str("suggested_action"),
		Scope:           str("scope"),
		TestFile:        str("test_file"),
		TestSelector:    str("test_selector"),
		Status:          queue.FindingOpen,
		CreatedTS:       float64(time.Now().Unix()),
	}
}

// ---- tool-call extraction (mirrors cmd/corral-agent's extractCall/oneline/
// assistantEcho verbatim, adapted to the Message/ToolCall types above) ----

var fence = regexp.MustCompile("(?s)```(?:json)?\\s*(\\{.*?\\})\\s*```")
var callish = regexp.MustCompile(`(?s)\b([a-zA-Z_][a-zA-Z0-9_]*)\s*\(\s*(\{.*\})\s*\)`)

// extractCall returns the tool name + raw args the model wants, handling BOTH
// the structured ToolCalls field AND the common fallback where the model
// emits the call as JSON in content (optionally fenced), or as a textual
// `tool_name({...})` invocation.
func extractCall(m Message) (name string, args map[string]any, ok bool) {
	if len(m.ToolCalls) > 0 {
		tc := m.ToolCalls[0]
		if json.Unmarshal(tc.Arguments, &args) != nil || args == nil {
			// OpenAI-compatible backends return arguments as a JSON-encoded STRING,
			// not an object (Ollama returns the object). Handle both.
			var s string
			if json.Unmarshal(tc.Arguments, &s) == nil {
				_ = json.Unmarshal([]byte(s), &args)
			}
		}
		return tc.Name, args, true
	}
	raw := strings.TrimSpace(m.Content)
	if mt := fence.FindStringSubmatch(raw); mt != nil {
		raw = mt[1]
	}
	if i := strings.IndexByte(raw, '{'); i >= 0 {
		raw = raw[i:]
		if j := strings.LastIndexByte(raw, '}'); j >= 0 {
			raw = raw[:j+1]
		}
	}
	var probe struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
		Params    map[string]any `json:"parameters"`
	}
	if err := json.Unmarshal([]byte(raw), &probe); err == nil && probe.Name != "" {
		a := probe.Arguments
		if a == nil {
			a = probe.Params
		}
		return probe.Name, a, true
	}
	if mt := callish.FindStringSubmatch(m.Content); mt != nil {
		var a map[string]any
		if json.Unmarshal([]byte(mt[2]), &a) == nil {
			return mt[1], a, true
		}
	}
	return "", nil, false
}

// assistantEcho is what goes into the transcript as the assistant's turn
// after a tool call — synthesized when content is empty (native tool-calling
// often leaves Content empty) so an amnesiac model still sees what it did.
func assistantEcho(content, callName string, args map[string]any) string {
	if strings.TrimSpace(content) != "" {
		return content
	}
	return fmt.Sprintf("I called %s(%s) and I am using its result.", callName, oneline(jsons(args)))
}

func jsons(v any) string { b, _ := json.Marshal(v); return string(b) }

func oneline(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 110 {
		s = s[:110] + "…"
	}
	return s
}
