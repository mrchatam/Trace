package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/mrchatam/Trace/internal/store"
)

// Flight-recorder surface.
//
// Trace's graph answers "what does the project believe and why". The
// recorder answers "what actually happened, in what order, by whom".
// Domain writes already append events (entity.created, task.transition,
// review.result, ...), but until now an agent had no way to record its own
// actions — tool calls, commands, file edits, session boundaries — and no
// way to read the resulting timeline back. RecordEvent/Timeline close that
// loop over the same append-only events table. Recording is explicit:
// Trace does not capture transcripts or tool calls by itself; a harness
// (or the agent) reports each action as it happens.

// MaxRecordPayloadBytes caps one recorded payload. A recorder that accepts
// unbounded blobs becomes a transcript dump (and a secret leak); summaries
// plus small structured fields are the intended shape.
const MaxRecordPayloadBytes = 64 * 1024

// DefaultTimelineLimit / MaxTimelineLimit bound timeline reads.
const (
	DefaultTimelineLimit = 50
	MaxTimelineLimit     = 500
)

var recordTypePattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]*$`)

// Well-known recorder event types. Free-form types matching
// recordTypePattern are also accepted; these are the ones harnesses should
// prefer so timelines stay comparable across agents.
const (
	EventSessionStarted = "session.started"
	EventSessionEnded   = "session.ended"
	EventToolCall       = "tool.call"
	EventCommandRun     = "command.run"
	EventFileEdited     = "file.edited"
	EventAgentNote      = "agent.note"
)

// RecordInput is one flight-recorder entry reported by an agent/harness.
type RecordInput struct {
	// Type is the event type, e.g. tool.call, command.run, file.edited,
	// session.started, agent.note.
	Type string
	// TaskID scopes the event to a task (entity_type=task). Optional when
	// EntityType/EntityID or SessionID identify the subject instead.
	TaskID string
	// EntityType/EntityID scope the event to any graph entity.
	EntityType string
	EntityID   string
	// Actor identifies who acted (agent name, operator). Stamped into the
	// payload as "actor" when the payload does not already carry one.
	Actor string
	// SessionID groups events from one agent session. Stamped into the
	// payload as "session_id"; also usable as the entity when nothing else
	// scopes the event (entity_type=session).
	SessionID       string
	ParentSessionID string
	SpawnedBy       string
	Model           string
	// Summary is a one-line human description, stamped as "summary".
	Summary string
	// Payload is an optional JSON object with structured detail
	// (tool name, path, exit code, ...). Must be an object, not an array
	// or scalar, so actor/session/summary can be stamped alongside it.
	Payload json.RawMessage
}

// RecordedEvent is the wire shape of one recorder/timeline entry.
type RecordedEvent struct {
	ID         string          `json:"id"`
	TS         string          `json:"ts"`
	Type       string          `json:"type"`
	EntityType string          `json:"entity_type"`
	EntityID   string          `json:"entity_id"`
	Payload    json.RawMessage `json:"payload"`
}

func recordedEvent(e store.Event) RecordedEvent {
	payload := json.RawMessage(e.PayloadJSON)
	if len(payload) == 0 || !json.Valid(payload) {
		payload = json.RawMessage("{}")
	}
	return RecordedEvent{
		ID:         e.ID,
		TS:         e.TS,
		Type:       e.Type,
		EntityType: e.EntityType,
		EntityID:   e.EntityID,
		Payload:    payload,
	}
}

// RecordEvent appends one flight-recorder entry and returns it as stored.
func (s *Service) RecordEvent(ctx context.Context, in RecordInput) (RecordedEvent, error) {
	_ = ctx
	typ := strings.TrimSpace(in.Type)
	if typ == "" {
		return RecordedEvent{}, &ErrValidation{Msg: "record: type is required (e.g. tool.call, command.run, file.edited, session.started, agent.note)"}
	}
	if !recordTypePattern.MatchString(typ) {
		return RecordedEvent{}, &ErrValidation{Msg: fmt.Sprintf("record: type %q must match %s", typ, recordTypePattern.String())}
	}

	entityType := strings.TrimSpace(in.EntityType)
	entityID := strings.TrimSpace(in.EntityID)
	if taskID := strings.TrimSpace(in.TaskID); taskID != "" {
		if entityType != "" && entityType != EntityTask {
			return RecordedEvent{}, &ErrValidation{Msg: "record: task_id conflicts with entity_type " + entityType}
		}
		resolved, err := s.resolve(EntityTask, taskID)
		if err != nil {
			return RecordedEvent{}, err
		}
		if entityID != "" {
			other, err := s.resolve(EntityTask, entityID)
			if err != nil {
				return RecordedEvent{}, err
			}
			if other != resolved {
				return RecordedEvent{}, &ErrValidation{Msg: "record: task_id conflicts with entity_id"}
			}
		}
		entityType, entityID = EntityTask, resolved
	} else if entityType != "" && entityID != "" {
		var err error
		entityType, entityID, err = s.resolveEntityRef(entityType, entityID)
		if err != nil {
			return RecordedEvent{}, err
		}
	}
	if entityType == "" && entityID == "" && strings.TrimSpace(in.SessionID) != "" {
		entityType, entityID = "session", strings.TrimSpace(in.SessionID)
	}
	if entityType == "" || entityID == "" {
		return RecordedEvent{}, &ErrValidation{Msg: "record: scope the event with task_id, entity_type+entity_id, or session_id"}
	}

	payload := map[string]any{}
	if len(in.Payload) > 0 {
		if len(in.Payload) > MaxRecordPayloadBytes {
			return RecordedEvent{}, &ErrValidation{Msg: fmt.Sprintf("record: payload exceeds %d bytes; record a summary, not a transcript", MaxRecordPayloadBytes)}
		}
		if err := json.Unmarshal(in.Payload, &payload); err != nil {
			return RecordedEvent{}, &ErrValidation{Msg: "record: payload must be a JSON object"}
		}
		if payload == nil {
			payload = map[string]any{}
		}
	}
	stamp := func(key, value string) {
		if v := strings.TrimSpace(value); v != "" {
			if _, exists := payload[key]; !exists {
				payload[key] = v
			}
		}
	}
	stamp("actor", in.Actor)
	stamp("session_id", in.SessionID)
	stamp("parent_session_id", in.ParentSessionID)
	stamp("spawned_by", in.SpawnedBy)
	stamp("model", in.Model)
	stamp("summary", in.Summary)

	raw, err := json.Marshal(payload)
	if err != nil {
		return RecordedEvent{}, fmt.Errorf("record: encode payload: %w", err)
	}
	if err := s.ensureSession(in.SessionID, in.ParentSessionID, in.SpawnedBy, in.Actor, in.Model); err != nil {
		return RecordedEvent{}, err
	}
	ev, err := s.store.AppendEvent(store.Event{
		Type:        typ,
		EntityType:  entityType,
		EntityID:    entityID,
		PayloadJSON: string(raw),
	})
	if err != nil {
		return RecordedEvent{}, err
	}
	// Observed-affects: a reported file edit auto-links the touched
	// paths to their governing decisions.
	if typ == EventFileEdited {
		if err := s.ObserveTouchedPaths(ctx, payloadPaths(payload), "record", payloadCommit(payload)); err != nil {
			return RecordedEvent{}, err
		}
	}
	return recordedEvent(ev), nil
}

// TimelineInput selects a slice of the recorder history.
type TimelineInput struct {
	TaskID     string
	EntityType string
	EntityID   string
	// Limit caps returned entries (default 50, max 500). The most recent
	// entries win; results are always in chronological (insertion) order.
	Limit int
}

// Timeline returns recorder entries in chronological order. With a task or
// entity scope it returns that entity's history; unscoped it returns the
// most recent entries across the project.
func (s *Service) Timeline(ctx context.Context, in TimelineInput) ([]RecordedEvent, error) {
	_ = ctx
	limit := in.Limit
	if limit <= 0 {
		limit = DefaultTimelineLimit
	}
	if limit > MaxTimelineLimit {
		limit = MaxTimelineLimit
	}

	entityType := strings.TrimSpace(in.EntityType)
	entityID := strings.TrimSpace(in.EntityID)
	if taskID := strings.TrimSpace(in.TaskID); taskID != "" {
		resolved, err := s.resolve(EntityTask, taskID)
		if err != nil {
			return nil, err
		}
		entityType, entityID = EntityTask, resolved
	} else if entityType != "" && entityID != "" {
		var err error
		entityType, entityID, err = s.resolveEntityRef(entityType, entityID)
		if err != nil {
			return nil, err
		}
	}

	var events []store.Event
	var err error
	if entityType != "" || entityID != "" {
		if entityType == "" || entityID == "" {
			return nil, &ErrValidation{Msg: "timeline: entity_type and entity_id must be given together"}
		}
		events, err = s.store.ListEventsByEntity(entityType, entityID)
		if err != nil {
			return nil, err
		}
		if len(events) > limit {
			events = events[len(events)-limit:]
		}
	} else {
		events, err = s.store.ListRecentEvents(limit)
		if err != nil {
			return nil, err
		}
		// ListRecentEvents is newest-first; a timeline reads forward.
		for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
			events[i], events[j] = events[j], events[i]
		}
	}

	out := make([]RecordedEvent, 0, len(events))
	for _, e := range events {
		out = append(out, recordedEvent(e))
	}
	return out, nil
}
