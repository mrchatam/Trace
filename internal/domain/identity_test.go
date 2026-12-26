package domain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/store"
)

// With a user key configured: forged --by user rejected, signed user
// accepted, agent proposal flow unaffected. Without: claim mode.
func TestUserIdentityEnforcement(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	pub, priv, err := GenerateUserKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SetUserPublicKey(pub); err != nil {
		t.Fatal(err)
	}
	if !svc.IdentityEnforced() {
		t.Fatal("identity should be enforced")
	}

	// Forged user decide (no proof) rejected with remedy.
	_, err = svc.Decide(ctx, DecideInput{
		Title: "Skeleton", Rule: "multi-page", Why: "w", Actor: "user:ali",
	})
	var authErr *ErrAuthority
	if !errors.As(err, &authErr) || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("forged decide err=%v want ErrAuthority mentioning signature", err)
	}
	// Wrong-key proof also rejected.
	_, otherPriv, _ := GenerateUserKey()
	bad := SignUserAction(otherPriv, UserAction{Action: "decide", Actor: "user:ali", Title: "Skeleton", Rule: "multi-page", Why: "w"})
	if _, err := svc.Decide(ctx, DecideInput{
		Title: "Skeleton", Rule: "multi-page", Why: "w", Actor: "user:ali", Proof: bad,
	}); err == nil {
		t.Fatal("wrong-key proof must fail")
	}
	// Signed user decide accepted.
	proof := SignUserAction(priv, UserAction{Action: "decide", Actor: "user:ali", Title: "Skeleton", Rule: "multi-page", Why: "w"})
	root, err := svc.Decide(ctx, DecideInput{
		Title: "Skeleton", Rule: "multi-page", Why: "w", Actor: "user:ali", Proof: proof,
	})
	if err != nil {
		t.Fatal(err)
	}
	if root.Lifecycle != store.LifecycleAccepted || root.ChangeAuthority != store.AuthorityUser {
		t.Fatalf("root=%+v", root)
	}

	// Agent flow unaffected: agent decision + proposal for user rule.
	agentDec, err := svc.Decide(ctx, DecideInput{
		Title: "Pages", ParentID: root.ID, Rule: "home/work", Actor: "agent:x",
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = agentDec
	prop, err := svc.ProposeChange(ctx, ChangeInput{
		DecisionID: root.ID, Rule: "landing only", Why: "pivot", Actor: "agent:x",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Agent cannot accept; forged user cannot accept; signed user can.
	if _, err := svc.AcceptProposal(ctx, prop.ID, "agent:x", ""); err == nil {
		t.Fatal("agent accept must fail")
	}
	if _, err := svc.AcceptProposal(ctx, prop.ID, "user:ali", "ok"); err == nil {
		t.Fatal("unsigned user accept must fail when identity enforced")
	}
	acceptProof := SignUserAction(priv, UserAction{Action: "accept", Actor: "user:ali", Target: prop.ShortID, Why: "ok"})
	accepted, err := svc.AcceptProposal(WithUserProof(ctx, acceptProof), prop.ShortID, "user:ali", "ok")
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Lifecycle != store.LifecycleAccepted {
		t.Fatalf("accepted=%+v", accepted)
	}
	// Retire of the (new) user decision needs signature too.
	if _, err := svc.RetireDecision(ctx, accepted.ID, "user:ali", "done"); err == nil {
		t.Fatal("unsigned user retire must fail")
	}
	retireProof := SignUserAction(priv, UserAction{Action: "retire", Actor: "user:ali", Target: accepted.ShortID, Why: "done"})
	if _, err := svc.RetireDecision(WithUserProof(ctx, retireProof), accepted.ShortID, "user:ali", "done"); err != nil {
		t.Fatal(err)
	}
}

// Zero-config claim mode unchanged; invalid configured key is loud.
func TestUserIdentityClaimMode(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	if svc.IdentityEnforced() {
		t.Fatal("fresh service must be claim mode")
	}
	if _, err := svc.Decide(ctx, DecideInput{
		Title: "Skeleton", Rule: "r", Actor: "user:ali",
	}); err != nil {
		t.Fatalf("claim-mode user decide: %v", err)
	}
	if err := svc.SetUserPublicKey("not-base64!!"); err == nil {
		t.Fatal("invalid public key must error")
	}
	if err := svc.SetUserPublicKey(""); err != nil {
		t.Fatal(err)
	}
}

// Key file round-trip with 0600 and no-overwrite guard.
func TestUserKeyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "user.key")
	_, priv, err := GenerateUserKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteUserKeyFile(path, priv, false); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode=%v want 0600", info.Mode().Perm())
	}
	if err := WriteUserKeyFile(path, priv, false); err == nil {
		t.Fatal("overwrite without force must fail")
	}
	loaded, err := LoadUserKeyFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Equal(priv) {
		t.Fatal("loaded key differs")
	}
	t.Setenv("TRACE_USER_KEY", path)
	found, foundPath, err := FindUserKey("")
	if err != nil || foundPath != path || !found.Equal(priv) {
		t.Fatalf("FindUserKey=%v %q %v", found, foundPath, err)
	}
}
