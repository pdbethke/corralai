// SPDX-License-Identifier: Elastic-2.0

package auditpush

import (
	"strings"
	"testing"

	"github.com/pdbethke/corralai/internal/review"
)

// TestAppendRefusesAnEntryThatNamesNoEarlierEntry: `ledger append` re-links
// an entry to the target's head, which re-hashes it, so a review carried
// from one ledger to another arrives under a new hash and its adjudication,
// carried next, still names the old one. The append took it, the chain then
// held an adjudication of a review it does not contain, verification failed,
// and every later writer was refused (CR-20261214-22). The same for a
// retraction of an entry the chain does not hold. The append now refuses
// such an entry and the chain stays writable.
func TestAppendRefusesAnEntryThatNamesNoEarlierEntry(t *testing.T) {
	rev := func(scope string) LedgerEntry {
		return LedgerEntry{Kind: KindReview, Review: &review.Review{
			Repo: "o/r", Commit: "c", Scope: scope, ReviewerModel: "m",
			Findings: []review.Finding{{ID: "R1", Claim: "one", Declared: "HYPOTHESIS", Tier: "HYPOTHESIS"}},
		}}
	}
	// The review as its first ledger holds it.
	local := t.TempDir()
	if _, err := AppendLedgerEntry(local, rev("s"), nil); err != nil {
		t.Fatal(err)
	}
	placed, err := ReadLedgerDir(local)
	if err != nil || len(placed) != 1 {
		t.Fatalf("read local: %v (%d entries)", err, len(placed))
	}
	oldHash := placed[0].Hash

	// The target already has a head, so the review is re-hashed on the way in.
	target := t.TempDir()
	if _, err := AppendLedgerEntry(target, rev("an earlier entry"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := AppendLedgerEntry(target, placed[0], nil); err != nil {
		t.Fatalf("append the review: %v", err)
	}

	stranded := []LedgerEntry{
		{Kind: KindAdjudication, Adjudication: &Adjudication{Adjudicates: oldHash + "#R1", Verdict: "confirmed", By: "someone", Reason: "real"}},
		{Kind: KindRetract, Retracts: oldHash, Reason: "wrong"},
	}
	for _, e := range stranded {
		_, err := AppendLedgerEntry(target, e, nil)
		if err == nil {
			t.Errorf("a %s naming %.12s, which this chain does not hold, was appended", e.Kind, oldHash)
			continue
		}
		if !strings.Contains(err.Error(), oldHash[:12]) {
			t.Errorf("the %s refusal does not name the entry it could not find: %v", e.Kind, err)
		}
	}
	if err := RequireIntactChain(target); err != nil {
		t.Errorf("the chain no longer verifies: %v", err)
	}
	// Control: the same ruling against the hash the review has HERE is taken.
	got, _ := ReadLedgerDir(target)
	newHash := got[len(got)-1].Hash
	if _, err := AppendLedgerEntry(target, LedgerEntry{Kind: KindAdjudication, Adjudication: &Adjudication{Adjudicates: newHash + "#R1", Verdict: "confirmed", By: "someone", Reason: "real"}}, nil); err != nil {
		t.Errorf("an adjudication of the review under its hash in this chain was refused: %v", err)
	}
}
