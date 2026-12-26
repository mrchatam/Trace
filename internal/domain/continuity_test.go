package domain

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/store"
)

// Agent-decision continuity across sessions/agents: agent A records its
// own shaping decisions (and a user decision), the session ends (store
// closed), and a fresh agent B reopening the same project inherits the
// rules with their whys, cannot silently contradict a user-authority
// decision, and can supersede an agent decision only with a why.
func TestAgentDecisionContinuityAcrossSessions(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	// --- Session A: user skeleton + agent's own shaping decisions. ---
	stA, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	a := New(stA)
	skel, err := a.Decide(ctx, DecideInput{
		Title: "Multi-page portfolio", Rule: "Multi-page site, not a landing page",
		Why: "case studies need room", Layer: intPtr(0),
		AppliesTo: []string{"app/**"}, Actor: "user:ali",
	})
	if err != nil {
		t.Fatal(err)
	}
	auth, err := a.Decide(ctx, DecideInput{
		Title: "Unified auth", ParentID: skel.ID,
		Rule: "One signup/login for all roles; roles are permissions",
		Why:  "separate admin signup forks identity", Authority: "user",
		AppliesTo: []string{"auth/**", "app/**/signup*"}, Actor: "user:ali",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Agent A's own decision: binds immediately, why recorded.
	grid, err := a.Decide(ctx, DecideInput{
		Title: "Work page: case-study grid", ParentID: skel.ID,
		Rule: "Grid of case studies, no carousel",
		Why:  "scannable; carousel hides work", Authority: "agent",
		AppliesTo: []string{"app/work/**"}, Actor: "agent:session-a",
	})
	if err != nil {
		t.Fatal(err)
	}
	if grid.Lifecycle != store.LifecycleAccepted {
		t.Fatalf("agent decision lifecycle=%s, want accepted (binds immediately)", grid.Lifecycle)
	}
	if err := stA.Close(); err != nil {
		t.Fatal(err)
	}

	// --- Session B: fresh agent, store reopened, no shared memory. ---
	stB, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer stB.Close()
	b := New(stB)

	res, err := b.RulesFor(ctx, "app/work/page.tsx", "")
	if err != nil {
		t.Fatal(err)
	}
	var sawGrid bool
	for _, r := range res.Rules {
		if r.ID == grid.ID {
			sawGrid = true
			if !strings.Contains(r.Why, "carousel hides work") {
				t.Fatalf("inherited agent decision lost its why: %+v", r)
			}
			if r.DecidedBy != "agent:session-a" {
				t.Fatalf("decided_by=%q, want agent:session-a", r.DecidedBy)
			}
		}
	}
	if !sawGrid {
		t.Fatalf("agent B rules packet missing agent A's decision: %+v", res.Rules)
	}

	// Contradicting a user-authority decision directly is refused;
	// the proposal path is the only route and the old rule keeps binding.
	_, err = b.Supersede(ctx, ChangeInput{
		DecisionID: auth.ID, Title: "Separate admin signup",
		Rule: "Admins get their own signup", Why: "quicker", Actor: "agent:session-b",
	})
	var authErr *ErrAuthority
	if !errors.As(err, &authErr) {
		t.Fatalf("direct contradiction err=%v, want ErrAuthority", err)
	}
	prop, err := b.ProposeChange(ctx, ChangeInput{
		DecisionID: auth.ID, Title: "Separate admin signup",
		Rule: "Admins get their own signup", Why: "enterprise SAML",
		Actor: "agent:session-b",
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err = b.RulesFor(ctx, "app/admin/signup/page.tsx", "")
	if err != nil {
		t.Fatal(err)
	}
	stillBinds, pendingSeen := false, false
	for _, r := range res.Rules {
		if r.ID == auth.ID {
			stillBinds = true
		}
	}
	for _, r := range res.Pending {
		if r.ID == prop.ID {
			pendingSeen = true
		}
	}
	if !stillBinds || !pendingSeen {
		t.Fatalf("proposal must be pending while old rule binds: rules=%+v pending=%+v", res.Rules, res.Pending)
	}

	// Superseding a previous agent's decision requires a why.
	if _, err := b.Supersede(ctx, ChangeInput{
		DecisionID: grid.ID, Rule: "Carousel of case studies", Actor: "agent:session-b",
	}); err == nil {
		t.Fatal("supersede without why must be refused")
	}
	succ, err := b.Supersede(ctx, ChangeInput{
		DecisionID: grid.ID, Title: "Work page: case-study list",
		Rule: "Vertical list of case studies", Why: "grid cropped tall screenshots",
		Actor: "agent:session-b",
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err = b.RulesFor(ctx, "app/work/page.tsx", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res.Rules {
		if r.ID == grid.ID {
			t.Fatal("superseded agent decision must leave the rules packet")
		}
		if r.ID == succ.ID && !strings.Contains(r.Why, "cropped") {
			t.Fatalf("successor why not inherited: %+v", r)
		}
	}
}
