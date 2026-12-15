// SPDX-License-Identifier: Elastic-2.0

package lang

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// CR-20261214-04: a one-test run names the test's own package, and keeps the
// options the operator's suite is built and run with.
func TestGoOneTestRunIsScopedToItsPackage(t *testing.T) {
	g, _ := ByName("go")
	for _, c := range []struct {
		name, testPath string
		argv           []string
		single, list   string // "" = refused
	}{
		{"stock command", "parse/parse_test.go", []string{"go", "test", "./..."},
			"go test -run ^TestParse$ ./parse", "go test -list .* ./parse"},
		{"test at the root", "parse_test.go", []string{"go", "test", "./..."},
			"go test -run ^TestParse$ .", "go test -list .* ."},
		{"build tags kept", "parse/parse_test.go", []string{"go", "test", "-tags", "integration", "-race", "-v", "./..."},
			"go test -tags integration -race -v -run ^TestParse$ ./parse", "go test -tags integration -race -list .* ./parse"},
		{"operator's own filters replaced", "parse/parse_test.go", []string{"go", "test", "-run", "TestOther", "-skip=TestParse", "-short", "./..."},
			"go test -short -run ^TestParse$ ./parse", "go test -list .* ./parse"},
		{"test binary arguments kept", "parse/parse_test.go", []string{"go", "test", "./...", "-args", "-update"},
			"go test -run ^TestParse$ ./parse -args -update", "go test -list .* ./parse"},
		{"gotestsum's go arguments kept", "parse/parse_test.go", []string{"gotestsum", "--format", "dots", "--", "-tags=integration", "./..."},
			"go test -tags=integration -run ^TestParse$ ./parse", "go test -tags=integration -list .* ./parse"},
		{"a command go's options cannot be read from", "parse/parse_test.go", []string{"make", "test"},
			"go test -run ^TestParse$ ./parse", "go test -list .* ./parse"},
		{"a filter the test binary reads itself", "parse/parse_test.go", []string{"go", "test", "./...", "-args", "-test.run=TestOther"}, "", ""},
		{"another working directory", "parse/parse_test.go", []string{"go", "test", "-C", "sub", "./..."}, "", ""},
		{"an unreadable option", "parse/parse_test.go", []string{"go", "test", "-nosuch", "value", "./..."}, "", ""},
		{"no test file", "", []string{"go", "test", "./..."}, "", ""},
		{"a file outside the repository", "../x/parse_test.go", []string{"go", "test", "./..."}, "", ""},
	} {
		before := slices.Clone(c.argv)
		check := func(what, want string, got []string, ok bool) {
			t.Helper()
			if ok != (want != "") || strings.Join(got, " ") != want {
				t.Errorf("%s: %s = %q ok=%v, want %q", c.name, what, strings.Join(got, " "), ok, want)
			}
		}
		single, ok := SingleTestCmd(g, Cmd(c.argv), c.testPath, "TestParse")
		check("single", c.single, single, ok)
		list, ok := ListTestsCmd(g, Cmd(c.argv), c.testPath)
		check("list", c.list, list, ok)
		if !slices.Equal(before, c.argv) {
			t.Errorf("%s: the operator's command was changed to %q", c.name, c.argv)
		}
	}
}

// The same defect, executed: another package's test of the same name fails,
// and the one-test run must not see it. The tagged test only exists under the
// operator's -tags, so dropping them would run no test at all.
func TestGoOneTestRunDoesNotRunAnotherPackagesTest(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go is not on PATH")
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.21\n",
		"a/a_test.go": "//go:build integration\n\npackage a\n\nimport \"testing\"\n\nfunc TestParse(t *testing.T) { t.Log(\"RAN A\") }\n",
		"b/b_test.go": "package b\n\nimport \"testing\"\n\nfunc TestParse(t *testing.T) { t.Fatal(\"RAN B\") }\nfunc TestOnlyInB(t *testing.T) {}\n",
	} {
		f := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(f), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(cmd []string) (string, error) {
		c := exec.Command(cmd[0], cmd[1:]...) // #nosec G204 -- the command under test, over a fixture module
		c.Dir = dir
		c.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off")
		out, err := c.CombinedOutput()
		return string(out), err
	}
	g, _ := ByName("go")
	inv := Cmd([]string{goBin, "test", "-tags", "integration", "-v", "./..."})
	single, ok := SingleTestCmd(g, inv, "a/a_test.go", "TestParse")
	if !ok {
		t.Fatal("no one-test command")
	}
	if out, err := run(single); err != nil || !strings.Contains(out, "RAN A") || strings.Contains(out, "RAN B") {
		t.Errorf("%q: err=%v\n%s", single, err, out)
	}
	list, ok := ListTestsCmd(g, inv, "a/a_test.go")
	if !ok {
		t.Fatal("no listing command")
	}
	out, err := run(list)
	if got := ParseTestList(g, inv, out); err != nil || !slices.Equal(got, []string{"TestParse"}) {
		t.Errorf("%q listed %q (err=%v), want only package a's TestParse\n%s", list, got, err, out)
	}
}
