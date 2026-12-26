package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/mrchatam/Trace/internal/store"
)

// Decision governance: layered decisions that bind future work like rules.
//
// A decision is never edited in place to change its meaning. Change goes
// through a successor (supersession), recording predecessor, trigger/why,
// and who decided; descendants of a superseded decision are flagged
// needs_review until re-confirmed. Who may change a decision is part of
// the decision (change_authority):
//
//	user        only the user changes it; agents propose, old rule binds
//	agent       an agent may supersede on its judgement, with recorded why
//	provisional placeholder; refine freely, tree flags it as undecided debt
//
// Actor identity is a claimed string, not verified identity: "user" or
// "user:<name>" claims the user; anything else (incl. "agent:<name>" and
// empty) is an agent actor. This matches the existing operator-claim
// honesty model (flag != identity).

const (
	EventDecisionProposed   = "decision.proposed"
	EventDecisionAccepted   = "decision.accepted"
	EventDecisionSuperseded = "decision.superseded"
	EventDecisionRejected   = "decision.rejected"
	EventDecisionReconfirm  = "decision.reconfirmed"
)

// ErrAuthority is returned when an actor tries to change a decision above
// their authority level. The remedy is the proposal path.
type ErrAuthority struct {
	DecisionID string
	Authority  string
	Actor      string
	Msg        string
}

func (e *ErrAuthority) Error() string {
	if e.Msg != "" {
		return "domain: " + e.Msg
	}
	return fmt.Sprintf("domain: decision %s has change_authority=%s; actor %q may not change it directly — propose a change instead (trace propose / trace_decide action=propose) and keep following the current rule until the user accepts",
		e.DecisionID, e.Authority, e.Actor)
}

// IsUserActor reports whether a claimed actor string claims the user.
func IsUserActor(actor string) bool {
	a := strings.TrimSpace(strings.ToLower(actor))
	return a == "user" || strings.HasPrefix(a, "user:")
}

func normalizeAuthority(a string, layer int) (string, error) {
	a = strings.TrimSpace(strings.ToLower(a))
	if a == "" {
		// Layer default: skeleton decisions are user-locked, deeper
		// implementation decisions are agent-changeable. Explicit wins.
		if layer <= 0 {
			return store.AuthorityUser, nil
		}
		return store.AuthorityAgent, nil
	}
	switch a {
	case store.AuthorityUser, store.AuthorityAgent, store.AuthorityProvisional:
		return a, nil
	default:
		return "", &ErrValidation{Msg: fmt.Sprintf("authority %q must be user|agent|provisional", a)}
	}
}

// DecideInput records one decision (accepted, or proposed with Propose).
type DecideInput struct {
	ID        string
	Title     string
	Rule      string // enforceable statement
	Why       string // rationale; stored in body
	ParentID  string
	Layer     *int // nil = parent layer+1, or 0 for a root
	Authority string
	AppliesTo []string // path globs
	Relations []DecisionRelationInput
	Actor     string // claimed actor; recorded as decided_by
	Propose   bool   // record as proposal instead of accepted
}

// DecisionRelationInput is one typed edge from the new decision.
type DecisionRelationInput struct {
	Kind string // refines|constrains|depends_on|conflicts_with|supersedes
	ToID string
}

// DecisionView is the wire shape of a governed decision.
type DecisionView struct {
	ID              string   `json:"id"`
	Title           string   `json:"title"`
	Rule            string   `json:"rule,omitempty"`
	Why             string   `json:"why,omitempty"`
	ParentID        string   `json:"parent_id,omitempty"`
	Layer           int      `json:"layer"`
	DecidedBy       string   `json:"decided_by,omitempty"`
	ChangeAuthority string   `json:"change_authority"`
	Lifecycle       string   `json:"lifecycle"`
	SupersededByID  string   `json:"superseded_by_id,omitempty"`
	NeedsReview     bool     `json:"needs_review,omitempty"`
	AppliesTo       []string `json:"applies_to,omitempty"`
	CreatedAt       string   `json:"created_at,omitempty"`
}

func decisionView(d store.Decision, scopes []string) DecisionView {
	return DecisionView{
		ID: d.ID, Title: d.Title, Rule: d.Rule, Why: d.Body,
		ParentID: d.ParentID, Layer: d.Layer, DecidedBy: d.DecidedBy,
		ChangeAuthority: d.ChangeAuthority, Lifecycle: d.Lifecycle,
		SupersededByID: d.SupersededByID, NeedsReview: d.NeedsReview,
		AppliesTo: scopes, CreatedAt: d.CreatedAt,
	}
}

func (s *Service) viewOf(d store.Decision) (DecisionView, error) {
	scopes, err := s.store.DecisionScopesFor(d.ID)
	if err != nil {
		return DecisionView{}, err
	}
	return decisionView(d, scopes), nil
}

func (s *Service) appendDecisionEvent(typ string, d store.Decision, actor string, extra map[string]any) error {
	payload := map[string]any{
		"title": d.Title, "actor": actor, "authority": d.ChangeAuthority,
		"lifecycle": d.Lifecycle, "layer": d.Layer,
	}
	for k, v := range extra {
		payload[k] = v
	}
	raw, _ := json.Marshal(payload)
	_, err := s.store.AppendEvent(store.Event{
		Type: typ, EntityType: EntityDecision, EntityID: d.ID, PayloadJSON: string(raw),
	})
	return err
}

func validRelationKind(k string) bool {
	switch k {
	case store.RelKindRefines, store.RelKindConstrains, store.RelKindDependsOn,
		store.RelKindConflictsWith, store.RelKindSupersedes:
		return true
	}
	return false
}

// Decide records a decision. An agent actor recording a user-authority
// decision gets a proposal, not a binding rule: agents cannot mint
// user-locked rules.
func (s *Service) Decide(ctx context.Context, in DecideInput) (DecisionView, error) {
	_ = ctx
	if strings.TrimSpace(in.Title) == "" {
		return DecisionView{}, &ErrValidation{Msg: "decide: title is required"}
	}
	layer := 0
	if in.ParentID != "" {
		parent, err := s.store.GetDecision(in.ParentID)
		if err != nil {
			return DecisionView{}, err
		}
		layer = parent.Layer + 1
	}
	if in.Layer != nil {
		layer = *in.Layer
	}
	if layer < 0 {
		return DecisionView{}, &ErrValidation{Msg: "decide: layer must be >= 0"}
	}
	authority, err := normalizeAuthority(in.Authority, layer)
	if err != nil {
		return DecisionView{}, err
	}
	for _, r := range in.Relations {
		if !validRelationKind(r.Kind) {
			return DecisionView{}, &ErrValidation{Msg: fmt.Sprintf("decide: relation kind %q must be refines|constrains|depends_on|conflicts_with|supersedes", r.Kind)}
		}
		if _, err := s.store.GetDecision(r.ToID); err != nil {
			return DecisionView{}, err
		}
	}
	lifecycle := store.LifecycleAccepted
	if in.Propose || (authority == store.AuthorityUser && !IsUserActor(in.Actor)) {
		lifecycle = store.LifecycleProposed
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	var out store.Decision
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		var err error
		out, err = stx.UpsertDecision(store.Decision{
			ID: id, Title: strings.TrimSpace(in.Title), Body: in.Why,
			SourceType: DefaultSourceType, Status: store.StatusActive,
			ParentID: in.ParentID, Layer: layer, Rule: strings.TrimSpace(in.Rule),
			DecidedBy: strings.TrimSpace(in.Actor), ChangeAuthority: authority,
			Lifecycle: lifecycle,
		})
		if err != nil {
			return err
		}
		if err := stx.SetDecisionScopes(out.ID, in.AppliesTo); err != nil {
			return err
		}
		if in.ParentID != "" {
			if err := stx.InsertDecisionRelation(store.DecisionRelation{
				FromID: out.ID, ToID: in.ParentID, Kind: store.RelKindRefines,
			}); err != nil {
				return err
			}
		}
		for _, r := range in.Relations {
			if err := stx.InsertDecisionRelation(store.DecisionRelation{
				FromID: out.ID, ToID: r.ToID, Kind: r.Kind,
			}); err != nil {
				return err
			}
		}
		typ := EventDecisionAccepted
		if lifecycle == store.LifecycleProposed {
			typ = EventDecisionProposed
		}
		return tx.appendDecisionEvent(typ, out, in.Actor, map[string]any{"rule": out.Rule})
	})
	if err != nil {
		return DecisionView{}, err
	}
	return s.viewOf(out)
}

// ChangeInput proposes or directly supersedes an existing decision.
type ChangeInput struct {
	DecisionID string // the decision being changed
	Title      string // successor title; defaults to predecessor title
	Rule       string // successor rule; defaults to predecessor rule
	Why        string // mandatory: why the change (trigger/rationale)
	Trigger    string // e.g. new_evidence|changed_requirement|better_judgement
	Actor      string
	Authority  string   // successor authority; defaults to predecessor's
	AppliesTo  []string // successor scopes; nil = inherit predecessor's
}

// ProposeChange records a successor proposal. The current rule keeps
// binding until the proposal is accepted at the required authority.
func (s *Service) ProposeChange(ctx context.Context, in ChangeInput) (DecisionView, error) {
	return s.changeDecision(ctx, in, true)
}

// Supersede directly replaces a decision with a successor. Refused for
// user-authority decisions when the actor is not the user.
func (s *Service) Supersede(ctx context.Context, in ChangeInput) (DecisionView, error) {
	return s.changeDecision(ctx, in, false)
}

func (s *Service) changeDecision(ctx context.Context, in ChangeInput, propose bool) (DecisionView, error) {
	_ = ctx
	if strings.TrimSpace(in.Why) == "" {
		return DecisionView{}, &ErrValidation{Msg: "change: --why is required (agents must know why a decision changed)"}
	}
	old, err := s.store.GetDecision(in.DecisionID)
	if err != nil {
		return DecisionView{}, err
	}
	if old.Lifecycle != store.LifecycleAccepted {
		return DecisionView{}, &ErrValidation{Msg: fmt.Sprintf("change: decision %s is %s, only accepted decisions can be changed", old.ID, old.Lifecycle)}
	}
	if !propose && old.ChangeAuthority == store.AuthorityUser && !IsUserActor(in.Actor) {
		return DecisionView{}, &ErrAuthority{DecisionID: old.ID, Authority: old.ChangeAuthority, Actor: in.Actor}
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = old.Title
	}
	rule := strings.TrimSpace(in.Rule)
	if rule == "" {
		rule = old.Rule
	}
	authority := old.ChangeAuthority
	if in.Authority != "" {
		authority, err = normalizeAuthority(in.Authority, old.Layer)
		if err != nil {
			return DecisionView{}, err
		}
	}
	scopes := in.AppliesTo
	if scopes == nil {
		scopes, err = s.store.DecisionScopesFor(old.ID)
		if err != nil {
			return DecisionView{}, err
		}
	}
	lifecycle := store.LifecycleAccepted
	if propose {
		lifecycle = store.LifecycleProposed
	}
	var succ store.Decision
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		var err error
		succ, err = stx.UpsertDecision(store.Decision{
			ID: uuid.NewString(), Title: title, Body: in.Why,
			SourceType: DefaultSourceType, Status: store.StatusActive,
			ParentID: old.ParentID, Layer: old.Layer, Rule: rule,
			DecidedBy: strings.TrimSpace(in.Actor), ChangeAuthority: authority,
			Lifecycle: lifecycle,
		})
		if err != nil {
			return err
		}
		if err := stx.SetDecisionScopes(succ.ID, scopes); err != nil {
			return err
		}
		if err := stx.InsertDecisionRelation(store.DecisionRelation{
			FromID: succ.ID, ToID: old.ID, Kind: store.RelKindSupersedes,
		}); err != nil {
			return err
		}
		if propose {
			return tx.appendDecisionEvent(EventDecisionProposed, succ, in.Actor, map[string]any{
				"supersedes": old.ID, "why": in.Why, "trigger": in.Trigger,
			})
		}
		return tx.applySupersession(old, succ, in)
	})
	if err != nil {
		return DecisionView{}, err
	}
	return s.viewOf(succ)
}

// applySupersession marks old superseded by succ and flags descendants.
// Runs inside the caller's transaction (s.store is tx-scoped).
func (s *Service) applySupersession(old, succ store.Decision, in ChangeInput) error {
	old.Lifecycle = store.LifecycleSuperseded
	old.SupersededByID = succ.ID
	if _, err := s.store.UpsertDecision(old); err != nil {
		return err
	}
	// Children of the old decision now refine a superseded parent:
	// re-parent them to the successor and flag needs_review so the
	// change propagates honestly instead of leaving stale rules binding.
	descendants, err := s.store.DecisionDescendants(old.ID)
	if err != nil {
		return err
	}
	flagged := []string{}
	for _, d := range descendants {
		if d.Lifecycle != store.LifecycleAccepted {
			continue
		}
		if d.ParentID == old.ID {
			d.ParentID = succ.ID
		}
		d.NeedsReview = true
		if _, err := s.store.UpsertDecision(d); err != nil {
			return err
		}
		flagged = append(flagged, d.ID)
	}
	if err := s.appendDecisionEvent(EventDecisionAccepted, succ, in.Actor, map[string]any{
		"supersedes": old.ID, "why": in.Why, "trigger": in.Trigger,
	}); err != nil {
		return err
	}
	return s.appendDecisionEvent(EventDecisionSuperseded, old, in.Actor, map[string]any{
		"superseded_by": succ.ID, "why": in.Why, "trigger": in.Trigger,
		"needs_review": flagged,
	})
}

// predecessorOf returns the decision a proposal would supersede, if any.
func (s *Service) predecessorOf(proposalID string) (store.Decision, bool, error) {
	rels, err := s.store.ListDecisionRelations()
	if err != nil {
		return store.Decision{}, false, err
	}
	for _, r := range rels {
		if r.FromID == proposalID && r.Kind == store.RelKindSupersedes {
			old, err := s.store.GetDecision(r.ToID)
			return old, err == nil, err
		}
	}
	return store.Decision{}, false, nil
}

// AcceptProposal accepts a proposed decision. If it supersedes a
// user-authority decision, only a user actor may accept.
func (s *Service) AcceptProposal(ctx context.Context, proposalID, actor, why string) (DecisionView, error) {
	_ = ctx
	prop, err := s.store.GetDecision(proposalID)
	if err != nil {
		return DecisionView{}, err
	}
	if prop.Lifecycle != store.LifecycleProposed {
		return DecisionView{}, &ErrValidation{Msg: fmt.Sprintf("accept: decision %s is %s, not proposed", prop.ID, prop.Lifecycle)}
	}
	old, hasOld, err := s.predecessorOf(proposalID)
	if err != nil {
		return DecisionView{}, err
	}
	needsUser := prop.ChangeAuthority == store.AuthorityUser ||
		(hasOld && old.ChangeAuthority == store.AuthorityUser)
	if needsUser && !IsUserActor(actor) {
		return DecisionView{}, &ErrAuthority{
			DecisionID: prop.ID, Authority: store.AuthorityUser, Actor: actor,
			Msg: fmt.Sprintf("accept: proposal %s touches a user-authority decision; only the user may accept it (actor %q is not the user)", prop.ID, actor),
		}
	}
	if why == "" {
		why = prop.Body
	}
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		prop.Lifecycle = store.LifecycleAccepted
		prop.DecidedBy = strings.TrimSpace(actor)
		if _, err := stx.UpsertDecision(prop); err != nil {
			return err
		}
		if hasOld && old.Lifecycle == store.LifecycleAccepted {
			return tx.applySupersession(old, prop, ChangeInput{Actor: actor, Why: why})
		}
		return tx.appendDecisionEvent(EventDecisionAccepted, prop, actor, map[string]any{"why": why})
	})
	if err != nil {
		return DecisionView{}, err
	}
	prop.Lifecycle = store.LifecycleAccepted
	return s.viewOf(prop)
}

// RejectProposal rejects a proposal; the current rule stands and the
// rejection (with reason) is recorded.
func (s *Service) RejectProposal(ctx context.Context, proposalID, actor, why string) (DecisionView, error) {
	_ = ctx
	prop, err := s.store.GetDecision(proposalID)
	if err != nil {
		return DecisionView{}, err
	}
	if prop.Lifecycle != store.LifecycleProposed {
		return DecisionView{}, &ErrValidation{Msg: fmt.Sprintf("reject: decision %s is %s, not proposed", prop.ID, prop.Lifecycle)}
	}
	old, hasOld, err := s.predecessorOf(proposalID)
	if err != nil {
		return DecisionView{}, err
	}
	needsUser := prop.ChangeAuthority == store.AuthorityUser ||
		(hasOld && old.ChangeAuthority == store.AuthorityUser)
	if needsUser && !IsUserActor(actor) {
		return DecisionView{}, &ErrAuthority{
			DecisionID: prop.ID, Authority: store.AuthorityUser, Actor: actor,
			Msg: fmt.Sprintf("reject: proposal %s touches a user-authority decision; only the user may reject it", prop.ID),
		}
	}
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		prop.Lifecycle = store.LifecycleRejected
		if _, err := stx.UpsertDecision(prop); err != nil {
			return err
		}
		extra := map[string]any{"why": why}
		if hasOld {
			extra["supersedes"] = old.ID
		}
		return tx.appendDecisionEvent(EventDecisionRejected, prop, actor, extra)
	})
	if err != nil {
		return DecisionView{}, err
	}
	prop.Lifecycle = store.LifecycleRejected
	return s.viewOf(prop)
}

// ReconfirmDecision clears needs_review after re-checking a decision
// against its (new) ancestors.
func (s *Service) ReconfirmDecision(ctx context.Context, id, actor string) (DecisionView, error) {
	_ = ctx
	d, err := s.store.GetDecision(id)
	if err != nil {
		return DecisionView{}, err
	}
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		d.NeedsReview = false
		if _, err := stx.UpsertDecision(d); err != nil {
			return err
		}
		return tx.appendDecisionEvent(EventDecisionReconfirm, d, actor, nil)
	})
	if err != nil {
		return DecisionView{}, err
	}
	d.NeedsReview = false
	return s.viewOf(d)
}

// RulesResult is the compiled governing-rules packet for a path/task.
type RulesResult struct {
	Path     string         `json:"path,omitempty"`
	TaskID   string         `json:"task_id,omitempty"`
	Rules    []DecisionView `json:"rules"`
	Pending  []DecisionView `json:"pending_proposals,omitempty"`
	Warnings []string       `json:"warnings,omitempty"`
}

// RulesFor compiles the accepted decisions governing a path and/or task:
// direct scope matches / task-linked decisions, their ancestors
// (inheritance down the tree), and accepted decisions constraining any
// of those. Ancestors first (layer, then creation). Pending proposals
// touching governing decisions are reported, never silently applied.
func (s *Service) RulesFor(ctx context.Context, path, taskID string) (RulesResult, error) {
	_ = ctx
	if strings.TrimSpace(path) == "" && strings.TrimSpace(taskID) == "" {
		return RulesResult{}, &ErrValidation{Msg: "rules: --for <path> or --task <id> is required"}
	}
	all, err := s.store.ListDecisions()
	if err != nil {
		return RulesResult{}, err
	}
	byID := map[string]store.Decision{}
	for _, d := range all {
		byID[d.ID] = d
	}
	governing := map[string]bool{}
	if path != "" {
		direct, err := s.store.GoverningDecisions(path)
		if err != nil {
			return RulesResult{}, err
		}
		for _, d := range direct {
			governing[d.ID] = true
		}
	}
	if taskID != "" {
		if _, err := s.store.GetTask(taskID); err != nil {
			return RulesResult{}, err
		}
		links, err := s.store.ListLinksTo(EntityTask, taskID)
		if err != nil {
			return RulesResult{}, err
		}
		for _, l := range links {
			if l.Rel == RelDecisionAffectsTask && l.FromType == EntityDecision {
				if d, ok := byID[l.FromID]; ok && d.Lifecycle == store.LifecycleAccepted {
					governing[d.ID] = true
				}
			}
		}
	}
	rels, err := s.store.ListDecisionRelations()
	if err != nil {
		return RulesResult{}, err
	}
	// Inheritance + constraining decisions, to a fixed point.
	for changed := true; changed; {
		changed = false
		for id := range governing {
			d := byID[id]
			if d.ParentID != "" && !governing[d.ParentID] {
				if p, ok := byID[d.ParentID]; ok && p.Lifecycle == store.LifecycleAccepted {
					governing[p.ID] = true
					changed = true
				}
			}
		}
		for _, r := range rels {
			if r.Kind == store.RelKindConstrains && governing[r.ToID] && !governing[r.FromID] {
				if d, ok := byID[r.FromID]; ok && d.Lifecycle == store.LifecycleAccepted {
					governing[d.ID] = true
					changed = true
				}
			}
		}
	}
	rules := []store.Decision{}
	for id := range governing {
		rules = append(rules, byID[id])
	}
	sort.Slice(rules, func(i, j int) bool {
		if rules[i].Layer != rules[j].Layer {
			return rules[i].Layer < rules[j].Layer
		}
		if rules[i].CreatedAt != rules[j].CreatedAt {
			return rules[i].CreatedAt < rules[j].CreatedAt
		}
		return rules[i].ID < rules[j].ID
	})
	res := RulesResult{Path: path, TaskID: taskID, Rules: []DecisionView{}}
	for _, d := range rules {
		v, err := s.viewOf(d)
		if err != nil {
			return RulesResult{}, err
		}
		res.Rules = append(res.Rules, v)
		if d.NeedsReview {
			res.Warnings = append(res.Warnings, fmt.Sprintf(
				"decision %s (%s) is flagged needs_review: an ancestor changed; re-confirm it before relying on it", d.ID, d.Title))
		}
		if d.ChangeAuthority == store.AuthorityProvisional {
			res.Warnings = append(res.Warnings, fmt.Sprintf(
				"decision %s (%s) is provisional: placeholder until its layer is decided properly", d.ID, d.Title))
		}
	}
	// Pending proposals that would supersede a governing decision.
	for _, r := range rels {
		if r.Kind != store.RelKindSupersedes || !governing[r.ToID] {
			continue
		}
		if p, ok := byID[r.FromID]; ok && p.Lifecycle == store.LifecycleProposed {
			v, err := s.viewOf(p)
			if err != nil {
				return RulesResult{}, err
			}
			res.Pending = append(res.Pending, v)
		}
	}
	return res, nil
}

// DecisionTreeNode is one node of the skeleton tree view.
type DecisionTreeNode struct {
	Decision DecisionView       `json:"decision"`
	Children []DecisionTreeNode `json:"children,omitempty"`
}

// DecisionTree returns the layered decision skeleton, roots first.
// Provisional and needs_review nodes carry their flags in Decision.
func (s *Service) DecisionTree(ctx context.Context) ([]DecisionTreeNode, error) {
	_ = ctx
	all, err := s.store.ListDecisions()
	if err != nil {
		return nil, err
	}
	scopes, err := s.store.ListDecisionScopes()
	if err != nil {
		return nil, err
	}
	scopesBy := map[string][]string{}
	for _, sc := range scopes {
		scopesBy[sc.DecisionID] = append(scopesBy[sc.DecisionID], sc.Pattern)
	}
	ids := map[string]bool{}
	for _, d := range all {
		ids[d.ID] = true
	}
	children := map[string][]store.Decision{}
	var roots []store.Decision
	for _, d := range all {
		if d.ParentID != "" && ids[d.ParentID] && d.Lifecycle != store.LifecycleSuperseded {
			children[d.ParentID] = append(children[d.ParentID], d)
		} else if d.Lifecycle != store.LifecycleSuperseded && d.Lifecycle != store.LifecycleRejected {
			roots = append(roots, d)
		}
	}
	var build func(d store.Decision, depth int) DecisionTreeNode
	build = func(d store.Decision, depth int) DecisionTreeNode {
		node := DecisionTreeNode{Decision: decisionView(d, scopesBy[d.ID])}
		if depth > 64 {
			return node
		}
		for _, c := range children[d.ID] {
			node.Children = append(node.Children, build(c, depth+1))
		}
		return node
	}
	out := []DecisionTreeNode{}
	for _, r := range roots {
		out = append(out, build(r, 0))
	}
	return out, nil
}
