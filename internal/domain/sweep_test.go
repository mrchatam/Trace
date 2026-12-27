package domain

import (
	"context"
	"strings"
	"testing"
)

func sweepDecide(t *testing.T, svc *Service, title, rule string, layer int, scopes ...string) DecisionView {
	t.Helper()
	v, err := svc.Decide(context.Background(), DecideInput{
		Title: title, Rule: rule, Actor: "agent:x", Authority: "agent",
		Layer: intPtr(layer), AppliesTo: scopes,
	})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// Unified vs separate auth across layers is found with evidence.
func TestSweepUnifiedVsSeparateAuth(t *testing.T) {
	svc := newGovernanceService(t)
	sweepDecide(t, svc, "Unified auth", "All users must use a single unified auth flow for signup and login", 0, "app/**")
	sweepDecide(t, svc, "Admin auth", "Admins must use a separate auth flow with multiple signup paths", 2, "app/admin/**")
	rep, err := svc.ContradictionSweep()
	if err != nil {
		t.Fatal(err)
	}
	if rep.Count != 1 {
		t.Fatalf("findings=%+v want 1", rep.Findings)
	}
	f := rep.Findings[0]
	if f.Kind != "decision_decision" || f.Severity == "low" {
		t.Fatalf("finding=%+v", f)
	}
	joined := strings.Join(f.PolarityCues, " ")
	if !strings.Contains(joined, "unified") || !strings.Contains(joined, "separate") {
		t.Fatalf("cues=%v", f.PolarityCues)
	}
	found := false
	for _, term := range f.SharedTerms {
		if term == "auth" {
			found = true
		}
	}
	if !found || len(f.ScopeOverlaps) == 0 || f.Remedy == "" {
		t.Fatalf("evidence=%+v", f)
	}
}

// Compatible overlapping pair and non-overlapping contradiction are
// not flagged.
func TestSweepCompatibleNotFlagged(t *testing.T) {
	svc := newGovernanceService(t)
	sweepDecide(t, svc, "Auth sessions", "Auth sessions must expire after 30 minutes of inactivity", 1, "auth/**")
	sweepDecide(t, svc, "Auth cookies", "Auth cookies must be httpOnly and secure", 1, "auth/**")
	sweepDecide(t, svc, "Billing auth", "Billing must use separate auth credentials per tenant", 1, "billing/**")
	sweepDecide(t, svc, "Reports auth", "Reports must use unified auth credentials", 1, "reports/**")
	rep, err := svc.ContradictionSweep()
	if err != nil {
		t.Fatal(err)
	}
	if rep.Count != 0 {
		t.Fatalf("findings=%+v want none", rep.Findings)
	}
}

// Related pair with weak polarity is suppressed; strong polarity
// still surfaces despite a relation.
func TestSweepRelatedSuppression(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	a := sweepDecide(t, svc, "Cache reads", "API reads should use cache for list endpoints", 1, "api/**")
	b := sweepDecide(t, svc, "Cache writes", "API writes must bypass uncached paths for list endpoints", 1, "api/**")
	if err := svc.AddDecisionRelation(ctx, a.ShortID, "depends_on", b.ShortID, "agent:x", "compose"); err != nil {
		t.Fatal(err)
	}
	rep, err := svc.ContradictionSweep()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range rep.Findings {
		if f.ARef == a.ShortID && f.BRef == b.ShortID {
			t.Fatalf("related weak pair not suppressed: %+v", f)
		}
	}
	// Strong: unified vs separate with a relation still flags.
	c := sweepDecide(t, svc, "Unified auth", "All users must use unified auth signup", 1, "app/**")
	d := sweepDecide(t, svc, "Separate auth", "Admins must use separate auth signup", 1, "app/**")
	if err := svc.AddDecisionRelation(ctx, c.ShortID, "refines", d.ShortID, "agent:x", "claimed compose"); err != nil {
		t.Fatal(err)
	}
	rep, err = svc.ContradictionSweep()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range rep.Findings {
		if (f.ARef == c.ShortID && f.BRef == d.ShortID) || (f.ARef == d.ShortID && f.BRef == c.ShortID) {
			found = true
		}
	}
	if !found {
		t.Fatalf("strong related pair suppressed, findings=%+v", rep.Findings)
	}
}

// Discovery contradicting a governing decision is flagged (#43).
func TestSweepDiscoveryVsDecision(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	sweepDecide(t, svc, "Unified auth", "All users must use unified auth for signup", 0, "app/**")
	if _, err := svc.CreateDiscovery(ctx, DiscoveryInput{
		Title: "Admin signup broken under unified auth",
		Body:  "Admins cannot complete signup: separate auth is required by the identity provider, unified auth flow fails for admin accounts",
	}); err != nil {
		t.Fatal(err)
	}
	rep, err := svc.ContradictionSweep()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range rep.Findings {
		if f.Kind == "discovery_decision" {
			found = true
			if len(f.SharedTerms) == 0 || len(f.PolarityCues) == 0 {
				t.Fatalf("finding lacks evidence: %+v", f)
			}
		}
	}
	if !found {
		t.Fatalf("discovery contradiction not flagged: %+v", rep.Findings)
	}
}
