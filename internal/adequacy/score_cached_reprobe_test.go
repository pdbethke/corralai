// SPDX-License-Identifier: Elastic-2.0

package adequacy

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// cachedReprobeJail is a jail whose unmutated runs skip build work a mutant
// pays (a shared run cache: warm is how long its warming run took) and which
// made no rebuild probe. The mutant fails its first failFirst runs and then
// hangs; the unmutated code passes at once, as a full cache hit does.
type cachedReprobeJail struct {
	warm      time.Duration
	failFirst int

	mu            sync.Mutex
	mutantRuns    int
	compliantRuns int
}

func (j *cachedReprobeJail) RunTest(ctx context.Context, files map[string]string, cmd []string) (bool, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	switch files["a.py"] {
	case CanaryCode:
		return false, nil
	case warmCapMutantCode:
		j.mutantRuns++
		if j.mutantRuns <= j.failFirst {
			return false, nil
		}
		return false, fmt.Errorf("%w: still rebuilding", ErrTestTimeout)
	}
	j.compliantRuns++
	return true, nil
}

func (j *cachedReprobeJail) WarmDuration() time.Duration { return j.warm }

// CR-20261214-02. Under an explicit --test-timeout no floor reaches the cap,
// so it can be shorter than a mutant's rebuild. The unmutated code's re-probe
// is then a full cache hit and finishes in any budget, which says nothing
// about whether the box could have finished the mutant's rebuild: an
// equivalent mutant in a package that builds in 7.6 s was recorded as killed
// under a 2 s cap, where the same Score with no cache said nothing is
// inferred.
func TestAnExplicitCapBelowTheWarmFloorIsNotConfirmedByACachedReprobe(t *testing.T) {
	mut := []Mutant{{ID: "m", Search: "x = 0\n", Replace: warmCapMutantCode}}
	cmd := []string{"pytest", "-q"}

	j := &cachedReprobeJail{warm: 10 * time.Second}
	rep, err := Score(context.Background(), j, nil, "a.py", warmCapCode, mut, cmd, WithMutantTimeout(2*time.Second))
	if err == nil && hasID(rep.Killed, "m") {
		t.Fatalf("m is a kill (%q): its run timed out at 2s where the warming run took 10s, and only a cache hit finished in that budget", rep.PerMutant["m"].KillConfirmation)
	}
	if err == nil || !strings.Contains(err.Error(), "--test-timeout") || !strings.Contains(err.Error(), "30s") {
		t.Fatalf("err = %v; want the report failed naming --test-timeout and the 30s it must reach", err)
	}
	if j.compliantRuns > 1 {
		t.Errorf("the unmutated code ran %d times; the re-probe that proves nothing should not be run", j.compliantRuns)
	}

	// At or above the floor a derived cap would have had, the re-probe is
	// the evidence it always was.
	j = &cachedReprobeJail{warm: 10 * time.Second}
	rep, err = Score(context.Background(), j, nil, "a.py", warmCapCode, mut, cmd, WithMutantTimeout(30*time.Second))
	if err != nil || rep.PerMutant["m"].KillConfirmation != KillConfirmedReprobed {
		t.Fatalf("cap at the floor: err %v, m = %+v; want a kill confirmed by the re-probe", err, rep.PerMutant["m"])
	}

	// No warm duration: nothing says unmutated runs are cheaper.
	j = &cachedReprobeJail{}
	rep, err = Score(context.Background(), j, nil, "a.py", warmCapCode, mut, cmd, WithMutantTimeout(2*time.Second))
	if err != nil || rep.PerMutant["m"].KillConfirmation != KillConfirmedReprobed {
		t.Fatalf("no warm duration: err %v, m = %+v; want a kill confirmed by the re-probe", err, rep.PerMutant["m"])
	}
}

// The same cap, at the kill confirmation's repeat: a failure that then timed
// out did not repeat, and a cache hit cannot say the box would have let it.
func TestARepeatThatTimesOutUnderAShortExplicitCapIsNotConfirmedByACachedRun(t *testing.T) {
	j := &cachedReprobeJail{warm: 10 * time.Second, failFirst: 1}
	rep, err := Score(context.Background(), j, nil, "a.py", warmCapCode,
		[]Mutant{{ID: "m", Search: "x = 0\n", Replace: warmCapMutantCode}}, []string{"pytest", "-q"}, WithMutantTimeout(2*time.Second))
	if err != nil {
		t.Fatalf("Score: %v", err)
	}
	if hasID(rep.Killed, "m") {
		t.Fatalf("m confirmed as %q though its repeat timed out and only a cache hit finished", rep.PerMutant["m"].KillConfirmation)
	}
	if !hasID(rep.Unmeasured, "m") || !strings.Contains(rep.UnmeasuredReasons["m"], "--test-timeout") {
		t.Errorf("Unmeasured = %v, reason %q; want m unmeasured, naming --test-timeout", rep.Unmeasured, rep.UnmeasuredReasons["m"])
	}
}
