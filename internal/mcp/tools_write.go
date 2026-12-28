package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mrchatam/Trace/internal/config"
	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/gate"
	"github.com/mrchatam/Trace/internal/store"
)

// AddInput mirrors `trace add <kind> --title …`.
type AddInput struct {
	Project    string  `json:"project,omitempty" jsonschema:"optional project root override"`
	Kind       string  `json:"kind" jsonschema:"discovery|task|goal|decision|assumption|plan-change|claim|evidence"`
	Title      string  `json:"title" jsonschema:"entity title (required)"`
	Body       string  `json:"body,omitempty" jsonschema:"entity body"`
	ID         string  `json:"id,omitempty" jsonschema:"optional UUID; must not already exist unless replace=true (decisions: never overwritten, replace does not apply)"`
	Replace    bool    `json:"replace,omitempty" jsonschema:"allow overwriting an existing non-decision entity with the same id (default false; decisions are never overwritten in place)"`
	SourceType string  `json:"source_type,omitempty" jsonschema:"provenance source_type"`
	Confidence float64 `json:"confidence,omitempty" jsonschema:"provenance confidence"`
	Status     string  `json:"status,omitempty" jsonschema:"provenance status"`
	GoalID     string  `json:"goal_id,omitempty" jsonschema:"goal ref (task only): short id G<n>, UUID, UUID prefix >=6 chars, or exact title; must resolve to an existing goal"`
	// Decision governance (kind=decision only; delegates to Decide).
	Rule      string   `json:"rule,omitempty" jsonschema:"enforceable rule statement (decision only, required — or use trace_decide)"`
	Why       string   `json:"why,omitempty" jsonschema:"rationale (decision only; default: body)"`
	ParentID  string   `json:"parent_id,omitempty" jsonschema:"parent decision ref (decision only): short id D<n>, UUID, UUID prefix >=6 chars, or exact title"`
	Layer     *int     `json:"layer,omitempty" jsonschema:"layer (decision only; default parent+1 or 0)"`
	Authority string   `json:"authority,omitempty" jsonschema:"user|agent|provisional (decision only)"`
	AppliesTo []string `json:"applies_to,omitempty" jsonschema:"path globs this decision governs (decision only)"`
	Actor     string   `json:"actor,omitempty" jsonschema:"claimed actor user[:name]|agent[:name] (decision only)"`
	Proof     string   `json:"proof,omitempty" jsonschema:"base64 ed25519 user signature (decision only, when identity enforced; MCP never auto-signs)"`
}

// LinkInput mirrors `trace link <rel> --from --to`.
type LinkInput struct {
	Project    string `json:"project,omitempty" jsonschema:"optional project root override"`
	Rel        string `json:"rel" jsonschema:"goal-task|decision-task|discovery-plan-change|discovery-mentions-task|claim-evidence|scope-member|scope_member|api-contract|api_contract|implements|blocks"`
	From       string `json:"from" jsonschema:"from entity ref: short id D<n>/T<n>/G<n>, UUID, UUID prefix >=6 chars, or exact title"`
	To         string `json:"to" jsonschema:"to entity ref: short id D<n>/T<n>/G<n>, UUID, UUID prefix >=6 chars, or exact title"`
	SourceType string `json:"source_type,omitempty" jsonschema:"optional source_type"`
}

// TransitionInput mirrors `trace transition --task --to --reason`.
type TransitionInput struct {
	Project     string   `json:"project,omitempty" jsonschema:"optional project root override"`
	TaskID      string   `json:"task_id" jsonschema:"task ref: short id T<n>, UUID, UUID prefix >=6 chars, or exact title"`
	ToState     string   `json:"to_state" jsonschema:"target work_state"`
	Actor       string   `json:"actor,omitempty" jsonschema:"actor; default mcp (not authorization)"`
	Reason      string   `json:"reason" jsonschema:"reason (required non-empty)"`
	AllowDone   bool     `json:"allow_done,omitempty" jsonschema:"AllowDoneWithoutReview escape hatch (emits warning); does not bypass missing caps (use allow_missing_caps)"`
	AsOperator  bool     `json:"as_operator,omitempty" jsonschema:"AllowOperatorDone; conscious claim flag≠identity / not verified operator identity; required with Review PASS; Actor ≠ auth"`
	EvidenceIDs []string `json:"evidence_ids,omitempty" jsonschema:"evidence refs (UUID/prefix/title; free-form labels kept; do not alone authorize DONE)"`
	Enforce     bool     `json:"enforce,omitempty" jsonschema:"run GateForDone before DONE (also honored via .trace/config.json enforce warn|strict)"`
}

// ReviewInput mirrors `trace review create|set`.
type ReviewInput struct {
	Project    string  `json:"project,omitempty" jsonschema:"optional project root override"`
	Action     string  `json:"action" jsonschema:"create|set"`
	Title      string  `json:"title,omitempty" jsonschema:"review title (create)"`
	Body       string  `json:"body,omitempty" jsonschema:"review body (create)"`
	ID         string  `json:"id,omitempty" jsonschema:"review ref (set: UUID/prefix/title; create: optional UUID)"`
	TaskID     string  `json:"task_id,omitempty" jsonschema:"optional task ref to link on create (review_judges_task): short id T<n>, UUID, UUID prefix >=6 chars, or exact title"`
	SourceType string  `json:"source_type,omitempty" jsonschema:"provenance source_type (create)"`
	Confidence float64 `json:"confidence,omitempty" jsonschema:"provenance confidence (create)"`
	Result     string  `json:"result,omitempty" jsonschema:"PASS|FAIL|UNCERTAIN (set)"`
	Actor      string  `json:"actor,omitempty" jsonschema:"actor for set; default mcp"`
	Reason     string  `json:"reason,omitempty" jsonschema:"reason for set (required)"`
}

func (s *Server) toolAdd(ctx context.Context, _ *sdkmcp.CallToolRequest, in AddInput) (*sdkmcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.Title) == "" {
		return nil, nil, fmt.Errorf("trace_add: title is required")
	}
	kind, err := domain.NormalizeAddKind(in.Kind)
	if err != nil {
		return nil, nil, fmt.Errorf("trace_add: %w", err)
	}
	entityID, err := domain.ValidateEntityID("id", in.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("trace_add: %w", err)
	}

	abs, st, err := s.openStore(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	svc, err := domain.NewForProject(st, abs)
	if err != nil {
		return nil, nil, fmt.Errorf("trace_add: %w", err)
	}

	// Fail closed on an existing id: an explicit id is a claim about identity,
	// and the upsert underneath would silently destroy the row (#150).
	created := true
	if entityID != "" {
		exists, err := svc.EntityExists(ctx, kind, entityID)
		if err != nil {
			return nil, nil, fmt.Errorf("trace_add: %w", err)
		}
		if exists {
			if kind == domain.AddKindDecision {
				return nil, nil, fmt.Errorf(
					"trace_add: decision %q already exists; decisions are never overwritten in place (replace does not apply) — supersede it, propose a change, retire it, or relayer it via trace_decide",
					entityID)
			}
			if !in.Replace {
				return nil, nil, fmt.Errorf(
					"trace_add: %s %q already exists; pass replace=true to overwrite it (or omit id to create a new entity)",
					kind, entityID)
			}
			created = false
		}
	}

	// A task's goal_id has no FK, so it must be resolved before the write (#151).
	goalID := strings.TrimSpace(in.GoalID)
	if kind == domain.AddKindTask && goalID != "" {
		resolved, err := svc.ResolveRef(ctx, domain.EntityGoal, goalID)
		if err != nil {
			return nil, nil, fmt.Errorf("trace_add: goal_id %q: %w", goalID, err)
		}
		goalID = resolved
	}

	var outID, outType, outShortID string
	switch kind {
	case domain.AddKindGoal:
		g, err := svc.CreateGoal(ctx, domain.GoalInput{
			ID: entityID, Title: in.Title, Body: in.Body,
			SourceType: in.SourceType, Confidence: in.Confidence, Status: in.Status,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("trace_add: %w", err)
		}
		outID, outType, outShortID = g.ID, domain.EntityGoal, g.ShortID
	case domain.AddKindTask:
		var gid *string
		if goalID != "" {
			g := goalID
			gid = &g
		}
		actor := in.Actor
		if actor == "" {
			if cfg, _, err := config.Load(abs); err == nil {
				actor = cfg.Actor
			}
		}
		t, err := svc.CreateTask(ctx, domain.TaskInput{
			ID: entityID, GoalID: gid, Title: in.Title, Body: in.Body,
			SourceType: in.SourceType, Confidence: in.Confidence, Status: in.Status,
			Actor: actor,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("trace_add: %w", err)
		}
		outID, outType, outShortID = t.ID, domain.EntityTask, t.ShortID
	case domain.AddKindDecision:
		// Decisions are governed rules: route through Decide, never bare.
		if strings.TrimSpace(in.Rule) == "" {
			return nil, nil, fmt.Errorf("trace_add: kind=decision requires rule; decisions are governed rules — use trace_decide action=decide with rule/why/applies_to/authority/actor")
		}
		rationale := in.Why
		if rationale == "" {
			rationale = in.Body
		}
		cfg, _, err := config.Load(abs)
		if err != nil {
			return nil, nil, fmt.Errorf("trace_add: %w", err)
		}
		in.Actor, in.Authority, in.AppliesTo = cfg.ApplyDecisionDefaults(in.Actor, in.Authority, in.AppliesTo)
		// MCP never auto-signs (see toolDecide): caller proof only.
		proof := in.Proof
		d, err := svc.Decide(ctx, domain.DecideInput{
			ID: entityID, Title: in.Title, Rule: in.Rule, Why: rationale,
			ParentID: in.ParentID, Layer: in.Layer, Authority: in.Authority,
			AppliesTo: in.AppliesTo, Actor: in.Actor, Proof: proof,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("trace_add: %w", err)
		}
		outID, outType, outShortID = d.ID, domain.EntityDecision, d.ShortID
	case domain.AddKindAssumption:
		a, err := svc.CreateAssumption(ctx, domain.AssumptionInput{
			ID: entityID, Title: in.Title, Body: in.Body,
			SourceType: in.SourceType, Confidence: in.Confidence, Status: in.Status,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("trace_add: %w", err)
		}
		outID, outType = a.ID, domain.EntityAssumption
	case domain.AddKindDiscovery:
		d, err := svc.CreateDiscovery(ctx, domain.DiscoveryInput{
			ID: entityID, Title: in.Title, Body: in.Body,
			SourceType: in.SourceType, Confidence: in.Confidence, Status: in.Status,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("trace_add: %w", err)
		}
		outID, outType = d.ID, domain.EntityDiscovery
	case domain.AddKindPlanChange:
		p, err := svc.CreatePlanChange(ctx, domain.PlanChangeInput{
			ID: entityID, Title: in.Title, Body: in.Body,
			SourceType: in.SourceType, Confidence: in.Confidence, Status: in.Status,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("trace_add: %w", err)
		}
		outID, outType = p.ID, domain.EntityPlanChange
	case domain.AddKindClaim:
		c, err := svc.CreateClaim(ctx, domain.ClaimInput{
			ID: entityID, Title: in.Title, Body: in.Body,
			SourceType: in.SourceType, Confidence: in.Confidence, Status: in.Status,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("trace_add: %w", err)
		}
		outID, outType = c.ID, domain.EntityClaim
	case domain.AddKindEvidence:
		e, err := svc.CreateEvidence(ctx, domain.EvidenceInput{
			ID: entityID, Title: in.Title, Body: in.Body,
			SourceType: in.SourceType, Confidence: in.Confidence, Status: in.Status,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("trace_add: %w", err)
		}
		outID, outType = e.ID, domain.EntityEvidence
	default:
		return nil, nil, fmt.Errorf("trace_add: unknown kind %q", in.Kind)
	}

	out := map[string]any{"ok": true, "type": outType, "id": outID, "created": created}
	if outShortID != "" {
		out["short_id"] = outShortID
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(b)), nil, nil
}

func (s *Server) toolLink(ctx context.Context, _ *sdkmcp.CallToolRequest, in LinkInput) (*sdkmcp.CallToolResult, any, error) {
	if in.Rel == "" || in.From == "" || in.To == "" {
		return nil, nil, fmt.Errorf("trace_link: rel, from, and to are required")
	}
	switch in.Rel {
	case "goal-task", "decision-task", "discovery-plan-change", "discovery-mentions-task",
		"claim-evidence", "scope-member", "scope_member", "api-contract", "api_contract",
		"implements", "blocks":
	default:
		return nil, nil, fmt.Errorf("trace_link: unknown rel %q", in.Rel)
	}
	_, st, err := s.openStore(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	svc := domain.New(st)
	meta := domain.LinkMeta{SourceType: in.SourceType}
	fromID, toID, err := svc.ResolveLinkEndpoints(in.Rel, in.From, in.To)
	if err != nil {
		return nil, nil, wrapLinkErr(in.Rel, in.From, in.To, err)
	}
	// A self-link is never meaningful and silently produces a cycle in every
	// rel that is read back as a graph edge (#162). Checked on resolved
	// UUIDs so T1 -> <same task UUID> is also refused.
	if fromID == toID {
		return nil, nil, fmt.Errorf(
			"trace_link: rel %s cannot link an entity to itself (from == to == %q)", in.Rel, fromID)
	}
	in.From, in.To = fromID, toID

	switch in.Rel {
	case "goal-task":
		err = svc.LinkGoalTask(ctx, in.From, in.To, meta)
	case "decision-task":
		err = svc.LinkDecisionTask(ctx, in.From, in.To, meta)
	case "discovery-plan-change":
		err = svc.LinkDiscoveryPlanChange(ctx, in.From, in.To, meta)
	case "discovery-mentions-task":
		err = svc.LinkDiscoveryMentionsTask(ctx, in.From, in.To, meta)
	case "claim-evidence":
		err = svc.LinkClaimEvidence(ctx, in.From, in.To, meta)
	case "scope-member", "scope_member":
		err = svc.LinkScopeMember(ctx, in.From, in.To, meta)
	case "api-contract", "api_contract":
		err = svc.LinkAPIContract(ctx, in.From, in.To, meta)
	case "implements":
		err = svc.LinkImplements(ctx, in.From, in.To, meta)
	case "blocks":
		err = svc.LinkBlocks(ctx, in.From, in.To, meta)
	default:
		return nil, nil, fmt.Errorf("trace_link: unknown rel %q", in.Rel)
	}
	if err != nil {
		return nil, nil, wrapLinkErr(in.Rel, in.From, in.To, err)
	}
	b, err := json.Marshal(map[string]any{"ok": true, "rel": in.Rel, "from": in.From, "to": in.To})
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(b)), nil, nil
}

func (s *Server) toolTransition(ctx context.Context, _ *sdkmcp.CallToolRequest, in TransitionInput) (*sdkmcp.CallToolResult, any, error) {
	if in.TaskID == "" || in.ToState == "" || strings.TrimSpace(in.Reason) == "" {
		return nil, nil, fmt.Errorf("trace_transition: task_id, to_state, and reason are required")
	}
	actor := in.Actor
	if actor == "" {
		actor = "mcp"
	}
	abs, st, err := s.openStore(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	svc := domain.New(st)
	if resolved, err := svc.ResolveRef(ctx, domain.EntityTask, in.TaskID); err == nil {
		in.TaskID = resolved
	} // unknown/ambiguous: gate/transition below reports it clearly

	load := config.LoadEnforceModeDetail(abs)
	var warnings []string
	if load.Invalid && load.Warning != "" {
		warnings = append(warnings, load.Warning)
	}
	toDone := strings.EqualFold(strings.TrimSpace(in.ToState), store.WorkStateDone)
	runGate, rejectOnFail := config.DoneGateAction(in.Enforce, load.Mode)
	if toDone && runGate {
		res, gateErr := gate.Evaluate(ctx, st, gate.Input{TaskID: in.TaskID, For: gate.ForDone})
		allowed, violations := res.Allowed, res.Violations
		if gateErr != nil {
			return nil, nil, fmt.Errorf("trace_transition: gate: %w", gateErr)
		}
		if !allowed {
			if rejectOnFail {
				msg := "gate blocked"
				if len(violations) > 0 {
					msg = violations[0].Message
				}
				return nil, nil, fmt.Errorf("trace_transition: %s", msg)
			}
			for _, v := range violations {
				warnings = append(warnings, v.Message)
			}
		}
	}

	err = svc.TransitionTask(ctx, in.TaskID, in.ToState, domain.TransitionOptions{
		Actor:                  actor,
		Reason:                 in.Reason,
		EvidenceIDs:            in.EvidenceIDs,
		AllowDoneWithoutReview: in.AllowDone,
		AllowOperatorDone:      in.AsOperator,
	})
	if err != nil {
		return nil, nil, wrapToolErr("trace_transition", err)
	}
	out := map[string]any{"ok": true, "task": in.TaskID, "to": in.ToState}
	if in.AllowDone {
		out["warning"] = "allow_done escape hatch used; Review PASS and as_operator were bypassed"
	}
	if len(warnings) > 0 {
		out["warnings"] = warnings
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(b)), nil, nil
}

func (s *Server) toolReview(ctx context.Context, _ *sdkmcp.CallToolRequest, in ReviewInput) (*sdkmcp.CallToolResult, any, error) {
	_, st, err := s.openStore(in.Project)
	if err != nil {
		return nil, nil, err
	}
	if err := st.Close(); err != nil {
		return nil, nil, err
	}
	switch strings.ToLower(in.Action) {
	case "create":
		return s.reviewCreate(ctx, in)
	case "set":
		return s.reviewSet(ctx, in)
	default:
		return nil, nil, fmt.Errorf("trace_review: action must be create|set")
	}
}

func (s *Server) reviewCreate(ctx context.Context, in ReviewInput) (*sdkmcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.Title) == "" {
		return nil, nil, fmt.Errorf("trace_review create: title is required")
	}
	_, st, err := s.openStore(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	svc := domain.New(st)
	// Validate the task link target before creating anything, so a bogus
	// task_id cannot leave an orphaned review behind while the tool reports
	// an error (the caller would retry and create duplicates).
	if taskID := strings.TrimSpace(in.TaskID); taskID != "" {
		if _, err := svc.GetTask(ctx, taskID); err != nil {
			return nil, nil, wrapToolErr("trace_review create", err)
		}
	}

	r, err := svc.CreateReview(ctx, domain.ReviewInput{
		ID: in.ID, Title: in.Title, Body: in.Body,
		SourceType: in.SourceType, Confidence: in.Confidence,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("trace_review: %w", err)
	}
	if in.TaskID != "" {
		if err := svc.LinkReviewTask(ctx, r.ID, in.TaskID, domain.LinkMeta{}); err != nil {
			return nil, nil, fmt.Errorf("trace_review: link: %w", err)
		}
	}
	out := map[string]any{"ok": true, "id": r.ID, "type": domain.EntityReview, "result": r.Result}
	if in.TaskID != "" {
		if resolved, err := svc.ResolveRef(ctx, domain.EntityTask, in.TaskID); err == nil {
			in.TaskID = resolved
		}
		out["task"] = in.TaskID
		out["rel"] = domain.RelReviewJudgesTask
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(b)), nil, nil
}

func (s *Server) reviewSet(ctx context.Context, in ReviewInput) (*sdkmcp.CallToolResult, any, error) {
	if in.ID == "" || in.Result == "" || strings.TrimSpace(in.Reason) == "" {
		return nil, nil, fmt.Errorf("trace_review set: id, result, and reason are required")
	}
	actor := in.Actor
	if actor == "" {
		actor = "mcp"
	}
	_, st, err := s.openStore(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	svc := domain.New(st)
	if resolved, err := svc.ResolveRef(ctx, domain.EntityReview, in.ID); err == nil {
		in.ID = resolved
	}
	result := strings.ToUpper(in.Result)
	err = svc.SetReviewResult(ctx, in.ID, result, domain.ReviewResultOptions{
		Actor: actor, Reason: in.Reason,
	})
	if err != nil {
		return nil, nil, wrapToolErr("trace_review", err)
	}
	b, err := json.Marshal(map[string]any{"ok": true, "id": in.ID, "result": result})
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(b)), nil, nil
}
