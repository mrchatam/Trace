package gate_test

import (
	"context"
	"testing"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/gate"
	"github.com/mrchatam/Trace/internal/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestGateEditAllowsOpenTaskBlocksTerminalAndMissing(t *testing.T) {
	st := openStore(t)
	task, err := st.UpsertTask(store.Task{Title: "work", WorkState: store.WorkStateInProgress})
	if err != nil {
		t.Fatal(err)
	}
	res, err := gate.Evaluate(context.Background(), st, gate.Input{TaskID: task.ID, For: gate.ForEdit, Paths: []string{"a.go"}})
	if err != nil || !res.Allowed {
		t.Fatalf("open task edit: %+v err=%v", res, err)
	}
	task.WorkState = store.WorkStateDone
	if _, err := st.UpsertTask(task); err != nil {
		t.Fatal(err)
	}
	res, err = gate.Evaluate(context.Background(), st, gate.Input{TaskID: task.ID, For: gate.ForEdit})
	if err != nil || res.Allowed || len(res.Violations) != 1 || res.Violations[0].ReasonCode != "task_terminal" {
		t.Fatalf("terminal task edit: %+v err=%v", res, err)
	}
	res, err = gate.Evaluate(context.Background(), st, gate.Input{TaskID: "nope", For: gate.ForDone})
	if err != nil || res.Allowed || res.Violations[0].ReasonCode != "task_not_found" {
		t.Fatalf("missing task: %+v err=%v", res, err)
	}
	if _, err := gate.Evaluate(context.Background(), st, gate.Input{TaskID: task.ID, For: "orient"}); err == nil {
		t.Fatal("orient must be rejected: phases are gone")
	}
}

func TestGateDoneAndExportAllowExistingTask(t *testing.T) {
	st := openStore(t)
	task, err := st.UpsertTask(store.Task{Title: "work", WorkState: store.WorkStateInProgress})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []gate.For{gate.ForDone, gate.ForExport} {
		res, err := gate.Evaluate(context.Background(), st, gate.Input{TaskID: task.ID, For: f})
		if err != nil || !res.Allowed {
			t.Fatalf("%s: %+v err=%v", f, res, err)
		}
	}
}

// Governing rules surface in the gate; needs_review governance blocks.
func TestGateDecisionRulesAndNeedsReview(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	svc := domain.New(st)
	task, err := st.UpsertTask(store.Task{Title: "admin signup", WorkState: store.WorkStateInProgress})
	if err != nil {
		t.Fatal(err)
	}
	auth, err := svc.Decide(ctx, domain.DecideInput{
		Title: "Unified auth", Rule: "one signup/login", Authority: "user",
		Actor: "user:ali", AppliesTo: []string{"app/**/signup*"},
	})
	if err != nil {
		t.Fatal(err)
	}
	child, err := svc.Decide(ctx, domain.DecideInput{
		Title: "Admin route group", ParentID: auth.ID, Actor: "agent:x",
		AppliesTo: []string{"app/admin/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := gate.Evaluate(ctx, st, gate.Input{
		TaskID: task.ID, For: gate.ForEdit, Paths: []string{"app/admin/signup/page.tsx"},
	})
	if err != nil || !res.Allowed {
		t.Fatalf("edit under governing rules: %+v err=%v", res, err)
	}
	if len(res.Rules) != 2 {
		t.Fatalf("gate rules=%+v want auth+child", res.Rules)
	}
	// User supersedes auth -> child flagged needs_review -> gate blocks.
	if _, err := svc.Supersede(ctx, domain.ChangeInput{
		DecisionID: auth.ID, Title: "Unified auth v2", Why: "SSO added", Actor: "user:ali",
	}); err != nil {
		t.Fatal(err)
	}
	res, err = gate.Evaluate(ctx, st, gate.Input{
		TaskID: task.ID, For: gate.ForEdit, Paths: []string{"app/admin/signup/page.tsx"},
	})
	if err != nil || res.Allowed {
		t.Fatalf("needs_review must block: %+v err=%v", res, err)
	}
	found := false
	for _, v := range res.Violations {
		if v.ReasonCode == "decision_needs_review" {
			found = true
		}
	}
	if !found {
		t.Fatalf("violations=%+v", res.Violations)
	}
	// Re-confirm clears the block.
	if _, err := svc.ReconfirmDecision(ctx, child.ID, "agent:x"); err != nil {
		t.Fatal(err)
	}
	res, err = gate.Evaluate(ctx, st, gate.Input{
		TaskID: task.ID, For: gate.ForEdit, Paths: []string{"app/admin/signup/page.tsx"},
	})
	if err != nil || !res.Allowed {
		t.Fatalf("after reconfirm: %+v err=%v", res, err)
	}
}

func TestGateEditObservesTouchedPaths(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	svc := domain.New(st)
	auth, err := svc.Decide(ctx, domain.DecideInput{
		Title: "Unified auth", Rule: "One signup/login", Why: "one identity",
		Authority: "user", AppliesTo: []string{"auth/**"}, Actor: "user:ali",
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.UpsertTask(store.Task{Title: "work", WorkState: store.WorkStateInProgress})
	if err != nil {
		t.Fatal(err)
	}
	res, err := gate.Evaluate(ctx, st, gate.Input{
		TaskID: task.ID, For: gate.ForEdit,
		Paths: []string{"auth/login.go", "README.md"},
	})
	if err != nil || !res.Allowed {
		t.Fatalf("gate: %+v err=%v", res, err)
	}
	obs, err := st.ListDecisionObservedFiles(auth.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(obs) != 1 || obs[0].Path != "auth/login.go" || obs[0].LastSource != "gate" {
		t.Fatalf("observed=%+v, want auth/login.go via gate only", obs)
	}
}
