package domain

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/mrchatam/Trace/internal/store"
)

// Loop 5 import fidelity: export (with events) -> fresh import ->
// export is byte-stable, timeline counts equal (no re-emitted
// entity.created/entity.linked), timestamps preserved verbatim.
func TestSeedImportFidelity(t *testing.T) {
	ctx := context.Background()
	origin := newGovernanceService(t)
	g, err := origin.CreateGoal(ctx, GoalInput{Title: "Goal"})
	if err != nil {
		t.Fatal(err)
	}
	task, err := origin.CreateTask(ctx, TaskInput{Title: "Task", GoalID: &g.ID})
	if err != nil {
		t.Fatal(err)
	}
	d, err := origin.Decide(ctx, DecideInput{
		Title: "Auth", Rule: "one login", Actor: "user", Authority: "user",
		Layer: intPtr(1), AppliesTo: []string{"auth/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := origin.LinkDecisionTask(ctx, d.ID, task.ID, LinkMeta{}); err != nil {
		t.Fatal(err)
	}
	if _, err := origin.RecordEvent(ctx, RecordInput{
		Type: "tool.call", TaskID: task.ID, Actor: "agent:x", Summary: "did thing",
	}); err != nil {
		t.Fatal(err)
	}

	doc, err := BuildSeedDocument(ctx, origin.store, ExportOpts{IncludeEvents: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Events) == 0 || doc.Decisions[0].CreatedAt == "" {
		t.Fatalf("export missing events/timestamps: events=%d created=%q", len(doc.Events), doc.Decisions[0].CreatedAt)
	}

	cloneStore, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer cloneStore.Close()
	clone := New(cloneStore)
	if _, err := clone.ImportSeedDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	originEvents, err := origin.store.ListAllEvents()
	if err != nil {
		t.Fatal(err)
	}
	cloneEvents, err := cloneStore.ListAllEvents()
	if err != nil {
		t.Fatal(err)
	}
	if len(cloneEvents) != len(originEvents) {
		t.Fatalf("timeline counts differ: origin=%d clone=%d (re-emitted events?)", len(originEvents), len(cloneEvents))
	}
	cd, err := cloneStore.GetDecision(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	od, err := origin.store.GetDecision(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cd.CreatedAt != od.CreatedAt || cd.UpdatedAt != od.UpdatedAt {
		t.Fatalf("decision timestamps restamped: origin %s/%s clone %s/%s", od.CreatedAt, od.UpdatedAt, cd.CreatedAt, cd.UpdatedAt)
	}
	doc2, err := BuildSeedDocument(ctx, cloneStore, ExportOpts{IncludeEvents: true})
	if err != nil {
		t.Fatal(err)
	}
	b1, _ := json.Marshal(doc)
	b2, _ := json.Marshal(doc2)
	if string(b1) != string(b2) {
		t.Fatalf("export->import->export not byte-stable\norigin: %s\nclone:  %s", b1, b2)
	}

	// Merge into a third store: same fidelity.
	mergeStore, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer mergeStore.Close()
	if _, err := New(mergeStore).MergeSeedDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	mergeEvents, err := mergeStore.ListAllEvents()
	if err != nil {
		t.Fatal(err)
	}
	if len(mergeEvents) != len(originEvents) {
		t.Fatalf("merge timeline counts differ: origin=%d merge=%d", len(originEvents), len(mergeEvents))
	}
	md, err := mergeStore.GetDecision(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if md.CreatedAt != od.CreatedAt || md.UpdatedAt != od.UpdatedAt {
		t.Fatalf("merge timestamps restamped: %s/%s vs %s/%s", md.CreatedAt, md.UpdatedAt, od.CreatedAt, od.UpdatedAt)
	}
}
