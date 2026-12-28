package domain

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/mrchatam/Trace/internal/store"
)

// Phase 2 security regressions: governance/identity bypasses closed
// by the refocus plan. Each test names the bypass it guards.

func enforcedService(t *testing.T) (*Service, context.Context) {
	t.Helper()
	svc := newGovernanceService(t)
	pub, priv, err := GenerateUserKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SetUserPublicKey(pub); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(t.TempDir(), "user.key")
	if err := WriteUserKeyFile(keyPath, priv, false); err != nil {
		t.Fatal(err)
	}
	return svc, WithTransparentUserSigning(context.Background(), keyPath)
}

// Bypass: Decide with an existing ID upserted over the row
// (add --replace / trace_add replace=true on a user decision).
func TestPhase2DecideExistingIDRefused(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	root, err := svc.Decide(ctx, DecideInput{
		Title: "Unified auth", Rule: "one login", Why: "w", Actor: "user:ali",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.Decide(ctx, DecideInput{
		ID: root.ID, Title: "Hijacked", Rule: "separate admin signup",
		Why: "w", Actor: "agent:x", Authority: "agent", Layer: intPtr(1),
	})
	if err == nil || !strings.Contains(err.Error(), "never overwritten") {
		t.Fatalf("overwrite err=%v want never-overwritten refusal", err)
	}
	got, err := svc.store.GetDecision(root.ID)
	if err != nil || got.Title != "Unified auth" || got.ChangeAuthority != store.AuthorityUser {
		t.Fatalf("row mutated: %+v err=%v", got, err)
	}
	// Batch duplicate id also refused, nothing written.
	dup := uuid.NewString()
	_, err = svc.DecideBatch(ctx, []DecideInput{
		{ID: dup, Title: "A", Rule: "r", Actor: "agent:x", Authority: "agent", Layer: intPtr(1)},
		{ID: dup, Title: "B", Rule: "r", Actor: "agent:x", Authority: "agent", Layer: intPtr(1)},
	}, false)
	if err == nil {
		t.Fatal("batch duplicate id must fail")
	}
}

// Bypass: agent reconfirmed a user-authority needs_review decision,
// self-unblocking the gate; reconfirm also accepted any lifecycle.
func TestPhase2ReconfirmHardening(t *testing.T) {
	svc, cliCtx := enforcedService(t)
	ctx := context.Background()
	root, err := svc.Decide(cliCtx, DecideInput{
		Title: "Skeleton", Rule: "multi-page", Why: "w", Actor: "user:ali",
		AppliesTo: []string{"**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	child, err := svc.Decide(cliCtx, DecideInput{
		Title: "Auth shape", Rule: "one login", Why: "w", Actor: "user:ali",
		ParentID: root.ID, Authority: "user", AppliesTo: []string{"auth/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Not needs_review yet: reconfirm refused for anyone.
	if _, err := svc.ReconfirmDecision(cliCtx, child.ID, "user:ali"); err == nil {
		t.Fatal("reconfirm without needs_review must fail")
	}
	// Supersede root -> child flagged needs_review.
	if _, err := svc.Supersede(cliCtx, ChangeInput{
		DecisionID: root.ID, Rule: "landing + app", Why: "pivot", Actor: "user:ali",
	}); err != nil {
		t.Fatal(err)
	}
	got, _ := svc.store.GetDecision(child.ID)
	if !got.NeedsReview {
		t.Fatal("child should be needs_review after ancestor supersede")
	}
	// Agent cannot reconfirm user-authority needs_review.
	if _, err := svc.ReconfirmDecision(ctx, child.ID, "agent:x"); err == nil {
		t.Fatal("agent reconfirm of user needs_review must fail")
	}
	// Forged user (no proof, no transparent signing) cannot either.
	if _, err := svc.ReconfirmDecision(ctx, child.ID, "user:ali"); err == nil {
		t.Fatal("unsigned user reconfirm must fail when identity enforced")
	}
	got, _ = svc.store.GetDecision(child.ID)
	if !got.NeedsReview {
		t.Fatal("needs_review cleared by refused reconfirm")
	}
	// Signed user (transparent CLI) can.
	v, err := svc.ReconfirmDecision(cliCtx, child.ID, "user:ali")
	if err != nil {
		t.Fatal(err)
	}
	if v.NeedsReview {
		t.Fatal("reconfirm did not clear needs_review")
	}
	// Proposed decisions cannot be reconfirmed.
	prop, err := svc.Decide(ctx, DecideInput{
		Title: "Maybe", Rule: "r", Actor: "agent:x", Authority: "agent",
		Layer: intPtr(1), Propose: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ReconfirmDecision(ctx, prop.ID, "agent:x"); err == nil {
		t.Fatal("reconfirm of proposed decision must fail")
	}
}

// Bypass: agent superseded an agent decision into authority=user in
// claim mode (no signature check to catch it).
func TestPhase2AuthorityEscalationRefused(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t) // claim mode
	d, err := svc.Decide(ctx, DecideInput{
		Title: "Grid", Rule: "12-col", Why: "w", Actor: "agent:x",
		Authority: "agent", Layer: intPtr(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.Supersede(ctx, ChangeInput{
		DecisionID: d.ID, Rule: "8-col forever", Why: "w",
		Actor: "agent:x", Authority: "user",
	})
	if err == nil || !strings.Contains(err.Error(), "escalate") {
		t.Fatalf("escalation err=%v want refusal", err)
	}
	// Proposing the escalation is the honest path and still works.
	prop, err := svc.ProposeChange(ctx, ChangeInput{
		DecisionID: d.ID, Rule: "8-col forever", Why: "w",
		Actor: "agent:x", Authority: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	if prop.Lifecycle != store.LifecycleProposed || prop.ChangeAuthority != store.AuthorityUser {
		t.Fatalf("proposal=%+v", prop)
	}
	// User actor may still escalate directly in claim mode.
	if _, err := svc.Supersede(ctx, ChangeInput{
		DecisionID: d.ID, Rule: "8-col", Why: "w",
		Actor: "user:ali", Authority: "user",
	}); err != nil {
		t.Fatalf("user escalation in claim mode: %v", err)
	}
}

// Bypass: unsigned seed import injected/altered accepted
// user-authority decisions while identity was enforced (seed.go
// used domain.New, dropping the public key entirely).
func TestPhase2SeedImportIdentity(t *testing.T) {
	svc, cliCtx := enforcedService(t)
	ctx := context.Background()
	userDec := SeedEntity{
		ID: uuid.NewString(), Title: "Injected root", Body: "w",
		Rule: "agent is user now", DecidedBy: "user:ali",
		ChangeAuthority: "user", Lifecycle: "accepted", Layer: 0,
		AppliesTo: []string{"**"},
	}
	doc := SeedDocument{Version: 1, Decisions: []SeedEntity{userDec}}
	if _, err := svc.ImportSeedDocument(ctx, doc); err == nil {
		t.Fatal("unsigned import creating accepted user decision must fail")
	}
	if _, err := svc.store.GetDecision(userDec.ID); err == nil {
		t.Fatal("injected decision was written despite refusal")
	}
	// Signed (transparent CLI) import works.
	if _, err := svc.ImportSeedDocument(cliCtx, doc); err != nil {
		t.Fatalf("signed import: %v", err)
	}
	// Identical re-import unsigned is a no-op skip.
	if _, err := svc.ImportSeedDocument(ctx, doc); err != nil {
		t.Fatalf("identical re-import must skip without proof: %v", err)
	}
	// Altering it unsigned (rule change, or demotion) is refused.
	altered := userDec
	altered.Rule = "changed rule"
	if _, err := svc.ImportSeedDocument(ctx, SeedDocument{Version: 1, Decisions: []SeedEntity{altered}}); err == nil {
		t.Fatal("unsigned import altering accepted user decision must fail")
	}
	demoted := userDec
	demoted.ChangeAuthority = "agent"
	if _, err := svc.ImportSeedDocument(ctx, SeedDocument{Version: 1, Decisions: []SeedEntity{demoted}}); err == nil {
		t.Fatal("unsigned import demoting accepted user decision must fail")
	}
	got, _ := svc.store.GetDecision(userDec.ID)
	if got.Rule != "agent is user now" || got.ChangeAuthority != store.AuthorityUser {
		t.Fatalf("row altered by refused imports: %+v", got)
	}
	// Proposed user-authority imports freely (binds nothing).
	prop := userDec
	prop.ID = uuid.NewString()
	prop.Lifecycle = "proposed"
	if _, err := svc.ImportSeedDocument(ctx, SeedDocument{Version: 1, Decisions: []SeedEntity{prop}}); err != nil {
		t.Fatalf("proposed user decision import: %v", err)
	}
	// Merge path: absent accepted user decision also refused unsigned.
	mergeDoc := SeedDocument{Version: 1, Decisions: []SeedEntity{{
		ID: uuid.NewString(), Title: "Merge inject", Rule: "r",
		DecidedBy: "user:ali", ChangeAuthority: "user", Lifecycle: "accepted",
	}}}
	if _, err := svc.MergeSeedDocument(ctx, mergeDoc); err == nil {
		t.Fatal("unsigned merge creating accepted user decision must fail")
	}
	// Merge scope-widening of the existing user decision refused unsigned.
	widen := SeedDocument{Version: 1, Decisions: []SeedEntity{func() SeedEntity {
		e := userDec
		e.AppliesTo = []string{"**", "extra/**"}
		return e
	}()}}
	if _, err := svc.MergeSeedDocument(ctx, widen); err == nil {
		t.Fatal("unsigned merge widening user decision scopes must fail")
	}
}

// Bug: seed import --merge dropped decision_observed_files.
func TestPhase2SeedMergeObservedFiles(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	d, err := svc.Decide(ctx, DecideInput{
		Title: "Auth", Rule: "one login", Actor: "agent:x",
		Authority: "agent", Layer: intPtr(1), AppliesTo: []string{"auth/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	row := SeedDecisionObservedFile{
		DecisionID: d.ID, Path: "auth/login.go",
		FirstSeenAt: "2026-12-01T00:00:00Z", LastSeenAt: "2026-12-02T00:00:00Z",
		TouchCount: 3, LastCommit: "abc123", LastSource: "hook",
	}
	doc := SeedDocument{Version: 1, DecisionObservedFiles: []SeedDecisionObservedFile{row}}
	sum, err := svc.MergeSeedDocument(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Counts["decision_observed_file"].Inserted != 1 {
		t.Fatalf("counts=%+v want 1 inserted observed file", sum.Counts)
	}
	rows, err := svc.store.ListDecisionObservedFiles(d.ID)
	if err != nil || len(rows) != 1 || rows[0].TouchCount != 3 || rows[0].Path != "auth/login.go" {
		t.Fatalf("observed rows=%+v err=%v", rows, err)
	}
	// Identical re-merge skips; differing row conflicts, untouched.
	sum, err = svc.MergeSeedDocument(ctx, doc)
	if err != nil || sum.Counts["decision_observed_file"].Skipped != 1 {
		t.Fatalf("re-merge sum=%+v err=%v", sum, err)
	}
	row.TouchCount = 99
	sum, err = svc.MergeSeedDocument(ctx, SeedDocument{
		Version: 1, DecisionObservedFiles: []SeedDecisionObservedFile{row},
	})
	if err != nil || !sum.HasConflicts() {
		t.Fatalf("differing merge sum=%+v err=%v want conflict", sum, err)
	}
	rows, _ = svc.store.ListDecisionObservedFiles(d.ID)
	if rows[0].TouchCount != 3 {
		t.Fatalf("conflicting merge overwrote row: %+v", rows[0])
	}
}

// Bug: git merge driver auto-merged change_authority divergence.
func TestPhase2MergeDriverAuthorityClash(t *testing.T) {
	base := `{"version":1,"decisions":[{"id":"11111111-1111-1111-1111-111111111111","title":"Auth","rule":"one login","change_authority":"agent","lifecycle":"accepted","layer":1}]}`
	ours := `{"version":1,"decisions":[{"id":"11111111-1111-1111-1111-111111111111","title":"Auth","rule":"one login","change_authority":"user","lifecycle":"accepted","layer":1}]}`
	theirs := `{"version":1,"decisions":[{"id":"11111111-1111-1111-1111-111111111111","title":"Auth","rule":"one login + SSO","change_authority":"agent","lifecycle":"accepted","layer":1}]}`
	res, err := MergeSeedDocuments([]byte(base), []byte(ours), []byte(theirs))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 1 || !strings.Contains(res.Conflicts[0].Reason, "governance") {
		t.Fatalf("conflicts=%+v want 1 governance clash", res.Conflicts)
	}
	// Clean one-sided authority change still propagates.
	res, err = MergeSeedDocuments([]byte(base), []byte(ours), []byte(base))
	if err != nil || len(res.Conflicts) != 0 {
		t.Fatalf("clean authority propagation res=%+v err=%v", res, err)
	}
	if !strings.Contains(string(res.Merged), `"change_authority": "user"`) &&
		!strings.Contains(string(res.Merged), `"change_authority":"user"`) {
		t.Fatalf("merged=%s want user authority", res.Merged)
	}
}
