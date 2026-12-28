package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mrchatam/Trace/internal/buildmeta"
	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/store"
)

// TasksInput mirrors `trace tasks [--goal] [--limit] [--cursor] [--work-state] [--all]`.
type TasksInput struct {
	Project    string   `json:"project,omitempty" jsonschema:"optional project root override"`
	GoalID     string   `json:"goal_id,omitempty" jsonschema:"optional goal ref filter (mirrors --goal): short id G<n>, UUID, UUID prefix >=6 chars, or exact title"`
	Limit      float64  `json:"limit,omitempty" jsonschema:"optional max rows (default 50, cap 500); when all=true, limit is MaxTaskListLimit (500). Rows are ordered by created_at ASC then id ASC; rows created in the same second tie-break on id, so use cursor for stable paging"`
	Cursor     string   `json:"cursor,omitempty" jsonschema:"opaque pagination cursor from next_cursor"`
	WorkState  string   `json:"work_state,omitempty" jsonschema:"optional single work_state filter: PENDING|IN_PROGRESS|AWAITING_REVIEW|BLOCKED|FAILED|DONE|STALE|SKIPPED"`
	WorkStates []string `json:"work_states,omitempty" jsonschema:"optional work_state filters (OR); same vocabulary as work_state"`
	All        bool     `json:"all,omitempty" jsonschema:"when true, return up to MaxTaskListLimit (500) matching tasks; prefer cursor pagination"`
}

// VersionInput is empty; trace_version needs no parameters.
type VersionInput struct{}

// taskListRow matches CLI `trace tasks` JSON (DF-21).
type taskListRow struct {
	ID        string  `json:"id"`
	ShortID   string  `json:"short_id,omitempty"`
	Title     string  `json:"title"`
	WorkState string  `json:"work_state"`
	GoalID    *string `json:"goal_id"`
}

// capabilityListRow matches CLI capability list/missing (DF-32).

func (s *Server) toolTasks(ctx context.Context, _ *sdkmcp.CallToolRequest, in TasksInput) (*sdkmcp.CallToolResult, any, error) {
	_, st, err := s.openStoreReadOnly(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()

	states := append([]string{}, in.WorkStates...)
	for i, ws := range states {
		norm, err := domain.NormalizeWorkState(ws)
		if err != nil {
			return nil, nil, fmt.Errorf("trace_tasks: work_states[%d]: %w", i, err)
		}
		states[i] = norm
	}
	if ws := strings.TrimSpace(in.WorkState); ws != "" {
		norm, err := domain.NormalizeWorkState(ws)
		if err != nil {
			return nil, nil, fmt.Errorf("trace_tasks: work_state: %w", err)
		}
		states = append(states, norm)
	}
	goalID := strings.TrimSpace(in.GoalID)
	if goalID != "" {
		// Fail closed on a goal that does not exist (#154 class): an empty task
		// list is only authoritative when the goal is real.
		resolved, err := domain.New(st).ResolveRef(ctx, domain.EntityGoal, goalID)
		if err != nil {
			return nil, nil, wrapToolErr("trace_tasks", fmt.Errorf("no goal %q: %w", goalID, err))
		}
		goalID = resolved
	}
	filt := store.TaskListFilter{
		GoalID:     goalID,
		WorkStates: states,
		Cursor:     in.Cursor,
	}
	if in.All {
		filt.Limit = store.MaxTaskListLimit // hard-cap (#118); Truncated reports overflow
	} else if in.Limit > 0 {
		filt.Limit = int(in.Limit)
	} else {
		filt.Limit = store.DefaultTaskListLimit
	}
	res, err := st.ListTasksFiltered(filt)
	if err != nil {
		return nil, nil, fmt.Errorf("trace_tasks: %w", err)
	}
	out := make([]taskListRow, 0, len(res.Tasks))
	for _, t := range res.Tasks {
		out = append(out, taskListRow{
			ID: t.ID, ShortID: t.ShortID, Title: t.Title, WorkState: t.WorkState, GoalID: t.GoalID,
		})
	}
	payload := newListEnvelope(out, len(out), res.Truncated).withLimit(filt.Limit)
	if res.NextCursor != "" {
		payload = payload.withCursor(res.NextCursor)
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(b)), nil, nil
}

// toolVersion answers from the process alone. It deliberately does not require
// an initialized store and does not run the capability gate: an agent uses this
// tool to detect a stale stdio server after a rebuild, which is exactly when
// the project may be uninitialized or locked by another process (#152).
func (s *Server) toolVersion(ctx context.Context, _ *sdkmcp.CallToolRequest, _ VersionInput) (*sdkmcp.CallToolResult, any, error) {
	abs, err := s.resolveProject("")
	if err != nil {
		return nil, nil, err
	}
	b, err := json.Marshal(buildmeta.Payload(map[string]any{
		"project_initialized": store.ProjectInitialized(abs),
		"project_root":        abs,
	}))
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(b)), nil, nil
}
