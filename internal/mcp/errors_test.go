package mcp_test

import (
	"strings"
	"testing"

	tracemcp "github.com/mrchatam/Trace/internal/mcp"
)

// TestToolErrorsNeverLeakDriverText sweeps the slim 6-tool surface
// (#155 class): missing entities name the tool, never SQLite text.
func TestToolErrorsNeverLeakDriverText(t *testing.T) {
	dir, ctx := writeFixture(t)
	srv := addServer(t, dir)
	const missing = "00000000-0000-0000-0000-0000000000cd"

	cases := []struct {
		name string
		call func() error
	}{
		{"trace_why", func() error {
			_, _, err := tracemcp.CallWhy(srv, ctx, tracemcp.WhyInput{EntityType: "task", ID: missing})
			return err
		}},
		{"trace_why", func() error {
			_, _, err := tracemcp.CallWhy(srv, ctx, tracemcp.WhyInput{Action: "impact", ID: missing})
			return err
		}},
		{"trace_decide", func() error {
			_, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
				Action: "reconfirm", DecisionID: missing, Actor: "agent:x",
			})
			return err
		}},
		{"trace_propose", func() error {
			_, _, err := tracemcp.CallPropose(srv, ctx, tracemcp.ProposeInput{
				Action: "accept", DecisionID: missing, Actor: "agent:x",
			})
			return err
		}},
		{"trace_rules", func() error {
			_, _, err := tracemcp.CallRules(srv, ctx, tracemcp.RulesInput{TaskID: missing})
			return err
		}},
		// trace_gate on a missing task returns an allowed:false
		// verdict, not an error — covered by TestMCPGate.
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			if err == nil {
				t.Fatal("want an error for a missing entity")
			}
			assertNoDriverText(t, tc.name, err)
			if !strings.Contains(err.Error(), tc.name) {
				t.Fatalf("error must name the tool, got %v", err)
			}
		})
	}
}

// assertNoDriverText fails when raw SQLite text leaks into a
// user-facing error.
func assertNoDriverText(t *testing.T, label string, err error) {
	t.Helper()
	if err == nil {
		return
	}
	for _, leak := range []string{"sql: no rows", "no rows in result set", "sql.ErrNoRows"} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("%s leaked driver text %q: %v", label, leak, err)
		}
	}
}
