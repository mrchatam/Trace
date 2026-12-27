package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// #28-31 CLI: rules --budget trims, explains dropped, signals sufficiency.
func TestRulesBudgetCLI(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init: %d", code)
	}
	decide := func(args ...string) {
		t.Helper()
		out := captureStdout(t, func() int { return run(append([]string{"-C", dir, "decide"}, args...)) })
		if !strings.Contains(out, "D") {
			t.Fatalf("decide %v: %s", args, out)
		}
	}
	decide("Core", "--rule", "skeleton first", "--why", "shape", "--by", "user", "--applies-to", "**")
	decide("Vague style", "--rule", strings.Repeat("prefer tidy code everywhere. ", 10),
		"--why", "tidiness", "--by", "agent:a", "--authority", "agent", "--layer", "5", "--applies-to", "**")

	out := captureStdout(t, func() int {
		return run([]string{"-C", dir, "rules", "--for", "auth/session.go", "--budget", "10", "--json"})
	})
	var res struct {
		RulesResult struct {
			Rules []struct {
				Title string `json:"title"`
			} `json:"rules"`
			Dropped []struct {
				Title  string  `json:"title"`
				Score  float64 `json:"score"`
				Reason string  `json:"reason"`
			} `json:"dropped"`
			Sufficiency string `json:"sufficiency"`
			BudgetChars int    `json:"budget_chars"`
		} `json:"rules_result"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &res); err != nil {
		t.Fatalf("rules json: %v %s", err, out)
	}
	rr := res.RulesResult
	if len(rr.Rules) != 1 || rr.Rules[0].Title != "Core" {
		t.Fatalf("core must be kept: %s", out)
	}
	if len(rr.Dropped) != 1 || rr.Dropped[0].Title != "Vague style" || rr.Dropped[0].Score <= 0 || rr.Dropped[0].Reason == "" {
		t.Fatalf("dropped explanation: %s", out)
	}
	if rr.Sufficiency != "over_budget_core" || rr.BudgetChars != 10 {
		t.Fatalf("sufficiency/budget: %s", out)
	}

	// Token suffix: 100000t is generous -> full packet, human output.
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "rules", "--for", "auth/session.go", "--budget", "100000t"})
	})
	if !strings.Contains(out, "sufficiency=full") || !strings.Contains(out, "Vague style") {
		t.Fatalf("token budget human output: %s", out)
	}
	// Invalid budgets are usage errors; --core + --budget rejected.
	if code := run([]string{"-C", dir, "rules", "--for", "auth/session.go", "--budget", "0"}); code != exitUsage {
		t.Fatalf("budget 0 code=%d want usage", code)
	}
	if code := run([]string{"-C", dir, "rules", "--core", "--budget", "100"}); code != exitUsage {
		t.Fatalf("core+budget code=%d want usage", code)
	}
	if n, err := parseRulesBudget("500t"); err != nil || n != 2000 {
		t.Fatalf("parseRulesBudget 500t = %d, %v", n, err)
	}
}
