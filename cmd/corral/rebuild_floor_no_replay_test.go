// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/pdbethke/corralai/internal/adequacy"
	"github.com/pdbethke/corralai/internal/lang"
)

// The rebuild run sets the floor under every per-mutant cap, and it was the
// one workspace command not given the no-replay rewrite: on a second audit
// with the same GOCACHE `go test` printed "(cached)" and the floor was 38 ms
// where the first audit measured 5.4 s (CR-20261214-12). The run must be
// handed the command the scorer's own rewrite gives, -count=1 included, and a
// -count the operator typed is kept as given.
func TestTheRebuildRunTakesTheScorersRewrite(t *testing.T) {
	for _, argv := range [][]string{
		{"go", "test", "./..."},
		{"go", "test", "-count=3", "./..."},
	} {
		pool, _, codeKey, _ := rebuildFixture(t, "package a\n")
		var got []string
		real := measureRebuild
		t.Cleanup(func() { measureRebuild = real })
		measureRebuild = func(_ *adequacy.WorkspacePool, _ context.Context, _ map[string]string, _, _, _ string, cmd []string) (time.Duration, error) {
			got = cmd
			return time.Second, nil
		}
		in := jailWiringInput{langName: "go", code: []byte("package a\n"), checkArgv: argv, inv: lang.Cmd(argv)}
		if err := jobRebuildFloor(context.Background(), in, pool, codeKey); err != nil {
			t.Fatalf("%v: jobRebuildFloor: %v", argv, err)
		}
		plug := gradingPlugin("go")
		want := argv
		if rw := gradingRewrite(plug, in.inv, argv, workspaceNoReplay(plug, in.inv, argv)); rw != nil {
			want = rw(argv)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the rebuild run was handed %v; the scorer's rewrite of the same command is %v", got, want)
		}
		joined := strings.Join(got, " ")
		if n := strings.Count(joined, "-count"); n != 1 {
			t.Errorf("the rebuild run's command %q names -count %d times, want once", joined, n)
		}
		if len(argv) == 3 && !strings.Contains(joined, "-count=1") {
			t.Errorf("the rebuild run's command %q has no -count=1, so go may replay a stored result and the floor times nothing", joined)
		}
	}
}
