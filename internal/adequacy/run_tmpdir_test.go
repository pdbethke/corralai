// SPDX-License-Identifier: Elastic-2.0

package adequacy

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/pdbethke/corralai/internal/lang"
)

// A workspace run that is killed (stopped at its failure line, or timed out)
// leaves nothing in the temporary directory: the record hook's directory,
// whose EXIT trap a SIGKILL never lets run, is made inside the run's own
// directory, and the runner removes that. A run that ends on its own leaves
// nothing either. TMPDIR is an empty directory of the test's, so whatever
// any of them left is found there.
func TestAKilledWorkspaceRunLeavesNoTemporaryDirectory(t *testing.T) {
	needStdbuf(t)
	hook := lang.FileRecordHook(func() []string { return nil }, "test", "a record")
	for _, tc := range []struct {
		name    string
		ctx     context.Context
		timeout time.Duration
		script  string
		wantErr bool
	}{
		{"stopped at its failure line", withStopAt(context.Background(), isFail), time.Minute, `echo "FAIL t1"; sleep 30`, false},
		{"timed out", context.Background(), time.Second, `sleep 30`, true},
		{"ended on its own", context.Background(), time.Minute, `echo "ok t1"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			w := NewWorkspaceRunner(wsTree(t, map[string]string{"a.txt": "x\n"}), tc.timeout)
			_, err := w.RunTest(tc.ctx, nil, hook.Wrap([]string{"sh", "-c", tc.script}))
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want error %v", err, tc.wantErr)
			}
			left, rerr := os.ReadDir(tmp)
			if rerr != nil {
				t.Fatal(rerr)
			}
			for _, e := range left {
				t.Errorf("the run left %s in the temporary directory", e.Name())
			}
		})
	}
}

// The run's command sees its directory in lang.RunTmpDirVar, and an
// operator's own value of the variable is not the one it sees.
func TestAWorkspaceRunsTemporaryDirectoryIsItsOwn(t *testing.T) {
	t.Setenv(lang.RunTmpDirVar, "/operators/own")
	w := NewWorkspaceRunner(wsTree(t, map[string]string{"a.txt": "x\n"}), time.Minute)
	ok, out, err := w.RunTestVerbose(context.Background(), nil, []string{"sh", "-c", `echo "dir=$` + lang.RunTmpDirVar + `"; [ -d "$` + lang.RunTmpDirVar + `" ]`})
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v out=%q: the run's directory must exist while it runs", ok, err, out)
	}
	if want := "dir=/operators/own"; contains(out, want) || !contains(out, "dir=/") {
		t.Fatalf("the run saw %q: want a directory of its own, not the operator's value", out)
	}
}

// A run line-buffered under stdbuf sees the TMPDIR the operator gave it, or
// none when there was none: stdbuf alone is given the run's own directory.
func TestALineBufferedRunKeepsItsOwnTMPDIR(t *testing.T) {
	needStdbuf(t)
	own := t.TempDir()
	for _, tc := range []struct {
		name string
		set  bool
		want string
	}{
		{"set", true, "tmpdir=" + own + "."},
		{"unset", false, "tmpdir=unset."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.set {
				t.Setenv("TMPDIR", own)
			} else {
				t.Setenv("TMPDIR", "")
				_ = os.Unsetenv("TMPDIR")
			}
			w := NewWorkspaceRunner(wsTree(t, map[string]string{"a.txt": "x\n"}), time.Minute)
			_, out, err := w.RunTestVerbose(withStopAt(context.Background(), isFail), nil,
				[]string{"sh", "-c", `echo "tmpdir=${TMPDIR-unset}."`})
			if err != nil {
				t.Fatal(err)
			}
			if !contains(out, tc.want) {
				t.Fatalf("the run printed %q: want %q", out, tc.want)
			}
		})
	}
}
