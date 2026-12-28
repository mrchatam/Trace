package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mrchatam/Trace/internal/config"
	"github.com/mrchatam/Trace/internal/gate"
)

// GateInput mirrors `trace gate --task <id> --for edit|done|export`.
type GateInput struct {
	Project   string   `json:"project,omitempty" jsonschema:"optional project root override"`
	TaskID    string   `json:"task_id" jsonschema:"task ref: short id T<n>, UUID, UUID prefix >=6 chars, or exact title"`
	For       string   `json:"for,omitempty" jsonschema:"edit|done|export (default edit)"`
	Paths     []string `json:"paths,omitempty" jsonschema:"project-relative paths the action touches"`
	SessionID string   `json:"session_id,omitempty" jsonschema:"own session id (default TRACE_SESSION_ID/config; own actor claims do not warn)"`
	Actor     string   `json:"actor,omitempty" jsonschema:"own actor (default config actor)"`
}

func (s *Server) toolGate(ctx context.Context, _ *sdkmcp.CallToolRequest, in GateInput) (*sdkmcp.CallToolResult, any, error) {
	if in.TaskID == "" {
		return nil, nil, fmt.Errorf("trace_gate: task_id is required")
	}
	forWhat := in.For
	if forWhat == "" {
		forWhat = string(gate.ForEdit)
	}
	gf, err := gate.ParseFor(forWhat)
	if err != nil {
		return nil, nil, fmt.Errorf("trace_gate: %w", err)
	}
	// Edit gate with paths logs observed affects (write); other
	// gate moments read only and never block on a writer.
	open := s.openStoreReadOnly
	if gf == gate.ForEdit && len(in.Paths) > 0 {
		open = s.openStore
	}
	abs, st, err := open(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	ident := config.SessionIdentity{}
	if cfg, _, cerr := config.Load(abs); cerr == nil {
		ident = cfg.ResolveSessionIdentity()
	}
	pick := func(a, b string) string {
		if a != "" {
			return a
		}
		return b
	}
	res, err := gate.Evaluate(ctx, st, gate.Input{
		TaskID: in.TaskID, For: gf, Paths: in.Paths,
		SessionID: pick(in.SessionID, ident.SessionID), Actor: pick(in.Actor, ident.Actor),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("trace_gate: %w", err)
	}
	b, err := json.Marshal(map[string]any{
		"ok": res.Allowed, "allowed": res.Allowed, "for": res.For,
		"task_id": res.TaskID, "violations": res.Violations,
		"rules": res.Rules, "warnings": res.Warnings, "claims": res.Claims,
	})
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(b)), nil, nil
}
