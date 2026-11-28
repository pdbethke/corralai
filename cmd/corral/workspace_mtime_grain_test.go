// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pdbethke/corralai/internal/adequacy"
	"github.com/pdbethke/corralai/internal/lang"
)

// The workspace the grading pool is built with carries the language's mtime
// grain: a Swift tree never gets a file's new bytes in the second its last
// ones were written (Swift 6.3.2's build then kept the old object), and a
// language that declares no grain is not slowed by the wait.
func TestTheWorkspaceRunnerOptsCarryTheLanguagesMtimeGrain(t *testing.T) {
	if g := lang.SourceMtimeGrain(mustPlugin(t, "swift")); g != time.Second {
		t.Fatalf("swift's grain = %s, want 1s", g)
	}
	for _, name := range []string{"go", "python", "ruby", "javascript", "typescript", "php", "rust"} {
		if g := lang.SourceMtimeGrain(mustPlugin(t, name)); g != 0 {
			t.Errorf("%s declares a grain of %s, which nothing measured", name, g)
		}
	}
	run := func(name string) (during, after string) {
		root := t.TempDir()
		f := filepath.Join(root, "a.txt")
		if err := os.WriteFile(f, []byte("original\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		w := adequacy.NewWorkspaceRunner(root, time.Minute, workspaceRunnerOpts(mustPlugin(t, name), 1, root, "a.txt")...)
		_, out, err := w.RunTestVerbose(context.Background(), map[string]string{"a.txt": "mutant\n"}, []string{"stat", "-c", "%Y", "a.txt"})
		if err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(f)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out), strconv.FormatInt(fi.ModTime().Unix(), 10)
	}
	during, after := run("swift")
	if after == during {
		t.Errorf("swift: the original was restored in second %s, the second the mutant was", during)
	}
	start := time.Now()
	run("go")
	if took := time.Since(start); took > 900*time.Millisecond {
		t.Errorf("go: a write and restore took %s: a language with no grain waited", took)
	}
}
