// SPDX-License-Identifier: Elastic-2.0

package lang

import "time"

// SourceMtimeGrainer is an OPTIONAL plugin extension for a language whose
// build judges a source unchanged by its mtime at a grain coarser than the
// filesystem's: a source rewritten within one grain of its last write can
// keep the object compiled from the bytes before. The workspace substrate
// then never gives a file new bytes within the grain its current ones were
// written in (adequacy.WithSourceMtimeGrain).
type SourceMtimeGrainer interface {
	SourceMtimeGrain() time.Duration
}

// SourceMtimeGrain is p's grain, or 0 for a language that declares none (no
// such build has been measured for it), whose writes then never wait.
func SourceMtimeGrain(p Plugin) time.Duration {
	if g, ok := p.(SourceMtimeGrainer); ok {
		return g.SourceMtimeGrain()
	}
	return 0
}

// SourceMtimeGrain: one second. On Swift 6.3.2, a mutant's run stopped about
// 0.5 s in and its original restored at once, the next `swift test` printed
// `Build complete!` without compiling the file and ran the mutant's code in
// 2 of 6 runs; with the original written in the next second, it recompiled
// in all 5. Not seen on 6.4.2 or 6.4.3 (swiftbuild), whose runs are slower
// to stop; declared for every Swift, since the language cannot tell which
// build system a command will use.
func (swiftPlugin) SourceMtimeGrain() time.Duration { return time.Second }
