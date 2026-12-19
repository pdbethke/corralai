// SPDX-License-Identifier: Elastic-2.0

package auditpush

import (
	"testing"
	"time"

	"github.com/pdbethke/corralai/internal/review"
)

// TestAnEntryPlacedUnderAClockBehindTheHeadsKeepsTheChain: readers order the
// chain by Pushed, and an entry's Pushed was the placing machine's clock. A
// machine whose clock is behind the one that wrote the head (two CI runners,
// a laptop and a server, a clock corrected backwards) placed an entry that
// sorts BEFORE the head it links to, and every reader from then on found a
// broken chain and every writer was refused (CR-20261214-21). An entry is
// newer than the head it names whatever the clock says.
func TestAnEntryPlacedUnderAClockBehindTheHeadsKeepsTheChain(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	t.Cleanup(func() { ledgerNow = time.Now })

	place := func(at time.Time, reason string) {
		t.Helper()
		ledgerNow = func() time.Time { return at }
		if _, err := AppendLedgerEntry(dir, LedgerEntry{Kind: KindReview, Review: &review.Review{
			Repo: "o/r", Commit: "c", Scope: reason, ReviewerModel: "m",
			Findings: []review.Finding{{ID: "R1", Claim: "one", Declared: "HYPOTHESIS", Tier: "HYPOTHESIS"}},
		}}, nil); err != nil {
			t.Fatalf("append %q: %v", reason, err)
		}
	}
	place(base.Add(time.Hour), "first, by a clock an hour ahead")
	place(base, "second, by a clock an hour behind the head's")
	// The same instant as the head is behind it too: two entries with one
	// Pushed have no order.
	place(base, "third, at the second's own instant")

	if err := RequireIntactChain(dir); err != nil {
		t.Fatalf("the chain does not hold after an entry was placed under an earlier clock: %v", err)
	}
	got, err := ReadLedgerDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("read %d entries, want 3", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i].Prev != got[i-1].Hash {
			t.Errorf("entry %d (%q) does not follow entry %d (%q) in the order readers use", i, got[i].Review.Scope, i-1, got[i-1].Review.Scope)
		}
		if !got[i].Pushed.After(got[i-1].Pushed) {
			t.Errorf("entry %d is placed at %s, not after its parent's %s", i, got[i].Pushed, got[i-1].Pushed)
		}
	}
	// A fourth writer can still append.
	place(base.Add(-time.Hour), "fourth")
}
