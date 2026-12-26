package store

import (
	"testing"
)

func TestDecisionReconsiderStoreRoundtrip(t *testing.T) {
	s, _ := openTempStore(t)

	dec, err := s.UpsertDecision(Decision{Title: "Use SQLite"})
	if err != nil {
		t.Fatal(err)
	}
	alt, err := s.InsertDecisionAlternative(DecisionAlternative{
		DecisionID: dec.ID, Title: "Postgres",
	})
	if err != nil {
		t.Fatal(err)
	}

	row, err := s.InsertDecisionReconsideration(DecisionReconsideration{
		DecisionID:  dec.ID,
		Trigger:     ReconsiderTriggerNewEvidence,
		Reason:      "new bench",
		RelatedType: "evidence",
		RelatedID:   "e1",
	})
	if err != nil {
		t.Fatalf("InsertDecisionReconsideration: %v", err)
	}
	if row.Status != ReconsiderStatusFired || row.ReconsiderAt == "" || row.CreatedAt == "" {
		t.Fatalf("defaults: %+v", row)
	}

	listed, err := s.ListDecisionReconsiderationsByDecisionID(dec.ID)
	if err != nil || len(listed) != 1 || listed[0].ID != row.ID {
		t.Fatalf("list: %+v err=%v", listed, err)
	}

	gotDec, err := s.GetDecision(dec.ID)
	if err != nil || gotDec.Title != "Use SQLite" {
		t.Fatalf("decision preserved: %+v err=%v", gotDec, err)
	}
	alts, err := s.ListDecisionAlternativesByDecisionID(dec.ID)
	if err != nil || len(alts) != 1 || alts[0].ID != alt.ID {
		t.Fatalf("alternatives preserved: %+v err=%v", alts, err)
	}

	if _, err := s.InsertDecisionReconsideration(DecisionReconsideration{Trigger: ReconsiderTriggerNewEvidence}); err == nil {
		t.Fatal("expected decision_id required")
	}
}
