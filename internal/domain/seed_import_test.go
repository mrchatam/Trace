package domain_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/store"
)

func TestSeedImportReconsiderationRoundTrip(t *testing.T) {
	_, st := openDomain(t)
	seedReconsideration(t, st)

	doc1, err := domain.BuildSeedDocument(context.Background(), st, domain.ExportOpts{})
	if err != nil {
		t.Fatalf("export1: %v", err)
	}

	svc2, st2 := openDomain(t)
	if _, err := svc2.ImportSeedDocument(context.Background(), doc1); err != nil {
		t.Fatalf("import1: %v", err)
	}

	doc2, err := domain.BuildSeedDocument(context.Background(), st2, domain.ExportOpts{})
	if err != nil {
		t.Fatalf("export2: %v", err)
	}

	svc3, st3 := openDomain(t)
	if _, err := svc3.ImportSeedDocument(context.Background(), doc2); err != nil {
		t.Fatalf("import2: %v", err)
	}

	assertReconsiderationIDs(t, st3)

	// Idempotent re-import must not duplicate rows.
	before, err := countReconsiderationRows(st3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc3.ImportSeedDocument(context.Background(), doc2); err != nil {
		t.Fatalf("re-import: %v", err)
	}
	after, err := countReconsiderationRows(st3)
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatalf("re-import duplicated rows: before=%+v after=%+v", before, after)
	}
}

func assertReconsiderationIDs(t *testing.T, st *store.Store) {
	t.Helper()
	checks := []struct {
		name string
		fn   func() error
	}{
		{"reconsideration", func() error { _, err := st.GetDecisionReconsideration(seedRecon); return err }},
	}
	for _, c := range checks {
		if err := c.fn(); err != nil {
			t.Fatalf("%s id missing: %v", c.name, err)
		}
	}

}

type reconsiderationRowCounts struct {
	reconsiderations int
}

func countReconsiderationRows(st *store.Store) (reconsiderationRowCounts, error) {
	var c reconsiderationRowCounts
	r, err := st.ListAllDecisionReconsiderations()
	if err != nil {
		return c, err
	}
	c.reconsiderations = len(r)
	return c, nil
}

func TestSeedImportReconsiderationRoundTripJSON(t *testing.T) {
	// Ensure JSON marshal/unmarshal round-trip preserves reconsiderations.
	_, st := openDomain(t)
	seedReconsideration(t, st)
	doc, err := domain.BuildSeedDocument(context.Background(), st, domain.ExportOpts{})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var decoded domain.SeedDocument
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.DecisionReconsiderations) != 1 {
		t.Fatalf("decoded reconsiderations: %d", len(decoded.DecisionReconsiderations))
	}
}
