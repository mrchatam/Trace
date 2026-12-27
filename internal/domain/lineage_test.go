package domain

import (
	"context"
	"testing"

	"github.com/mrchatam/Trace/internal/store"
)

// #136/#137: parent session spawns child; child decision carries
// session/parent/spawned_by; lineage queries chain root-first;
// rules JSON provenance complete; seed clone preserves sessions.
func TestSpawnLineage(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)

	parent, err := svc.StartSession(SessionInput{ID: "sess-parent", Actor: "agent:orchestrator", Model: "model-a"})
	if err != nil || parent.ID != "sess-parent" {
		t.Fatalf("parent=%+v err=%v", parent, err)
	}
	child, err := svc.StartSession(SessionInput{
		ID: "sess-child", Actor: "agent:worker", Model: "model-b",
		ParentSessionID: "sess-parent", SpawnedBy: "agent:orchestrator",
	})
	if err != nil || child.ParentSessionID != "sess-parent" {
		t.Fatalf("child=%+v err=%v", child, err)
	}
	d, err := svc.Decide(ctx, DecideInput{
		Title: "Grid layout", Rule: "Work page uses a grid", Why: "scannable",
		Actor: "agent:worker", Model: "model-b", Authority: "agent", Layer: intPtr(1),
		AppliesTo: []string{"app/**"},
		SessionID: "sess-child", ParentSessionID: "sess-parent", SpawnedBy: "agent:orchestrator",
	})
	if err != nil {
		t.Fatal(err)
	}
	if d.SessionID != "sess-child" || d.ParentSessionID != "sess-parent" || d.SpawnedBy != "agent:orchestrator" {
		t.Fatalf("decision lineage=%+v", d)
	}
	if _, err := svc.RecordEvent(ctx, RecordInput{
		Type: EventToolCall, SessionID: "sess-child", ParentSessionID: "sess-parent",
		SpawnedBy: "agent:orchestrator", Actor: "agent:worker", Summary: "ran tests",
	}); err != nil {
		t.Fatal(err)
	}

	rules, err := svc.RulesFor(ctx, "app/page.tsx", "")
	if err != nil || len(rules.Rules) != 1 || rules.Rules[0].SessionID != "sess-child" ||
		rules.Rules[0].DecidedBy != "agent:worker" || rules.Rules[0].DecidedByModel != "model-b" {
		t.Fatalf("rules provenance=%+v err=%v", rules, err)
	}

	lin, err := svc.LineageForDecision(d.ShortID)
	if err != nil || len(lin.Chain) != 2 || lin.Chain[0].ID != "sess-parent" || lin.Chain[1].ID != "sess-child" ||
		lin.Chain[1].SpawnedBy != "agent:orchestrator" {
		t.Fatalf("decision lineage=%+v err=%v", lin, err)
	}
	sl, err := svc.LineageForSession("sess-child")
	if err != nil || len(sl.Decisions) != 1 || len(sl.Events) < 2 || len(sl.Chain) != 2 {
		t.Fatalf("session lineage decisions=%d events=%d chain=%d err=%v", len(sl.Decisions), len(sl.Events), len(sl.Chain), err)
	}
	pl, err := svc.LineageForSession("sess-parent")
	if err != nil || len(pl.Children) != 1 || pl.Children[0].ID != "sess-child" {
		t.Fatalf("parent children=%+v err=%v", pl.Children, err)
	}

	// Seed clone preserves sessions + decision lineage.
	doc, err := BuildSeedDocument(ctx, svc.store, ExportOpts{IncludeEvents: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Sessions) != 2 || len(doc.Decisions) != 1 || doc.Decisions[0].SessionID != "sess-child" {
		t.Fatalf("seed sessions=%+v decisions=%+v", doc.Sessions, doc.Decisions)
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
	clin, err := clone.LineageForDecision(d.ID)
	if err != nil || len(clin.Chain) != 2 || clin.Decision.SpawnedBy != "agent:orchestrator" {
		t.Fatalf("clone lineage=%+v err=%v", clin, err)
	}
	// Merge back into origin: sessions skip, no conflicts.
	sum, err := svc.MergeSeedDocument(ctx, doc)
	if err != nil || sum.HasConflicts() {
		t.Fatalf("merge=%+v err=%v", sum, err)
	}

	ended, err := svc.EndSession("sess-child", "agent:worker", "done")
	if err != nil || ended.EndedAt == "" {
		t.Fatalf("ended=%+v err=%v", ended, err)
	}
	if _, err := svc.StartSession(SessionInput{ID: "x", ParentSessionID: "x"}); err == nil {
		t.Fatal("self-parent session must fail")
	}
}
