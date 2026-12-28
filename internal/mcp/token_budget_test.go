package mcp_test

import (
	"testing"

	tracemcp "github.com/mrchatam/Trace/internal/mcp"
)

// TestMCPProseTokenBudget is the Phase 4 slim-surface lock: total
// prose an agent pays for on connect — tool descriptions + server
// instructions + every schema property description — stays under
// 7,500 chars (~1,875 tokens at 4 chars/token; target <1,800).
// The 15-tool surface measured ~17,900 chars by the same count.
func TestMCPProseTokenBudget(t *testing.T) {
	schemas := toolListSchemas(t)
	if len(schemas) != 6 {
		t.Fatalf("want 6 tools, got %d", len(schemas))
	}
	total := len(tracemcp.ServerInstructions())
	for name, desc := range tracemcp.ToolDescriptions() {
		total += len(desc)
		_ = name
	}
	fields := 0
	for _, schema := range schemas {
		props, _ := schema["properties"].(map[string]any)
		for _, raw := range props {
			fields++
			p, _ := raw.(map[string]any)
			if d, ok := p["description"].(string); ok {
				total += len(d)
			}
			// Nested object properties (relations items) count too.
			if items, ok := p["items"].(map[string]any); ok {
				if iprops, ok := items["properties"].(map[string]any); ok {
					for _, iraw := range iprops {
						fields++
						ip, _ := iraw.(map[string]any)
						if d, ok := ip["description"].(string); ok {
							total += len(d)
						}
					}
				}
			}
		}
	}
	t.Logf("MCP prose: %d chars (~%d tokens), %d input fields, 6 tools", total, total/4, fields)
	if total >= 7500 {
		t.Fatalf("MCP prose %d chars exceeds 7,500-char budget", total)
	}
}
