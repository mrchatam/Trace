package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mrchatam/Trace/internal/domain"
)

// DecideInput mirrors `trace decide|propose|supersede|accept|reject` and
// `trace decisions` (action=tree). Actor is a claimed string, not verified
// identity: "user"/"user:<name>" claims the user, anything else is an agent.
type DecideInput struct {
	Project    string   `json:"project,omitempty" jsonschema:"optional project root override"`
	Action     string   `json:"action" jsonschema:"decide|propose|supersede|accept|reject|reconfirm|tree"`
	DecisionID string   `json:"decision_id,omitempty" jsonschema:"target decision (propose/supersede) or proposal (accept/reject/reconfirm)"`
	Title      string   `json:"title,omitempty" jsonschema:"decision title (decide; successor title for propose/supersede)"`
	Rule       string   `json:"rule,omitempty" jsonschema:"enforceable rule statement"`
	Why        string   `json:"why,omitempty" jsonschema:"rationale; required for propose/supersede"`
	Trigger    string   `json:"trigger,omitempty" jsonschema:"change trigger e.g. new_evidence|changed_requirement|better_judgement"`
	ParentID   string   `json:"parent_id,omitempty" jsonschema:"parent decision id this refines"`
	Layer      *float64 `json:"layer,omitempty" jsonschema:"layer (default parent+1 or 0)"`
	Authority  string   `json:"authority,omitempty" jsonschema:"user|agent|provisional (default layer0=user, deeper=agent)"`
	AppliesTo  []string `json:"applies_to,omitempty" jsonschema:"path globs this decision governs, e.g. auth/**"`
	Actor      string   `json:"actor,omitempty" jsonschema:"claimed actor: user[:name] | agent[:name]"`
	Propose    bool     `json:"propose,omitempty" jsonschema:"record as proposal instead of accepted (action=decide)"`
}

func (s *Server) toolDecide(ctx context.Context, _ *sdkmcp.CallToolRequest, in DecideInput) (*sdkmcp.CallToolResult, any, error) {
	_, st, err := s.openStore(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	svc := domain.New(st)

	var out any
	switch in.Action {
	case "decide":
		di := domain.DecideInput{
			Title: in.Title, Rule: in.Rule, Why: in.Why, ParentID: in.ParentID,
			Authority: in.Authority, AppliesTo: in.AppliesTo, Actor: in.Actor, Propose: in.Propose,
		}
		if in.Layer != nil {
			layer := int(*in.Layer)
			di.Layer = &layer
		}
		v, err := svc.Decide(ctx, di)
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "decision": v}
	case "propose", "supersede":
		ci := domain.ChangeInput{
			DecisionID: in.DecisionID, Title: in.Title, Rule: in.Rule, Why: in.Why,
			Trigger: in.Trigger, Authority: in.Authority, Actor: in.Actor,
		}
		if in.AppliesTo != nil {
			ci.AppliesTo = in.AppliesTo
		}
		var v domain.DecisionView
		var err error
		if in.Action == "propose" {
			v, err = svc.ProposeChange(ctx, ci)
		} else {
			v, err = svc.Supersede(ctx, ci)
		}
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "decision": v}
	case "accept":
		v, err := svc.AcceptProposal(ctx, in.DecisionID, in.Actor, in.Why)
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "decision": v}
	case "reject":
		v, err := svc.RejectProposal(ctx, in.DecisionID, in.Actor, in.Why)
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "decision": v}
	case "reconfirm":
		v, err := svc.ReconfirmDecision(ctx, in.DecisionID, in.Actor)
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "decision": v}
	case "tree":
		tree, err := svc.DecisionTree(ctx)
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "tree": tree}
	default:
		return nil, nil, fmt.Errorf("trace_decide: action %q must be %s", in.Action, join(decideActions))
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(b)), nil, nil
}

// RulesInput mirrors `trace rules`.
type RulesInput struct {
	Project string `json:"project,omitempty" jsonschema:"optional project root override"`
	Path    string `json:"path,omitempty" jsonschema:"project-relative path being edited"`
	TaskID  string `json:"task_id,omitempty" jsonschema:"task id"`
}

func (s *Server) toolRules(ctx context.Context, _ *sdkmcp.CallToolRequest, in RulesInput) (*sdkmcp.CallToolResult, any, error) {
	_, st, err := s.openStore(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	res, err := domain.New(st).RulesFor(ctx, in.Path, in.TaskID)
	if err != nil {
		return nil, nil, wrapToolErr("trace_rules", err)
	}
	b, err := json.Marshal(map[string]any{"ok": true, "rules_result": res})
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(b)), nil, nil
}
