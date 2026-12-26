package domain_test

import (
	"context"
	"testing"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/store"
)

func TestInvalidateAssumptionSetsStaleAndKeepsRow(t *testing.T) {
	svc, st := openDomain(t)
	ctx := context.Background()

	a, err := svc.CreateAssumption(ctx, domain.AssumptionInput{Title: "CGO free"})
	if err != nil {
		t.Fatal(err)
	}
	out, disc, err := svc.InvalidateAssumption(ctx, a.ID, domain.InvalidateAssumptionInput{
		Status: store.StatusStale,
		Reason: "modernc still required",
	})
	if err != nil {
		t.Fatalf("InvalidateAssumption: %v", err)
	}
	if disc != nil {
		t.Fatal("no discovery expected")
	}
	if out.Status != store.StatusStale {
		t.Fatalf("status: %+v", out)
	}
	got, err := svc.GetAssumption(ctx, a.ID)
	if err != nil || got.Status != store.StatusStale || got.Title != "CGO free" {
		t.Fatalf("row kept: %+v err=%v", got, err)
	}
	evs, err := st.ListEventsByEntity(domain.EntityAssumption, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, e := range evs {
		if e.Type == domain.EventAssumptionInvalidated {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing assumption.invalidated: %+v", evs)
	}

	if _, _, err := svc.InvalidateAssumption(ctx, a.ID, domain.InvalidateAssumptionInput{
		Status: store.StatusActive,
		Reason: "revive",
	}); err == nil {
		t.Fatal("revive to ACTIVE must fail")
	}
}

func TestInvalidateAssumptionSupersededNoDelete(t *testing.T) {
	svc, _ := openDomain(t)
	ctx := context.Background()

	a, err := svc.CreateAssumption(ctx, domain.AssumptionInput{Title: "old"})
	if err != nil {
		t.Fatal(err)
	}
	repl, err := svc.CreateAssumption(ctx, domain.AssumptionInput{Title: "new"})
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := svc.InvalidateAssumption(ctx, a.ID, domain.InvalidateAssumptionInput{
		Status:       store.StatusSuperseded,
		Reason:       "replaced",
		SupersededBy: repl.ID,
	})
	if err != nil {
		t.Fatalf("InvalidateAssumption: %v", err)
	}
	if out.Status != store.StatusSuperseded {
		t.Fatalf("status: %+v", out)
	}
	got, err := svc.GetAssumption(ctx, a.ID)
	if err != nil || got.ID != a.ID {
		t.Fatalf("must not delete: %+v err=%v", got, err)
	}
	if _, _, err := svc.InvalidateAssumption(ctx, a.ID, domain.InvalidateAssumptionInput{
		Status: store.StatusStale,
		Reason: "back",
	}); err == nil {
		t.Fatal("SUPERSEDED is terminal")
	}
}

func TestInvalidateAssumptionEmitsImpactFindingOnLinkedDecision(t *testing.T) {
	svc, st := openDomain(t)
	ctx := context.Background()

	dec, err := svc.CreateDecision(ctx, domain.DecisionInput{Title: "SQLite"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := svc.CreateAssumption(ctx, domain.AssumptionInput{
		Title:       "local-first",
		DecisionIDs: []string{dec.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, _, err = svc.InvalidateAssumption(ctx, a.ID, domain.InvalidateAssumptionInput{
		Status: store.StatusStale,
		Reason: "hosting considered",
	})
	if err != nil {
		t.Fatalf("InvalidateAssumption: %v", err)
	}

	findings, err := svc.ListImpactFindings(ctx, dec.ID)
	if err != nil || len(findings) != 1 {
		t.Fatalf("findings: %+v err=%v", findings, err)
	}
	f := findings[0]
	if f.Kind != domain.FindingKindInvalidatedAssumption || f.ImpactClass != domain.ImpactClassCaution {
		t.Fatalf("finding: %+v", f)
	}
	if f.Uncertainty != domain.UncertaintyUNKNOWN || f.RelatedType != domain.EntityAssumption || f.RelatedID != a.ID {
		t.Fatalf("finding related: %+v", f)
	}

	recs, err := st.ListDecisionReconsiderationsByDecisionID(dec.ID)
	if err != nil || len(recs) != 1 {
		t.Fatalf("reconsiderations: %+v err=%v", recs, err)
	}
	if recs[0].Trigger != store.ReconsiderTriggerInvalidatedAssumption || recs[0].Status != store.ReconsiderStatusFired {
		t.Fatalf("reconsider: %+v", recs[0])
	}

	gotDec, err := svc.GetDecision(ctx, dec.ID)
	if err != nil || gotDec.Status != store.StatusActive {
		t.Fatalf("decision not auto-stale: %+v err=%v", gotDec, err)
	}
}

func TestInvalidateAssumptionOptionalPlanAffectingDiscovery(t *testing.T) {
	svc, _ := openDomain(t)
	ctx := context.Background()

	task, err := svc.CreateTask(ctx, domain.TaskInput{Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := svc.CreateAssumption(ctx, domain.AssumptionInput{Title: "assume"})
	if err != nil {
		t.Fatal(err)
	}

	_, _, err = svc.InvalidateAssumption(ctx, a.ID, domain.InvalidateAssumptionInput{
		Status:         store.StatusStale,
		Reason:         "disproved",
		EmitDiscovery:  true,
		DiscoveryTitle: "",
	})
	if err == nil {
		t.Fatal("EmitDiscovery without title must fail")
	}

	out, disc, err := svc.InvalidateAssumption(ctx, a.ID, domain.InvalidateAssumptionInput{
		Status:         store.StatusStale,
		Reason:         "disproved",
		EmitDiscovery:  true,
		DiscoveryTitle: "assumption failed",
		DiscoveryBody:  "bench",
		TaskIDs:        []string{task.ID},
	})
	if err != nil {
		t.Fatalf("InvalidateAssumption: %v", err)
	}
	if disc == nil || disc.Severity != domain.SeverityPlanAffecting || disc.Title != "assumption failed" {
		t.Fatalf("discovery: %+v", disc)
	}
	if out.Status != store.StatusStale {
		t.Fatalf("assumption: %+v", out)
	}
	links, err := svc.ListLinksFrom(ctx, domain.EntityDiscovery, disc.ID)
	if err != nil {
		t.Fatal(err)
	}
	var sawInvalidate, sawMentions bool
	for _, l := range links {
		if l.Rel == domain.RelDiscoveryInvalidatesAssumption && l.ToID == a.ID {
			sawInvalidate = true
		}
		if l.Rel == domain.RelDiscoveryMentionsTask && l.ToID == task.ID {
			sawMentions = true
		}
	}
	if !sawInvalidate || !sawMentions {
		t.Fatalf("discovery links: %+v", links)
	}
}

func TestDecisionReconsiderPreservesDecisionAndAlternatives(t *testing.T) {
	svc, st := openDomain(t)
	ctx := context.Background()

	dec, err := svc.CreateDecision(ctx, domain.DecisionInput{Title: "SQLite"})
	if err != nil {
		t.Fatal(err)
	}
	alt, err := svc.AddDecisionAlternative(ctx, dec.ID, domain.AlternativeInput{
		Title: "Postgres", Body: "hosted",
	})
	if err != nil {
		t.Fatal(err)
	}

	row, err := svc.RecordDecisionReconsideration(ctx, dec.ID, domain.ReconsiderationInput{
		Trigger:     store.ReconsiderTriggerNewEvidence,
		Reason:      "new latency numbers",
		RelatedType: domain.EntityEvidence,
		RelatedID:   "e1",
	})
	if err != nil {
		t.Fatalf("RecordDecisionReconsideration: %v", err)
	}
	if row.Status != store.ReconsiderStatusFired || row.DecisionID != dec.ID {
		t.Fatalf("row: %+v", row)
	}

	got, err := svc.GetDecision(ctx, dec.ID)
	if err != nil || got.Title != "SQLite" {
		t.Fatalf("decision preserved: %+v err=%v", got, err)
	}
	alts, err := svc.ListDecisionAlternatives(ctx, dec.ID)
	if err != nil || len(alts) != 1 || alts[0].ID != alt.ID {
		t.Fatalf("alternatives preserved: %+v err=%v", alts, err)
	}
	listed, err := st.ListDecisionReconsiderationsByDecisionID(dec.ID)
	if err != nil || len(listed) != 1 {
		t.Fatalf("reconsiderations: %+v err=%v", listed, err)
	}
	evs, err := st.ListEventsByEntity(domain.EntityDecision, dec.ID)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, e := range evs {
		if e.Type == domain.EventDecisionReconsider {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing decision.reconsider: %+v", evs)
	}
}
