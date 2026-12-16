// SPDX-License-Identifier: Elastic-2.0

package agentworker

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// TestACriticThatSaysNothingIsNotACompletedReview: a critic whose every reply
// was empty, with no error, was recorded as a complete review that found
// nothing, under the canned summary "reviewed the dev tests"
// (CR-20261214-05). No reply was read, so no test was judged.
func TestACriticThatSaysNothingIsNotACompletedReview(t *testing.T) {
	for _, reply := range []string{"", " \n\t "} {
		out, findings, err := RunRole(context.Background(), &replyChatter{reply: reply}, "test-critic", "critique tests")
		if err != nil {
			t.Fatalf("reply %q: %v", reply, err)
		}
		if !strings.HasPrefix(out, CriticIncompletePrefix) || len(findings) != 0 {
			t.Errorf("reply %q: want an incomplete review with no findings, got %q / %d findings", reply, out, len(findings))
		}
		if strings.Contains(out, "reviewed the dev tests") {
			t.Errorf("reply %q: the result claims a review nobody made: %q", reply, out)
		}
	}
}

// TestACriticThatStopsSilentlyIsJudgedByWhatItFiled: an empty reply after the
// critic has filed findings is how some models finish once their tool calls
// are done, so those findings are its review. After a thought alone it never
// gave a conclusion, and no findings must not read as "the tests are sound".
func TestACriticThatStopsSilentlyIsJudgedByWhatItFiled(t *testing.T) {
	finding, _ := json.Marshal(map[string]any{"type": "vacuous_test", "severity": "medium", "target": "TestB", "evidence": "asserts nothing"})
	thought, _ := json.Marshal(map[string]any{"text": "reading TestA"})
	for _, tc := range []struct {
		name           string
		call           ToolCall
		wantFindings   int
		wantIncomplete bool
	}{
		{"after a finding", ToolCall{Name: "report_finding", Arguments: finding}, 1, false},
		{"after a thought only", ToolCall{Name: "report_thought", Arguments: thought}, 0, true},
		{"after an unknown tool only", ToolCall{Name: "read_file", Arguments: thought}, 0, true},
	} {
		fake := &fakeChatter{scripted: []Message{
			{Role: "assistant", ToolCalls: []ToolCall{tc.call}},
			{Role: "assistant", Content: ""},
		}}
		out, findings, err := runCriticLoop(fake, "critique tests")
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(findings) != tc.wantFindings {
			t.Errorf("%s: %d findings, want %d", tc.name, len(findings), tc.wantFindings)
		}
		if got := strings.HasPrefix(out, CriticIncompletePrefix); got != tc.wantIncomplete {
			t.Errorf("%s: incomplete = %v, want %v (result %q)", tc.name, got, tc.wantIncomplete, out)
		}
		if strings.Contains(out, "reviewed the dev tests") {
			t.Errorf("%s: the canned summary claims more than the critic said: %q", tc.name, out)
		}
	}
}
