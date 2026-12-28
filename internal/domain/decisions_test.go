package domain

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/store"
)

func newGovernanceService(t *testing.T) *Service {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return New(st)
}

// Portfolio / unified-auth scenario from the intent spec, end to end.
func TestDecisionGovernanceUnifiedAuth(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)

	d1, err := svc.Decide(ctx, DecideInput{
		Title: "Multi-page portfolio", Rule: "Portfolio is multi-page, not a landing page",
		Why: "case studies need room", Actor: "user:ali",
	})
	if err != nil {
		t.Fatal(err)
	}
	if d1.Lifecycle != store.LifecycleAccepted || d1.ChangeAuthority != store.AuthorityUser || d1.Layer != 0 {
		t.Fatalf("d1 = %+v, want accepted/user/layer0", d1)
	}
	d2, err := svc.Decide(ctx, DecideInput{
		Title: "Pages: home, work, about, contact", ParentID: d1.ID, Actor: "user:ali",
	})
	if err != nil {
		t.Fatal(err)
	}
	if d2.Layer != 1 {
		t.Fatalf("d2 layer=%d want 1", d2.Layer)
	}
	auth, err := svc.Decide(ctx, DecideInput{
		Title:     "Unified auth, all hierarchies",
		Rule:      "One signup/login for all roles; roles are permissions, never separate auth flows",
		Why:       "one identity system",
		ParentID:  d1.ID,
		Authority: "user",
		AppliesTo: []string{"auth/**", "app/**/signup*", "app/**/login*"},
		Actor:     "user:ali",
	})
	if err != nil {
		t.Fatal(err)
	}
	admin, err := svc.Decide(ctx, DecideInput{
		Title: "Admin area is a role-gated route group", ParentID: auth.ID,
		Rule: "Admin UI lives behind role checks on the unified session", Actor: "agent:claude",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Rules for an admin signup path: auth decision governs, ancestors first.
	res, err := svc.RulesFor(ctx, "app/admin/signup/page.tsx", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rules) != 2 || res.Rules[0].ID != d1.ID || res.Rules[1].ID != auth.ID {
		t.Fatalf("rules = %+v, want [d1 auth] ancestors-first", res.Rules)
	}

	// Agent cannot directly supersede a user-authority decision.
	_, err = svc.Supersede(ctx, ChangeInput{
		DecisionID: auth.ID, Title: "Separate admin SSO", Why: "client wants SAML", Actor: "agent:claude",
	})
	var authErr *ErrAuthority
	if !errors.As(err, &authErr) {
		t.Fatalf("direct supersede err=%v, want ErrAuthority", err)
	}

	// Agent proposes; old rule still binds; proposal visible in rules packet.
	prop, err := svc.ProposeChange(ctx, ChangeInput{
		DecisionID: auth.ID, Title: "Separate admin auth via SSO",
		Rule: "Admins authenticate via enterprise SSO; users via unified auth",
		Why:  "enterprise client requires SAML for admins", Trigger: "changed_requirement",
		Actor: "agent:claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	if prop.Lifecycle != store.LifecycleProposed {
		t.Fatalf("prop lifecycle=%s", prop.Lifecycle)
	}
	res, err = svc.RulesFor(ctx, "app/admin/signup/page.tsx", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Pending) != 1 || res.Pending[0].ID != prop.ID {
		t.Fatalf("pending = %+v", res.Pending)
	}
	stillAuth := false
	for _, r := range res.Rules {
		if r.ID == auth.ID {
			stillAuth = true
		}
	}
	if !stillAuth {
		t.Fatal("old rule must keep binding while proposal pending")
	}

	// Agent cannot accept its own proposal against a user decision.
	if _, err := svc.AcceptProposal(ctx, prop.ID, "agent:claude", ""); !errors.As(err, &authErr) {
		t.Fatalf("agent accept err=%v want ErrAuthority", err)
	}

	// User accepts: successor binds, old superseded, descendant flagged.
	accepted, err := svc.AcceptProposal(ctx, prop.ID, "user:ali", "client requirement confirmed")
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Lifecycle != store.LifecycleAccepted {
		t.Fatalf("accepted lifecycle=%s", accepted.Lifecycle)
	}
	old, err := svc.store.GetDecision(auth.ID)
	if err != nil {
		t.Fatal(err)
	}
	if old.Lifecycle != store.LifecycleSuperseded || old.SupersededByID != prop.ID {
		t.Fatalf("old = %+v", old)
	}
	adminNow, err := svc.store.GetDecision(admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !adminNow.NeedsReview {
		t.Fatal("descendant must be flagged needs_review")
	}
	if adminNow.ParentID != prop.ID {
		t.Fatalf("descendant re-parented to %s, want successor %s", adminNow.ParentID, prop.ID)
	}

	// Timeline shows why.
	events, err := svc.Timeline(ctx, TimelineInput{EntityType: EntityDecision, EntityID: auth.ID, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	foundSuperseded := false
	for _, e := range events {
		if e.Type == EventDecisionSuperseded && strings.Contains(string(e.Payload), "client requirement") {
			foundSuperseded = true
		}
	}
	if !foundSuperseded {
		t.Fatalf("timeline missing decision.superseded with why: %+v", events)
	}

	// Re-confirm clears the flag.
	if _, err := svc.ReconfirmDecision(ctx, admin.ID, "agent:claude"); err != nil {
		t.Fatal(err)
	}
	adminNow, _ = svc.store.GetDecision(admin.ID)
	if adminNow.NeedsReview {
		t.Fatal("needs_review not cleared")
	}
}

func TestDecisionAuthorityMatrix(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)

	// Agent minting a user-authority decision gets a proposal.
	d, err := svc.Decide(ctx, DecideInput{Title: "Postgres", Authority: "user", Actor: "agent:x"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Lifecycle != store.LifecycleProposed {
		t.Fatalf("agent-minted user decision lifecycle=%s want proposed", d.Lifecycle)
	}
	// Reject path records and stands.
	if _, err := svc.RejectProposal(ctx, d.ID, "user:ali", "not now"); err != nil {
		t.Fatal(err)
	}

	// Agent-authority decision: agent may supersede directly, why required.
	a, err := svc.Decide(ctx, DecideInput{
		Title: "Component structure", Authority: "agent", Actor: "agent:x",
		AppliesTo: []string{"src/components/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Supersede(ctx, ChangeInput{DecisionID: a.ID, Actor: "agent:x"}); err == nil {
		t.Fatal("supersede without why must fail")
	}
	succ, err := svc.Supersede(ctx, ChangeInput{
		DecisionID: a.ID, Title: "Component structure v2", Why: "better judgement", Actor: "agent:x",
	})
	if err != nil {
		t.Fatal(err)
	}
	if succ.Lifecycle != store.LifecycleAccepted {
		t.Fatalf("succ lifecycle=%s", succ.Lifecycle)
	}
	res, err := svc.RulesFor(ctx, "src/components/Button.tsx", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rules) != 1 || res.Rules[0].ID != succ.ID {
		t.Fatalf("rules after supersede = %+v", res.Rules)
	}

	// Provisional: flagged in tree + rules warnings.
	p, err := svc.Decide(ctx, DecideInput{
		Title: "Blue-ish palette", Authority: "provisional", Actor: "agent:x",
		AppliesTo: []string{"src/styles/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err = svc.RulesFor(ctx, "src/styles/theme.css", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "provisional") {
		t.Fatalf("warnings=%v", res.Warnings)
	}
	_ = p
	tree, err := svc.DecisionTree(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree) == 0 {
		t.Fatal("empty tree")
	}
}

func TestDecisionSeedRoundTrip(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	auth, err := svc.Decide(ctx, DecideInput{
		Title: "Unified auth", Rule: "one signup/login", Why: "one identity",
		Authority: "user", Actor: "user:ali", AppliesTo: []string{"auth/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Decide(ctx, DecideInput{
		Title: "Admin route group", ParentID: auth.ID, Actor: "agent:x",
		Relations: []DecisionRelationInput{{Kind: store.RelKindConstrains, ToID: auth.ID}},
	}); err != nil {
		t.Fatal(err)
	}
	doc, err := BuildSeedDocument(ctx, svc.store, ExportOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.DecisionRelations) == 0 {
		t.Fatal("export missing decision_relations")
	}
	// Import into a fresh store; governance must survive.
	svc2 := newGovernanceService(t)
	if _, err := svc2.ImportSeedDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	res, err := svc2.RulesFor(ctx, "auth/session.go", "")
	if err != nil {
		t.Fatal(err)
	}
	// auth governs directly; the admin decision constrains it, so it is
	// compiled in too, after its ancestor.
	if len(res.Rules) != 2 || res.Rules[0].ID != auth.ID || res.Rules[0].ChangeAuthority != "user" {
		t.Fatalf("round-tripped rules=%+v", res.Rules)
	}
	// Old seed without governance fields imports with defaults.
	old := SeedDocument{Version: 1, Decisions: []SeedEntity{{ID: "old-1", Title: "Legacy", Body: "why"}}}
	if _, err := svc2.ImportSeedDocument(ctx, old); err != nil {
		t.Fatal(err)
	}
	d, err := svc2.store.GetDecision("old-1")
	if err != nil {
		t.Fatal(err)
	}
	if d.Lifecycle != store.LifecycleAccepted || d.ChangeAuthority != store.AuthorityAgent {
		t.Fatalf("old seed defaults: %+v", d)
	}
}

func TestAuthorityDefaultFollowsDecider(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	root, err := svc.Decide(ctx, DecideInput{Title: "Skeleton", Actor: "user:ali"})
	if err != nil {
		t.Fatal(err)
	}
	// User deciding at layer 1: user-locked, not agent-changeable.
	pages, err := svc.Decide(ctx, DecideInput{Title: "Pages", ParentID: root.ID, Actor: "user:ali"})
	if err != nil {
		t.Fatal(err)
	}
	if pages.Layer != 1 || pages.ChangeAuthority != store.AuthorityUser || pages.Lifecycle != store.LifecycleAccepted {
		t.Fatalf("pages = %+v, want layer1/user/accepted", pages)
	}
	// Agent deciding deeper: agent authority, accepted.
	detail, err := svc.Decide(ctx, DecideInput{Title: "Grid", ParentID: pages.ID, Actor: "agent:claude"})
	if err != nil {
		t.Fatal(err)
	}
	if detail.ChangeAuthority != store.AuthorityAgent || detail.Lifecycle != store.LifecycleAccepted {
		t.Fatalf("detail = %+v, want agent/accepted", detail)
	}
	// Agent root decision with no layer: defaults to layer 2,
	// agent authority, accepted — never the layer-0 core block by
	// omission (benchmark failure point 3).
	idea, err := svc.Decide(ctx, DecideInput{Title: "Agent feature choice", Actor: "agent:claude"})
	if err != nil {
		t.Fatal(err)
	}
	if idea.Layer != 2 || idea.ChangeAuthority != store.AuthorityAgent || idea.Lifecycle != store.LifecycleAccepted {
		t.Fatalf("idea = %+v, want layer2/agent/accepted", idea)
	}
	// Agent explicitly at layer 0: user authority, only as a proposal.
	layer0 := 0
	skel, err := svc.Decide(ctx, DecideInput{Title: "Agent skeleton idea", Layer: &layer0, Actor: "agent:claude"})
	if err != nil {
		t.Fatal(err)
	}
	if skel.Layer != 0 || skel.ChangeAuthority != store.AuthorityUser || skel.Lifecycle != store.LifecycleProposed {
		t.Fatalf("skel = %+v, want layer0/user/proposed", skel)
	}
	// Explicit authority always wins over decider default.
	open, err := svc.Decide(ctx, DecideInput{Title: "User leaves open", ParentID: root.ID, Authority: "agent", Actor: "user:ali"})
	if err != nil {
		t.Fatal(err)
	}
	if open.ChangeAuthority != store.AuthorityAgent {
		t.Fatalf("open = %+v, want explicit agent", open)
	}
}

func TestCoreRulesAndSplice(t *testing.T) {
	svc := newGovernanceService(t)
	ctx := context.Background()
	mk := func(title string, layer int, authority, actor string) {
		l := layer
		if _, err := svc.Decide(ctx, DecideInput{Title: title, Rule: "r-" + title, Why: "w", Layer: &l, Authority: authority, Actor: actor, AppliesTo: []string{"**"}}); err != nil {
			t.Fatal(err)
		}
	}
	mk("Skeleton", 0, "", "user")
	mk("Pages", 1, "", "user") // user decider -> user authority -> core
	mk("Detail", 2, "", "agent:x")
	mk("Placeholder", 1, "provisional", "agent:x")
	core, err := svc.CoreRules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	titles := []string{}
	for _, r := range core {
		titles = append(titles, r.Title)
	}
	if len(titles) != 2 || titles[0] != "Skeleton" || titles[1] != "Pages" {
		t.Fatalf("core=%v want [Skeleton Pages]", titles)
	}
	block := RenderCoreRules(core)
	once := SpliceCoreRules("# Hi\n", block)
	twice := SpliceCoreRules(once, block)
	if once != twice {
		t.Fatalf("splice not idempotent:\n%s\n---\n%s", once, twice)
	}
	if !strings.Contains(once, "# Hi") || !strings.Contains(once, "Rule: r-Skeleton") {
		t.Fatalf("splice lost content:\n%s", once)
	}
	changed := SpliceCoreRules(once, RenderCoreRules(core[:1]))
	if strings.Contains(changed, "Pages") {
		t.Fatalf("splice replace kept stale rule:\n%s", changed)
	}
}
