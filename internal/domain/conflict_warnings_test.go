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

// Loop 5: compose kinds silence warnings without expanding the
// governing set; constrains expands; retype/unrelate are audited
// and authority-checked.
func TestRetypeUnrelateAndComposeSemantics(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	mk := func(title, scope string) DecisionView {
		v, err := svc.Decide(ctx, DecideInput{Title: title, Rule: "r " + title, Actor: "agent:x", Authority: "agent", Layer: intPtr(1), AppliesTo: []string{scope}})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	a := mk("Governs api", "api/**")
	b := mk("Compose note", "docs/**")
	// constrains: b governs wherever a does, even outside docs/**.
	if err := svc.AddDecisionRelation(ctx, b.ShortID, "constrains", a.ShortID, "agent:x", ""); err != nil {
		t.Fatal(err)
	}
	res, err := svc.RulesFor(ctx, "api/list.go", "")
	if err != nil {
		t.Fatal(err)
	}
	if !rulesContain(res, b.ShortID) {
		t.Fatalf("constrains should expand governing set: %+v", res.Rules)
	}
	// retype to depends_on: no longer expands.
	if err := svc.RetypeDecisionRelation(ctx, b.ShortID, "constrains", "depends_on", a.ShortID, "agent:x", ""); err == nil {
		t.Fatal("retype without why should fail")
	}
	if err := svc.RetypeDecisionRelation(ctx, b.ShortID, "constrains", "depends_on", a.ShortID, "agent:x", "composes, does not govern"); err != nil {
		t.Fatal(err)
	}
	res, err = svc.RulesFor(ctx, "api/list.go", "")
	if err != nil {
		t.Fatal(err)
	}
	if rulesContain(res, b.ShortID) {
		t.Fatalf("depends_on must not expand governing set: %+v", res.Rules)
	}
	if !rulesContain(res, a.ShortID) {
		t.Fatalf("direct rule missing: %+v", res.Rules)
	}
	// retype missing edge errors; unrelate removes; second unrelate errors.
	if err := svc.RetypeDecisionRelation(ctx, b.ShortID, "constrains", "refines", a.ShortID, "agent:x", "again"); err == nil {
		t.Fatal("retype of missing edge should fail")
	}
	if err := svc.RemoveDecisionRelation(ctx, b.ShortID, "depends_on", a.ShortID, "agent:x", "cleanup"); err != nil {
		t.Fatal(err)
	}
	if err := svc.RemoveDecisionRelation(ctx, b.ShortID, "depends_on", a.ShortID, "agent:x", "cleanup"); err == nil {
		t.Fatal("second unrelate should fail")
	}
	// User-authority target (benchmark point 4): agent may record
	// and maintain non-governing compose edges upward, but may not
	// retype into a governing kind or relate from the user decision.
	u, err := svc.Decide(ctx, DecideInput{Title: "User rule", Rule: "r", Actor: "user", Authority: "user", Layer: intPtr(1), AppliesTo: []string{"api/**"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.AddDecisionRelation(ctx, b.ShortID, "depends_on", u.ShortID, "agent:x", "composes upward"); err != nil {
		t.Fatalf("agent depends_on to user decision should be allowed: %v", err)
	}
	if err := svc.RetypeDecisionRelation(ctx, b.ShortID, "depends_on", "refines", u.ShortID, "agent:x", "still compose"); err != nil {
		t.Fatalf("agent retype between compose kinds upward should be allowed: %v", err)
	}
	if err := svc.RetypeDecisionRelation(ctx, b.ShortID, "refines", "constrains", u.ShortID, "agent:x", "sneaky"); err == nil {
		t.Fatal("agent retype into constrains touching user decision should fail")
	}
	if err := svc.AddDecisionRelation(ctx, u.ShortID, "depends_on", b.ShortID, "agent:x", "sneaky"); err == nil {
		t.Fatal("agent relate from user decision should fail")
	}
	if err := svc.RemoveDecisionRelation(ctx, b.ShortID, "refines", u.ShortID, "agent:x", "cleanup"); err != nil {
		t.Fatalf("agent unrelate of own compose edge upward should be allowed: %v", err)
	}
}

func rulesContain(res RulesResult, shortID string) bool {
	for _, r := range res.Rules {
		if r.ShortID == shortID {
			return true
		}
	}
	return false
}
