// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/pdbethke/corralai/internal/agentbackend"
	"github.com/pdbethke/corralai/internal/reposcan"
)

// The goal deriver is a seat under the same cap, through its own door. A
// derive reply with no usage must stop it as it stops a grading seat
// (CR-20261214-17), and the cost line must say the cap could not see the
// spend, not that a number of tokens was reached.
func TestTheDeriveSeatStopsUnderACapItReportsNothingTo(t *testing.T) {
	budget := agentbackend.NewTokenBudget(1)
	fb := &fakeBackend{reply: "must reject negative balances"}
	d := llmDeriver{b: fb, model: "local", budget: budget}
	c := reposcan.Candidate{Path: "a.go", Lang: "go"}
	if _, ok, err := d.Derive(context.Background(), c, "package a\n"); err != nil || !ok {
		t.Fatalf("the first derive ran and was paid for: ok=%v err=%v", ok, err)
	}
	fb.sent = nil
	_, _, err := d.Derive(context.Background(), c, "package a\n")
	if !errors.Is(err, agentbackend.ErrUsageNotReported) || !errors.Is(err, agentbackend.ErrTokenBudgetExhausted) {
		t.Fatalf("the second derive: err = %v, want ErrUsageNotReported", err)
	}
	if fb.sent != nil {
		t.Error("the provider was dialled under a cap it reports nothing to")
	}
	line := budgetLine(budget, 0)
	if !strings.Contains(line, "reported no token usage") || strings.Contains(line, "REACHED") {
		t.Errorf("the cost line must say the cap could not see the spend, and not that it was reached:\n%s", line)
	}
	if got := tokenCapReached(budget); got == nil || !*got {
		t.Errorf("the entry must record that the cap stopped the run, got %v", got)
	}
}
