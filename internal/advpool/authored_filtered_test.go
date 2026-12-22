// SPDX-License-Identifier: Elastic-2.0

package advpool_test

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/pdbethke/corralai/internal/adequacy"
	"github.com/pdbethke/corralai/internal/advpool"
)

// CR-20261214-14. Under a command with a filter (`go test -run Unit`,
// `pytest -m unit`) a broken file at the authored test's path breaks the
// build or the collection, so invalid source there says "reached" whether or
// not the filter ever runs the authored test. The authored test was then
// filtered out, passed on every survivor, and the writer was blamed for
// proving nothing. Both real runners, both ways: a test the filter leaves out
// is unreached, and one it selects that kills nothing is still a test that
// ran.
func TestAnAuthoredTestTheCommandFiltersOutIsUnreached(t *testing.T) {
	goBase := map[string]string{
		"go.mod":      "module m\n\ngo 1.21\n",
		"m.go":        "package m\n\nfunc F(x int) int { return x + 1 }\n",
		"dev_test.go": "package m\n\nimport \"testing\"\n\nfunc TestUnitDev(t *testing.T) { _ = F(1) }\n",
	}
	pyBase := map[string]string{
		"pytest.ini":  "[pytest]\nmarkers =\n  unit: u\n",
		"m.py":        "def f(x):\n    return x + 1\n",
		"test_dev.py": "import pytest\nfrom m import f\n\n@pytest.mark.unit\ndef test_dev():\n    f(1)\n",
	}
	goTest := func(name, body string) string {
		return "package m\n\nimport \"testing\"\n\nfunc " + name + "(t *testing.T) { " + body + " }\n"
	}
	const goKills, goMisses = `if F(1) != 2 { t.Fatal("F") }`, `_ = F(1)`
	pyTest := func(mark, body string) string {
		return "import pytest\nfrom m import f\n\n" + mark + "def test_authored():\n    " + body + "\n"
	}
	for _, tc := range []struct {
		name, tool, code, dev, test, cmd string
		base                             map[string]string
		reached                          bool
		killed                           int
	}{
		{"go: filtered out", "go", "m.go", "dev_test.go", goTest("TestAuthored", goKills), "go test -count=1 -run Unit ./...", goBase, false, 0},
		{"go: selected, kills", "go", "m.go", "dev_test.go", goTest("TestUnitAuthored", goKills), "go test -count=1 -run Unit ./...", goBase, true, 1},
		{"go: selected, kills nothing", "go", "m.go", "dev_test.go", goTest("TestUnitAuthored", goMisses), "go test -count=1 -run Unit ./...", goBase, true, 0},
		{"pytest: filtered out", "pytest", "m.py", "test_dev.py", pyTest("", "assert f(1) == 2"), "python3 -m pytest -q -p no:cacheprovider -m unit", pyBase, false, 0},
		{"pytest: selected, kills", "pytest", "m.py", "test_dev.py", pyTest("@pytest.mark.unit\n", "assert f(1) == 2"), "python3 -m pytest -q -p no:cacheprovider -m unit", pyBase, true, 1},
		{"pytest: selected, kills nothing", "pytest", "m.py", "test_dev.py", pyTest("@pytest.mark.unit\n", "f(1)"), "python3 -m pytest -q -p no:cacheprovider -m unit", pyBase, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(tc.tool); err != nil {
				t.Skipf("SKIP: %s is not on PATH: %v", tc.tool, err)
			}
			s := advpool.JailScorer{Jail: adequacy.NewWorkspaceRunner(t.TempDir(), 2*time.Minute), BaseFiles: tc.base, DevTestPath: tc.dev}
			mutant := adequacy.Mutant{ID: "m1", Search: "x + 1", Replace: "x + 100"}
			rep, err := s.ScoreAuthoredReport(context.Background(), tc.code, tc.base[tc.code], tc.test, []adequacy.Mutant{mutant}, tc.cmd)
			if err != nil {
				t.Fatal(err)
			}
			if !rep.CompliantPass || rep.Total != 1 {
				t.Fatalf("the fixture did not grade: %+v", rep)
			}
			if rep.AuthoredTestUnreached == tc.reached || rep.CanaryKilled != tc.reached || len(rep.Killed) != tc.killed {
				t.Fatalf("unreached=%v canaryKilled=%v killed=%v, want reached=%v killed=%d", rep.AuthoredTestUnreached, rep.CanaryKilled, rep.Killed, tc.reached, tc.killed)
			}
		})
	}
}
