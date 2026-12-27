package domain

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/config"
)

func routeNames(res RouteResult) map[string]RouteRecommendation {
	out := map[string]RouteRecommendation{}
	for _, r := range res.Recommendations {
		out[r.Name] = r
	}
	return out
}

// Task text + paths + governing decision drive ranked, reasoned
// recommendations; identical inputs rank identically.
func TestRouteTaskPathsGoverning(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	d, err := svc.Decide(ctx, DecideInput{
		Title: "Unified auth", Rule: "one login; auth tokens are short-lived, security review required",
		Why: "one identity system", Actor: "agent:x", Authority: "agent",
		Layer: intPtr(1), AppliesTo: []string{"auth/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := svc.CreateTask(ctx, TaskInput{
		Title: "Fix failing auth login test", Body: "token refresh broken in auth/login.go",
	})
	if err != nil {
		t.Fatal(err)
	}
	in := RouteInput{TaskRef: task.ShortID, Paths: []string{"auth/login.go"}, Limit: 20}
	res, err := svc.Route(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	byName := routeNames(res)
	for _, want := range []string{"trace_rules", "trace_context", "trace_gate", "security-review", "test-and-build", "debugging", "trace_record"} {
		if _, ok := byName[want]; !ok {
			t.Fatalf("missing %s in %+v", want, res.Recommendations)
		}
	}
	if got := byName["test-and-build"].Command; got != "CGO_ENABLED=1 go test ./..." {
		t.Fatalf("test command = %q", got)
	}
	if len(res.Governing) != 1 || res.Governing[0] != d.ShortID {
		t.Fatalf("governing = %v want [%s]", res.Governing, d.ShortID)
	}
	sec := strings.Join(byName["security-review"].Reasons, "; ")
	if !strings.Contains(sec, "governing "+d.ShortID) {
		t.Fatalf("security reasons lack governing citation: %s", sec)
	}
	// Ranked descending, ranks sequential.
	for i, r := range res.Recommendations {
		if r.Rank != i+1 {
			t.Fatalf("rank %d at %d", r.Rank, i)
		}
		if i > 0 && res.Recommendations[i-1].Score < r.Score {
			t.Fatalf("not score-descending: %+v", res.Recommendations)
		}
		if len(r.Reasons) == 0 {
			t.Fatalf("%s has no reasons", r.Name)
		}
	}
	res2, err := svc.Route(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(res)
	b, _ := json.Marshal(res2)
	if string(a) != string(b) {
		t.Fatalf("routing not deterministic:\n%s\n%s", a, b)
	}
}

// Text-only routing, path extraction from text, validation.
func TestRouteTextOnlyAndValidation(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	res, err := svc.Route(ctx, RouteInput{Text: "search where sessions are handled in web/app.tsx and review the ui component", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	byName := routeNames(res)
	for _, want := range []string{"trace_search", "code-search", "frontend", "trace_review"} {
		if _, ok := byName[want]; !ok {
			t.Fatalf("missing %s in %+v", want, res.Recommendations)
		}
	}
	found := false
	for _, p := range res.Paths {
		if p == "web/app.tsx" {
			found = true
		}
	}
	if !found {
		t.Fatalf("path not extracted from text: %v", res.Paths)
	}
	if _, err := svc.Route(ctx, RouteInput{}); err == nil {
		t.Fatal("empty route input must error")
	}
	if _, err := svc.Route(ctx, RouteInput{Text: "x", Limit: 21}); err == nil {
		t.Fatal("limit >20 must error")
	}
	if _, err := svc.Route(ctx, RouteInput{TaskRef: "T999"}); err == nil {
		t.Fatal("unknown task must error")
	}
	// Whole-word keywords: "author" must not trigger auth routing.
	res, err = svc.Route(ctx, RouteInput{Text: "update the author page copy", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := routeNames(res)["security-review"]; ok {
		t.Fatalf("author triggered security-review: %+v", res.Recommendations)
	}
}

// Custom config routes fire on keywords/paths and merge with a
// same-named built-in.
func TestRouteCustomRoutes(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	custom := []config.Route{
		{Name: "payments-skill", Kind: "skill", When: []string{"checkout"}, Paths: []string{"billing/**"},
			Command: "run payments checklist", Reason: "payments are regulated", Priority: 10},
		{Name: "trace_gate", Kind: "tool", When: []string{"checkout"}, Reason: "team rule: gate checkout changes", Priority: 5},
		{Name: "never-fires", When: []string{"quantum"}},
	}
	res, err := svc.Route(ctx, RouteInput{
		Text: "fix checkout totals", Paths: []string{"billing/cart.go"},
		Custom: custom, Limit: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	byName := routeNames(res)
	pay, ok := byName["payments-skill"]
	if !ok || pay.Source != "custom" || pay.Command != "run payments checklist" {
		t.Fatalf("custom route: %+v", pay)
	}
	if !strings.Contains(strings.Join(pay.Reasons, ";"), "payments are regulated") {
		t.Fatalf("custom reason missing: %v", pay.Reasons)
	}
	gate := byName["trace_gate"]
	if gate.Source != "builtin+custom" {
		t.Fatalf("merged gate source = %q (%+v)", gate.Source, gate)
	}
	if _, ok := byName["never-fires"]; ok {
		t.Fatal("unmatched custom route recommended")
	}
}

// --record stores a route.recommended event on the task timeline;
// --record-decision also mints an agent decision. Unscoped record
// is refused.
func TestRouteRecord(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	task, err := svc.CreateTask(ctx, TaskInput{Title: "Refactor billing api endpoint"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.Route(ctx, RouteInput{
		TaskRef: task.ID, Paths: []string{"api/billing.go"},
		Record: true, RecordDecision: true, Actor: "agent:x", SessionID: "sess-route",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.RecordedEventID == "" || res.DecisionRef == "" {
		t.Fatalf("record refs missing: %+v", res)
	}
	events, err := svc.Timeline(ctx, TimelineInput{TaskID: task.ID, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range events {
		if ev.Type == "route.recommended" && strings.Contains(string(ev.Payload), "trace_rules") {
			found = true
		}
	}
	if !found {
		t.Fatalf("route.recommended not on timeline: %+v", events)
	}
	tree, err := svc.DecisionTree(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found = false
	var walk func(nodes []DecisionTreeNode)
	walk = func(nodes []DecisionTreeNode) {
		for _, n := range nodes {
			if strings.Contains(n.Decision.Title, "Tool routing") {
				found = true
			}
			walk(n.Children)
		}
	}
	walk(tree)
	if !found {
		t.Fatal("routing decision not in tree")
	}
	if _, err := svc.Route(ctx, RouteInput{Text: "fix bug", Record: true}); err == nil ||
		!strings.Contains(err.Error(), "--record needs") {
		t.Fatalf("unscoped record err = %v", err)
	}
	// Session-scoped record works without a task.
	res, err = svc.Route(ctx, RouteInput{Text: "fix bug", Record: true, SessionID: "sess-route"})
	if err != nil || res.RecordedEventID == "" {
		t.Fatalf("session record: %+v %v", res, err)
	}
}

// Task work_state shapes routing.
func TestRouteWorkState(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	task, err := svc.CreateTask(ctx, TaskInput{Title: "Ship the thing", WorkState: "AWAITING_REVIEW"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.Route(ctx, RouteInput{TaskRef: task.ID, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	rev, ok := routeNames(res)["trace_review"]
	if !ok || !strings.Contains(strings.Join(rev.Reasons, ";"), "AWAITING_REVIEW") {
		t.Fatalf("awaiting-review routing: %+v", res.Recommendations)
	}
}
