// SPDX-License-Identifier: Elastic-2.0

package creds

import (
	"os"
	"strings"
	"sync"
)

// DeclaredVarsEnv names further environment variables that hold a credential
// for corral's own use, comma-separated: names, never values. It is for a key
// whose variable only the operator knows, such as one an agent seat of their
// own reads; the Action sets it from its model-key-env input. A gateway key a
// model registry names (key_env) needs no entry here: resolving the seats
// declares it.
const DeclaredVarsEnv = "CORRALAI_CREDENTIAL_VARS"

// agentLogins are the variables the built-in agent seats' CLIs read their
// login from. GH_TOKEN and GITHUB_TOKEN, which Copilot's CLI also accepts, are
// deliberately absent: a project's own tests use them on a runner, and an
// operator who logs Copilot in through one can declare it.
var agentLogins = []string{
	"CLAUDE_CODE_OAUTH_TOKEN",
	"ANTHROPIC_AUTH_TOKEN",
	"CODEX_API_KEY",
	"COPILOT_GITHUB_TOKEN",
}

var declared sync.Map // name -> struct{}

// Declare records environment variables this process resolved a credential
// from, so that IsCorralCredential knows them. Empty names are ignored.
func Declare(names ...string) {
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			declared.Store(n, struct{}{})
		}
	}
}

// IsCorralCredential reports whether the named environment variable holds a
// credential corral itself uses, and so must never reach the code under audit.
//
// Derived where it can be. A hand-kept list missed the agent CLIs' logins and
// the ledger's root key (CR-20261214-07), so anything in corral's OWN
// namespace with KEY, TOKEN or SECRET as a word of its name is one, written
// yet or not (CORRALAI_LEDGER_PUBKEY is not: PUBKEY is another word). Outside
// that namespace only exact names count, never a key-like spelling: a
// project's own API key is exactly what its tests need.
func IsCorralCredential(name string) bool {
	for _, list := range [][]string{CanonicalNames, agentLogins, strings.Split(os.Getenv(DeclaredVarsEnv), ",")} {
		for _, n := range list {
			if n = strings.TrimSpace(n); n != "" && n == name {
				return true
			}
		}
	}
	if _, ok := declared.Load(name); ok {
		return true
	}
	if name == "CREDENTIALS_DIRECTORY" { // systemd's, where corral reads its own keys
		return true
	}
	if strings.HasPrefix(name, "CORRALAI_") || strings.HasPrefix(name, "CORRAL_") {
		for _, word := range strings.Split(name, "_") {
			if word == "KEY" || word == "TOKEN" || word == "SECRET" {
				return true
			}
		}
	}
	return false
}
