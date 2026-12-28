package mcp

import (
	"context"
	"fmt"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mrchatam/Trace/internal/config"
	"github.com/mrchatam/Trace/internal/gate"
	"github.com/mrchatam/Trace/internal/gitcli"
)

// GateInput mirrors `trace gate [--task <id>] --for edit|done|export
// [--path <p>] [--changed]`. TaskID is optional when paths/changed
// are given (Phase 4 path-scoped governance).
type GateInput struct {
	Project   string   `json:"project,omitempty" jsonschema:"project root override"`
	TaskID    string   `json:"task_id,omitempty" jsonschema:"task ref (optional with paths/changed)"`
	For       string   `json:"for,omitempty" jsonschema:"edit|done|export (default edit)"`
	Paths     []string `json:"paths,omitempty" jsonschema:"project-relative paths touched"`
	Changed   bool     `json:"changed,omitempty" jsonschema:"govern git-changed paths"`
	SessionID string   `json:"session_id,omitempty" jsonschema:"own session id"`
	Actor     string   `json:"actor,omitempty" jsonschema:"own actor"`
}

func (s *Server) toolGate(ctx context.Context, _ *sdkmcp.CallToolRequest, in GateInput) (*sdkmcp.CallToolResult, any, error) {
	forWhat := in.For
	if forWhat == "" {
		forWhat = string(gate.ForEdit)
	}
	gf, err := gate.ParseFor(forWhat)
	if err != nil {
		return nil, nil, fmt.Errorf("trace_gate: %w", err)
	}
	if in.TaskID == "" && len(in.Paths) == 0 && !in.Changed {
		return nil, nil, fmt.Errorf("trace_gate: task_id, paths, or changed=true is required")
	}
	paths := in.Paths
	if in.Changed {
		abs, err := s.resolveProject(in.Project)
		if err != nil {
			return nil, nil, fmt.Errorf("trace_gate: %w", err)
		}
		changed, err := gitcli.WorktreeChangedPaths(ctx, abs)
		if err != nil {
			return nil, nil, fmt.Errorf("trace_gate: changed paths: %w", err)
		}
		paths = append(paths, changed...)
	}
	// Edit gate with paths logs observed affects (write); other
	// gate moments read only and never block on a writer.
	open := s.openStoreReadOnly
	if gf == gate.ForEdit && len(paths) > 0 {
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
	res, err := gate.Evaluate(ctx, st, gate.Input{
		TaskID: in.TaskID, For: gf, Paths: paths,
		SessionID: firstNonEmpty(in.SessionID, ident.SessionID),
		Actor:     firstNonEmpty(in.Actor, ident.Actor),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("trace_gate: %w", err)
	}
	return marshalOut(map[string]any{
		"ok": res.Allowed, "allowed": res.Allowed, "for": res.For,
		"task_id": res.TaskID, "violations": res.Violations,
		"rules": res.Rules, "warnings": res.Warnings, "claims": res.Claims,
	})
}
