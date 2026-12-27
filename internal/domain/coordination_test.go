package domain

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mrchatam/Trace/internal/store"
)

// #139/#140: claim -> conflict for other session -> expiry drops it
// -> release drops it -> renewal extends without duplicating.
func TestActorClaimsConflictExpiryReleaseRenew(t *testing.T) {
	svc := newGovernanceService(t)
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	task, err := svc.store.UpsertTask(store.Task{Title: "gate work", WorkState: store.WorkStateInProgress})
	if err != nil {
		t.Fatal(err)
	}
	a, err := svc.claimWorkAt(ClaimWorkInput{
		SessionID: "sess-a", Actor: "agent:a", TaskID: task.ShortID,
		Path: "internal/gate/**", Note: "rewiring gate", TTL: time.Hour,
	}, now)
	if err != nil || len(a.Conflicts) != 0 || a.Claim.TaskID != task.ID {
		t.Fatalf("claim a=%+v err=%v", a, err)
	}
	// Other session claiming an overlapping concrete path: succeeds
	// (advisory) but reports the conflict.
	b, err := svc.claimWorkAt(ClaimWorkInput{
		SessionID: "sess-b", Actor: "agent:b", Path: "internal/gate/gate.go", TTL: time.Hour,
	}, now)
	if err != nil || len(b.Conflicts) != 1 || b.Conflicts[0].ID != a.Claim.ID ||
		len(b.Warnings) != 1 || !strings.Contains(b.Warnings[0], "sess-a") {
		t.Fatalf("claim b=%+v err=%v", b, err)
	}
	// Same task, unrelated path also conflicts; own session doesn't.
	conf, err := svc.conflictingClaimsAt(task.ID, []string{"docs/x.md"}, "sess-b", "agent:b", now)
	if err != nil || len(conf) != 1 {
		t.Fatalf("task conflict=%+v err=%v", conf, err)
	}
	conf, err = svc.conflictingClaimsAt(task.ID, []string{"internal/gate/gate.go"}, "sess-a", "agent:a", now)
	if err != nil || len(conf) != 1 || conf[0].SessionID != "sess-b" {
		t.Fatalf("own-excluded conflict=%+v err=%v", conf, err)
	}
	// Renewal: same session+task+path extends, no duplicate row.
	a2, err := svc.claimWorkAt(ClaimWorkInput{
		SessionID: "sess-a", Actor: "agent:a", TaskID: task.ID,
		Path: "internal/gate/**", TTL: 3 * time.Hour,
	}, now.Add(30*time.Minute))
	if err != nil || !a2.Renewed || a2.Claim.ID != a.Claim.ID {
		t.Fatalf("renew=%+v err=%v", a2, err)
	}
	active, err := svc.activeClaimsAt(now.Add(30 * time.Minute))
	if err != nil || len(active) != 2 {
		t.Fatalf("active=%+v err=%v", active, err)
	}
	// Expiry: b (1h) is gone at +61m; a (renewed to +3.5h) remains.
	active, err = svc.activeClaimsAt(now.Add(61 * time.Minute))
	if err != nil || len(active) != 1 || active[0].ID != a.Claim.ID {
		t.Fatalf("after expiry active=%+v err=%v", active, err)
	}
	conf, err = svc.conflictingClaimsAt("", []string{"internal/gate/gate.go"}, "sess-b", "agent:b", now.Add(61*time.Minute))
	if err != nil || len(conf) != 1 {
		t.Fatalf("renewed claim still conflicts: %+v err=%v", conf, err)
	}
	// Release: wrong session refused, owner releases, idempotent.
	if _, err := svc.releaseClaimAt(a.Claim.ID, "sess-b", now); err == nil {
		t.Fatal("release by other session must fail")
	}
	rel, err := svc.releaseClaimAt(a.Claim.ID, "sess-a", now.Add(time.Hour))
	if err != nil || rel.ReleasedAt == "" {
		t.Fatalf("release=%+v err=%v", rel, err)
	}
	if _, err := svc.releaseClaimAt(a.Claim.ID, "sess-a", now.Add(time.Hour)); err != nil {
		t.Fatalf("re-release must be idempotent: %v", err)
	}
	active, err = svc.activeClaimsAt(now.Add(45 * time.Minute))
	if err != nil || len(active) != 1 || active[0].SessionID != "sess-b" {
		t.Fatalf("after release active=%+v err=%v", active, err)
	}
	// Validation: no claimant, no target, bad ttl, unknown task.
	for _, in := range []ClaimWorkInput{
		{Path: "x.go"},
		{SessionID: "s"},
		{SessionID: "s", Path: "x.go", TTL: -time.Hour},
		{SessionID: "s", Path: "x.go", TTL: MaxClaimTTL + time.Hour},
		{SessionID: "s", TaskID: "T9999"},
	} {
		if _, err := svc.claimWorkAt(in, now); err == nil {
			t.Fatalf("claim %+v must fail", in)
		}
	}
}

// Session end releases presence; actors view is relevance-scoped.
func TestActorsRelevanceScopedView(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	now := time.Now().UTC()
	if _, err := svc.StartSession(SessionInput{ID: "sess-a", Actor: "agent:a", Model: "m1", SpawnedBy: "agent:orch"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.claimWorkAt(ClaimWorkInput{SessionID: "sess-a", Actor: "agent:a", Path: "internal/gate/**"}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.claimWorkAt(ClaimWorkInput{SessionID: "sess-far", Actor: "agent:far", Path: "web/src/**"}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.claimWorkAt(ClaimWorkInput{SessionID: "sess-sub", Actor: "agent:sub", Path: "internal/gate/extra.go"}, now); err != nil {
		t.Fatal(err)
	}
	// Recent decision governing the path, by sess-a.
	if _, err := svc.Decide(ctx, DecideInput{
		Title: "Gate stays advisory", Rule: "claims warn, never block",
		Actor: "agent:a", Authority: "agent", Layer: intPtr(1),
		AppliesTo: []string{"internal/gate/**"}, SessionID: "sess-a",
	}); err != nil {
		t.Fatal(err)
	}
	// Recent but irrelevant decision must not appear.
	if _, err := svc.Decide(ctx, DecideInput{
		Title: "Web theme", Rule: "dark", Actor: "agent:far",
		Authority: "agent", Layer: intPtr(1),
		AppliesTo: []string{"web/**"}, SessionID: "sess-far",
	}); err != nil {
		t.Fatal(err)
	}

	res, err := svc.actorsAt(ActorsInput{
		Path: "internal/gate/gate.go", ExcludeSession: "sess-me",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Claims) != 2 {
		t.Fatalf("scoped claims=%+v want gate+subsystem only", res.Claims)
	}
	for _, c := range res.Claims {
		if c.SessionID == "sess-far" {
			t.Fatalf("irrelevant claim leaked: %+v", c)
		}
	}
	if len(res.RecentDecisions) != 1 || res.RecentDecisions[0].Title != "Gate stays advisory" {
		t.Fatalf("recent=%+v", res.RecentDecisions)
	}
	foundLineage := false
	for _, a := range res.Actors {
		if a.SessionID == "sess-a" && a.SpawnedBy == "agent:orch" && a.Model == "m1" {
			foundLineage = true
		}
	}
	if !foundLineage {
		t.Fatalf("actors lineage missing: %+v", res.Actors)
	}
	// Own claims excluded; unscoped = presence only, no decisions.
	res, err = svc.actorsAt(ActorsInput{ExcludeSession: "sess-a"}, now)
	if err != nil || len(res.Claims) != 2 || len(res.RecentDecisions) != 0 {
		t.Fatalf("unscoped=%+v err=%v", res, err)
	}
	// Window: a decision older than the window drops out. (Created
	// just now, so a negative-age window via tiny duration + future
	// now simulates it.)
	res, err = svc.actorsAt(ActorsInput{
		Path: "internal/gate/gate.go", ExcludeSession: "sess-me",
		Window: time.Hour,
	}, now.Add(2*time.Hour))
	if err != nil || len(res.RecentDecisions) != 0 {
		t.Fatalf("windowed recent=%+v err=%v", res.RecentDecisions, err)
	}

	// Session end releases its claims.
	if _, err := svc.EndSession("sess-a", "agent:a", "done"); err != nil {
		t.Fatal(err)
	}
	active, err := svc.ActiveClaims()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range active {
		if c.SessionID == "sess-a" {
			t.Fatalf("claim survived session end: %+v", c)
		}
	}
}

// Seed round-trip: active claims export/import/merge; expired and
// released claims are excluded and never revived.
func TestActorClaimsSeedRoundTrip(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	now := time.Now().UTC()
	live, err := svc.claimWorkAt(ClaimWorkInput{
		SessionID: "sess-a", Actor: "agent:a", Path: "internal/gate/**", TTL: 2 * time.Hour,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	dead, err := svc.claimWorkAt(ClaimWorkInput{
		SessionID: "sess-old", Actor: "agent:old", Path: "docs/**", TTL: time.Hour,
	}, now.Add(-2*time.Hour)) // already expired
	if err != nil {
		t.Fatal(err)
	}
	rel, err := svc.claimWorkAt(ClaimWorkInput{
		SessionID: "sess-r", Actor: "agent:r", Path: "cmd/**", TTL: 2 * time.Hour,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ReleaseClaim(rel.Claim.ID, "sess-r"); err != nil {
		t.Fatal(err)
	}

	doc, err := BuildSeedDocument(ctx, svc.store, ExportOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.ActorClaims) != 1 || doc.ActorClaims[0].ID != live.Claim.ID {
		t.Fatalf("export claims=%+v want only live", doc.ActorClaims)
	}
	// A claim that expired in transit is dropped on import.
	doc.ActorClaims = append(doc.ActorClaims, SeedActorClaim{
		ID: dead.Claim.ID, SessionID: "sess-old", Actor: "agent:old",
		Path: "docs/**", ClaimedAt: dead.Claim.ClaimedAt, ExpiresAt: dead.Claim.ExpiresAt,
	})
	st2, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	clone := New(st2)
	if _, err := clone.ImportSeedDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	active, err := clone.ActiveClaims()
	if err != nil || len(active) != 1 || active[0].ID != live.Claim.ID || active[0].Path != "internal/gate/**" {
		t.Fatalf("clone active=%+v err=%v", active, err)
	}
	// Merge back: existing claim skips, expired skips, no conflicts.
	sum, err := svc.MergeSeedDocument(ctx, doc)
	if err != nil || sum.HasConflicts() {
		t.Fatalf("merge=%+v err=%v", sum, err)
	}
}
