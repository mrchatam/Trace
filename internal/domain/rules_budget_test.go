package domain

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mrchatam/Trace/internal/store"
)

// Budget packet (#28-31): core/user/needs_review always kept, specific
// observed agent rule outranks vague deep one, dropped[] explains.
func TestRulesBudgetTrimsLowRelevanceKeepsCore(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	decide := func(in DecideInput) DecisionView {
		t.Helper()
		v, err := svc.Decide(ctx, in)
		if err != nil {
			t.Fatalf("decide %q: %v", in.Title, err)
		}
		return v
	}
	layer := func(n int) *int { return &n }
	core := decide(DecideInput{Title: "Core skeleton", Rule: "skeleton first", Why: "shape", Actor: "user:ali", AppliesTo: []string{"**"}})
	userRule := decide(DecideInput{Title: "Unified auth", Rule: "one flow", Why: "identity", Actor: "user:ali", Layer: layer(2), Authority: "user", AppliesTo: []string{"auth/**"}})
	specific := decide(DecideInput{Title: "Session cookie flags", Rule: "httpOnly + SameSite=Lax on the session cookie", Why: "xss", Actor: "agent:a", Layer: layer(3), Authority: "agent", AppliesTo: []string{"auth/session.go"}})
	vague := decide(DecideInput{Title: "Misc style notes", Rule: strings.Repeat("prefer tidy code and small functions everywhere. ", 8), Why: "tidiness", Actor: "agent:a", Layer: layer(5), Authority: "agent", AppliesTo: []string{"**"}})
	review := decide(DecideInput{Title: "Token rotation", Rule: "rotate refresh tokens", Why: "theft window", Actor: "agent:a", Layer: layer(4), Authority: "agent", AppliesTo: []string{"auth/**"}})
	// Flag needs_review directly (ancestor-change path is covered elsewhere).
	d, err := svc.store.GetDecision(review.ID)
	if err != nil {
		t.Fatal(err)
	}
	d.NeedsReview = true
	if _, err := svc.store.UpsertDecision(d); err != nil {
		t.Fatal(err)
	}
	// Observed affects: session.go actually touched under `specific`.
	if err := svc.store.UpsertDecisionObservedFile(store.DecisionObservedFile{
		DecisionID: specific.ID, Path: "auth/session.go", TouchCount: 3,
	}); err != nil {
		t.Fatal(err)
	}

	full, err := svc.RulesFor(ctx, "auth/session.go", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(full.Rules) != 5 || full.Sufficiency != "" || len(full.Dropped) != 0 {
		t.Fatalf("unbudgeted packet changed: rules=%d sufficiency=%q dropped=%v", len(full.Rules), full.Sufficiency, full.Dropped)
	}

	// Generous budget: full, nothing dropped, scores attached.
	res, err := svc.RulesForBudget(ctx, "auth/session.go", "", 100000)
	if err != nil {
		t.Fatal(err)
	}
	if res.Sufficiency != SufficiencyFull || len(res.Rules) != 5 || len(res.Dropped) != 0 {
		t.Fatalf("generous budget: sufficiency=%q rules=%d dropped=%v", res.Sufficiency, len(res.Rules), res.Dropped)
	}
	if res.EstimatedTokens != approxTokens(res.EstimatedChars) || res.TotalRules != 5 {
		t.Fatalf("estimates: %+v", res)
	}
	scores := map[string]float64{}
	for _, r := range res.Rules {
		if r.ScoreBreakdown == nil || r.RelevanceScore != r.ScoreBreakdown.Total {
			t.Fatalf("rule %s missing score breakdown: %+v", r.ShortID, r)
		}
		scores[r.ID] = r.RelevanceScore
	}
	if scores[specific.ID] <= scores[vague.ID] {
		t.Fatalf("specific observed rule must outscore vague deep rule: specific=%.2f vague=%.2f", scores[specific.ID], scores[vague.ID])
	}

	// Tight budget: only the always-keep core fits; both agent rules
	// dropped with scores/reasons, sufficiency flags core over budget
	// when even core exceeds it.
	res, err = svc.RulesForBudget(ctx, "auth/session.go", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	kept := map[string]bool{}
	for _, r := range res.Rules {
		kept[r.ID] = true
	}
	for _, want := range []DecisionView{core, userRule, review} {
		if !kept[want.ID] {
			t.Fatalf("always-keep rule %s (%s) dropped under tiny budget: kept=%v dropped=%+v", want.ShortID, want.Title, kept, res.Dropped)
		}
	}
	if kept[specific.ID] || kept[vague.ID] {
		t.Fatalf("optional rules kept over tiny budget: %+v", res.Rules)
	}
	if res.Sufficiency != SufficiencyOverBudgetCore {
		t.Fatalf("sufficiency=%q want over_budget_core (%s)", res.Sufficiency, res.SufficiencyDetail)
	}
	if len(res.Dropped) != 2 {
		t.Fatalf("dropped=%+v want specific+vague", res.Dropped)
	}
	for _, dr := range res.Dropped {
		if dr.Score <= 0 || dr.ScoreBreakdown.Total != dr.Score || dr.EstimatedChars <= 0 ||
			!strings.Contains(dr.Reason, "budget") {
			t.Fatalf("dropped explanation incomplete: %+v", dr)
		}
	}

	// Medium budget: core + specific fit, vague (long, low score) drops.
	// Budget = total - vague cost + slack, derived from the full packet.
	var vagueCost int
	for _, r := range res.Rules {
		_ = r
	}
	for _, dr := range res.Dropped {
		if dr.ID == vague.ID {
			vagueCost = dr.EstimatedChars
		}
	}
	medium := res.TotalEstimatedChars - vagueCost + 5
	res, err = svc.RulesForBudget(ctx, "auth/session.go", "", medium)
	if err != nil {
		t.Fatal(err)
	}
	kept = map[string]bool{}
	for _, r := range res.Rules {
		kept[r.ID] = true
	}
	if !kept[specific.ID] || kept[vague.ID] || len(res.Dropped) != 1 || res.Dropped[0].ID != vague.ID {
		t.Fatalf("medium budget kept=%v dropped=%+v", kept, res.Dropped)
	}
	if res.Sufficiency != SufficiencySufficient && res.Sufficiency != SufficiencyPartial {
		t.Fatalf("medium sufficiency=%q", res.Sufficiency)
	}
	if res.EstimatedChars > medium {
		t.Fatalf("kept packet %d chars over budget %d", res.EstimatedChars, medium)
	}
	// Ancestors-first order preserved after trimming.
	for i := 1; i < len(res.Rules); i++ {
		if res.Rules[i].Layer < res.Rules[i-1].Layer {
			t.Fatalf("kept rules out of layer order: %+v", res.Rules)
		}
	}

	if _, err := svc.RulesForBudget(ctx, "auth/session.go", "", -1); err == nil {
		t.Fatal("negative budget must error")
	}
}

// Scoring components: scope specificity, observed, recency, authority.
func TestRulesBudgetScoringComponents(t *testing.T) {
	if got := scopeSpecificityScore([]string{"auth/session.go"}, "auth/session.go"); got != 30 {
		t.Fatalf("exact scope=%v want 20", got)
	}
	deep := scopeSpecificityScore([]string{"auth/admin/**"}, "auth/admin/users.go")
	shallow := scopeSpecificityScore([]string{"auth/**"}, "auth/admin/users.go")
	global := scopeSpecificityScore([]string{"**"}, "auth/admin/users.go")
	if !(deep > shallow && shallow > global) {
		t.Fatalf("scope ordering deep=%v shallow=%v global=%v", deep, shallow, global)
	}
	if got := scopeSpecificityScore([]string{"billing/**"}, "auth/session.go"); got != 4 {
		t.Fatalf("inherited scope=%v want 4", got)
	}
	exact := observedScore([]store.DecisionObservedFile{{Path: "auth/session.go", TouchCount: 1}}, "auth/session.go")
	other := observedScore([]store.DecisionObservedFile{{Path: "auth/other.go", TouchCount: 1}}, "auth/session.go")
	if exact != 15 || other <= 0 || other >= exact {
		t.Fatalf("observed exact=%v other=%v", exact, other)
	}
	if observedScore(nil, "auth/session.go") != 0 {
		t.Fatal("no observed files must score 0")
	}
	newest := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	recent := recencyScore(newest.Format(time.RFC3339Nano), newest)
	old := recencyScore(newest.AddDate(0, 0, -270).Format(time.RFC3339Nano), newest)
	if recent != 10 || old >= recent || old < 2 || old > 3 {
		t.Fatalf("recency recent=%v old=%v", recent, old)
	}
	user := scoreRule(DecisionView{Layer: 2, ChangeAuthority: store.AuthorityUser, AppliesTo: []string{"auth/**"}}, "auth/session.go", nil, newest)
	agent := scoreRule(DecisionView{Layer: 2, ChangeAuthority: store.AuthorityAgent, AppliesTo: []string{"auth/**"}}, "auth/session.go", nil, newest)
	if user.Total-agent.Total != 15 {
		t.Fatalf("user authority premium=%v want 15", user.Total-agent.Total)
	}
	if !alwaysKeep(DecisionView{Layer: 0, ChangeAuthority: store.AuthorityAgent}) ||
		!alwaysKeep(DecisionView{Layer: 3, ChangeAuthority: store.AuthorityUser}) ||
		!alwaysKeep(DecisionView{Layer: 3, ChangeAuthority: store.AuthorityAgent, NeedsReview: true}) ||
		alwaysKeep(DecisionView{Layer: 3, ChangeAuthority: store.AuthorityAgent}) {
		t.Fatal("alwaysKeep core set wrong")
	}
}
