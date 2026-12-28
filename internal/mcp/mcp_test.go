package mcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"go/build"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/domain"
	tracemcp "github.com/mrchatam/Trace/internal/mcp"
	"github.com/mrchatam/Trace/internal/retrieval"
	"github.com/mrchatam/Trace/internal/store"
)

// Phase 4 slim surface: exactly 6 tools, in registration order.
func TestToolNamesRegistered(t *testing.T) {
	names := tracemcp.RegisteredToolNames()
	want := []string{
		"trace_rules", "trace_decide", "trace_propose",
		"trace_gate", "trace_why", "trace_timeline",
	}
	if len(names) != len(want) {
		t.Fatalf("want %d tools, got %d: %v", len(want), len(names), names)
	}
	for i, n := range want {
		if names[i] != n {
			t.Fatalf("tool[%d]=%q want %q", i, names[i], n)
		}
	}
	removed := map[string]bool{
		"trace_context": true, "trace_add": true, "trace_link": true,
		"trace_transition": true, "trace_review": true, "trace_tasks": true,
		"trace_impact": true, "trace_version": true, "trace_search": true,
		"trace_record": true, "trace_explore": true, "trace_plan": true,
		"trace_loop": true, "trace_index": true, "trace_install": true,
	}
	for _, n := range names {
		if removed[n] {
			t.Fatalf("removed tool registered: %s", n)
		}
	}
}

func TestServerInstructionsSlimLoop(t *testing.T) {
	instr := tracemcp.ServerInstructions()
	for _, want := range []string{
		"trace_rules", "trace_gate", "trace_decide", "trace_propose",
		"trace_timeline", "trace_why", "needs_review", "never auto-signs",
		"stale",
	} {
		if !strings.Contains(instr, want) {
			t.Fatalf("instructions missing %q", want)
		}
	}
	for _, gone := range []string{"trace_tasks", "trace_context", "trace_review", "trace_record", "9/15"} {
		if strings.Contains(instr, gone) {
			t.Fatalf("instructions still reference removed surface %q", gone)
		}
	}
}

func TestTraceWhyCallsLibrary(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := domain.New(st)
	ctx := context.Background()
	g, err := svc.CreateGoal(ctx, domain.GoalInput{Title: "G"})
	if err != nil {
		t.Fatal(err)
	}
	task, err := svc.CreateTask(ctx, domain.TaskInput{Title: "T", GoalID: &g.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.LinkGoalTask(ctx, g.ID, task.ID, domain.LinkMeta{}); err != nil {
		t.Fatal(err)
	}
	libWhy, err := retrieval.New(st).Why(ctx, domain.EntityTask, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	srv := tracemcp.NewServer(tracemcp.Options{ProjectRoot: dir})
	res, _, err := tracemcp.CallWhy(srv, ctx, tracemcp.WhyInput{EntityType: domain.EntityTask, ID: task.ID})
	if err != nil {
		t.Fatalf("trace_why: %v", err)
	}
	var mcpWhy retrieval.WhyResult
	if err := json.Unmarshal([]byte(mustText(t, res)), &mcpWhy); err != nil {
		t.Fatal(err)
	}
	if mcpWhy.SeedID != libWhy.SeedID || len(mcpWhy.Steps) == 0 {
		t.Fatalf("why mismatch: mcp=%+v lib=%+v", mcpWhy, libWhy)
	}
}

func TestMCPGateTaskAndPathOnly(t *testing.T) {
	dir, ctx := writeFixture(t)
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	task, err := domain.New(st).CreateTask(ctx, domain.TaskInput{Title: "gate task"})
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	srv := addServer(t, dir)

	for name, in := range map[string]tracemcp.GateInput{
		"task":      {TaskID: task.ID, For: "edit", Paths: []string{"main.go"}},
		"path-only": {For: "edit", Paths: []string{"main.go"}},
		"done-path": {For: "done", Paths: []string{"main.go"}},
	} {
		res, _, err := tracemcp.CallGate(srv, ctx, in)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(mustText(t, res)), &got); err != nil {
			t.Fatal(err)
		}
		if got["allowed"] != true {
			t.Fatalf("%s gate verdict: %v", name, got)
		}
	}
	// Missing task is a violation verdict, not a tool error.
	res, _, err := tracemcp.CallGate(srv, ctx, tracemcp.GateInput{TaskID: "nope", For: "edit"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(mustText(t, res)), &got); err != nil {
		t.Fatal(err)
	}
	if got["allowed"] != false {
		t.Fatalf("missing task must not be allowed: %v", got)
	}
	// Neither task nor paths is a usage error.
	if _, _, err := tracemcp.CallGate(srv, ctx, tracemcp.GateInput{For: "edit"}); err == nil {
		t.Fatal("gate with no task/paths must error")
	}
}

func TestMCPDecideProposeRules(t *testing.T) {
	dir, ctx := writeFixture(t)
	srv := addServer(t, dir)
	res, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "decide", Title: "Unified auth", Rule: "one login for all roles",
		Why: "avoid split signup", Actor: "user", AppliesTo: []string{"auth/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if text := mustText(t, res); !strings.Contains(text, `"lifecycle":"accepted"`) {
		t.Fatalf("decide: %s", text)
	}
	res, _, err = tracemcp.CallRules(srv, ctx, tracemcp.RulesInput{Path: "auth/login.go"})
	if err != nil {
		t.Fatal(err)
	}
	if text := mustText(t, res); !strings.Contains(text, "Unified auth") {
		t.Fatalf("rules: %s", text)
	}
	// Agent proposes a change; current rule still binds; user accepts.
	res, _, err = tracemcp.CallPropose(srv, ctx, tracemcp.ProposeInput{
		Action: "propose", DecisionID: "D1", Title: "Unified auth v2",
		Rule: "one login + SSO", Why: "enterprise", Actor: "agent:x",
	})
	if err != nil {
		t.Fatal(err)
	}
	if text := mustText(t, res); !strings.Contains(text, `"lifecycle":"proposed"`) {
		t.Fatalf("propose: %s", text)
	}
	res, _, err = tracemcp.CallPropose(srv, ctx, tracemcp.ProposeInput{
		Action: "accept", DecisionID: "Unified auth v2", Actor: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	if text := mustText(t, res); !strings.Contains(text, `"lifecycle":"accepted"`) {
		t.Fatalf("accept: %s", text)
	}
	// Tree lists decisions.
	res, _, err = tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{Action: "tree"})
	if err != nil {
		t.Fatal(err)
	}
	if text := mustText(t, res); !strings.Contains(text, "Unified auth") {
		t.Fatalf("tree: %s", text)
	}
}

func TestMCPWhySearchImpactTimeline(t *testing.T) {
	dir, ctx := writeFixture(t)
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := domain.New(st)
	task, err := svc.CreateTask(ctx, domain.TaskInput{Title: "MCP search task zephyrmcpsearch"})
	if err != nil {
		t.Fatal(err)
	}
	dec, err := svc.CreateDecision(ctx, domain.DecisionInput{Title: "break API"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddImpactFinding(ctx, dec.ID, domain.ImpactFindingInput{
		ImpactClass: domain.ImpactClassDestructive,
		Kind:        domain.FindingKindWorkAtRisk,
		Body:        "callers break",
	}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	srv := addServer(t, dir)

	res, _, err := tracemcp.CallWhy(srv, ctx, tracemcp.WhyInput{Action: "search", Query: "zephyrmcpsearch"})
	if err != nil {
		t.Fatal(err)
	}
	var resp struct {
		OK    bool            `json:"ok"`
		Hits  []retrieval.Hit `json:"hits"`
		Count int             `json:"count"`
	}
	if err := json.Unmarshal([]byte(mustText(t, res)), &resp); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range resp.Hits {
		if h.EntityType == "task" && h.EntityID == task.ID {
			found = true
		}
	}
	if !resp.OK || !found {
		t.Fatalf("search hits: %+v", resp)
	}

	res, _, err = tracemcp.CallWhy(srv, ctx, tracemcp.WhyInput{Action: "impact", ID: dec.ID})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(mustText(t, res)), &m); err != nil {
		t.Fatal(err)
	}
	if m["overall_class"] != "DESTRUCTIVE" {
		t.Fatalf("overall_class: %v", m["overall_class"])
	}

	if _, _, err := tracemcp.CallTimeline(srv, ctx, tracemcp.TimelineInput{
		Action: "record", Type: "agent.note", Summary: "hello timeline",
	}); err != nil {
		t.Fatal(err)
	}
	res, _, err = tracemcp.CallTimeline(srv, ctx, tracemcp.TimelineInput{Action: "list"})
	if err != nil {
		t.Fatal(err)
	}
	if text := mustText(t, res); !strings.Contains(text, "hello timeline") {
		t.Fatalf("timeline list: %s", text)
	}
}

func TestMCPVirginProjectDoesNotMkdir(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	srv := tracemcp.NewServer(tracemcp.Options{ProjectRoot: dir})
	_, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "decide", Title: "G", Rule: "r", Why: "w", Actor: "agent:x",
	})
	mustNotInitialized(t, err)
	assertNoTraceDir(t, dir)

	bound := t.TempDir()
	st, err := store.Open(bound)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	virgin := t.TempDir()
	srv = tracemcp.NewServer(tracemcp.Options{ProjectRoot: bound})
	_, _, err = tracemcp.CallRules(srv, ctx, tracemcp.RulesInput{Project: virgin, Core: true})
	mustNotInitialized(t, err)
	assertNoTraceDir(t, virgin)
}

func TestMCPInitializedOtherRootIsolated(t *testing.T) {
	ctx := context.Background()
	rootA, rootB := t.TempDir(), t.TempDir()
	for _, root := range []string{rootA, rootB} {
		st, err := store.Open(root)
		if err != nil {
			t.Fatal(err)
		}
		st.Close()
	}
	srv := tracemcp.NewServer(tracemcp.Options{ProjectRoot: rootA})
	res, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Project: rootB, Action: "decide", Title: "from B", Rule: "r", Why: "w",
		Actor: "agent:x", Authority: "agent",
	})
	if err != nil {
		t.Fatalf("decide on initialized B should succeed: %v", err)
	}
	if text := mustText(t, res); !strings.Contains(text, "from B") {
		t.Fatalf("decide B: %s", text)
	}
	// A does not see B's decision.
	res, _, err = tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{Action: "tree"})
	if err != nil {
		t.Fatal(err)
	}
	if text := mustText(t, res); strings.Contains(text, "from B") {
		t.Fatalf("root A leaked B decision: %s", text)
	}
}

func TestImportBoundaryNoLibraryImportsMCP(t *testing.T) {
	root := moduleRoot(t)
	forbiddenImporters := []string{
		"github.com/mrchatam/Trace/internal/store",
		"github.com/mrchatam/Trace/internal/vcs",
		"github.com/mrchatam/Trace/internal/gitcli",
		"github.com/mrchatam/Trace/internal/domain",
		"github.com/mrchatam/Trace/internal/retrieval",
		"github.com/mrchatam/Trace/internal/compiler",
		"github.com/mrchatam/Trace/cmd/trace",
	}
	mcpImport := "github.com/mrchatam/Trace/internal/mcp"
	mcpCmd := "github.com/mrchatam/Trace/cmd/trace-mcp"
	for _, pkgPath := range forbiddenImporters {
		dir := filepath.Join(root, strings.TrimPrefix(pkgPath, "github.com/mrchatam/Trace/"))
		pkgs, err := build.ImportDir(dir, 0)
		if err != nil {
			t.Fatalf("import %s: %v", pkgPath, err)
		}
		for _, imp := range append(pkgs.Imports, pkgs.TestImports...) {
			if imp == mcpImport || imp == mcpCmd || strings.HasPrefix(imp, mcpImport+"/") {
				t.Fatalf("%s must not import %s (G19)", pkgPath, imp)
			}
		}
	}
}

func mustNotInitialized(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected not-initialized error")
	}
	if !errors.Is(err, store.ErrNotInitialized) && !strings.Contains(err.Error(), "not initialized") {
		t.Fatalf("want ErrNotInitialized, got %v", err)
	}
}

func assertNoTraceDir(t *testing.T, root string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, ".trace")); !os.IsNotExist(err) {
		t.Fatalf(".trace must not be created in virgin project, stat err=%v", err)
	}
}

func mustText(t *testing.T, res any) string {
	t.Helper()
	return tracemcp.ResultText(t, res)
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above cwd")
		}
		dir = parent
	}
}
