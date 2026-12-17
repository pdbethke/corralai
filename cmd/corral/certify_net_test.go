// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// netJail records whether the check was given the network.
type netJail struct {
	exit int
	net  *bool
}

func (j netJail) Run(_ context.Context, _, _ string, net bool, _ time.Duration) (int, []byte, time.Duration, error) {
	*j.net = net
	return j.exit, []byte("out\n"), time.Second, nil
}

// The README promises a jail with the network off unless it is asked for, and
// this verb gave its check the network unasked (CR-20261214-11). A check that
// fails without it may have failed for that reason alone, so the run says so;
// one that passes, or that had the network, has nothing to be told.
func TestCertifyGivesTheCheckNoNetworkUnlessAsked(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	const hint = "had no network"
	for _, c := range []struct {
		name     string
		flags    []string
		exit     int
		wantNet  bool
		wantHint bool
	}{
		{"nothing said, check passes", nil, 0, false, false},
		{"nothing said, check fails", nil, 1, false, true},
		{"--net, check fails", []string{"--net"}, 1, true, false},
		{"--net=false still means off", []string{"--net=false"}, 0, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("CORRAL_BRAIN", "")
			got := !c.wantNet
			var out, errb bytes.Buffer
			args := append([]string{"HEAD", "--out", filepath.Join(t.TempDir(), "r.json")}, c.flags...)
			args = append(args, "--", "true")
			code := runCertify(args, realRunner{}, nil, netJail{exit: c.exit, net: &got},
				func() (ed25519.PrivateKey, error) { return priv, nil }, &out, &errb)
			if code != c.exit {
				t.Fatalf("exit %d, want the check's own %d\n%s", code, c.exit, errb.String())
			}
			if got != c.wantNet {
				t.Errorf("the check was given network=%v, want %v", got, c.wantNet)
			}
			if has := strings.Contains(errb.String(), hint) && strings.Contains(errb.String(), "--net"); has != c.wantHint {
				t.Errorf("hint printed=%v, want %v; stderr:\n%s", has, c.wantHint, errb.String())
			}
		})
	}
}
