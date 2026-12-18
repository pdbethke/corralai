// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"strings"
	"testing"
	"time"
)

// calledJail records whether a check was ever handed to the jail.
type calledJail struct{ called *bool }

func (j calledJail) Run(context.Context, string, string, bool, time.Duration) (int, []byte, time.Duration, error) {
	*j.called = true
	return 0, nil, 0, nil
}

// `corral -h` said `corral certify --brain` was the jailed verb above it "and
// also" a post to a brain. It is not: with a brain the check runs directly in
// the current checkout, on the host, with the operator's network and
// environment, and <ref> and --net are not read. The first test pins what the
// code does, so the second can hold the help to it.
func TestCertifyWithABrainRunsTheCheckOnTheHostAndNeverInTheJail(t *testing.T) {
	jailed := false
	run := &fakeRunner{}
	post := &fakePoster{result: stubResult()}
	var out, errb bytes.Buffer
	code := runCertify([]string{"--brain", "http://brain.invalid", "--net", "--", "true"}, run, post,
		calledJail{called: &jailed},
		func() (ed25519.PrivateKey, error) { t.Fatal("the local key was asked for"); return nil, nil }, &out, &errb)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, errb.String())
	}
	if jailed {
		t.Error("the check was handed to the jail; the help below would then be wrong the other way")
	}
	if strings.Join(run.ranArgv, " ") != "true" {
		t.Errorf("the check was not run on the host: ran %q", run.ranArgv)
	}
	if !post.called {
		t.Error("nothing was posted to the brain")
	}
}

func TestUsageSaysCertifyWithABrainRunsTheCheckWithNoJail(t *testing.T) {
	help := usageText()
	const head = "corral certify --brain <url>"
	i := strings.Index(help, head)
	if i < 0 {
		t.Fatalf("usage has no %q entry", head)
	}
	entry := help[i+len(head):]
	if j := strings.Index(entry, "\n  corral "); j >= 0 {
		entry = entry[:j]
	}
	entry = strings.Join(strings.Fields(entry), " ")
	if strings.Contains(entry, "same as above") {
		t.Errorf("the --brain entry still says it is the jailed verb above it:\n%s", entry)
	}
	for _, want := range []string{"no jail", "current checkout", "$CORRAL_BRAIN", "<ref> and --net are not used"} {
		if !strings.Contains(entry, want) {
			t.Errorf("the --brain entry does not say %q:\n%s", want, entry)
		}
	}
}
