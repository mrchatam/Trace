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
// Decision-rules enforcement: Evaluate resolves governing accepted
// decisions for Input.Paths (plus task-linked decisions) and returns
// them in Result.Rules. It blocks when a governing decision is flagged
// needs_review (an ancestor changed; governance is stale until
// re-confirmed). Pending proposals touching governed paths are
// warnings, not violations: the current rule still binds. The gate
// cannot judge semantic conflict from a path list, so it surfaces the
// rules and blocks on stale governance only. Other sessions'
// active actor claims overlapping the task/paths are warnings
// (advisory presence #139/#140), never violations.
package gate

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/mrchatam/Trace/internal/domain"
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
	// SessionID/Actor identify the caller so its own actor claims
	// (#139/#140) do not warn against itself. Empty = unknown
	// caller: every overlapping claim warns.
	SessionID string
	Actor     string
}

// Violation is one reason a gate refused (or, for advisories, warned).
type Violation struct {
	Code       string `json:"code"`
	For        string `json:"for"`
	Message    string `json:"message"`
	ReasonCode string `json:"reason_code"`
	Remedy     string `json:"remedy,omitempty"`
}

// Result is the gate verdict. Rules are the governing accepted
// decisions for the touched paths/task (ancestors first); Warnings are
// non-blocking governance notices (pending proposals, provisional rules).
type Result struct {
	Allowed    bool                  `json:"allowed"`
	For        string                `json:"for"`
	TaskID     string                `json:"task_id,omitempty"`
	Violations []Violation           `json:"violations"`
	Rules      []domain.DecisionView `json:"rules,omitempty"`
	Warnings   []string              `json:"warnings,omitempty"`
	// Claims are other sessions' active actor claims overlapping
	// this task/paths (advisory presence, never a violation).
	Claims []store.ActorClaim `json:"claims,omitempty"`
}

// Evaluate runs the gate. A missing task is a violation, not an error;
// errors are reserved for store/index failures.
func Evaluate(ctx context.Context, st *store.Store, in Input) (Result, error) {

	if st == nil {
		return Result{}, fmt.Errorf("gate: store is required")
	}
	forWhat, err := ParseFor(string(in.For))
	if err != nil {
		return Result{}, err
	}
	res := Result{For: string(forWhat), TaskID: in.TaskID, Violations: []Violation{}}

	// Task ref may be a short id (T<n>), UUID, UUID prefix, or exact title.
	taskID, err := st.ResolveRef("task", in.TaskID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) || store.IsAmbiguousRef(err) {
			res.Violations = append(res.Violations, Violation{
				Code:       "gate_failed",
				For:        string(forWhat),
				Message:    fmt.Sprintf("gate failed: %v", err),
				ReasonCode: "task_not_found",
				Remedy:     "list tasks with `trace tasks` (MCP trace_tasks) and retry with a real task id (short id T<n>, UUID, or exact title)",
			})
			return res, nil
		}
		return Result{}, fmt.Errorf("gate: resolve task: %w", err)
	}
	in.TaskID = taskID
	res.TaskID = taskID
	task, err := st.GetTask(in.TaskID)
	if err != nil {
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

	// Decision governance: surface governing rules; block on stale
	// (needs_review) governance; warn on pending proposals.
	svc := domain.New(st)
	seenRule := map[string]bool{}
	seenPending := map[string]bool{}
	collect := func(rr domain.RulesResult) {
		for _, r := range rr.Rules {
			if seenRule[r.ID] {
				continue
			}
			seenRule[r.ID] = true
			res.Rules = append(res.Rules, r)
			if r.NeedsReview {
				res.Violations = append(res.Violations, Violation{
					Code:       "decision_needs_review",
					For:        string(forWhat),
					ReasonCode: "decision_needs_review",
					Message:    fmt.Sprintf("%s blocked: governing decision %s (%s) is flagged needs_review — an ancestor decision changed", forWhat, decisionLabel(r), r.Title),
					Remedy:     "re-check it against its ancestors, then `trace decisions reconfirm " + decisionLabel(r) + "` (or supersede it with recorded why)",
				})
			}
		}
		for _, p := range rr.Pending {
			if seenPending[p.ID] {
				continue
			}
			seenPending[p.ID] = true
			res.Warnings = append(res.Warnings, fmt.Sprintf(
				"pending proposal %s (%s) would change a governing decision; current rule still binds until accepted", decisionLabel(p), p.Title))
		}
		res.Warnings = append(res.Warnings, rr.Warnings...)
	}
	if rr, err := svc.RulesFor(ctx, "", in.TaskID); err == nil {
		collect(rr)
	} else {
		return Result{}, fmt.Errorf("gate: rules for task: %w", err)
	}
	for _, path := range in.Paths {
		rr, err := svc.RulesFor(ctx, path, "")
		if err != nil {
			return Result{}, fmt.Errorf("gate: rules for %q: %w", path, err)
		}
		collect(rr)
	}

	// Concurrent-actor presence (#139/#140): warn (never block)
	// when another session claims this task or an overlapping path.
	conflicts, err := svc.ConflictingClaims(in.TaskID, in.Paths, in.SessionID, in.Actor)
	if err != nil {
		return Result{}, fmt.Errorf("gate: actor claims: %w", err)
	}
	res.Claims = conflicts
	for _, c := range conflicts {
		res.Warnings = append(res.Warnings, domain.ClaimConflictWarning(c))
	}

	res.Allowed = len(res.Violations) == 0
	// Observed-affects: an allowed edit gate means these paths are
	// about to be touched under their governing decisions.
	if res.Allowed && forWhat == ForEdit && len(in.Paths) > 0 {
		if err := svc.ObserveTouchedPaths(ctx, in.Paths, "gate", ""); err != nil {
			return Result{}, fmt.Errorf("gate: observe touched paths: %w", err)
		}
	}
	return res, nil
}

func decisionLabel(v domain.DecisionView) string {
	if v.ShortID != "" {
		return v.ShortID
	}
	return v.ID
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
