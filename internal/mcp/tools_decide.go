package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mrchatam/Trace/internal/config"
	"github.com/mrchatam/Trace/internal/domain"
)

// DecideInput mirrors `trace decide|propose|supersede|accept|reject` and
// `trace decisions` (action=tree). Actor is a claimed string, not verified
// identity: "user"/"user:<name>" claims the user, anything else is an agent.
type DecideInput struct {
	Project         string          `json:"project,omitempty" jsonschema:"optional project root override"`
	Action          string          `json:"action" jsonschema:"decide|propose|supersede|accept|reject|reconfirm|retire|relayer|relate|unrelate|retype|tree|sweep|stale|lineage|session_start|session_end|session_show|claim|claim_release|claims|actors|route"`
	DecisionID      string          `json:"decision_id,omitempty" jsonschema:"target decision (propose/supersede) or proposal (accept/reject/reconfirm); ref: short id D<n>, UUID, UUID prefix >=6 chars, or exact title"`
	Title           string          `json:"title,omitempty" jsonschema:"decision title (decide; successor title for propose/supersede)"`
	Rule            string          `json:"rule,omitempty" jsonschema:"enforceable rule statement"`
	Why             string          `json:"why,omitempty" jsonschema:"rationale; required for propose/supersede"`
	Trigger         string          `json:"trigger,omitempty" jsonschema:"change trigger e.g. new_evidence|changed_requirement|better_judgement"`
	ParentID        string          `json:"parent_id,omitempty" jsonschema:"parent decision ref this refines: short id D<n>, UUID, UUID prefix >=6 chars, or exact title"`
	Relations       []RelationInput `json:"relations,omitempty" jsonschema:"typed relations from the new decision (action=decide): [{kind: refines|constrains|depends_on|conflicts_with|supersedes, to_id: decision ref}]"`
	Layer           *float64        `json:"layer,omitempty" jsonschema:"layer (default parent+1 or 0)"`
	Authority       string          `json:"authority,omitempty" jsonschema:"user|agent|provisional (default: .trace/config.json default_authority, else user decider=user at any layer; agent decider layer0=user, deeper=agent)"`
	AppliesTo       []string        `json:"applies_to,omitempty" jsonschema:"path globs this decision governs, e.g. auth/** (default: .trace/config.json default_applies_to)"`
	Model           string          `json:"model,omitempty" jsonschema:"model/agent provenance (default: config default_model)"`
	Confidence      *float64        `json:"confidence,omitempty" jsonschema:"provenance confidence 0..1"`
	SessionID       string          `json:"session_id,omitempty" jsonschema:"session lineage id (default TRACE_SESSION_ID/config); lineage/session_show target"`
	ParentSessionID string          `json:"parent_session_id,omitempty" jsonschema:"parent session id (spawn lineage)"`
	SpawnedBy       string          `json:"spawned_by,omitempty" jsonschema:"actor that spawned this session"`
	Actor           string          `json:"actor,omitempty" jsonschema:"claimed actor: user[:name] | agent[:name] (default: .trace/config.json actor)"`
	Propose         bool            `json:"propose,omitempty" jsonschema:"record as proposal instead of accepted (action=decide)"`
	TaskID          string          `json:"task_id,omitempty" jsonschema:"task ref (action=claim|actors)"`
	Path            string          `json:"path,omitempty" jsonschema:"project-relative path or glob (action=claim: claimed path; action=actors: relevance scope)"`
	ClaimID         string          `json:"claim_id,omitempty" jsonschema:"actor claim id (action=claim_release)"`
	Note            string          `json:"note,omitempty" jsonschema:"claim note for other actors (action=claim)"`
	TTLMinutes      *float64        `json:"ttl_minutes,omitempty" jsonschema:"claim lifetime minutes (action=claim; default 120, max 10080)"`
	SinceHours      *float64        `json:"since_hours,omitempty" jsonschema:"recent-decisions window hours (action=actors; default 168)"`
	Text            string          `json:"text,omitempty" jsonschema:"task description text (action=route; alone or augmenting task_id)"`
	Paths           []string        `json:"paths,omitempty" jsonschema:"paths the work will touch (action=route)"`
	Limit           *int            `json:"limit,omitempty" jsonschema:"max recommendations 1..20 (action=route; default 8)"`
	Record          bool            `json:"record,omitempty" jsonschema:"record routing as route.recommended event (action=route)"`
	RecordDecision  bool            `json:"record_decision,omitempty" jsonschema:"record routing as agent-authority decision (action=route)"`
	Proof           string          `json:"proof,omitempty" jsonschema:"base64 ed25519 user signature for user-authority actions when identity is enforced (user_public_key configured); omit when the server holds the key via TRACE_USER_KEY"`
}

// RelationInput is one typed decision->decision edge (trace_decide).
type RelationInput struct {
	Kind     string `json:"kind" jsonschema:"refines|constrains|depends_on|conflicts_with|supersedes (new kind for retype)"`
	FromKind string `json:"from_kind,omitempty" jsonschema:"old kind (action=retype)"`
	ToID     string `json:"to_id" jsonschema:"target decision ref: short id D<n>, UUID, UUID prefix >=6 chars, or exact title"`
}

func (s *Server) toolDecide(ctx context.Context, _ *sdkmcp.CallToolRequest, in DecideInput) (*sdkmcp.CallToolResult, any, error) {
	abs, st, err := s.openStore(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	svc, err := domain.NewForProject(st, abs)
	if err != nil {
		return nil, nil, fmt.Errorf("trace_decide: %w", err)
	}
	// Transparent signing when this server process holds the user
	// key (TRACE_USER_KEY / config user_key_path); otherwise the
	// caller-supplied proof is used as-is.
	sign := func(action domain.UserAction) string {
		if in.Proof != "" {
			return in.Proof
		}
		cfg, _, err := config.Load(abs)
		if err != nil {
			return ""
		}
		proof, _ := domain.SignIfKeyAvailable(cfg.UserKeyPath, action)
		return proof
	}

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
		if in.SessionID == "" {
			in.SessionID = ident.SessionID
		}
		if in.ParentSessionID == "" {
			in.ParentSessionID = ident.ParentSessionID
		}
		if in.SpawnedBy == "" {
			in.SpawnedBy = ident.SpawnedBy
		}
		di := domain.DecideInput{
			Title: in.Title, Rule: in.Rule, Why: in.Why, ParentID: in.ParentID,
			Authority: in.Authority, AppliesTo: in.AppliesTo, Actor: in.Actor, Model: in.Model, Confidence: in.Confidence, Propose: in.Propose, SessionID: in.SessionID, ParentSessionID: in.ParentSessionID, SpawnedBy: in.SpawnedBy,
			Proof: sign(domain.UserAction{Action: "decide", Actor: in.Actor, Title: in.Title, Rule: in.Rule, Why: in.Why}),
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
	case "propose", "supersede":
		ci := domain.ChangeInput{
			DecisionID: in.DecisionID, Title: in.Title, Rule: in.Rule, Why: in.Why,
			Trigger: in.Trigger, Authority: in.Authority, Actor: in.Actor, Model: in.Model, Confidence: in.Confidence, SessionID: in.SessionID, ParentSessionID: in.ParentSessionID, SpawnedBy: in.SpawnedBy,
			Proof: sign(domain.UserAction{Action: "supersede", Actor: in.Actor, Target: in.DecisionID, Title: in.Title, Rule: in.Rule, Why: in.Why}),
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
		ctx = domain.WithUserProof(ctx, sign(domain.UserAction{Action: "accept", Actor: in.Actor, Target: in.DecisionID, Why: in.Why}))
		v, err := svc.AcceptProposal(ctx, in.DecisionID, in.Actor, in.Why)
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "decision": v}
	case "reject":
		ctx = domain.WithUserProof(ctx, sign(domain.UserAction{Action: "reject", Actor: in.Actor, Target: in.DecisionID, Why: in.Why}))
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
	case "retire":
		ctx = domain.WithUserProof(ctx, sign(domain.UserAction{Action: "retire", Actor: in.Actor, Target: in.DecisionID, Why: in.Why}))
		v, err := svc.RetireDecision(ctx, in.DecisionID, in.Actor, in.Why)
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "decision": v}
	case "relayer":
		if in.Layer == nil {
			return nil, nil, fmt.Errorf("trace_decide: action=relayer requires layer")
		}
		ctx = domain.WithUserProof(ctx, sign(domain.UserAction{
			Action: "relayer", Actor: in.Actor, Target: in.DecisionID, Why: in.Why,
			Extra: fmt.Sprintf("layer=%d parent=%s", int(*in.Layer), in.ParentID),
		}))
		v, err := svc.RelayerDecision(ctx, in.DecisionID, int(*in.Layer), in.ParentID, in.Actor, in.Why)
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "decision": v}
	case "relate":
		if len(in.Relations) != 1 {
			return nil, nil, fmt.Errorf("trace_decide: action=relate requires exactly one relations entry {kind,to_id} with decision_id as from")
		}
		rel := in.Relations[0]
		ctx = domain.WithUserProof(ctx, sign(domain.UserAction{
			Action: "relate", Actor: in.Actor, Target: in.DecisionID, Why: in.Why,
			Extra: rel.Kind + " " + rel.ToID,
		}))
		if err := svc.AddDecisionRelation(ctx, in.DecisionID, rel.Kind, rel.ToID, in.Actor, in.Why); err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "from": in.DecisionID, "kind": rel.Kind, "to": rel.ToID}
	case "unrelate":
		if len(in.Relations) != 1 {
			return nil, nil, fmt.Errorf("trace_decide: action=unrelate requires exactly one relations entry {kind,to_id} with decision_id as from")
		}
		rel := in.Relations[0]
		ctx = domain.WithUserProof(ctx, sign(domain.UserAction{
			Action: "unrelate", Actor: in.Actor, Target: in.DecisionID, Why: in.Why,
			Extra: rel.Kind + " " + rel.ToID,
		}))
		if err := svc.RemoveDecisionRelation(ctx, in.DecisionID, rel.Kind, rel.ToID, in.Actor, in.Why); err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "from": in.DecisionID, "kind": rel.Kind, "to": rel.ToID, "removed": true}
	case "retype":
		if len(in.Relations) != 1 || in.Relations[0].FromKind == "" {
			return nil, nil, fmt.Errorf("trace_decide: action=retype requires exactly one relations entry {from_kind,kind,to_id} with decision_id as from")
		}
		rel := in.Relations[0]
		ctx = domain.WithUserProof(ctx, sign(domain.UserAction{
			Action: "retype", Actor: in.Actor, Target: in.DecisionID, Why: in.Why,
			Extra: rel.FromKind + "->" + rel.Kind + " " + rel.ToID,
		}))
		if err := svc.RetypeDecisionRelation(ctx, in.DecisionID, rel.FromKind, rel.Kind, rel.ToID, in.Actor, in.Why); err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "from": in.DecisionID, "from_kind": rel.FromKind, "to_kind": rel.Kind, "to": rel.ToID}
	case "sweep":
		rep, err := svc.ContradictionSweep()
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "sweep": rep}
	case "stale":
		rep, err := svc.Staleness(ctx, domain.StaleOptions{Root: abs})
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "stale": rep}
	case "route":
		cfg, _, err := config.Load(abs)
		if err != nil {
			return nil, nil, fmt.Errorf("trace_decide: %w", err)
		}
		ident := cfg.ResolveSessionIdentity()
		pick := func(a, b string) string {
			if a != "" {
				return a
			}
			return b
		}
		limit := 0
		if in.Limit != nil {
			limit = *in.Limit
		}
		paths := in.Paths
		if in.Path != "" {
			paths = append([]string{in.Path}, paths...)
		}
		res, err := svc.Route(ctx, domain.RouteInput{
			TaskRef: in.TaskID, Text: in.Text, Paths: paths, Limit: limit,
			Custom: cfg.Routes, Record: in.Record, RecordDecision: in.RecordDecision,
			Actor: pick(in.Actor, ident.Actor), Model: pick(in.Model, ident.Model),
			SessionID:       pick(in.SessionID, ident.SessionID),
			ParentSessionID: pick(in.ParentSessionID, ident.ParentSessionID),
			SpawnedBy:       pick(in.SpawnedBy, ident.SpawnedBy),
		})
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "route": res}
	case "tree":
		tree, err := svc.DecisionTree(ctx)
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "tree": tree}
	case "lineage":
		out2, err := svc.LineageForDecision(in.DecisionID)
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "lineage": out2}
	case "session_start":
		cfg, _, err := config.Load(abs)
		if err != nil {
			return nil, nil, fmt.Errorf("trace_decide: %w", err)
		}
		ident := cfg.ResolveSessionIdentity()
		pick := func(a, b string) string {
			if a != "" {
				return a
			}
			return b
		}
		sess, err := svc.StartSession(domain.SessionInput{
			ID: pick(in.SessionID, ident.SessionID), Actor: pick(in.Actor, ident.Actor),
			Model: pick(in.Model, ident.Model), ParentSessionID: pick(in.ParentSessionID, ident.ParentSessionID),
			SpawnedBy: pick(in.SpawnedBy, ident.SpawnedBy), Summary: in.Why,
		})
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "session": sess}
	case "session_end":
		sess, err := svc.EndSession(in.SessionID, in.Actor, in.Why)
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "session": sess}
	case "session_show":
		out2, err := svc.LineageForSession(in.SessionID)
		if err != nil {
			return nil, nil, wrapToolErr("trace_decide", err)
		}
		out = map[string]any{"ok": true, "lineage": out2}
	case "claim", "claim_release", "claims", "actors":
		cfg, _, err := config.Load(abs)
		if err != nil {
			return nil, nil, fmt.Errorf("trace_decide: %w", err)
		}
		ident := cfg.ResolveSessionIdentity()
		pick := func(a, b string) string {
			if a != "" {
				return a
			}
			return b
		}
		sessionID, actor := pick(in.SessionID, ident.SessionID), pick(in.Actor, ident.Actor)
		switch in.Action {
		case "claim":
			var ttl time.Duration
			if in.TTLMinutes != nil {
				ttl = time.Duration(*in.TTLMinutes * float64(time.Minute))
			}
			res, err := svc.ClaimWork(domain.ClaimWorkInput{
				SessionID: sessionID, Actor: actor, TaskID: in.TaskID,
				Path: in.Path, Note: in.Note, TTL: ttl,
			})
			if err != nil {
				return nil, nil, wrapToolErr("trace_decide", err)
			}
			out = map[string]any{"ok": true, "claim_result": res}
		case "claim_release":
			c, err := svc.ReleaseClaim(in.ClaimID, sessionID)
			if err != nil {
				return nil, nil, wrapToolErr("trace_decide", err)
			}
			out = map[string]any{"ok": true, "claim": c}
		case "claims":
			claims, err := svc.ActiveClaims()
			if err != nil {
				return nil, nil, wrapToolErr("trace_decide", err)
			}
			out = map[string]any{"ok": true, "claims": claims, "count": len(claims)}
		case "actors":
			var window time.Duration
			if in.SinceHours != nil {
				window = time.Duration(*in.SinceHours * float64(time.Hour))
			}
			res, err := svc.Actors(domain.ActorsInput{
				Path: in.Path, TaskID: in.TaskID,
				ExcludeSession: sessionID, ExcludeActor: actor, Window: window,
			})
			if err != nil {
				return nil, nil, wrapToolErr("trace_decide", err)
			}
			out = map[string]any{"ok": true, "actors_result": res}
		}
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
	Project      string `json:"project,omitempty" jsonschema:"optional project root override"`
	Path         string `json:"path,omitempty" jsonschema:"project-relative path being edited"`
	TaskID       string `json:"task_id,omitempty" jsonschema:"task ref: short id T<n>, UUID, UUID prefix >=6 chars, or exact title"`
	Core         bool   `json:"core,omitempty" jsonschema:"return always-on core rules (layer 0 / user-authority) + markdown block instead of path packet"`
	Budget       *int   `json:"budget,omitempty" jsonschema:"relevance budget in estimated chars: trim low-relevance rules to fit, always keep layer-0/user-authority/needs_review, explain trims in dropped[] with scores + sufficiency signal"`
	BudgetTokens *int   `json:"budget_tokens,omitempty" jsonschema:"relevance budget in approx tokens (4 chars/token); alternative to budget, not both"`
}

func (s *Server) toolRules(ctx context.Context, _ *sdkmcp.CallToolRequest, in RulesInput) (*sdkmcp.CallToolResult, any, error) {
	_, st, err := s.openStore(in.Project)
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
		b, err := json.Marshal(map[string]any{"ok": true, "core_rules": rules, "markdown": domain.RenderCoreRules(rules)})
		if err != nil {
			return nil, nil, err
		}
		return textResult(string(b)), nil, nil
	}
	res, err := domain.New(st).RulesForBudget(ctx, in.Path, in.TaskID, budgetChars)
	if err != nil {
		return nil, nil, wrapToolErr("trace_rules", err)
	}
	b, err := json.Marshal(map[string]any{"ok": true, "rules_result": res})
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(b)), nil, nil
}
