package mcp_test

import (
	"context"
	"strings"
	"testing"

	tracemcp "github.com/mrchatam/Trace/internal/mcp"
	"github.com/mrchatam/Trace/internal/store"
)

// #28-31 MCP: trace_rules budget/budget_tokens trim + explain + signal.
func TestMCPRulesBudget(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	srv := tracemcp.NewServer(tracemcp.Options{ProjectRoot: dir})
	ctx := context.Background()
	layer5 := 5.0
	for _, in := range []tracemcp.DecideInput{
		{Action: "decide", Title: "Core", Rule: "skeleton first", Why: "shape", Actor: "user:ali", AppliesTo: []string{"**"}},
		{Action: "decide", Title: "Vague style", Rule: strings.Repeat("prefer tidy code everywhere. ", 10), Why: "tidiness",
			Actor: "agent:a", Authority: "agent", Layer: &layer5, AppliesTo: []string{"**"}},
	} {
		if _, _, err := tracemcp.CallDecide(srv, ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	tiny := 10
	res, _, err := tracemcp.CallRules(srv, ctx, tracemcp.RulesInput{Path: "auth/session.go", Budget: &tiny})
	if err != nil {
		t.Fatal(err)
	}
	text := mustText(t, res)
	for _, want := range []string{`"dropped"`, "Vague style", `"score"`, `"sufficiency":"over_budget_core"`, "skeleton first"} {
		if !strings.Contains(text, want) {
			t.Fatalf("budgeted rules missing %q: %s", want, text)
		}
	}
	// budget_tokens alternative; both together is an error.
	big := 100000
	res, _, err = tracemcp.CallRules(srv, ctx, tracemcp.RulesInput{Path: "auth/session.go", BudgetTokens: &big})
	if err != nil {
		t.Fatal(err)
	}
	if text = mustText(t, res); !strings.Contains(text, `"sufficiency":"full"`) {
		t.Fatalf("budget_tokens full packet: %s", text)
	}
	if _, _, err := tracemcp.CallRules(srv, ctx, tracemcp.RulesInput{Path: "auth/session.go", Budget: &tiny, BudgetTokens: &big}); err == nil {
		t.Fatal("budget + budget_tokens must error")
	}
}
