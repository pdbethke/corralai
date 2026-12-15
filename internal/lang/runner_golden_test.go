// SPDX-License-Identifier: Elastic-2.0

package lang

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// testdata/runner-golden.json was captured from the per-plugin methods the
// runner table replaced (commit 0eaba5b9, before any of them moved) and is
// never regenerated: it is the record of what corral did, and the table is
// held to it — every answer the plugins gave, exactly (goldenDiffs), but for
// the answers a numbered finding showed to be defects (goldenCorrections).

// goldenCommands is every command shape the runner table must answer for
// exactly as the per-plugin methods did: each plugin's stock command, the
// operator commands in docs and the sweep, wrappers no row recognises, and
// shell-wrapped forms. Every plugin is asked about every command, so a
// command claimed by the wrong language shows up too.
func goldenCommands() [][]string {
	cmds := [][]string{
		{"go", "test", "./..."}, {"go", "test", "-run", "TestX", "./pkg/..."}, {"gotestsum", "--", "./..."}, {"make", "test"},
		{"python3", "-m", "pytest", "-q"}, {".venv/bin/pytest", "-x"}, {"python3", "-m", "unittest", "discover"}, {"tox"},
		{"sh", "-c", "pytest -q"},
		{"node", "--test"}, {"node", "--experimental-strip-types", "--test"}, {"npx", "jest"}, {"npx", "mocha"}, {"npx", "vitest", "run"}, {"npm", "test"},
		{"rspec"}, {"bundle", "exec", "rspec"}, {"ruby", "-Itest", "test/t_test.rb"},
		{"vendor/bin/phpunit"}, {"./tools/phpunit/vendor/bin/phpunit"}, {"composer", "test"},
		{"cargo", "test"}, {"cargo", "test", "-p", "fuzzy_match"}, {"cargo", "test", "--", "--test-threads", "1"},
		{"cargo", "nextest", "run"}, {"cargo", "nextest", "run", "-p", "x", "--", "--nocapture"}, {"cargo", "nextest", "run", "-E", "test(fuzzy)"},
	}
	for _, n := range Names() {
		if !goldenLanguages[n] {
			continue
		}
		p, _ := ByName(n)
		cmds = append(cmds, p.TestCmd())
	}
	return cmds
}

// goldenLanguages are the languages the golden recorded plugin answers for
// (the first field of every key). A language registered after the capture has
// no plugin answers to be held to, so neither its stock command nor its own
// answers are asked here: its row is held by that language's own tests, and
// the table's answers for the OLDER languages are unchanged by it.
var goldenLanguages = func() map[string]bool {
	b, err := os.ReadFile("testdata/runner-golden.json")
	if err != nil {
		return nil // TestRunnerTableAnswersAsThePluginsDid fails on the same read
	}
	var recorded map[string]string
	if err := json.Unmarshal(b, &recorded); err != nil {
		return nil
	}
	langs := map[string]bool{}
	for k := range recorded {
		langs[strings.SplitN(k, "|", 2)[0]] = true
	}
	return langs
}()

// goldenOutputs are runner outputs the parsers must read identically: every
// captured file under testdata/rust, the outputs the per-language parser
// tests hold as package constants, and the literal list/summary outputs
// those tests pass inline.
func goldenOutputs(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{
		"empty":                     "",
		"prose":                     "FAILED because the venv was missing\n",
		"py-short-summary":          pytestShortSummary,
		"py-collection-error":       pytestCollectionError,
		"py-error-before-failed":    pytestErrorBeforeFailed,
		"py-no-summary":             pytestNoSummary,
		"py-collect-only":           "tests/test_recipes.py::TakeTests::test_take\ntests/test_recipes.py::TakeTests::test_negative_take\n\n2 tests collected in 0.01s\n",
		"py-passed":                 "13 passed in 0.06s",
		"py-collected-none":         "collected 0 items",
		"go-parent-and-subtest":     goTestParentAndSubtest,
		"go-subtest-first":          goTestSubtestFirst,
		"go-no-summary":             goTestNoSummary,
		"go-build-failure":          goBuildFailure,
		"go-list":                   "TestTake\nTestNegativeTake\nExampleTake\nok  \tgithub.com/x/recipes\t0.002s\n",
		"php-failure-summary":       phpunitFailureSummary,
		"php-fatal-error":           phpunitFatalError,
		"php-clean-pass":            phpunitCleanPass,
		"rust-libtest-list":         "   Compiling demo v0.1.0 (/tmp/demo)\n     Running unittests src/lib.rs (target/debug/deps/demo-1)\ninline::a: test\ntests::a: test\ntests::b: test\n\n3 tests, 0 benchmarks\n",
		"rust-nextest-list":         "   Compiling demo v0.1.0 (/tmp/demo)\ndemo inline::a\ndemo inline::a_longer\ndemo tests::a\ndemo tests::b\ndemo::integ a\n",
		"py-failed-with-error-tail": "=========================== short test summary info ============================\nFAILED tests/test_cli_corral.py::test_with_appcontext_ctx_invoke - AttributeError: ...\nFAILED tests/test_cli_corral.py::test_set_app_option - assert 2 == 0\n3 failed, 10 passed in 0.06s",
	}
	err := filepath.WalkDir("testdata/rust", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".txt" || filepath.Base(path) == "PROVENANCE.txt" {
			return err
		}
		b, err := os.ReadFile(path) // #nosec G304 -- test fixture under testdata
		if err != nil {
			return err
		}
		out[filepath.ToSlash(path)] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func show(v any, ok ...bool) string {
	if len(ok) == 1 && !ok[0] {
		return "not-ok"
	}
	s := fmt.Sprintf("%q", v)
	if len(s) > 256 {
		// A long answer (a list parser reading a whole captured run) is kept
		// as its digest: still an exact comparison, without a megabyte golden.
		return fmt.Sprintf("sha256:%x len=%d", sha256.Sum256([]byte(s)), len(s))
	}
	return s
}

// captureNew asks the runner table the same questions captureOld asked the
// plugins. Output parsers are asked under EVERY corpus command and must give
// the golden's single answer under each: the old parsers never looked at the
// command, and the fallback to a language's Default row must keep it so.
func captureNew(t *testing.T) map[string]string {
	t.Helper()
	got := map[string]string{}
	outs := goldenOutputs(t)
	for _, n := range Names() {
		if !goldenLanguages[n] {
			continue
		}
		p, _ := ByName(n)
		for _, cmd := range goldenCommands() {
			key := strings.Join(cmd, " ")
			a, ok := FailFastArgsFor(p, Cmd(cmd))
			got[n+"|failfast|"+key] = show(a, ok)
			l, ok := ListTestsCmd(p, Cmd(cmd), "tests/test_x.py")
			got[n+"|list|"+key] = show(l, ok)
			s, ok := SingleTestCmd(p, Cmd(cmd), "tests/test_x.py", "tests::a")
			got[n+"|single|"+key] = show(s, ok)
			for _, dir := range []string{"testdata/rust/libtest", t.TempDir()} {
				base := filepath.Base(dir)
				if base != "libtest" {
					base = "empty-dir"
				}
				got[n+"|disclose|"+key+"|"+base] = show(withoutReportDisclosures(p, Cmd(cmd), RunDisclosures(p, dir, Cmd(cmd))))
			}
			for name, o := range outs {
				got[n+"|parselist|"+key+"|"+name] = show(ParseTestList(p, Cmd(cmd), o))
			}
		}
		for name, o := range outs {
			answers := map[string]map[string]bool{}
			note := func(c, v string) {
				if answers[c] == nil {
					answers[c] = map[string]bool{}
				}
				answers[c][v] = true
			}
			for _, cmd := range goldenCommands() {
				if fp := FailureParserFor(p, Cmd(cmd)); fp != nil {
					note("firstfailure", show(fp.FirstFailure([]byte(o))))
					if fr, ok := fp.(FlakyReporter); ok {
						note("flaky", show(fr.FlakyTests([]byte(o))))
					}
				}
			}
			if failed, ok := DeselectorFor(p, Cmd(p.TestCmd())); ok {
				f := failed(o)
				got[n+"|failedtests|"+name] = show(f)
				// The plugins answered the arguments appended to the stock
				// command; DeselectCmd answers the whole command.
				var args []string
				if cmd, ok := DeselectCmd(p, Cmd(p.TestCmd()), f); ok {
					args = cmd[len(p.TestCmd()):]
				}
				got[n+"|deselect|"+name] = show(args)
			}
			for c, vs := range answers {
				if len(vs) != 1 {
					t.Errorf("%s|%s|%s depends on the command: %v", n, c, name, vs)
				}
				for v := range vs {
					got[n+"|"+c+"|"+name] = v
				}
			}
		}
	}
	return got
}

// withoutReportDisclosures is lines without the ones ReportCmd's flags and
// hook add (reportDisclosures): the plugins added no report flags, so those
// lines answer a question the golden never asked, and their own tests
// (TestRunDisclosuresSayWhenReportArgsAreAdded) pin them. Every other line
// must still be the plugins' answer exactly.
func withoutReportDisclosures(p Plugin, inv Invocation, lines []string) []string {
	added := reportDisclosures(p, inv)
	if len(added) == 0 {
		return lines
	}
	var out []string
	for _, l := range lines {
		if !slices.Contains(added, l) {
			out = append(out, l)
		}
	}
	return out
}

func TestRunnerTableAnswersAsThePluginsDid(t *testing.T) {
	b, err := os.ReadFile("testdata/runner-golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]string
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	want, unused := correctedGolden(want, goldenCorrections)
	for _, c := range unused {
		t.Errorf("golden correction %s (%s) matches no golden answer: remove it", c.finding, c.question)
	}
	for _, d := range goldenDiffs(want, captureNew(t)) {
		t.Error(d)
	}
}

// goldenCorrection is one answer the golden records that was a defect. The
// golden is never regenerated, so the file keeps what the plugins said and
// the correction stands here under the finding that showed it wrong. It
// replaces exactly one recorded answer to one question by exactly one other:
// the table is held to the new answer as strictly as it was to the old.
type goldenCorrection struct{ finding, question, was, now string }

var goldenCorrections = []goldenCorrection{
	// Both ran over the whole module, so another package's test of the same
	// name answered for the one named (docs/reviews/2026-12-14.md).
	{"CR-20261214-04", "go|single", `["go" "test" "-run" "^tests::a$" "./..."]`, `["go" "test" "-run" "^tests::a$" "./tests"]`},
	{"CR-20261214-04", "go|list", `["go" "test" "-list" ".*" "./..."]`, `["go" "test" "-list" ".*" "./tests"]`},
}

// correctedGolden is want with each correction applied where the recorded
// answer is the one it corrects, and the corrections that applied nowhere.
func correctedGolden(want map[string]string, corrections []goldenCorrection) (map[string]string, []goldenCorrection) {
	out := maps.Clone(want)
	var unused []goldenCorrection
	for _, c := range corrections {
		used := false
		for k, w := range want {
			if strings.HasPrefix(k, c.question+"|") && w == c.was {
				out[k], used = c.now, true
			}
		}
		if !used {
			unused = append(unused, c)
		}
	}
	return out, unused
}

// A correction must not loosen the golden: the old answer is now refused, so
// is any third one, and another question's answer is untouched.
func TestAGoldenCorrectionReplacesOneAnswerOnly(t *testing.T) {
	fix := []goldenCorrection{{"X-1", "go|single", "old", "new"}}
	want, unused := correctedGolden(map[string]string{"go|single|a": "old", "go|single|b": "other", "go|list|a": "old"}, fix)
	if len(unused) != 0 {
		t.Fatalf("unused = %v", unused)
	}
	if d := goldenDiffs(want, map[string]string{"go|single|a": "new", "go|single|b": "other", "go|list|a": "old"}); len(d) != 0 {
		t.Errorf("the corrected answer was refused: %v", d)
	}
	if d := goldenDiffs(want, map[string]string{"go|single|a": "old", "go|single|b": "new", "go|list|a": "new"}); len(d) != 3 {
		t.Errorf("want all three departures caught, got %v", d)
	}
	if _, unused := correctedGolden(map[string]string{"go|single|a": "other"}, fix); len(unused) != 1 {
		t.Errorf("a correction that matches nothing was not reported")
	}
}

// noAnswer is how the golden renders "the plugins had no answer here": a
// refused command, an empty list, an empty failure name.
var noAnswer = map[string]bool{"not-ok": true, "[]": true, `""`: true}

// writtenWhenHad are the questions captureNew asks only of a language whose
// runner HAS the capability (a FailureParser, a salvage pair): the plugins
// wrote no key at all where they had none, so a key missing from the golden
// is a no-answer, not a question the golden never asked.
var writtenWhenHad = map[string]bool{"firstfailure": true, "flaky": true, "failedtests": true, "deselect": true}

// goldenDiffs is every way got departs from the plugins' answers. The table
// may ADD an answer where the plugins had none — that is each later phase
// filling a capability, and it cannot change what any run did before — but
// never change an answer, and never answer a question the golden never asked.
func goldenDiffs(want, got map[string]string) []string {
	var diffs []string
	for k, w := range want {
		if g := got[k]; g != w && !noAnswer[w] {
			diffs = append(diffs, fmt.Sprintf("%s: table %s, golden %s", k, g, w))
		}
	}
	for k, g := range got {
		if _, ok := want[k]; !ok && !writtenWhenHad[goldenQuestion(k)] {
			diffs = append(diffs, fmt.Sprintf("%s: answered by the table (%s) but not by the plugins", k, g))
		}
	}
	slices.Sort(diffs)
	return diffs
}

// goldenQuestion is the question a golden key asks: its second field
// (language|question|...).
func goldenQuestion(k string) string {
	if f := strings.Split(k, "|"); len(f) > 1 {
		return f[1]
	}
	return ""
}

// The add-only rule must still catch a changed answer: the negative control
// for goldenDiffs, so relaxing it for new capabilities cannot silently relax
// it for old ones.
func TestGoldenAddOnlyRuleStillCatchesAChange(t *testing.T) {
	want := map[string]string{"a": `"x"`, "b": "not-ok", "c": "[]"}
	if d := goldenDiffs(want, map[string]string{"a": `"x"`, "b": `["new"]`, "c": `["new"]`}); len(d) != 0 {
		t.Errorf("an answer added where the plugins had none was refused: %v", d)
	}
	if d := goldenDiffs(want, map[string]string{"a": `"y"`, "b": "not-ok", "c": "[]"}); len(d) != 1 {
		t.Errorf("a changed answer was not caught: %v", d)
	}
	if d := goldenDiffs(want, map[string]string{"a": `"x"`, "b": "not-ok", "c": "[]", "d": `"z"`}); len(d) != 1 {
		t.Errorf("a key the plugins never answered was not caught: %v", d)
	}
	if d := goldenDiffs(want, map[string]string{"a": `"x"`, "b": "not-ok", "c": "[]", "ruby|firstfailure|out": `"t"`}); len(d) != 0 {
		t.Errorf("a failure parser the plugins lacked was refused: %v", d)
	}
}
