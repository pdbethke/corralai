// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"strings"
	"testing"
)

// TestAnUnrecognisedModelBackendIsRefusedNotIgnored: MODEL_BACKEND pins where
// every seat goes, and only its exact spellings were matched. A value the
// switch did not know (OpenRouter, open-router, lmstudio) routed nothing and
// said nothing, so a seat the operator believed pinned to a gateway went to
// the vendor its name gives instead, with the audited source
// (CR-20261214-25). corral-agent's door (agentbackend.FromEnv) already
// refuses an unrecognised value; this door now does too.
func TestAnUnrecognisedModelBackendIsRefusedNotIgnored(t *testing.T) {
	for _, pin := range []string{"OpenRouter", "open-router", "lmstudio", "Ollama"} {
		t.Run(pin, func(t *testing.T) {
			clearSeatEnv(t)
			t.Setenv("MODEL_BACKEND", pin)
			s := &seatPtrs{writer: "anthropic/claude-sonnet-5"}
			set, err := resolveSeats(context.Background(), "test", t.TempDir(), s.flags(), nil)
			if err == nil {
				t.Fatalf("MODEL_BACKEND=%s resolved the seat as %+v, with no word about the pin", pin, set)
			}
			for _, want := range []string{"MODEL_BACKEND", pin, "ollama", "openrouter"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal %q does not name %q", err, want)
				}
			}
		})
	}
}
