package domain

import (
	"context"
	"testing"

	"github.com/mrchatam/Trace/internal/store"
)

// #49: model + confidence provenance recorded, validated, shown in
// rules/tree views, seed round-trips.
func TestDecisionProvenance(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	conf := 0.8
	d, err := svc.Decide(ctx, DecideInput{
		Title: "Grid layout", Rule: "Work page uses a grid", Why: "scannable",
		Actor: "agent:claude", Model: "claude-sonnet-4.5", Confidence: &conf,
		Authority: "agent", Layer: intPtr(1), AppliesTo: []string{"app/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if d.DecidedByModel != "claude-sonnet-4.5" || d.Confidence != 0.8 {
		t.Fatalf("provenance=%+v", d)
	}
	bad := 1.5
	if _, err := svc.Decide(ctx, DecideInput{
		Title: "Bad", Rule: "x", Actor: "agent:a", Confidence: &bad,
		Authority: "agent", Layer: intPtr(1),
	}); err == nil {
		t.Fatal("confidence >1 must fail")
	}
	rules, err := svc.RulesFor(ctx, "app/page.tsx", "")
	if err != nil || len(rules.Rules) != 1 || rules.Rules[0].DecidedByModel != "claude-sonnet-4.5" {
		t.Fatalf("rules=%+v err=%v", rules, err)
	}
	doc, err := BuildSeedDocument(ctx, svc.store, ExportOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Decisions) != 1 || doc.Decisions[0].DecidedByModel != "claude-sonnet-4.5" || doc.Decisions[0].Confidence != 0.8 {
		t.Fatalf("seed=%+v", doc.Decisions)
	}
	st2, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	clone := New(st2)
	if _, err := clone.ImportSeedDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	got, err := st2.GetDecision(d.ID)
	if err != nil || got.DecidedByModel != "claude-sonnet-4.5" || got.Confidence != 0.8 {
		t.Fatalf("clone=%+v err=%v", got, err)
	}
	// Supersede carries new provenance; omitted confidence inherits.
	succ, err := svc.Supersede(ctx, ChangeInput{
		DecisionID: d.ID, Rule: "Work page uses a list", Why: "grid cropped",
		Actor: "agent:b", Model: "gpt-x",
	})
	if err != nil {
		t.Fatal(err)
	}
	if succ.DecidedByModel != "gpt-x" || succ.Confidence != 0.8 {
		t.Fatalf("succ provenance=%+v", succ)
	}
}
