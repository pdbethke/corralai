// SPDX-License-Identifier: Elastic-2.0

package lang

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// commandLauncher is a program that runs another program named on its own
// command line: `env`, `npx`, `bundle exec`, `python -m`. The words that
// follow it up to that program are the launcher's, and the first word that is
// not is where a program's name stands (programPositions).
//
// The table is a list of what corral can read, never a guess: a launcher not
// listed here is the command's program, so no word after it names a runner,
// and the command runs exactly as the operator wrote it, with no flag of
// corral's added. That is slower (no stop at the first failure, a killing
// test read from whatever the runner printed), never wrong. The other
// reading is the wrong one: `make pytest` is not pytest.
type commandLauncher struct {
	// subs are the launcher's subcommands that take a program next (`exec`
	// of `bundle exec`). Empty: the program follows the launcher's options.
	subs []string
	// bare also lets the program follow with no subcommand (`yarn jest`).
	bare bool
	// valueOpts are the launcher's options that take the next word as their
	// value, so that word is not the program.
	valueOpts []string
	// positional is how many bare words the launcher reads before the
	// program (`timeout 600`, `rustup run nightly`).
	positional int
	// module is the option after which the next word names the program as
	// a module (`python -m pytest`, `ruby -S rspec`), "" for none.
	module string
	// interpreter marks a launcher whose own word can be a runner's (`ruby`
	// is minitest's) and whose first bare word is the script it runs.
	interpreter bool
	// unreadable are options after which the launcher runs something
	// corral does not read (`python -c`, `npx -c`): no program position.
	unreadable []string
}

var commandLaunchers = map[string]commandLauncher{
	"env":      {valueOpts: []string{"-u", "--unset", "-C", "--chdir"}, unreadable: []string{"-S", "--split-string"}},
	"time":     {},
	"nohup":    {},
	"nice":     {valueOpts: []string{"-n", "--adjustment"}},
	"stdbuf":   {valueOpts: []string{"-i", "-o", "-e"}},
	"timeout":  {valueOpts: []string{"-s", "--signal", "-k", "--kill-after"}, positional: 1},
	"xvfb-run": {valueOpts: []string{"-n", "--server-num", "-s", "--server-args", "-e", "--error-file", "-f", "--auth-file", "-p", "--xauth-protocol", "-w", "--wait"}},
	"corepack": {},

	"npx":      {valueOpts: []string{"-p", "--package"}, unreadable: []string{"-c", "--call"}},
	"bunx":     {valueOpts: []string{"-p", "--package"}},
	"npm":      {subs: []string{"exec", "x"}, valueOpts: []string{"-p", "--package"}, unreadable: []string{"-c", "--call"}},
	"pnpm":     {subs: []string{"exec", "dlx"}, bare: true},
	"yarn":     {subs: []string{"exec", "run", "dlx"}, bare: true},
	"bun":      {subs: []string{"x", "run"}},
	"bundle":   {subs: []string{"exec"}},
	"composer": {subs: []string{"exec"}},

	"poetry": {subs: []string{"run"}},
	"pipenv": {subs: []string{"run"}},
	"pdm":    {subs: []string{"run"}},
	"hatch":  {subs: []string{"run"}},
	"rye":    {subs: []string{"run"}},
	"pixi":   {subs: []string{"run"}},
	"uv":     {subs: []string{"run"}, valueOpts: []string{"--with", "--with-editable", "--with-requirements", "-p", "--python", "--project", "--directory", "--group", "--extra", "--env-file"}},

	"mise":      {subs: []string{"exec", "x"}},
	"asdf":      {subs: []string{"exec"}},
	"rbenv":     {subs: []string{"exec"}},
	"pyenv":     {subs: []string{"exec"}},
	"nodenv":    {subs: []string{"exec"}},
	"doppler":   {subs: []string{"run"}},
	"infisical": {subs: []string{"run"}},
	"rustup":    {subs: []string{"run"}, positional: 1},

	"xcrun":  {valueOpts: []string{"--sdk", "-sdk", "--toolchain", "-toolchain"}},
	"sh":     {unreadable: []string{"-c"}},
	"bash":   {unreadable: []string{"-c"}},
	"dash":   {unreadable: []string{"-c"}},
	"zsh":    {unreadable: []string{"-c"}},
	"docker": {subs: []string{"run", "exec"}, positional: 1, valueOpts: containerValueOpts},
	"podman": {subs: []string{"run", "exec"}, positional: 1, valueOpts: containerValueOpts},

	"coverage": {subs: []string{"run"}, module: "-m", valueOpts: []string{"--rcfile", "--source", "--include", "--omit", "--data-file", "--context", "--concurrency"}},
	"python":   {module: "-m", interpreter: true, valueOpts: []string{"-W", "-X", "--check-hash-based-pycs"}, unreadable: []string{"-c"}},
	"node":     {interpreter: true, valueOpts: []string{"-r", "--require", "--import", "--loader", "--experimental-loader", "--conditions", "-C", "--env-file"}, unreadable: []string{"-e", "--eval", "-p", "--print"}},
	"php":      {interpreter: true, valueOpts: []string{"-d", "-c", "-z"}, unreadable: []string{"-r", "-B", "-R", "-E"}},
	"ruby":     {module: "-S", interpreter: true, valueOpts: []string{"-I", "-r", "-C", "-E"}, unreadable: []string{"-e"}},
}

// containerValueOpts are the options of `docker run` and `podman run` that
// take a value, so the image is the first bare word and the program the
// second.
var containerValueOpts = []string{"-v", "--volume", "-e", "--env", "--env-file", "-w", "--workdir", "-u", "--user",
	"--name", "--network", "--net", "-p", "--publish", "--mount", "--entrypoint", "--platform", "-m", "--memory",
	"--cpus", "-h", "--hostname", "-l", "--label", "--tmpfs", "--add-host", "--cap-add", "--cap-drop", "--security-opt",
	"--ulimit", "--shm-size", "--pull", "--userns", "--device", "--group-add"}

// pythonWord matches the names a Python interpreter goes by: python,
// python3, python3.12, pypy3, py, and a link to one under a name that starts
// the same way.
var pythonWord = regexp.MustCompile(`^(python|pypy)[0-9A-Za-z._-]*$|^py$`)

// programName is word as a program is looked up: its base name without a
// Windows launcher suffix.
func programName(word string) string {
	b := filepath.Base(word)
	return strings.TrimSuffix(strings.TrimSuffix(b, ".exe"), ".cmd")
}

func launcherFor(word string) (commandLauncher, bool) {
	n := programName(word)
	if pythonWord.MatchString(n) {
		n = "python"
	}
	l, ok := commandLaunchers[n]
	return l, ok
}

// programPositions are the indices of cmd where a program's name stands: the
// first word after any `NAME=value` assignments, then, while that word is a
// launcher corral reads (commandLaunchers), the word the launcher runs. An
// interpreter's own word is a position too, and so is the script or module
// it is handed. Every other word is an argument: a target, a path, an
// option's value. It is the one rule for where a runner's word names a
// runner (wordIndex), so the rows cannot disagree about it.
func programPositions(cmd []string) []int {
	var out []int
	i := 0
	for i < len(cmd) {
		for i < len(cmd) && isAssignment(cmd[i]) {
			i++
		}
		if i >= len(cmd) {
			return out
		}
		l, ok := launcherFor(cmd[i])
		if !ok {
			out = append(out, i)
			// A program corral does not read that hands a command over
			// after its own "--" (`tox -e py -- pytest tests`, `nox -s
			// tests -- pytest`): the word after the separator is where
			// that command's program stands. Not after a runner's own
			// "--", where the words are the runner's arguments.
			sep := slices.Index(cmd[i:], "--")
			if sep < 0 || isRunnerWord(programName(cmd[i])) {
				return out
			}
			i += sep + 1
			continue
		}
		if l.interpreter {
			out = append(out, i)
		}
		next, ok := l.program(cmd, i+1)
		if !ok {
			return out
		}
		i = next
	}
	return out
}

// program is the index in cmd, from at, of the word l runs, ok=false when it
// names none corral can read.
func (l commandLauncher) program(cmd []string, at int) (int, bool) {
	sub := len(l.subs) == 0
	left := l.positional
	for i := at; i < len(cmd); i++ {
		w := cmd[i]
		switch {
		case w == "--":
			if !sub && !l.bare {
				return 0, false
			}
			return i + 1, i+1 < len(cmd)
		case slices.Contains(l.unreadable, w):
			return 0, false
		case l.module != "" && w == l.module:
			return i + 1, i+1 < len(cmd)
		case slices.Contains(l.valueOpts, w):
			i++
		case strings.HasPrefix(w, "-"):
		case isAssignment(w) && programName(cmd[at-1]) == "env":
		case !sub && slices.Contains(l.subs, w):
			sub = true
		case !sub && !l.bare:
			return 0, false
		case left > 0:
			left--
		default:
			return i, true
		}
	}
	return 0, false
}

// isAssignment reports whether w is a shell `NAME=value` word.
func isAssignment(w string) bool {
	eq := strings.IndexByte(w, '=')
	if eq <= 0 {
		return false
	}
	for i, r := range w[:eq] {
		if r != '_' && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// subcommandIndex is the index of sub where it is the subcommand of the
// program named program in cmd (`nextest` of `cargo nextest`, after an
// optional `+toolchain`), or -1. A word equal to sub anywhere else is an
// argument: `cargo test -p nextest` runs cargo test.
func subcommandIndex(cmd []string, program, sub string) int {
	i := wordIndex(cmd, program)
	if i < 0 {
		return -1
	}
	j := i + 1
	if j < len(cmd) && strings.HasPrefix(cmd[j], "+") {
		j++
	}
	if j < len(cmd) && cmd[j] == sub {
		return j
	}
	return -1
}

// runnerWords is every word a row of the runner table is named by, in any
// language, with the programs some rows are detected from. Filled in init
// and not in its declaration: the table's rows reach wordIndex through their
// own functions, which would make the declaration depend on itself.
var runnerWords = map[string]bool{"go": true, "node": true, "cargo-nextest": true}

func init() {
	for _, r := range runners {
		for _, w := range r.Words {
			runnerWords[w] = true
		}
	}
}

// isRunnerWord reports whether name is one of runnerWords.
func isRunnerWord(name string) bool { return runnerWords[name] }
