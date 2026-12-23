// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The console release public key has ONE source, the committed
// deploy/console-release.pub. A secret holding a second copy can be rotated
// alone, and then a release and a deploy verify the console against
// different keys. Derived from the tree: every workflow is checked.
func TestConsoleReleaseKeyHasOneSource(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", ".github", "workflows", "*.yml"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no workflows found: %v", err)
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "secrets.CORRALAI_CONSOLE_PUBKEY") {
			t.Errorf("%s reads the console key from a secret; read deploy/console-release.pub", filepath.Base(p))
		}
	}
}

// GitHub refuses pull_request_target on public repositories by default, and a
// workflow triggered by it ends as a startup failure that no pull request
// shows: the CLA check did nothing from 2026-12-05 to 2026-12-23. Derived from
// the tree, so a new workflow is held to it too.
func TestNoWorkflowTriggersOnPullRequestTarget(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", ".github", "workflows", "*.y*ml"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no workflows found: %v", err)
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			code, _, _ := strings.Cut(line, "#")
			if strings.Contains(code, "pull_request_target") {
				t.Errorf("%s:%d triggers on pull_request_target, which GitHub refuses here; use pull_request", filepath.Base(p), i+1)
			}
		}
	}
}
