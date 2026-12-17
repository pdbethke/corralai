// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"archive/tar"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/pdbethke/corralai/internal/buildstore"
	"github.com/pdbethke/corralai/internal/certify"
	"github.com/pdbethke/corralai/internal/sandbox"
	"github.com/pdbethke/corralai/internal/statedir"
)

// extractCommit resolves ref to a commit sha and materializes that exact
// committed tree into a fresh temp workspace via `git archive` — so the
// checks run against the commit, never the (possibly dirty) working tree.
// The returned cleanup removes the workspace; it is nil when err != nil.
func extractCommit(ref string) (workdir, sha string, cleanup func(), err error) {
	shaOut, err := exec.Command("git", "rev-parse", "--verify", "--quiet", ref+"^{commit}").Output() // #nosec G204,G702 -- fixed "git"; ref is the operator's own certify target (positional CLI arg), passed to git itself for resolution/validation, never a shell
	if err != nil {
		return "", "", nil, fmt.Errorf("resolving %q to a commit (is this a git repo?): %w", ref, err)
	}
	sha = strings.TrimSpace(string(shaOut))
	if sha == "" {
		return "", "", nil, fmt.Errorf("ref %q did not resolve to a commit", ref)
	}

	dir, err := os.MkdirTemp("", "corral-certify-*")
	if err != nil {
		return "", "", nil, fmt.Errorf("creating workspace: %w", err)
	}
	cleanup = func() { _ = os.RemoveAll(dir) }

	cmd := exec.Command("git", "archive", "--format=tar", sha) // #nosec G204,G702 -- fixed "git"; sha is corral's own already-resolved commit (verified by the rev-parse above), never raw operator input
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cleanup()
		return "", "", nil, fmt.Errorf("git archive: %w", err)
	}
	if err := cmd.Start(); err != nil {
		cleanup()
		return "", "", nil, fmt.Errorf("git archive: %w", err)
	}
	if err := extractTar(stdout, dir); err != nil {
		_ = cmd.Wait()
		cleanup()
		return "", "", nil, fmt.Errorf("extracting archive: %w", err)
	}
	// DRAIN BEFORE WAIT. os/exec documents that calling Wait before all reads
	// from a StdoutPipe have completed is incorrect, and extractTar returns as
	// soon as tar.Next reports io.EOF — which happens at the two zero blocks
	// that mark end-of-archive, BEFORE git has finished writing the padding it
	// pads every archive out to. Those unread bytes leave `git archive`
	// blocked on write and Wait blocked on the process: a deadlock, observed
	// here as a test that hung for ten minutes with the goroutine parked in
	// waitid at this exact line.
	//
	// io.Discard, not a buffer: nothing after the archive's end marker is
	// content, and holding it would only reintroduce the unbounded-read
	// problem the tar loop is careful about.
	if _, derr := io.Copy(io.Discard, stdout); derr != nil {
		cleanup()
		return "", "", nil, fmt.Errorf("draining git archive: %w", derr)
	}
	if err := cmd.Wait(); err != nil {
		cleanup()
		return "", "", nil, fmt.Errorf("git archive: %w", err)
	}
	return dir, sha, cleanup, nil
}

// loadLocalCertifyKey resolves the signing key through statedir, the one
// resolution the daemon shares, so the CLI and the daemon sign with the same
// file by default. A key that exists only at the legacy location is REFUSED
// (*statedir.LegacyError) rather than replaced: minting a fresh key beside an
// old one would silently fork the ledger's signer.
func loadLocalCertifyKey() (ed25519.PrivateKey, error) {
	p, err := statedir.Path(statedir.CertifyKey)
	if err != nil {
		return nil, err
	}
	return buildstore.LoadOrCreateSigningKey(p)
}

// signBuildLocally turns a raw build record into a signed, self-verifying
// buildResult using the local key — the same ledger/attestation/DSSE recipe
// as the brain's (both are certify.SignBuild), so a locally-signed record is
// indistinguishable in shape from a brain-signed one and verifies with the
// same certverify.VerifyRecord path. Actor is the fixed local principal
// "corral-certify"; anchoring is never done here (Anchored=false).
func signBuildLocally(rec buildRecord, priv ed25519.PrivateKey) (buildResult, error) {
	const actor = "corral-certify"
	sb, err := certify.SignBuild(certify.BuildRecord{
		Repo: rec.Repo, Commit: rec.Commit, Branch: rec.Branch, Actor: actor,
		Command: rec.Command, ExitCode: rec.ExitCode,
		OutputDigest: rec.OutputDigest, ProducedBy: rec.ProducedBy,
	}, rec.DurationS, priv, actor)
	if err != nil {
		return buildResult{}, err
	}
	pub := priv.Public().(ed25519.PublicKey)
	return buildResult{
		ID: 0, Head: sb.Head, Signature: string(sb.Envelope), Statement: sb.Statement,
		PublicKey: hex.EncodeToString(pub), Steps: sb.Steps, Anchored: false,
	}, nil
}

// writeRecord marshals a signed buildResult into the FULL self-verifying
// record shape `corral certify verify <file>` expects (statement + signature
// + steps + head + public key + Rekor evidence) and writes it to path. Shared
// by both the legacy (--brain, --out) writer and the standalone path so the
// on-disk record shape never drifts between the two.
func writeRecord(path string, res buildResult) error {
	record := map[string]any{
		"statement":  res.Statement,
		"signature":  res.Signature,
		"steps":      res.Steps,
		"head":       res.Head,
		"public_key": res.PublicKey,
		"rekor":      res.Rekor,
		"anchored":   res.Anchored,
	}
	b, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling record: %w", err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil { // #nosec G306 -- the signed record is meant to be shared/attached to CI artifacts, not secret
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// runCertifyPubkey prints the local signing key's Ed25519 public key as hex,
// so an operator can hand it to `corral certify verify <rec> --pubkey <hex>`
// and verify a record completely offline, with no brain round trip.
func runCertifyPubkey(signKey func() (ed25519.PrivateKey, error), stdout, stderr io.Writer) int {
	if signKey == nil {
		signKey = loadLocalCertifyKey
	}
	priv, err := signKey()
	if err != nil {
		fmt.Fprintf(stderr, "corral certify pubkey: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, hex.EncodeToString(priv.Public().(ed25519.PublicKey)))
	return 0
}

// runCertifyStandalone implements the no-brain path: check out ref into a
// clean workspace (never the possibly-dirty working tree), run the check
// jailed, sign the result locally, and write a fully self-verifying record —
// no brain round trip. Fail-closed: a jail error (no sandbox backend, setup
// failure) prints and returns 1 with NO record written, since no check was
// actually (safely) run. A normal failing check still produces a record
// ("did not pass, here's the proof") and returns the check's own exit code.
func runCertifyStandalone(ref string, checkArgv []string, outPath string, net bool, producedByFlag string, run cmdRunner, jail jailRunner, signKey func() (ed25519.PrivateKey, error), stdout, stderr io.Writer) int {
	workdir, sha, cleanup, err := extractCommit(ref)
	if err != nil {
		fmt.Fprintf(stderr, "corral certify: %v\n", err)
		return 1
	}
	defer cleanup()

	repo := ""
	if v, err := run.GitOutput("config", "--get", "remote.origin.url"); err == nil {
		repo = v
	}
	branch := ""
	if v, err := run.GitOutput("rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		branch = v
	}

	command := strings.Join(checkArgv, " ")
	exitCode, combined, dur, jailErr := jail.Run(context.Background(), command, workdir, net, DefaultCertifyTimeout)
	if jailErr != nil {
		// Fail closed: a jail that couldn't even run the check (no sandbox
		// backend, setup failure) is not a certifiable result — never write a
		// record claiming a check ran when it didn't, safely.
		fmt.Fprintf(stderr, "corral certify: running the check in the jail: %v\n", jailErr)
		return 1
	}
	fmt.Fprint(stdout, string(combined))

	sum := sha256.Sum256(combined)
	rec := buildRecord{
		Repo:         repo,
		Commit:       sha,
		Branch:       branch,
		Command:      command,
		ExitCode:     exitCode,
		DurationS:    dur.Seconds(),
		OutputDigest: "sha256:" + hex.EncodeToString(sum[:]),
		ProducedBy:   parseProducedBy(producedByFlag),
	}

	priv, err := signKey()
	if err != nil {
		fmt.Fprintf(stderr, "corral certify: loading the local certify key: %v\n", err)
		return 1
	}
	result, err := signBuildLocally(rec, priv)
	if err != nil {
		fmt.Fprintf(stderr, "corral certify: signing the build record: %v\n", err)
		return 1
	}

	out := outPath
	if out == "" {
		short := sha
		if len(short) > 12 {
			short = short[:12]
		}
		out = fmt.Sprintf("certify-%s.json", short)
	}
	if err := writeRecord(out, result); err != nil {
		fmt.Fprintf(stderr, "corral certify: %v\n", err)
		return exitCode
	}

	status := "pass"
	if exitCode != 0 {
		status = "fail"
	}
	fmt.Fprintf(stdout, "certified %s (%s): %s\n", sha, status, out)
	if exitCode != 0 && !net {
		// The record above says the check failed, which is true. It cannot say
		// whether the missing network is why, so the operator is told it could
		// be: a clean checkout holds no downloaded dependencies.
		fmt.Fprintln(stderr, "corral certify: the check had no network. If it fetches its dependencies, run it again with --net")
	}

	return exitCode
}

// DefaultCertifyTimeout bounds how long the standalone path's jailed check
// may run before sandbox.RunGuarded reports a timeout.
const DefaultCertifyTimeout = 600 * time.Second

// extractTar writes every regular file, directory and symlink in the tar
// stream under dest. Every write goes through an os.Root opened on dest, so
// no entry can land outside it: not by a ".." name, and not by writing
// through a symlink an earlier entry created. Checking the entry's NAME was
// not enough on its own; a link "a" pointing outside dest followed by a file
// "a/x" passed that check and wrote outside dest, on the host, before any
// jail exists. git archive cannot emit that shape, but the guard now belongs
// to this function rather than to git's tree rules.
func extractTar(r io.Reader, dest string) error {
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.FromSlash(strings.TrimSuffix(h.Name, "/"))
		if !filepath.IsLocal(name) {
			return fmt.Errorf("archive entry %q escapes the workspace", h.Name)
		}
		escapes := func(err error) error {
			return fmt.Errorf("archive entry %q escapes the workspace: %w", h.Name, err)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, 0o750); err != nil {
				return escapes(err)
			}
		case tar.TypeReg:
			if dir := filepath.Dir(name); dir != "." {
				if err := root.MkdirAll(dir, 0o750); err != nil {
					return escapes(err)
				}
			}
			mode := os.FileMode(uint32(h.Mode&0o777)) & 0o777 // #nosec G115 -- masked to 9 perm bits before conversion, cannot overflow
			f, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return escapes(err)
			}
			if _, err := io.Copy(f, tr); err != nil { // #nosec G110 -- git archive of the repo's own committed tree, not hostile input
				_ = f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
		case tar.TypeSymlink:
			// Recreate the committed symlink faithfully. The link itself is
			// created inside the root; h.Linkname is the link's content (where
			// it points), not a write path. A later entry that tries to write
			// THROUGH it is refused by the root, and reading through it happens
			// only inside the jail the checks run in. Dropping the link would
			// make the checked-out tree differ from the commit the record is
			// signed against, the one thing this tool must never do.
			if dir := filepath.Dir(name); dir != "." {
				if err := root.MkdirAll(dir, 0o750); err != nil {
					return escapes(err)
				}
			}
			if err := root.Symlink(h.Linkname, name); err != nil {
				return escapes(err)
			}
		case tar.TypeXHeader, tar.TypeXGlobalHeader:
			// pax metadata (git archive emits a global header carrying the
			// commit sha): not a filesystem entry; skip it, don't error.
			continue
		default:
			// Fidelity-by-execution: an entry we can't materialize means the
			// checked-out tree would NOT be the commit we're about to sign a
			// verdict against. Fail loudly rather than certify a partial tree.
			return fmt.Errorf("cannot faithfully materialize archive entry %q (unsupported tar type %d) — refusing to certify a tree that would not match the commit", h.Name, h.Typeflag)
		}
	}
}

// jailRunner runs the certified check inside a sandbox. err is returned ONLY
// when the check could not be jail-run at all (no backend, setup failure) —
// the fail-closed seam; a normal nonzero check exit comes back via exitCode.
type jailRunner interface {
	Run(ctx context.Context, command, workdir string, net bool, timeout time.Duration) (exitCode int, combined []byte, dur time.Duration, err error)
}

// realJail resolves a real isolator (bwrap on linux, etc.) and runs the
// command via sandbox.RunGuarded — the one true "failed run != success"
// home. A nil/unavailable backend fails closed (never an unsandboxed run).
type realJail struct{}

func (realJail) Run(ctx context.Context, command, workdir string, net bool, timeout time.Duration) (int, []byte, time.Duration, error) {
	// CORRALAI_EXEC_BACKEND picks the isolator (bwrap by default). On a host
	// where no real jail is available — a disposable CI container, or a dev box
	// with bwrap locked down — the operator can opt into the "none" backend, but
	// ONLY by also confirming AGENT_EXEC_UNSAFE_HOST=1 (the same conventional
	// confirmation corral-agent uses, and the one sandbox.Resolve's own error
	// message names). Without that explicit opt-in, an unavailable backend still
	// fails closed — this never silently runs unsandboxed.
	iso, err := sandbox.Resolve(sandbox.Config{
		Backend:    os.Getenv("CORRALAI_EXEC_BACKEND"),
		UnsafeHost: os.Getenv("AGENT_EXEC_UNSAFE_HOST") == "1",
	})
	if err != nil {
		return -1, nil, 0, fmt.Errorf("no sandbox backend (refusing to run unsandboxed): %w", err)
	}
	start := time.Now()
	res, err := sandbox.RunGuarded(ctx, command, sandbox.Options{
		Workspace: workdir, Timeout: timeout, Network: net, Backend: iso,
	})
	dur := time.Since(start)
	if err != nil {
		// sandbox.RunGuarded already returns a non-nil err on a timeout (and on
		// any other failed run), so this is the single fail-closed exit — a
		// timed-out or otherwise-unrunnable check never yields a signable result.
		return -1, nil, dur, err
	}
	return res.ExitCode, []byte(res.Output), dur, nil
}
