package domain

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/store"
)

// Retire: leaves rules/core/tree, history kept, descendants flagged,
// authority + why enforced, seed round-trips the retired lifecycle.
func TestRetireDecision(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	parent, err := svc.Decide(ctx, DecideInput{
		Title: "Legacy API envelope", Rule: "wrap lists", Actor: "agent:x",
		Authority: "agent", AppliesTo: []string{"api/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	child, err := svc.Decide(ctx, DecideInput{
		Title: "Cursor pagination", ParentID: parent.ID, Actor: "agent:x",
		AppliesTo: []string{"api/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RetireDecision(ctx, parent.ShortID, "agent:x", ""); err == nil {
		t.Fatal("retire without why must fail")
	}
	v, err := svc.RetireDecision(ctx, parent.ShortID, "agent:x", "API removed in strip")
	if err != nil {
		t.Fatal(err)
	}
	if v.Lifecycle != store.LifecycleRetired {
		t.Fatalf("lifecycle=%s want retired", v.Lifecycle)
	}
	// Rules: retired parent gone; child still governs, flagged.
	res, err := svc.RulesFor(ctx, "api/list.go", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rules) != 1 || res.Rules[0].ID != child.ID {
		t.Fatalf("rules=%+v want only child", res.Rules)
	}
	if !res.Rules[0].NeedsReview {
		t.Fatal("child must be needs_review after parent retired")
	}
	// Tree: retired excluded.
	tree, err := svc.DecisionTree(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range tree {
		if n.Decision.ID == parent.ID {
			t.Fatal("retired decision still in tree")
		}
	}
	// Double retire refused.
	if _, err := svc.RetireDecision(ctx, parent.ID, "agent:x", "again"); err == nil {
		t.Fatal("double retire must fail")
	}
	// User-authority: agent cannot retire, user can.
	u, err := svc.Decide(ctx, DecideInput{
		Title: "User rule", Rule: "r", Actor: "user:ali", AppliesTo: []string{"x/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var authErr *ErrAuthority
	if _, err := svc.RetireDecision(ctx, u.ID, "agent:x", "cleanup"); !errors.As(err, &authErr) {
		t.Fatalf("agent retiring user decision: err=%v want ErrAuthority", err)
	}
	if _, err := svc.RetireDecision(ctx, u.ID, "user:ali", "no longer applies"); err != nil {
		t.Fatal(err)
	}
	core, err := svc.CoreRules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range core {
		if r.ID == u.ID || r.ID == parent.ID {
			t.Fatalf("retired decision in core: %+v", r)
		}
	}
	// Seed round-trip keeps retired.
	doc, err := BuildSeedDocument(ctx, svc.store, ExportOpts{})
	if err != nil {
		t.Fatal(err)
	}
	svc2 := newGovernanceService(t)
	if _, err := svc2.ImportSeedDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	d, err := svc2.store.GetDecision(parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Lifecycle != store.LifecycleRetired {
		t.Fatalf("round-tripped lifecycle=%s want retired", d.Lifecycle)
	}
	// Timeline carries the retirement with why.
	events, err := svc.Timeline(ctx, TimelineInput{EntityType: EntityDecision, EntityID: parent.ID})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range events {
		if e.Type == EventDecisionRetired && strings.Contains(string(e.Payload), "API removed") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no decision.retired event with why in %+v", events)
	}
}

// Relayer: audited move, cycle/self refused, authority enforced,
// rule/lifecycle untouched.
func TestRelayerDecision(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	layer0 := 0 // explicit: simulates a pre-fix mis-filed agent decision
	legacy, err := svc.Decide(ctx, DecideInput{
		Title: "Mis-filed envelope", Rule: "wrap", Actor: "agent:x", Authority: "agent", Layer: &layer0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if legacy.Layer != 0 {
		t.Fatalf("layer=%d want 0", legacy.Layer)
	}
	if _, err := svc.RelayerDecision(ctx, legacy.ID, 2, "", "agent:x", ""); err == nil {
		t.Fatal("relayer without why must fail")
	}
	v, err := svc.RelayerDecision(ctx, legacy.ShortID, 2, "", "agent:x", "legacy API detail, not skeleton")
	if err != nil {
		t.Fatal(err)
	}
	if v.Layer != 2 || v.Rule != "wrap" || v.Lifecycle != store.LifecycleAccepted {
		t.Fatalf("relayered=%+v", v)
	}
	core, err := svc.CoreRules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range core {
		if r.ID == legacy.ID {
			t.Fatal("relayered layer-2 agent decision still in core")
		}
	}
	// Parent move + cycle guard.
	root, err := svc.Decide(ctx, DecideInput{Title: "Skeleton", Actor: "user:ali"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RelayerDecision(ctx, legacy.ID, 1, root.ShortID, "agent:x", "refines skeleton"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RelayerDecision(ctx, root.ID, 0, legacy.ID, "user:ali", "cycle"); err == nil {
		t.Fatal("relayer under own descendant must fail")
	}
	if _, err := svc.RelayerDecision(ctx, root.ID, 0, root.ID, "user:ali", "self"); err == nil {
		t.Fatal("self-parent must fail")
	}
	// User-authority move by agent refused; parent clear works for user.
	if _, err := svc.RelayerDecision(ctx, root.ID, 1, "-", "agent:x", "demote"); err == nil {
		t.Fatal("agent relayering user decision must fail")
	}
	events, err := svc.Timeline(ctx, TimelineInput{EntityType: EntityDecision, EntityID: legacy.ID})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range events {
		if e.Type == EventDecisionRelayered && strings.Contains(string(e.Payload), "from_layer") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no decision.relayered audit event in %+v", events)
	}
}
