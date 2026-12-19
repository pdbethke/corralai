// SPDX-License-Identifier: Elastic-2.0

package auditpush

import (
	"strings"
	"testing"

	"github.com/pdbethke/corralai/internal/ledger"
	"github.com/pdbethke/corralai/internal/review"
)

// TestAnEntryWhoseRetractionWasUndoneCanBeRetractedAgain: the rule for what
// is retracted (ledger.Retracted) says a retraction that was itself
// retracted is not in force, so retract, undo, redo alternates. The writer
// asked a different question, "does any retraction name this entry", and
// refused the redo as "already retracted" of an entry the record shows as
// live (CR-20261214-27). The writer asks the rule.
func TestAnEntryWhoseRetractionWasUndoneCanBeRetractedAgain(t *testing.T) {
	dir := t.TempDir()
	if _, err := AppendLedgerEntry(dir, LedgerEntry{Kind: KindReview, Review: &review.Review{
		Repo: "o/r", Commit: "c", Scope: "s", ReviewerModel: "m",
		Findings: []review.Finding{{ID: "R1", Claim: "one", Declared: "HYPOTHESIS", Tier: "HYPOTHESIS"}},
	}}, nil); err != nil {
		t.Fatal(err)
	}
	read := func() []LedgerEntry {
		t.Helper()
		es, err := ReadLedgerDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		return es
	}
	target := read()[0].Hash

	if _, err := WriteRetraction(dir, target, "retract", nil); err != nil {
		t.Fatal(err)
	}
	// In force: a second retraction of it is still refused.
	if _, err := WriteRetraction(dir, target, "again", nil); err == nil || !strings.Contains(err.Error(), "already retracted") {
		t.Fatalf("a second retraction of a retracted entry: err %v, want already retracted", err)
	}
	first := read()[1].Hash
	if _, err := WriteRetraction(dir, first, "undo", nil); err != nil {
		t.Fatal(err)
	}
	if _, gone := ledger.Retracted(read())[target]; gone {
		t.Fatal("after the undo the rule still shows the entry retracted; the test's premise is wrong")
	}
	if _, err := WriteRetraction(dir, target, "redo", nil); err != nil {
		t.Fatalf("retracting an entry whose retraction was undone: %v", err)
	}
	if _, gone := ledger.Retracted(read())[target]; !gone {
		t.Error("after the redo the entry is not retracted")
	}
	if err := RequireIntactChain(dir); err != nil {
		t.Error(err)
	}
}
