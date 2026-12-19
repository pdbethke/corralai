// SPDX-License-Identifier: Elastic-2.0

package ledger

import (
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
	"strings"
)

// Trust is what a verifier holds from outside the ledger: the root key the
// operator names, the repository the ledger is published from (owner/name),
// and the Sigstore trust root that keyless entries are checked against.
//
// A zero RootPub reads key-signed entries without checking their signatures:
// hashes, links and shape are checked, no signature is. Repo and
// SigstoreRoot are read only for keyless (corral-ledger-6) entries, and both
// are required there: an empty Repo is the Problem ProblemNoLedgerRepo, a nil
// SigstoreRoot a Problem naming it. Neither has a default — the repository
// is never guessed, and the public-good root is passed explicitly
// (PublicGoodTrustedRoot) by whoever means it.
type Trust struct {
	RootPub      ed25519.PublicKey
	Repo         string
	SigstoreRoot *SigstoreRoot
}

// ChainCheck is one entry's verdict from Verify.
type ChainCheck struct {
	File    string
	ScanUID string
	// Hash is the entry's own hash, so a caller can compare the chain's HEAD
	// against an anchor held outside the directory. Truncation from the end
	// leaves every surviving link valid and is invisible from within.
	Hash   string
	Commit string
	HashOK bool // the stored Hash matches the entry's bytes
	LinkOK bool // Prev names the previous entry's Hash (true for a genesis entry)
	Signed bool // the entry carries a signature (ed25519, or a keyless Sigstore bundle)
	SigOK  bool // the signature verifies under the key resolved for KeyID, or the keyless bundle verifies for Trust.Repo (false when unsigned, unresolved or no pub given)
	// SigChecked says the signature was put to a check at all, whatever
	// it concluded: an ed25519 signature with a key resolved for it, or a
	// keyless bundle against the repository and Sigstore root the reader
	// named. It is THE answer to "was this checked?" for every reader — the
	// CLI, corral ui, the public site and Derive — so none of them decides
	// it page-wide from whether a root key was given (which called a
	// verified keyless entry "not checked"). False when unsigned.
	SigChecked bool
	// Keyless is set for a keyless (keyid KeyIDSigstore) entry: its trust is
	// the repository that signed, not the root key, so a reader needs no
	// RootPub to call it verified.
	Keyless bool
	KeyID   string
	// Signer is who the chain says holds KeyID at this entry: "root", the
	// name a register entry gave the key, or "" (unsigned, or a key the
	// chain does not hold here). Filled with or without a key; only SigOK
	// says the signature was checked. For a keyless entry it is the
	// repository URI its certificate names, and only once that verified.
	Signer string
	// Cert is what the signing certificate says about the run that signed:
	// set only for a keyless entry whose bundle verified, nil otherwise.
	Cert *CertIdentity
	// Level is how much this entry's signature shows (see SigLevel). "" when
	// the entry has a Problem or its signature was not checked.
	Level   SigLevel
	Problem string // "" when nothing is wrong
	Genesis bool
	// Kind is the entry's kind; Note says what a retraction or checkpoint
	// entry means for the chain, in words, when nothing is wrong with it.
	Kind string
	Note string
}

// Verify walks the chain in the order given: every entry's hash against its
// bytes, every Prev against its predecessor, every signature against the key
// the chain held for its keyid at that point (when t.RootPub, the ROOT key,
// is given). It never stops at the first failure — a reader wants the whole
// picture — and it never calls an unsigned entry verified.
//
// Entries must be in chain order, oldest first, each Prev naming its
// predecessor: Verify does not reorder, and a misordered slice is reported as
// broken links.
//
// It takes entries, not a directory, because the browser reads a ledger as
// bytes and the CLI reads it from disk and both must run THIS walk.
//
// Until corral-ledger-5 every signature was checked against the key alone:
// one key for the whole ledger, and keyid a label. Now it is the root, and the
// root's signer entries say which other keys may sign from where on, so a
// second machine signs under its own key instead of holding a copy of the
// root's. A key is good only between its registration and its revocation;
// an entry it signed outside that window is a Problem, whatever its
// signature says.
func Verify(entries []Entry, t Trust) []ChainCheck {
	checks, _ := VerifyWithSigners(entries, t)
	return checks
}

// VerifyWithSigners is THE walk: Verify's checks, and the signer set it leaves
// at the head, which is what auditpush.ActiveSigners returns. One loop for
// both, so a reader and a writer can never disagree about who was
// registered when.
func VerifyWithSigners(entries []Entry, t Trust) ([]ChainCheck, *SignerSet) {
	return walk(entries, t, false)
}

// VerifyIntegrity is the walk for a reader that holds no trust at all and
// says so by calling it: every hash, link and shape rule — the keyless v6 ⇔
// keyid pairing among them — is checked, and NO signature of either kind
// (SigOK is false throughout). It is for a WRITER guarding its own append
// (auditpush.RequireIntactChain), which has no repository to name and must
// still extend a chain that holds keyless entries.
//
// It is a function of its own, not a Trust setting, so a reader that names
// a repository or a root key can never have that check skipped by a flag
// set beside it; and an empty Trust.Repo still reads as ProblemNoLedgerRepo
// in Verify, never as "integrity only".
func VerifyIntegrity(entries []Entry) []ChainCheck {
	checks, _ := walk(entries, Trust{}, true)
	return checks
}

// walk is the one loop behind Verify, VerifyWithSigners and VerifyIntegrity.
// integrityOnly skips keyless bundle verification (shape still checked);
// with it, t is always the zero Trust, so no ed25519 signature is checked
// either.
func walk(entries []Entry, t Trust, integrityOnly bool) ([]ChainCheck, *SignerSet) {
	pub := t.RootPub
	set := newSignerSet(entries, pub)
	// Whether this chain is a signed one at all: an entirely unsigned ledger
	// is honest (no key was configured), but a single unsigned entry among
	// signed ones is a hole, not a style.
	anySigned := false
	for _, e := range entries {
		if entrySigned(e) {
			anySigned = true
			break
		}
	}
	byHash := make(map[string]Entry, len(entries))
	for _, e := range entries {
		byHash[e.Hash] = e
	}
	var out []ChainCheck
	prevHash := ""
	seen := map[string]bool{}
	seenReview := map[string]bool{}
	for i, e := range entries {
		c := ChainCheck{ScanUID: e.ScanUID, Hash: e.Hash, Commit: e.Bundle.Scan.Commit, KeyID: e.KeyID, Genesis: i == 0, Kind: e.Kind, File: e.File}
		h, herr := EntryHash(e)
		c.HashOK = herr == nil && h == e.Hash
		c.LinkOK = e.Prev == prevHash
		c.Signed = entrySigned(e)
		c.Keyless = e.KeyID == KeyIDSigstore
		// A keyless entry is checked by the repository that signed it and
		// never resolved against the signer set: it holds no key the set
		// could name. keylessProblem also enforces, for EVERY entry, that
		// format 6 and keyid "sigstore" go together.
		keyless, signedBy, keylessChecked, cert := keylessProblem(e, t, integrityOnly)
		var name, keyProblem string
		var key ed25519.PublicKey
		if c.Keyless {
			c.SigOK = keyless == "" && signedBy != ""
			c.SigChecked = keylessChecked
			c.Signer = signedBy
			c.Cert = cert
		} else {
			// The key is resolved BEFORE the signature is checked, from the
			// set as it stands at this entry — never from the entry's own
			// claim.
			name, key, keyProblem = set.resolve(e)
			c.Signer = name
			if e.Signature != "" && key != nil {
				raw, _ := hex.DecodeString(e.Hash)
				sig, _ := hex.DecodeString(e.Signature)
				c.SigOK = ed25519.Verify(key, raw, sig)
				c.SigChecked = true
			}
		}
		// The pin judges only a keyless entry whose bundle verified (cert is
		// set exactly then): a failed bundle keeps its own Problem, and the
		// pin never words a signature that did not verify. pinned is the
		// pin in force at THIS position, read before any signer entry moves
		// the set, so the entry is judged by the rule where it stands.
		pinProblem, pinned, pinChecked := "", false, false
		if c.Keyless && keyless == "" && cert != nil && set.pin != nil {
			pinProblem = PinProblem(set.pin, set.pinFile, *cert, t.Repo)
			pinned, pinChecked = pinProblem == "", set.pinChecked
		}
		shapeProblem := EntryShapeProblem(e)
		changeProblem := ""
		if e.Kind == KindSigner && shapeProblem == "" {
			changeProblem = set.changeProblem(e)
		}
		seedProblem := ""
		if e.Kind == KindCheckpoint && i == 0 && shapeProblem == "" {
			seedProblem = set.seedProblem(e)
		}
		uidOK := true
		if e.Format != Format2 && e.IsScan() && e.Bundle.Scan != (ScanRow{}) {
			uidOK = e.ScanUID == ScanUID(e.Bundle.Scan, e.Pushed) && e.Bundle.Scan.ScanUID == e.ScanUID
		}
		switch {
		case !c.HashOK:
			c.Problem = "entry bytes do not match its hash — edited after it was written"
		case !uidOK:
			c.Problem = "scan_uid does not derive from the entry's scan row and pushed time — the identity was altered, or minted elsewhere"
		case !c.LinkOK:
			c.Problem = fmt.Sprintf("prev %.12s does not name the previous entry (%.12s) — an entry was removed, reordered or inserted", e.Prev, prevHash)
		case keyless != "":
			c.Problem = keyless
		case pinProblem != "":
			c.Problem = pinProblem
		case seedProblem != "" && seedProblem == errCheckpointNotRoot:
			// Before keyProblem: a checkpoint by a non-root key is not "an
			// unregistered key" — the set is empty at a genesis — it is a
			// genesis claiming authority to hand out keys.
			c.Problem = seedProblem
		case keyProblem != "":
			c.Problem = keyProblem
		case e.Signature != "" && key != nil && !c.SigOK && name == "root":
			c.Problem = "signature does not verify under the given key"
		case e.Signature != "" && key != nil && !c.SigOK:
			c.Problem = fmt.Sprintf("signature does not verify under the key registered as %s (%s)", name, e.KeyID)
		case e.Kind == KindCheckpoint && i != 0:
			c.Problem = fmt.Sprintf("a checkpoint at position %d — a checkpoint is a genesis and stands only at the start of a chain", i+1)
		case shapeProblem != "":
			c.Problem = shapeProblem
		case seedProblem != "":
			c.Problem = seedProblem
		case changeProblem != "":
			c.Problem = changeProblem
		case e.Kind == KindSigner:
			c.Note = changeNote(e.Signer)
		case e.Kind == KindCheckpoint:
			c.Note = fmt.Sprintf("chain begins at a checkpoint: %d earlier entries (through %s, head %.12s) are not present", e.Checkpoint.Entries, e.Checkpoint.Through.UTC().Format("2006-01-02"), e.Checkpoint.Head)
		case e.Kind == KindRetract && !seen[e.Retracts]:
			c.Problem = danglingRef(e)
		case e.Kind == KindRetract:
			c.Note = fmt.Sprintf("retracts %.12s: %s", e.Retracts, e.Reason)
		case e.Kind == KindReview:
			rep, cr, hy := e.Review.Counts()
			c.Commit = e.Review.Commit
			c.Note = fmt.Sprintf("review of %s by %s: %d reproduced, %d code-read, %d hypothesis", e.Review.Scope, e.Review.ReviewerModel, rep, cr, hy)
		case e.Kind == KindAdjudication && !seenReview[strings.SplitN(e.Adjudication.Adjudicates, "#", 2)[0]]:
			// The target must be a REVIEW. `seen` held every entry hash, so
			// an adjudication naming a scan — or another adjudication —
			// passed as though a finding had been ruled on. A ruling on
			// something that has no findings is not a ruling.
			c.Problem = danglingRef(e)
		case e.Kind == KindAdjudication:
			c.Note = fmt.Sprintf("%s %s by %s: %s", e.Adjudication.Verdict, shortRef(e.Adjudication.Adjudicates), e.Adjudication.By, e.Adjudication.Reason)
		}
		if e.Format == Format2 && c.Problem == "" {
			c.Note = strings.TrimSpace(c.Note + " · " + Format2 + ": hashed in the sparse form (a recorded false or zero is not distinguished from an absent one) and its scan_uid is not derivable from the entry")
			c.Note = strings.TrimPrefix(c.Note, "· ")
		}
		// Pre-corral-ledger-4 the signer NAME is not covered by the hash, so
		// it is a label the entry asserts about itself rather than something
		// the signature vouches for. Say so, rather than printing it as
		// though it were established.
		// UNSIGNED among signed entries: disclosed, NOT a failure.
		//
		// It was a Problem for one round. That refused a legitimate chain —
		// one that gained a certify key partway, which is what a machine
		// without a key produces and is exactly how CI runs — and because
		// RequireIntactChain now guards checkpoint, append, push and
		// LoadDir, a mixed chain became unusable at all four doors. Caught
		// by CI, which has no key, while every local run passed because this
		// machine has one.
		//
		// A missing signature and a REMOVED one are indistinguishable from
		// inside the file, so the honest thing is to say what is true — this
		// entry is unsigned and its neighbours are not — and let the reader
		// judge. An over-strict fix is worse than the finding it closes; that
		// is now twice in one day.
		if !c.Signed && anySigned && c.Problem == "" {
			c.Note = strings.TrimPrefix(strings.TrimSpace(c.Note+" · UNSIGNED, in a chain whose other entries are signed — it was written where no certify key was configured, or a signature was removed; the chain itself is intact either way"), "· ")
		}
		// Disclosed, not a Problem, for the reason above: a Problem here would
		// let anyone who can write one unsigned file stop every writer.
		if c.Problem == "" && UnsignedRetractionRestores(e, byHash[e.Retracts]) {
			c.Note = strings.TrimPrefix(strings.TrimSpace(c.Note+" · NOT IN FORCE: an unsigned retraction cannot undo a signed "+byHash[e.Retracts].Kind+", because that would put something back into the record on the word of an entry nobody signed; sign it to make it count"), "· ")
		}
		if !KeyIDIsHashed(e.Format) && c.Signed && c.Problem == "" {
			c.Note = strings.TrimPrefix(strings.TrimSpace(c.Note+" · signer name is self-reported: "+e.Format+" does not cover keyid in the hash, so it is not vouched for by the signature (the signature itself is checked)"), "· ")
		}
		// The set moves only on a signer entry that checked CLEAN, and only
		// after its own check: the change cannot vouch for itself, and a
		// tampered or forged one leaves the set as it was.
		if e.Kind == KindSigner && c.Problem == "" {
			set.apply(e.Signer, e.File)
		}
		if e.Kind == KindCheckpoint && i == 0 && c.Problem == "" {
			set.seed(e.Checkpoint.Signers)
		}
		c.Level = levelOf(c, pinned, pinChecked)
		out = append(out, c)
		prevHash = e.Hash
		seen[e.Hash] = true
		if e.Kind == KindReview {
			seenReview[e.Hash] = true
		}
	}
	return out, set
}

// shortRef renders "<hash>#Rn" as "<hash12>#Rn".
func shortRef(ref string) string {
	h, id, _ := strings.Cut(ref, "#")
	if len(h) > 12 {
		h = h[:12]
	}
	if id == "" {
		return h
	}
	return h + "#" + id
}

// danglingRef is the Problem of an entry that names an entry its chain does
// not hold before it: a retraction's target, an adjudication's review. One
// wording for the verifier and for the writer that refuses to place such an
// entry (DanglingRef).
func danglingRef(e Entry) string {
	if e.Kind == KindRetract {
		return fmt.Sprintf("retracts %.12s, which is not an earlier entry of this chain", e.Retracts)
	}
	return "an adjudication of a finding whose review is not an earlier entry of this chain"
}

// DanglingRef says why e cannot be placed after chain, "" when it can: a
// retraction must name an entry of chain, and an adjudication a REVIEW of
// chain. It is the verifier's own rule (Verify refuses a chain that holds
// such an entry), asked BEFORE the entry is written, because afterwards the
// chain does not verify and no writer may extend it. An entry of any other
// kind names no other entry.
func DanglingRef(chain []Entry, e Entry) string {
	var target string
	switch {
	case e.Kind == KindRetract:
		target = e.Retracts
	case e.Kind == KindAdjudication && e.Adjudication != nil:
		target, _, _ = strings.Cut(e.Adjudication.Adjudicates, "#")
	default:
		return ""
	}
	for _, c := range chain {
		if c.Hash == target && (e.Kind == KindRetract || c.Kind == KindReview) {
			return ""
		}
	}
	if e.Kind == KindAdjudication {
		return fmt.Sprintf("%s (it names %.12s)", danglingRef(e), target)
	}
	return danglingRef(e)
}
