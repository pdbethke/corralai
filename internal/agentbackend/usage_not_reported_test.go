// SPDX-License-Identifier: Elastic-2.0

package agentbackend

import (
	"errors"
	"testing"
)

// failingBackend fails every call and reports no usage, as a provider outage
// does.
type failingBackend struct{ calls *int }

func (f failingBackend) Chat([]Message, []any) (Message, error) {
	*f.calls++
	return Message{}, errors.New("503")
}

// An OpenAI-compatible endpoint may leave the usage block out of its reply.
// The meter then read 0 tokens for a call that ran, and the cap, charged
// nothing, never fired: 50 calls under `--max-tokens 1` (CR-20261214-17). A
// reply that reports no tokens was not measured, so the meter says so, and a
// cap that cannot see a seat's spend stops the run at the first such reply
// and says why.
func TestACapStopsAtTheFirstReplyThatReportsNoUsage(t *testing.T) {
	calls := 0
	inner := &fakeUsageBackend{reply: "ok", onChat: func() { calls++ }}
	meter := &UsageMeter{}
	budget := NewTokenBudget(1)
	c := AsChatterBudgeted(inner, meter, budget)
	if _, err := c.Chat(nil, nil); err != nil {
		t.Fatalf("the first call ran and was paid for; its reply is returned: %v", err)
	}
	for i := 0; i < 3; i++ {
		_, err := c.Chat(nil, nil)
		if !errors.Is(err, ErrUsageNotReported) {
			t.Fatalf("call %d after an unreported reply: err = %v, want ErrUsageNotReported", i+2, err)
		}
		if !errors.Is(err, ErrTokenBudgetExhausted) {
			t.Errorf("the refusal must stop the run the way a reached cap does (errors.Is ErrTokenBudgetExhausted), got %v", err)
		}
	}
	if calls != 1 {
		t.Errorf("the provider was dialled %d times under a cap it reports nothing to, want 1", calls)
	}
	if u := meter.Snapshot(); u.UnmeteredCalls != 1 || u.Calls != 1 {
		t.Errorf("the meter recorded %d call(s), %d unmetered; want the one call counted as not metered, never as 0 tokens", u.Calls, u.UnmeteredCalls)
	}
	if !budget.Blind() {
		t.Error("the budget does not say it could not see a call, so the cost line cannot")
	}
}

// With no cap there is nothing to refuse: the run goes on, and every such
// call is still recorded as not metered.
func TestWithNoCapAnUnreportedReplyIsRecordedAndTheRunGoesOn(t *testing.T) {
	inner := &fakeUsageBackend{reply: "ok"}
	meter := &UsageMeter{}
	c := AsChatterBudgeted(inner, meter, nil)
	for i := 0; i < 3; i++ {
		if _, err := c.Chat(nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if u := meter.Snapshot(); u.UnmeteredCalls != 3 || u.Calls != 3 {
		t.Errorf("%d call(s), %d unmetered; want 3 and 3", u.Calls, u.UnmeteredCalls)
	}
}

// A call that failed reports no usage because it has none to report. It must
// not stop a capped run as an unmetered seat would.
func TestAFailedCallDoesNotBlindTheCap(t *testing.T) {
	calls := 0
	budget := NewTokenBudget(1000)
	c := AsChatterBudgeted(failingBackend{&calls}, &UsageMeter{}, budget)
	for i := 0; i < 3; i++ {
		if _, err := c.Chat(nil, nil); err == nil || errors.Is(err, ErrTokenBudgetExhausted) {
			t.Fatalf("call %d: err = %v, want the provider's own error", i+1, err)
		}
	}
	if calls != 3 || budget.Blind() {
		t.Errorf("dialled %d times, blind=%v; want 3 and false", calls, budget.Blind())
	}
}

// Spent is the one rule for "this call goes on the record": it answered, or
// it failed after the provider reported usage for it (CR-20261214-18).
func TestSpentCountsAnAnswerAndABilledFailureOnly(t *testing.T) {
	boom := errors.New("529")
	for _, c := range []struct {
		name string
		u    Usage
		err  error
		want bool
	}{
		{"answered", Usage{InputTokens: 10}, nil, true},
		{"answered, nothing reported", Usage{}, nil, true},
		{"failed after billing", Usage{InputTokens: 10, OutputTokens: 1}, boom, true},
		{"failed, nothing reported", Usage{}, boom, false},
		{"failed, agent wire with no usage", Usage{Unmetered: true}, boom, false},
	} {
		if got := Spent(c.u, c.err); got != c.want {
			t.Errorf("%s: Spent = %v, want %v", c.name, got, c.want)
		}
	}
}
