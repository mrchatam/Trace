package mcp_test

import (
	"strings"
	"testing"

	tracemcp "github.com/mrchatam/Trace/internal/mcp"
)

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

	goalRes, _, err := tracemcp.CallAdd(srv, ctx, tracemcp.AddInput{Kind: "goal", Title: "Ship it"})
	if got := text(goalRes, err); !strings.Contains(got, `"short_id":"G1"`) {
		t.Fatalf("goal add: %s", got)
	}
	taskRes, _, err := tracemcp.CallAdd(srv, ctx, tracemcp.AddInput{Kind: "task", Title: "Wire it", GoalID: "G1"})
	if got := text(taskRes, err); !strings.Contains(got, `"short_id":"T1"`) {
		t.Fatalf("task add by G1: %s", got)
	}
	decRes, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "decide", Title: "Root rule", Rule: "always", Why: "w", Actor: "user",
	})
	if got := text(decRes, err); !strings.Contains(got, `"short_id":"D1"`) {
		t.Fatalf("decide: %s", got)
	}
	// parent + relations by short id / title
	childRes, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "decide", Title: "Child rule", Rule: "sometimes", Why: "w", Actor: "agent",
		ParentID:  "D1",
		Relations: []tracemcp.RelationInput{{Kind: "depends_on", ToID: "Root rule"}},
	})
	if got := text(childRes, err); !strings.Contains(got, `"short_id":"D2"`) {
		t.Fatalf("child decide: %s", got)
	}
	linkRes, _, err := tracemcp.CallLink(srv, ctx, tracemcp.LinkInput{Rel: "decision-task", From: "D1", To: "T1"})
	_ = text(linkRes, err)
	rulesRes, _, err := tracemcp.CallRules(srv, ctx, tracemcp.RulesInput{TaskID: "T1"})
	if got := text(rulesRes, err); !strings.Contains(got, `"short_id":"D1"`) {
		t.Fatalf("rules by T1: %s", got)
	}
	gateRes, _, err := tracemcp.CallGate(srv, ctx, tracemcp.GateInput{TaskID: "Wire it", For: "edit"})
	_ = text(gateRes, err)
	ctxRes, _, err := tracemcp.CallContext(srv, ctx, tracemcp.ContextInput{TaskID: "T1"})
	_ = text(ctxRes, err)
	whyRes, _, err := tracemcp.CallWhy(srv, ctx, tracemcp.WhyInput{EntityType: "decision", ID: "D1"})
	_ = text(whyRes, err)
	tasksRes, _, err := tracemcp.CallTasks(srv, ctx, tracemcp.TasksInput{GoalID: "G1"})
	if got := text(tasksRes, err); !strings.Contains(got, `"short_id":"T1"`) {
		t.Fatalf("tasks by G1: %s", got)
	}
	recRes, _, err := tracemcp.CallRecord(srv, ctx, tracemcp.RecordInput{Type: "agent.note", TaskID: "T1", Summary: "hi"})
	_ = text(recRes, err)
	tlRes, _, err := tracemcp.CallTimeline(srv, ctx, tracemcp.TimelineInput{TaskID: "T1"})
	_ = text(tlRes, err)
	revRes, _, err := tracemcp.CallReview(srv, ctx, tracemcp.ReviewInput{Action: "create", Title: "Check", TaskID: "T1"})
	_ = text(revRes, err)
	revSet, _, err := tracemcp.CallReview(srv, ctx, tracemcp.ReviewInput{
		Action: "set", ID: "Check", Result: "PASS", Reason: "ok",
	})
	_ = text(revSet, err)
	impactRes, _, err := tracemcp.CallImpact(srv, ctx, tracemcp.ImpactInput{Action: "report", Decision: "D1"})
	if got := text(impactRes, err); !strings.Contains(got, `"short_id":"D1"`) {
		t.Fatalf("impact report by D1: %s", got)
	}
	transRes, _, err := tracemcp.CallTransition(srv, ctx, tracemcp.TransitionInput{
		TaskID: "T1", ToState: "IN_PROGRESS", Reason: "start",
	})
	_ = text(transRes, err)
	// propose by short id, accept by title
	propRes, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "propose", DecisionID: "D1", Title: "Root rule v2", Rule: "always v2", Why: "change", Actor: "agent",
	})
	_ = text(propRes, err)
	accRes, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "accept", DecisionID: "Root rule v2", Actor: "user",
	})
	_ = text(accRes, err)
	// Ambiguous title lists candidates.
	if _, _, err := tracemcp.CallAdd(srv, ctx, tracemcp.AddInput{Kind: "task", Title: "Wire it"}); err != nil {
		t.Fatal(err)
	}
	_, _, err = tracemcp.CallTransition(srv, ctx, tracemcp.TransitionInput{
		TaskID: "Wire it", ToState: "BLOCKED", Reason: "x",
	})
	if err == nil || !strings.Contains(err.Error(), "ambiguous") || !strings.Contains(err.Error(), "T1") {
		t.Fatalf("ambiguous: %v", err)
	}
	// Unknown ref errors clearly.
	_, _, err = tracemcp.CallRules(srv, ctx, tracemcp.RulesInput{TaskID: "T99"})
	if err == nil || !strings.Contains(err.Error(), "unknown task reference") {
		t.Fatalf("unknown: %v", err)
	}
}
