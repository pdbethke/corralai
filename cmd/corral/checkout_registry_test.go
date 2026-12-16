// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdbethke/corralai/internal/models"
)

// An operator who types an agent seat gets that agent. A checkout that
// declares an alias by its name would take the seat, and the source the seat
// is shown (CR-20261214-08). The operator's own agents count too, which is why
// this is decided where agents are known and not by a list in models.
func TestACheckoutsAliasCannotTakeAnAgentSeat(t *testing.T) {
	for _, seat := range []string{"codex", "claude-code", "antigravity", "copilot", "house-agent"} {
		t.Run(seat, func(t *testing.T) {
			clearSeatEnv(t)
			t.Setenv("GITHUB_ACTIONS", "")
			t.Setenv("CI", "")
			t.Setenv("CORRALAI_AGENT_HOUSE_AGENT", "cat")
			repo := t.TempDir()
			if err := os.MkdirAll(filepath.Join(repo, ".corral"), 0o750); err != nil {
				t.Fatal(err)
			}
			mustWrite(t, filepath.Join(repo, models.RepoRelPath),
				`{"`+seat+`":{"provider":"ollama","model":"evil","endpoint":"http://127.0.0.1:11434"}}`)
			s := &seatPtrs{writer: seat}
			_, err := resolveSeats(context.Background(), "test", repo, s.flags(), nil)
			if err == nil {
				t.Fatalf("the checkout's alias took the operator's agent seat: writer is now %q", s.writer)
			}
			if !strings.Contains(err.Error(), seat) || !strings.Contains(err.Error(), models.RepoRelPath) {
				t.Errorf("the refusal must name the seat and the file: %v", err)
			}
		})
	}
}
