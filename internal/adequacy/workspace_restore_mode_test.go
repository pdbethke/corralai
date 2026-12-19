// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package adequacy

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestAWorkspaceRestorePutsBackAFilesModeWithItsBytes: the restore wrote the
// original bytes back with WriteFile(…, 0o600), which keeps the mode of a
// file that is still there and gives 0600 to one it has to create. A suite
// that deletes or replaces a file it was handed (a build that regenerates a
// script, an atomic rename) therefore left a 0755 file restored as 0600: the
// right bytes, no longer executable, in a checkout the next run reads
// (CR-20261214-30). The mode is part of what is put back.
func TestAWorkspaceRestorePutsBackAFilesModeWithItsBytes(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "run.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho original\n"), 0o755); err != nil { // #nosec G306 -- the test is about an executable file
		t.Fatal(err)
	}
	w := NewWorkspaceRunner(dir, 30*time.Second)
	for _, cmd := range [][]string{
		{"rm", "run.sh"},
		{"sh", "-c", "rm run.sh && echo replaced > run.sh"},
		{"chmod", "0600", "run.sh"},
	} {
		if _, _, err := w.RunTestVerbose(context.Background(), map[string]string{"run.sh": "#!/bin/sh\necho mutant\n"}, cmd); err != nil {
			t.Fatalf("%v: %v", cmd, err)
		}
		got, err := os.ReadFile(p)
		if err != nil || string(got) != "#!/bin/sh\necho original\n" {
			t.Fatalf("%v: the file holds %q (err %v) after the restore", cmd, got, err)
		}
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o755 {
			t.Errorf("%v: the file was restored with mode %o, want its own 0755", cmd, fi.Mode().Perm())
		}
	}
}

// TestAFileTheWorkspaceCouldNotOverlayIsNotARestoreFailure: a file the
// operator cannot write (0444) refuses the overlay, and the restore then
// tried to write the original back, was refused too, and reported a
// RestoreError: "the tree could not be put back", of a tree nothing had
// changed (CR-20261214-30). A RestoreError stops more than the one run, so
// it is kept for a tree that really differs. A file that already holds its
// original bytes and mode is restored.
func TestAFileTheWorkspaceCouldNotOverlayIsNotARestoreFailure(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "ro.txt")
	if err := os.WriteFile(p, []byte("original\n"), 0o444); err != nil { // #nosec G306 -- the test is about a read-only file
		t.Fatal(err)
	}
	w := NewWorkspaceRunner(dir, 30*time.Second)
	_, _, err := w.RunTestVerbose(context.Background(), map[string]string{"ro.txt": "mutant\n"}, []string{"true"})
	if isRestoreError(err) {
		t.Errorf("the run reports a restore failure of a tree it never changed: %v", err)
	}
	if os.Geteuid() != 0 && err == nil {
		t.Error("the overlay of a file that cannot be written reported no error")
	}
	got, rerr := os.ReadFile(p)
	if rerr != nil || string(got) != "original\n" {
		t.Errorf("the file holds %q (err %v)", got, rerr)
	}
	if fi, serr := os.Stat(p); serr != nil || fi.Mode().Perm() != 0o444 {
		t.Errorf("the file's mode is %v (err %v), want 0444", fi.Mode().Perm(), serr)
	}
}
