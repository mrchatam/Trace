package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mrchatam/Trace/internal/config"
	"github.com/mrchatam/Trace/internal/domain"
)

// TimelineInput: trace_timeline actions record|list (Phase 4:
// trace_record folded in).
type TimelineInput struct {
	Project    string         `json:"project,omitempty" jsonschema:"project root override"`
	Action     string         `json:"action,omitempty" jsonschema:"record|list (default list)"`
	Type       string         `json:"type,omitempty" jsonschema:"event type (record)"`
	TaskID     string         `json:"task_id,omitempty" jsonschema:"task ref scope"`
	EntityType string         `json:"entity_type,omitempty" jsonschema:"entity type scope"`
	EntityID   string         `json:"entity_id,omitempty" jsonschema:"entity ref scope"`
	Actor      string         `json:"actor,omitempty" jsonschema:"who acted (record)"`
	SessionID  string         `json:"session_id,omitempty" jsonschema:"session id (record)"`
	Summary    string         `json:"summary,omitempty" jsonschema:"one-line action summary (record)"`
	Payload    map[string]any `json:"payload,omitempty" jsonschema:"structured detail object (record)"`
	Limit      float64        `json:"limit,omitempty" jsonschema:"max entries (list; default 50, cap 500)"`
}

func (s *Server) toolTimeline(ctx context.Context, _ *sdkmcp.CallToolRequest, in TimelineInput) (*sdkmcp.CallToolResult, any, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "list"
	}
	switch action {
	case "record":
		return s.timelineRecord(ctx, in)
	case "list":
		return s.timelineList(ctx, in)
	default:
		return nil, nil, fmt.Errorf("trace_timeline: action %q must be %s", in.Action, join(timelineActions))
	}
}

func (s *Server) timelineRecord(ctx context.Context, in TimelineInput) (*sdkmcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.Type) == "" {
		return nil, nil, fmt.Errorf("trace_timeline: type is required for action=record")
	}
	abs, st, err := s.openStore(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	cfg, _, err := config.Load(abs)
	if err != nil {
		return nil, nil, fmt.Errorf("trace_timeline: %w", err)
	}
	ident := cfg.ResolveSessionIdentity()
	sessionID := firstNonEmpty(in.SessionID, ident.SessionID)
	if sessionID == "" && in.TaskID == "" && in.EntityID == "" {
		// Slim record must work unscoped: scope to this MCP session.
		sessionID = "mcp:" + cfg.ApplyActorDefault(in.Actor)
	}
	rec := domain.RecordInput{
		Type:            in.Type,
		TaskID:          in.TaskID,
		EntityType:      in.EntityType,
		EntityID:        in.EntityID,
		Actor:           cfg.ApplyActorDefault(in.Actor),
		SessionID:       sessionID,
		ParentSessionID: ident.ParentSessionID,
		SpawnedBy:       ident.SpawnedBy,
		Model:           ident.Model,
		Summary:         in.Summary,
	}
	if in.Payload != nil {
		raw, err := json.Marshal(in.Payload)
		if err != nil {
			return nil, nil, fmt.Errorf("trace_timeline: %w", err)
		}
		rec.Payload = raw
	}
	ev, err := domain.New(st).RecordEvent(ctx, rec)
	if err != nil {
		return nil, nil, wrapToolErr("trace_timeline", err)
	}
	return marshalOut(map[string]any{"ok": true, "event": ev})
}

func (s *Server) timelineList(ctx context.Context, in TimelineInput) (*sdkmcp.CallToolResult, any, error) {
	_, st, err := s.openStoreReadOnly(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	events, err := domain.New(st).Timeline(ctx, domain.TimelineInput{
		TaskID: in.TaskID, EntityType: in.EntityType,
		EntityID: in.EntityID, Limit: int(in.Limit),
	})
	if err != nil {
		return nil, nil, wrapToolErr("trace_timeline", err)
	}
	if events == nil {
		events = []domain.RecordedEvent{}
	}
	return marshalOut(map[string]any{"ok": true, "events": events, "count": len(events)})
}
