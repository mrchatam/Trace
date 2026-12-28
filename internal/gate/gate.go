// Package gate is Trace's single enforcement seam.
//
// It replaces the deliberation-loop gate: no phases, no planner, no
// policy inputs. Today it checks only task/review-adjacent state that
// can be decided from the store alone:
//
//   - edit:   when a task is given it exists and is not terminal.
//   - done:   when a task is given it exists. Review PASS / operator
//     claim / allow-done hatch are enforced by domain.TransitionTask,
//     not here, because only the transition call knows which claim
//     is being made.
//   - export: when a task is given it exists.
//
// Phase 4: TaskID is optional when Paths are given — governance is
// path-scoped first (hooks and CI have paths, not seed tasks). With
// neither task nor paths there is nothing to govern, which is a
// violation, not a silent pass.
//
// Decision-rules enforcement: Evaluate resolves governing accepted
// decisions for Input.Paths (plus task-linked decisions) and returns
// them in Result.Rules. It blocks when a governing decision is flagged
// needs_review (an ancestor changed; governance is stale until
// re-confirmed), and — benchmark failure point 1 — when a pending
// proposal would supersede a governing decision: edits/done under a
// rule whose replacement is awaiting acceptance are denied until the
// proposal is accepted, rejected, or withdrawn by its author. The
// gate cannot judge whether a given edit follows the current rule or
// the proposed one from a path list, and warning-only pending state
// is exactly how benchmark S2 shipped code against an accepted user
// rule with proposals stranded pending. Export stays warning-only
// (it changes no code). Other sessions'
// active actor claims overlapping the task/paths are warnings
// (advisory presence #139/#140), never violations.
package gate

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mrchatam/Trace/internal/domain"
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
// errors are reserved for store failures.
func Evaluate(ctx context.Context, st *store.Store, in Input) (Result, error) {

	if st == nil {
		return Result{}, fmt.Errorf("gate: store is required")
	}
	forWhat, err := ParseFor(string(in.For))
	if err != nil {
		return Result{}, err
	}
	res := Result{For: string(forWhat), TaskID: in.TaskID, Violations: []Violation{}}

	if in.TaskID == "" && len(in.Paths) == 0 {
		res.Violations = append(res.Violations, Violation{
			Code:       "gate_failed",
			For:        string(forWhat),
			Message:    "gate failed: no task and no paths — nothing to govern",
			ReasonCode: "task_or_paths_required",
			Remedy:     "pass --task <id>, --path <p> (repeatable), or --changed for git-changed paths",
		})
		return res, nil
	}

	if in.TaskID != "" {
		// Task ref may be a short id (T<n>), UUID, UUID prefix, or exact title.
		taskID, err := st.ResolveRef("task", in.TaskID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) || store.IsAmbiguousRef(err) {
				res.Violations = append(res.Violations, Violation{
					Code:       "gate_failed",
					For:        string(forWhat),
					Message:    fmt.Sprintf("gate failed: %v", err),
					ReasonCode: "task_not_found",
					Remedy:     "list tasks with `trace tasks` and retry with a real task id (short id T<n>, UUID, or exact title)",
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
			// Existence + governance checks below; no code index exists
			// to drift (Phase 3 removed tree-sitter indexing).
		case ForExport:
			// Existence is the whole export gate today.
		}

	}
	// Decision governance: surface governing rules; block on stale
	// (needs_review) governance and on pending proposals targeting
	// governing decisions (edit/done).
	svc := domain.New(st)
	var rawWarnings []string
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
			target := "a governing decision"
			for _, r := range rr.Rules {
				if r.ID == p.SupersedesID {
					target = fmt.Sprintf("governing decision %s (%s)", decisionLabel(r), r.Title)
					break
				}
			}
			if forWhat == ForExport {
				res.Warnings = append(res.Warnings, fmt.Sprintf(
					"pending proposal %s (%s) would change %s; current rule still binds until accepted", decisionLabel(p), p.Title, target))
				continue
			}
			res.Violations = append(res.Violations, Violation{
				Code:       "pending_proposal_blocks",
				For:        string(forWhat),
				ReasonCode: "pending_proposal_blocks",
				Message: fmt.Sprintf("%s blocked: pending proposal %s (%s) would supersede %s — the current rule still binds and edits under it must not anticipate the proposal",
					forWhat, decisionLabel(p), p.Title, target),
				Remedy: fmt.Sprintf("resolve proposal %s first: the user accepts/rejects it (`trace accept|reject %s --by user`), or its author withdraws it (`trace withdraw %s --by %s --why …`); then re-run the gate",
					decisionLabel(p), decisionLabel(p), decisionLabel(p), p.DecidedBy),
			})
		}
		rawWarnings = append(rawWarnings, rr.Warnings...)
	}
	if in.TaskID != "" {
		if rr, err := svc.RulesFor(ctx, "", in.TaskID); err == nil {
			collect(rr)
		} else {
			return Result{}, fmt.Errorf("gate: rules for task: %w", err)
		}
	}
	for _, path := range in.Paths {
		rr, err := svc.RulesFor(ctx, path, "")
		if err != nil {
			return Result{}, fmt.Errorf("gate: rules for %q: %w", path, err)
		}
		collect(rr)
	}

	// Warnings once, scoped to the union governing set (benchmark
	// point 5): per-path packets repeat the same provisional /
	// needs_review lines and one conflict summary per path — dedupe
	// exact lines and collapse conflict summaries into a single
	// count over the union of governing decisions.
	{
		seen := map[string]bool{}
		conflictSummary := false
		conflictExample := ""
		for _, w := range rawWarnings {
			if strings.Contains(w, "possible-conflict pair") || strings.Contains(w, "possible conflict:") {
				conflictSummary = true
				if conflictExample == "" && strings.Contains(w, "possible conflict:") {
					conflictExample = w
				}
				continue
			}
			if seen[w] {
				continue
			}
			seen[w] = true
			res.Warnings = append(res.Warnings, w)
		}
		if conflictSummary && len(res.Rules) > 0 {
			ids := make([]string, 0, len(res.Rules))
			for _, r := range res.Rules {
				ids = append(ids, r.ID)
			}
			if n, err := svc.ConflictPairCount(ids); err == nil && n > 0 {
				if conflictExample != "" && n > 1 {
					res.Warnings = append(res.Warnings, conflictExample)
				}
				res.Warnings = append(res.Warnings, fmt.Sprintf(
					"%d possible-conflict pairs among governing decisions (same layer, overlapping scopes, no relation); list them with `trace decisions conflicts`, record refines/depends_on relations for pairs that compose", n))
			}
		}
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
