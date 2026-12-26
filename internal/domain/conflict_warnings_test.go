package domain

import (
	"context"
	"strings"
	"testing"
)

func TestScopesOverlap(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"**", "cmd/**", true},
		{"cmd/**", "cmd/trace/**", true},
		{"auth/**", "app/**/signup*", false},
		{"api/*", "api/list*", true},
		{"*.go", "cmd/*.go", true},
		{"internal/domain/**", "internal/store/**", false},
		{"cmd/**", "internal/**", false},
		{"AGENTS.md", "cmd/**", false},
	}
	for _, c := range cases {
		if got := ScopesOverlap(c.a, c.b); got != c.want {
			t.Errorf("ScopesOverlap(%q,%q)=%v want %v", c.a, c.b, got, c.want)
		}
	}
}

// Same-layer overlapping accepted decisions with no relation warn on
// decide + rules; recording a relation silences it; different
// layers and ancestor pairs never warn.
func TestConflictWarnings(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	a, err := svc.Decide(ctx, DecideInput{
		Title: "API envelope", Rule: "wrap lists", Actor: "agent:x", Authority: "agent",
		Layer: intPtr(1), AppliesTo: []string{"api/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Warnings) != 0 {
		t.Fatalf("first decision warnings=%v", a.Warnings)
	}
	b, err := svc.Decide(ctx, DecideInput{
		Title: "API raw arrays", Rule: "return bare arrays", Actor: "agent:x", Authority: "agent",
		Layer: intPtr(1), AppliesTo: []string{"api/handlers/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Warnings) != 1 || !strings.Contains(b.Warnings[0], "possible conflict") {
		t.Fatalf("decide warnings=%v want one possible-conflict", b.Warnings)
	}
	res, err := svc.RulesFor(ctx, "api/handlers/list.go", "")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range res.Warnings {
		if strings.Contains(w, "possible conflict") {
			found = true
		}
	}
	if !found {
		t.Fatalf("rules warnings=%v want possible conflict", res.Warnings)
	}
	// Different layer overlapping: no warning.
	c, err := svc.Decide(ctx, DecideInput{
		Title: "Handler detail", Rule: "paginate", Actor: "agent:x", Authority: "agent",
		Layer: intPtr(2), AppliesTo: []string{"api/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Warnings) != 0 {
		t.Fatalf("different-layer warnings=%v", c.Warnings)
	}
	// Recording how they compose silences the pair.
	if err := svc.AddDecisionRelation(ctx, b.ShortID, "constrains", a.ShortID, "agent:x", "raw arrays only inside envelope data"); err != nil {
		t.Fatal(err)
	}
	res, err = svc.RulesFor(ctx, "api/handlers/list.go", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range res.Warnings {
		if strings.Contains(w, "possible conflict") {
			t.Fatalf("warning survived relation: %v", res.Warnings)
		}
	}
}

func intPtr(n int) *int { return &n }
