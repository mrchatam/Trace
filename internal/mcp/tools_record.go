package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mrchatam/Trace/internal/config"
	"github.com/mrchatam/Trace/internal/domain"
)

// RecordInput mirrors `trace record`. Payload is a JSON object passed as a
// nested object (not a string) so agents report structured detail directly.
type RecordInput struct {
	Project         string         `json:"project,omitempty" jsonschema:"optional project root override"`
	Type            string         `json:"type" jsonschema:"event type: tool.call|command.run|file.edited|session.started|session.ended|agent.note or other lowercase dotted type"`
	TaskID          string         `json:"task_id,omitempty" jsonschema:"task ref this event belongs to: short id T<n>, UUID, UUID prefix >=6 chars, or exact title"`
	EntityType      string         `json:"entity_type,omitempty" jsonschema:"entity type (with entity_id)"`
	EntityID        string         `json:"entity_id,omitempty" jsonschema:"entity ref (with entity_type): short id, UUID, UUID prefix >=6 chars, or exact title"`
	Actor           string         `json:"actor,omitempty" jsonschema:"who acted (agent/operator name; default: .trace/config.json actor)"`
	SessionID       string         `json:"session_id,omitempty" jsonschema:"agent session id (default TRACE_SESSION_ID/config)"`
	ParentSessionID string         `json:"parent_session_id,omitempty" jsonschema:"parent session id (spawn lineage)"`
	SpawnedBy       string         `json:"spawned_by,omitempty" jsonschema:"actor that spawned this session"`
	Summary         string         `json:"summary,omitempty" jsonschema:"one-line description of the action"`
	Payload         map[string]any `json:"payload,omitempty" jsonschema:"structured detail object (tool, path, exit code, ...); summaries, not transcripts"`
}

func (s *Server) toolRecord(ctx context.Context, _ *sdkmcp.CallToolRequest, in RecordInput) (*sdkmcp.CallToolResult, any, error) {
	abs, st, err := s.openStore(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	cfg, _, err := config.Load(abs)
	if err != nil {
		return nil, nil, fmt.Errorf("trace_record: %w", err)
	}
	in.Actor = cfg.ApplyActorDefault(in.Actor)
	ident := cfg.ResolveSessionIdentity()
	if in.SessionID == "" {
		in.SessionID = ident.SessionID
	}
	if in.ParentSessionID == "" {
		in.ParentSessionID = ident.ParentSessionID
	}
	if in.SpawnedBy == "" {
		in.SpawnedBy = ident.SpawnedBy
	}

	rec := domain.RecordInput{
		Type:            in.Type,
		TaskID:          in.TaskID,
		EntityType:      in.EntityType,
		EntityID:        in.EntityID,
		Actor:           in.Actor,
		SessionID:       in.SessionID,
		ParentSessionID: in.ParentSessionID,
		SpawnedBy:       in.SpawnedBy,
		Model:           ident.Model,
		Summary:         in.Summary,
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
	TaskID     string  `json:"task_id,omitempty" jsonschema:"only events for this task ref: short id T<n>, UUID, UUID prefix >=6 chars, or exact title"`
	EntityType string  `json:"entity_type,omitempty" jsonschema:"entity type (with entity_id)"`
	EntityID   string  `json:"entity_id,omitempty" jsonschema:"entity ref (with entity_type): short id, UUID, UUID prefix >=6 chars, or exact title"`
	Limit      float64 `json:"limit,omitempty" jsonschema:"max entries (default 50, cap 500); most recent win, returned chronological"`
}

func (s *Server) toolTimeline(ctx context.Context, _ *sdkmcp.CallToolRequest, in TimelineInput) (*sdkmcp.CallToolResult, any, error) {
	_, st, err := s.openStoreReadOnly(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()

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
