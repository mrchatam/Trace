package loop_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/mrchatam/Trace/internal/compiler"
	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/loop"
	"github.com/mrchatam/Trace/internal/planner"
	"github.com/mrchatam/Trace/internal/retrieval"
	"github.com/mrchatam/Trace/internal/store"
)

func TestLoopNextIncludesWorkConflicts(t *testing.T) {
	st, psvc, dsvc := openLoopTestStore(t)
	ctx := context.Background()
	goalID, taskID, _ := seedGoalTaskPlan(t, psvc, dsvc)

	gid := goalID
	other, err := dsvc.CreateTask(ctx, domain.TaskInput{Title: "parallel work", GoalID: &gid})
	if err != nil {
		t.Fatal(err)
	}
	if err := dsvc.TransitionTask(ctx, taskID, store.WorkStateInProgress, domain.TransitionOptions{
		Actor: "test", Reason: "start",
	}); err != nil {
		t.Fatal(err)
	}
	if err := dsvc.TransitionTask(ctx, other.ID, store.WorkStateInProgress, domain.TransitionOptions{
		Actor: "test", Reason: "start",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := dsvc.CreateChange(ctx, domain.ChangeInput{
		TaskID: taskID,
		Paths:  []domain.ChangePathInput{{Path: "internal/loop/work"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := dsvc.CreateChange(ctx, domain.ChangeInput{
		TaskID: other.ID,
		Paths:  []domain.ChangePathInput{{Path: "internal/loop/work/helper.go"}},
	}); err != nil {
		t.Fatal(err)
	}

	pkt, err := loop.BuildNextPacket(ctx, loop.BuildNextInput{
		TaskID:    taskID,
		Store:     st,
		Planner:   psvc,
		Retrieval: retrieval.New(st),
		Compiler:  compiler.New(st).WithRetrieval(retrieval.New(st)),
	})
	if err != nil {
		t.Fatalf("BuildNextPacket: %v", err)
	}
	if len(pkt.WorkConflicts.Items) != 1 {
		t.Fatalf("work_conflicts len=%d want 1: %+v", len(pkt.WorkConflicts.Items), pkt.WorkConflicts)
	}
	if pkt.WorkConflicts.Freshness == "" {
		t.Fatalf("work_conflicts freshness empty")
	}

	raw, err := json.Marshal(pkt)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	wc, ok := decoded["work_conflicts"].(map[string]any)
	if !ok {
		t.Fatalf("work_conflicts section missing: keys=%v", decoded)
	}
	items, ok := wc["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("work_conflicts.items=%#v", wc["items"])
	}
}

func seedGoalTaskPlanWithTitle(t *testing.T, psvc *planner.Service, dsvc *domain.Service, title string) (goalID, taskID, scopeID string) {
	t.Helper()
	ctx := context.Background()
	g, err := dsvc.CreateGoal(ctx, domain.GoalInput{Title: "loop goal"})
	if err != nil {
		t.Fatalf("CreateGoal: %v", err)
	}
	task, err := dsvc.CreateTask(ctx, domain.TaskInput{Title: title, GoalID: &g.ID})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	cp, err := psvc.CreateCoarsePlan(ctx, planner.CoarsePlanInput{
		GoalID: g.ID,
		Phases: []planner.PhaseInput{{
			Title:  "Phase 1",
			Scopes: []planner.ScopeInput{{Title: "Scope 1"}},
		}},
	})
	if err != nil {
		t.Fatalf("CreateCoarsePlan: %v", err)
	}
	scopeID = cp.Phases[0].Scopes[0].ID
	if err := psvc.SetCurrentScope(ctx, g.ID, scopeID); err != nil {
		t.Fatalf("SetCurrentScope: %v", err)
	}
	if _, err := psvc.DeepPlan(ctx, planner.DeepPlanInput{
		ScopeID:      scopeID,
		ExitCriteria: []string{"packet ready"},
		WorkItems:    []planner.WorkItem{{Title: "emit loop packet"}},
	}); err != nil {
		t.Fatalf("DeepPlan: %v", err)
	}
	return g.ID, task.ID, scopeID
}

func seedVerifyPhase(t *testing.T, st *store.Store, dsvc *domain.Service, goalID, taskID string) {
	t.Helper()
	ctx := context.Background()
	markPlanCritiqued(t, st, taskID, goalID)
	if _, err := dsvc.CreateChange(ctx, domain.ChangeInput{
		TaskID:    taskID,
		GitCommit: "abc1234",
		Paths:     []domain.ChangePathInput{{Path: "bench.go"}},
	}); err != nil {
		t.Fatal(err)
	}
}

func buildLoopNextPacket(t *testing.T, st *store.Store, psvc *planner.Service, taskID string) loop.NextPacket {
	t.Helper()
	ctx := context.Background()
	pkt, err := loop.BuildNextPacket(ctx, loop.BuildNextInput{
		TaskID:    taskID,
		Store:     st,
		Planner:   psvc,
		Retrieval: retrieval.New(st),
		Compiler:  compiler.New(st).WithRetrieval(retrieval.New(st)),
	})
	if err != nil {
		t.Fatalf("BuildNextPacket: %v", err)
	}
	return pkt
}

// TestLoopNextWhyTruncationHonesty covers #106: loop next must embed capped Why
// with truncated=true when the expand neighborhood exceeds MaxWhySteps.
func TestLoopNextWhyTruncationHonesty(t *testing.T) {
	st, psvc, dsvc := openLoopTestStore(t)
	ctx := context.Background()
	_, taskID, _ := seedGoalTaskPlan(t, psvc, dsvc)

	for i := 0; i < retrieval.MaxWhySteps+10; i++ {
		d, err := dsvc.CreateDiscovery(ctx, domain.DiscoveryInput{Title: fmt.Sprintf("why-n-%02d", i)})
		if err != nil {
			t.Fatal(err)
		}
		if err := dsvc.LinkDiscoveryMentionsTask(ctx, d.ID, taskID, domain.LinkMeta{}); err != nil {
			t.Fatal(err)
		}
	}

	eng := retrieval.New(st)
	pkt, err := loop.BuildNextPacket(ctx, loop.BuildNextInput{
		TaskID:    taskID,
		Store:     st,
		Planner:   psvc,
		Retrieval: eng,
		Compiler:  compiler.New(st).WithRetrieval(eng),
	})
	if err != nil {
		t.Fatalf("BuildNextPacket: %v", err)
	}
	steps := pkt.Why.Snapshot.Steps
	if len(steps) > retrieval.MaxWhySteps {
		t.Fatalf("why steps=%d want <= %d", len(steps), retrieval.MaxWhySteps)
	}
	if !pkt.Why.Snapshot.Truncated {
		t.Fatal("why.snapshot.truncated must be true when expand exceeds MaxWhySteps")
	}
}
