// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"strings"
	"testing"

	"github.com/pdbethke/corralai/internal/models"
	"github.com/pdbethke/corralai/internal/sandbox"
)

// A registry entry names the variable holding its gateway's key. Resolving the
// run's seats must take that variable out of the audited suite's environment,
// whether or not this run seats that entry.
func TestResolvingSeatsScrubsTheRegistrysKeyVariables(t *testing.T) {
	clearSeatEnv(t)
	t.Setenv("ACME_SEATED_PASS", "zz")
	t.Setenv("ACME_UNSEATED_PASS", "zz")
	t.Setenv(models.EnvInline, `{"a":{"provider":"openai","model":"m","endpoint":"https://gw.example/v1","key_env":"ACME_SEATED_PASS"},
		"b":{"provider":"openai","model":"n","endpoint":"https://gw.example/v1","key_env":"ACME_UNSEATED_PASS"}}`)
	s := &seatPtrs{writer: "a"}
	if _, err := resolveSeats(context.Background(), "test", t.TempDir(), s.flags(), nil); err != nil {
		t.Fatal(err)
	}
	if env := strings.Join(sandbox.ScrubbedEnviron(), "\n"); strings.Contains(env, "ACME_SEATED_PASS=") || strings.Contains(env, "ACME_UNSEATED_PASS=") {
		t.Error("a gateway key the registry names reached the audited suite's environment")
	}
}
