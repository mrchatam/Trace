package mcp_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	tracemcp "github.com/mrchatam/Trace/internal/mcp"
)

// toolListSchemas connects an in-memory client to the server and returns the
// advertised input schema per tool name, exactly as an agent would see it.
func toolListSchemas(t *testing.T) map[string]map[string]any {
	t.Helper()
	ctx := context.Background()
	srv := tracemcp.NewServer(tracemcp.Options{})
	ct, st := sdkmcp.NewInMemoryTransports()

	serverSession, err := srv.MCP().Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "probe", Version: "0"}, nil)
	clientSession, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clientSession.Close()
	defer serverSession.Close()

	res, err := clientSession.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	out := map[string]map[string]any{}
	for _, tool := range res.Tools {
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("marshal schema for %s: %v", tool.Name, err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("decode schema for %s: %v", tool.Name, err)
		}
		out[tool.Name] = m
	}
	return out
}

// TestToolSchemasCarryEnumsAndRanges is the #158 proof: the advertised schemas
// must carry real enum/range keywords, not only free-text descriptions.
func TestToolSchemasCarryEnumsAndRanges(t *testing.T) {
	schemas := toolListSchemas(t)
	if len(schemas) != 6 {
		t.Fatalf("want 6 tools, got %d", len(schemas))
	}

	enumCases := []struct {
		tool, prop string
		want       []string
	}{
		{"trace_gate", "for", []string{"edit", "done", "export"}},
		{"trace_why", "action", []string{"why", "impact", "stale", "search"}},
		{"trace_why", "matcher", []string{"and", "ops"}},
		{"trace_why", "kind", []string{"all", "decision", "task", "symbol"}},
		{"trace_decide", "action", []string{"decide", "supersede", "retire", "relayer", "reconfirm", "relate", "unrelate", "retype", "tree"}},
		{"trace_decide", "authority", []string{"user", "agent", "provisional"}},
		{"trace_propose", "action", []string{"propose", "accept", "reject"}},
		{"trace_timeline", "action", []string{"record", "list"}},
	}
	for _, tc := range enumCases {
		t.Run(tc.tool+"."+tc.prop, func(t *testing.T) {
			got := propSchema(t, schemas[tc.tool], tc.prop)
			rawEnum, ok := got["enum"].([]any)
			if !ok {
				t.Fatalf("%s.%s has no enum: %v", tc.tool, tc.prop, got)
			}
			for _, want := range tc.want {
				found := false
				for _, v := range rawEnum {
					if v == want {
						found = true
					}
				}
				if !found {
					t.Fatalf("%s.%s enum missing %q: %v", tc.tool, tc.prop, want, rawEnum)
				}
			}
		})
	}

	rangeCases := []struct {
		tool, prop string
		min, max   float64
	}{
		{"trace_why", "limit", 1, 64},
		{"trace_timeline", "limit", 1, 500},
		{"trace_decide", "confidence", 0, 1},
	}
	for _, tc := range rangeCases {
		t.Run(tc.tool+"."+tc.prop+" range", func(t *testing.T) {
			got := propSchema(t, schemas[tc.tool], tc.prop)
			if v, ok := got["minimum"].(float64); !ok || v != tc.min {
				t.Fatalf("%s.%s minimum = %v, want %v", tc.tool, tc.prop, got["minimum"], tc.min)
			}
			if v, ok := got["maximum"].(float64); !ok || v != tc.max {
				t.Fatalf("%s.%s maximum = %v, want %v", tc.tool, tc.prop, got["maximum"], tc.max)
			}
		})
	}
}

// TestToolDescriptionsCoverSchemaEnums is the #159 drift guard: every enum
// value in a tool's schema must appear in that tool's description.
func TestToolDescriptionsCoverSchemaEnums(t *testing.T) {
	schemas := toolListSchemas(t)
	descriptions := tracemcp.ToolDescriptions()

	for tool, schema := range schemas {
		desc, ok := descriptions[tool]
		if !ok {
			t.Fatalf("no generated description for %s", tool)
		}
		props, _ := schema["properties"].(map[string]any)
		for prop, raw := range props {
			p, _ := raw.(map[string]any)
			rawEnum, ok := p["enum"].([]any)
			if !ok {
				continue
			}
			for _, v := range rawEnum {
				s, ok := v.(string)
				if !ok || !strings.Contains(desc, s) {
					t.Fatalf("%s.%s enum value %v is missing from the description: %q", tool, prop, v, desc)
				}
			}
		}
	}
}

// TestServerExposesEveryToolDescription guards that the registry and the
// generated descriptions stay in lockstep.
func TestServerExposesEveryToolDescription(t *testing.T) {
	schemas := toolListSchemas(t)
	for _, name := range tracemcp.RegisteredToolNames() {
		if _, ok := schemas[name]; !ok {
			t.Fatalf("registered tool %q is not advertised", name)
		}
	}
	if len(tracemcp.ToolDescriptions()) != len(tracemcp.RegisteredToolNames()) {
		t.Fatal("description count must match the registered tool count")
	}
}

func propSchema(t *testing.T, schema map[string]any, prop string) map[string]any {
	t.Helper()
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema has no properties: %v", schema)
	}
	raw, ok := props[prop].(map[string]any)
	if !ok {
		t.Fatalf("schema has no property %q: %v", prop, props)
	}
	return raw
}
