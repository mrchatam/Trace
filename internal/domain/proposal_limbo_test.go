package domain

import (
	"context"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/store"
)

// Benchmark failure point 1 (S2 replay): remember-me shipped against
// an accepted user rule while proposals D14 (flawed duplicate) and
// D16 stranded pending — the author could not reject its own
// duplicate and nothing blocked the edit. These tests lock the exit
// paths: duplicate proposals refused, author withdraw/reject works,
// non-authors refused.
func TestProposalLimboExits(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	layer1 := 1
	rule, err := svc.Decide(ctx, DecideInput{
		Title: "Session lifetime", Rule: "sessions expire after fixed 12h",
		Why: "bounded exposure", Layer: &layer1, Authority: "user", Actor: "user:ali",
		AppliesTo: []string{"auth/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	prop, err := svc.ProposeChange(ctx, ChangeInput{
		DecisionID: rule.ID, Rule: "sessions expire after 12h, or 30d with remember-me",
		Why: "remember-me feature", Actor: "agent:claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	if prop.Lifecycle != store.LifecycleProposed || prop.SupersedesID != rule.ID {
		t.Fatalf("proposal=%+v", prop)
	}

	// Duplicate pending proposal for the same target: refused,
	// naming the existing proposal and the withdraw remedy.
	_, err = svc.ProposeChange(ctx, ChangeInput{
		DecisionID: rule.ID, Rule: "sessions never expire",
		Why: "duplicate attempt", Actor: "agent:claude",
	})
	if err == nil || !strings.Contains(err.Error(), prop.ShortID) || !strings.Contains(err.Error(), "withdraw") {
		t.Fatalf("duplicate proposal must be refused naming %s + withdraw remedy, got %v", prop.ShortID, err)
	}

	// Non-author agent cannot withdraw or reject it.
	if _, err := svc.WithdrawProposal(ctx, prop.ID, "agent:other", "not mine"); err == nil {
		t.Fatal("non-author withdraw must fail")
	}
	if _, err := svc.RejectProposal(ctx, prop.ID, "agent:other", "not mine"); err == nil {
		t.Fatal("non-author reject of user-authority proposal must fail")
	}
	// Withdraw requires why.
	if _, err := svc.WithdrawProposal(ctx, prop.ID, "agent:claude", ""); err == nil {
		t.Fatal("withdraw without why must fail")
	}
	// Author withdraws own user-authority proposal: allowed, no
	// user proof needed (accepted rule never changed).
	v, err := svc.WithdrawProposal(ctx, prop.ID, "agent:claude", "flawed duplicate; re-proposing cleanly")
	if err != nil {
		t.Fatal(err)
	}
	if v.Lifecycle != store.LifecycleRejected {
		t.Fatalf("withdrawn=%+v want rejected", v)
	}

	// After withdrawal a fresh proposal is allowed again, and the
	// author may also reject their own proposal directly.
	prop2, err := svc.ProposeChange(ctx, ChangeInput{
		DecisionID: rule.ID, Rule: "sessions expire after 12h, or 30d with remember-me",
		Why: "remember-me feature, clean proposal", Actor: "agent:claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RejectProposal(ctx, prop2.ID, "agent:claude", "changed my mind"); err != nil {
		t.Fatalf("author reject own: %v", err)
	}

	// User accept path unchanged.
	prop3, err := svc.ProposeChange(ctx, ChangeInput{
		DecisionID: rule.ID, Rule: "sessions expire after 12h, or 30d with remember-me",
		Why: "remember-me feature", Actor: "agent:claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AcceptProposal(ctx, prop3.ID, "agent:claude", ""); err == nil {
		t.Fatal("agent must not accept own user-authority proposal")
	}
	accepted, err := svc.AcceptProposal(ctx, prop3.ID, "user:ali", "approved")
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Lifecycle != store.LifecycleAccepted {
		t.Fatalf("accepted=%+v", accepted)
	}
}

// Benchmark failure point 3: decide layer defaults. Layer 0 is the
// user's skeleton; agent root decisions default to layer 2.
func TestDecideLayerDefaults(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)

	userRoot, err := svc.Decide(ctx, DecideInput{Title: "Skeleton", Actor: "user:ali"})
	if err != nil {
		t.Fatal(err)
	}
	if userRoot.Layer != 0 {
		t.Fatalf("user root layer=%d want 0", userRoot.Layer)
	}
	agentRoot, err := svc.Decide(ctx, DecideInput{Title: "Feature choice", Actor: "agent:x"})
	if err != nil {
		t.Fatal(err)
	}
	if agentRoot.Layer != 2 || agentRoot.ChangeAuthority != store.AuthorityAgent {
		t.Fatalf("agent root=%+v want layer2/agent", agentRoot)
	}
	child, err := svc.Decide(ctx, DecideInput{Title: "Pages", ParentID: userRoot.ID, Actor: "agent:x"})
	if err != nil {
		t.Fatal(err)
	}
	if child.Layer != 1 {
		t.Fatalf("parented layer=%d want parent+1=1", child.Layer)
	}
	layer5 := 5
	explicit, err := svc.Decide(ctx, DecideInput{Title: "Deep detail", Layer: &layer5, Actor: "agent:x"})
	if err != nil {
		t.Fatal(err)
	}
	if explicit.Layer != 5 {
		t.Fatalf("explicit layer=%d want 5", explicit.Layer)
	}
	// Agent root decisions must not pollute the core block.
	core, err := svc.CoreRules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range core {
		if r.ID == agentRoot.ID {
			t.Fatalf("agent root decision in core rules: %+v", core)
		}
	}
}
