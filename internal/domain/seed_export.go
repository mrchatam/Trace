package domain

import (
	"context"
	"encoding/json"

	"github.com/mrchatam/Trace/internal/gitcli"
	"github.com/mrchatam/Trace/internal/store"
)

// SeedDocument is seed JSON v1 for export/import round-trip.
type SeedDocument struct {
	Version                  int                           `json:"version"`
	Goals                    []SeedEntity                  `json:"goals"`
	Tasks                    []SeedTask                    `json:"tasks"`
	Decisions                []SeedEntity                  `json:"decisions"`
	Assumptions              []SeedEntity                  `json:"assumptions"`
	Discoveries              []SeedEntity                  `json:"discoveries"`
	PlanChanges              []SeedEntity                  `json:"plan_changes"`
	Claims                   []SeedEntity                  `json:"claims"`
	Evidence                 []SeedEntity                  `json:"evidence"`
	Links                    []SeedLink                    `json:"links"`
	Findings                 []SeedFinding                 `json:"findings"`
	Alternatives             []SeedAlternative             `json:"alternatives"`
	Scopes                   []SeedScope                   `json:"scopes,omitempty"`
	DecisionReconsiderations []SeedDecisionReconsideration `json:"decision_reconsiderations,omitempty"`
	DecisionRelations        []SeedDecisionRelation        `json:"decision_relations,omitempty"`
	DecisionObservedFiles    []SeedDecisionObservedFile    `json:"decision_observed_files,omitempty"`
	Sessions                 []SeedSession                 `json:"sessions,omitempty"`
	ActorClaims              []SeedActorClaim              `json:"actor_claims,omitempty"`
	ExportedAtCommit         string                        `json:"exported_at_commit,omitempty"`
	Transitions              []SeedTransition              `json:"transitions,omitempty"`
	// Events is the flight-recorder history. Opt-in only
	// (ExportOpts.IncludeEvents / `seed export --include-events`): payloads
	// can carry tool detail an operator may not want in a committed
	// graph.json, so the default export stays graph-only.
	Events []SeedEvent `json:"events,omitempty"`
}

// SeedEvent is one append-only recorder entry, preserved verbatim
// (id + timestamp) so a clone replays the same history.
type SeedEvent struct {
	ID         string          `json:"id"`
	TS         string          `json:"ts"`
	Type       string          `json:"type"`
	EntityType string          `json:"entity_type"`
	EntityID   string          `json:"entity_id"`
	Payload    json.RawMessage `json:"payload"`
}

type SeedEntity struct {
	ID string `json:"id"`
	// ShortID is the human short id (D<n> decisions, G<n> goals; absent
	// for other kinds and in old seeds). Import preserves it when free,
	// allocates fresh + reports a remap on collision with another UUID.
	ShortID string `json:"short_id,omitempty"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	// Decision governance (decisions only; absent in old seeds, which
	// import with lifecycle=accepted, authority=agent defaults).
	ParentID        string   `json:"parent_id,omitempty"`
	Layer           int      `json:"layer,omitempty"`
	Rule            string   `json:"rule,omitempty"`
	DecidedBy       string   `json:"decided_by,omitempty"`
	DecidedByModel  string   `json:"decided_by_model,omitempty"`
	SessionID       string   `json:"session_id,omitempty"`
	ParentSessionID string   `json:"parent_session_id,omitempty"`
	SpawnedBy       string   `json:"spawned_by,omitempty"`
	Confidence      float64  `json:"confidence,omitempty"`
	ChangeAuthority string   `json:"change_authority,omitempty"`
	Lifecycle       string   `json:"lifecycle,omitempty"`
	SupersededByID  string   `json:"superseded_by_id,omitempty"`
	NeedsReview     bool     `json:"needs_review,omitempty"`
	AppliesTo       []string `json:"applies_to,omitempty"`
	CreatedAt       string   `json:"created_at,omitempty"`
	UpdatedAt       string   `json:"updated_at,omitempty"`
}

// SeedSession is one actor session with spawn lineage (#137).
type SeedSession struct {
	ID              string `json:"id"`
	Actor           string `json:"actor,omitempty"`
	Model           string `json:"model,omitempty"`
	ParentSessionID string `json:"parent_session_id,omitempty"`
	SpawnedBy       string `json:"spawned_by,omitempty"`
	StartedAt       string `json:"started_at,omitempty"`
	EndedAt         string `json:"ended_at,omitempty"`
	Summary         string `json:"summary,omitempty"`
}

// SeedActorClaim is one active advisory presence claim (#139/#140).
// Export carries only unexpired, unreleased claims so git sync of
// trace/graph.json propagates who is working where; import drops
// claims that expired in transit.
type SeedActorClaim struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id,omitempty"`
	Actor     string `json:"actor,omitempty"`
	TaskID    string `json:"task_id,omitempty"`
	Path      string `json:"path,omitempty"`
	Note      string `json:"note,omitempty"`
	ClaimedAt string `json:"claimed_at,omitempty"`
	ExpiresAt string `json:"expires_at,omitempty"`
}

// SeedDecisionRelation is one typed decision->decision edge.
type SeedDecisionRelation struct {
	FromID    string `json:"from_id"`
	ToID      string `json:"to_id"`
	Kind      string `json:"kind"`
	CreatedAt string `json:"created_at,omitempty"`
}

// SeedDecisionObservedFile is one observed-affects row (file actually
// touched under a governing decision), preserved verbatim.
type SeedDecisionObservedFile struct {
	DecisionID  string `json:"decision_id"`
	Path        string `json:"path"`
	FirstSeenAt string `json:"first_seen_at"`
	LastSeenAt  string `json:"last_seen_at"`
	TouchCount  int    `json:"touch_count"`
	LastCommit  string `json:"last_commit,omitempty"`
	LastSource  string `json:"last_source,omitempty"`
}

// SeedTask is portable identity (id, title, body, goal_id). Default export
// omits work_state so clone import lands PENDING (DF-88; keep TestSeedExportOmitsDeniedSurfaces).
type SeedTask struct {
	ID string `json:"id"`
	// ShortID is the human short id T<n>; see SeedEntity.ShortID.
	ShortID   string `json:"short_id,omitempty"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	GoalID    string `json:"goal_id"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type SeedLink struct {
	Rel        string  `json:"rel"`
	From       string  `json:"from"`
	To         string  `json:"to"`
	FromID     string  `json:"from_id,omitempty"`
	ToID       string  `json:"to_id,omitempty"`
	SourceType string  `json:"source_type,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
	CreatedAt  string  `json:"created_at,omitempty"`
}

type SeedFinding struct {
	ID          string `json:"id"`
	DecisionID  string `json:"decision_id"`
	ImpactClass string `json:"impact_class"`
	Kind        string `json:"kind"`
	Uncertainty string `json:"uncertainty,omitempty"`
	Body        string `json:"body"`
	RelatedType string `json:"related_type,omitempty"`
	RelatedID   string `json:"related_id,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

type SeedAlternative struct {
	ID          string `json:"id"`
	DecisionID  string `json:"decision_id"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	Recommended bool   `json:"recommended"`
	CreatedAt   string `json:"created_at,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

// SeedScope is a thin graph cartography scope (Phase 44; ≠ plan_scopes).
type SeedScope struct {
	ID        string `json:"id"`
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	Kind      string `json:"kind"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type SeedTransition struct {
	TaskID     string `json:"task_id"`
	To         string `json:"to"`
	Actor      string `json:"actor"`
	Reason     string `json:"reason"`
	AllowDone  bool   `json:"allow_done"`
	AsOperator bool   `json:"as_operator"`
}

type SeedDecisionReconsideration struct {
	ID           string `json:"id"`
	DecisionID   string `json:"decision_id"`
	Trigger      string `json:"trigger"`
	Status       string `json:"status"`
	Reason       string `json:"reason"`
	RelatedType  string `json:"related_type"`
	RelatedID    string `json:"related_id"`
	ReconsiderAt string `json:"reconsider_at"`
	CreatedAt    string `json:"created_at"`
}

// ExportOpts controls seed export behavior.
type ExportOpts struct {
	ProjectRoot string
	// IncludeEvents exports the flight-recorder history (events table).
	// Default false: graph-only export, as before.
	IncludeEvents bool
}

var seedExportLinkRels = []string{
	RelDecisionAffectsTask,
	RelDiscoveryCausesPlanChange,
	RelClaimHasEvidence,
	RelDiscoveryMentionsTask,
	RelScopeMember,
	RelAPIContract,
	RelImplements,
	RelBlocks,
}

// BuildSeedDocument assembles seed JSON v1 from the store (causal entities, links, plan tree, impact).
// Default export omits reviews, transitions, and task work_state (DF-88). Clone PENDING is expected.
func BuildSeedDocument(ctx context.Context, st *store.Store, opts ExportOpts) (SeedDocument, error) {
	if st == nil {
		return SeedDocument{}, &ErrValidation{Msg: "store is nil"}
	}

	doc := SeedDocument{
		Version:      1,
		Goals:        []SeedEntity{},
		Tasks:        []SeedTask{},
		Decisions:    []SeedEntity{},
		Assumptions:  []SeedEntity{},
		Discoveries:  []SeedEntity{},
		PlanChanges:  []SeedEntity{},
		Claims:       []SeedEntity{},
		Evidence:     []SeedEntity{},
		Links:        []SeedLink{},
		Findings:     []SeedFinding{},
		Alternatives: []SeedAlternative{},
	}

	goals, err := st.ListGoals()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, g := range goals {
		doc.Goals = append(doc.Goals, SeedEntity{ID: g.ID, ShortID: g.ShortID, Title: g.Title, Body: g.Body, CreatedAt: g.CreatedAt, UpdatedAt: g.UpdatedAt})
	}

	tasks, err := st.ListAllTasks()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, t := range tasks {
		st := SeedTask{ID: t.ID, ShortID: t.ShortID, Title: t.Title, Body: t.Body, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt}
		if t.GoalID != nil {
			st.GoalID = *t.GoalID
		}
		doc.Tasks = append(doc.Tasks, st)
		if st.GoalID != "" {
			doc.Links = append(doc.Links, SeedLink{
				Rel:  RelGoalHasTaskEvent,
				From: st.GoalID,
				To:   st.ID,
			})
		}
	}

	decisions, err := st.ListDecisions()
	if err != nil {
		return SeedDocument{}, err
	}
	decisionScopes, err := st.ListDecisionScopes()
	if err != nil {
		return SeedDocument{}, err
	}
	scopesByDecision := map[string][]string{}
	for _, sc := range decisionScopes {
		scopesByDecision[sc.DecisionID] = append(scopesByDecision[sc.DecisionID], sc.Pattern)
	}
	for _, d := range decisions {
		doc.Decisions = append(doc.Decisions, SeedEntity{
			ID: d.ID, ShortID: d.ShortID, Title: d.Title, Body: d.Body,
			ParentID: d.ParentID, Layer: d.Layer, Rule: d.Rule,
			DecidedBy: d.DecidedBy, DecidedByModel: d.DecidedByModel, Confidence: d.Confidence, ChangeAuthority: d.ChangeAuthority, SessionID: d.SessionID, ParentSessionID: d.ParentSessionID, SpawnedBy: d.SpawnedBy,
			Lifecycle: d.Lifecycle, SupersededByID: d.SupersededByID,
			NeedsReview: d.NeedsReview, AppliesTo: scopesByDecision[d.ID], CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt,
		})
	}
	decisionRelations, err := st.ListDecisionRelations()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, r := range decisionRelations {
		doc.DecisionRelations = append(doc.DecisionRelations, SeedDecisionRelation{
			FromID: r.FromID, ToID: r.ToID, Kind: r.Kind, CreatedAt: r.CreatedAt,
		})
	}

	observedFiles, err := st.ListAllDecisionObservedFiles()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, o := range observedFiles {
		doc.DecisionObservedFiles = append(doc.DecisionObservedFiles, SeedDecisionObservedFile{
			DecisionID: o.DecisionID, Path: o.Path, FirstSeenAt: o.FirstSeenAt,
			LastSeenAt: o.LastSeenAt, TouchCount: o.TouchCount,
			LastCommit: o.LastCommit, LastSource: o.LastSource,
		})
	}

	sessions, err := st.ListSessions()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, sess := range sessions {
		doc.Sessions = append(doc.Sessions, SeedSession{
			ID: sess.ID, Actor: sess.Actor, Model: sess.Model,
			ParentSessionID: sess.ParentSessionID, SpawnedBy: sess.SpawnedBy,
			StartedAt: sess.StartedAt, EndedAt: sess.EndedAt, Summary: sess.Summary,
		})
	}

	// Presence: active claims only — expired/released claims are
	// history, not coordination signal, and stay out of graph.json.
	activeClaims, err := New(st).ActiveClaims()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, c := range activeClaims {
		doc.ActorClaims = append(doc.ActorClaims, SeedActorClaim{
			ID: c.ID, SessionID: c.SessionID, Actor: c.Actor,
			TaskID: c.TaskID, Path: c.Path, Note: c.Note,
			ClaimedAt: c.ClaimedAt, ExpiresAt: c.ExpiresAt,
		})
	}

	assumptions, err := st.ListAssumptions()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, a := range assumptions {
		doc.Assumptions = append(doc.Assumptions, SeedEntity{ID: a.ID, Title: a.Title, Body: a.Body, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt})
	}

	discoveries, err := st.ListDiscoveries()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, d := range discoveries {
		doc.Discoveries = append(doc.Discoveries, SeedEntity{ID: d.ID, Title: d.Title, Body: d.Body, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt})
	}

	planChanges, err := st.ListPlanChanges()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, p := range planChanges {
		doc.PlanChanges = append(doc.PlanChanges, SeedEntity{ID: p.ID, Title: p.Title, Body: p.Body, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt})
	}

	claims, err := st.ListClaims()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, c := range claims {
		doc.Claims = append(doc.Claims, SeedEntity{ID: c.ID, Title: c.Title, Body: c.Body, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt})
	}

	evidence, err := st.ListEvidence()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, e := range evidence {
		doc.Evidence = append(doc.Evidence, SeedEntity{ID: e.ID, Title: e.Title, Body: e.Body, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt})
	}

	graphScopes, err := st.ListScopes()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, sc := range graphScopes {
		doc.Scopes = append(doc.Scopes, SeedScope{
			ID: sc.ID, Slug: sc.Slug, Title: sc.Title, Kind: sc.Kind, CreatedAt: sc.CreatedAt, UpdatedAt: sc.UpdatedAt,
		})
	}

	exportedIDs := make(map[string]struct{}, len(doc.Goals)+len(doc.Tasks)+len(doc.Decisions)+len(doc.Assumptions)+len(doc.Discoveries)+len(doc.PlanChanges)+len(doc.Claims)+len(doc.Evidence)+len(doc.Scopes))
	for _, g := range doc.Goals {
		exportedIDs[g.ID] = struct{}{}
	}
	for _, t := range doc.Tasks {
		exportedIDs[t.ID] = struct{}{}
	}
	for _, d := range doc.Decisions {
		exportedIDs[d.ID] = struct{}{}
	}
	for _, a := range doc.Assumptions {
		exportedIDs[a.ID] = struct{}{}
	}
	for _, d := range doc.Discoveries {
		exportedIDs[d.ID] = struct{}{}
	}
	for _, p := range doc.PlanChanges {
		exportedIDs[p.ID] = struct{}{}
	}
	for _, c := range doc.Claims {
		exportedIDs[c.ID] = struct{}{}
	}
	for _, e := range doc.Evidence {
		exportedIDs[e.ID] = struct{}{}
	}
	for _, sc := range doc.Scopes {
		exportedIDs[sc.ID] = struct{}{}
	}

	for _, rel := range seedExportLinkRels {
		links, err := st.ListLinksByRel(rel)
		if err != nil {
			return SeedDocument{}, err
		}
		for _, l := range links {
			if _, okFrom := exportedIDs[l.FromID]; !okFrom {
				continue
			}
			if _, okTo := exportedIDs[l.ToID]; !okTo {
				continue
			}
			doc.Links = append(doc.Links, SeedLink{
				Rel:        l.Rel,
				From:       l.FromID,
				To:         l.ToID,
				SourceType: l.SourceType,
				Confidence: l.Confidence,
				CreatedAt:  l.CreatedAt,
			})
		}
	}

	findings, err := st.ListAllDecisionImpactFindings()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, f := range findings {
		doc.Findings = append(doc.Findings, SeedFinding{
			ID: f.ID, DecisionID: f.DecisionID, ImpactClass: f.ImpactClass,
			Kind: f.Kind, Uncertainty: f.Uncertainty, Body: f.Body,
			RelatedType: f.RelatedType, RelatedID: f.RelatedID, CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt,
		})
	}

	alts, err := st.ListAllDecisionAlternatives()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, a := range alts {
		doc.Alternatives = append(doc.Alternatives, SeedAlternative{
			ID: a.ID, DecisionID: a.DecisionID, Title: a.Title, Body: a.Body,
			Recommended: a.IsRecommended, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
		})
	}

	recons, err := st.ListAllDecisionReconsiderations()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, r := range recons {
		doc.DecisionReconsiderations = append(doc.DecisionReconsiderations, SeedDecisionReconsideration{
			ID: r.ID, DecisionID: r.DecisionID, Trigger: r.Trigger, Status: r.Status,
			Reason: r.Reason, RelatedType: r.RelatedType, RelatedID: r.RelatedID,
			ReconsiderAt: r.ReconsiderAt, CreatedAt: r.CreatedAt,
		})
	}

	if opts.IncludeEvents {
		events, err := st.ListAllEvents()
		if err != nil {
			return SeedDocument{}, err
		}
		for _, e := range events {
			payload := json.RawMessage(e.PayloadJSON)
			if len(payload) == 0 || !json.Valid(payload) {
				payload = json.RawMessage("{}")
			}
			doc.Events = append(doc.Events, SeedEvent{
				ID: e.ID, TS: e.TS, Type: e.Type,
				EntityType: e.EntityType, EntityID: e.EntityID,
				Payload: payload,
			})
		}
	}

	if opts.ProjectRoot != "" {
		if head, err := gitcli.HeadAtRoot(ctx, opts.ProjectRoot); err == nil && head != "" {
			doc.ExportedAtCommit = head
		}
	}

	return doc, nil
}
