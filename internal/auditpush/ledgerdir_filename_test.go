// SPDX-License-Identifier: Elastic-2.0

package auditpush

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAnEntrysFileNameNeverLeavesTheLedgerDirectory: an entry's file name was
// built from the scan's commit, a retraction's target and a checkpoint's
// head as they were given, and `--commit ../../../../x` is a commit nobody
// checks. The name then held path separators, and the entry was written
// outside the ledger directory (CR-20261214-26). The name is a label for a
// directory listing; what the entry says is inside it, unchanged.
func TestAnEntrysFileNameNeverLeavesTheLedgerDirectory(t *testing.T) {
	for _, commit := range []string{"../../../../x", "a/b", `a\b`, "..", "x\x00y", "ok-1_2"} {
		root := t.TempDir()
		dir := filepath.Join(root, "a", "b", "c", "ledger")
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		e := LedgerEntry{Kind: KindScan}
		e.Bundle.Scan = ScanRow{Repo: "o/r", Commit: commit}
		name, err := placeEntry(dir, e, "", ledgerNow(), nil)
		if err != nil {
			t.Fatalf("commit %q: %v", commit, err)
		}
		if name != filepath.Base(name) || strings.ContainsAny(name, `/\`+"\x00") || strings.Contains(name, "..") {
			t.Errorf("commit %q: the entry's file name is %q, which is not a plain name", commit, name)
		}
		var files []string
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				files = append(files, p)
			}
			return nil
		})
		want := filepath.Join(dir, ScansSubdir, name)
		if len(files) != 1 || files[0] != want {
			t.Errorf("commit %q: files written %v, want only %s", commit, files, want)
		}
		got, err := ReadLedgerDir(dir)
		if err != nil || len(got) != 1 {
			t.Fatalf("commit %q: read %d entries, err %v", commit, len(got), err)
		}
		if got[0].Bundle.Scan.Commit != commit {
			t.Errorf("the entry records commit %q, want what was given, %q", got[0].Bundle.Scan.Commit, commit)
		}
	}
}
