package loop_test

import (
	"context"
	"testing"

	"github.com/mrchatam/Trace/internal/loop"
	"github.com/mrchatam/Trace/internal/store"
)

func markPlanCritiqued(t *testing.T, st *store.Store, taskID, goalID string) {
	t.Helper()
	if _, err := st.UpsertDeliberationState(store.DeliberationState{
		TaskID:        taskID,
		GoalID:        goalID,
		CurrentPhase:  "CRITIQUE",
		PlanCritiqued: true,
	}); err != nil {
		t.Fatalf("UpsertDeliberationState: %v", err)
	}
}

func TestBuildPolicyInputsSetsExecutePending(t *testing.T) {
	st, psvc, dsvc := openLoopTestStore(t)
	ctx := context.Background()
	goalID, taskID, _ := seedGoalTaskPlan(t, psvc, dsvc)
	markPlanCritiqued(t, st, taskID, goalID)

	inputs, err := loop.BuildPolicyInputs(ctx, dsvc, psvc, taskID, goalID, nil, false)
	if err != nil {
		t.Fatalf("BuildPolicyInputs: %v", err)
	}
	if !inputs.PlanExists || !inputs.PlanCritiqued {
		t.Fatalf("plan flags: exists=%v critiqued=%v", inputs.PlanExists, inputs.PlanCritiqued)
	}
	if inputs.BlockingUncertaintyCount != 0 {
		t.Fatalf("gates: blocking=%d", inputs.BlockingUncertaintyCount)
	}
	if !inputs.ExecutePending {
		t.Fatalf("execute_pending want true, got %#v", inputs)
	}
	if inputs.ReplanNeeded || inputs.OpenDecisionAlternatives != 0 {
		t.Fatalf("stubs must stay zero: replan=%v alternatives=%d", inputs.ReplanNeeded, inputs.OpenDecisionAlternatives)
	}

	// applyWrites still treats plan_changes as plan_critiqued before store read.
	st2, psvc2, dsvc2 := openLoopTestStore(t)
	goalID2, taskID2, _ := seedGoalTaskPlan(t, psvc2, dsvc2)
	forced, err := loop.BuildPolicyInputs(ctx, dsvc2, psvc2, taskID2, goalID2, &loop.ApplyWrites{
		PlanChanges: []loop.ApplyPlanChange{{ID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", Title: "critique"}},
	}, false)
	if err != nil {
		t.Fatalf("BuildPolicyInputs applyWrites: %v", err)
	}
	if !forced.PlanCritiqued || !forced.ExecutePending {
		t.Fatalf("applyWrites path: %#v", forced)
	}
	_ = st2
}
