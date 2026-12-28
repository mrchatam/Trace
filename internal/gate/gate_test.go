package gate_test

import (
	"context"
	"strings"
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

// #139/#140: another session's overlapping claim warns at the gate
// but never blocks; own claim and expired claims stay silent.
func TestGateActorClaimWarning(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	svc := domain.New(st)
	task, err := st.UpsertTask(store.Task{Title: "work", WorkState: store.WorkStateInProgress})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ClaimWork(domain.ClaimWorkInput{
		SessionID: "sess-other", Actor: "agent:other", Path: "internal/gate/**",
	}); err != nil {
		t.Fatal(err)
	}
	res, err := gate.Evaluate(ctx, st, gate.Input{
		TaskID: task.ID, For: gate.ForEdit,
		Paths: []string{"internal/gate/gate.go"}, SessionID: "sess-me", Actor: "agent:me",
	})
	if err != nil || !res.Allowed || len(res.Claims) != 1 || len(res.Warnings) != 1 {
		t.Fatalf("gate claim warning: %+v err=%v", res, err)
	}
	// Own session: no self-warning.
	res, err = gate.Evaluate(ctx, st, gate.Input{
		TaskID: task.ID, For: gate.ForEdit,
		Paths: []string{"internal/gate/gate.go"}, SessionID: "sess-other", Actor: "agent:other",
	})
	if err != nil || !res.Allowed || len(res.Claims) != 0 || len(res.Warnings) != 0 {
		t.Fatalf("gate own claim: %+v err=%v", res, err)
	}
	// Unrelated path + task: silent.
	res, err = gate.Evaluate(ctx, st, gate.Input{
		TaskID: task.ID, For: gate.ForEdit,
		Paths: []string{"web/app.tsx"}, SessionID: "sess-me",
	})
	if err != nil || len(res.Claims) != 0 {
		t.Fatalf("gate unrelated: %+v err=%v", res, err)
	}
	// Released claim: silent again.
	claims, err := svc.ActiveClaims()
	if err != nil || len(claims) != 1 {
		t.Fatalf("active=%+v err=%v", claims, err)
	}
	if _, err := svc.ReleaseClaim(claims[0].ID, "sess-other"); err != nil {
		t.Fatal(err)
	}
	res, err = gate.Evaluate(ctx, st, gate.Input{
		TaskID: task.ID, For: gate.ForEdit,
		Paths: []string{"internal/gate/gate.go"}, SessionID: "sess-me",
	})
	if err != nil || len(res.Claims) != 0 || len(res.Warnings) != 0 {
		t.Fatalf("gate after release: %+v err=%v", res, err)
	}
}

// Phase 4: the gate is task-optional when paths scope it; neither
// task nor paths is a violation, never a silent pass.
func TestGateTaskOptionalPathScoped(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	svc := domain.New(st)
	auth, err := svc.Decide(ctx, domain.DecideInput{
		Title: "Unified auth", Rule: "one signup/login", Why: "one identity",
		Authority: "user", Actor: "user:ali", AppliesTo: []string{"auth/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	child, err := svc.Decide(ctx, domain.DecideInput{
		Title: "Admin route group", Rule: "admin is a role", Why: "one session",
		ParentID: auth.ID, Actor: "agent:x", AppliesTo: []string{"auth/admin/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Path-only edit: allowed, rules surface, observed logged.
	res, err := gate.Evaluate(ctx, st, gate.Input{For: gate.ForEdit, Paths: []string{"auth/login.go"}})
	if err != nil || !res.Allowed || len(res.Rules) != 1 {
		t.Fatalf("path-only edit: %+v err=%v", res, err)
	}
	obs, err := st.ListDecisionObservedFiles(auth.ID)
	if err != nil || len(obs) != 1 || obs[0].Path != "auth/login.go" {
		t.Fatalf("observed=%+v err=%v", obs, err)
	}
	// Neither task nor paths: violation.
	res, err = gate.Evaluate(ctx, st, gate.Input{For: gate.ForDone})
	if err != nil || res.Allowed || len(res.Violations) != 1 ||
		res.Violations[0].ReasonCode != "task_or_paths_required" {
		t.Fatalf("unscoped gate: %+v err=%v", res, err)
	}
	// needs_review blocks path-only too.
	if _, err := svc.Supersede(ctx, domain.ChangeInput{
		DecisionID: auth.ID, Title: "Unified auth v2", Why: "SSO", Actor: "user:ali",
	}); err != nil {
		t.Fatal(err)
	}
	res, err = gate.Evaluate(ctx, st, gate.Input{For: gate.ForEdit, Paths: []string{"auth/admin/page.go"}})
	if err != nil || res.Allowed {
		t.Fatalf("path-only needs_review must block: %+v err=%v", res, err)
	}
	if _, err := svc.ReconfirmDecision(ctx, child.ID, "agent:x"); err != nil {
		t.Fatal(err)
	}
	res, err = gate.Evaluate(ctx, st, gate.Input{For: gate.ForDone, Paths: []string{"auth/admin/page.go"}})
	if err != nil || !res.Allowed {
		t.Fatalf("after reconfirm path-only done: %+v err=%v", res, err)
	}
}

// Benchmark point 5: multi-path gate warnings are deduped and the
// conflict summaries collapse to one union-scoped count.
func TestGateWarningsDedupedAcrossPaths(t *testing.T) {
	st := openStore(t)
	svc := domain.New(st)
	ctx := context.Background()
	for _, title := range []string{"Rule A", "Rule B", "Rule C"} {
		if _, err := svc.Decide(ctx, domain.DecideInput{
			Title: title, Rule: "r", Actor: "agent:x", Authority: "agent",
			AppliesTo: []string{"api/**"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Decide(ctx, domain.DecideInput{
		Title: "Placeholder", Rule: "r", Actor: "agent:x", Authority: "provisional",
		AppliesTo: []string{"api/**"},
	}); err != nil {
		t.Fatal(err)
	}
	res, err := gate.Evaluate(ctx, st, gate.Input{
		For:   gate.ForDone,
		Paths: []string{"api/a.go", "api/b.go", "api/c.go"},
	})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	conflictLines := 0
	for _, w := range res.Warnings {
		seen[w]++
		if seen[w] > 1 {
			t.Fatalf("duplicate warning %q in %v", w, res.Warnings)
		}
		if len(w) > 0 && (strings.Contains(w, "possible-conflict") || strings.Contains(w, "possible conflict")) {
			conflictLines++
		}
	}
	// One example pair + one union count line, not one per path.
	if conflictLines != 2 {
		t.Fatalf("conflict warning lines=%d want 2 (example+count): %v", conflictLines, res.Warnings)
	}
}
