package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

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
	EventDecisionWithdrawn  = "decision.withdrawn"
	EventDecisionReconfirm  = "decision.reconfirmed"
	EventDecisionRetired    = "decision.retired"
	EventDecisionRelayered  = "decision.relayered"
	EventDecisionRescoped   = "decision.rescoped"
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

// normalizeAuthority resolves change authority. Explicit wins. Otherwise
// the decider decides: a user actor's decision is user-locked at any
// layer (the user choosing pages means pages are theirs to change).
// For agent actors, layer 0 defaults user (recorded as a proposal —
// agents cannot mint user-locked rules) and deeper layers agent.
func normalizeAuthority(a string, layer int, actor string) (string, error) {
	a = strings.TrimSpace(strings.ToLower(a))
	if a == "" {
		if IsUserActor(actor) || layer <= 0 {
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
	ID              string
	Title           string
	Rule            string // enforceable statement
	Why             string // rationale; stored in body
	ParentID        string
	Layer           *int // nil = parent layer+1; root: user actor 0, agent actor 2
	Authority       string
	AppliesTo       []string // path globs
	Relations       []DecisionRelationInput
	Actor           string // claimed actor; recorded as decided_by
	Model           string // model/agent provenance (#49), optional
	SessionID       string // session lineage (#137), optional
	ParentSessionID string
	SpawnedBy       string
	Confidence      *float64 // 0..1 provenance confidence, optional
	Proof           string   // base64 user signature when identity enforced
	Propose         bool     // record as proposal instead of accepted
}

// DecisionRelationInput is one typed edge from the new decision.
type DecisionRelationInput struct {
	Kind string // refines|constrains|depends_on|conflicts_with|supersedes
	ToID string
}

// DecisionView is the wire shape of a governed decision.
type DecisionView struct {
	ID              string   `json:"id"`
	ShortID         string   `json:"short_id,omitempty"`
	Title           string   `json:"title"`
	Rule            string   `json:"rule,omitempty"`
	Why             string   `json:"why,omitempty"`
	ParentID        string   `json:"parent_id,omitempty"`
	Layer           int      `json:"layer"`
	DecidedBy       string   `json:"decided_by,omitempty"`
	DecidedByModel  string   `json:"decided_by_model,omitempty"`
	SessionID       string   `json:"session_id,omitempty"`
	ParentSessionID string   `json:"parent_session_id,omitempty"`
	SpawnedBy       string   `json:"spawned_by,omitempty"`
	Confidence      float64  `json:"confidence,omitempty"`
	ChangeAuthority string   `json:"change_authority"`
	Lifecycle       string   `json:"lifecycle"`
	SupersededByID  string   `json:"superseded_by_id,omitempty"`
	SupersedesID    string   `json:"supersedes_id,omitempty"` // pending proposal: decision it would replace
	NeedsReview     bool     `json:"needs_review,omitempty"`
	AppliesTo       []string `json:"applies_to,omitempty"`
	Warnings        []string `json:"warnings,omitempty"` // possible-conflict notices (decide/accept/supersede)
	CreatedAt       string   `json:"created_at,omitempty"`
	// RelevanceScore/ScoreBreakdown are set only on budgeted rules
	// packets (#28-31), so unbudgeted packets stay byte-identical.
	RelevanceScore float64         `json:"relevance_score,omitempty"`
	ScoreBreakdown *ScoreBreakdown `json:"score_breakdown,omitempty"`
}

// shortLabel is the human handle for a decision: its short id when
// assigned, else the UUID.
// shortNum is the numeric part of a short id (0 when absent), for
// stable human ordering (D2 before D10).
func shortNum(shortID string) int {
	if len(shortID) < 2 {
		return 0
	}
	n := 0
	for _, c := range shortID[1:] {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func shortLabel(d store.Decision) string {
	if d.ShortID != "" {
		return d.ShortID
	}
	return d.ID
}

func decisionView(d store.Decision, scopes []string) DecisionView {
	return DecisionView{
		ID: d.ID, ShortID: d.ShortID, Title: d.Title, Rule: d.Rule, Why: d.Body,
		ParentID: d.ParentID, Layer: d.Layer, DecidedBy: d.DecidedBy, DecidedByModel: d.DecidedByModel, Confidence: d.Confidence, SessionID: d.SessionID, ParentSessionID: d.ParentSessionID, SpawnedBy: d.SpawnedBy,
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

// viewWithWarnings is viewOf plus possible-conflict warnings for
// this decision (see conflict_warnings.go). Used on write surfaces;
// rules packets carry warnings once at packet level instead.
func (s *Service) viewWithWarnings(d store.Decision) (DecisionView, error) {
	v, err := s.viewOf(d)
	if err != nil {
		return v, err
	}
	warnings, err := s.conflictWarningsInvolving(d)
	if err != nil {
		return v, err
	}
	v.Warnings = warnings
	if w := injectionWarning(d.Title, d.Rule, d.Body); w != "" {
		v.Warnings = append(v.Warnings, w)
	}
	return v, nil
}

func (s *Service) appendDecisionEvent(typ string, d store.Decision, actor string, extra map[string]any) error {
	payload := map[string]any{
		"title": d.Title, "actor": actor, "authority": d.ChangeAuthority,
		"lifecycle": d.Lifecycle, "layer": d.Layer,
		"session_id": d.SessionID, "parent_session_id": d.ParentSessionID, "spawned_by": d.SpawnedBy,
		"decided_by_model": d.DecidedByModel,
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

// preparedDecision is a DecideInput with refs resolved and
// layer/authority/lifecycle computed — validation done, nothing
// written yet. Batch capture prepares every entry first, then
// inserts them all in one transaction.
type preparedDecision struct {
	in        DecideInput // ParentID/Relations resolved to UUIDs
	id        string
	layer     int
	authority string
	lifecycle string
}

// prepareDecision validates one decision and resolves its refs.
// earlier maps titles of already-prepared batch entries to them, so
// parent/rel may name an earlier heading in the same file by title;
// allTitles (batch only) turns a forward reference into a clear
// "move it earlier" error instead of a bare not-found.
func (s *Service) prepareDecision(in DecideInput, earlier map[string]*preparedDecision, allTitles map[string]bool) (*preparedDecision, error) {
	if strings.TrimSpace(in.Title) == "" {
		return nil, &ErrValidation{Msg: "decide: title is required"}
	}
	resolveRef := func(ref string) (string, *preparedDecision, error) {
		ref = strings.TrimSpace(ref)
		if prev, ok := earlier[ref]; ok {
			return prev.id, prev, nil
		}
		if ref == strings.TrimSpace(in.Title) && allTitles != nil {
			return "", nil, &ErrValidation{Msg: fmt.Sprintf("decide: %q references itself", ref)}
		}
		if allTitles[ref] {
			return "", nil, &ErrValidation{Msg: fmt.Sprintf("decide: reference %q is a later heading in the batch; move it earlier in the file", ref)}
		}
		id, err := s.resolve(EntityDecision, ref)
		if err != nil && allTitles != nil && store.ValidShortID(EntityDecision, ref) {
			return "", nil, fmt.Errorf("%w (short ids are assigned at creation; to reference an earlier heading in this file, use its exact title)", err)
		}
		return id, nil, err
	}
	// Layer default: parent+1 when parented. A root decision by the
	// user is the skeleton (layer 0); a root decision by an agent
	// defaults to layer 2 — feature/detail level — so agent capture
	// never pollutes the layer-0 core block by omission (benchmark
	// failure point 3: D15/D22 landed L0 because nobody relayered).
	// Explicit --layer is always honored, including agent layer 0
	// (which then defaults to user authority and records a proposal).
	layer := 0
	if in.ParentID == "" && in.Layer == nil && !IsUserActor(in.Actor) {
		layer = 2
	}
	if in.ParentID != "" {
		parentID, prev, err := resolveRef(in.ParentID)
		if err != nil {
			return nil, err
		}
		in.ParentID = parentID
		if prev != nil {
			layer = prev.layer + 1
		} else {
			parent, err := s.store.GetDecision(parentID)
			if err != nil {
				return nil, err
			}
			layer = parent.Layer + 1
		}
	}
	if in.Layer != nil {
		layer = *in.Layer
	}
	if layer < 0 {
		return nil, &ErrValidation{Msg: "decide: layer must be >= 0"}
	}
	if in.Confidence != nil && (*in.Confidence < 0 || *in.Confidence > 1) {
		return nil, &ErrValidation{Msg: "decide: confidence must be between 0 and 1"}
	}
	authority, err := normalizeAuthority(in.Authority, layer, in.Actor)
	if err != nil {
		return nil, err
	}
	for i, r := range in.Relations {
		if !validRelationKind(r.Kind) {
			return nil, &ErrValidation{Msg: fmt.Sprintf("decide: relation kind %q must be refines|constrains|depends_on|conflicts_with|supersedes", r.Kind)}
		}
		toID, _, err := resolveRef(r.ToID)
		if err != nil {
			return nil, err
		}
		in.Relations[i].ToID = toID
	}
	lifecycle := store.LifecycleAccepted
	if in.Propose || (authority == store.AuthorityUser && !IsUserActor(in.Actor)) {
		lifecycle = store.LifecycleProposed
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	} else {
		// Decisions are never overwritten in place: an explicit id
		// that already exists (in the store, or earlier in this
		// batch) fails closed instead of upserting over the row —
		// --replace/replace=true does not apply to decisions.
		for _, prev := range earlier {
			if prev.id == id {
				return nil, &ErrValidation{Msg: fmt.Sprintf("decide: decision id %q is used twice in this batch; decisions are never overwritten in place", id)}
			}
		}
		if existing, err := s.store.GetDecision(id); err == nil {
			return nil, &ErrValidation{Msg: fmt.Sprintf("decide: decision %s (%q) already exists; decisions are never overwritten in place — supersede it, propose a change, retire it, or relayer it instead", shortLabel(existing), id)}
		} else if !isNotFoundErr(err) {
			return nil, err
		}
	}
	return &preparedDecision{in: in, id: id, layer: layer, authority: authority, lifecycle: lifecycle}, nil
}

// insertPrepared writes one prepared decision inside the caller's
// transaction (s.store must be tx-scoped).
func (s *Service) insertPrepared(stx *store.Store, p *preparedDecision) (store.Decision, error) {
	in := p.in
	conf := 0.0
	if in.Confidence != nil {
		conf = *in.Confidence
	}
	out, err := stx.UpsertDecision(store.Decision{
		ID: p.id, Title: strings.TrimSpace(in.Title), Body: in.Why, Confidence: conf,
		SourceType: DefaultSourceType, Status: store.StatusActive,
		ParentID: in.ParentID, Layer: p.layer, Rule: strings.TrimSpace(in.Rule),
		DecidedBy: strings.TrimSpace(in.Actor), DecidedByModel: strings.TrimSpace(in.Model), ChangeAuthority: p.authority, SessionID: strings.TrimSpace(in.SessionID), ParentSessionID: strings.TrimSpace(in.ParentSessionID), SpawnedBy: strings.TrimSpace(in.SpawnedBy),
		Lifecycle: p.lifecycle,
	})
	if err != nil {
		return store.Decision{}, err
	}
	if err := stx.SetDecisionScopes(out.ID, in.AppliesTo); err != nil {
		return store.Decision{}, err
	}
	if err := s.withStore(stx).ensureSession(in.SessionID, in.ParentSessionID, in.SpawnedBy, in.Actor, in.Model); err != nil {
		return store.Decision{}, err
	}
	if in.ParentID != "" {
		if err := stx.InsertDecisionRelation(store.DecisionRelation{
			FromID: out.ID, ToID: in.ParentID, Kind: store.RelKindRefines,
		}); err != nil {
			return store.Decision{}, err
		}
	}
	for _, r := range in.Relations {
		if err := stx.InsertDecisionRelation(store.DecisionRelation{
			FromID: out.ID, ToID: r.ToID, Kind: r.Kind,
		}); err != nil {
			return store.Decision{}, err
		}
	}
	typ := EventDecisionAccepted
	if p.lifecycle == store.LifecycleProposed {
		typ = EventDecisionProposed
	}
	if err := s.withStore(stx).appendDecisionEvent(typ, out, in.Actor, map[string]any{"rule": out.Rule}); err != nil {
		return store.Decision{}, err
	}
	return out, nil
}

// userActionFor builds the canonical signed action for a stored
// decision (resolved UUID/authority/layer/parent/scopes).
func (s *Service) userActionFor(action, actor string, d store.Decision, why string) (UserAction, error) {
	scopes, err := s.store.DecisionScopesFor(d.ID)
	if err != nil {
		return UserAction{}, err
	}
	return UserAction{
		Action: action, Actor: actor, Target: d.ID,
		Title: d.Title, Rule: d.Rule, Why: why,
		Authority: d.ChangeAuthority, Layer: d.Layer, ParentID: d.ParentID,
		AppliesTo: scopes,
	}, nil
}

// Decide records a decision. An agent actor recording a user-authority
// decision gets a proposal, not a binding rule: agents cannot mint
// user-locked rules.
func (s *Service) Decide(ctx context.Context, in DecideInput) (DecisionView, error) {
	p, err := s.prepareDecision(in, nil, nil)
	if err != nil {
		return DecisionView{}, err
	}
	if p.lifecycle == store.LifecycleProposed {
		for _, r := range p.in.Relations {
			if r.Kind != store.RelKindSupersedes {
				continue
			}
			target, err := s.store.GetDecision(r.ToID)
			if err != nil {
				return DecisionView{}, err
			}
			if err := s.guardDuplicateProposal(target); err != nil {
				return DecisionView{}, err
			}
		}
	}
	if p.authority == store.AuthorityUser && p.lifecycle == store.LifecycleAccepted {
		if err := s.requireUserProof(ctx, UserAction{
			Action: "decide", Actor: in.Actor, Target: p.id,
			Title: in.Title, Rule: in.Rule, Why: in.Why,
			Authority: p.authority, Layer: p.layer, ParentID: p.in.ParentID,
			AppliesTo: p.in.AppliesTo,
		}, proofFrom(ctx, in.Proof)); err != nil {
			return DecisionView{}, err
		}
	}
	var out store.Decision
	err = s.store.WithTx(func(stx *store.Store) error {
		var err error
		out, err = s.insertPrepared(stx, p)
		return err
	})
	if err != nil {
		return DecisionView{}, err
	}
	return s.viewWithWarnings(out)
}

// DecideBatch records many decisions all-or-nothing: every entry is
// validated first (titles unique within the batch; parent/rel refs
// resolve to an existing decision or an earlier entry named by
// title), then all are inserted in one transaction — any error
// writes nothing. With dryRun, validation and the authority/
// lifecycle outcome are computed exactly as for a real run, but
// nothing is written and the returned views carry no short ids
// (ids are provisional).
func (s *Service) DecideBatch(ctx context.Context, inputs []DecideInput, dryRun bool) ([]DecisionView, error) {
	if len(inputs) == 0 {
		return nil, &ErrValidation{Msg: "decide batch: no decisions"}
	}
	allTitles := map[string]bool{}
	for _, in := range inputs {
		title := strings.TrimSpace(in.Title)
		if title != "" && allTitles[title] {
			return nil, &ErrValidation{Msg: fmt.Sprintf("decide batch: duplicate title %q (titles must be unique within a batch so parent/rel title refs are unambiguous)", title)}
		}
		allTitles[title] = true
	}
	earlier := map[string]*preparedDecision{}
	prepared := make([]*preparedDecision, 0, len(inputs))
	for i, in := range inputs {
		p, err := s.prepareDecision(in, earlier, allTitles)
		if err != nil {
			return nil, fmt.Errorf("decision %d %q: %w", i+1, strings.TrimSpace(in.Title), err)
		}
		prepared = append(prepared, p)
		earlier[strings.TrimSpace(in.Title)] = p
	}
	pendingTargets := map[string]string{}
	for _, p := range prepared {
		if p.lifecycle != store.LifecycleProposed {
			continue
		}
		for _, r := range p.in.Relations {
			if r.Kind != store.RelKindSupersedes {
				continue
			}
			if prev, dup := pendingTargets[r.ToID]; dup {
				return nil, &ErrValidation{Msg: fmt.Sprintf("decide batch: %q and %q both propose superseding the same decision; at most one pending proposal per target", prev, strings.TrimSpace(p.in.Title))}
			}
			pendingTargets[r.ToID] = strings.TrimSpace(p.in.Title)
			if target, err := s.store.GetDecision(r.ToID); err == nil {
				if err := s.guardDuplicateProposal(target); err != nil {
					return nil, err
				}
			}
		}
	}
	for _, p := range prepared {
		if p.authority == store.AuthorityUser && p.lifecycle == store.LifecycleAccepted {
			if err := s.requireUserProof(ctx, UserAction{
				Action: "decide", Actor: p.in.Actor, Target: p.id,
				Title: p.in.Title, Rule: p.in.Rule, Why: p.in.Why,
				Authority: p.authority, Layer: p.layer, ParentID: p.in.ParentID,
				AppliesTo: p.in.AppliesTo,
			}, proofFrom(ctx, p.in.Proof)); err != nil {
				return nil, err
			}
		}
	}
	if dryRun {
		predicted, err := s.store.PeekNextShortIDs(EntityDecision, len(prepared))
		if err != nil {
			return nil, err
		}
		views := make([]DecisionView, 0, len(prepared))
		for i, p := range prepared {
			views = append(views, DecisionView{
				ID: p.id, ShortID: predicted[i], Title: strings.TrimSpace(p.in.Title),
				Rule: strings.TrimSpace(p.in.Rule), Why: p.in.Why,
				ParentID: p.in.ParentID, Layer: p.layer,
				DecidedBy: strings.TrimSpace(p.in.Actor), DecidedByModel: strings.TrimSpace(p.in.Model), SessionID: strings.TrimSpace(p.in.SessionID), ParentSessionID: strings.TrimSpace(p.in.ParentSessionID), SpawnedBy: strings.TrimSpace(p.in.SpawnedBy),
				ChangeAuthority: p.authority, Lifecycle: p.lifecycle,
				AppliesTo: p.in.AppliesTo,
			})
		}
		return views, nil
	}
	created := make([]store.Decision, 0, len(prepared))
	err := s.store.WithTx(func(stx *store.Store) error {
		for _, p := range prepared {
			out, err := s.insertPrepared(stx, p)
			if err != nil {
				return fmt.Errorf("decision %q: %w", strings.TrimSpace(p.in.Title), err)
			}
			created = append(created, out)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	views := make([]DecisionView, 0, len(created))
	for _, d := range created {
		v, err := s.viewOf(d)
		if err != nil {
			return nil, err
		}
		views = append(views, v)
	}
	return views, nil
}

// ChangeInput proposes or directly supersedes an existing decision.
type ChangeInput struct {
	DecisionID      string // the decision being changed
	Title           string // successor title; defaults to predecessor title
	Rule            string // successor rule; defaults to predecessor rule
	Why             string // mandatory: why the change (trigger/rationale)
	Trigger         string // e.g. new_evidence|changed_requirement|better_judgement
	Actor           string
	Model           string // successor provenance (#49), optional
	SessionID       string
	ParentSessionID string
	SpawnedBy       string
	Confidence      *float64
	Authority       string   // successor authority; defaults to predecessor's
	AppliesTo       []string // successor scopes; nil = inherit predecessor's
	Proof           string   // base64 user signature when identity enforced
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
	if strings.TrimSpace(in.Why) == "" {
		return DecisionView{}, &ErrValidation{Msg: "change: --why is required (agents must know why a decision changed)"}
	}
	if in.Confidence != nil && (*in.Confidence < 0 || *in.Confidence > 1) {
		return DecisionView{}, &ErrValidation{Msg: "change: confidence must be between 0 and 1"}
	}
	decisionID, err := s.resolve(EntityDecision, in.DecisionID)
	if err != nil {
		return DecisionView{}, err
	}
	in.DecisionID = decisionID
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
	if propose {
		if err := s.guardDuplicateProposal(old); err != nil {
			return DecisionView{}, err
		}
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
		authority, err = normalizeAuthority(in.Authority, old.Layer, in.Actor)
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
	if !propose && authority == store.AuthorityUser && old.ChangeAuthority != store.AuthorityUser && !IsUserActor(in.Actor) {
		// Authority escalation: an agent may propose a user-locked
		// successor, never mint one directly — even in claim mode,
		// where no signature check would catch it.
		return DecisionView{}, &ErrAuthority{
			DecisionID: old.ID, Authority: store.AuthorityUser, Actor: in.Actor,
			Msg: fmt.Sprintf("supersede: actor %q may not escalate decision %s from authority=%s to authority=user; propose the change instead and let the user accept it", in.Actor, shortLabel(old), old.ChangeAuthority),
		}
	}
	if !propose && (old.ChangeAuthority == store.AuthorityUser || authority == store.AuthorityUser) {
		if err := s.requireUserProof(ctx, UserAction{
			Action: "supersede", Actor: in.Actor, Target: old.ID,
			Title: title, Rule: rule, Why: in.Why,
			Authority: authority, Layer: old.Layer, ParentID: old.ParentID,
			AppliesTo: scopes,
		}, proofFrom(ctx, in.Proof)); err != nil {
			return DecisionView{}, err
		}
	}
	var succ store.Decision
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		var err error
		conf := old.Confidence
		if in.Confidence != nil {
			conf = *in.Confidence
		}
		succ, err = stx.UpsertDecision(store.Decision{
			ID: uuid.NewString(), Title: title, Body: in.Why, Confidence: conf,
			SourceType: DefaultSourceType, Status: store.StatusActive,
			ParentID: old.ParentID, Layer: old.Layer, Rule: rule,
			DecidedBy: strings.TrimSpace(in.Actor), DecidedByModel: strings.TrimSpace(in.Model), ChangeAuthority: authority, SessionID: strings.TrimSpace(in.SessionID), ParentSessionID: strings.TrimSpace(in.ParentSessionID), SpawnedBy: strings.TrimSpace(in.SpawnedBy),
			Lifecycle: lifecycle,
		})
		if err != nil {
			return err
		}
		if err := tx.ensureSession(in.SessionID, in.ParentSessionID, in.SpawnedBy, in.Actor, in.Model); err != nil {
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
	view, err := s.viewWithWarnings(succ)
	if err != nil {
		return DecisionView{}, err
	}
	view.SupersedesID = old.ID
	if w := s.observedBlastWarning(old.ID); w != "" {
		view.Warnings = append(view.Warnings, w)
	}
	return view, nil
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

// pendingProposalFor returns the pending proposal that would supersede
// targetID, if one exists. At most one may exist: a second proposal
// for the same target is refused (benchmark S2 stranded a flawed
// duplicate D14 next to the correct D16, neither resolvable by the
// author). Resolve the existing proposal first — accept, reject, or
// author-withdraw — then propose again.
func (s *Service) pendingProposalFor(targetID string) (store.Decision, bool, error) {
	rels, err := s.store.ListDecisionRelations()
	if err != nil {
		return store.Decision{}, false, err
	}
	for _, r := range rels {
		if r.Kind != store.RelKindSupersedes || r.ToID != targetID {
			continue
		}
		if prop, err := s.store.GetDecision(r.FromID); err == nil && prop.Lifecycle == store.LifecycleProposed {
			return prop, true, nil
		}
	}
	return store.Decision{}, false, nil
}

func duplicateProposalError(target, existing store.Decision) error {
	return &ErrValidation{Msg: fmt.Sprintf("propose: %s (%s) already has pending proposal %s (%s); resolve it first — user accepts/rejects it, or its author withdraws it (`trace withdraw %s --by %s --why …`) — then propose again",
		shortLabel(target), target.Title, shortLabel(existing), existing.Title, shortLabel(existing), existing.DecidedBy)}
}

// guardDuplicateProposal refuses a new superseding proposal when one
// is already pending for the same target.
func (s *Service) guardDuplicateProposal(target store.Decision) error {
	existing, found, err := s.pendingProposalFor(target.ID)
	if err != nil {
		return err
	}
	if found {
		return duplicateProposalError(target, existing)
	}
	return nil
}

// AcceptProposal accepts a proposed decision. If it supersedes a
// user-authority decision, only a user actor may accept.
func (s *Service) AcceptProposal(ctx context.Context, proposalID, actor, why string) (DecisionView, error) {
	proposalID, err := s.resolve(EntityDecision, proposalID)
	if err != nil {
		return DecisionView{}, err
	}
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
	if needsUser {
		action, err := s.userActionFor("accept", actor, prop, why)
		if err != nil {
			return DecisionView{}, err
		}
		if err := s.requireUserProof(ctx, action, proofFrom(ctx, "")); err != nil {
			return DecisionView{}, err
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
	return s.viewWithWarnings(prop)
}

// isProposalAuthor reports whether actor authored the proposal.
// Actor identity is a claimed string (see package honesty model);
// withdrawing/rejecting one's own proposal never changes the
// accepted rule — it only removes a pending change — so it needs
// no user proof even when the proposal touches a user-authority
// decision. Benchmark S2: the author could not reject its own
// flawed duplicate proposal, stranding it pending forever.
func isProposalAuthor(prop store.Decision, actor string) bool {
	return strings.TrimSpace(actor) != "" && prop.DecidedBy == strings.TrimSpace(actor)
}

// RejectProposal rejects a proposal; the current rule stands and the
// rejection (with reason) is recorded. The proposal's author may
// always reject their own proposal; anyone else needs the authority
// the proposal touches (user-authority: user actor + proof).
func (s *Service) RejectProposal(ctx context.Context, proposalID, actor, why string) (DecisionView, error) {
	proposalID, err := s.resolve(EntityDecision, proposalID)
	if err != nil {
		return DecisionView{}, err
	}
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
	author := isProposalAuthor(prop, actor)
	needsUser := !author && (prop.ChangeAuthority == store.AuthorityUser ||
		(hasOld && old.ChangeAuthority == store.AuthorityUser))
	if needsUser && !IsUserActor(actor) {
		return DecisionView{}, &ErrAuthority{
			DecisionID: prop.ID, Authority: store.AuthorityUser, Actor: actor,
			Msg: fmt.Sprintf("reject: proposal %s touches a user-authority decision; only the user (or its author %q, withdrawing it) may reject it", shortLabel(prop), prop.DecidedBy),
		}
	}
	if needsUser {
		action, err := s.userActionFor("reject", actor, prop, why)
		if err != nil {
			return DecisionView{}, err
		}
		if err := s.requireUserProof(ctx, action, proofFrom(ctx, "")); err != nil {
			return DecisionView{}, err
		}
	}
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		prop.Lifecycle = store.LifecycleRejected
		if _, err := stx.UpsertDecision(prop); err != nil {
			return err
		}
		extra := map[string]any{"why": why, "by_author": author}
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

// WithdrawProposal is the author taking back their own pending
// proposal (a user actor may also withdraw any proposal). The
// proposal becomes rejected with a decision.withdrawn event carrying
// the why; it stops warning/blocking immediately. This is the exit
// from pending-proposal limbo for a flawed or superseded-by-events
// proposal: the accepted rule was never changed, so no user proof is
// required from the author. Non-authors who are not the user are
// refused — use reject at the required authority instead.
func (s *Service) WithdrawProposal(ctx context.Context, proposalID, actor, why string) (DecisionView, error) {
	if strings.TrimSpace(why) == "" {
		return DecisionView{}, &ErrValidation{Msg: "withdraw: --why is required (the withdrawal must be auditable)"}
	}
	proposalID, err := s.resolve(EntityDecision, proposalID)
	if err != nil {
		return DecisionView{}, err
	}
	prop, err := s.store.GetDecision(proposalID)
	if err != nil {
		return DecisionView{}, err
	}
	if prop.Lifecycle != store.LifecycleProposed {
		return DecisionView{}, &ErrValidation{Msg: fmt.Sprintf("withdraw: decision %s is %s, not proposed", shortLabel(prop), prop.Lifecycle)}
	}
	author := isProposalAuthor(prop, actor)
	if !author && !IsUserActor(actor) {
		return DecisionView{}, &ErrAuthority{
			DecisionID: prop.ID, Authority: prop.ChangeAuthority, Actor: actor,
			Msg: fmt.Sprintf("withdraw: proposal %s was authored by %q; only its author (or the user) may withdraw it — actor %q may not", shortLabel(prop), prop.DecidedBy, actor),
		}
	}
	old, hasOld, err := s.predecessorOf(proposalID)
	if err != nil {
		return DecisionView{}, err
	}
	if !author && (prop.ChangeAuthority == store.AuthorityUser ||
		(hasOld && old.ChangeAuthority == store.AuthorityUser)) {
		action, err := s.userActionFor("withdraw", actor, prop, why)
		if err != nil {
			return DecisionView{}, err
		}
		if err := s.requireUserProof(ctx, action, proofFrom(ctx, "")); err != nil {
			return DecisionView{}, err
		}
	}
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		prop.Lifecycle = store.LifecycleRejected
		if _, err := stx.UpsertDecision(prop); err != nil {
			return err
		}
		extra := map[string]any{"why": why, "by_author": author}
		if hasOld {
			extra["supersedes"] = old.ID
		}
		return tx.appendDecisionEvent(EventDecisionWithdrawn, prop, actor, extra)
	})
	if err != nil {
		return DecisionView{}, err
	}
	prop.Lifecycle = store.LifecycleRejected
	v, err := s.viewOf(prop)
	if err != nil {
		return DecisionView{}, err
	}
	if hasOld {
		v.SupersedesID = old.ID
	}
	return v, nil
}

// ReconfirmDecision clears needs_review after re-checking a decision
// against its (new) ancestors. Only an accepted, needs_review
// decision can be reconfirmed, and a user-authority one only by the
// user (signed when identity is enforced): an agent must never
// self-unblock a user-locked needs_review gate.
func (s *Service) ReconfirmDecision(ctx context.Context, id, actor string) (DecisionView, error) {
	id, err := s.resolve(EntityDecision, id)
	if err != nil {
		return DecisionView{}, err
	}
	d, err := s.store.GetDecision(id)
	if err != nil {
		return DecisionView{}, err
	}
	if d.Lifecycle != store.LifecycleAccepted || !d.NeedsReview {
		return DecisionView{}, &ErrValidation{Msg: fmt.Sprintf("reconfirm: decision %s is %s with needs_review=%v; only an accepted needs_review decision can be reconfirmed", shortLabel(d), d.Lifecycle, d.NeedsReview)}
	}
	if d.ChangeAuthority == store.AuthorityUser {
		if !IsUserActor(actor) {
			return DecisionView{}, &ErrAuthority{DecisionID: d.ID, Authority: d.ChangeAuthority, Actor: actor,
				Msg: fmt.Sprintf("reconfirm: decision %s has change_authority=user and needs_review; actor %q may not reconfirm it — the user must re-check it (or accept a proposal that supersedes it)", shortLabel(d), actor)}
		}
		action, err := s.userActionFor("reconfirm", actor, d, "")
		if err != nil {
			return DecisionView{}, err
		}
		if err := s.requireUserProof(ctx, action, proofFrom(ctx, "")); err != nil {
			return DecisionView{}, err
		}
	}
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		d.NeedsReview = false
		// Reconfirming is a re-verification: stamp it so staleness
		// (#130) measures drift from here, not from creation.
		now := time.Now().UTC().Format(time.RFC3339Nano)
		d.LastVerifiedAt = &now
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

// RetireDecision ends a decision's governance without a successor:
// lifecycle becomes retired, so it leaves rules/core/gate packets, but
// the row and its history stay (curation, not deletion). Accepted
// descendants are flagged needs_review — their ancestor stopped
// governing, so they must be re-checked, not silently kept. Authority
// rules match supersede: user-authority decisions retire only by the
// user; --why is mandatory.
func (s *Service) RetireDecision(ctx context.Context, id, actor, why string) (DecisionView, error) {
	if strings.TrimSpace(why) == "" {
		return DecisionView{}, &ErrValidation{Msg: "retire: --why is required (agents must know why a decision stopped governing)"}
	}
	id, err := s.resolve(EntityDecision, id)
	if err != nil {
		return DecisionView{}, err
	}
	d, err := s.store.GetDecision(id)
	if err != nil {
		return DecisionView{}, err
	}
	if d.Lifecycle != store.LifecycleAccepted && d.Lifecycle != store.LifecycleProposed {
		return DecisionView{}, &ErrValidation{Msg: fmt.Sprintf("retire: decision %s is %s, only accepted/proposed decisions can be retired", shortLabel(d), d.Lifecycle)}
	}
	if d.ChangeAuthority == store.AuthorityUser && !IsUserActor(actor) {
		return DecisionView{}, &ErrAuthority{DecisionID: d.ID, Authority: d.ChangeAuthority, Actor: actor,
			Msg: fmt.Sprintf("retire: decision %s has change_authority=user; actor %q may not retire it — propose a change instead and keep following the current rule until the user acts", shortLabel(d), actor)}
	}
	if d.ChangeAuthority == store.AuthorityUser {
		action, err := s.userActionFor("retire", actor, d, why)
		if err != nil {
			return DecisionView{}, err
		}
		if err := s.requireUserProof(ctx, action, proofFrom(ctx, "")); err != nil {
			return DecisionView{}, err
		}
	}
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		d.Lifecycle = store.LifecycleRetired
		d.NeedsReview = false
		if _, err := stx.UpsertDecision(d); err != nil {
			return err
		}
		descendants, err := stx.DecisionDescendants(d.ID)
		if err != nil {
			return err
		}
		flagged := []string{}
		for _, c := range descendants {
			if c.Lifecycle != store.LifecycleAccepted || c.NeedsReview {
				continue
			}
			c.NeedsReview = true
			if _, err := stx.UpsertDecision(c); err != nil {
				return err
			}
			flagged = append(flagged, c.ID)
		}
		return tx.appendDecisionEvent(EventDecisionRetired, d, actor, map[string]any{
			"why": why, "needs_review": flagged,
		})
	})
	if err != nil {
		return DecisionView{}, err
	}
	d.Lifecycle = store.LifecycleRetired
	d.NeedsReview = false
	return s.viewOf(d)
}

// RelayerDecision moves a decision to another layer (and optionally a
// new parent; empty parentRef keeps the current parent, "-" clears it).
// This is curation of a mis-filed decision, not a meaning change: rule,
// authority and lifecycle are untouched, but the move is audited
// (decision.relayered with from/to + why) and authority-checked like
// supersede. Descendants keep their own layers — re-layering a parent
// does not silently renumber the subtree.
func (s *Service) RelayerDecision(ctx context.Context, id string, layer int, parentRef, actor, why string) (DecisionView, error) {
	if strings.TrimSpace(why) == "" {
		return DecisionView{}, &ErrValidation{Msg: "relayer: --why is required (the move must be auditable)"}
	}
	if layer < 0 {
		return DecisionView{}, &ErrValidation{Msg: "relayer: layer must be >= 0"}
	}
	id, err := s.resolve(EntityDecision, id)
	if err != nil {
		return DecisionView{}, err
	}
	d, err := s.store.GetDecision(id)
	if err != nil {
		return DecisionView{}, err
	}
	if d.Lifecycle == store.LifecycleSuperseded || d.Lifecycle == store.LifecycleRejected || d.Lifecycle == store.LifecycleRetired {
		return DecisionView{}, &ErrValidation{Msg: fmt.Sprintf("relayer: decision %s is %s; only live decisions move", shortLabel(d), d.Lifecycle)}
	}
	if d.ChangeAuthority == store.AuthorityUser && !IsUserActor(actor) {
		return DecisionView{}, &ErrAuthority{DecisionID: d.ID, Authority: d.ChangeAuthority, Actor: actor,
			Msg: fmt.Sprintf("relayer: decision %s has change_authority=user; actor %q may not move it", shortLabel(d), actor)}
	}
	newParent := d.ParentID
	switch strings.TrimSpace(parentRef) {
	case "":
	case "-":
		newParent = ""
	default:
		pid, err := s.resolve(EntityDecision, parentRef)
		if err != nil {
			return DecisionView{}, err
		}
		if pid == d.ID {
			return DecisionView{}, &ErrValidation{Msg: "relayer: a decision cannot be its own parent"}
		}
		descendants, err := s.store.DecisionDescendants(d.ID)
		if err != nil {
			return DecisionView{}, err
		}
		for _, c := range descendants {
			if c.ID == pid {
				return DecisionView{}, &ErrValidation{Msg: fmt.Sprintf("relayer: parent %s is a descendant of %s (would cycle the tree)", parentRef, shortLabel(d))}
			}
		}
		newParent = pid
	}
	if d.ChangeAuthority == store.AuthorityUser {
		action, err := s.userActionFor("relayer", actor, d, why)
		if err != nil {
			return DecisionView{}, err
		}
		action.Layer = layer
		action.ParentID = newParent
		action.Extra = fmt.Sprintf("layer=%d parent=%s", layer, newParent)
		if err := s.requireUserProof(ctx, action, proofFrom(ctx, "")); err != nil {
			return DecisionView{}, err
		}
	}
	fromLayer, fromParent := d.Layer, d.ParentID
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		d.Layer = layer
		d.ParentID = newParent
		if _, err := stx.UpsertDecision(d); err != nil {
			return err
		}
		return tx.appendDecisionEvent(EventDecisionRelayered, d, actor, map[string]any{
			"why": why, "from_layer": fromLayer, "to_layer": layer,
			"from_parent": fromParent, "to_parent": newParent,
		})
	})
	if err != nil {
		return DecisionView{}, err
	}
	d.Layer = layer
	d.ParentID = newParent
	return s.viewOf(d)
}

// RulesResult is the compiled governing-rules packet for a path/task.
type RulesResult struct {
	Path     string         `json:"path,omitempty"`
	TaskID   string         `json:"task_id,omitempty"`
	Rules    []DecisionView `json:"rules"`
	Pending  []DecisionView `json:"pending_proposals,omitempty"`
	Warnings []string       `json:"warnings,omitempty"`
	// Budget fields (#28-31), set only when a budget was requested:
	// dropped[] explains every trimmed rule with its score, and
	// sufficiency says whether the trimmed packet is safe to rely on
	// (full|sufficient|partial|over_budget_core).
	BudgetChars         int           `json:"budget_chars,omitempty"`
	TotalRules          int           `json:"total_rules,omitempty"`
	EstimatedChars      int           `json:"estimated_chars,omitempty"`
	EstimatedTokens     int           `json:"estimated_tokens_approx,omitempty"`
	TotalEstimatedChars int           `json:"total_estimated_chars,omitempty"`
	Dropped             []DroppedRule `json:"dropped,omitempty"`
	Sufficiency         string        `json:"sufficiency,omitempty"`
	SufficiencyDetail   string        `json:"sufficiency_detail,omitempty"`
}

// RulesFor compiles the accepted decisions governing a path and/or task:
// direct scope matches / task-linked decisions, their ancestors
// (inheritance down the tree), and accepted decisions constraining any
// of those. Ancestors first (layer, then creation). Pending proposals
// touching governing decisions are reported, never silently applied.
func (s *Service) RulesFor(ctx context.Context, path, taskID string) (RulesResult, error) {
	return s.RulesForBudget(ctx, path, taskID, 0)
}

// RulesForBudget is RulesFor with an optional relevance budget in
// estimated chars (0 = full packet; ~4 chars per token). Budgeted
// packets always keep layer-0 / user-authority / needs_review rules
// and explain trimmed rules in dropped[] (see rules_budget.go).
func (s *Service) RulesForBudget(ctx context.Context, path, taskID string, budgetChars int) (RulesResult, error) {
	_ = ctx
	if budgetChars < 0 {
		return RulesResult{}, &ErrValidation{Msg: "rules: --budget must be a positive number of chars (or tokens with a t suffix)"}
	}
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
		resolved, err := s.resolve(EntityTask, taskID)
		if err != nil {
			return RulesResult{}, err
		}
		taskID = resolved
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
		if shortNum(rules[i].ShortID) != shortNum(rules[j].ShortID) {
			return shortNum(rules[i].ShortID) < shortNum(rules[j].ShortID)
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
				"decision %s (%s) is flagged needs_review: an ancestor changed; re-confirm it before relying on it", shortLabel(d), d.Title))
		}
		if d.ChangeAuthority == store.AuthorityProvisional {
			res.Warnings = append(res.Warnings, fmt.Sprintf(
				"decision %s (%s) is provisional: placeholder until its layer is decided properly", shortLabel(d), d.Title))
		}
	}
	conflicts, err := s.conflictWarningsFor(rules)
	if err != nil {
		return RulesResult{}, err
	}
	// Scoped to this path's governing set, capped (benchmark point
	// 5): one pair in full as the example, the rest as a count.
	if len(conflicts) == 1 {
		res.Warnings = append(res.Warnings, conflicts...)
	} else if len(conflicts) > 1 {
		res.Warnings = append(res.Warnings, conflicts[0], fmt.Sprintf(
			"%d possible-conflict pairs among governing decisions (same layer, overlapping scopes, no relation); list them with `trace decisions conflicts`, record refines/depends_on relations for pairs that compose", len(conflicts)))
	}
	if budgetChars > 0 {
		if err := s.applyRulesBudget(&res, budgetChars); err != nil {
			return RulesResult{}, err
		}
	}
	// Pending proposals that would supersede a governing decision.
	// Proposals are never budget-trimmed: a pending change to a
	// governing rule is exactly what the reader must not miss.
	for _, r := range rels {
		if r.Kind != store.RelKindSupersedes || !governing[r.ToID] {
			continue
		}
		if p, ok := byID[r.FromID]; ok && p.Lifecycle == store.LifecycleProposed {
			v, err := s.viewOf(p)
			if err != nil {
				return RulesResult{}, err
			}
			v.SupersedesID = r.ToID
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
		if d.ParentID != "" && ids[d.ParentID] && d.Lifecycle != store.LifecycleSuperseded && d.Lifecycle != store.LifecycleRetired {
			children[d.ParentID] = append(children[d.ParentID], d)
		} else if d.Lifecycle != store.LifecycleSuperseded && d.Lifecycle != store.LifecycleRejected && d.Lifecycle != store.LifecycleRetired {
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

// CoreRules returns the always-on rule set: accepted decisions that are
// layer 0 or user-authority. These are the rules an agent should carry in
// every context window (AGENTS.md core block); path-scoped detail stays
// in RulesFor. Sorted ancestors-first (layer, creation, id).
func (s *Service) CoreRules(ctx context.Context) ([]DecisionView, error) {
	_ = ctx
	all, err := s.store.ListDecisions()
	if err != nil {
		return nil, err
	}
	out := []DecisionView{}
	for _, d := range all {
		if d.Lifecycle != store.LifecycleAccepted {
			continue
		}
		if d.Layer != 0 && d.ChangeAuthority != store.AuthorityUser {
			continue
		}
		v, err := s.viewOf(d)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Layer != out[j].Layer {
			return out[i].Layer < out[j].Layer
		}
		if shortNum(out[i].ShortID) != shortNum(out[j].ShortID) {
			return shortNum(out[i].ShortID) < shortNum(out[j].ShortID)
		}
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// CoreRulesMarkers delimit the generated block in AGENTS.md.
const (
	CoreRulesStart = "<!-- trace:core-rules:start -->"
	CoreRulesEnd   = "<!-- trace:core-rules:end -->"
)

// RenderCoreRules renders the deterministic markdown core block (no
// timestamps, so --check is stable). Includes the markers.
func RenderCoreRules(rules []DecisionView) string {
	var b strings.Builder
	b.WriteString(CoreRulesStart + "\n")
	b.WriteString("## Governing decisions (Trace core rules)\n\n")
	b.WriteString("Generated by `trace rules --core --write`. Do not edit between the markers;\n")
	b.WriteString("change decisions via `trace decide`/`trace propose` and regenerate.\n")
	b.WriteString("Accepted decisions bind like rules. Never silently drift from one:\n")
	b.WriteString("propose a change with why instead. Full packet: `trace rules --for <path>`.\n")
	if len(rules) == 0 {
		b.WriteString("\nNo core decisions recorded yet.\n")
	}
	for _, r := range rules {
		label := r.Title
		if r.ShortID != "" {
			label = r.ShortID + " " + r.Title
		}
		fmt.Fprintf(&b, "\n- **%s** (layer %d, authority=%s)", label, r.Layer, r.ChangeAuthority)
		if r.NeedsReview {
			b.WriteString(" [needs_review]")
		}
		b.WriteString("\n")
		if r.Rule != "" {
			fmt.Fprintf(&b, "  Rule: %s\n", r.Rule)
		}
		if r.Why != "" {
			fmt.Fprintf(&b, "  Why: %s\n", r.Why)
		}
		if len(r.AppliesTo) > 0 {
			fmt.Fprintf(&b, "  Applies to: %s\n", strings.Join(r.AppliesTo, ", "))
		}
	}
	b.WriteString("\n" + CoreRulesEnd + "\n")
	return b.String()
}

// SpliceCoreRules returns content with the core block inserted or replaced
// between markers. Idempotent: splicing the same block twice is a no-op.
func SpliceCoreRules(content, block string) string {
	start := strings.Index(content, CoreRulesStart)
	end := strings.Index(content, CoreRulesEnd)
	if start >= 0 && end > start {
		end += len(CoreRulesEnd)
		if end < len(content) && content[end] == '\n' {
			end++
		}
		return content[:start] + block + content[end:]
	}
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if content != "" {
		content += "\n"
	}
	return content + block
}
