// SPDX-License-Identifier: Elastic-2.0

package adequacy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pdbethke/corralai/internal/lang"
	"github.com/pdbethke/corralai/internal/sandbox"
	"github.com/pdbethke/corralai/internal/treedirs"
)

// Disclosure is what the verdict and the report say about concurrency: how
// many private trees the run actually got, and — when that is one — WHY.
//
// It exists because the downgrade is silent otherwise. A pool that could not
// copy the checkout still runs, correctly, at concurrency 1; without the note
// the operator sees a slow audit and no reason for it, and a report that
// claims nothing about the substrate it ran on.
type Disclosure struct {
	Trees int // 1 when downgraded
	// Note says WHY when Trees is 1 after a downgrade. When Trees > 1 it
	// says what the trees do not have in common with the checkout that a
	// reader would otherwise assume: the build directories each tree builds
	// for itself (ownBuildNote) and a lockfile git ignores that was copied
	// into each tree anyway (WithLockfile), or "" when there are none.
	Note string
	// Shared names the dependency directories (in symlinkedDepDirs order)
	// that exist at the checkout and were SYMLINKED into every tree rather
	// than copied. It is populated whenever such links were made — including
	// on a healthy Trees > 1 pool — and is nil for a pool of one, which links
	// nothing because it runs on the checkout itself.
	//
	// It is disclosure, not decoration: these directories are the one thing
	// the trees do NOT hold privately. A suite that writes into its own
	// .venv/node_modules/.tox during a run is writing through a shared link
	// into the operator's real checkout, and that is a channel between trees
	// the isolation argument otherwise rules out. The report has to be able
	// to say which ones they were.
	Shared []string
	// CopyDuration is how long copying the checkout into N private trees
	// took, and ProbeDuration how long the concurrency probe's 2N suite
	// invocations took. Together they are the price of parallelism paid
	// BEFORE a single mutant is scored, and both were unmeasured: a file
	// whose audit spent minutes on setup reported only its dev pass, so the
	// minutes had nowhere to appear.
	//
	// Both are ZERO for a pool of one, which copies nothing and probes
	// nothing — and zero here is recorded as SQL NULL downstream, never as a
	// setup that was free. On a DOWNGRADE they are non-zero and honest: the
	// copies were made and the probe did run; the answer was simply that the
	// trees could not be used.
	CopyDuration  time.Duration
	ProbeDuration time.Duration
	// RebuildDuration is how long MeasureRebuild's one run took, set by the
	// caller that ran it (it runs after Probe, on the pool Probe returned).
	// Zero for a language that measures no rebuild run. Like the two above
	// it is time spent before a single mutant is scored, passed or failed.
	RebuildDuration time.Duration
}

// maxUniverseBytes bounds the checkout a pool is willing to copy N times.
// Above it the copies are the dominant cost of the audit rather than a
// rounding error against the suite runtime the parallelism exists to overlap,
// so the pool downgrades to the checkout itself and says so.
const maxUniverseBytes = 2 << 30 // 2 GiB

// symlinkedDepDirs are the dependency trees every pool tree gets a link to
// rather than a copy: treedirs' SharedDependencies, sorted because a map has
// no order and Disclosure.Shared reports them in this one. Why those and not
// .tox (a run writes into it) is on that function.
var symlinkedDepDirs = sortedKeys(treedirs.SharedDependencies())

// copiedDepEntries is, per shared dep dir name, the entries a tree copies
// instead of linking: treedirs' CopyPerTree, read once like the names above.
var copiedDepEntries = treedirs.CopyPerTree()

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// WorkspacePool is a Jail backed by N private copies of one checkout. Each
// RunTest borrows a free tree, applies the files there, runs, restores, and
// returns it — so adequacy.Score's WithConcurrency becomes safe on the
// workspace substrate, which a single WorkspaceRunner can never make it (it
// mutates ONE tree in place with no mutex; two concurrent runs interleave
// their mutants and every verdict after that is fiction).
//
// With n == 1 it IS a WorkspaceRunner on the checkout: no copy, nothing to
// clean up, and Close is a no-op on the operator's own tree.
type WorkspacePool struct {
	// runners holds one runner per tree, in tree order, for treeRoots,
	// Verify and Enumerate. Ownership for RUNS is handed out through free.
	runners []*WorkspaceRunner
	// free is the borrow queue: a receive takes a tree out of circulation for
	// the duration of one run, a send puts it back. A channel rather than a
	// mutex+slice because a borrower must BLOCK when every tree is busy,
	// which is exactly how Score's concurrency limiter and this pool's size
	// stay consistent even when the caller sets them differently.
	free chan *WorkspaceRunner
	// temps are the directories Close removes. Empty for a pool of one: root
	// belongs to the operator and is NEVER removed.
	temps []string

	// root, timeout and opts are the construction inputs, retained so a
	// caller that has to DOWNGRADE mid-flight (a copy went bad, the operator
	// capped concurrency) can rebuild a one-tree pool on the same checkout
	// with the same configuration instead of threading all three through its
	// own call stack alongside the pool.
	root    string
	timeout time.Duration
	opts    []WorkspaceOption

	// copyDuration is what building this pool's trees cost, retained for the
	// same reason `shared` is: Probe returns a FRESH Disclosure, and a
	// caller that records only the probe's answer must not lose the half of
	// the cost that was paid before the probe ran.
	copyDuration time.Duration

	// shared is the Disclosure.Shared this pool was built with, retained so
	// Probe can restate it on the disclosure it returns: the dep dirs stay
	// shared for as long as these trees do, and a caller that records only
	// the probe's answer must not lose that half of the disclosure.
	shared []string

	// note is the Disclosure.Note this pool was built with (joinNotes),
	// retained for the reason shared is: Probe restates it when it keeps the
	// trees.
	note string

	// rebuild is the rebuild run MeasureRebuild timed and the probe it ran;
	// nil until one passed. Written once before scoring and read by every
	// concurrent cap and re-probe Score makes, hence atomic, and one pointer
	// so the duration and the probe are never read from two different runs.
	rebuild atomic.Pointer[rebuildRun]
}

// rebuildRun is one passing rebuild run (MeasureRebuild): how long it took,
// and the probe it ran, with the file and the code it was built from.
type rebuildRun struct {
	took                    time.Duration
	path, compliant, probed string
}

// The pool reports a warm duration, so Score reads a measured rebuild run
// through the same door it reads a warmed run cache's (WarmDurationJail).
var _ WarmDurationJail = (*WorkspacePool)(nil)

// And the probe that run made, so Score confirms a timed-out mutant's kill on
// a run that pays the same rebuild (RebuildProbeJail).
var _ RebuildProbeJail = (*WorkspacePool)(nil)

// The pool must be substitutable for a WorkspaceRunner everywhere one is used
// today, so every interface a caller may assert is asserted here at COMPILE
// time — a missing method would otherwise degrade silently at run time (a
// failed type assertion in advpool costs the test-writer its compiler output;
// a missing Enumerate costs reposcan its coverage pre-flight) rather than
// failing the build.
var (
	_ Jail       = (*WorkspacePool)(nil)
	_ Enumerator = (*WorkspacePool)(nil)
	// advpool's verboseJail is unexported, so the method set is asserted
	// against a local interface literal of the identical shape.
	_ interface {
		RunTestVerbose(ctx context.Context, files map[string]string, cmd []string) (bool, string, error)
	} = (*WorkspacePool)(nil)
)

// NewWorkspacePool builds a pool of n private trees copied from the checkout
// at root, each a WorkspaceRunner bounded by timeout and configured with
// opts.
//
// The construction is best-effort by design: every reason it cannot give the
// caller n trees produces a working pool of ONE (the checkout itself) plus a
// Disclosure saying why, never an error — an audit that runs slowly and says
// so beats an audit that refuses to run. err is reserved for a failure that
// leaves nothing usable at all.
//
//   - n <= 1: the checkout itself, no copy, Disclosure{Trees: 1}.
//   - root is not inside a git work tree (or git is missing): there is no
//     authority on what the checkout CONTAINS — copying a raw walk would
//     drag in build output, caches and dep trees — so Trees: 1, note
//     "not a git work tree".
//   - the universe exceeds 2 GiB: Trees: 1, note "checkout over 2 GiB".
//   - git lists files under one of the audited language's build directories
//     (WithBuildDirs; one git does not ignore): Trees: 1, the note naming
//     the directory. A copy would carry the checkout's build output into
//     every tree. Copying the universe without it instead would need
//     reposcan.TreeDigest to leave it out in lockstep (see gitUniverse), and
//     is not done.
//   - a lockfile was declared (WithLockfile), is not in the universe, and is
//     not a regular file inside root to copy into each tree from the
//     checkout: Trees: 1, the note naming the file. (One git ignores but the
//     checkout holds is copied, and the trees' note says so.)
//
// WithTreeEnv is lifted out of opts and honoured here, per tree; every other
// option is passed through to each tree's NewWorkspaceRunner unchanged.
func NewWorkspacePool(ctx context.Context, root string, n int, timeout time.Duration, opts ...WorkspaceOption) (*WorkspacePool, Disclosure, error) {
	// Absolute from here on. The dep-dir symlinks below carry root as their
	// TARGET, and `--repo .` hands us "." — a link whose target is the relative
	// ".venv" resolves inside the tree, to itself, and every command run
	// through it dies with ELOOP. The first real run found this; the probe
	// downgraded correctly and the disclosure said why, which is the only
	// reason it was a slow run and not a wrong one.
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	// The probe exists to read the two env-shaped options back out: they are
	// opaque funcs, so there is no way to inspect the list without applying
	// it. Applying it to a throwaway runner is that inspection.
	probe := &WorkspaceRunner{}
	for _, o := range opts {
		o(probe)
	}
	treeEnv, plugEnv := probe.treeEnv, probe.perRunEnv

	single := func(note string) (*WorkspacePool, Disclosure, error) {
		// A pool of one links nothing — it IS the checkout — so Shared stays
		// nil no matter what dep dirs are present.
		//
		// And it carries NO TREE ENV, which is the whole point of passing nil
		// here rather than treeEnv. WithTreeEnv describes what a COPY needs in
		// order to behave like the checkout: its own root on PYTHONPATH so it
		// cannot import the original through an editable install's .pth, and
		// its own SHARE of the box (GOMAXPROCS, -p) because it is one of N.
		// Applied to the operator's real checkout, both are wrong and both
		// are harmful — the run would be pinned to cores/N with no other tree
		// to yield to (SLOWER than never having tried to parallelise), and a
		// PYTHONPATH would be injected into a suite that never asked for one.
		//
		// This is the path every downgrade lands on, including Probe's: the
		// contract is that a pool of one on root is today's WorkspaceRunner,
		// byte for byte, and an env the caller only meant for copies would
		// break that silently.
		p := newPool(root, []string{root}, nil, timeout, nil, plugEnv, opts)
		return p, Disclosure{Trees: 1, Note: note}, nil
	}

	if n <= 1 {
		return single("")
	}
	if !insideGitWorkTree(root) {
		return single("not a git work tree")
	}
	universe, size, err := gitUniverse(root)
	if err != nil {
		return single("git could not list the checkout: " + err.Error())
	}
	links := depDirLinks(root)
	if size > maxUniverseBytes {
		return single("checkout over 2 GiB")
	}
	copiedBuild, ownBuild := buildDirsIn(probe.buildDirs, universe, links)
	if len(copiedBuild) > 0 {
		return single(strings.Join(copiedBuild, ", ") + " is build output that git does not ignore, so it would be copied into every tree instead of each tree building its own; ignoring it in git gives each tree a build of its own")
	}
	// The lockfile every tree must hold. One git ignores (Cargo.lock in most
	// Rust libraries) is copied from the checkout into each tree beside the
	// universe: it is the checkout's own resolution, which every run on the
	// checkout reads, so a tree holding it builds what the checkout builds.
	// reposcan.TreeDigest does not key on it, any more than it did on the
	// checkout's own ignored copy: a change to an ignored lockfile alone
	// (`cargo update`) leaves the selection cache's key as it was, before
	// this copy and after.
	toCopy := universe
	lockNote := ""
	if lf := probe.lockfile; lf != "" && !slices.Contains(universe, lf) {
		if why := lockfileUncopyable(root, lf); why != "" {
			return single(lf + " " + why + ", so each tree would resolve the dependencies for itself and could build versions the checkout does not")
		}
		toCopy = append(slices.Clip(universe), lf)
		lockNote = lf + " is ignored by git, so the checkout's copy of it is put in each tree, and every tree builds the dependency versions it locks"
	}

	// THE COPY. Measured around the whole loop, not per tree: N trees is one
	// decision and one cost, and the audit paid all of it before it could
	// score anything.
	copyStart := time.Now()
	var temps []string
	var linked []string
	cleanup := func() {
		for _, d := range temps {
			_ = os.RemoveAll(d)
		}
	}
	for i := 0; i < n; i++ {
		if cerr := ctx.Err(); cerr != nil {
			cleanup()
			return single("cancelled while copying the checkout")
		}
		tree, terr := os.MkdirTemp("", "corral-tree-*")
		if terr != nil {
			cleanup()
			return single("could not create a tree: " + terr.Error())
		}
		temps = append(temps, tree)
		shared, cerr := copyTree(root, tree, toCopy, links)
		if cerr != nil {
			cleanup()
			return single("could not copy the checkout: " + cerr.Error())
		}
		linked = shared // identical for every tree: same root, same probe
	}
	copied := time.Since(copyStart)
	p := newPool(root, temps, temps, timeout, treeEnv, plugEnv, opts)
	p.shared = linked
	p.copyDuration = copied
	p.note = joinNotes(ownBuildNote(ownBuild), lockNote)
	return p, Disclosure{Trees: n, Note: p.note, Shared: linked, CopyDuration: copied}, nil
}

// buildDirsIn reads the universe for dirs, the audited language's build
// directories (a directory named Name beside its Marker). copied names each
// such directory git lists files under, so a copy would carry it into every
// tree; own names, once each, the build directories every tree builds for
// itself, the ones whose marker the universe holds. A name a tree links (a
// dependency directory) is in neither: it is not built per tree.
func buildDirsIn(dirs []lang.BuildDir, universe, links []string) (copied, own []string) {
	in := make(map[string]bool, len(universe))
	for _, rel := range universe {
		in[rel] = true
	}
	linked := map[string]bool{}
	for _, l := range links {
		linked[path.Base(l)] = true
	}
	seenCopied, seenOwn := map[string]bool{}, map[string]bool{}
	for _, b := range dirs {
		if linked[b.Name] {
			continue
		}
		for _, rel := range universe {
			if path.Base(rel) == b.Marker && !seenOwn[b.Name] {
				seenOwn[b.Name] = true
				own = append(own, b.Name)
			}
			segs := strings.Split(rel, "/")
			for k := 0; k < len(segs)-1; k++ {
				if segs[k] != b.Name || !in[path.Join(append(segs[:k:k], b.Marker)...)] {
					continue
				}
				if dir := path.Join(segs[:k+1]...); !seenCopied[dir] {
					seenCopied[dir] = true
					copied = append(copied, dir)
				}
				break
			}
		}
	}
	sort.Strings(copied)
	sort.Strings(own)
	return copied, own
}

// joinNotes joins a pool's notes on its trees, leaving out empty ones.
func joinNotes(notes ...string) string {
	return strings.Join(slices.DeleteFunc(notes, func(n string) bool { return n == "" }), "; ")
}

// lockfileUncopyable says why the lockfile rel (WithLockfile), which git
// does not list, cannot be copied from the checkout at root into each tree,
// or "" when it can: it must be inside root, every directory on the way to
// it a real directory, and it a regular file. A symlink anywhere on the path
// is refused rather than followed: copyTree copies a tracked symlinked
// directory as a link, and writing the lockfile through it would write into
// whatever it names, the checkout's own file among them.
func lockfileUncopyable(root, rel string) string {
	local := filepath.FromSlash(rel)
	if !filepath.IsLocal(local) {
		return "is outside the directory copied into each tree"
	}
	for d := filepath.Dir(local); d != "."; d = filepath.Dir(d) {
		if fi, err := os.Lstat(filepath.Join(root, d)); err != nil || !fi.IsDir() {
			return "is not in the checkout through real directories only (a directory on its path is missing or a symlink)"
		}
	}
	fi, err := os.Lstat(filepath.Join(root, local))
	switch {
	case err != nil:
		return "is not in the checkout (git neither tracks it nor lists it, and there is no such file)"
	case !fi.Mode().IsRegular():
		return "is not a regular file in the checkout"
	}
	return ""
}

// ownBuildNote is what a pool of more than one tree says about the build
// directories its trees build for themselves: none of them is copied
// (buildDirsIn sent a pool that would copy one to a single tree) or linked,
// so each tree's first run builds from scratch. "" when there is none.
func ownBuildNote(own []string) string {
	if len(own) == 0 {
		return ""
	}
	return "each tree builds its own " + strings.Join(own, ", ") + ", from scratch: the checkout's is neither copied nor linked into a tree"
}

// WithBuildDirs names the audited language's build directories
// (lang.BuildDirer), the ones its test command builds. NewWorkspacePool is
// one tree when git lists files under one of them, and otherwise says that
// each tree builds its own. Only the audited language's: another language's
// build output in the same checkout (a Python project's Rust extension and
// its target/) is not built by this language's test command, so copying it
// costs nothing but disk, and the pool keeps its trees and says nothing about
// it. A test command that itself builds another language's output (a Python
// test that runs cargo) is not covered, as it was not before.
//
// A pool built without this option applies neither the rule nor the note:
// that is the answer for a language that declares no build directory, and a
// caller that has one must pass it (cmd/corral's workspaceRunnerOpts does).
// Like WithTreeEnv it is a no-op on a bare WorkspaceRunner.
func WithBuildDirs(dirs []lang.BuildDir) WorkspaceOption {
	return func(w *WorkspaceRunner) { w.buildDirs = dirs }
}

// WithLockfile names the lockfile every private tree must hold, as a slash
// path relative to the pool's root (lang.LockfileFor, for a language that
// declares one). A tree that holds no resolved dependencies of its own
// resolves them on its first run, and trees agree on the versions only when
// each holds the checkout's lockfile. One git ignores is copied from the
// checkout into each tree, and the pool's note says so; when the trees could
// not hold it (it is absent, not a regular file, or above the root),
// NewWorkspacePool is one tree, the checkout, and its note names the file. Best-effort like every other reason
// the pool gives for one tree: never an error.
//
// Like WithTreeEnv it is a WorkspaceOption so it travels in the same list,
// and it is a no-op on a bare WorkspaceRunner, which copies nothing.
func WithLockfile(rel string) WorkspaceOption {
	return func(w *WorkspaceRunner) { w.lockfile = rel }
}

// newPool wires one runner per tree. temps is the subset of trees Close may
// remove (nil when the single "tree" is the operator's own checkout).
func newPool(root string, trees, temps []string, timeout time.Duration, treeEnv func(string) []string, plugEnv func() ([]string, func()), opts []WorkspaceOption) *WorkspacePool {
	p := &WorkspacePool{free: make(chan *WorkspaceRunner, len(trees)), temps: temps, root: root, timeout: timeout, opts: opts}
	for _, tree := range trees {
		// The composed per-run env is appended LAST so it wins over any
		// WithPerRunEnv already in opts — that option's func is not dropped,
		// it is called from inside this one. Tree env first, plugin env
		// second, so a plugin can still override a tree-derived value.
		treeOpts := append(append([]WorkspaceOption{}, opts...), WithPerRunEnv(composeRunEnv(tree, treeEnv, plugEnv)))
		r := NewWorkspaceRunner(tree, timeout, treeOpts...)
		p.runners = append(p.runners, r)
		p.free <- r
	}
	return p
}

// composeRunEnv returns the per-run env source for one tree: the caller's
// tree rules evaluated for THIS tree, then the language plugin's own per-run
// env, whose cleanup is preserved and run exactly as it would be without the
// pool. nil when neither is set, so a pool adds no env of its own.
func composeRunEnv(tree string, treeEnv func(string) []string, plugEnv func() ([]string, func())) func() ([]string, func()) {
	if treeEnv == nil && plugEnv == nil {
		return nil
	}
	return func() ([]string, func()) {
		var env []string
		if treeEnv != nil {
			env = append(env, treeEnv(tree)...)
		}
		cleanup := func() {}
		if plugEnv != nil {
			// Called FRESH per run, exactly as WithPerRunEnv's contract
			// requires — the pool never hoists it to construction time.
			extra, c := plugEnv()
			env = append(env, extra...)
			if c != nil {
				cleanup = c
			}
		}
		return env, cleanup
	}
}

// insideGitWorkTree reports whether root is inside a git work tree, the same
// probe internal/reposcan uses: git is the only authority on what a checkout
// contains, and a non-zero exit ("not a git repository") is an ANSWER, not a
// failure.
func insideGitWorkTree(root string) bool {
	git, lerr := exec.LookPath("git")
	if lerr != nil {
		return false
	}
	probe := exec.Command(git, "-C", root, "rev-parse", "--is-inside-work-tree") // #nosec G204 -- git via LookPath; root is the operator's own checkout; literal args
	// A non-zero exit ("not a git repository") and a failure to run git at
	// all are the same answer here: there is no authority to consult, so the
	// pool downgrades rather than guessing at the checkout's contents.
	out, perr := probe.Output()
	if perr != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "true"
}

// gitUniverse is what a tree must contain to be a usable copy of the
// checkout: every tracked file plus every untracked-but-not-ignored one —
// git's own answer, so nested .gitignore files, core.excludesFile and
// negations are all honoured without this package reimplementing any of it.
// Ignored paths (build output, caches, dep trees) are deliberately absent;
// the dep dirs a suite actually needs come back as symlinks in copyTree.
//
// This is the SAME `git ls-files -z --cached --others --exclude-standard`
// enumeration reposcan.TreeDigest keys the selection cache on — a
// deliberate reimplementation on that side, not an import, since the
// dependency runs the other way (reposcan does not depend on adequacy). The
// two must keep walking in lockstep: reposcan.TreeDigest's evidence is only
// valid for a tree a pool copy of THIS function would produce byte-for-byte
// the same universe for, so a change to what counts as "the tree" here
// belongs beside a matching change there, not made alone. The one file a
// tree holds beyond it is a declared lockfile git ignores (WithLockfile),
// which the checkout the evidence was measured on holds as well.
//
// Returns the repo-relative paths in git's order and their total size in
// bytes. A path that has vanished between the listing and the stat is skipped
// rather than fatal: an untracked file is exactly the kind of thing an editor
// or a test run deletes underneath us.
func gitUniverse(root string) (paths []string, size int64, err error) {
	git, lerr := exec.LookPath("git")
	if lerr != nil {
		return nil, 0, lerr
	}
	ls := exec.Command(git, "-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard") // #nosec G204 -- git via LookPath; root is the operator's own checkout; literal args
	out, lserr := ls.Output()
	if lserr != nil {
		return nil, 0, fmt.Errorf("git ls-files in %s: %w", root, lserr)
	}
	seen := make(map[string]bool)
	for _, rel := range strings.Split(string(out), "\x00") {
		if rel == "" || seen[rel] {
			continue
		}
		seen[rel] = true
		fi, serr := os.Lstat(filepath.Join(root, filepath.FromSlash(rel)))
		// Regular files and SYMLINKS. A tracked symlink is part of the
		// checkout (requests: tests/certs/valid/ca -> ../expired/ca); a copy
		// without it fails the suite in every tree and the probe then blames
		// concurrency for an incomplete copy. Sockets, devices and submodule
		// gitlinks are still skipped.
		if serr != nil || !(fi.Mode().IsRegular() || fi.Mode()&os.ModeSymlink != 0) {
			continue // gone, or a symlink/submodule/device: not ours to copy
		}
		paths = append(paths, rel)
		size += fi.Size()
	}
	return paths, size, nil
}

// depDirLinks is every dependency directory a tree links to rather than
// copies, as repo-relative slash paths, sorted: each SharedDependencies name
// present at the top of the checkout, plus each one git ignores at any depth.
//
// Nested ones are webmozart/assert (2026-10-15): PHPUnit lives in
// tools/phpunit/vendor, the test command is ./tools/phpunit/vendor/bin/phpunit,
// and only the root vendor/ was linked, so the command did not exist in any
// copy, the baseline failed in all six trees, and the file was graded one
// mutant at a time. A monorepo's packages/*/node_modules is the same shape.
// Git names them (`--ignored --directory` lists an ignored directory once,
// without descending), so nothing here walks the checkout; only IGNORED ones
// need linking, since an unignored one is in the universe and copied. If git
// cannot answer, the top-level links alone are what every tree had before.
func depDirLinks(root string) []string {
	shared := treedirs.SharedDependencies()
	seen := map[string]bool{}
	var out []string
	add := func(rel string) {
		if !seen[rel] {
			seen[rel] = true
			out = append(out, rel)
		}
	}
	for _, d := range symlinkedDepDirs {
		if _, err := os.Lstat(filepath.Join(root, d)); err == nil {
			add(d)
		}
	}
	if git, err := exec.LookPath("git"); err == nil {
		ls := exec.Command(git, "-C", root, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory") // #nosec G204 -- git via LookPath; root is the operator's own checkout; literal args
		if b, lerr := ls.Output(); lerr == nil {
			for _, rel := range strings.Split(string(b), "\x00") {
				rel = strings.TrimSuffix(rel, "/")
				if rel != "" && shared[path.Base(rel)] {
					add(rel)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// copyTree materialises one private tree: the dep-dir symlinks (links, from
// depDirLinks) first, then every universe file copied in with its mode
// preserved. It returns the dep dirs it actually linked, which is what
// Disclosure.Shared reports.
//
// Symlinks go first on purpose. A path under a symlinked dep dir must never
// be written through it — that would write into the ORIGINAL checkout, which
// is the one thing a private tree exists to prevent — so anything in the
// universe that lands under one of them is skipped, and skipping requires
// knowing which links exist.
func copyTree(root, tree string, universe, links []string) (shared []string, err error) {
	for _, d := range links {
		src := filepath.Join(root, filepath.FromSlash(d))
		if _, lerr := os.Lstat(src); lerr != nil {
			continue
		}
		dst := filepath.Join(tree, filepath.FromSlash(d))
		if merr := os.MkdirAll(filepath.Dir(dst), 0o750); merr != nil {
			return nil, fmt.Errorf("adequacy: creating %s: %w", filepath.Dir(dst), merr)
		}
		if lerr := linkDepDir(src, dst, copiedDepEntries[path.Base(d)]); lerr != nil {
			return nil, fmt.Errorf("adequacy: linking %s into %s: %w", d, tree, lerr)
		}
		shared = append(shared, d)
	}
	for _, rel := range universe {
		// Under a linked dir, OR the linked dir itself: a tracked top-level
		// symlink named .venv is a universe entry with no "/", and copying
		// it onto the link copyTree just made is EEXIST — the whole pool
		// then fell to one tree (review 4d83ed44bab5#R1, Gemini reviewing,
		// Claude Code verifying).
		if underLink(filepath.ToSlash(rel), shared) {
			continue
		}
		if cerr := copyFile(filepath.Join(root, filepath.FromSlash(rel)), filepath.Join(tree, filepath.FromSlash(rel))); cerr != nil {
			return nil, cerr
		}
	}
	return shared, nil
}

// linkDepDir puts the dependency directory src at dst: one symlink to it
// when none of copied exists in it, otherwise a real directory holding a
// copy of each copied entry and a symlink to every other entry. The copied
// entries are the ones that locate the project from their own path
// (lang.DepDir.CopyPerTree); everything else is third-party code, linked
// for the same reasons the whole directory otherwise is.
func linkDepDir(src, dst string, copied []string) error {
	split := false
	for _, e := range copied {
		if _, err := os.Lstat(filepath.Join(src, e)); err == nil {
			split = true
		}
	}
	if !split {
		return os.Symlink(src, dst)
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	if err := os.Mkdir(dst, 0o750); err != nil {
		return err
	}
	for _, e := range entries {
		from, to := filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())
		if !slices.Contains(copied, e.Name()) {
			if err := os.Symlink(from, to); err != nil {
				return err
			}
			continue
		}
		if err := copyAll(from, to); err != nil {
			return err
		}
	}
	return nil
}

// copyAll copies the file or directory tree at src to dst with copyFile's
// rules for each file and symlink.
func copyAll(src, dst string) error {
	return filepath.WalkDir(src, func(p string, de fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(src, p)
		if rerr != nil {
			return rerr
		}
		if de.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o750)
		}
		return copyFile(p, filepath.Join(dst, rel))
	})
}

// underLink reports whether rel is one of links or lies beneath one.
func underLink(rel string, links []string) bool {
	for _, l := range links {
		if rel == l || strings.HasPrefix(rel, l+"/") {
			return true
		}
	}
	return false
}

// copyFile copies src to dst, creating dst's parents and giving dst src's
// permission bits — an executable in the checkout (a test script, a hook)
// must still be executable in the copy.
func copyFile(src, dst string) error {
	fi, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("adequacy: stat %s: %w", src, err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return fmt.Errorf("adequacy: creating %s: %w", filepath.Dir(dst), err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		// A symlink is copied AS a symlink with its target verbatim: a
		// relative target keeps pointing inside the tree, an absolute one
		// keeps pointing wherever the operator pointed it.
		target, rerr := os.Readlink(src)
		if rerr != nil {
			return fmt.Errorf("adequacy: readlink %s: %w", src, rerr)
		}
		if serr := os.Symlink(target, dst); serr != nil {
			return fmt.Errorf("adequacy: linking %s: %w", dst, serr)
		}
		return nil
	}
	in, err := os.Open(src) // #nosec G304 -- a path git itself listed inside the operator's checkout
	if err != nil {
		return fmt.Errorf("adequacy: opening %s: %w", src, err)
	}
	defer func() { _ = in.Close() }()
	out, err := os.Create(dst) // #nosec G304 -- inside a temp tree this call created
	if err != nil {
		return fmt.Errorf("adequacy: creating %s: %w", dst, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return fmt.Errorf("adequacy: copying %s: %w", src, err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("adequacy: closing %s: %w", dst, err)
	}
	if err := os.Chmod(dst, fi.Mode().Perm()); err != nil {
		return fmt.Errorf("adequacy: chmod %s: %w", dst, err)
	}
	return nil
}

// borrow takes a free tree out of circulation, blocking until one is
// available or ctx is done. The returned func puts it back and MUST be
// deferred: a tree that is never returned is one worker's worth of
// concurrency gone for the rest of the audit.
func (p *WorkspacePool) borrow(ctx context.Context) (*WorkspaceRunner, func(), error) {
	select {
	case r := <-p.free:
		return r, func() { p.free <- r }, nil
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
}

// RunTest borrows a tree, runs there, and returns it — the Jail contract,
// now safe to call concurrently up to Trees() at a time.
func (p *WorkspacePool) RunTest(ctx context.Context, files map[string]string, testCmd []string) (bool, error) {
	r, release, err := p.borrow(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	return r.RunTest(ctx, files, testCmd)
}

// RunTestVerbose is RunTest that also returns the command's combined output,
// the optional interface advpool's compile-verify path type-asserts for. The
// pool implements it so substituting a pool for a WorkspaceRunner never
// silently costs the test-writer its compiler output.
func (p *WorkspacePool) RunTestVerbose(ctx context.Context, files map[string]string, testCmd []string) (bool, string, error) {
	r, release, err := p.borrow(ctx)
	if err != nil {
		return false, "", err
	}
	defer release()
	return r.RunTestVerbose(ctx, files, testCmd)
}

// RunTestDetailed is RunTestVerbose's byte-returning sibling, borrowed the
// same way. The pool implements it for the same reason it implements
// RunTestVerbose: substituting a pool for a WorkspaceRunner must never
// silently cost a caller a capability — here, the id of the test that killed
// each mutant, which would simply go missing on every parallel run.
func (p *WorkspacePool) RunTestDetailed(ctx context.Context, files map[string]string, testCmd []string) (bool, []byte, error) {
	r, release, err := p.borrow(ctx)
	if err != nil {
		return false, nil, err
	}
	defer release()
	return r.RunTestDetailed(ctx, files, testCmd)
}

// RunTestEnds is the runner's RunTestEnds on a borrowed tree: the pool
// implements it for the reason it implements the other two output-returning
// runs, so that substituting a pool never costs a caller a capability.
func (p *WorkspacePool) RunTestEnds(ctx context.Context, files map[string]string, testCmd []string) (bool, string, error) {
	r, release, err := p.borrow(ctx)
	if err != nil {
		return false, "", err
	}
	defer release()
	return r.RunTestEnds(ctx, files, testCmd)
}

// Enumerate borrows a tree exactly as RunTest does, then runs there.
//
// Borrowing is NOT optional even though enumeration is nominally a pre-flight.
// Enumerate goes through the identical applyFiles/restore ledger a mutant run
// does, so an enumeration sharing a tree with an in-flight RunTest interleaves
// two ledgers on one checkout — each restoring what it believes the original
// bytes were — which is precisely the false-kill this whole type exists to
// prevent. "Nothing else is running right now" is a claim about the caller,
// not a property of this type, and it is not one Enumerate can check.
func (p *WorkspacePool) Enumerate(ctx context.Context, files map[string]string, cmd []string) (string, error) {
	r, release, err := p.borrow(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	return r.Enumerate(ctx, files, cmd)
}

// EnumerateDetailed is Enumerate's optional richer twin, delegated to the
// borrowed WorkspaceRunner's own EnumerateDetailed — see its doc for what
// it captures beyond Enumerate.
func (p *WorkspacePool) EnumerateDetailed(ctx context.Context, files map[string]string, cmd []string) (sandbox.EnumerateResult, error) {
	r, release, err := p.borrow(ctx)
	if err != nil {
		return sandbox.EnumerateResult{}, err
	}
	defer release()
	return r.EnumerateDetailed(ctx, files, cmd)
}

// ErrRebuildOverCeiling is a rebuild run slower than maxMutantTimeout: every
// mutant pays that rebuild, so the ceiling would cut every mutant's run off,
// and a mutant cut off with a probe that cannot finish either fails the
// file's grading partway through. The file is not graded (rebuildFloorRefusal).
// A rebuild run cut off at the runner's timeout is this error too
// (MeasureRebuild): it is slower than any run that finished.
var ErrRebuildOverCeiling = errors.New("the rebuild run is too slow for corral's per-mutant ceiling")

// rebuildFloorRefusal is ErrRebuildOverCeiling, with both durations, when a
// rebuild run of took is itself slower than the per-mutant ceiling, so every
// mutant, which pays that rebuild, would be cut off; nil otherwise. A run
// under the ceiling whose floor (mutantTimeoutMultiple x took) is over it is
// graded with the cap at the ceiling, as a slow baseline is: a mutant cut off
// there is credited as a kill only when the rebuild probe finishes in the
// same budget (RebuildProbeJail), so the thinner margin can stop the file's
// grading partway (a mutant whose re-probe also runs out of time fails the
// report, as a slow baseline's already could), never credit a kill it did
// not earn.
//
// Until 2026-11-26 this refused at the floor, three times the run. That was
// safe only while the re-probe ran the cheap unmutated code, and with every
// language making a rebuild run it would have stopped grading every suite
// slower than 100 s on the workspace substrate, which grades today.
func rebuildFloorRefusal(took time.Duration) error {
	if took > maxMutantTimeout {
		return fmt.Errorf("%w: it took %s, longer than the %s each mutant, which pays the same rebuild, is given", ErrRebuildOverCeiling, took.Round(time.Millisecond), maxMutantTimeout)
	}
	return nil
}

// MeasureRebuild runs testCmd once with codePath holding probed, a copy of the
// file changed so its module must recompile and relink and its tests behave
// as before (lang.RebuildProbe), and keeps how long that run took as the
// pool's WarmDuration: the floor Score puts under every per-mutant cap, so a
// mutant is given the time its own rebuild takes.
//
// It is an ordinary run of the pool (RunTest): a borrowed tree, the probe
// applied through the runner's journaled overlay, and the original bytes put
// back by that overlay's deferred restore whether the command passes, fails,
// times out or panics. There is no second restore path.
//
// Only a run that passed sets a floor, and only once: a failed run says
// nothing about how long a passing one takes. Every error leaves WarmDuration
// as it was, and is one of three kinds the caller must tell apart:
//
//   - a *RestoreError (errors.As): the checkout was not put back. Stop.
//   - ErrRebuildOverCeiling (errors.Is): the run passed and is too slow to
//     grade under the ceiling, or it was cut off at the runner's timeout
//     (it also matches ErrTestTimeout then). The file cannot be graded: a
//     run cut off is slower than any that finished, and every mutant's
//     relink would be cut off the same way, a timeout that reads as a kill.
//   - anything else (the suite failed, the command could not start): no
//     floor. Disclose it; the audit goes on with the cap it would have had
//     without this run.
//
// took is the run's wall clock whatever the outcome, so the time it cost is
// accounted even when it yields no floor.
func (p *WorkspacePool) MeasureRebuild(ctx context.Context, base map[string]string, codePath, compliant, probed string, testCmd []string) (took time.Duration, err error) {
	files := Overlay{Base: base, CodePath: codePath}.With(probed)
	start := time.Now()
	pass, err := p.RunTest(ctx, files, testCmd)
	took = time.Since(start)
	if errors.Is(err, ErrTestTimeout) {
		return took, fmt.Errorf("%w: it did not finish within the run timeout (%s), so no mutant's rebuild would either: %w", ErrRebuildOverCeiling, p.timeout, err)
	}
	if err != nil {
		return took, fmt.Errorf("adequacy: the rebuild run of %s did not finish: %w", codePath, err)
	}
	if !pass {
		return took, fmt.Errorf("adequacy: the suite did not pass on the rebuild run of %s", codePath)
	}
	if rerr := rebuildFloorRefusal(took); rerr != nil {
		return took, rerr
	}
	p.rebuild.Store(&rebuildRun{took: took, path: codePath, compliant: compliant, probed: probed})
	return took, nil
}

// StopsAtLine is the trees' answer (WorkspaceRunner.StopsAtLine): each run
// goes to one tree's runner with its context, StopAt included.
func (p *WorkspacePool) StopsAtLine() error {
	if len(p.runners) == 0 {
		return errors.New("the workspace pool has no tree")
	}
	return p.runners[0].StopsAtLine()
}

// WarmDuration is WarmDurationJail.WarmDuration: the rebuild run
// MeasureRebuild timed, zero until one passed.
func (p *WorkspacePool) WarmDuration() time.Duration {
	if r := p.rebuild.Load(); r != nil {
		return r.took
	}
	return 0
}

// RebuildProbe is RebuildProbeJail.RebuildProbe: the probe the passing
// rebuild run ran, with its file and the code it was built from; "" until one
// passed.
func (p *WorkspacePool) RebuildProbe() (codePath, compliant, probed string) {
	if r := p.rebuild.Load(); r != nil {
		return r.path, r.compliant, r.probed
	}
	return "", "", ""
}

// Verify pre-flights every tree, so a copy that failed to materialise is
// caught before the first job wastes time discovering it.
func (p *WorkspacePool) Verify() error {
	for _, r := range p.runners {
		if err := r.Verify(); err != nil {
			return err
		}
	}
	return nil
}

// Trees is how many runs the pool can serve at once — the number the caller
// should cap adequacy.Score's WithConcurrency at.
func (p *WorkspacePool) Trees() int { return len(p.runners) }

// treeRoots is the pool's trees in order, for tests and for a caller that
// needs to name them (a tree-env rule). Not exported: nothing outside this
// package has any business writing into a tree directly.
func (p *WorkspacePool) treeRoots() []string {
	roots := make([]string, 0, len(p.runners))
	for _, r := range p.runners {
		roots = append(roots, r.root)
	}
	return roots
}

// Close removes the copies. It NEVER removes root: a pool of one has no
// temp trees at all, and its temps slice is empty by construction. Safe to
// call more than once.
func (p *WorkspacePool) Close() {
	for _, d := range p.temps {
		_ = os.RemoveAll(d)
	}
	p.temps = nil
}

// probeOutputCap bounds how much of a failing tree's output the note carries.
// The note travels into the verdict and the report, where it has to stay
// readable next to the numbers; a suite that fails under concurrency usually
// says so in its first few lines, and a full pytest dump would bury it.
const probeOutputCap = 2 << 10 // 2 KiB

// Probe runs the unmutated baseline AND the canary in every tree at once.
// It returns the pool to score with: this one, or a 1-tree pool on the
// checkout with the reason — never an error for a suite that merely is not
// concurrency-safe. A pool of one returns itself untouched.
//
// The two questions it asks are the two ways N private trees can be wrong:
//
//   - The baseline must PASS in every tree simultaneously. It fails when the
//     suite is not concurrency-safe (a fixed port, a shared lock, one
//     scratch database) — and equally when the copies are missing something
//     the suite needs that git could not report: a .git directory the suite
//     shells out to, a tracked-empty directory it writes into. Either way the
//     baseline output says what broke, and THAT output is the disclosure.
//   - The canary must FAIL in every tree. A canary that passes means the tree
//     ran against code that is not the tree's — the editable-install trap,
//     where a .pth or an installed package points back at the ORIGINAL
//     checkout. Left alone it survives every mutant and reports a kill rate
//     of zero, which is worse than not running.
//
// Probe runs the WHOLE testCmd it is handed — the file's baseline command —
// which may be a superset of the selection-narrowed per-mutant command the
// scorer later runs. That is conservative in the safe direction: more tests
// contend for more shared resources, so the error is a false DOWNGRADE (a
// slower audit, disclosed), never a false pass that scores mutants in trees
// the suite cannot actually share.
//
// Each tree is exercised on its OWN runner rather than through the borrow
// queue, because running all N at once is the entire measurement — borrowing
// would happily serve the same tree twice. That makes the pool's exclusive
// idleness a PRECONDITION: no other run may be in flight against p while
// Probe is running.
func (p *WorkspacePool) Probe(ctx context.Context, base map[string]string, codePath, compliantCode string, testCmd []string) (*WorkspacePool, Disclosure) {
	n := p.Trees()
	if n <= 1 {
		// Nothing was copied and nothing is about to be probed: this pool IS
		// the checkout. Both durations stay zero, which every reader records
		// as "did not happen".
		return p, Disclosure{Trees: 1}
	}

	// THE PROBE's own clock, started before the first of its two rounds and
	// read on every path out — including the downgrades, which spent the
	// time and then discovered the trees were unusable.
	probeStart := time.Now()

	downgrade := func(note string) (*WorkspacePool, Disclosure) {
		// The copies are dead the moment the answer is "one tree": nothing
		// will run in them again, and they are the operator's disk.
		one, _, err := NewWorkspacePool(ctx, p.root, 1, p.timeout, p.opts...)
		if err != nil || one == nil {
			// A pool of one has nothing to construct and nothing to fail at,
			// so this is unreachable in practice; if it ever is reached, the
			// honest answer is to keep scoring on the pool we have and say
			// only what we know.
			return p, Disclosure{Trees: n, Note: note, CopyDuration: p.copyDuration, ProbeDuration: time.Since(probeStart)}
		}
		spent := time.Since(probeStart)
		copied := p.copyDuration
		p.Close()
		// Shared is deliberately nil: a pool of one runs on the checkout
		// itself and links nothing, so the copies' shared dep dirs are no
		// longer true of the pool being returned.
		// The copies and the probe were PAID FOR even though the answer was
		// "one tree": a downgraded file's audit really did cost this, and
		// reporting nothing would make the slowest possible outcome — copy,
		// probe, then serialize anyway — look like the cheapest.
		return one, Disclosure{Trees: 1, Note: note, CopyDuration: copied, ProbeDuration: spent}
	}

	baseOK, baseOut := p.runEverywhere(ctx, base, codePath, compliantCode, testCmd)
	for i, ok := range baseOK {
		if !ok {
			// Both causes are named, because the probe cannot tell them
			// apart and the output excerpt is what does: blaming the suite
			// for an incomplete copy is a false statement about the audited
			// project (a Rust crate whose Cargo workspace root is outside
			// --repo fails here with "failed to find a workspace root").
			return downgrade(fmt.Sprintf("baseline failed in %d private trees at once (the suite may not be concurrency-safe, or the copies lack something it needs — e.g. a Cargo workspace root outside --repo) — %s", n, capOutput(baseOut[i])))
		}
	}
	canaryOK, _ := p.runEverywhere(ctx, base, codePath, CanaryCode, testCmd)
	for _, ok := range canaryOK {
		if ok {
			return downgrade(fmt.Sprintf("a tree imports the original checkout (canary passed under %d)", n))
		}
	}
	return p, Disclosure{Trees: n, Note: p.note, Shared: p.shared, CopyDuration: p.copyDuration, ProbeDuration: time.Since(probeStart)}
}

// runEverywhere runs one variant of codePath in EVERY tree simultaneously,
// one goroutine per tree pinned to that tree's own runner, and returns the
// pass flag and output per tree in tree order. An error from the runner is a
// failure with the error as its output: the probe's whole job is to answer
// "did this work in all N", and a tree that could not even run did not.
func (p *WorkspacePool) runEverywhere(ctx context.Context, base map[string]string, codePath, code string, testCmd []string) ([]bool, []string) {
	oks := make([]bool, len(p.runners))
	outs := make([]string, len(p.runners))
	files := Overlay{Base: base, CodePath: codePath}.With(code)

	var wg sync.WaitGroup
	for i, r := range p.runners {
		wg.Add(1)
		go func(i int, r *WorkspaceRunner) {
			defer wg.Done()
			// Each tree gets its own copy of the map: applyFiles must never
			// see one shared map mutated from N goroutines.
			mine := make(map[string]string, len(files))
			for k, v := range files {
				mine[k] = v
			}
			ok, out, err := r.RunTestVerbose(ctx, mine, testCmd)
			if err != nil {
				oks[i], outs[i] = false, err.Error()
				return
			}
			oks[i], outs[i] = ok, out
		}(i, r)
	}
	wg.Wait()
	return oks, outs
}

// capOutput trims a tree's output to what a note can carry, collapsing the
// whitespace a shell leaves around it so the reason reads as one sentence.
// capOutput keeps the TAIL of a runner's output: pytest, go test and jest
// all print their failure summary last, and a note that quotes the first
// 2 KiB of a suite's chatter says nothing about why it failed (found on
// requests, where the head was a flask warning).
func capOutput(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > probeOutputCap {
		s = "(truncated) …" + s[len(s)-probeOutputCap:]
	}
	return s
}
