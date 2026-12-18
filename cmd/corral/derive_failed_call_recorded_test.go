// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"errors"
	"testing"

	"github.com/pdbethke/corralai/internal/agentbackend"
	"github.com/pdbethke/corralai/internal/reposcan"
	"github.com/pdbethke/corralai/internal/scanstore"
)

// billedThenFailed is a provider that bills a call and then fails it: the
// reply carries usage and an error together.
type billedThenFailed struct{ usage agentbackend.Usage }

func (b billedThenFailed) Chat([]agentbackend.Message, []any) (agentbackend.Message, error) {
	return agentbackend.Message{Usage: b.usage}, errors.New("529 overloaded")
}

// A derive call that failed after the provider billed it was charged to the
// cap and left out of the scan's record: `budget.Spent=72000 recorded rows=0`
// (CR-20261214-18). What the cap was charged and what the record holds must
// be the same tokens.
func TestAFailedDeriveCallThatWasBilledIsRecorded(t *testing.T) {
	budget := agentbackend.NewTokenBudget(1_000_000)
	d := withDeriveBudget(newMeteredDeriver(billedThenFailed{agentbackend.Usage{InputTokens: 70000, OutputTokens: 2000}}, "m"), budget)
	if _, _, err := d.Derive(context.Background(), reposcan.Candidate{Path: "a.go", Lang: "go"}, "package a\n"); err == nil {
		t.Fatal("the provider's error was swallowed")
	}
	rows := deriverSet{d}.modelCallRows()
	var got scanstore.ModelCall
	if len(rows) == 1 {
		got = rows[0]
	}
	if spent := budget.Spent(); len(rows) != 1 || got.Calls != 1 || got.InputTokens+got.OutputTokens != spent || spent != 72000 {
		t.Fatalf("the cap was charged %d tokens and the record holds %d row(s) with %d call(s) and %d tokens; want one row with the same 72000", spent, len(rows), got.Calls, got.InputTokens+got.OutputTokens)
	}
}

// A call that failed before anything was billed reports no usage and is not
// a call the record can say anything about: no row.
func TestAFailedDeriveCallThatReportedNothingAddsNoRow(t *testing.T) {
	d := newMeteredDeriver(billedThenFailed{}, "m")
	if _, _, err := d.Derive(context.Background(), reposcan.Candidate{Path: "a.go", Lang: "go"}, "package a\n"); err == nil {
		t.Fatal("the provider's error was swallowed")
	}
	if rows := (deriverSet{d}).modelCallRows(); len(rows) != 0 {
		t.Errorf("recorded %d row(s) for a call that reported no usage", len(rows))
	}
}
