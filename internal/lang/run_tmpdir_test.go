// SPDX-License-Identifier: Elastic-2.0

package lang

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The mktemp a wrapper runs makes its file or directory in RunTmpDirVar's
// directory when the variable is set, and in TMPDIR, as mktemp always did,
// when it is not; TMPDIR is set for mktemp alone.
func TestAWrappersMktempUsesTheRunsDirectory(t *testing.T) {
	if _, err := exec.LookPath("mktemp"); err != nil {
		t.Skip("mktemp is not on PATH")
	}
	run := t.TempDir()
	host := t.TempDir()
	for _, tc := range []struct {
		name, frag, runVar, wantIn string
	}{
		{"directory, run's", shMktempDir, run, run},
		{"file, run's", shMktempFile, run, run},
		{"directory, no run's", shMktempDir, "", host},
		{"file, no run's", shMktempFile, "", host},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := exec.Command("sh", "-c", `p=$(`+tc.frag+`) && echo "$p" && echo "after=$TMPDIR"`)
			c.Env = append(os.Environ(), "TMPDIR="+host, RunTmpDirVar+"="+tc.runVar)
			out, err := c.Output()
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(out)), "\n")
			if len(lines) != 2 || filepath.Dir(lines[0]) != tc.wantIn {
				t.Fatalf("made %q: want it in %s", out, tc.wantIn)
			}
			if lines[1] != "after="+host {
				t.Fatalf("TMPDIR after mktemp is %q: the wrapper's own TMPDIR must be left as it was", lines[1])
			}
		})
	}
}
