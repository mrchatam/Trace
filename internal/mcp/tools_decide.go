package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mrchatam/Trace/internal/config"
	"github.com/mrchatam/Trace/internal/domain"
)

// DecideInput: trace_decide actions decide|supersede|retire|
// relayer|rescope|reconfirm|relate|unrelate|retype|tree (Phase 4 slim;
// propose/accept/reject moved to trace_propose, stale to
// trace_why, sessions/claims to the CLI).
type DecideInput struct {
	Project    string          `json:"project,omitempty" jsonschema:"project root override"`
	Action     string          `json:"action" jsonschema:"decide|supersede|retire|relayer|rescope|reconfirm|relate|unrelate|retype|tree"`
	DecisionID string          `json:"decision_id,omitempty" jsonschema:"target decision ref"`
	Title      string          `json:"title,omitempty" jsonschema:"decision/successor title"`
	Rule       string          `json:"rule,omitempty" jsonschema:"enforceable rule statement"`
	Why        string          `json:"why,omitempty" jsonschema:"rationale (required: supersede/retire/relayer/rescope)"`
	Trigger    string          `json:"trigger,omitempty" jsonschema:"change trigger"`
	ParentID   string          `json:"parent_id,omitempty" jsonschema:"parent decision ref"`
	Relations  []RelationInput `json:"relations,omitempty" jsonschema:"typed edges [{kind,to_id}]"`
	Layer      *float64        `json:"layer,omitempty" jsonschema:"layer (default parent+1; root user=0, agent=2)"`
	Authority  string          `json:"authority,omitempty" jsonschema:"user|agent|provisional"`
	AppliesTo  []string        `json:"applies_to,omitempty" jsonschema:"path globs governed"`
	Model      string          `json:"model,omitempty" jsonschema:"model provenance"`
	Confidence *float64        `json:"confidence,omitempty" jsonschema:"confidence 0..1"`
	Actor      string          `json:"actor,omitempty" jsonschema:"claimed actor user[:name]|agent[:name]"`
	SessionID  string          `json:"session_id,omitempty" jsonschema:"session lineage id"`
	Proof      string          `json:"proof,omitempty" jsonschema:"ed25519 user signature; MCP never auto-signs"`
}

// RelationInput is one typed decision->decision edge.
type RelationInput struct {
	Kind     string `json:"kind" jsonschema:"refines|constrains|depends_on|conflicts_with|supersedes"`
	FromKind string `json:"from_kind,omitempty" jsonschema:"old kind (retype)"`
	ToID     string `json:"to_id" jsonschema:"target decision ref"`
}

// ProposeInput: trace_propose actions propose|accept|reject|withdraw.
type ProposeInput struct {
	Project    string   `json:"project,omitempty" jsonschema:"project root override"`
	Action     string   `json:"action" jsonschema:"propose|accept|reject|withdraw"`
	DecisionID string   `json:"decision_id" jsonschema:"decision/proposal ref"`
	Title      string   `json:"title,omitempty" jsonschema:"successor title (propose)"`
	Rule       string   `json:"rule,omitempty" jsonschema:"successor rule (propose)"`
	Why        string   `json:"why,omitempty" jsonschema:"rationale (required: propose|withdraw)"`
	Trigger    string   `json:"trigger,omitempty" jsonschema:"change trigger"`
	Authority  string   `json:"authority,omitempty" jsonschema:"user|agent|provisional"`
	AppliesTo  []string `json:"applies_to,omitempty" jsonschema:"path globs governed"`
	Model      string   `json:"model,omitempty" jsonschema:"model provenance"`
	Confidence *float64 `json:"confidence,omitempty" jsonschema:"confidence 0..1"`
	Actor      string   `json:"actor,omitempty" jsonschema:"claimed actor user[:name]|agent[:name]"`
	Proof      string   `json:"proof,omitempty" jsonschema:"ed25519 user signature; MCP never auto-signs"`
}

// openGovernance opens a writer store + project service with the
// caller proof in ctx. MCP never auto-signs (Phase 2): a user key
// on this host must not mint user authority for an agent caller.
func (s *Server) openGovernance(project, proof string) (string, *domain.Service, func(), error) {
	abs, st, err := s.openStore(project)
	if err != nil {
		return "", nil, nil, err
	}
	svc, err := domain.NewForProject(st, abs)
	if err != nil {
		st.Close()
		return "", nil, nil, err
	}
	_ = proof
	return abs, svc, func() { st.Close() }, nil
}

func marshalOut(out any) (*sdkmcp.CallToolResult, any, error) {
	b, err := json.Marshal(out)
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(b)), nil, nil
}

func (s *Server) toolDecide(ctx context.Context, _ *sdkmcp.CallToolRequest, in DecideInput) (*sdkmcp.CallToolResult, any, error) {
	abs, svc, closeStore, err := s.openGovernance(in.Project, in.Proof)
	if err != nil {
		return nil, nil, fmt.Errorf("trace_decide: %w", err)
	}
	defer closeStore()
	ctx = domain.WithUserProof(ctx, in.Proof)

	var out any
	switch in.Action {
	case "decide":
		cfg, _, err := config.Load(abs)
		if err != nil {
			return nil, nil, fmt.Errorf("trace_decide: %w", err)
		}
		in.Actor, in.Authority, in.AppliesTo = cfg.ApplyDecisionDefaults(in.Actor, in.Authority, in.AppliesTo)
		if in.Model == "" {
			in.Model = cfg.DefaultModel
		}
		ident := cfg.ResolveSessionIdentity()
		di := domain.DecideInput{
			Title: in.Title, Rule: in.Rule, Why: in.Why, ParentID: in.ParentID,
			Authority: in.Authority, AppliesTo: in.AppliesTo, Actor: in.Actor,
			Model: in.Model, Confidence: in.Confidence, Proof: in.Proof,
			SessionID:       firstNonEmpty(in.SessionID, ident.SessionID),
			ParentSessionID: ident.ParentSessionID, SpawnedBy: ident.SpawnedBy,
		}
		if in.Layer != nil {
			layer := int(*in.Layer)
			di.Layer = &layer
		}
		for _, r := range in.Relations {
			di.Relations = append(di.Relations, domain.DecisionRelationInput{Kind: r.Kind, ToID: r.ToID})
		}
		v, err := svc.Decide(ctx, di)
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "decision": v}
	case "supersede":
		v, err := svc.Supersede(ctx, changeInput(in.DecisionID, in.Title, in.Rule, in.Why, in.Trigger, in.Authority, in.AppliesTo, in.Model, in.Confidence, in.Actor, in.Proof))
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
	case "retire":
		v, err := svc.RetireDecision(ctx, in.DecisionID, in.Actor, in.Why)
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "decision": v}
	case "relayer":
		if in.Layer == nil {
			return nil, nil, fmt.Errorf("trace_decide: action=relayer requires layer")
		}
		v, err := svc.RelayerDecision(ctx, in.DecisionID, int(*in.Layer), in.ParentID, in.Actor, in.Why)
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "decision": v}
	case "rescope":
		// Single-decision scope move (rename); bulk prefix rescope
		// is CLI-only (trace decisions rescope --from-prefix …).
		r, err := svc.RescopeDecision(ctx, in.DecisionID, in.AppliesTo, in.Actor, in.Why)
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "decision": r.Decision, "old_scopes": r.OldScopes, "new_scopes": r.NewScopes}
	case "relate", "unrelate", "retype":
		if len(in.Relations) != 1 {
			return nil, nil, fmt.Errorf("trace_decide: action=%s requires exactly one relations entry {kind,to_id}", in.Action)
		}
		rel := in.Relations[0]
		var err error
		switch in.Action {
		case "relate":
			err = svc.AddDecisionRelation(ctx, in.DecisionID, rel.Kind, rel.ToID, in.Actor, in.Why)
		case "unrelate":
			err = svc.RemoveDecisionRelation(ctx, in.DecisionID, rel.Kind, rel.ToID, in.Actor, in.Why)
		case "retype":
			if rel.FromKind == "" {
				return nil, nil, fmt.Errorf("trace_decide: action=retype requires relations[0].from_kind")
			}
			err = svc.RetypeDecisionRelation(ctx, in.DecisionID, rel.FromKind, rel.Kind, rel.ToID, in.Actor, in.Why)
		}
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "from": in.DecisionID, "kind": rel.Kind, "to": rel.ToID}
	case "tree":
		tree, err := svc.DecisionTree(ctx)
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "tree": tree}
	default:
		return nil, nil, fmt.Errorf("trace_decide: action %q must be %s", in.Action, join(decideActions))
	}
	return marshalOut(out)
}

func (s *Server) toolPropose(ctx context.Context, _ *sdkmcp.CallToolRequest, in ProposeInput) (*sdkmcp.CallToolResult, any, error) {
	_, svc, closeStore, err := s.openGovernance(in.Project, in.Proof)
	if err != nil {
		return nil, nil, fmt.Errorf("trace_propose: %w", err)
	}
	defer closeStore()
	ctx = domain.WithUserProof(ctx, in.Proof)

	var v domain.DecisionView
	switch in.Action {
	case "propose":
		v, err = svc.ProposeChange(ctx, changeInput(in.DecisionID, in.Title, in.Rule, in.Why, in.Trigger, in.Authority, in.AppliesTo, in.Model, in.Confidence, in.Actor, in.Proof))
	case "accept":
		v, err = svc.AcceptProposal(ctx, in.DecisionID, in.Actor, in.Why)
	case "reject":
		v, err = svc.RejectProposal(ctx, in.DecisionID, in.Actor, in.Why)
	case "withdraw":
		v, err = svc.WithdrawProposal(ctx, in.DecisionID, in.Actor, in.Why)
	default:
		return nil, nil, fmt.Errorf("trace_propose: action %q must be %s", in.Action, join(proposeActions))
	}
	if err != nil {
		return nil, nil, wrapToolErr("trace_propose", err)
	}
	return marshalOut(map[string]any{"ok": true, "decision": v})
}

func changeInput(decisionID, title, rule, why, trigger, authority string, appliesTo []string, model string, confidence *float64, actor, proof string) domain.ChangeInput {
	ci := domain.ChangeInput{
		DecisionID: decisionID, Title: title, Rule: rule, Why: why,
		Trigger: trigger, Authority: authority, Actor: actor,
		Model: model, Confidence: confidence, Proof: proof,
	}
	if appliesTo != nil {
		ci.AppliesTo = appliesTo
	}
	return ci
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// RulesInput mirrors `trace rules`.
type RulesInput struct {
	Project      string `json:"project,omitempty" jsonschema:"project root override"`
	Path         string `json:"path,omitempty" jsonschema:"project-relative path being edited"`
	TaskID       string `json:"task_id,omitempty" jsonschema:"task ref"`
	Core         bool   `json:"core,omitempty" jsonschema:"always-on core rules instead of path packet"`
	Budget       *int   `json:"budget,omitempty" jsonschema:"relevance budget, est. chars"`
	BudgetTokens *int   `json:"budget_tokens,omitempty" jsonschema:"relevance budget, approx tokens"`
}

func (s *Server) toolRules(ctx context.Context, _ *sdkmcp.CallToolRequest, in RulesInput) (*sdkmcp.CallToolResult, any, error) {
	_, st, err := s.openStoreReadOnly(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	budgetChars := 0
	if in.Budget != nil && in.BudgetTokens != nil {
		return nil, nil, wrapToolErr("trace_rules", fmt.Errorf("budget and budget_tokens are mutually exclusive"))
	}
	if in.Budget != nil {
		budgetChars = *in.Budget
	}
	if in.BudgetTokens != nil {
		budgetChars = *in.BudgetTokens * 4
	}
	if (in.Budget != nil || in.BudgetTokens != nil) && budgetChars <= 0 {
		return nil, nil, wrapToolErr("trace_rules", fmt.Errorf("budget must be positive"))
	}
	if budgetChars > 0 && in.Core {
		return nil, nil, wrapToolErr("trace_rules", fmt.Errorf("budget applies to the path/task packet, not core"))
	}
	if in.Core {
		rules, err := domain.New(st).CoreRules(ctx)
		if err != nil {
			return nil, nil, wrapToolErr("trace_rules", err)
		}
		return marshalOut(map[string]any{"ok": true, "core_rules": rules, "markdown": domain.RenderCoreRules(rules)})
	}
	res, err := domain.New(st).RulesForBudget(ctx, in.Path, in.TaskID, budgetChars)
	if err != nil {
		return nil, nil, wrapToolErr("trace_rules", err)
	}
	return marshalOut(map[string]any{"ok": true, "rules_result": res})
}
