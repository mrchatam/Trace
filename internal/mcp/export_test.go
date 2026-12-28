package mcp

import (
	"context"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Test seams: export tool handlers for mcp_test without widening
// the public API beyond what VERIFY needs (Phase 4: 6 tools).

func CallRules(s *Server, ctx context.Context, in RulesInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolRules(ctx, nil, in)
}

func CallDecide(s *Server, ctx context.Context, in DecideInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolDecide(ctx, nil, in)
}

func CallPropose(s *Server, ctx context.Context, in ProposeInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolPropose(ctx, nil, in)
}

func CallGate(s *Server, ctx context.Context, in GateInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolGate(ctx, nil, in)
}

func CallWhy(s *Server, ctx context.Context, in WhyInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolWhy(ctx, nil, in)
}

func CallTimeline(s *Server, ctx context.Context, in TimelineInput) (*sdkmcp.CallToolResult, any, error) {
	return s.toolTimeline(ctx, nil, in)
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

// ToolDescriptions exposes the generated descriptions so the drift
// guard can assert every schema enum value appears in its tool's
// description (#159) and the token budget holds (Phase 4).
func ToolDescriptions() map[string]string {
	return toolDescriptions()
}
