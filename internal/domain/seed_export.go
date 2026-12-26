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
	PlanPhases               []SeedPlanPhase               `json:"plan_phases"`
	PlanScopes               []SeedPlanScope               `json:"plan_scopes"`
	Scopes                   []SeedScope                   `json:"scopes,omitempty"`
	ScopeDeepPlans           []SeedScopeDeepPlan           `json:"scope_deep_plans"`
	GoalPlanState            []SeedGoalPlanState           `json:"goal_plan_state"`
	DeliberationStates       []SeedDeliberationState       `json:"deliberation_states,omitempty"`
	Uncertainties            []SeedUncertainty             `json:"uncertainties,omitempty"`
	Hypotheses               []SeedHypothesis              `json:"hypotheses,omitempty"`
	DecisionReconsiderations []SeedDecisionReconsideration `json:"decision_reconsiderations,omitempty"`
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
	ID    string `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

// SeedTask is portable identity (id, title, body, goal_id). Default export
// omits work_state so clone import lands PENDING (DF-88; keep TestSeedExportOmitsDeniedSurfaces).
type SeedTask struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	GoalID string `json:"goal_id"`
}

type SeedLink struct {
	Rel        string  `json:"rel"`
	From       string  `json:"from"`
	To         string  `json:"to"`
	FromID     string  `json:"from_id,omitempty"`
	ToID       string  `json:"to_id,omitempty"`
	SourceType string  `json:"source_type,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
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
}

type SeedAlternative struct {
	ID          string `json:"id"`
	DecisionID  string `json:"decision_id"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	Recommended bool   `json:"recommended"`
}

type SeedPlanPhase struct {
	ID     string `json:"id"`
	GoalID string `json:"goal_id"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	Ord    int    `json:"ord"`
	Status string `json:"status"`
}

type SeedPlanScope struct {
	ID              string `json:"id"`
	PhaseID         string `json:"phase_id"`
	Title           string `json:"title"`
	Body            string `json:"body"`
	Ord             int    `json:"ord"`
	Status          string `json:"status"`
	AutoReplanCount int    `json:"auto_replan_count"`
}

// SeedScope is a thin graph cartography scope (Phase 44; ≠ plan_scopes).
type SeedScope struct {
	ID    string `json:"id"`
	Slug  string `json:"slug"`
	Title string `json:"title"`
	Kind  string `json:"kind"`
}

type SeedScopeDeepPlan struct {
	ID          string `json:"id"`
	ScopeID     string `json:"scope_id"`
	ContentJSON string `json:"content_json"`
	Status      string `json:"status"`
}

type SeedGoalPlanState struct {
	GoalID         string  `json:"goal_id"`
	CurrentScopeID *string `json:"current_scope_id"`
}

type SeedTransition struct {
	TaskID           string `json:"task_id"`
	To               string `json:"to"`
	Actor            string `json:"actor"`
	Reason           string `json:"reason"`
	AllowDone        bool   `json:"allow_done"`
	AsOperator       bool   `json:"as_operator"`
	AllowMissingCaps bool   `json:"allow_missing_caps"`
}

type SeedDeliberationState struct {
	TaskID                  string `json:"task_id"`
	GoalID                  string `json:"goal_id"`
	CurrentPhase            string `json:"current_phase"`
	HopCount                int    `json:"hop_count"`
	LastPhase               string `json:"last_phase"`
	PlanCritiqued           bool   `json:"plan_critiqued"`
	Stopped                 bool   `json:"stopped"`
	StopReason              string `json:"stop_reason"`
	ConsecutiveEmptyApplies int    `json:"consecutive_empty_applies,omitempty"`
	UpdatedAt               string `json:"updated_at"`
}

type SeedUncertainty struct {
	ID             string  `json:"id"`
	Title          string  `json:"title"`
	Body           string  `json:"body"`
	Severity       string  `json:"severity"`
	Status         string  `json:"status"`
	Kind           string  `json:"kind"`
	Confidence     float64 `json:"confidence"`
	SourceType     string  `json:"source_type"`
	Resolution     string  `json:"resolution"`
	CreatedAt      string  `json:"created_at"`
	UpdatedAt      string  `json:"updated_at"`
	LastVerifiedAt *string `json:"last_verified_at,omitempty"`
}

type SeedHypothesis struct {
	ID             string  `json:"id"`
	Title          string  `json:"title"`
	Body           string  `json:"body"`
	Status         string  `json:"status"`
	Confidence     float64 `json:"confidence"`
	SourceType     string  `json:"source_type"`
	CreatedAt      string  `json:"created_at"`
	UpdatedAt      string  `json:"updated_at"`
	LastVerifiedAt *string `json:"last_verified_at,omitempty"`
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
		Version:        1,
		Goals:          []SeedEntity{},
		Tasks:          []SeedTask{},
		Decisions:      []SeedEntity{},
		Assumptions:    []SeedEntity{},
		Discoveries:    []SeedEntity{},
		PlanChanges:    []SeedEntity{},
		Claims:         []SeedEntity{},
		Evidence:       []SeedEntity{},
		Links:          []SeedLink{},
		Findings:       []SeedFinding{},
		Alternatives:   []SeedAlternative{},
		PlanPhases:     []SeedPlanPhase{},
		PlanScopes:     []SeedPlanScope{},
		ScopeDeepPlans: []SeedScopeDeepPlan{},
		GoalPlanState:  []SeedGoalPlanState{},
	}

	goals, err := st.ListGoals()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, g := range goals {
		doc.Goals = append(doc.Goals, SeedEntity{ID: g.ID, Title: g.Title, Body: g.Body})
	}

	tasks, err := st.ListAllTasks()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, t := range tasks {
		st := SeedTask{ID: t.ID, Title: t.Title, Body: t.Body}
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
	for _, d := range decisions {
		doc.Decisions = append(doc.Decisions, SeedEntity{ID: d.ID, Title: d.Title, Body: d.Body})
	}

	assumptions, err := st.ListAssumptions()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, a := range assumptions {
		doc.Assumptions = append(doc.Assumptions, SeedEntity{ID: a.ID, Title: a.Title, Body: a.Body})
	}

	discoveries, err := st.ListDiscoveries()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, d := range discoveries {
		doc.Discoveries = append(doc.Discoveries, SeedEntity{ID: d.ID, Title: d.Title, Body: d.Body})
	}

	planChanges, err := st.ListPlanChanges()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, p := range planChanges {
		doc.PlanChanges = append(doc.PlanChanges, SeedEntity{ID: p.ID, Title: p.Title, Body: p.Body})
	}

	claims, err := st.ListClaims()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, c := range claims {
		doc.Claims = append(doc.Claims, SeedEntity{ID: c.ID, Title: c.Title, Body: c.Body})
	}

	evidence, err := st.ListEvidence()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, e := range evidence {
		doc.Evidence = append(doc.Evidence, SeedEntity{ID: e.ID, Title: e.Title, Body: e.Body})
	}

	graphScopes, err := st.ListScopes()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, sc := range graphScopes {
		doc.Scopes = append(doc.Scopes, SeedScope{
			ID: sc.ID, Slug: sc.Slug, Title: sc.Title, Kind: sc.Kind,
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
			RelatedType: f.RelatedType, RelatedID: f.RelatedID,
		})
	}

	alts, err := st.ListAllDecisionAlternatives()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, a := range alts {
		doc.Alternatives = append(doc.Alternatives, SeedAlternative{
			ID: a.ID, DecisionID: a.DecisionID, Title: a.Title, Body: a.Body,
			Recommended: a.IsRecommended,
		})
	}

	phases, err := st.ListAllPlanPhases()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, p := range phases {
		doc.PlanPhases = append(doc.PlanPhases, SeedPlanPhase{
			ID: p.ID, GoalID: p.GoalID, Title: p.Title, Body: p.Body, Ord: p.Ord, Status: p.Status,
		})
	}

	scopes, err := st.ListAllPlanScopes()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, sc := range scopes {
		doc.PlanScopes = append(doc.PlanScopes, SeedPlanScope{
			ID: sc.ID, PhaseID: sc.PhaseID, Title: sc.Title, Body: sc.Body,
			Ord: sc.Ord, Status: sc.Status, AutoReplanCount: sc.AutoReplanCount,
		})
	}

	deepPlans, err := st.ListAllScopeDeepPlans()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, d := range deepPlans {
		doc.ScopeDeepPlans = append(doc.ScopeDeepPlans, SeedScopeDeepPlan{
			ID: d.ID, ScopeID: d.ScopeID, ContentJSON: d.ContentJSON, Status: d.Status,
		})
	}

	planStates, err := st.ListAllGoalPlanStates()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, st := range planStates {
		doc.GoalPlanState = append(doc.GoalPlanState, SeedGoalPlanState{
			GoalID: st.GoalID, CurrentScopeID: st.CurrentScopeID,
		})
	}

	uncertainties, err := st.ListAllUncertainties()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, u := range uncertainties {
		doc.Uncertainties = append(doc.Uncertainties, SeedUncertainty{
			ID: u.ID, Title: u.Title, Body: u.Body, Severity: u.Severity, Status: u.Status,
			Kind: u.Kind, Confidence: u.Confidence, SourceType: u.SourceType, Resolution: u.Resolution,
			CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt, LastVerifiedAt: u.LastVerifiedAt,
		})
	}

	hypotheses, err := st.ListAllHypotheses()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, h := range hypotheses {
		doc.Hypotheses = append(doc.Hypotheses, SeedHypothesis{
			ID: h.ID, Title: h.Title, Body: h.Body, Status: h.Status, Confidence: h.Confidence,
			SourceType: h.SourceType, CreatedAt: h.CreatedAt, UpdatedAt: h.UpdatedAt,
			LastVerifiedAt: h.LastVerifiedAt,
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

	delibStates, err := st.ListAllDeliberationStates()
	if err != nil {
		return SeedDocument{}, err
	}
	for _, ds := range delibStates {
		doc.DeliberationStates = append(doc.DeliberationStates, SeedDeliberationState{
			TaskID: ds.TaskID, GoalID: ds.GoalID, CurrentPhase: ds.CurrentPhase,
			HopCount: ds.HopCount, LastPhase: ds.LastPhase, PlanCritiqued: ds.PlanCritiqued,
			Stopped: ds.Stopped, StopReason: ds.StopReason,
			ConsecutiveEmptyApplies: ds.ConsecutiveEmptyApplies, UpdatedAt: ds.UpdatedAt,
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
