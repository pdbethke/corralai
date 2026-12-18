// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/pdbethke/corralai/internal/advpool"
	"github.com/pdbethke/corralai/internal/auditpush"
	"github.com/pdbethke/corralai/internal/ledger"
	"github.com/pdbethke/corralai/internal/reposcan"
)

// ledgerCache is reposcan.Cache backed by the ledger DIRECTORY: a file
// whose every verdict-affecting input is unchanged (the cache key —
// reposcan.KeyInputs — covers the bytes, the tests, the models, the engine,
// the substrate and the prior) is not re-audited; the verdict an earlier
// entry recorded under the same key is served, marked as reused, with the
// time it was earned.
//
// The directory is read ONCE, when the cache is built, into a map keyed by
// cache key: a scan of N files against a ledger of M entries must not pay
// M decompressions per file. Later entries win, which is the order
// ReadLedgerDir returns them in (oldest push first).
//
// It FAILS CLOSED without exception. No directory, an unreadable one, an
// entry whose verdict JSON will not unmarshal, a verdict not worth serving
// (timed out, writer failed, unsound pool test) — every one of these is a
// MISS, never a served verdict. An unreadable directory is said once on
// stderr: a cache that quietly misses every key would make the next run
// look like a full re-audit for no visible reason.
//
// It serves only what this run can CHECK (cacheEntries), because a served
// verdict becomes this run's result and this run signs it: an edited or
// added entry would otherwise leave with a good signature on it.
//
// Put is a no-op: the scan's own ledger entry, written at the end of the
// run, is what a later scan reads. There is one write path to the record.
type ledgerCache struct {
	byKey map[string]cachedVerdict
}

type cachedVerdict struct {
	verdict    advpool.Verdict
	computedAt time.Time
	// toolAccounts are the file's accounts of the --mutants-from reports,
	// one per tool, read from the SAME entry the verdict is served from (its
	// ScanRow.ToolMutants, by path), in that entry's order; none when that
	// entry recorded none. A slice because a several-tool run records one
	// account per tool for the same path.
	toolAccounts []ledger.ToolMutantCounts
}

func newLedgerCache(dir string, stderr io.Writer) *ledgerCache {
	c := &ledgerCache{byKey: map[string]cachedVerdict{}}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return c
	}
	all, err := auditpush.ReadLedgerDir(dir)
	if err != nil {
		fmt.Fprintf(stderr, "corral certify --repo: verdict cache: %s is unreadable, so no verdict will be reused: %v\n", dir, err)
		return c
	}
	entries, scans, err := cacheEntries(all, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "corral certify --repo: verdict cache: no verdict will be reused from %s: %v\n", dir, err)
		return c
	}
	if skipped := scans - len(entries); skipped > 0 {
		fmt.Fprintf(stderr, "corral certify --repo: verdict cache: %d of %d scan entries in %s are not reused, because this run cannot check who signed them; a file only they cover is audited again. If another key signs this ledger, name its root public key in %s\n", skipped, scans, dir, auditpush.LedgerPubKeyEnv)
	}
	for _, e := range entries {
		accounts := toolAccountsByPath(e.Bundle.Scan.ToolMutants)
		for _, r := range e.Bundle.Files {
			if r.CacheKey == "" || r.VerdictJSON == "" {
				continue
			}
			var v advpool.Verdict
			if err := json.Unmarshal([]byte(r.VerdictJSON), &v); err != nil {
				continue
			}
			if !verdictWorthServing(v) {
				continue
			}
			at := e.Pushed
			if r.ComputedAt != nil && !r.ComputedAt.IsZero() {
				at = *r.ComputedAt
			}
			c.byKey[r.CacheKey] = cachedVerdict{verdict: v, computedAt: at, toolAccounts: accounts[r.Path]}
		}
	}
	return c
}

// cacheEntries is the scan entries of all whose verdicts this run may serve,
// and how many scan entries stand in all. A retracted entry is in neither
// (auditpush.ScanEntries). An error means none may be served.
//
// The chain itself must hold: one edited, removed or reordered entry and
// nothing is served, the rule every door that acts on the record keeps
// (auditpush.RequireIntactChain).
//
// That does not show who wrote an entry, since anyone who can write the
// directory can append one that links and hashes correctly. So a run that
// signs, or that was given a root key, also needs a signature it can check:
//
//   - the root key named in CORRALAI_LEDGER_PUBKEY, and every signer that
//     root registered, judged by the walk `corral verify` runs;
//   - this run's own certify key, when no root was named (with one named,
//     the walk above already decides whether this key may sign);
//   - this run's own repository, when it signs keylessly.
//
// A run that signs nothing and was given no root key serves any entry of an
// intact chain: it holds nothing to check a signature with, and it puts no
// signature on what it serves.
func cacheEntries(all []auditpush.LedgerEntry, stderr io.Writer) (served []auditpush.LedgerEntry, scans int, err error) {
	live := auditpush.ScanEntries(all)
	served, err = entriesThisRunCanCheck(all, live, stderr)
	if err != nil {
		return nil, 0, err
	}
	return served, len(live), nil
}

// entriesThisRunCanCheck is the entries of want, each one of all, that this
// run may act on, by the rule above cacheEntries: none when the chain does
// not hold, and when the run signs or was given a root key, only those whose
// signature it can check. It is the one rule for every door that acts on what
// an entry says rather than showing it: the verdict cache, which re-signs a
// served verdict, and `review recheck`, which runs an entry's script
// (CR-20261214-19). An error means none may be acted on.
func entriesThisRunCanCheck(all, want []auditpush.LedgerEntry, stderr io.Writer) ([]auditpush.LedgerEntry, error) {
	for _, c := range ledger.VerifyIntegrity(all) {
		if c.Problem != "" {
			return nil, fmt.Errorf("the ledger does not verify (%s: %s)", c.File, c.Problem)
		}
	}
	if len(want) == 0 {
		return nil, nil
	}
	var served []auditpush.LedgerEntry
	root, _, err := auditpush.ResolveLedgerPubKey("")
	if err != nil {
		return nil, err
	}
	signer, _, err := selectLedgerSigner(stderr)
	if err != nil {
		return nil, err
	}
	if signer == nil && root == nil {
		return want, nil
	}
	trust := ledger.Trust{RootPub: root}
	var own ed25519.PublicKey
	switch s := signer.(type) {
	case auditpush.SigstoreLedgerSigner:
		trust = s.Trust(root)
	case auditpush.Ed25519LedgerSigner:
		if root == nil {
			own = s.Key.Public().(ed25519.PublicKey)
		}
	}
	checked := map[string]bool{}
	for _, c := range ledger.Verify(all, trust) {
		checked[c.Hash] = c.SigOK && c.Problem == ""
	}
	for _, e := range want {
		if checked[e.Hash] || signedByKey(e, own) {
			served = append(served, e)
		}
	}
	return served, nil
}

// signedByKey reports whether e's signature over its own hash verifies under
// pub. The caller has already checked that the hash matches e's bytes.
func signedByKey(e auditpush.LedgerEntry, pub ed25519.PublicKey) bool {
	if pub == nil || e.Signature == "" {
		return false
	}
	hash, herr := hex.DecodeString(e.Hash)
	sig, serr := hex.DecodeString(e.Signature)
	return herr == nil && serr == nil && ed25519.Verify(pub, hash, sig)
}

// Get serves a verdict recorded under exactly this cache key. owner is part
// of reposcan.Cache's contract and is not a key input here: the key already
// binds the file's bytes, and the directory is the audited repo's own.
func (c *ledgerCache) Get(owner, cacheKey string) (reposcan.FileResult, bool) {
	if c == nil || strings.TrimSpace(cacheKey) == "" {
		return reposcan.FileResult{}, false
	}
	hit, ok := c.byKey[cacheKey]
	if !ok {
		return reposcan.FileResult{}, false
	}
	return reposcan.FileResult{
		Verdict:    hit.verdict,
		Gradable:   true, // only gradable results are ever recorded with a key
		ComputedAt: hit.computedAt,
	}, true
}

// verdictWorthServing is the one rule for which recorded verdicts a cache
// may serve. A verdict that timed out, whose writer failed, or whose pool
// test was unsound was never a complete measurement; a per-survivor verdict
// whose writer seats all went ungraded proved nothing about its survivors.
// Serving any of them would carry the failure forward as a "reused"
// result, indistinguishable on the report from a verdict that earned it.
func verdictWorthServing(v advpool.Verdict) bool {
	if v.TimedOut || v.TestWriterFailed || v.PoolTestUnsound {
		return false
	}
	if v.WriterMode == advpool.WriterModePerSurvivor && v.Survivors > 0 && v.WriterSeatsUngraded >= v.Survivors {
		return false
	}
	return true
}

// oldestReuse is the age of the oldest reused verdict in a scan's results,
// for the report line beside the reuse count: "3 verdict(s) reused, the
// oldest from <date>" says how stale the cheapest part of the scan is.
func oldestReuse(results []reposcan.FileResult) (time.Time, bool) {
	var oldest time.Time
	found := false
	for _, r := range results {
		if !r.CacheHit || r.ComputedAt.IsZero() {
			continue
		}
		if !found || r.ComputedAt.Before(oldest) {
			oldest, found = r.ComputedAt, true
		}
	}
	return oldest, found
}

func (c *ledgerCache) Put(string, reposcan.FileResult) {}

// toolAccounts are the tool accounts, one per tool, recorded beside the
// verdict served under cacheKey. A served file ran no audit, so nothing handed its account to the
// scan's sink, yet its tool-sourced mutant rows are written from the served
// verdict; the account comes from the entry that earned that verdict, so the
// rows and the account on one entry always describe the same exam. It is
// carried, not recomputed: recomputing would re-derive the file's budget
// outside the audit, a second derivation of a recorded number that could
// drift from the first.
func (c *ledgerCache) toolAccounts(cacheKey string) []ledger.ToolMutantCounts {
	if c == nil {
		return nil
	}
	return c.byKey[cacheKey].toolAccounts
}

// toolAccountsByPath reads a scan row's ToolMutants text by path, every
// account a path has (one per tool on a several-tool run), in the row's
// order. A text that does not parse yields none: the cache fails closed on
// what it cannot read, and the served file's accounts are then absent,
// never guessed.
func toolAccountsByPath(text ledger.JSONText[[]ledger.ToolMutantCounts]) map[string][]ledger.ToolMutantCounts {
	counts, err := text.Decode()
	if err != nil || len(counts) == 0 {
		return nil
	}
	out := make(map[string][]ledger.ToolMutantCounts, len(counts))
	for _, c := range counts {
		out[c.Path] = append(out[c.Path], c)
	}
	return out
}

// marshalVerdict is the one encoding of a verdict the record carries and
// the cache reads back; the two must agree, so there is one function.
func marshalVerdict(v advpool.Verdict) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
