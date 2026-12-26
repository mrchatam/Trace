package mcp

import (
	"context"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Test seams: export tool handlers for mcp_test without widening the public API
// beyond what VERIFY needs.

func CallWhy(s *Server, ctx context.Context, in WhyInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolWhy(ctx, nil, in)
}

func CallContext(s *Server, ctx context.Context, in ContextInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolContext(ctx, nil, in)
}

func CallAdd(s *Server, ctx context.Context, in AddInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolAdd(ctx, nil, in)
}

func CallLink(s *Server, ctx context.Context, in LinkInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolLink(ctx, nil, in)
}

func CallTransition(s *Server, ctx context.Context, in TransitionInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolTransition(ctx, nil, in)
}

func CallReview(s *Server, ctx context.Context, in ReviewInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolReview(ctx, nil, in)
}

func CallTasks(s *Server, ctx context.Context, in TasksInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolTasks(ctx, nil, in)
}

func CallVersion(s *Server, ctx context.Context, in VersionInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolVersion(ctx, nil, in)
}

func CallImpact(s *Server, ctx context.Context, in ImpactInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolImpact(ctx, nil, in)
}

func CallSearch(s *Server, ctx context.Context, in SearchInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolSearch(ctx, nil, in)
}

func CallGate(s *Server, ctx context.Context, in GateInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolGate(ctx, nil, in)
}

func CallDecide(s *Server, ctx context.Context, in DecideInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolDecide(ctx, nil, in)
}

func CallRules(s *Server, ctx context.Context, in RulesInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolRules(ctx, nil, in)
}

func CallExplore(s *Server, ctx context.Context, in ExploreInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolExplore(ctx, nil, in)
}

// ResultText extracts the first text content block (test helper).
func ResultText(t testing.TB, res any) string {
	t.Helper()
	r, ok := res.(*sdkmcp.CallToolResult)
	if !ok || r == nil {
		t.Fatalf("expected *CallToolResult, got %T", res)
	}
	if len(r.Content) == 0 {
		t.Fatal("empty content")
	}
	tc, ok := r.Content[0].(*sdkmcp.TextContent)
	if !ok {
		t.Fatalf("expected TextContent, got %T", r.Content[0])
	}
	return tc.Text
}

func TraceAddDescriptionForTest() string {
	return descAdd
}

// ToolDescriptions exposes the generated descriptions so the drift guard can
// assert every schema enum value appears in its tool's description (#159).
func ToolDescriptions() map[string]string {
	return map[string]string{
		"trace_why":        descWhy,
		"trace_context":    descContext,
		"trace_add":        descAdd,
		"trace_link":       descLink,
		"trace_transition": descTransition,
		"trace_review":     descReview,
		"trace_tasks":      descTasks,
		"trace_impact":     descImpact,
		"trace_version":    descVersion,
		"trace_search":     descSearch,
		"trace_gate":       descGate,
		"trace_explore":    descExplore,
		"trace_record":     descRecord,
		"trace_decide":     descDecide,
		"trace_rules":      descRules,
		"trace_timeline":   descTimeline,
	}
}

func CallRecord(s *Server, ctx context.Context, in RecordInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolRecord(ctx, nil, in)
}

func CallTimeline(s *Server, ctx context.Context, in TimelineInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolTimeline(ctx, nil, in)
}
