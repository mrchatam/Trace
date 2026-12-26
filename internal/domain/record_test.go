package domain_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/store"
)

func TestRecordAndTimeline(t *testing.T) {
	svc, _ := openDomain(t)
	ctx := context.Background()

	goal, err := svc.CreateGoal(ctx, domain.GoalInput{Title: "Harden auth"})
	if err != nil {
		t.Fatal(err)
	}
	task, err := svc.CreateTask(ctx, domain.TaskInput{Title: "Audit cookie flags", GoalID: &goal.ID})
	if err != nil {
		t.Fatal(err)
	}

	for _, in := range []domain.RecordInput{
		{Type: domain.EventSessionStarted, TaskID: task.ID, Actor: "agent-a", SessionID: "s1", Summary: "start"},
		{Type: domain.EventToolCall, TaskID: task.ID, Actor: "agent-a", SessionID: "s1", Summary: "read file", Payload: json.RawMessage(`{"tool":"read","path":"auth/session.go"}`)},
		{Type: domain.EventCommandRun, TaskID: task.ID, Actor: "agent-a", SessionID: "s1", Payload: json.RawMessage(`{"command":"go test ./...","exit":0}`)},
	} {
		ev, err := svc.RecordEvent(ctx, in)
		if err != nil {
			t.Fatalf("RecordEvent(%s): %v", in.Type, err)
		}
		if ev.TS == "" || !strings.Contains(ev.TS, ".") {
			t.Fatalf("event ts %q: want sub-second precision", ev.TS)
		}
		var payload map[string]any
		if err := json.Unmarshal(ev.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if payload["actor"] != "agent-a" || payload["session_id"] != "s1" {
			t.Fatalf("payload not stamped: %s", ev.Payload)
		}
	}

	events, err := svc.Timeline(ctx, domain.TimelineInput{TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"entity.created", "session.started", "tool.call", "command.run"}
	if len(events) != len(want) {
		t.Fatalf("timeline len %d want %d: %+v", len(events), len(want), events)
	}
	for i, w := range want {
		if events[i].Type != w {
			t.Fatalf("timeline[%d]=%s want %s (insertion order)", i, events[i].Type, w)
		}
	}

	// Unscoped timeline: most recent, chronological.
	recent, err := svc.Timeline(ctx, domain.TimelineInput{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 2 || recent[0].Type != "tool.call" || recent[1].Type != "command.run" {
		t.Fatalf("recent timeline: %+v", recent)
	}
}

func TestRecordValidation(t *testing.T) {
	svc, _ := openDomain(t)
	ctx := context.Background()
	task, err := svc.CreateTask(ctx, domain.TaskInput{Title: "T"})
	if err != nil {
		t.Fatal(err)
	}
	cases := []domain.RecordInput{
		{TaskID: task.ID},                     // no type
		{Type: "Tool Call!", TaskID: task.ID}, // bad type
		{Type: domain.EventToolCall},          // unscoped
		{Type: domain.EventToolCall, TaskID: task.ID, Payload: json.RawMessage(`[1,2]`)}, // non-object payload
		{Type: domain.EventToolCall, TaskID: task.ID, EntityType: "goal", EntityID: "x"}, // conflicting scope
	}
	for i, in := range cases {
		if _, err := svc.RecordEvent(ctx, in); err == nil {
			t.Fatalf("case %d: want error, got nil (%+v)", i, in)
		}
	}
	// Session-only scope is valid.
	if _, err := svc.RecordEvent(ctx, domain.RecordInput{Type: domain.EventSessionStarted, SessionID: "s9"}); err != nil {
		t.Fatalf("session-scoped record: %v", err)
	}
}

func TestSeedEventsRoundTrip(t *testing.T) {
	svc, st := openDomain(t)
	ctx := context.Background()
	task, err := svc.CreateTask(ctx, domain.TaskInput{Title: "Audit cookie flags"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RecordEvent(ctx, domain.RecordInput{
		Type: domain.EventToolCall, TaskID: task.ID, Actor: "agent-a", Summary: "read",
	}); err != nil {
		t.Fatal(err)
	}

	// Default export: graph only, no history.
	doc, err := domain.BuildSeedDocument(ctx, st, domain.ExportOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Events) != 0 {
		t.Fatalf("default export leaked %d events", len(doc.Events))
	}

	// Opt-in export carries the recorder history verbatim.
	doc, err = domain.BuildSeedDocument(ctx, st, domain.ExportOpts{IncludeEvents: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Events) != 2 { // entity.created + tool.call
		t.Fatalf("exported events %d want 2", len(doc.Events))
	}

	cloneSvc, _ := openDomain(t)
	summary, err := cloneSvc.ImportSeedDocument(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Events != 2 {
		t.Fatalf("imported events %d want 2", summary.Events)
	}
	// Re-import is idempotent and mints no duplicate entity.created.
	summary, err = cloneSvc.ImportSeedDocument(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Events != 0 {
		t.Fatalf("re-imported events %d want 0", summary.Events)
	}
	events, err := cloneSvc.Timeline(ctx, domain.TimelineInput{TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Type != "entity.created" || events[1].Type != "tool.call" {
		t.Fatalf("clone timeline: %+v", events)
	}
	// Original timestamps preserved.
	if events[1].TS != doc.Events[1].TS {
		t.Fatalf("ts not preserved: %s vs %s", events[1].TS, doc.Events[1].TS)
	}
}

func TestEventInsertionOrderBeatsTimestampTies(t *testing.T) {
	_, st := openDomain(t)
	// Same timestamp, ids in reverse lexical order: ts+id ordering (the old
	// behaviour) would return these backwards.
	for _, id := range []string{"zzzz-first", "aaaa-second", "mmmm-third"} {
		if _, err := st.AppendEvent(store.Event{
			ID: id, TS: "2026-01-01T00:00:00Z", Type: "tool.call",
			EntityType: "task", EntityID: "t1", PayloadJSON: "{}",
		}); err != nil {
			t.Fatal(err)
		}
	}
	events, err := st.ListEventsByEntity("task", "t1")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"zzzz-first", "aaaa-second", "mmmm-third"}
	for i, w := range want {
		if events[i].ID != w {
			t.Fatalf("events[%d]=%s want %s", i, events[i].ID, w)
		}
	}
}
