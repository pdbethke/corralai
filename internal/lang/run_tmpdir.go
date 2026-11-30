// SPDX-License-Identifier: Elastic-2.0

package lang

// RunTmpDirVar names the directory a workspace run's corral wrappers make
// their temporary files in. The workspace runner (adequacy.WorkspaceRunner)
// makes one directory for each run, puts it in this variable, and removes it
// from Go when the run has ended, however it ended.
//
// Every wrapper corral puts around a command (the record and report hooks,
// the coverage and unit-listing scripts) makes its temporary files with
// mktemp and removes them in an EXIT trap. A trap does not run when the
// process is killed: a timed-out run, or a mutant's run stopped at its first
// failing test, left the wrapper's directory in the host's temporary
// directory, one for every such run. A directory corral made and removes
// itself does not depend on the shell living to its end.
//
// Only corral's own files go there. The run's TMPDIR is left as the operator
// set it: jest, for one, keeps its cache under the temporary directory, and a
// fresh TMPDIR on every run would start every jest run with an empty cache.
//
// Where the variable is unset (a jailed run, whose /tmp is the jail's and goes
// with it, or a runner that makes no such directory), mktemp works as it
// always did. The jail's environment is built from a short list of names
// (sandbox.MinimalEnv), so an operator's own value never reaches it.
const RunTmpDirVar = "CORRALAI_RUN_TMPDIR"

// shMktempDir and shMktempFile are the body of a `$( … )` that makes a
// temporary directory or file, in RunTmpDirVar's directory when it is set.
// TMPDIR is set for mktemp alone, as a command prefix, so nothing the
// wrapper runs afterwards sees it changed. mktemp's -p would say the same in
// fewer words, but not every BSD mktemp has it.
const (
	shMktempDir  = `if [ -n "${` + RunTmpDirVar + `-}" ]; then TMPDIR=$` + RunTmpDirVar + ` mktemp -d; else mktemp -d; fi`
	shMktempFile = `if [ -n "${` + RunTmpDirVar + `-}" ]; then TMPDIR=$` + RunTmpDirVar + ` mktemp; else mktemp; fi`
)
