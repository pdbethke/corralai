// SPDX-License-Identifier: Elastic-2.0

package lang

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// TestBreaker is a language that can make a test file's own tests fail when
// they run. It is what tells two runs that look the same apart: an authored
// test that ran and killed nothing, and one the operator's command filtered
// out (`go test -run Unit`, `pytest -m unit`), which passes on every mutant
// because it never ran. Invalid source at the test's path cannot: the build
// or the collection fails on it before any filter applies (CR-20261214-14).
//
// BreakTests returns src changed so that every test it declares fails when it
// runs, and nothing else does: the names, tags and markers a filter selects
// by are the test's own, and another file's tests are not touched. A planted
// test with a name of its own was the alternative and is wrong both ways: a
// filter can leave it out and still select the real test, or the reverse.
//
// The answer is read in one direction only. A run that PASSES on the broken
// file did not run its tests, so ok must be false for any source where a
// broken test could run and the run still pass: a test meant to fail
// (xfail, todo, pending), or a file whose tests the reader cannot list
// completely. A run that fails says no more than invalid source would have,
// so a change that does not compile costs the diagnosis and never invents
// one.
type TestBreaker interface {
	BreakTests(testPath, src string) (broken string, ok bool)
}

// BreakTests is p's TestBreaker applied to src; ok is false for a language
// that has none.
func BreakTests(p Plugin, testPath, src string) (string, bool) {
	b, ok := p.(TestBreaker)
	if !ok {
		return "", false
	}
	return b.BreakTests(testPath, src)
}

// breakMessage is what a broken test fails with.
const breakMessage = "corral control: this test was made to fail"

// insertion is text put into a source before the byte at.
type insertion struct {
	at   int
	text string
}

// insertAll applies insertions made against src; ok is false when there are
// none, since a file with nothing broken in it proves nothing.
func insertAll(src string, ins []insertion) (string, bool) {
	if len(ins) == 0 {
		return "", false
	}
	slices.SortStableFunc(ins, func(a, b insertion) int { return a.at - b.at })
	var b strings.Builder
	last := 0
	for _, in := range ins {
		b.WriteString(src[last:in.at])
		b.WriteString(in.text)
		last = in.at
	}
	b.WriteString(src[last:])
	return b.String(), true
}

// bodyInsertion is text put first in the body of the function whose name is
// token fn: after the first "{" outside the parameter list. ok is false when
// the function has no body.
func bodyInsertion(toks []string, ends []int, fn int, text string) (insertion, bool) {
	depth := 0
	for i := fn + 1; i < len(toks); i++ {
		switch toks[i] {
		case "(", "[":
			depth++
		case ")", "]":
			depth--
		case ";", "}":
			if depth == 0 {
				return insertion{}, false
			}
		case "{":
			if depth == 0 {
				return insertion{at: ends[i], text: text}, true
			}
		}
	}
	return insertion{}, false
}

// BreakTests panics first in every Test function. A file with a fuzz target
// or an example is refused: `go test` runs those too and TestNamesInSource
// does not list them.
func (g goPlugin) BreakTests(testPath, src string) (string, bool) {
	names := g.TestNamesInSource(testPath, src)
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, testPath, src, 0)
	if err != nil {
		return "", false
	}
	var ins []insertion
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Body == nil {
			continue
		}
		if strings.HasPrefix(fn.Name.Name, "Fuzz") || strings.HasPrefix(fn.Name.Name, "Example") {
			return "", false
		}
		if slices.Contains(names, fn.Name.Name) {
			ins = append(ins, insertion{fset.Position(fn.Body.Lbrace).Offset + 1, " panic(" + strconv.Quote(breakMessage) + ");"})
		}
	}
	return insertAll(src, ins)
}

var pyMeantToFail = regexp.MustCompile(`xfail|expectedFailure`)

// BreakTests adds a module set-up that raises. pytest and unittest both call
// setUpModule before the first test of the module they RUN, so a module whose
// every test is deselected passes; defined last, it replaces the file's own.
func (pyPlugin) BreakTests(_, src string) (string, bool) {
	if pyMeantToFail.MatchString(src) {
		return "", false
	}
	return src + "\n\ndef setUpModule():\n    raise RuntimeError(" + strconv.Quote(breakMessage) + ")\n", true
}

var (
	// A test declared to fail, or whose failure the runner does not count.
	jsMeantToFail = regexp.MustCompile(`\.\s*(failing|fails|todo)\b|\b(todo|expectFailure)\s*:`)
	jsHookImport  = regexp.MustCompile(`\bfrom\s*['"](node:test|vitest|@jest/globals)['"]`)
	jsHookRequire = regexp.MustCompile(`\brequire\s*\(\s*['"](node:test|vitest|@jest/globals)['"]\s*\)`)
	// What must stay first in the file: a hashbang, and the comments a
	// runner reads its options from (jest's @jest-environment docblock).
	jsHead = regexp.MustCompile(`^(#![^\n]*\n)?(\s*(//[^\n]*(\n|$)|/\*(?s:.*?)\*/))*`)
)

func jsBreakTests(testPath, src, anyType string) (string, bool) {
	if jsMeantToFail.MatchString(src) {
		return "", false
	}
	throw := "throw new Error(" + strconv.Quote(breakMessage) + ");"
	hook := "() => { " + throw + " }"
	var line string
	if m := jsHookImport.FindStringSubmatch(src); m != nil {
		line = "import { beforeEach as corralBreak } from " + strconv.Quote(m[1]) + "; corralBreak(" + hook + ");"
	} else if m := jsHookRequire.FindStringSubmatch(src); m != nil {
		line = "require(" + strconv.Quote(m[1]) + ").beforeEach(" + hook + ");"
	} else {
		// The runner's globals: jest's, vitest's and mocha's beforeEach, or
		// setup under mocha's tdd interface. With neither, loading the file
		// throws and the run fails, which claims nothing. mocha's hook at
		// the top of a file is every file's, so it looks at whose test is
		// about to run; the others' are the file's own and have no
		// currentTest.
		g, this := "globalThis", ""
		if anyType != "" {
			g, this = "(globalThis"+anyType+")", "this: any"
		}
		line = "(" + g + ".beforeEach || " + g + ".setup)(function (" + this + ") { const f = this && this.currentTest && this.currentTest.file; " +
			"if (f && !f.endsWith(" + strconv.Quote(path.Base(testPath)) + ")) return; " + throw + " });"
	}
	at := len(jsHead.FindString(src))
	return insertAll(src, []insertion{{at, "\n;" + line + "\n"}})
}

// BreakTests registers, before the file's first test, a hook that throws
// before each of the file's tests: a hook runs only for a test the runner
// selected. First and not last, because a test under a top-level await has
// finished before the file's last line runs.
func (jsPlugin) BreakTests(testPath, src string) (string, bool) {
	return jsBreakTests(testPath, src, "")
}

// BreakTests is JavaScript's (see jsPlugin.BreakTests), typed for ts-jest.
func (tsPlugin) BreakTests(testPath, src string) (string, bool) {
	return jsBreakTests(testPath, src, " as any")
}

var (
	rubyMeantToFail = regexp.MustCompile(`\bpending\b`)
	rubyDataSection = regexp.MustCompile(`(?m)^__END__\s*$`)
)

// rubyBreak raises before each test this file declares, under whichever of
// rspec and minitest the run loaded; with neither, loading the file raises.
// Both hooks are the whole run's, so each asks whose test it is: rspec by the
// file of the example's groups, minitest by the file of the test method.
const rubyBreak = `
corral_file = File.expand_path(__FILE__)
corral_known = false
if defined?(RSpec) && RSpec.respond_to?(:configure)
  corral_known = true
  RSpec.configure do |c|
    c.before(:each) do |e|
      raise MESSAGE if e.example_group.parent_groups.any? { |g| g.metadata[:absolute_file_path] == corral_file }
    end
  end
end
if defined?(Minitest::Test)
  corral_known = true
  Minitest::Test.prepend(Module.new do
    define_method(:before_setup) do
      at = method(name).source_location
      raise MESSAGE if at && File.expand_path(at[0]) == corral_file
      super()
    end
  end)
end
raise MESSAGE unless corral_known
`

// BreakTests appends rubyBreak. A pending example is meant to fail, and
// nothing after __END__ is code, so a file with either is refused.
func (rubyPlugin) BreakTests(_, src string) (string, bool) {
	if rubyMeantToFail.MatchString(src) || rubyDataSection.MatchString(src) {
		return "", false
	}
	return src + "\n" + strings.ReplaceAll(rubyBreak, "MESSAGE", strconv.Quote(breakMessage)), true
}

// phpClassOpen is a class declaration up to its "{", in blanked code. Neither
// Foo::class nor an anonymous class (`new class extends Foo {`) is one.
var phpClassOpen = regexp.MustCompile(`(?i)(?:^|[^:\w$])class\s+(\w+)[^{};()]*\{`)

// phpBreak is a before-test method PHPUnit runs for each selected test, by
// the annotation up to PHPUnit 11 and by the attribute from 10. The attribute
// is on a line of its own because PHP 7 reads it as a comment.
const phpBreak = `
    /** @before */
    #[\PHPUnit\Framework\Attributes\Before]
    public function corralBreak(): void { throw new \RuntimeException('` + breakMessage + `'); }
`

// BreakTests gives every class of the file phpBreak. A file with no test
// method corral can list (Pest's closures) is refused.
func (p phpPlugin) BreakTests(testPath, src string) (string, bool) {
	code, ok := phpCode(src)
	if !ok || len(p.TestNamesInSource(testPath, src)) == 0 {
		return "", false
	}
	var ins []insertion
	for _, m := range phpClassOpen.FindAllStringSubmatchIndex(code, -1) {
		if n := strings.ToLower(code[m[2]:m[3]]); n != "extends" && n != "implements" {
			ins = append(ins, insertion{m[1], phpBreak})
		}
	}
	return insertAll(src, ins)
}

// BreakTests panics first in every test function, behind an `if true` so a
// crate that denies warnings does not reject the rest of the body as
// unreachable. A #[should_panic] test returns instead: not panicking is what
// fails it. Refused: a file that can declare a test meant to panic in a way
// the scan does not see (test_case's `=> panics`, a should_panic under
// cfg_attr).
func (rustPlugin) BreakTests(_, src string) (string, bool) {
	code, ok := rustCode(src)
	if !ok {
		return "", false
	}
	toks, ends := identTokenEnds(code, "r#")
	fns, _, _ := rustTestFns(toks)
	var ins []insertion
	panics := 0
	for _, fn := range fns {
		text := " if true { panic!(" + strconv.Quote(breakMessage) + "); }"
		if fn.shouldPanic {
			panics++
			text = " if true { return; }"
		}
		in, ok := bodyInsertion(toks, ends, fn.tok, text)
		if !ok {
			return "", false
		}
		ins = append(ins, in)
	}
	for _, t := range toks {
		switch t {
		case "should_panic":
			panics--
		case "panics":
			return "", false
		}
	}
	if panics != 0 {
		return "", false
	}
	return insertAll(src, ins)
}

// BreakTests traps first in every test function: a trap fails the run under
// XCTest and swift-testing alike, needs neither's import, and no known-issue
// or expected-failure scope absorbs it. `if Bool(true)` because the compiler
// warns on code after a bare fatalError, and a package may deny warnings.
func (p swiftPlugin) BreakTests(testPath, src string) (string, bool) {
	target, ok := swiftTestTarget(testPath)
	if !ok || !swiftModuleName.MatchString(target) {
		return "", false
	}
	code, ok := swiftCode(src)
	if !ok {
		return "", false
	}
	toks, ends := identTokenEnds(code, "")
	names, fns := swiftTestFns(target, toks)
	if len(names) == 0 {
		return "", false
	}
	var ins []insertion
	for _, fn := range fns {
		in, ok := bodyInsertion(toks, ends, fn, " if Bool(true) { fatalError("+strconv.Quote(breakMessage)+") };")
		if !ok {
			return "", false
		}
		ins = append(ins, in)
	}
	return insertAll(src, ins)
}
