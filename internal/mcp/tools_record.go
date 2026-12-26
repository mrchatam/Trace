package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mrchatam/Trace/internal/domain"
)

// RecordInput mirrors `trace record`. Payload is a JSON object passed as a
// nested object (not a string) so agents report structured detail directly.
type RecordInput struct {
	Project    string         `json:"project,omitempty" jsonschema:"optional project root override"`
	Type       string         `json:"type" jsonschema:"event type: tool.call|command.run|file.edited|session.started|session.ended|agent.note or other lowercase dotted type"`
	TaskID     string         `json:"task_id,omitempty" jsonschema:"task UUID this event belongs to"`
	EntityType string         `json:"entity_type,omitempty" jsonschema:"entity type (with entity_id)"`
	EntityID   string         `json:"entity_id,omitempty" jsonschema:"entity id (with entity_type)"`
	Actor      string         `json:"actor,omitempty" jsonschema:"who acted (agent/operator name)"`
	SessionID  string         `json:"session_id,omitempty" jsonschema:"agent session id grouping this session's events"`
	Summary    string         `json:"summary,omitempty" jsonschema:"one-line description of the action"`
	Payload    map[string]any `json:"payload,omitempty" jsonschema:"structured detail object (tool, path, exit code, ...); summaries, not transcripts"`
}

func (s *Server) toolRecord(ctx context.Context, _ *sdkmcp.CallToolRequest, in RecordInput) (*sdkmcp.CallToolResult, any, error) {
	_, st, err := s.openStore(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	if err := assertMCPToolAllowed(ctx, st, "trace_record"); err != nil {
		return nil, nil, err
	}

	rec := domain.RecordInput{
		Type:       in.Type,
		TaskID:     in.TaskID,
		EntityType: in.EntityType,
		EntityID:   in.EntityID,
		Actor:      in.Actor,
		SessionID:  in.SessionID,
		Summary:    in.Summary,
	}
	if in.Payload != nil {
		raw, err := json.Marshal(in.Payload)
		if err != nil {
			return nil, nil, fmt.Errorf("trace_record: %w", err)
		}
		rec.Payload = raw
	}
	ev, err := domain.New(st).RecordEvent(ctx, rec)
	if err != nil {
		return nil, nil, wrapToolErr("trace_record", err)
	}
	b, err := json.Marshal(map[string]any{"ok": true, "event": ev})
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(b)), nil, nil
}

// TimelineInput mirrors `trace timeline`.
type TimelineInput struct {
	Project    string  `json:"project,omitempty" jsonschema:"optional project root override"`
	TaskID     string  `json:"task_id,omitempty" jsonschema:"only events for this task UUID"`
	EntityType string  `json:"entity_type,omitempty" jsonschema:"entity type (with entity_id)"`
	EntityID   string  `json:"entity_id,omitempty" jsonschema:"entity id (with entity_type)"`
	Limit      float64 `json:"limit,omitempty" jsonschema:"max entries (default 50, cap 500); most recent win, returned chronological"`
}

func (s *Server) toolTimeline(ctx context.Context, _ *sdkmcp.CallToolRequest, in TimelineInput) (*sdkmcp.CallToolResult, any, error) {
	_, st, err := s.openStore(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	if err := assertMCPToolAllowed(ctx, st, "trace_timeline"); err != nil {
		return nil, nil, err
	}

	events, err := domain.New(st).Timeline(ctx, domain.TimelineInput{
		TaskID:     in.TaskID,
		EntityType: in.EntityType,
		EntityID:   in.EntityID,
		Limit:      int(in.Limit),
	})
	if err != nil {
		return nil, nil, wrapToolErr("trace_timeline", err)
	}
	if events == nil {
		events = []domain.RecordedEvent{}
	}
	b, err := json.Marshal(map[string]any{"ok": true, "events": events, "count": len(events)})
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(b)), nil, nil
}
