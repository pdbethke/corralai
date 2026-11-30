// SPDX-License-Identifier: Elastic-2.0

package adequacy

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"sync"
	"sync/atomic"
)

// FailFastRun is how one MUTANT's run stops at its first failing test: Cmd
// is the command to run, carrying the runner's flag when it has one, and
// StopAt, for a runner with no flag, is the line its output prints as a test
// fails, at which the jail stops the run (StopAtLineJail). StopAt nil is a
// flag, or nothing to add.
type FailFastRun struct {
	Cmd    []string
	StopAt func(line string) bool
}

// StopAtLineJail is a Jail that can stop a run at the first line of its
// output a FailFastRun's StopAt matches. StopsAtLine is nil when it can, or
// why it cannot. A jail that does not implement it runs every command to its
// end, and Score uses no StopAt on it.
type StopAtLineJail interface {
	Jail
	StopsAtLine() error
}

// stopAtKey carries a run's StopAt on its context, from Score to the jail:
// every Jail method takes a context, so the line reaches each run the
// fail-fast command reaches without a second set of methods.
type stopAtKey struct{}

func withStopAt(ctx context.Context, stop func(string) bool) context.Context {
	if stop == nil {
		return ctx
	}
	return context.WithValue(ctx, stopAtKey{}, stop)
}

func stopAtFrom(ctx context.Context) func(string) bool {
	f, _ := ctx.Value(stopAtKey{}).(func(string) bool)
	return f
}

// errNoStdbuf is why a jail cannot stop a run at a line: the test processes
// of a runner with no flag (swift test's) buffer what they print when it goes
// to a pipe, so their failure lines reach the pipe only as the run ends, and
// nothing would be saved (measured on Swift 6.3.2 and 6.4.3, where
// NSUnbufferedIO=YES did not change it). stdbuf -oL -eL line-buffers them.
var errNoStdbuf = errors.New("stdbuf is not on PATH, so a run's output cannot be line-buffered, and the line that says a test failed would reach corral only when the run ended")

// errNoTreeKill is why a jail cannot stop a run at a line on a host where a
// run's processes in groups of their own cannot be found (sandbox.KillsWholeTree).
var errNoTreeKill = errors.New("this host has no /proc to find a run's processes from, so a stopped run's test processes in process groups of their own (swift test's runner is one) would go on running")

// lineBufferedArgv is argv run under stdbuf -oL -eL, or an error when stdbuf
// (or env) is not on PATH (errNoStdbuf).
//
// stdbuf is corral's, not the project's, so what it leaves is corral's to
// remove: the run's environment gives it the run's own directory as TMPDIR
// (the caller sets that), and env puts the command's own TMPDIR back before
// the command starts: tmpdir when the run had one (hasTmpdir), or none. The
// Rust coreutils' stdbuf (uutils 0.10.0, Ubuntu 26.04's) makes a directory in
// TMPDIR on every run and does not remove it; GNU's makes none.
func lineBufferedArgv(argv []string, tmpdir string, hasTmpdir bool) ([]string, error) {
	sb, err := exec.LookPath("stdbuf")
	if err != nil {
		return nil, errNoStdbuf
	}
	env, err := exec.LookPath("env")
	if err != nil {
		return nil, errNoEnv
	}
	restore := []string{"-u", "TMPDIR"}
	if hasTmpdir {
		restore = []string{"TMPDIR=" + tmpdir}
	}
	out := append([]string{sb, "-oL", "-eL", env}, restore...)
	return append(out, argv...), nil
}

// errNoEnv is why a run cannot be line-buffered without env: it puts the
// command's own TMPDIR back under stdbuf (lineBufferedArgv).
var errNoEnv = errors.New("env is not on PATH, so a line-buffered run's own TMPDIR could not be put back under stdbuf")

// maxWatchedLine bounds how much of one line a lineWatch holds: a line longer
// than this is matched on its first maxWatchedLine bytes. A failure line is
// short; the bound keeps a run that prints megabytes with no newline from
// growing the buffer.
const maxWatchedLine = 8 << 10

// lineWatch passes every byte to w and calls stop once, the first time a
// whole line matches. A watch's fired flag and stop are shared by every
// stream of one run. It never changes what w is given, and never blocks or
// fails a write of its own: what it returns is w's answer.
type lineWatch struct {
	w     io.Writer
	match func(string) bool
	fired *atomic.Bool
	stop  func()
	mu    sync.Mutex
	line  []byte
}

func (l *lineWatch) Write(p []byte) (int, error) {
	n, err := l.w.Write(p)
	if l.fired.Load() {
		return n, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, b := range p {
		if b != '\n' {
			if len(l.line) < maxWatchedLine {
				l.line = append(l.line, b)
			}
			continue
		}
		hit := l.match(string(l.line))
		l.line = l.line[:0]
		if hit {
			if l.fired.CompareAndSwap(false, true) {
				l.stop()
			}
			break
		}
	}
	return n, err
}

// watchRun puts a lineWatch on a run's stdout and stderr for stop, and
// returns the writers to give the command and whether it fired. A nil writer
// is io.Discard, so a run whose output nobody keeps is still read; stdout and
// stderr that are one writer stay one writer, because os/exec then gives the
// command one pipe and writes it from one goroutine, which a writer that is
// not safe for two (bytes.Buffer) relies on.
func watchRun(stdout, stderr io.Writer, match func(string) bool, stop func()) (io.Writer, io.Writer, *atomic.Bool) {
	fired := new(atomic.Bool)
	same := stdout != nil && sameWriter(stdout, stderr)
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	out := &lineWatch{w: stdout, match: match, fired: fired, stop: stop}
	if same {
		return out, out, fired
	}
	return out, &lineWatch{w: stderr, match: match, fired: fired, stop: stop}, fired
}

// sameWriter is os/exec's own test of whether Stdout and Stderr are one
// writer: interface equality, false for a writer whose type cannot be
// compared.
func sameWriter(a, b io.Writer) (same bool) {
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return a == b
}
