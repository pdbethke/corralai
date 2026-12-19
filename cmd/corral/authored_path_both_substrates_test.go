// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"path/filepath"
	"testing"
)

// TestTheWorkspaceAuthoredTestTakesNoFileTheCheckoutAlreadyHolds: the
// authored test is a new file, and its name steps past any file already
// there (authoredTestPath's `taken`). On the jail that rule reads the seed.
// On the workspace substrate the seed handed to the scorer is deliberately
// empty, because the checkout is on disk, so the rule saw no file and chose
// the developer's own tests/test_calc_corral.py: that run executed the
// authored test in its place and none of the developer's tests in that file
// (CR-20261214-13). Both substrates must name one path, and never one the
// checkout holds.
func TestTheWorkspaceAuthoredTestTakesNoFileTheCheckoutAlreadyHolds(t *testing.T) {
	repoDir, seed := hiddenLinesRepo(t)
	const own = "tests/test_calc_corral.py"
	seed.files[own] = "def test_the_developers_own():\n    assert True\n"
	mustWrite(t, filepath.Join(repoDir, own), seed.files[own])

	paths := map[string]string{}
	for _, substrate := range []string{"jail", "workspace"} {
		w := wirePython(t, &wrapRecordingIsolator{}, substrate, repoDir, &seed)
		paths[substrate] = w.scorer.AuthoredTestPath("calc.py")
	}
	if paths["workspace"] == own {
		t.Errorf("the workspace writes the authored test over %s, a file the checkout already holds", own)
	}
	if paths["workspace"] != paths["jail"] {
		t.Errorf("the authored test lands at %q on the workspace and %q in the jail; one checkout, one path", paths["workspace"], paths["jail"])
	}
}
