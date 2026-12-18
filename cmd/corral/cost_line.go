// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/pdbethke/corralai/internal/advpool"
	"github.com/pdbethke/corralai/internal/agentbackend"
	"github.com/pdbethke/corralai/internal/auditpush"
	"github.com/pdbethke/corralai/internal/reposcan"
)

// rosterRoleOrder is the order a roster is presented in everywhere this
// package prints or sums it: the role that plants the fault first, then the
// one that has to catch it, then the one that grades the catch, then the two
// measurement-only seats that never gate a verdict. costLine's callers build
// their []advpool.ModelCall slices in this order so the printed breakdown is
// stable run to run rather than following Go's randomized map iteration.
var rosterRoleOrder = []string{
	advpool.RoleMutantGenerator,
	advpool.RoleTestWriter,
	advpool.RoleTestCritic,
	advpool.RoleMutantGeneratorShadow,
	advpool.RoleTestWriterShadow,
}

// auditRoleMeters builds one agentbackend.UsageMeter PER ROLE that assign
// actually names — never one for a role left empty or resolved to "off",
// because a role that never runs must never have a meter that could later be
// read as "a call was made". The meter's Model is filled from assign so a
// ledger row built from its Snapshot never has to look the model up a second
// way.
func auditRoleMeters(assign advpool.RoleAssignment) map[string]*agentbackend.UsageMeter {
	meters := make(map[string]*agentbackend.UsageMeter, len(assign))
	for role, model := range assign {
		model = strings.TrimSpace(model)
		if model == "" || model == "off" {
			continue
		}
		meters[role] = &agentbackend.UsageMeter{Model: model}
	}
	return meters
}

// modelCallsFromMeters reads every role's meter and returns the roles that
// actually made at least one call, in roster order. A role with a meter that
// never recorded a call (never dispatched, or resolved but unused) is
// omitted — the ZERO-CALLS-MEANS-NO-ROW rule that keeps a warehouse query
// from reading an absent seat as "ran and cost nothing".
func modelCallsFromMeters(meters map[string]*agentbackend.UsageMeter) []advpool.ModelCall {
	var out []advpool.ModelCall
	for _, role := range rosterRoleOrder {
		m, ok := meters[role]
		if !ok {
			continue
		}
		snap := m.Snapshot()
		if snap.Calls == 0 {
			continue
		}
		out = append(out, advpool.ModelCall{
			Role: role, Model: snap.Model,
			Calls: int(snap.Calls),
			// Retries stays nil — see advpool.ModelCall's doc and
			// agentbackend.UsageMeter's: nothing in this codebase has a
			// retry loop to observe yet, so there is no measured count to
			// put here. nil, never a stored 0, which would read as
			// "measured: zero retries".
			InputTokens: snap.InputTokens, OutputTokens: snap.OutputTokens,
			// nil unless at least one of this seat's calls actually
			// reported a cached-prompt count — see
			// agentbackend.ModelUsage.CachedInputTokens.
			CachedInputTokens:     snap.CachedInputTokens,
			CacheWriteInputTokens: snap.CacheWriteInputTokens,
			// How many of Calls the tokens above do NOT cover — an agent
			// seat on the `text` wire. Dropped here, every surface below
			// would print this seat's calls as measured zeros.
			UnmeteredCalls: int(snap.UnmeteredCalls),
			Wall:           snap.Wall,
		})
	}
	return out
}

// costLine formats what a set of model calls cost: the scan's total first,
// then a per-role breakdown in the order calls is given (every caller in
// this codebase passes rosterRoleOrder order). Shared by the end-of-scan
// stdout line and `corral scans show --timing` so the two can never
// disagree about the format.
//
// TOKENS, NOT DOLLARS — see agentbackend.Usage's doc for why. Returns "" when
// calls carries no calls at all (every role's Calls is 0, or the slice is
// empty), and the caller must print no line rather than a cost line for zero
// calls.
//
// A scan that reused every verdict from the cache reaches that empty case,
// but NOT because a cached verdict carries no ModelCalls — it carries the
// full slice the run that earned it recorded, restored verbatim from
// verdict_json. It reaches it because scanModelCallTotals drops a cache hit
// before summing. This function is a formatter and enforces nothing about
// reuse; the exclusion lives at the one place both the line and
// scan_model_calls are built from (see buildScanModelCallRows).
//
// NOT METERED. A call whose wire reports no usage (an agent seat on the
// `text` wire) is counted and never priced: a role whose every call was
// unmetered prints `<role> not metered (N calls)`, a mixed role prints its
// tokens and `, N not metered`, and the total says `+ N calls not metered`
// rather than folding those calls into a token count they are not in (spec
// 2026-10-13 agent seats, section 4).
func costLine(calls []advpool.ModelCall) string {
	var totalIn, totalOut int64
	var meteredCalls, unmeteredCalls int
	var cached []*int64
	parts := make([]string, 0, len(calls))
	for _, c := range calls {
		if c.Calls == 0 {
			continue
		}
		unmeteredCalls += c.UnmeteredCalls
		// A role whose every call was unmetered has no token count at all —
		// its fields hold 0 because nothing filled them, and printing
		// "0/0" would be a could-not-measure rendered as a measured zero.
		if auditpush.TokensUnmetered(c.Calls, c.UnmeteredCalls) {
			parts = append(parts, fmt.Sprintf("%s not metered (%d call%s)", c.Role, c.Calls, pluralS(c.Calls)))
			continue
		}
		totalIn += c.InputTokens
		totalOut += c.OutputTokens
		meteredCalls += c.Calls - c.UnmeteredCalls
		cached = append(cached, c.CachedInputTokens)
		note := ""
		if c.UnmeteredCalls > 0 {
			note = fmt.Sprintf(", %d not metered", c.UnmeteredCalls)
		}
		parts = append(parts, fmt.Sprintf("%s %s/%s (%d call%s%s)",
			c.Role, abbreviateTokens(c.InputTokens), abbreviateTokens(c.OutputTokens), c.Calls, pluralS(c.Calls), note))
	}
	if meteredCalls+unmeteredCalls == 0 {
		return ""
	}
	// Unmetered calls are ADDED to the total, never folded into it: the
	// token sums cover the metered calls only, and "across N calls" must
	// count the calls those tokens were actually measured over. With no
	// metered call at all there is no token total to print — "0 tokens in"
	// would be the false zero this line exists to refuse.
	unmeteredNote := ""
	if unmeteredCalls > 0 {
		unmeteredNote = fmt.Sprintf("%d call%s not metered", unmeteredCalls, pluralS(unmeteredCalls))
	}
	if meteredCalls == 0 {
		return fmt.Sprintf("  cost: %s — %s", unmeteredNote, strings.Join(parts, ", "))
	}
	if unmeteredNote != "" {
		unmeteredNote = " + " + unmeteredNote
	}
	// The cached share of those input tokens, when any provider reported one.
	// It is the number the per-survivor writer's whole cost story turns on —
	// a file's N calls share one prefix, and `900k in` alone cannot tell a
	// fan-out that reused it from one that paid for it N times. Absent, never
	// "(0 cached)", when nothing measured it: most providers say nothing
	// about caching, and a zero would read as a measured total miss.
	cachedNote := ""
	if sum := sumCacheCounts(cached); sum != nil {
		cachedNote = fmt.Sprintf(" (%s cached)", abbreviateTokens(*sum))
	}
	return fmt.Sprintf("  cost: %s tokens in / %s out across %d call%s%s%s — %s",
		abbreviateTokens(totalIn), abbreviateTokens(totalOut), meteredCalls, pluralS(meteredCalls),
		cachedNote, unmeteredNote, strings.Join(parts, ", "))
}

// sumCacheCounts totals a nullable per-role counter the NULL-not-zero way: a
// role nothing measured contributes nothing, and a set where NOTHING was
// measured totals nil rather than 0.
//
// The distinction is the whole point of the column. 0 is a measurement ("this
// scan read nothing from cache"); nil is "no provider here told us", and the
// two must not print the same.
func sumCacheCounts(vs []*int64) *int64 {
	var total int64
	seen := false
	for _, v := range vs {
		if v == nil {
			continue
		}
		total += *v
		seen = true
	}
	if !seen {
		return nil
	}
	return &total
}

// abbreviateTokens renders a token count the way the cost line does: plain
// below 1000, "Nk" from 1,000 (a whole thousand prints with no decimal;
// anything else gets one), and "N.NM" from 100,000 — the point at which a
// k-value would need six digits to stay exact, which reads worse than the
// one digit of precision an M value loses.
func abbreviateTokens(n int64) string {
	switch {
	case n >= 100_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		if n%1000 == 0 {
			return fmt.Sprintf("%dk", n/1000)
		}
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	default:
		return strconv.FormatInt(n, 10)
	}
}

// pluralS is the one place "call(s)" decides which spelling to use.
func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// addCacheCount folds one row's nullable cache counter into a running total,
// keeping nil until something is actually measured. It is sumCacheCounts in
// accumulator form, for a loop that has one value at a time.
func addCacheCount(total, add *int64) *int64 {
	if add == nil {
		return total
	}
	if total == nil {
		zero := int64(0)
		total = &zero
	}
	v := *total + *add
	return &v
}

// budgetLine is the cost cap's disclosure, printed under the cost line when
// a --max-tokens was given: "cap: N tokens — reached after K calls at M
// tokens; seats past that point were refused" when it bit, or the cap and
// the spend beside it when it did not. "" with no cap, so a run that named
// none says nothing about money it never bounded.
//
// underived is how many candidates the cap stopped before their goal was
// derived (reposcan.ReasonDeriveBudgetExhausted) — named here, because a file
// the cap kept from ever becoming a job has no ungradable verdict of its own
// to say so; 0 for certify --local, which derives nothing.
func budgetLine(b *agentbackend.TokenBudget, underived int) string {
	if b == nil {
		return ""
	}
	hit, cap, spent, at := b.Exhausted()
	if b.Blind() {
		// Not "REACHED": the spend below is less than what was spent, by
		// every call whose reply left its usage out.
		line := fmt.Sprintf("  cap: --max-tokens %s COULD NOT BOUND THIS RUN — a model call reported no token usage, so the cap could not see its cost; %d call(s) made, %s tokens reported by the others; every call after that one was refused. Run without --max-tokens, or name a model whose endpoint reports usage", abbreviateTokens(cap), at, abbreviateTokens(spent))
		if underived > 0 {
			line += fmt.Sprintf("; %d file(s) never had a goal derived and were not audited (%s)", underived, reposcan.ReasonDeriveBudgetExhausted)
		}
		return line
	}
	if hit {
		line := fmt.Sprintf("  cap: --max-tokens %s REACHED — %d call(s) made, %s tokens spent; every call after that was refused; a file whose generator never ran is ungradable for that reason, a writer or critic seat past it was skipped", abbreviateTokens(cap), at, abbreviateTokens(spent))
		if underived > 0 {
			line += fmt.Sprintf("; %d file(s) never had a goal derived and were not audited (%s)", underived, reposcan.ReasonDeriveBudgetExhausted)
		}
		return line
	}
	return fmt.Sprintf("  cap: --max-tokens %s, %s spent", abbreviateTokens(cap), abbreviateTokens(b.Spent()))
}

// countReason is how many exclusions carry reason.
func countReason(excl []reposcan.Exclusion, reason string) int {
	n := 0
	for _, e := range excl {
		if e.Reason == reason {
			n++
		}
	}
	return n
}
