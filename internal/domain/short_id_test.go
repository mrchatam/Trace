package domain_test

import (
	"context"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/domain"
)

func seedShortIDs(t *testing.T, svc *domain.Service) (goalID, taskID, decisionID string) {
	t.Helper()
	ctx := context.Background()
	g, err := svc.CreateGoal(ctx, domain.GoalInput{Title: "Goal one"})
	if err != nil {
		t.Fatal(err)
	}
	if g.ShortID != "G1" {
		t.Fatalf("goal short %q", g.ShortID)
	}
	goalRef := "G1"
	task, err := svc.CreateTask(ctx, domain.TaskInput{Title: "Task one", GoalID: &goalRef})
	if err != nil {
		t.Fatalf("CreateTask by G1: %v", err)
	}
	if task.ShortID != "T1" || task.GoalID == nil || *task.GoalID != g.ID {
		t.Fatalf("task: %+v", task)
	}
	d, err := svc.Decide(ctx, domain.DecideInput{
		Title: "Root rule", Rule: "always", Why: "because", Authority: "user", Actor: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	if d.ShortID != "D1" {
		t.Fatalf("decision short %q", d.ShortID)
	}
	return g.ID, task.ID, d.ID
}

func TestShortIDDomainResolution(t *testing.T) {
	svc, _ := openDomain(t)
	ctx := context.Background()
	_, taskID, decisionID := seedShortIDs(t, svc)

	// Child by parent short id, relation by exact title.
	child, err := svc.Decide(ctx, domain.DecideInput{
		Title: "Child rule", Rule: "sometimes", Why: "w", Authority: "agent",
		ParentID:  "D1",
		Relations: []domain.DecisionRelationInput{{Kind: "depends_on", ToID: "Root rule"}},
	})
	if err != nil {
		t.Fatalf("Decide parent/rel refs: %v", err)
	}
	if child.ShortID != "D2" || child.ParentID != decisionID {
		t.Fatalf("child: %+v", child)
	}
	// Rules by task short id; output carries short ids.
	rules, err := svc.RulesFor(ctx, "", "T1")
	if err != nil {
		t.Fatal(err)
	}
	if rules.TaskID != taskID {
		t.Fatalf("rules task %q want %q", rules.TaskID, taskID)
	}
	// Link decision-task by short ids, then rules include D1.
	if err := svc.LinkDecisionTask(ctx, "D1", "T1", domain.LinkMeta{}); err != nil {
		t.Fatalf("link by short ids: %v", err)
	}
	rules, err = svc.RulesFor(ctx, "", "Task one")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range rules.Rules {
		if r.ID == decisionID && r.ShortID == "D1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("rules missing D1: %+v", rules.Rules)
	}
	// Transition by title; record + timeline by short id.
	if err := svc.TransitionTask(ctx, "Task one", "IN_PROGRESS", domain.TransitionOptions{Actor: "agent", Reason: "start"}); err != nil {
		t.Fatalf("transition by title: %v", err)
	}
	if _, err := svc.RecordEvent(ctx, domain.RecordInput{
		Type: "agent.note", TaskID: "T1", Summary: "hi",
	}); err != nil {
		t.Fatalf("record by T1: %v", err)
	}
	events, err := svc.Timeline(ctx, domain.TimelineInput{TaskID: "T1"})
	if err != nil || len(events) == 0 {
		t.Fatalf("timeline by T1: %v %d", err, len(events))
	}
	// Unknown ref errors clearly.
	if _, err := svc.RulesFor(ctx, "", "T99"); err == nil ||
		!strings.Contains(err.Error(), "unknown task reference") {
		t.Fatalf("unknown task ref: %v", err)
	}
}

func TestSeedShortIDPreserveAndCollisionRemap(t *testing.T) {
	ctx := context.Background()
	svc, st := openDomain(t)
	goalID, taskID, decisionID := seedShortIDs(t, svc)
	doc, err := domain.BuildSeedDocument(ctx, st, domain.ExportOpts{})
	if err != nil {
		t.Fatal(err)
	}

	// Import into empty store keeps short ids; next creation continues.
	svc2, st2 := openDomain(t)
	sum, err := svc2.ImportSeedDocument(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.ShortIDRemaps) != 0 {
		t.Fatalf("unexpected remaps: %+v", sum.ShortIDRemaps)
	}
	for kind, id := range map[string]string{"goal": goalID, "task": taskID, "decision": decisionID} {
		short := st2.ShortIDFor(kind, id)
		want := map[string]string{"goal": "G1", "task": "T1", "decision": "D1"}[kind]
		if short != want {
			t.Fatalf("%s short %q want %q", kind, short, want)
		}
	}
	next, err := svc2.Decide(ctx, domain.DecideInput{
		Title: "After import", Rule: "r", Why: "w", Authority: "agent",
	})
	if err != nil {
		t.Fatal(err)
	}
	if next.ShortID != "D2" {
		t.Fatalf("next after import %q", next.ShortID)
	}
	// Re-import same seed: no clobber, no remap.
	sum, err = svc2.ImportSeedDocument(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.ShortIDRemaps) != 0 {
		t.Fatalf("re-import remaps: %+v", sum.ShortIDRemaps)
	}

	// Import into a store where G1/T1/D1 belong to different UUIDs:
	// fresh short ids assigned and remaps reported.
	svc3, st3 := openDomain(t)
	seedShortIDs(t, svc3) // occupies G1/T1/D1 with other UUIDs
	sum, err = svc3.ImportSeedDocument(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.ShortIDRemaps) != 3 {
		t.Fatalf("want 3 remaps, got %+v", sum.ShortIDRemaps)
	}
	byKind := map[string]domain.ShortIDRemap{}
	for _, r := range sum.ShortIDRemaps {
		byKind[r.Kind] = r
	}
	for kind, wantReq := range map[string]string{"goal": "G1", "task": "T1", "decision": "D1"} {
		r, ok := byKind[kind]
		if !ok || r.Requested != wantReq || r.Assigned == wantReq || r.Assigned == "" {
			t.Fatalf("remap %s: %+v", kind, r)
		}
		if short := st3.ShortIDFor(kind, r.ID); short != r.Assigned {
			t.Fatalf("stored %s short %q, remap %+v", kind, short, r)
		}
	}
}
