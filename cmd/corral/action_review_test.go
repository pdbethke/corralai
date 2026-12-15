// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/pdbethke/corralai/internal/creds"
)

// reviewInvocations runs the Run step with a stub corral that appends every
// invocation's argv (NUL-delimited, one line per call) to a log, and returns
// the argv of each `review` call, the combined output plus the step summary,
// and the step's error.
func reviewInvocations(t *testing.T, tmp string, extraEnv ...string) (reviews [][]string, out string, runErr error) {
	t.Helper()
	all := filepath.Join(tmp, "all.log")
	summary := filepath.Join(tmp, "summary.md")
	_ = os.Remove(all) // one log per invocation of the step, even in a reused tmp
	_ = os.Remove(summary)
	tail := "printf '%s\\0' \"$@\" >> \"" + all + "\"; printf '\\n' >> \"" + all + "\"\n" +
		"case \"$1\" in review) echo \"review of $4: findings: 1 reproduced\"; exit \"${STUB_REVIEW_EXIT:-0}\";; esac\n" +
		"echo 'audit report'\n"
	runStep := findStepContaining(t, loadActionYAML(t), "corral \"${args[@]}\"")
	env := append([]string{"GITHUB_STEP_SUMMARY=" + summary, "LEDGER_DIR=", "REVIEW_SCOPE=", "REVIEW_MAX_SCOPES=", "REVIEW_FAIL_ON=", "VERIFIER_MODEL=", "REVIEWER_MODEL="}, extraEnv...)
	o, err, _ := runRunCorralStepWithStub(t, runStep, tmp, "go test ./...", tail, env...)
	b, _ := os.ReadFile(all)
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		line = strings.TrimSuffix(line, "\x00")
		if line == "" {
			continue
		}
		argv := strings.Split(line, "\x00")
		if argv[0] == "review" {
			reviews = append(reviews, argv)
		}
	}
	sb, _ := os.ReadFile(summary)
	return reviews, string(o) + "\n" + string(sb), err
}

// TestActionReviewRunsOnTheChange: with reviewer-model set, the step runs
// `corral review` after the audit — one review per changed top-level
// directory when review-scope is empty, with the ledger and the gate the
// inputs name — mirrors each review into the step summary, and the step's
// status is the review's when the audit passed.
func TestActionReviewRunsOnTheChange(t *testing.T) {
	tmp := t.TempDir()
	// An explicit scope, a verifier, a ledger, the default gate.
	reviews, out, err := reviewInvocations(t, tmp, "REVIEWER_MODEL=gemini-3.6-flash", "VERIFIER_MODEL=claude-haiku-4-5", "REVIEW_SCOPE=internal/x", "LEDGER_DIR=ledger")
	if err != nil {
		t.Fatalf("step failed: %v\n%s", err, out)
	}
	if len(reviews) != 1 {
		t.Fatalf("one review for an explicit scope, got %d\n%s", len(reviews), out)
	}
	got := strings.Join(reviews[0], " ")
	for _, want := range []string{"--scope internal/x", "--reviewer-model gemini-3.6-flash", "--verifier-model claude-haiku-4-5", "--ledger ledger", "--fail-on reproduced"} {
		if !strings.Contains(got, want) {
			t.Errorf("review argv lacks %q: %s", want, got)
		}
	}
	if !strings.Contains(out, "## Corral — review of internal/x") || !strings.Contains(out, "## Corral — adversarial test audit") {
		t.Errorf("both reports must reach the step summary:\n%s", out)
	}

	// review-fail-on never: no gate flag; no ledger: --no-ledger.
	reviews, out, err = reviewInvocations(t, t.TempDir(), "REVIEWER_MODEL=gemini-3.6-flash", "REVIEW_SCOPE=pkg", "REVIEW_FAIL_ON=never")
	if err != nil || len(reviews) != 1 || strings.Contains(strings.Join(reviews[0], " "), "--fail-on") || !strings.Contains(strings.Join(reviews[0], " "), "--no-ledger") {
		t.Fatalf("never → no --fail-on; no ledger → --no-ledger: %v %v\n%s", reviews, err, out)
	}

	// The review's status is the step's when the audit passed.
	_, out, err = reviewInvocations(t, t.TempDir(), "REVIEWER_MODEL=gemini-3.6-flash", "REVIEW_SCOPE=pkg", "STUB_REVIEW_EXIT=3")
	if err == nil {
		t.Fatalf("a review that exits 3 must fail the step:\n%s", out)
	}

	// An agent seat reaches corral like any other seat: the Action keeps no
	// list of seat names. Whether the CLI is installed and logged in is
	// corral's to say (ForSeat refuses a missing binary up front), which also
	// serves a self-hosted runner and an operator-defined agent.
	for _, seat := range []string{"claude-code:claude-sonnet-5", "codex", "antigravity", "my-own-agent"} {
		reviews, out, err = reviewInvocations(t, t.TempDir(), "REVIEWER_MODEL="+seat, "REVIEW_SCOPE=pkg")
		if err != nil || len(reviews) != 1 || !strings.Contains(strings.Join(reviews[0], " "), "--reviewer-model "+seat) {
			t.Fatalf("seat %s must be handed to corral review: reviews=%v err=%v\n%s", seat, reviews, err, out)
		}
	}

	// Empty scope: the change itself. A workspace with a base commit and a
	// head that touches two directories and a root file → two reviews,
	// the root file not counted as the whole repository.
	tmp = t.TempDir()
	ws := filepath.Join(tmp, "workspace")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	mustGit(t, ws, "init", "-q")
	mustWrite(t, filepath.Join(ws, "internal", "x", "a.go"), "package x\n")
	mustGit(t, ws, "add", ".")
	mustGit(t, ws, "commit", "-q", "-m", "base", "--no-gpg-sign")
	base := strings.TrimSpace(mustGit(t, ws, "rev-parse", "HEAD"))
	mustWrite(t, filepath.Join(ws, "internal", "x", "a.go"), "package x // changed\n")
	mustWrite(t, filepath.Join(ws, "cmd", "y", "main.go"), "package main\n")
	mustWrite(t, filepath.Join(ws, "README.md"), "hi\n")
	mustGit(t, ws, "add", ".")
	mustGit(t, ws, "commit", "-q", "-m", "change", "--no-gpg-sign")
	reviews, out, err = reviewInvocations(t, tmp, "REVIEWER_MODEL=gemini-3.6-flash", "DIFF_BASE="+base)
	if err != nil {
		t.Fatalf("step failed: %v\n%s", err, out)
	}
	var scopes []string
	for _, r := range reviews {
		for i, a := range r {
			if a == "--scope" {
				scopes = append(scopes, r[i+1])
			}
		}
	}
	sort.Strings(scopes)
	if strings.Join(scopes, ",") != "cmd,internal" {
		t.Fatalf("the change's top-level directories, root files not counted beside them: %v\n%s", scopes, out)
	}
	// Only a root file changed → the whole repository, once.
	mustWrite(t, filepath.Join(ws, "README.md"), "hi again\n")
	mustGit(t, ws, "add", ".")
	mustGit(t, ws, "commit", "-q", "-m", "root only", "--no-gpg-sign")
	base = strings.TrimSpace(mustGit(t, ws, "rev-parse", "HEAD~1"))
	reviews, out, err = reviewInvocations(t, tmp, "REVIEWER_MODEL=gemini-3.6-flash", "DIFF_BASE="+base)
	if err != nil || len(reviews) != 1 || !strings.Contains(strings.Join(reviews[0], " "), "--scope .") {
		t.Fatalf("a root-only change is the whole repository, once: %v %v\n%s", reviews, err, out)
	}
	// Too many directories → refused, asking for a scope.
	first := strings.TrimSpace(mustGit(t, ws, "rev-list", "--max-parents=0", "HEAD"))
	_, out, err = reviewInvocations(t, tmp, "REVIEWER_MODEL=gemini-3.6-flash", "DIFF_BASE="+first, "REVIEW_MAX_SCOPES=1")
	if err == nil || !strings.Contains(out, "review-max-scopes") {
		t.Fatalf("more directories than review-max-scopes must refuse by name: %v\n%s", err, out)
	}
}

// The review step names no seat. A hand-kept list of agent names refused two
// built-ins and missed the third and every operator-defined agent: a rule at
// one door. corral's own resolver is the one place that decides.
func TestActionKeepsNoSeatNameList(t *testing.T) {
	runStep := findStepContaining(t, loadActionYAML(t), "corral \"${args[@]}\"")
	for _, name := range []string{"claude-code", "codex", "antigravity"} {
		if strings.Contains(runStep.Run, name) {
			t.Errorf("the Run step names the seat %q; the Action must not keep a list of seats", name)
		}
	}
}

// An agent seat's login can reach a runner as a secret: each token input is
// exported under the variable its CLI reads, only when it is set — an empty
// input must not blank a credential the runner already carries.
func TestActionPassesAgentTokensThroughOnlyWhenSet(t *testing.T) {
	a := loadActionYAML(t)
	runStep := findStepContaining(t, a, "certify --repo")
	for input, envName := range map[string]string{
		"claude-code-oauth-token": "CLAUDE_CODE_OAUTH_TOKEN",
		"codex-api-key":           "CODEX_API_KEY",
	} {
		if _, ok := a.Inputs[input]; !ok {
			t.Errorf("action.yml lacks the %q input", input)
			continue
		}
		in := envName + "_IN"
		dump := func(tmp string) string { return "env > \"" + filepath.Join(tmp, "env.log") + "\"\n" }

		tmp := t.TempDir()
		out, err, _ := runRunCorralStepWithStub(t, runStep, tmp, "true", dump(tmp), in+"=tok-"+input)
		b, _ := os.ReadFile(filepath.Join(tmp, "env.log"))
		if err != nil || !strings.Contains(string(b), envName+"=tok-"+input+"\n") {
			t.Errorf("%s set: want %s exported (err %v)\n%s", input, envName, err, out)
		}
		if strings.Contains(string(out), "tok-"+input) {
			t.Errorf("%s: the token value reached the log", input)
		}

		tmp = t.TempDir()
		out, err, _ = runRunCorralStepWithStub(t, runStep, tmp, "true", dump(tmp), in+"=", envName+"=runner-own")
		b, _ = os.ReadFile(filepath.Join(tmp, "env.log"))
		if err != nil || !strings.Contains(string(b), envName+"=runner-own\n") {
			t.Errorf("%s empty: the runner's own %s must survive untouched (err %v)\n%s", input, envName, err, out)
		}
	}
}

// The Marketplace and the Action UI show an input's description, not the
// docs: an untested input must say so there too.
func TestActionTokenInputsSayTheyHaveNotRunOnARunner(t *testing.T) {
	a := loadActionYAML(t)
	for _, in := range []string{"claude-code-oauth-token", "codex-api-key"} {
		if !strings.Contains(a.Inputs[in].Description, "Not yet run on a runner") {
			t.Errorf("%s's description lacks the not-yet-run label: %q", in, a.Inputs[in].Description)
		}
	}
}

// 130 is an operator's interrupt. The step must fail on it exactly as on 1,
// for the audit and for the review.
func TestActionFailsTheStepOnAnInterruptedRun(t *testing.T) {
	runStep := findStepContaining(t, loadActionYAML(t), "certify --repo")
	out, err, _ := runRunCorralStepWithStub(t, runStep, t.TempDir(), "true", stubPrintingReport("interrupted\n", 130))
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 130 {
		t.Fatalf("an interrupted audit must fail the step with 130, got %v\n%s", err, out)
	}
	_, out2, err := reviewInvocations(t, t.TempDir(), "REVIEWER_MODEL=gemini-3.6-flash", "REVIEW_SCOPE=pkg", "STUB_REVIEW_EXIT=130")
	if !errors.As(err, &ee) || ee.ExitCode() != 130 {
		t.Fatalf("an interrupted review must fail the step with 130, got %v\n%s", err, out2)
	}
}

// Each key input reaches the step under a second name (ANTHROPIC_KEY_IN,
// MODEL_KEY, …). corral's children inherit the step's environment, and the
// suite's scrub knows the names corral reads, not these, so the step must drop
// them once the keys are exported (CR-20261214-07). Derived from action.yml:
// every step variable fed by an input whose name says key or token.
func TestActionLeavesNoSecondCopyOfAKeyInTheEnvironment(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "action.yml"))
	if err != nil {
		t.Fatal(err)
	}
	runStep := findStepContaining(t, loadActionYAML(t), "certify --repo")
	var copies []string
	for _, m := range regexp.MustCompile(`(?m)^\s+(\w+): \$\{\{ inputs\.([\w-]*(?:key|token)[\w-]*) \}\}$`).FindAllStringSubmatch(string(b), -1) {
		// motherduck_token is the name corral reads, scrubbed by name;
		// max-tokens and model-key-env hold no secret.
		if m[2] == "max-tokens" || m[2] == "model-key-env" || m[1] == "motherduck_token" {
			continue
		}
		copies = append(copies, m[1])
	}
	if len(copies) < 6 {
		t.Fatalf("found only %v; the pattern no longer reads action.yml", copies)
	}
	tmp := t.TempDir()
	extra := []string{"MODEL_KEY_ENV=ACME_GATEWAY_PASS"}
	for _, n := range copies {
		extra = append(extra, n+"=zz-"+n)
	}
	envLog := filepath.Join(tmp, "env.log")
	out, runErr, _ := runRunCorralStepWithStub(t, runStep, tmp, "true", "env > \""+envLog+"\"\n", extra...)
	if runErr != nil {
		t.Fatalf("step failed: %v\n%s", runErr, out)
	}
	got, _ := os.ReadFile(envLog)
	env := "\n" + string(got)
	for _, n := range copies {
		if strings.Contains(env, "\n"+n+"=") {
			t.Errorf("corral was started with %s still set: a second copy of a key, under a name the suite's scrub does not know", n)
		}
	}
	for _, want := range []string{"\nANTHROPIC_API_KEY=zz-ANTHROPIC_KEY_IN\n", "\nACME_GATEWAY_PASS=zz-MODEL_KEY\n", "\n" + creds.DeclaredVarsEnv + "=ACME_GATEWAY_PASS\n"} {
		if !strings.Contains(env, want) {
			t.Errorf("corral was started without %q", strings.TrimSpace(want))
		}
	}
}
