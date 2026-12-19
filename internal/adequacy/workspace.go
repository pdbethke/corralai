// SPDX-License-Identifier: Elastic-2.0

package adequacy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/pdbethke/corralai/internal/clip"
	"github.com/pdbethke/corralai/internal/lang"
	"github.com/pdbethke/corralai/internal/sandbox"
)

// WorkspaceRunner is a Jail (and Enumerator) that runs against a REAL
// checkout instead of building an isolated workspace: it writes each file
// from the mutant map over the tree, runs the command there, and restores.
//
// It is the substrate for running inside a CI job — a GitHub Actions runner
// is already an ephemeral, isolated VM with the repository checked out and
// the project's own toolchain installed, which is precisely what the bwrap
// jail laboriously reconstructs. The runner IS the isolation boundary, so
// there is nothing to rebuild.
//
// It is NOT a substitute for the jail on a developer's machine or on a
// hosted service running someone else's code: it provides no isolation of
// its own. Use it only where the surrounding environment is already
// disposable.
type WorkspaceRunner struct {
	root      string
	timeout   time.Duration
	maxOutput int // 0 => unbounded (bytes.Buffer, today's behavior); see WithWorkspaceMaxOutput
	// perRunEnv, when set, is called FRESH before EVERY individual command
	// this runner executes (once per applyRunRestore call — see there) to
	// get extra "VAR=value" env assignments plus a cleanup to run once that
	// one command has finished. This is how a language plugin's
	// lang.Plugin.WorkspaceRunEnv reaches this substrate — see
	// WithPerRunEnv's doc comment for why "fresh before every call" (never
	// once for the whole runner's lifetime) is the load-bearing part of
	// this field's contract.
	perRunEnv func() (env []string, cleanup func())
	// mtimeGrain: see WithSourceMtimeGrain.
	mtimeGrain time.Duration
	// treeEnv is set by WithTreeEnv and DELIBERATELY never read by this
	// runner: the option is declared as a WorkspaceOption purely so a caller
	// can pass it in the same list as every other option, but it applies per
	// TREE, which only WorkspacePool knows about. The pool applies the
	// caller's option list to a probe runner, lifts this field out for
	// itself, and composes it with perRunEnv per tree. A WorkspaceRunner
	// constructed directly with WithTreeEnv therefore ignores it — there is
	// exactly one tree in that case and it is the checkout the caller already
	// named. See WithTreeEnv.
	treeEnv func(treeRoot string) []string
	// lockfile is set by WithLockfile and, like treeEnv, read only by
	// WorkspacePool: it is about the copies, and a lone runner has none.
	lockfile string
	// buildDirs is set by WithBuildDirs and, like treeEnv, read only by
	// WorkspacePool.
	buildDirs []lang.BuildDir
}

// WorkspaceOption configures a WorkspaceRunner at construction
// (NewWorkspaceRunner), the same variadic-functional-option shape
// JailOption already uses for bwrapJail (WithReadOnlyBinds/WithMaxOutput).
type WorkspaceOption func(*WorkspaceRunner)

// WithWorkspaceMaxOutput bounds Enumerate's combined stdout+stderr to n
// bytes (head-truncated via sandbox.CappedWriter, sandbox.TruncationMarker
// appended) instead of buffering the command's output into an unbounded
// bytes.Buffer.
//
// The workspace substrate never goes through sandbox.Run/Options.MaxOutput
// at all — it execs the command directly, since the runner's own
// environment (a CI job) IS the isolation boundary, not corral — so nothing
// bounded its output before this option existed. That was fine for
// RunTest's ordinary per-mutant runs (a compiler error or a test failure
// summary is small), but reposcan's coverage pre-flight instruments the
// WHOLE suite and reads back one combined profile: measured against
// google.golang.org/grpc's own `go test ./...` with -coverpkg=./..., that
// profile is 253 MB before reduction, read entirely into memory with no
// cap on this substrate (827 MB peak RSS, vs 96 MB before -coverpkg — see
// go.go's CoverageCmd doc comment for the reduction that also fixes this
// from the other side). Default 0 (via NewWorkspaceRunner without this
// option) preserves today's exact unbounded behavior for every other
// caller — RunTest and RunTestVerbose never accept this option and stay on
// bytes.Buffer unconditionally; only Enumerate consults maxOutput, and only
// a WorkspaceRunner built specifically for the pre-flight call (never the
// one certify_local.go builds for ordinary mutant runs) sets it.
func WithWorkspaceMaxOutput(n int) WorkspaceOption {
	return func(w *WorkspaceRunner) { w.maxOutput = n }
}

// WithPerRunEnv registers f as the runner's per-run environment source,
// called by applyRunRestore immediately before EVERY command it execs —
// RunTest, RunTestVerbose, and Enumerate all funnel through it — never once
// at construction time and reused. That distinction is the entire point:
// this substrate mutates the SAME real checkout in place across the
// baseline, the canary, and every mutant in one audit, so a value computed
// once (e.g. one temp directory) and shared across those calls would still
// let a later call's same-second, same-length write collide with an
// earlier call's own cache entry in that shared directory — see
// lang.Plugin.WorkspaceRunEnv's doc comment for the measured mechanism this
// exists to close (python.go's __pycache__ hole).
//
// f's cleanup return value is invoked once that single command has
// finished (success, failure, or timeout alike — see applyRunRestore),
// before the next call's f() runs.
//
// f is typically a language plugin's WorkspaceRunEnv method value; nil (the
// zero value, never set) means "nothing extra" — every call's cmd.Env stays
// the default (nil, meaning inherit this process's own environment
// unmodified), preserving today's exact behavior for any caller that never
// sets this option.
func WithPerRunEnv(f func() (env []string, cleanup func())) WorkspaceOption {
	return func(w *WorkspaceRunner) { w.perRunEnv = f }
}

// WithSourceMtimeGrain is the grain at which the language's build judges a
// source unchanged by its mtime (lang.SourceMtimeGrain): no file is given
// new bytes within the grain its current ones were written in (waitOutGrain).
// 0 is a language that declares none, whose writes never wait.
func WithSourceMtimeGrain(g time.Duration) WorkspaceOption {
	return func(w *WorkspaceRunner) { w.mtimeGrain = g }
}

// WithTreeEnv supplies extra "VAR=value" env assignments derived from the
// root of the tree a command is about to run in — the seam a caller needs to
// state a rule like "PYTHONPATH must point at THIS copy of the checkout, not
// the original" without knowing how many copies exist or where they are.
//
// It is a WorkspaceOption so callers pass it in the same variadic list as
// WithPerRunEnv and friends, but it is honoured only by WorkspacePool, which
// calls f once per tree and prepends the result to that tree's per-run env
// (tree env first, then the language plugin's own WithPerRunEnv output, so a
// plugin can still override). On a bare WorkspaceRunner it is a NO-OP: a
// single runner has one tree, the root the caller already chose, so there is
// nothing this could tell it that it does not already know.
func WithTreeEnv(f func(treeRoot string) []string) WorkspaceOption {
	return func(w *WorkspaceRunner) { w.treeEnv = f }
}

// defaultWorkspaceTimeout is the wall-clock bound a WorkspaceRunner built
// with timeout <= 0 uses. It mirrors the jail's own default for an
// unspecified timeout (sandbox.RunGuarded substitutes 60s when
// Options.Timeout is zero), so neither substrate can be constructed with "no
// bound at all". In practice the value is always supplied: cmd/corral plumbs
// the run's --timeout (defaulting to 10 minutes) into NewWorkspaceRunner from
// the same place it plumbs it into NewJail.
const defaultWorkspaceTimeout = 60 * time.Second

// NewWorkspaceRunner returns a WorkspaceRunner rooted at root, an existing
// checkout directory, bounding every command it runs to timeout.
//
// The bound is not optional decoration. The jail path passes its construction
// timeout into every sandbox run, so baseline, canary and mutants are all
// bounded there; Score only wraps MUTANT runs in a deadline of its own, and
// on `certify --repo` the surrounding ctx is context.Background() with no
// per-job deadline. Without this field a deadlocking baseline suite — more
// plausible here than in the jail, because this substrate has network — would
// hang the CI job forever instead of producing ErrTestTimeout.
//
// timeout <= 0 means defaultWorkspaceTimeout, never "unbounded".
func NewWorkspaceRunner(root string, timeout time.Duration, opts ...WorkspaceOption) *WorkspaceRunner {
	if timeout <= 0 {
		timeout = defaultWorkspaceTimeout
	}
	w := &WorkspaceRunner{root: root, timeout: timeout}
	for _, o := range opts {
		o(w)
	}
	return w
}

// bound derives the context one command runs under: the runner's own
// wall-clock bound, or the caller's deadline when that is tighter (context's
// own semantics — a derived timeout never extends a parent's).
func (w *WorkspaceRunner) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, w.timeout)
}

// Verify checks that the workspace root exists and is a directory. It is a
// pre-flight sanity check, not a dirty-tree scan: it cannot detect a mutant
// or a stray file left behind by an earlier crashed run, because it has no
// record of what the tree looked like before. That guarantee instead comes
// from applyFiles' restore always running (see RunTest/Enumerate) — Verify
// only catches the case where the configured root is missing or is not a
// directory at all, before the first job wastes time discovering that.
func (w *WorkspaceRunner) Verify() error {
	fi, err := os.Stat(w.root)
	if err != nil {
		return fmt.Errorf("adequacy: workspace %s: %w", w.root, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("adequacy: workspace %s is not a directory", w.root)
	}
	return nil
}

// RestoreError is a run whose overlay could not be fully put back: the
// checkout no longer holds the tree under audit. errors.As finds it.
//
// It REPLACES the error the run itself returned (applyRunRestore) and does
// not wrap it. The two were joined, so a run that timed out and then could
// not be restored still matched ErrTestTimeout, and every caller that asks
// "did it time out" before anything else (a timed-out mutant is a kill, a
// timed-out baseline a report) carried on grading in a tree that was not
// the one under audit (CR-20261214-28). Run is the run's own error, kept
// for the text only.
type RestoreError struct {
	Err error
	Run error
}

func (e *RestoreError) Error() string {
	if e.Run != nil {
		return e.Err.Error() + " (the run itself ended with: " + e.Run.Error() + ")"
	}
	return e.Err.Error()
}
func (e *RestoreError) Unwrap() error { return e.Err }

// savedFile is one entry of the apply/restore ledger: the repo-relative path
// plus enough state to put the checkout back exactly as it was.
type savedFile struct {
	rel      string
	original []byte
	existed  bool
	// mode is the permission bits the file had, for one that existed: the
	// restore puts them back with the bytes.
	mode os.FileMode
}

// mkdirAllTracking creates dir and any missing ancestors of it, opened
// through root so a symlink component cannot smuggle the creation outside
// the checkout, and returns exactly the directories it created — in
// shallow-to-deep order — so a later restore can remove exactly those and
// nothing else. dir "." (the workspace root itself) needs no creation and
// returns (nil, nil).
func mkdirAllTracking(root *os.Root, dir string) ([]string, error) {
	dir = filepath.ToSlash(filepath.Clean(dir))
	if dir == "." || dir == "" {
		return nil, nil
	}
	parts := strings.Split(dir, "/")
	var created []string
	cur := ""
	for _, p := range parts {
		if cur == "" {
			cur = p
		} else {
			cur = cur + "/" + p
		}
		if _, err := root.Stat(cur); err == nil {
			continue // already there; not ours to remove later
		} else if !os.IsNotExist(err) {
			return created, fmt.Errorf("adequacy: checking %s: %w", cur, err)
		}
		if err := root.Mkdir(cur, 0o750); err != nil {
			return created, fmt.Errorf("adequacy: creating %s: %w", cur, err)
		}
		created = append(created, cur)
	}
	return created, nil
}

// applyFiles overlays files onto the checkout and returns a restore func that
// undoes exactly that overlay: an existing file gets its original bytes
// written back; a file that did not exist gets removed; a directory this
// call created to hold a new file is removed too (deepest first, and only if
// still empty — something else may have put content there, in which case
// leaving the directory behind is the safe failure, not a forced delete of
// data this runner didn't write). The caller MUST invoke restore via defer,
// before checking any error from applyFiles itself — the ledger only
// contains entries that were actually applied, so a partial failure still
// unwinds cleanly.
//
// Every filesystem access here goes through an *os.Root opened on w.root,
// never through a plain os.* call joined onto a string path: Root refuses to
// resolve a name — absolute, "..", or a symlink component — that would leave
// the directory tree it was opened on, even though the checkout may contain
// a symlink committed by whoever authored the change under audit. A lexical
// prefix check on the joined path cannot make that guarantee, because it
// only inspects the path string, never what a symlink on disk actually
// points to.
//
// This is the single place the crash-safety guarantee is written: RunTest
// and Enumerate both call it, so a failing command, a timeout, or a panic in
// either method restores the tree the same way.
func (w *WorkspaceRunner) applyFiles(files map[string]string) (restore func() error, err error) {
	root, rerr := os.OpenRoot(w.root)
	if rerr != nil {
		return func() error { return nil }, fmt.Errorf("adequacy: opening workspace %s: %w", w.root, rerr)
	}

	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	// Sorted for a deterministic apply order, so a failure midway leaves a
	// reproducible state rather than a map-order-dependent one.
	sort.Strings(keys)

	var fileLedger []savedFile
	var dirsCreated []string // shallow-to-deep creation order
	// restore REPORTS what it could not put back. It used to discard every
	// error, so a command that replaced an overlaid file with a directory
	// left the directory in place on a run that still read pass=true,
	// err=nil (an outside Codex review, 2026-09-23). A file restore that
	// fails means the tree the next run sees is not the tree under audit,
	// and the caller must say so rather than return the run's result.
	restore = func() error {
		defer func() { _ = root.Close() }()
		var errs []error
		// Reverse order, so nested creations unwind cleanly.
		for i := len(fileLedger) - 1; i >= 0; i-- {
			s := fileLedger[i]
			if s.existed {
				// The original is written back every time, as it always was
				// (a build that reads mtimes sees every restore). A write
				// that is REFUSED is a failure only when the file does not
				// already hold its original bytes: a file the overlay could
				// not write (0444) refuses the restore's write as well, and
				// that was reported as a tree that could not be put back
				// when nothing in it had changed (CR-20261214-30).
				waitOutGrain(root, s.rel, s.original, w.mtimeGrain)
				if werr := root.WriteFile(s.rel, s.original, s.mode); werr != nil {
					if cur, cerr := root.ReadFile(s.rel); cerr != nil || !bytes.Equal(cur, s.original) {
						errs = append(errs, fmt.Errorf("adequacy: restoring %s: %w", s.rel, werr))
						continue
					}
				}
				// The mode is put back with the bytes. WriteFile keeps the
				// mode of a file that is there and gives its own argument,
				// less the umask, to one it creates, so a 0755 file the
				// command deleted or replaced came back unexecutable.
				if fi, serr := root.Stat(s.rel); serr != nil {
					errs = append(errs, fmt.Errorf("adequacy: restoring %s: %w", s.rel, serr))
				} else if fi.Mode().Perm() != s.mode {
					if cerr := root.Chmod(s.rel, s.mode); cerr != nil {
						errs = append(errs, fmt.Errorf("adequacy: restoring the mode of %s: %w", s.rel, cerr))
					}
				}
				continue
			}
			// Already gone is restored: the command may delete a file it was
			// handed, and absent is exactly the state to put back.
			if rerr := root.Remove(s.rel); rerr != nil && !os.IsNotExist(rerr) {
				errs = append(errs, fmt.Errorf("adequacy: removing %s, which this run created: %w", s.rel, rerr))
			}
		}
		// Deepest directory first; Remove no-ops (returns an error we
		// discard) if anything else left the directory non-empty — a stray
		// directory is a smaller failure than deleting data we didn't write,
		// and an empty directory changes no file the audit reads.
		for i := len(dirsCreated) - 1; i >= 0; i-- {
			_ = root.Remove(dirsCreated[i])
		}
		return errors.Join(errs...)
	}

	for _, rel := range keys {
		if filepath.IsAbs(rel) {
			return restore, fmt.Errorf("adequacy: workspace path %q is absolute", rel)
		}
		// A DANGLING SYMLINK IS NOT AN ABSENT FILE. ReadFile follows the link
		// and reports not-exist, so the path was treated as new: the write
		// went THROUGH the link and created its target, and the restore then
		// removed the link and left the target holding mutant bytes (corral
		// review, codex:gpt-6-astra, R2). Refused before anything is written,
		// so the tree is left exactly as it was. A symlink to a file that
		// exists still round-trips: its target's bytes are what is saved and
		// written back.
		if fi, lerr := root.Lstat(rel); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			if _, serr := root.Stat(rel); serr != nil && os.IsNotExist(serr) {
				return restore, fmt.Errorf("adequacy: workspace path %q is a symlink to a file that does not exist; refusing to overlay through it", rel)
			}
		}
		orig, rerr := root.ReadFile(rel)
		existed := rerr == nil
		if rerr != nil && !os.IsNotExist(rerr) {
			return restore, fmt.Errorf("adequacy: reading %s: %w", rel, rerr)
		}
		if !existed {
			created, merr := mkdirAllTracking(root, filepath.Dir(filepath.FromSlash(rel)))
			if merr != nil {
				return restore, fmt.Errorf("adequacy: creating parent of %s: %w", rel, merr)
			}
			dirsCreated = append(dirsCreated, created...)
		}
		var mode os.FileMode
		if existed {
			fi, serr := root.Stat(rel)
			if serr != nil {
				return restore, fmt.Errorf("adequacy: reading the mode of %s: %w", rel, serr)
			}
			mode = fi.Mode().Perm()
		}
		fileLedger = append(fileLedger, savedFile{rel: rel, original: orig, existed: existed, mode: mode})
		waitOutGrain(root, rel, []byte(files[rel]), w.mtimeGrain)
		if werr := root.WriteFile(rel, []byte(files[rel]), 0o600); werr != nil {
			return restore, fmt.Errorf("adequacy: writing %s: %w", rel, werr)
		}
	}
	return restore, nil
}

// waitOutGrain returns once writing data to rel would give the file an
// mtime in a later grain (whole seconds, for a grain of one) than the one it
// has: at once for no grain, when rel does not exist, when it already holds
// data, or when it was last written in an earlier grain.
//
// A build that judges a source unchanged by its mtime at a coarse grain
// keeps the object compiled from the bytes before a change made within that
// grain: Swift 6.3.2's did at one second (lang.SourceMtimeGrainer on the
// Swift plugin says what was run). A mutant's run stopped at its first
// failing test is short, and the original restored at once then ran the
// mutant's code; in the other direction a mutant written in its original's
// grain could be graded as the original. So every write and restore of the
// workspace goes after the file's grain, for a language that declares one
// (WithSourceMtimeGrain). It costs at most one grain per write, and only to a
// run shorter than that.
func waitOutGrain(root *os.Root, rel string, data []byte, grain time.Duration) {
	if grain <= 0 {
		return
	}
	fi, err := root.Stat(rel)
	if err != nil {
		return
	}
	if cur, rerr := root.ReadFile(rel); rerr == nil && bytes.Equal(cur, data) {
		return
	}
	// fileClockLag past the boundary: the kernel stamps a write from its
	// coarse clock, which trails the one time.Now reads by up to a tick, so a
	// write made the instant the grain turns can still be stamped with the
	// grain before (seen in this function's test until the margin was added).
	next := fi.ModTime().Truncate(grain).Add(grain + fileClockLag)
	if wait := time.Until(next); wait > 0 {
		time.Sleep(wait)
	}
}

// fileClockLag is how far past a grain's boundary waitOutGrain writes: well
// above a kernel tick (1 to 10 ms), which is what the coarse clock that
// stamps files may trail by.
const fileClockLag = 50 * time.Millisecond

// RunTest applies files over the checkout, runs testCmd in it, and restores.
//
// Restoration runs via defer so it survives a failing command, a timeout, and
// a panic. A file that did not exist before is REMOVED rather than left as a
// stray, because a leftover file is indistinguishable from part of the repo.
func (w *WorkspaceRunner) RunTest(ctx context.Context, files map[string]string, testCmd []string) (bool, error) {
	code, err := w.applyRunRestore(ctx, files, testCmd, nil, nil)
	return code == 0, err
}

// RunTestVerbose is RunTest that ALSO returns the command's combined
// stdout+stderr, the same contract the jail's own RunTestVerbose has.
//
// advpool's compile-verify path type-asserts its Jail to this optional
// interface and, when the assertion fails, degrades to a bare pass/fail — so
// the test-writer is told "does not compile" with no compiler output to fix
// itself from, and spends retries repeating the same mistake. Implementing it
// here keeps that feedback on the substrate whose pitch is cost.
//
// Output is returned even on a non-nil error, so a timeout still carries
// whatever the command printed before it was killed.
func (w *WorkspaceRunner) RunTestVerbose(ctx context.Context, files map[string]string, testCmd []string) (bool, string, error) {
	var out bytes.Buffer
	code, err := w.applyRunRestore(ctx, files, testCmd, &out, &out)
	return code == 0, out.String(), err
}

// RunTestDetailed is RunTestVerbose handing the output back as BYTES, capped
// to the last maxDetailedOutput of it — the adequacy.DetailedJail contract the
// scorer uses to name the test that killed a mutant.
//
// The tail, not the head: a runner puts its failure SUMMARY last (pytest's
// "short test summary info", `go test`'s FAIL lines), so a run that printed
// megabytes of trace still yields the half that can answer "which test".
//
// The cap is enforced AS THE BYTES ARRIVE (tailWriter), not by trimming a
// buffer afterwards. This runs once per mutant, in every tree, concurrently;
// buffering the whole run first held every byte a stack-trace-heavy suite
// printed, dozens of times over, to return 64 KiB of it. See tailWriter's
// own doc.
//
// A NOTE ON WHAT THIS COSTS, since it is not free the way "discard the
// output" is. Handing applyRunRestore a non-nil writer makes os/exec give the
// child an OS PIPE (a nil writer gets /dev/null and no goroutine at all), and
// cmd.Wait then blocks on a copying goroutine that only finishes when every
// holder of the write end closes it. A grandchild the suite leaves running
// inherits that descriptor and would otherwise hold Wait open past the
// deadline, forever. What bounds it is sandbox.GuardProcess's WaitDelay,
// applied in applyRunRestore — see the comment there, and GuardProcess's own.
// So the detailed path is safe, but it is safe BECAUSE of that guard, not
// because the capture is small: do not remove the guard on the grounds that
// this runner has a timeout.
//
// Output rides along even on a non-nil error, exactly as RunTestVerbose does.
func (w *WorkspaceRunner) RunTestDetailed(ctx context.Context, files map[string]string, testCmd []string) (bool, []byte, error) {
	out := newTailWriter(maxDetailedOutput)
	code, err := w.applyRunRestore(ctx, files, testCmd, out, out)
	return code == 0, out.Bytes(), err
}

// RunTestEnds is RunTestVerbose keeping both ends of the run's output, the
// first maxEndsHead bytes and the last maxDetailedOutput: the EndsJail
// contract. Bounded as the bytes arrive (clip.EndsWriter), for the reason
// RunTestDetailed's doc gives. It is the same capture the bwrap jail's
// RunTestEnds makes, so a run reads the same on either substrate.
func (w *WorkspaceRunner) RunTestEnds(ctx context.Context, files map[string]string, testCmd []string) (bool, string, error) {
	out := clip.NewEndsWriter(maxEndsHead, maxDetailedOutput)
	code, err := w.applyRunRestore(ctx, files, testCmd, out, out)
	return code == 0, out.String(), err
}

// applyRunRestore is the single implementation of this runner's
// apply/run/restore discipline: overlay files onto the checkout, run cmd in
// it under the runner's wall-clock bound, and restore via defer — so a
// failing command, a timeout, and a panic all unwind the tree identically.
// RunTest, RunTestVerbose and Enumerate differ ONLY in which streams they
// capture, which is what stdout/stderr (either may be nil, meaning discard)
// express. A non-zero exit is a RESULT, not an error, for all three.
// The returned int is the command's exit code (0 for success), or -1 when
// the process did not exit normally at all (a timeout, or the command could
// not be run) — the caller never mistakes -1 for a genuine exit(-1).
func (w *WorkspaceRunner) applyRunRestore(ctx context.Context, files map[string]string, cmdArgv []string, stdout, stderr io.Writer) (code int, err error) {
	if len(cmdArgv) == 0 {
		return -1, errors.New("adequacy: workspace runner needs a command")
	}

	restore, err := w.applyFiles(files)
	// A restore that could not complete OVERRIDES whatever the run returned:
	// a pass measured in a tree that cannot be put back is not a result, and
	// the next mutant would be graded against the wrong source. Typed, so a
	// caller that would otherwise carry on past a failed run can tell this
	// apart from one (WorkspacePool.MeasureRebuild).
	defer func() {
		if rerr := restore(); rerr != nil {
			code = -1
			err = &RestoreError{Err: rerr, Run: err}
		}
	}()
	if err != nil {
		return -1, err
	}

	// A run Score asked to stop at its first failing test (a FailFastRun's
	// StopAt, on ctx) runs line-buffered under stdbuf, and its output is
	// watched: the first line that matches kills it with every process it
	// started, as a timeout does, and the run is a failing one (stopped,
	// below). StopsAtLine told Score this runner can; if stdbuf has gone
	// since, the run is not made at all, rather than made unwatched while the
	// report says mutant runs stopped at their first failure.
	// The run's own temporary directory (lang.RunTmpDirVar, set below),
	// removed when the run has ended, when every process it started has been
	// killed or has exited.
	runTmp, terr := os.MkdirTemp("", "corral-run-")
	if terr != nil {
		return -1, fmt.Errorf("adequacy: making this run's temporary directory: %w", terr)
	}
	defer func() { _ = os.RemoveAll(runTmp) }()

	stop := stopAtFrom(ctx)
	if stop != nil {
		tmpdir, hasTmpdir := os.LookupEnv("TMPDIR")
		lb, lerr := lineBufferedArgv(cmdArgv, tmpdir, hasTmpdir)
		if lerr != nil {
			return -1, fmt.Errorf("adequacy: this run was to stop at its first failing test: %w", lerr)
		}
		cmdArgv = lb
	}

	ctx, cancel := w.bound(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, cmdArgv[0], cmdArgv[1:]...) // #nosec G204 -- the project's own command, supplied by its workflow
	cmd.Dir = w.root
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	stopped := new(atomic.Bool)
	if stop != nil {
		cmd.Stdout, cmd.Stderr, stopped = watchRun(stdout, stderr, stop, func() { sandbox.StopRun(cmd) })
	}
	// perRunEnv is called FRESH for THIS call only — never once for the
	// runner's whole lifetime — and its cleanup runs before applyRunRestore
	// returns, regardless of how the command exited. See WithPerRunEnv's
	// doc comment for why per-call freshness (not just "set once, reused")
	// is what actually closes the hole it exists for.
	// Never corral's own secrets. The project's suite gets the host
	// environment it needs to run, minus every provider key and token corral
	// holds — see sandbox.ScrubbedEnviron. Set unconditionally: a nil
	// cmd.Env inherits the process environment whole, keys included.
	cmd.Env = sandbox.ScrubbedEnviron()
	// corral's own wrappers (the record hook, the coverage scripts, stdbuf)
	// make their temporary files in runTmp, made for this run and removed
	// here, not in the host's temporary directory: their EXIT traps do not
	// run when a run is killed, and a timed-out or stopped run left one
	// directory behind each time (lang.RunTmpDirVar). Appended last, so an
	// operator's own value of the variable is never the one used: os/exec
	// keeps the last value of a repeated key.
	cmd.Env = append(cmd.Env, lang.RunTmpDirVar+"="+runTmp)
	if stop != nil {
		cmd.Env = append(cmd.Env, "TMPDIR="+runTmp) // stdbuf's alone: lineBufferedArgv puts the command's back
	}
	if w.perRunEnv != nil {
		extra, envCleanup := w.perRunEnv()
		defer envCleanup()
		if len(extra) > 0 {
			cmd.Env = append(cmd.Env, extra...)
		}
	}
	// The wall-clock bound above is only a bound on the CONTEXT; without
	// these three guards it is not a bound on the call. This substrate execs
	// the command directly (the CI runner is the isolation boundary, so
	// nothing here goes through sandbox.Run), and stdout/stderr are plain
	// io.Writers, so os/exec hands the child an OS pipe and copies from it in
	// a goroutine that cmd.Wait blocks on. A grandchild that outlives the
	// command inherits the write end and keeps that goroutine — and therefore
	// Wait — alive FOREVER, deadline or no deadline. An ordinary suite that
	// leaves a background worker running is enough to trigger it. See
	// sandbox.GuardProcess.
	sandbox.GuardProcess(cmd)
	runErr := cmd.Run()
	// Whatever the command left running goes with it, however it ended. A
	// timeout or a stop line already killed the group; a command that exited
	// on its own had not, and the background process it left (a watcher, a
	// dev server, a daemonised build) stayed in the checkout the next mutant
	// is written to and graded in (CR-20261214-29).
	sandbox.KillLeftovers(cmd)
	// Order matters, and this check comes FIRST. Once WaitDelay exists, Wait
	// can return late for a reason that has nothing to do with the command:
	// the command exited on its own schedule and a leaked descendant held the
	// pipe until either WaitDelay or the deadline force-closed it. In that
	// case the command's own exit status is the honest answer, and
	// ErrTestTimeout would be a claim about the command that is simply false
	// ("corral could not run your suite" for a suite that ran and passed).
	//
	// st.Exited() is precisely the distinction: it is true only for a process
	// that reached exit() itself, and false for one the cancel func killed —
	// so a genuinely hanging command still falls through to ErrTestTimeout
	// below, exactly as before.
	//
	// A run whose watch fired is a failing run even if it reached exit()
	// itself: it printed the line that says a test failed, and may have
	// exited, with any code, before the kill reached it. Read as its exit
	// code, a stop line the healthy suite prints could pass Score's proof of
	// it whenever the suite ended first, and stop every mutant's run.
	if st := cmd.ProcessState; st != nil && st.Exited() && !stopped.Load() {
		return st.ExitCode(), nil // a non-zero exit is a RESULT, not an error
	}
	if cerr := ctx.Err(); cerr != nil {
		// CANCELLED IS NOT TIMED OUT. Score turns a timed-out BASELINE into
		// Report{CompliantPass: false} with no error — "your suite does not
		// pass unmutated" — and a caller then records BaselineFailed for
		// the file, or a flaky baseline, or in certify --local signs it.
		// A Ctrl-C or SIGTERM during the baseline is none of those things;
		// it is a run that was stopped, and the bwrap path already says so
		// (sandbox.go classifies cancellation as its own error). This path
		// did not get that fix, so the workspace substrate could write a
		// false record on every interrupted scan.
		if errors.Is(cerr, context.DeadlineExceeded) {
			return -1, ErrTestTimeout
		}
		return -1, fmt.Errorf("adequacy: run cancelled before it could be graded: %w", cerr)
	}
	if stopped.Load() {
		// Stopped by its own watch, at a line that says a test failed: a
		// failing run, as the runner's own fail-fast flag would have ended
		// it. After the context checks, so an operator's interrupt or the
		// deadline still reads as what it is.
		return 1, nil
	}
	if runErr != nil {
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			return -1, nil // a non-zero exit is a RESULT, not an error — Exited() above normally already caught it
		}
		return -1, fmt.Errorf("adequacy: running the command: %w", runErr)
	}
	return 0, nil
}

// StopsAtLine is nil when this runner can stop a run at a line its output
// prints (StopAtLineJail): when stdbuf is on PATH to line-buffer the run, and
// a stopped run's every process can be killed (sandbox.KillsWholeTree): with
// only its process group killed, a test process in a group of its own, as
// swift test's runner is, would go on running in the tree the next mutant is
// graded in.
func (w *WorkspaceRunner) StopsAtLine() error {
	if !sandbox.KillsWholeTree() {
		return errNoTreeKill
	}
	_, err := lineBufferedArgv([]string{"true"}, "", false)
	return err
}

// Enumerate applies files over the checkout, runs cmd in it capturing
// stdout, and restores — the same apply/run/restore discipline RunTest uses,
// via the same applyFiles helper, so a matrix enumeration leaves the tree in
// exactly the state RunTest would. A non-zero exit is a RESULT here too (the
// caller wants whatever the command printed, e.g. a test listing that a
// mutant made incomplete), not an error.
func (w *WorkspaceRunner) Enumerate(ctx context.Context, files map[string]string, cmd []string) (string, error) {
	if w.maxOutput > 0 {
		buf := sandbox.NewCappedWriter(w.maxOutput)
		_, err := w.applyRunRestore(ctx, files, cmd, buf, nil)
		return buf.String(), err
	}
	var stdout bytes.Buffer
	_, err := w.applyRunRestore(ctx, files, cmd, &stdout, nil)
	return stdout.String(), err
}

// EnumerateDetailed is Enumerate's optional richer twin — the seam
// reposcan.CollectSelectionEvidence uses (structurally, see its unexported
// detailedRunner) to tell "the instrumented run succeeded and had nothing
// to print" from "it failed before it could print anything, and here is
// why". Unlike Enumerate, it also captures stderr — Enumerate discards it
// (nil) — and reports the exit code.
//
// stdout is capped exactly the way Enumerate's is (WithWorkspaceMaxOutput);
// stderr is capped separately to a fixed tail (tailWriter, the same
// discipline RunTestDetailed uses): diagnostics only ever need the end of
// it, and holding an unbounded copy would reopen the memory problem
// WithWorkspaceMaxOutput exists to close.
func (w *WorkspaceRunner) EnumerateDetailed(ctx context.Context, files map[string]string, cmd []string) (sandbox.EnumerateResult, error) {
	stderrTail := newTailWriter(maxDetailedOutput)
	var out string
	var code int
	var err error
	if w.maxOutput > 0 {
		buf := sandbox.NewCappedWriter(w.maxOutput)
		code, err = w.applyRunRestore(ctx, files, cmd, buf, stderrTail)
		out = buf.String()
	} else {
		var stdout bytes.Buffer
		code, err = w.applyRunRestore(ctx, files, cmd, &stdout, stderrTail)
		out = stdout.String()
	}
	return sandbox.EnumerateResult{Output: out, Stderr: string(stderrTail.Bytes()), ExitCode: code}, err
}
