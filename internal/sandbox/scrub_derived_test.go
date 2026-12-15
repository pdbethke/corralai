// SPDX-License-Identifier: Elastic-2.0

package sandbox

import (
	"strings"
	"testing"

	"github.com/pdbethke/corralai/internal/creds"
)

func scrubbedHas(name string) bool {
	for _, kv := range ScrubbedEnviron() {
		if strings.HasPrefix(kv, name+"=") {
			return true
		}
	}
	return false
}

// The agent CLIs' logins and corral's own signing keys reached the audited
// suite: the drop set was a list of provider keys (CR-20261214-07).
func TestScrubbedEnvironDropsAgentLoginsAndSigningKeys(t *testing.T) {
	for _, n := range []string{
		"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_AUTH_TOKEN", "CODEX_API_KEY", "COPILOT_GITHUB_TOKEN",
		"CORRALAI_LEDGER_ROOT_KEY", "CORRALAI_CERTIFY_KEY", "CORRALAI_CERTIFY_KEY_FILE",
		"CORRALAI_RELEASE_KEY", "CORRALAI_GIT_TOKEN", "CORRALAI_EMBED_KEY",
		"CORRALAI_DELEGATION_SECRET", "CORRALAI_MOTHERDUCK_TOKEN",
		"CORRALAI_A_KEY_NOBODY_HAS_WRITTEN_YET", // the rule is the namespace, not a list
		"CREDENTIALS_DIRECTORY",
	} {
		t.Setenv(n, "zz")
		if scrubbedHas(n) {
			t.Errorf("%s reached the audited suite's environment", n)
		}
	}
	// Public keys and settings in corral's namespace are not credentials, and
	// key-shaped names outside it are the project's own.
	for _, n := range []string{"CORRALAI_LEDGER_PUBKEY", "CORRALAI_TYPESCRIPT_NODE_MODULES", "STRIPE_API_KEY", "GITHUB_TOKEN", "MONKEY"} {
		t.Setenv(n, "zz")
		if !scrubbedHas(n) {
			t.Errorf("%s was dropped; the suite needs its own environment", n)
		}
	}
}

// A gateway's key lives in a variable of the operator's choosing, so no list
// can name it: whoever resolves one declares it.
func TestScrubbedEnvironDropsADeclaredCredential(t *testing.T) {
	const n = "ACME_GATEWAY_PASS_FOR_SCRUB_TEST"
	t.Setenv(n, "zz")
	if !scrubbedHas(n) {
		t.Fatal("dropped before anything declared it, so this test proves nothing")
	}
	creds.Declare(n)
	if scrubbedHas(n) {
		t.Error("a declared credential reached the audited suite")
	}
}

// The same declaration from outside the process: how the Action passes on the
// name in its model-key-env input.
func TestScrubbedEnvironDropsCredentialsNamedInTheEnvironment(t *testing.T) {
	t.Setenv("ACME_ONE", "zz")
	t.Setenv("ACME_TWO", "zz")
	t.Setenv("ACME_THREE", "zz")
	t.Setenv(creds.DeclaredVarsEnv, "ACME_ONE, ACME_TWO")
	if scrubbedHas("ACME_ONE") || scrubbedHas("ACME_TWO") || !scrubbedHas("ACME_THREE") {
		t.Errorf("%s was not honoured exactly", creds.DeclaredVarsEnv)
	}
}
