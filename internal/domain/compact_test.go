package domain_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/store"
)

// seedCompactEvents lays down a timeline with known ages: old recorder
// noise on a task, an identical duplicate pair, and governance events
// older than everything (which must survive any compaction).
func seedCompactEvents(t *testing.T, st *store.Store) {
	t.Helper()
	evs := []store.Event{
		// Governance, oldest of all — never deletable.
		{ID: "gov-1", TS: "2025-01-01T00:00:00Z", Type: "decision.accepted", EntityType: "decision", EntityID: "d1", PayloadJSON: `{"title":"Unified auth"}`},
		{ID: "gov-2", TS: "2025-01-02T00:00:00Z", Type: "entity.created", EntityType: "decision", EntityID: "d1", PayloadJSON: `{"title":"Unified auth"}`},
		{ID: "gov-3", TS: "2025-01-03T00:00:00Z", Type: "entity.linked", EntityType: "task", EntityID: "t1", PayloadJSON: `{"rel":"decision_affects_task","from_type":"decision","from_id":"d1","to_type":"task","to_id":"t1"}`},
		{ID: "gov-4", TS: "2025-01-04T00:00:00Z", Type: "review.result", EntityType: "review", EntityID: "r1", PayloadJSON: `{"verdict":"pass"}`},
		{ID: "gov-5", TS: "2025-01-05T00:00:00Z", Type: "decision.accepted", EntityType: "decision", EntityID: "d1", PayloadJSON: `{"title":"Unified auth"}`}, // identical to gov-1: governance dedupe must NOT touch it
		// Old recorder noise on t1 (before cutoff).
		{ID: "old-1", TS: "2025-02-01T00:00:00Z", Type: "tool.call", EntityType: "task", EntityID: "t1", PayloadJSON: `{"tool":"read","path":"a.go"}`},
		{ID: "old-2", TS: "2025-02-02T00:00:00Z", Type: "command.run", EntityType: "task", EntityID: "t1", PayloadJSON: `{"command":"go test","exit":0}`},
		{ID: "old-3", TS: "2025-02-03T00:00:00Z", Type: "tool.call", EntityType: "task", EntityID: "t1", PayloadJSON: `{"path":"a.go","tool":"read"}`}, // dup of old-1, key order differs
		// Recent recorder events on t1 (after cutoff).
		{ID: "new-1", TS: "2026-12-01T00:00:00Z", Type: "tool.call", EntityType: "task", EntityID: "t1", PayloadJSON: `{"tool":"read","path":"b.go"}`},
		{ID: "new-2", TS: "2026-12-02T00:00:00Z", Type: "agent.note", EntityType: "task", EntityID: "t1", PayloadJSON: `{"summary":"still here"}`},
		// Lone old event on another entity: singleton, left alone.
		{ID: "lone-1", TS: "2025-02-01T00:00:00Z", Type: "agent.note", EntityType: "task", EntityID: "t2", PayloadJSON: `{"summary":"only one"}`},
	}
	for _, e := range evs {
		if _, err := st.AppendEvent(e); err != nil {
			t.Fatal(err)
		}
	}
}

func eventIDs(t *testing.T, st *store.Store) map[string]store.Event {
	t.Helper()
	all, err := st.ListAllEvents()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]store.Event{}
	for _, e := range all {
		out[e.ID] = e
	}
	return out
}

func TestCompactBeforeProtectsGovernanceAndDedupes(t *testing.T) {
	svc, st := openDomain(t)
	seedCompactEvents(t, st)
	before := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	// Dry-run first: identical report, nothing written.
	dry, err := svc.CompactTimeline(context.Background(), domain.CompactInput{Before: &before, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(eventIDs(t, st)); got != 11 {
		t.Fatalf("dry-run changed events: %d want 11", got)
	}
	if dry.Protected != 5 || dry.Compacted != 2 || dry.Deduped != 1 || dry.SummariesCreated != 1 || dry.SkippedSingletons != 1 {
		t.Fatalf("dry report: %+v", dry)
	}
	if dry.Remaining != 11-3+1 {
		t.Fatalf("dry remaining %d want 9", dry.Remaining)
	}

	rep, err := svc.CompactTimeline(context.Background(), domain.CompactInput{Before: &before, Actor: "agent:test"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Compacted != dry.Compacted || rep.Deduped != dry.Deduped || rep.Remaining != dry.Remaining {
		t.Fatalf("real %+v != dry %+v", rep, dry)
	}
	ids := eventIDs(t, st)
	if len(ids) != rep.Remaining {
		t.Fatalf("events %d want remaining %d", len(ids), rep.Remaining)
	}
	for _, id := range []string{"gov-1", "gov-2", "gov-3", "gov-4", "gov-5", "new-1", "new-2", "lone-1"} {
		if _, ok := ids[id]; !ok {
			t.Fatalf("event %s must survive compaction", id)
		}
	}
	for _, id := range []string{"old-1", "old-2", "old-3"} {
		if _, ok := ids[id]; ok {
			t.Fatalf("event %s should be compacted away", id)
		}
	}
	// Exactly one summary, on t1, carrying counts/range/types.
	var summaries []store.Event
	for _, e := range ids {
		if e.Type == domain.EventTimelineCompacted {
			summaries = append(summaries, e)
		}
	}
	if len(summaries) != 1 || summaries[0].EntityID != "t1" {
		t.Fatalf("summaries: %+v", summaries)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(summaries[0].PayloadJSON), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["compacted_count"] != float64(2) || payload["deduped_count"] != float64(1) ||
		payload["from_ts"] != "2025-02-01T00:00:00Z" || payload["to_ts"] != "2025-02-03T00:00:00Z" ||
		payload["actor"] != "agent:test" {
		t.Fatalf("summary payload: %v", payload)
	}
	if summaries[0].TS != "2025-02-03T00:00:00Z" {
		t.Fatalf("summary ts %q want last covered ts", summaries[0].TS)
	}

	// Idempotent: a second run finds nothing (summary itself protected).
	again, err := svc.CompactTimeline(context.Background(), domain.CompactInput{Before: &before})
	if err != nil {
		t.Fatal(err)
	}
	if again.Compacted != 0 || again.Deduped != 0 || again.SummariesCreated != 0 || again.Protected != 6 {
		t.Fatalf("second run not a no-op: %+v", again)
	}
}

func TestCompactKeepNewest(t *testing.T) {
	svc, st := openDomain(t)
	seedCompactEvents(t, st)
	keep := 2 // newest 2 recorder events: new-1, new-2 (lone-1 inserted last but older ts; insertion order rules)
	// Recorder insertion order: old-1,old-2,old-3(dup),new-1,new-2,lone-1.
	// Keep 2 = new-2 + lone-1 survive; old-1,old-2,new-1 summarized, old-3 deduped.
	rep, err := svc.CompactTimeline(context.Background(), domain.CompactInput{Keep: &keep})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Protected != 5 || rep.Deduped != 1 || rep.Compacted != 3 {
		t.Fatalf("keep report: %+v", rep)
	}
	ids := eventIDs(t, st)
	for _, id := range []string{"gov-1", "gov-5", "new-2", "lone-1"} {
		if _, ok := ids[id]; !ok {
			t.Fatalf("event %s must survive --keep", id)
		}
	}
	if _, ok := ids["new-1"]; ok {
		t.Fatal("new-1 beyond keep window should be summarized")
	}
}

func TestCompactValidation(t *testing.T) {
	svc, _ := openDomain(t)
	if _, err := svc.CompactTimeline(context.Background(), domain.CompactInput{}); err == nil ||
		!strings.Contains(err.Error(), "--before") {
		t.Fatalf("no policy: %v", err)
	}
	neg := -1
	if _, err := svc.CompactTimeline(context.Background(), domain.CompactInput{Keep: &neg}); err == nil {
		t.Fatal("negative keep accepted")
	}
}

// A compacted timeline must seed round-trip: summary + governance
// events export with --include-events and import verbatim.
func TestCompactSeedRoundTrip(t *testing.T) {
	svc, st := openDomain(t)
	ctx := context.Background()
	task, err := svc.CreateTask(ctx, domain.TaskInput{Title: "Recorder host"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Decide(ctx, domain.DecideInput{
		Title: "Keep governance", Rule: "never compact decisions", Why: "record is the product",
		Actor: "agent:test", Authority: "agent", AppliesTo: []string{"internal/**"},
	}); err != nil {
		t.Fatal(err)
	}
	for i, ts := range []string{"2025-01-01T00:00:00Z", "2025-01-02T00:00:00Z", "2025-01-03T00:00:00Z"} {
		if _, err := st.AppendEvent(store.Event{
			ID: "noise-" + ts[:10], TS: ts, Type: "tool.call",
			EntityType: "task", EntityID: task.ID,
			PayloadJSON: `{"tool":"read","n":` + string(rune('0'+i)) + `}`,
		}); err != nil {
			t.Fatal(err)
		}
	}
	before := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rep, err := svc.CompactTimeline(ctx, domain.CompactInput{Before: &before})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Compacted != 3 || rep.SummariesCreated != 1 {
		t.Fatalf("compact: %+v", rep)
	}
	doc, err := domain.BuildSeedDocument(ctx, st, domain.ExportOpts{IncludeEvents: true})
	if err != nil {
		t.Fatal(err)
	}
	var sawSummary, sawDecision bool
	for _, e := range doc.Events {
		if e.Type == domain.EventTimelineCompacted {
			sawSummary = true
		}
		if strings.HasPrefix(e.Type, "decision.") {
			sawDecision = true
		}
		if strings.HasPrefix(e.ID, "noise-") {
			t.Fatalf("compacted event %s still exported", e.ID)
		}
	}
	if !sawSummary || !sawDecision {
		t.Fatalf("export missing summary/decision: summary=%v decision=%v", sawSummary, sawDecision)
	}

	svc2, st2 := openDomain(t)
	if _, err := svc2.ImportSeedDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	imported := eventIDs(t, st2)
	if len(imported) != len(doc.Events) {
		t.Fatalf("imported %d events, exported %d", len(imported), len(doc.Events))
	}
	found := false
	for _, e := range imported {
		if e.Type == domain.EventTimelineCompacted && strings.Contains(e.PayloadJSON, `"compacted_count":3`) {
			found = true
		}
	}
	if !found {
		t.Fatal("summary event did not round-trip")
	}
	// Re-import is idempotent (no duplicate summaries).
	if _, err := svc2.ImportSeedDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	if got := len(eventIDs(t, st2)); got != len(doc.Events) {
		t.Fatalf("re-import duplicated events: %d want %d", got, len(doc.Events))
	}
}
