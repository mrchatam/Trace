package domain

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/store"
)

// Observed-affects: reported edits auto-link to governing decisions
// only; impact shows declared vs observed; seed round-trip preserves;
// supersede surfaces blast radius.
func TestObservedAffectsLogging(t *testing.T) {
	ctx := context.Background()
	svc := newGovernanceService(t)
	auth, err := svc.Decide(ctx, DecideInput{
		Title: "Unified auth", Rule: "One signup/login for all roles",
		Why: "one identity system", Authority: "user",
		AppliesTo: []string{"auth/**"}, Actor: "user:ali",
	})
	if err != nil {
		t.Fatal(err)
	}
	other, err := svc.Decide(ctx, DecideInput{
		Title: "Work grid", Rule: "Grid, no carousel", Why: "scannable",
		Authority: "agent", Layer: intPtr(1),
		AppliesTo: []string{"app/work/**"}, Actor: "agent:a",
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = other

	// Record governed + unrelated edits (twice governed: dedupe+count).
	for i := 0; i < 2; i++ {
		if _, err := svc.RecordEvent(ctx, RecordInput{
			Type: EventFileEdited, SessionID: "s1", Actor: "agent:a",
			Payload: json.RawMessage(`{"path":"auth/login.go","commit":"abc123"}`),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.RecordEvent(ctx, RecordInput{
		Type: EventFileEdited, SessionID: "s1", Actor: "agent:a",
		Payload: json.RawMessage(`{"paths":["README.md","app/work/page.tsx"]}`),
	}); err != nil {
		t.Fatal(err)
	}

	rep, err := svc.ImpactReport(ctx, auth.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.DeclaredAppliesTo) != 1 || rep.DeclaredAppliesTo[0] != "auth/**" {
		t.Fatalf("declared=%v", rep.DeclaredAppliesTo)
	}
	if rep.ObservedCount != 1 || len(rep.ObservedFiles) != 1 ||
		rep.ObservedFiles[0].Path != "auth/login.go" ||
		rep.ObservedFiles[0].TouchCount != 2 ||
		rep.ObservedFiles[0].LastCommit != "abc123" {
		t.Fatalf("observed=%+v, want only auth/login.go x2 abc123", rep.ObservedFiles)
	}
	repOther, err := svc.ImpactReport(ctx, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if repOther.ObservedCount != 1 || repOther.ObservedFiles[0].Path != "app/work/page.tsx" {
		t.Fatalf("other observed=%+v", repOther.ObservedFiles)
	}

	// Seed round-trip into a fresh store preserves observed rows.
	doc, err := BuildSeedDocument(ctx, svc.store, ExportOpts{IncludeEvents: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.DecisionObservedFiles) != 2 {
		t.Fatalf("seed observed=%+v, want 2", doc.DecisionObservedFiles)
	}
	st2, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	clone := New(st2)
	if _, err := clone.ImportSeedDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	repClone, err := clone.ImpactReport(ctx, auth.ID)
	if err != nil {
		t.Fatal(err)
	}
	if repClone.ObservedCount != 1 || repClone.ObservedFiles[0].TouchCount != 2 ||
		repClone.ObservedFiles[0].FirstSeenAt != rep.ObservedFiles[0].FirstSeenAt {
		t.Fatalf("clone observed=%+v want verbatim %+v", repClone.ObservedFiles, rep.ObservedFiles)
	}

	// Supersede (agent decision) surfaces observed blast radius.
	succ, err := svc.Supersede(ctx, ChangeInput{
		DecisionID: other.ID, Rule: "List, no carousel",
		Why: "grid cropped screenshots", Actor: "agent:b",
	})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(succ.Warnings, "\n")
	if !strings.Contains(joined, "observed blast radius: 1 file(s)") ||
		!strings.Contains(joined, "app/work/page.tsx") {
		t.Fatalf("supersede warnings missing blast radius: %q", joined)
	}
	// Propose against user decision also surfaces it.
	prop, err := svc.ProposeChange(ctx, ChangeInput{
		DecisionID: auth.ID, Rule: "SSO for admins", Why: "enterprise",
		Actor: "agent:b",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(prop.Warnings, "\n"), "auth/login.go") {
		t.Fatalf("propose warnings missing blast radius: %v", prop.Warnings)
	}
}
