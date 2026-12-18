// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdbethke/corralai/internal/auditpush"
)

// recheckRan runs `review recheck` on the workspace substrate, where the
// script runs on the host, and reports whether the script ran (it touches
// sentinel), with the exit code and stderr.
func recheckRan(t *testing.T, repo, ledger, hash, sentinel string) (ran bool, code int, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = runReviewRecheck([]string{ledger, hash + "#R1", "--repo", repo, "--substrate", "workspace"}, &out, &errb)
	_, err := os.Stat(sentinel)
	return err == nil, code, errb.String() + out.String()
}

// `review recheck` runs a shell script read from a ledger entry, on the host
// under --substrate workspace. It read the entry with no check at all, so a
// ledger someone edited, or an entry someone else appended to it, had its
// script run (CR-20261214-19). It now runs a script only from an entry the
// verdict cache would serve: an intact chain, and a signature this run can
// check when it holds a key or was given a root.
func TestReviewRecheckRunsNoScriptFromAnEntryItCannotCheck(t *testing.T) {
	fixture := func(t *testing.T) (repo, ledger, hash, sentinel string) {
		sentinel = filepath.Join(t.TempDir(), "ran")
		repo, ledger, hash = recheckFixture(t, map[string]string{"R1": "touch " + sentinel})
		auditpush.SetLedgerSigner(nil)
		t.Cleanup(func() { auditpush.SetLedgerSigner(nil) })
		return repo, ledger, hash, sentinel
	}

	t.Run("control: its own intact entry is run", func(t *testing.T) {
		repo, ledger, hash, sentinel := fixture(t)
		if ran, code, msg := recheckRan(t, repo, ledger, hash, sentinel); !ran || code != 0 {
			t.Fatalf("ran=%v exit=%d; the fixture's own entry must be rechecked, or the refusals below show nothing:\n%s", ran, code, msg)
		}
	})

	t.Run("an edited entry", func(t *testing.T) {
		repo, ledger, hash, sentinel := fixture(t)
		files, err := filepath.Glob(filepath.Join(ledger, auditpush.ScansSubdir, "*"))
		if err != nil || len(files) != 1 {
			t.Fatalf("entries: %v %v", files, err)
		}
		other := filepath.Join(filepath.Dir(sentinel), "edited")
		editLedgerEntry(t, files[0], sentinel, other)
		ran, code, msg := recheckRan(t, repo, ledger, hash, other)
		if ran {
			t.Error("the script of an entry whose bytes no longer match its hash was run on the host")
		}
		if code != 1 || !strings.Contains(msg, "does not verify") || !strings.Contains(msg, filepath.Base(files[0])) {
			t.Errorf("exit %d, want 1 and the entry that fails named; got:\n%s", code, msg)
		}
	})

	t.Run("an entry signed by a key this run cannot check", func(t *testing.T) {
		repo, ledger, hash, sentinel := fixture(t)
		t.Setenv("CORRALAI_CERTIFY_KEY", seedHex(0x73))
		ran, code, msg := recheckRan(t, repo, ledger, hash, sentinel)
		if ran {
			t.Error("the script of an entry signed by another key was run on the host")
		}
		if code != 1 || !strings.Contains(msg, auditpush.LedgerPubKeyEnv) {
			t.Errorf("exit %d, want 1 and the remedy (%s) named; got:\n%s", code, auditpush.LedgerPubKeyEnv, msg)
		}
	})
}
