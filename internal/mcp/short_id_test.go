package mcp_test

import (
	"strings"
	"testing"

	tracemcp "github.com/mrchatam/Trace/internal/mcp"
)

// Short-id refs work across the slim 6-tool surface (Phase 4).
func TestMCPShortIDsSmoke(t *testing.T) {
	dir, ctx := writeFixture(t)
	srv := addServer(t, dir)
	text := func(res any, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return tracemcp.ResultText(t, res)
	}

	decRes, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "decide", Title: "Root rule", Rule: "always", Why: "w", Actor: "user",
		AppliesTo: []string{"auth/**"},
	})
	if got := text(decRes, err); !strings.Contains(got, `"short_id":"D1"`) {
		t.Fatalf("decide: %s", got)
	}
	childRes, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "decide", Title: "Child rule", Rule: "sometimes", Why: "w", Actor: "agent",
		ParentID:  "D1",
		Relations: []tracemcp.RelationInput{{Kind: "depends_on", ToID: "Root rule"}},
	})
	if got := text(childRes, err); !strings.Contains(got, `"short_id":"D2"`) {
		t.Fatalf("child decide: %s", got)
	}
	rulesRes, _, err := tracemcp.CallRules(srv, ctx, tracemcp.RulesInput{Path: "auth/login.go"})
	if got := text(rulesRes, err); !strings.Contains(got, `"short_id":"D1"`) {
		t.Fatalf("rules by path: %s", got)
	}
	gateRes, _, err := tracemcp.CallGate(srv, ctx, tracemcp.GateInput{For: "edit", Paths: []string{"auth/login.go"}})
	_ = text(gateRes, err)
	whyRes, _, err := tracemcp.CallWhy(srv, ctx, tracemcp.WhyInput{EntityType: "decision", ID: "D1"})
	_ = text(whyRes, err)
	impactRes, _, err := tracemcp.CallWhy(srv, ctx, tracemcp.WhyInput{Action: "impact", ID: "D1"})
	if got := text(impactRes, err); !strings.Contains(got, `"short_id":"D1"`) {
		t.Fatalf("impact by D1: %s", got)
	}
	recRes, _, err := tracemcp.CallTimeline(srv, ctx, tracemcp.TimelineInput{
		Action: "record", Type: "agent.note", Summary: "hi",
	})
	_ = text(recRes, err)
	tlRes, _, err := tracemcp.CallTimeline(srv, ctx, tracemcp.TimelineInput{Action: "list"})
	_ = text(tlRes, err)
	// propose by short id, accept by title
	propRes, _, err := tracemcp.CallPropose(srv, ctx, tracemcp.ProposeInput{
		Action: "propose", DecisionID: "D1", Title: "Root rule v2", Rule: "always v2", Why: "change", Actor: "agent",
	})
	_ = text(propRes, err)
	accRes, _, err := tracemcp.CallPropose(srv, ctx, tracemcp.ProposeInput{
		Action: "accept", DecisionID: "Root rule v2", Actor: "user",
	})
	_ = text(accRes, err)
	// Unknown ref errors clearly.
	_, _, err = tracemcp.CallRules(srv, ctx, tracemcp.RulesInput{TaskID: "T99"})
	if err == nil || !strings.Contains(err.Error(), "unknown task reference") {
		t.Fatalf("unknown: %v", err)
	}
}
