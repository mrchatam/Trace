package retrieval_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/retrieval"
	"github.com/mrchatam/Trace/internal/store"
)

// Decisions-first: with many symbol hits for the same token, the decision
// still ranks first and survives a small limit (ranking is in SQL, so the
// LIMIT window itself is decisions-first, not a post-filter).
func TestSearchDecisionsFirstAndKindFilter(t *testing.T) {
	eng, st, svc := openEngine(t)
	ctx := context.Background()
	const token = "quixoticauth"

	dec, err := svc.CreateDecision(ctx, domain.DecisionInput{
		Title: "Unified " + token + " for every surface",
		Body:  strings.Repeat("governance rationale and context words ", 20) + token,
	})
	if err != nil {
		t.Fatalf("decision: %v", err)
	}
	task, err := svc.CreateTask(ctx, domain.TaskInput{Title: "Wire " + token})
	if err != nil {
		t.Fatalf("task: %v", err)
	}
	for i := 0; i < 10; i++ {
		path := fmt.Sprintf("src/auth%d.go", i)
		if _, err := st.UpsertFile(path, fmt.Sprintf("hash%d", i), nil); err != nil {
			t.Fatalf("file: %v", err)
		}
		if err := st.ReplaceFileSymbols(path, []store.Symbol{
			{Name: token, Kind: "function", StartLine: 1, EndLine: 2},
		}); err != nil {
			t.Fatalf("symbols: %v", err)
		}
	}

	hits, err := eng.Search(ctx, token, retrieval.SearchOptions{Limit: 3})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 3 || hits[0].EntityType != "decision" || hits[0].EntityID != dec.ID {
		t.Fatalf("decisions-first with limit=3: %+v", hits)
	}
	if hits[1].EntityType != "task" || hits[1].EntityID != task.ID {
		t.Fatalf("task should rank above symbols: %+v", hits)
	}
	if hits[2].EntityType != "symbol" {
		t.Fatalf("symbol should rank last: %+v", hits)
	}

	for kind, wantType := range map[string]string{
		retrieval.SearchKindDecision: "decision",
		retrieval.SearchKindTask:     "task",
		retrieval.SearchKindSymbol:   "symbol",
	} {
		kh, err := eng.Search(ctx, token, retrieval.SearchOptions{Kind: kind})
		if err != nil {
			t.Fatalf("Search kind=%s: %v", kind, err)
		}
		if len(kh) == 0 {
			t.Fatalf("kind=%s: no hits", kind)
		}
		for _, h := range kh {
			if h.EntityType != wantType {
				t.Fatalf("kind=%s leaked %s hit: %+v", kind, h.EntityType, kh)
			}
		}
	}

	if _, err := eng.Search(ctx, token, retrieval.SearchOptions{Kind: "file"}); err == nil ||
		!strings.Contains(err.Error(), "kind must be decision, task, symbol, or all") {
		t.Fatalf("invalid kind should error, got %v", err)
	}
}
