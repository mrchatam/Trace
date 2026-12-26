// Package gate is Trace's single enforcement seam.
//
// It replaces the deliberation-loop gate: no phases, no planner, no
// policy inputs. Today it checks only task/review-adjacent state that
// can be decided from the store alone:
//
//   - edit:   the task exists and is not in a terminal work state.
//   - done:   the task exists and the code index is not smaller than
//     the tree (index drift). Review PASS / operator claim /
//     allow-done hatch are enforced by domain.TransitionTask, not here,
//     because only the transition call knows which claim is being made.
//   - export: the task exists.
//
// Decision-rules enforcement plugs in here next: Evaluate already
// receives the paths an edit/done/export touches (Input.Paths), so the
// future `trace rules` check — resolve governing accepted decisions for
// those paths and block on conflicts the caller lacks authority to
// change — attaches inside Evaluate without changing any caller
// (CLI `trace gate`, MCP trace_gate, cursor hook, transition --enforce,
// seed export --strict).
package gate

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/mrchatam/Trace/internal/indexwalk"
	"github.com/mrchatam/Trace/internal/store"
)

// For names the moment being gated.
type For string

const (
	ForEdit   For = "edit"
	ForDone   For = "done"
	ForExport For = "export"
)

// ParseFor validates a gate moment string.
func ParseFor(s string) (For, error) {
	switch For(strings.ToLower(strings.TrimSpace(s))) {
	case ForEdit, ForDone, ForExport:
		return For(strings.ToLower(strings.TrimSpace(s))), nil
	default:
		return "", fmt.Errorf("gate: invalid for %q (want edit|done|export)", s)
	}
}

// Input is one gate evaluation request. Paths are the project-relative
// paths the action touches; they are accepted now so decision-rules
// checking can attach without a signature change.
type Input struct {
	TaskID string
	For    For
	Paths  []string
}

// Violation is one reason a gate refused (or, for advisories, warned).
type Violation struct {
	Code       string `json:"code"`
	For        string `json:"for"`
	Message    string `json:"message"`
	ReasonCode string `json:"reason_code"`
	Remedy     string `json:"remedy,omitempty"`
}

// Result is the gate verdict.
type Result struct {
	Allowed    bool        `json:"allowed"`
	For        string      `json:"for"`
	TaskID     string      `json:"task_id,omitempty"`
	Violations []Violation `json:"violations"`
}

// Evaluate runs the gate. A missing task is a violation, not an error;
// errors are reserved for store/index failures.
func Evaluate(ctx context.Context, st *store.Store, in Input) (Result, error) {
	_ = ctx // reserved for the decision-rules check
	if st == nil {
		return Result{}, fmt.Errorf("gate: store is required")
	}
	forWhat, err := ParseFor(string(in.For))
	if err != nil {
		return Result{}, err
	}
	res := Result{For: string(forWhat), TaskID: in.TaskID, Violations: []Violation{}}

	task, err := st.GetTask(in.TaskID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			res.Violations = append(res.Violations, Violation{
				Code:       "gate_failed",
				For:        string(forWhat),
				Message:    fmt.Sprintf("gate failed: task %q not found", in.TaskID),
				ReasonCode: "task_not_found",
				Remedy:     "list tasks with `trace tasks` (MCP trace_tasks) and retry with a real task id",
			})
			return res, nil
		}
		return Result{}, fmt.Errorf("gate: load task: %w", err)
	}

	switch forWhat {
	case ForEdit:
		if isTerminal(task.WorkState) {
			res.Violations = append(res.Violations, Violation{
				Code:       "task_terminal",
				For:        string(forWhat),
				Message:    fmt.Sprintf("edit blocked: task %q is %s (terminal)", in.TaskID, task.WorkState),
				ReasonCode: "task_terminal",
				Remedy:     "reopen the task with `trace transition` or pick a non-terminal task",
			})
			return res, nil
		}
	case ForDone:
		// Work recorded into a truncated index is evidence about files
		// the graph does not contain; DONE must not sign off on it.
		drift, derr := indexwalk.ComputeDrift(st.ProjectRoot(), st)
		if derr != nil {
			return Result{}, fmt.Errorf("gate: index drift walk: %w", derr)
		}
		if drift.NotIndexed > 0 {
			res.Violations = append(res.Violations, indexDriftViolation(forWhat, drift))
			return res, nil
		}
	case ForExport:
		// Existence is the whole export gate today.
	}

	// Decision-rules seam: governing-rule conflicts for in.Paths will be
	// appended here as violations (code "decision_rule_conflict").

	res.Allowed = len(res.Violations) == 0
	return res, nil
}

func isTerminal(ws string) bool {
	return ws == store.WorkStateDone || ws == store.WorkStateSkipped || ws == store.WorkStateStale
}

func indexDriftViolation(forWhat For, d *indexwalk.Drift) Violation {
	sample := d.NotIndexedPaths
	if len(sample) > 3 {
		sample = sample[:3]
	}
	quoted := make([]string, 0, len(sample)+1)
	for _, p := range sample {
		quoted = append(quoted, strconv.Quote(p))
	}
	if more := d.NotIndexed - len(sample); more > 0 {
		quoted = append(quoted, fmt.Sprintf("…and %d more", more))
	}
	return Violation{
		Code:       "index_drift",
		For:        string(forWhat),
		ReasonCode: "index_drift",
		Message: fmt.Sprintf("done blocked: index drift — %d of %d walkable files are not in the store (%s); the graph is smaller than the tree",
			d.NotIndexed, d.Walkable, strings.Join(quoted, ", ")),
		Remedy: "run `trace index` to index the full tree, then re-check `trace index status` (drift.not_indexed must be 0)",
	}
}
