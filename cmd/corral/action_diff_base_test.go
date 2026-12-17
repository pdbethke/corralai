// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What an empty diff-base does depends on the event, and the input's own
// description said it always meant the PR's base (CR-20261214-09): somebody
// who read it and ran the Action on a push paid for a whole-repository audit.
// The two halves are held together here: what the step does with no base ref
// in the environment, and what the description and the reference tell the
// person who has to pay for it.
func TestActionSaysWhatAnEmptyDiffBaseAudits(t *testing.T) {
	a := loadActionYAML(t)
	tmp := t.TempDir()
	out, runErr, _ := runRunCorralStep(t, findStepContaining(t, a, "certify --repo"), tmp, "true", "GITHUB_BASE_REF=", "DIFF_BASE=")
	if runErr != nil {
		t.Fatalf("step failed: %v\n%s", runErr, out)
	}
	argv, err := os.ReadFile(filepath.Join(tmp, "argv.log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(argv), "--diff-base") {
		t.Fatalf("with no PR base the step passed --diff-base, so the description's whole-repository half is wrong: %q", argv)
	}

	desc := a.Inputs["diff-base"].Description
	for _, want := range []string{"pull request", "push", "schedule", "workflow_dispatch", "whole repository", "top"} {
		if !strings.Contains(desc, want) {
			t.Errorf("diff-base's description does not mention %q: %s", want, desc)
		}
	}
}

// The reference said, in one section, that the Action audits only what changed
// by default and that a whole-repository audit is something it does not do by
// default. Both hold on a pull request and neither holds anywhere else.
func TestDocsScopeSectionNamesTheEventsWithNoBase(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "corral", "github-action.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(b), "\n## Why scoped by default")
	if !ok {
		t.Fatal("the section is gone; move this check to where the default scope is now described")
	}
	section, _, _ := strings.Cut(rest, "\n## ")
	section = strings.Join(strings.Fields(section), " ") // the prose wraps
	for _, want := range []string{"pull request", "push", "schedule", "workflow_dispatch"} {
		if !strings.Contains(section, want) {
			t.Errorf("the section on the default scope does not mention %q", want)
		}
	}
	if strings.Contains(section, "not something this action does by default") {
		t.Error("the section still says a whole-repository audit is never the default; on an event with no base branch it is")
	}
}
