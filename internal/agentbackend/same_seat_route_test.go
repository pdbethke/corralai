// SPDX-License-Identifier: Elastic-2.0

package agentbackend

import "testing"

// TestOneModelOnTwoRoutesIsOneSeat: under a pinned gateway
// (MODEL_BACKEND=openrouter) a seat keeps the gateway's own id for the
// model, `anthropic/claude-sonnet-5`, where without the gateway it is
// rewritten to `claude-sonnet-5`. The decorrelation rule compared that text,
// so the same model as an agent seat, `claude-code:claude-sonnet-5`, passed
// as a different one and graded its own work (CR-20261214-16). A model is
// the same model whichever route reaches it.
func TestOneModelOnTwoRoutesIsOneSeat(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"anthropic/claude-sonnet-5", "claude-code:claude-sonnet-5", true},
		{"anthropic/claude-sonnet-5", "claude-sonnet-5", true},
		{"Anthropic/Claude-Sonnet-5", "claude-sonnet-5", true},
		{"openai/gpt-6", "azure/gpt-6", true},
		{"anthropic/claude-sonnet-5", "claude-code:anthropic/claude-sonnet-5", true},
		// Controls: two models stay two, on one route or two.
		{"anthropic/claude-sonnet-5", "anthropic/claude-haiku-5-5", false},
		{"anthropic/claude-sonnet-5", "claude-code:claude-haiku-5-5", false},
		{"google/gemini-3.6-flash", "openai/gpt-6", false},
		{"claude-code", "codex", false},
	}
	for _, c := range cases {
		if got := SameSeat(c.a, c.b); got != c.want {
			t.Errorf("SameSeat(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
		if got := SameSeat(c.b, c.a); got != c.want {
			t.Errorf("SameSeat(%q, %q) = %v, want %v", c.b, c.a, got, c.want)
		}
	}
}
