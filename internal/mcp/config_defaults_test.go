package mcp_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tracemcp "github.com/mrchatam/Trace/internal/mcp"
)

// MCP decide/timeline-record take .trace/config.json defaults for
// omitted actor/authority/applies_to; explicit fields win; invalid
// config is an error, never silently ignored.
func TestMCPConfigDefaults(t *testing.T) {
	dir, ctx := writeFixture(t)
	srv := addServer(t, dir)
	cfgPath := filepath.Join(dir, ".trace", "config.json")
	if err := os.WriteFile(cfgPath, []byte(
		`{"actor":"agent:claude","default_authority":"agent","default_applies_to":["cmd/**"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	res, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "decide", Title: "MCP defaulted", Rule: "r", Why: "w",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := tracemcp.ResultText(t, res)
	for _, want := range []string{`"decided_by":"agent:claude"`, `"change_authority":"agent"`, `"cmd/**"`, `"lifecycle":"accepted"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("decide defaults missing %s: %s", want, got)
		}
	}
	res, _, err = tracemcp.CallTimeline(srv, ctx, tracemcp.TimelineInput{
		Action: "record", Type: "agent.note", SessionID: "s1", Summary: "hi",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := tracemcp.ResultText(t, res); !strings.Contains(got, "agent:claude") {
		t.Fatalf("record defaults: %s", got)
	}
	// Invalid config errors naming the field.
	if err := os.WriteFile(cfgPath, []byte(`{"default_authority":"root"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "decide", Title: "Nope", Rule: "r",
	}); err == nil || !strings.Contains(err.Error(), "default_authority") {
		t.Fatalf("invalid config decide err = %v", err)
	}
}
