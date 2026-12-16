// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pdbethke/corralai/internal/advpool"
	"github.com/pdbethke/corralai/internal/auditpush"
	"github.com/pdbethke/corralai/internal/scanstore"
)

// The tests in this file are about CR-20261214-06: a verdict the cache
// serves becomes this run's result, and this run signs it. So the cache may
// serve only an entry this run could check itself.

// cacheEntrySignedBy writes one entry holding a verdict for key K with the
// given survivors, signed with seed's key, or unsigned when seed is "".
func cacheEntrySignedBy(t *testing.T, dir, seed string, survivors int) {
	t.Helper()
	cacheRunSignsWith(t, seed)
	js, err := marshalVerdict(advpool.Verdict{Survivors: survivors})
	if err != nil {
		t.Fatal(err)
	}
	writeCacheTestEntry(t, dir, []scanstore.File{{Path: "a.go", Disposition: "audited", Gradable: true,
		CacheKey: "K", VerdictJSON: js, ComputedAt: time.Now().UTC()}})
}

// cacheRunSignsWith sets the key the run under test signs with. The
// package's signer is cleared too: pushBundle sets it and never unsets it,
// so an unsigned write after a signed one would otherwise be signed.
func cacheRunSignsWith(t *testing.T, seed string) {
	t.Helper()
	t.Setenv(auditpush.LedgerSignerEnv, "")
	t.Setenv("CORRALAI_CERTIFY_KEY", seed)
	auditpush.SetLedgerSigner(nil)
	t.Cleanup(func() { auditpush.SetLedgerSigner(nil) })
}

// wantServed asserts what the cache answers for K: the verdict with this
// many survivors, or (survivors < 0) a miss.
func wantServed(t *testing.T, dir string, survivors int) string {
	t.Helper()
	var errb bytes.Buffer
	hit, ok := newLedgerCache(dir, &errb).Get("acme", "K")
	switch {
	case survivors < 0 && ok:
		t.Errorf("the cache served a verdict (%d survivors) this run cannot check", hit.Verdict.Survivors)
	case survivors >= 0 && (!ok || hit.Verdict.Survivors != survivors):
		t.Errorf("served %v with %d survivors, want %d; stderr: %s", ok, hit.Verdict.Survivors, survivors, errb.String())
	}
	return errb.String()
}

func TestTheVerdictCacheRefusesAnEditedLedger(t *testing.T) {
	isolateStateHome(t)
	dir := filepath.Join(t.TempDir(), "ledger")
	cacheEntrySignedBy(t, dir, "", 9)
	files, err := filepath.Glob(filepath.Join(dir, auditpush.ScansSubdir, "*"))
	if err != nil || len(files) != 1 {
		t.Fatalf("entries: %v %v", files, err)
	}
	editLedgerEntry(t, files[0], `\"Survivors\":9`, `\"Survivors\":0`)
	msg := wantServed(t, dir, -1)
	if !strings.Contains(msg, "no verdict will be reused") || !strings.Contains(msg, filepath.Base(files[0])) {
		t.Errorf("a ledger that does not verify must be said, naming the entry; got %q", msg)
	}
}

func TestASigningRunReusesOnlyEntriesItCanCheck(t *testing.T) {
	mine, other := seedHex(0x71), seedHex(0x72)

	t.Run("its own", func(t *testing.T) {
		isolateStateHome(t)
		dir := filepath.Join(t.TempDir(), "ledger")
		cacheEntrySignedBy(t, dir, mine, 4)
		if msg := wantServed(t, dir, 4); msg != "" {
			t.Errorf("nothing was withheld, yet: %q", msg)
		}
	})
	t.Run("not an unsigned one added after it", func(t *testing.T) {
		isolateStateHome(t)
		dir := filepath.Join(t.TempDir(), "ledger")
		cacheEntrySignedBy(t, dir, mine, 4)
		cacheEntrySignedBy(t, dir, "", 0)
		cacheRunSignsWith(t, mine)
		msg := wantServed(t, dir, 4)
		if !strings.Contains(msg, "1 of 2") || !strings.Contains(msg, auditpush.LedgerPubKeyEnv) {
			t.Errorf("the withheld entry must be counted and the remedy named, got %q", msg)
		}
	})
	t.Run("not another key's", func(t *testing.T) {
		isolateStateHome(t)
		dir := filepath.Join(t.TempDir(), "ledger")
		cacheEntrySignedBy(t, dir, other, 0)
		cacheRunSignsWith(t, mine)
		wantServed(t, dir, -1)
	})
	t.Run("another key's once the operator names it as the root", func(t *testing.T) {
		isolateStateHome(t)
		dir := filepath.Join(t.TempDir(), "ledger")
		cacheEntrySignedBy(t, dir, other, 3)
		cacheRunSignsWith(t, mine)
		t.Setenv(auditpush.LedgerPubKeyEnv, hex.EncodeToString(pubOfSeedHex(t, other)))
		wantServed(t, dir, 3)
	})
	t.Run("a registered signer's, under the root", func(t *testing.T) {
		isolateStateHome(t)
		dir := filepath.Join(t.TempDir(), "ledger")
		cacheEntrySignedBy(t, dir, other, 8) // the root's own entry
		registerCacheSigner(t, dir, other, mine)
		cacheEntrySignedBy(t, dir, mine, 2)
		t.Setenv(auditpush.LedgerPubKeyEnv, hex.EncodeToString(pubOfSeedHex(t, other)))
		wantServed(t, dir, 2)
	})
	t.Run("nothing when its own key cannot be read", func(t *testing.T) {
		isolateStateHome(t)
		dir := filepath.Join(t.TempDir(), "ledger")
		cacheEntrySignedBy(t, dir, "", 0)
		cacheRunSignsWith(t, "not hex")
		if msg := wantServed(t, dir, -1); !strings.Contains(msg, "no verdict will be reused") {
			t.Errorf("want the reason on stderr, got %q", msg)
		}
	})
}

// A run that signs nothing puts nobody's name to the verdict, and an
// unsigned ledger is an honest one, so reuse keeps working there. Naming a
// root key is asking for signatures to be checked, and then they are.
func TestAnUnsignedRunReusesAnUnsignedLedgerUntilARootIsNamed(t *testing.T) {
	isolateStateHome(t)
	dir := filepath.Join(t.TempDir(), "ledger")
	cacheEntrySignedBy(t, dir, "", 5)
	if msg := wantServed(t, dir, 5); msg != "" {
		t.Errorf("unexpected stderr: %q", msg)
	}
	t.Setenv(auditpush.LedgerPubKeyEnv, hex.EncodeToString(pubOfSeedHex(t, seedHex(0x73))))
	wantServed(t, dir, -1)
	t.Setenv(auditpush.LedgerPubKeyEnv, "zz")
	if msg := wantServed(t, dir, -1); !strings.Contains(msg, auditpush.LedgerPubKeyEnv) {
		t.Errorf("a malformed root key must be named, got %q", msg)
	}
}

// On a GitHub Actions run that signs keylessly, earlier runs' entries were
// signed by the same repository, which is what this run can check.
func TestAKeylessRunReusesItsOwnRepositorysEntries(t *testing.T) {
	isolateStateHome(t)
	s, _ := useTestKeylessSigner(t)
	dir := filepath.Join(t.TempDir(), "ledger")
	t.Setenv("CORRALAI_CERTIFY_KEY", "")
	t.Setenv(auditpush.LedgerSignerEnv, auditpush.LedgerSignerSigstore)
	t.Cleanup(func() { auditpush.SetLedgerSigner(nil) })
	js, _ := marshalVerdict(advpool.Verdict{Survivors: 6})
	writeCacheTestEntry(t, dir, []scanstore.File{{Path: "a.go", Disposition: "audited", Gradable: true,
		CacheKey: "K", VerdictJSON: js, ComputedAt: time.Now().UTC()}})
	wantServed(t, dir, 6)

	// The same entry, read by a run of a different repository.
	prev := newKeylessLedgerSigner
	newKeylessLedgerSigner = func() (auditpush.LedgerSigner, error) {
		return auditpush.NewSigstoreLedgerSigner(func(h []byte) ([]byte, error) { return s.Issue(t, h, "evil/fork"), nil }, "evil/fork", s.Root(t)), nil
	}
	resetKeylessLedgerSigner()
	t.Cleanup(func() { newKeylessLedgerSigner = prev; resetKeylessLedgerSigner() })
	wantServed(t, dir, -1)
}

func registerCacheSigner(t *testing.T, dir, rootSeed, signerSeed string) {
	t.Helper()
	raw, err := hex.DecodeString(rootSeed)
	if err != nil {
		t.Fatal(err)
	}
	root := ed25519.NewKeyFromSeed(raw)
	pub := pubOfSeedHex(t, signerSeed)
	_, err = auditpush.WriteSignerChange(dir, auditpush.SignerChange{Action: auditpush.SignerRegister,
		KeyID: auditpush.KeyFingerprint(pub), PubKey: hex.EncodeToString(pub), Name: "laptop"},
		auditpush.Ed25519LedgerSigner{KeyID: auditpush.KeyFingerprint(root.Public().(ed25519.PublicKey)), Key: root})
	if err != nil {
		t.Fatal(err)
	}
}

// editLedgerEntry rewrites an entry's bytes in place, leaving its recorded
// hash as it was.
func editLedgerEntry(t *testing.T, path, from, to string) {
	t.Helper()
	raw, err := os.ReadFile(path) // #nosec G304 -- a test's own temp file
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(plain, []byte(from)) {
		t.Fatalf("entry does not hold %q", from)
	}
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	if _, err := zw.Write(bytes.Replace(plain, []byte(from), []byte(to), 1)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}
