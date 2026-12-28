package domain

import (
	"context"
	"strings"
	"testing"
)

// Benchmark point 4: agents may record non-governing compose edges
// (refines/depends_on) from their own decision to a user-authority
// decision — silencing the possible-conflict warning — while
// governing kinds and user-authority sources stay refused.
func TestRelateUpwardComposeAllowed(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	u, err := svc.Decide(ctx, DecideInput{Title: "User envelope rule", Rule: "wrap", Actor: "user", Authority: "user", Layer: intPtr(1), AppliesTo: []string{"api/**"}})
	if err != nil {
		t.Fatal(err)
	}
	a, err := svc.Decide(ctx, DecideInput{Title: "Agent list rule", Rule: "paginate", Actor: "agent:x", Authority: "agent", Layer: intPtr(1), AppliesTo: []string{"api/**"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Warnings) == 0 {
		t.Fatalf("expected possible-conflict warning before relate: %+v", a)
	}
	if err := svc.AddDecisionRelation(ctx, a.ShortID, "depends_on", u.ShortID, "agent:x", "composes with envelope"); err != nil {
		t.Fatalf("depends_on upward refused: %v", err)
	}
	res, err := svc.RulesFor(ctx, "api/list.go", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range res.Warnings {
		if strings.Contains(w, "possible conflict") {
			t.Fatalf("warning not silenced by upward depends_on: %v", res.Warnings)
		}
	}
	// Governing kinds upward stay refused for agents.
	for _, kind := range []string{"constrains", "conflicts_with", "supersedes"} {
		if err := svc.AddDecisionRelation(ctx, a.ShortID, kind, u.ShortID, "agent:x", ""); err == nil {
			t.Fatalf("agent %s to user decision should fail", kind)
		}
	}
	// User-authority source stays refused even for compose kinds.
	if err := svc.AddDecisionRelation(ctx, u.ShortID, "refines", a.ShortID, "agent:x", ""); err == nil {
		t.Fatal("agent relate from user decision should fail")
	}
	// Seed round-trip keeps the upward edge.
	doc, err := BuildSeedDocument(ctx, svc.store, ExportOpts{})
	if err != nil {
		t.Fatal(err)
	}
	svc2 := newGovernanceService(t)
	if _, err := svc2.ImportSeedDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	rels, err := svc2.store.ListDecisionRelations()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range rels {
		if r.Kind == "depends_on" && r.FromID == a.ID && r.ToID == u.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("upward depends_on lost in seed round-trip: %+v", rels)
	}
}

// Benchmark point 8: rescope moves applies_to only — rule, why,
// authority, layer, parent and needs_review preserved; audited.
func TestRescopeDecision(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	parent, err := svc.Decide(ctx, DecideInput{Title: "Parent", Rule: "p", Actor: "user", Authority: "user", AppliesTo: []string{"internal/**"}})
	if err != nil {
		t.Fatal(err)
	}
	d, err := svc.Decide(ctx, DecideInput{
		Title: "Notify rule", Rule: "send via notify", Why: "original rationale",
		Actor: "agent:x", Authority: "agent", ParentID: parent.ID,
		AppliesTo: []string{"internal/notify/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Flag needs_review; rescope must not clear it.
	row, err := svc.store.GetDecision(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	row.NeedsReview = true
	if _, err := svc.store.UpsertDecision(row); err != nil {
		t.Fatal(err)
	}

	r, err := svc.RescopeDecision(ctx, d.ShortID, []string{"internal/messaging/**"}, "agent:x", "package renamed notify->messaging")
	if err != nil {
		t.Fatal(err)
	}
	if r.Decision.Rule != "send via notify" || r.Decision.Why != "original rationale" ||
		r.Decision.ChangeAuthority != "agent" || r.Decision.Layer != d.Layer ||
		r.Decision.ParentID != parent.ID || !r.Decision.NeedsReview {
		t.Fatalf("rescope altered preserved fields: %+v", r.Decision)
	}
	if len(r.OldScopes) != 1 || r.OldScopes[0] != "internal/notify/**" ||
		len(r.NewScopes) != 1 || r.NewScopes[0] != "internal/messaging/**" {
		t.Fatalf("scope delta wrong: %+v", r)
	}
	res, err := svc.RulesFor(ctx, "internal/messaging/send.go", "")
	if err != nil {
		t.Fatal(err)
	}
	if !rulesContain(res, d.ShortID) {
		t.Fatalf("rules for new path missing rescoped decision: %+v", res.Rules)
	}
	// No-op, missing why, and empty scopes refused.
	if _, err := svc.RescopeDecision(ctx, d.ShortID, []string{"internal/messaging/**"}, "agent:x", "again"); err == nil {
		t.Fatal("no-op rescope should fail")
	}
	if _, err := svc.RescopeDecision(ctx, d.ShortID, []string{"x/**"}, "agent:x", ""); err == nil {
		t.Fatal("rescope without why should fail")
	}
	if _, err := svc.RescopeDecision(ctx, d.ShortID, nil, "agent:x", "clear"); err == nil {
		t.Fatal("rescope to no scopes should fail")
	}
	// Seed round-trip carries new scopes + rationale.
	doc, err := BuildSeedDocument(ctx, svc.store, ExportOpts{IncludeEvents: true})
	if err != nil {
		t.Fatal(err)
	}
	svc2 := newGovernanceService(t)
	if _, err := svc2.ImportSeedDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	res2, err := svc2.RulesFor(ctx, "internal/messaging/send.go", "")
	if err != nil {
		t.Fatal(err)
	}
	if !rulesContain(res2, d.ShortID) {
		t.Fatalf("seed round-trip lost rescoped governance: %+v", res2.Rules)
	}
}

// Bulk prefix rescope is atomic: a user-authority match refuses the
// whole batch for an agent actor; the user actor moves all.
func TestRescopePrefixBulk(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	u, err := svc.Decide(ctx, DecideInput{Title: "User notify rule", Rule: "r", Why: "user why", Actor: "user", Authority: "user", Layer: intPtr(1), AppliesTo: []string{"internal/notify/**"}})
	if err != nil {
		t.Fatal(err)
	}
	a, err := svc.Decide(ctx, DecideInput{Title: "Agent notify rule", Rule: "r", Why: "agent why", Actor: "agent:x", Authority: "agent", Layer: intPtr(2), AppliesTo: []string{"internal/notify/*.go", "cmd/**"}})
	if err != nil {
		t.Fatal(err)
	}
	other, err := svc.Decide(ctx, DecideInput{Title: "Elsewhere", Rule: "r", Actor: "agent:x", Authority: "agent", Layer: intPtr(2), AppliesTo: []string{"internal/notifyx/**"}})
	if err != nil {
		t.Fatal(err)
	}
	// Agent bulk refused atomically (user match present).
	if _, err := svc.RescopePrefix(ctx, "internal/notify/", "internal/messaging/", "agent:x", "rename"); err == nil {
		t.Fatal("agent bulk rescope touching user decision should fail")
	}
	res, err := svc.RulesFor(ctx, "internal/notify/send.go", "")
	if err != nil {
		t.Fatal(err)
	}
	if !rulesContain(res, a.ShortID) || !rulesContain(res, u.ShortID) {
		t.Fatalf("refused bulk must move nothing: %+v", res.Rules)
	}
	// Single user-authority rescope by agent refused too.
	if _, err := svc.RescopeDecision(ctx, u.ShortID, []string{"internal/messaging/**"}, "agent:x", "rename"); err == nil {
		t.Fatal("agent rescope of user decision should fail")
	}
	// User bulk moves both, preserves whys, leaves notifyx alone.
	results, err := svc.RescopePrefix(ctx, "internal/notify", "internal/messaging", "user", "package renamed")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("bulk results=%d want 2: %+v", len(results), results)
	}
	for _, r := range results {
		if r.Decision.Why != "user why" && r.Decision.Why != "agent why" {
			t.Fatalf("rationale lost in bulk rescope: %+v", r.Decision)
		}
	}
	res, err = svc.RulesFor(ctx, "internal/messaging/send.go", "")
	if err != nil {
		t.Fatal(err)
	}
	if !rulesContain(res, a.ShortID) || !rulesContain(res, u.ShortID) {
		t.Fatalf("rules for renamed path missing decisions: %+v", res.Rules)
	}
	res, err = svc.RulesFor(ctx, "internal/notifyx/send.go", "")
	if err != nil {
		t.Fatal(err)
	}
	if !rulesContain(res, other.ShortID) {
		t.Fatalf("prefix-sibling scope wrongly moved: %+v", res.Rules)
	}
	if _, err := svc.RescopePrefix(ctx, "internal/notify/", "internal/messaging/", "user", "again"); err == nil {
		t.Fatal("bulk rescope with no matches should fail")
	}
}

// Warning cap: many same-layer overlapping decisions produce a
// capped decide-surface list plus one summary line.
func TestConflictWarningsCapped(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	var last DecisionView
	for i := 0; i < 8; i++ {
		v, err := svc.Decide(ctx, DecideInput{
			Title: "Rule " + string(rune('A'+i)), Rule: "r", Actor: "agent:x", Authority: "agent",
			Layer: intPtr(1), AppliesTo: []string{"api/**"},
		})
		if err != nil {
			t.Fatal(err)
		}
		last = v
	}
	if len(last.Warnings) != maxConflictWarningsShown+1 {
		t.Fatalf("warnings=%d want cap+summary: %v", len(last.Warnings), last.Warnings)
	}
	if !strings.Contains(last.Warnings[len(last.Warnings)-1], "more possible-conflict pairs") {
		t.Fatalf("last warning should summarize: %v", last.Warnings)
	}
}
