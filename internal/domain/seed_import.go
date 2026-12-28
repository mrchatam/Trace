package domain

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mrchatam/Trace/internal/store"
)

// SeedImportSummary is the import result for CLI JSON output.
type SeedImportSummary struct {
	OK           bool                `json:"ok"`
	Created      map[string][]string `json:"created"`
	Links        int                 `json:"links"`
	Findings     int                 `json:"findings"`
	Alternatives int                 `json:"alternatives"`
	Transitions  int                 `json:"transitions"`
	Events       int                 `json:"events"`
	// ShortIDRemaps lists seed short ids that collided with a different
	// UUID already in the store and were assigned a fresh short id.
	ShortIDRemaps []ShortIDRemap `json:"short_id_remaps,omitempty"`
}

// ShortIDRemap is one seed short-id collision reassignment.
type ShortIDRemap struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	Requested string `json:"requested_short_id"`
	Assigned  string `json:"assigned_short_id"`
}

// ImportSeedDocument idempotently imports seed JSON v1 (DF-81/83/84).
func (s *Service) ImportSeedDocument(ctx context.Context, doc SeedDocument) (SeedImportSummary, error) {
	summary := SeedImportSummary{
		OK:      true,
		Created: map[string][]string{},
	}
	err := s.store.WithTx(func(stx *store.Store) error {
		return s.withStore(stx).importSeedDocumentBody(ctx, doc, &summary)
	})
	if err != nil {
		summary.OK = false
		summary.Created = map[string][]string{}
		summary.Links = 0
		summary.Findings = 0
		summary.Alternatives = 0
		summary.Transitions = 0
		summary.Events = 0
		summary.ShortIDRemaps = nil
		return summary, err
	}
	return summary, nil
}

func (s *Service) importSeedDocumentBody(ctx context.Context, doc SeedDocument, summary *SeedImportSummary) error {
	if len(doc.Events) > 0 {
		// History is being replayed verbatim below; do not mint duplicate
		// entity.created events at import time.
		s.suppressCreatedEvents = true
	}
	addCreated := func(kind, id string, inserted bool) {
		if inserted {
			summary.Created[kind] = append(summary.Created[kind], id)
		}
	}
	addRemap := func(kind, id, requested, assigned string) {
		if requested != "" && !strings.EqualFold(requested, assigned) {
			summary.ShortIDRemaps = append(summary.ShortIDRemaps, ShortIDRemap{
				Kind: kind, ID: id, Requested: strings.ToUpper(requested), Assigned: assigned,
			})
		}
	}

	for _, g := range doc.Goals {
		ent, inserted, err := s.ImportSeedGoal(ctx, g)
		if err != nil {
			return err
		}
		addCreated(EntityGoal, ent.ID, inserted)
		addRemap(EntityGoal, ent.ID, g.ShortID, ent.ShortID)
	}
	for _, t := range doc.Tasks {
		var gid *string
		if t.GoalID != "" {
			g := t.GoalID
			gid = &g
		}
		ent, inserted, err := s.ImportSeedTask(ctx, t, gid)
		if err != nil {
			return err
		}
		addCreated(EntityTask, ent.ID, inserted)
		addRemap(EntityTask, ent.ID, t.ShortID, ent.ShortID)
	}
	for _, d := range doc.Decisions {
		ent, inserted, err := s.ImportSeedDecision(ctx, d)
		if err != nil {
			return err
		}
		addCreated(EntityDecision, ent.ID, inserted)
		addRemap(EntityDecision, ent.ID, d.ShortID, ent.ShortID)
	}
	for _, a := range doc.Assumptions {
		ent, inserted, err := s.ImportSeedAssumption(ctx, a)
		if err != nil {
			return err
		}
		addCreated(EntityAssumption, ent.ID, inserted)
	}
	for _, d := range doc.Discoveries {
		ent, inserted, err := s.ImportSeedDiscovery(ctx, d)
		if err != nil {
			return err
		}
		addCreated(EntityDiscovery, ent.ID, inserted)
	}
	for _, p := range doc.PlanChanges {
		ent, inserted, err := s.ImportSeedPlanChange(ctx, p)
		if err != nil {
			return err
		}
		addCreated(EntityPlanChange, ent.ID, inserted)
	}
	for _, c := range doc.Claims {
		ent, inserted, err := s.ImportSeedClaim(ctx, c)
		if err != nil {
			return err
		}
		addCreated(EntityClaim, ent.ID, inserted)
	}
	for _, e := range doc.Evidence {
		ent, inserted, err := s.ImportSeedEvidence(ctx, e)
		if err != nil {
			return err
		}
		addCreated(EntityEvidence, ent.ID, inserted)
	}

	for _, sc := range doc.Scopes {
		ent, inserted, err := s.ImportSeedScope(ctx, sc)
		if err != nil {
			return err
		}
		addCreated(EntityScope, ent.ID, inserted)
	}

	for _, l := range doc.Links {
		if err := s.ImportSeedLink(ctx, l); err != nil {
			return err
		}
		summary.Links++
	}

	for _, f := range doc.Findings {
		if strings.TrimSpace(f.DecisionID) == "" {
			return &ErrValidation{Msg: "finding decision_id required"}
		}
		if _, err := s.ImportSeedFinding(ctx, f.DecisionID, f); err != nil {
			return err
		}
		summary.Findings++
	}
	for _, a := range doc.Alternatives {
		if strings.TrimSpace(a.DecisionID) == "" {
			return &ErrValidation{Msg: "alternative decision_id required"}
		}
		if _, err := s.ImportSeedAlternative(ctx, a.DecisionID, a); err != nil {
			return err
		}
		summary.Alternatives++
	}

	for _, r := range doc.DecisionRelations {
		if !validRelationKind(r.Kind) {
			return &ErrValidation{Msg: "seed decision relation kind " + r.Kind + " must be refines|constrains|depends_on|conflicts_with|supersedes"}
		}
		if err := s.store.InsertDecisionRelation(store.DecisionRelation{
			FromID: r.FromID, ToID: r.ToID, Kind: r.Kind, CreatedAt: r.CreatedAt,
		}); err != nil {
			return err
		}
		if err := s.store.RestoreDecisionRelationCreatedAt(r.FromID, r.Kind, r.ToID, r.CreatedAt); err != nil {
			return err
		}
	}

	for _, o := range doc.DecisionObservedFiles {
		if o.DecisionID == "" || o.Path == "" {
			return &ErrValidation{Msg: "seed decision_observed_files requires decision_id and path"}
		}
		if err := s.store.RestoreDecisionObservedFile(store.DecisionObservedFile{
			DecisionID: o.DecisionID, Path: o.Path, FirstSeenAt: o.FirstSeenAt,
			LastSeenAt: o.LastSeenAt, TouchCount: o.TouchCount,
			LastCommit: o.LastCommit, LastSource: o.LastSource,
		}); err != nil {
			return err
		}
	}

	for _, sess := range doc.Sessions {
		if sess.ID == "" {
			return &ErrValidation{Msg: "seed session requires id"}
		}
		if err := s.store.RestoreSession(store.Session{
			ID: sess.ID, Actor: sess.Actor, Model: sess.Model,
			ParentSessionID: sess.ParentSessionID, SpawnedBy: sess.SpawnedBy,
			StartedAt: sess.StartedAt, EndedAt: sess.EndedAt, Summary: sess.Summary,
		}); err != nil {
			return err
		}
	}

	for _, c := range doc.ActorClaims {
		if c.ID == "" {
			return &ErrValidation{Msg: "seed actor_claim requires id"}
		}
		// Presence that expired in transit is dropped, not revived.
		if !claimActiveAt(store.ActorClaim{ExpiresAt: c.ExpiresAt}, time.Now().UTC()) {
			continue
		}
		if _, err := s.store.UpsertActorClaim(store.ActorClaim{
			ID: c.ID, SessionID: c.SessionID, Actor: c.Actor,
			TaskID: c.TaskID, Path: c.Path, Note: c.Note,
			ClaimedAt: c.ClaimedAt, ExpiresAt: c.ExpiresAt,
		}); err != nil {
			return err
		}
	}

	for _, r := range doc.DecisionReconsiderations {
		if _, err := s.ImportSeedDecisionReconsideration(ctx, r); err != nil {
			return err
		}
	}

	// Flight-recorder history: verbatim, idempotent by event id.
	// Re-importing the same export must not duplicate history.
	for _, ev := range doc.Events {
		if ev.ID == "" || ev.Type == "" || ev.EntityType == "" || ev.EntityID == "" {
			return &ErrValidation{Msg: "seed event requires id, type, entity_type, entity_id"}
		}
		exists, err := s.store.EventExists(ev.ID)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		payload := string(ev.Payload)
		if payload == "" {
			payload = "{}"
		}
		if _, err := s.store.AppendEvent(store.Event{
			ID: ev.ID, TS: ev.TS, Type: ev.Type,
			EntityType: ev.EntityType, EntityID: ev.EntityID,
			PayloadJSON: payload,
		}); err != nil {
			return err
		}
		summary.Events++
	}

	for _, tr := range doc.Transitions {
		if strings.TrimSpace(tr.Reason) == "" {
			return &ErrValidation{Msg: "transition reason required"}
		}
		if err := s.ImportSeedTransition(ctx, tr); err != nil {
			return err
		}
		summary.Transitions++
	}

	return nil
}

func seedEntityExists(s *store.Store, entityType, id string) (bool, error) {
	if id == "" {
		return false, nil
	}
	var err error
	switch entityType {
	case EntityGoal:
		_, err = s.GetGoal(id)
	case EntityTask:
		_, err = s.GetTask(id)
	case EntityDecision:
		_, err = s.GetDecision(id)
	case EntityAssumption:
		_, err = s.GetAssumption(id)
	case EntityDiscovery:
		_, err = s.GetDiscovery(id)
	case EntityPlanChange:
		_, err = s.GetPlanChange(id)
	case EntityClaim:
		_, err = s.GetClaim(id)
	case EntityEvidence:
		_, err = s.GetEvidence(id)
	default:
		return false, &ErrValidation{Msg: "unknown entity type " + entityType}
	}
	if err == nil {
		return true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return false, err
}

func (s *Service) upsertEntityCreated(entityType, entityID, title string, existed bool) error {
	if existed || s.suppressCreatedEvents {
		return nil
	}
	return s.appendCreated(entityType, entityID, title)
}

// restoreSeedTimestamps preserves exported created_at/updated_at
// verbatim (upserts stamp now). No-op for old seeds without them.
func (s *Service) restoreSeedTimestamps(table, id, createdAt, updatedAt string) error {
	if createdAt == "" && updatedAt == "" {
		return nil
	}
	return s.store.RestoreSeedTimestamps(table, id, createdAt, updatedAt)
}

// ImportSeedGoal upserts a goal; entity.created only on first insert.
func (s *Service) ImportSeedGoal(ctx context.Context, in SeedEntity) (store.Goal, bool, error) {
	_ = ctx
	src, status, err := applyProvenance(in.Title, "", "")
	if err != nil {
		return store.Goal{}, false, err
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	existed, err := seedEntityExists(s.store, EntityGoal, id)
	if err != nil {
		return store.Goal{}, false, err
	}
	g, err := s.store.UpsertGoal(store.Goal{
		ID: id, ShortID: in.ShortID, Title: strings.TrimSpace(in.Title), Body: in.Body,
		SourceType: src, Status: status,
	})
	if err != nil {
		return store.Goal{}, false, err
	}
	if err := s.restoreSeedTimestamps("goals", g.ID, in.CreatedAt, in.UpdatedAt); err != nil {
		return g, false, err
	}
	if err := s.upsertEntityCreated(EntityGoal, g.ID, g.Title, existed); err != nil {
		return store.Goal{}, false, err
	}
	return g, !existed, nil
}

// ImportSeedTask upserts a task preserving local work_state on conflict.
func (s *Service) ImportSeedTask(ctx context.Context, in SeedTask, goalID *string) (store.Task, bool, error) {
	_ = ctx
	src, status, err := applyProvenance(in.Title, "", "")
	if err != nil {
		return store.Task{}, false, err
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	existed, err := seedEntityExists(s.store, EntityTask, id)
	if err != nil {
		return store.Task{}, false, err
	}
	if goalID != nil && strings.TrimSpace(*goalID) != "" {
		// Seed goal refs are UUIDs; also accept G<n>/title when the goal
		// is already imported. Unknown refs stay verbatim (legacy
		// dangling goal_id behavior for partial seeds).
		resolved, err := s.resolveIfKnown(EntityGoal, *goalID)
		if err != nil {
			return store.Task{}, false, err
		}
		goalID = &resolved
	}
	t, err := s.store.UpsertTaskFromSeed(store.Task{
		ID: id, ShortID: in.ShortID, GoalID: goalID, Title: strings.TrimSpace(in.Title), Body: in.Body,
		SourceType: src, Status: status, WorkState: store.WorkStatePending,
	})
	if err != nil {
		return store.Task{}, false, err
	}
	if err := s.restoreSeedTimestamps("tasks", t.ID, in.CreatedAt, in.UpdatedAt); err != nil {
		return t, false, err
	}
	if err := s.upsertEntityCreated(EntityTask, t.ID, t.Title, existed); err != nil {
		return store.Task{}, false, err
	}
	return t, !existed, nil
}

// ImportSeedDecision upserts a decision; entity.created only on first insert.
//
// Identity: when a user public key is configured, an unsigned import
// must not create or alter an accepted user-authority decision
// relative to the existing store — that would let any agent inject
// user-locked rules through graph.json. An identical existing row is
// skipped (re-importing the store's own export stays a no-op); any
// other create/alter requires a verified user proof (transparent
// CLI signing, or a caller proof for the seed-import action) and is
// otherwise rejected fail-closed. Proposed user-authority decisions
// import freely: they bind nothing until the user accepts.
func (s *Service) ImportSeedDecision(ctx context.Context, in SeedEntity) (store.Decision, bool, error) {
	src, status, err := applyProvenance(in.Title, "", "")
	if err != nil {
		return store.Decision{}, false, err
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	existed, err := seedEntityExists(s.store, EntityDecision, id)
	if err != nil {
		return store.Decision{}, false, err
	}
	authority := in.ChangeAuthority
	if authority == "" {
		authority = store.AuthorityAgent
	}
	if _, err := normalizeAuthority(authority, in.Layer, in.DecidedBy); err != nil {
		return store.Decision{}, false, err
	}
	lifecycle := in.Lifecycle
	if lifecycle == "" {
		lifecycle = store.LifecycleAccepted
	}
	// Injection quarantine (#127): high-risk imported accepted
	// decisions become proposals until a user explicitly accepts.
	if lifecycle == store.LifecycleAccepted && ScreenInjection(in.Title+"\n"+in.Rule+"\n"+in.Body).Level == "high" {
		lifecycle = store.LifecycleProposed
	}
	switch lifecycle {
	case store.LifecycleProposed, store.LifecycleAccepted, store.LifecycleSuperseded, store.LifecycleRejected, store.LifecycleRetired:
	default:
		return store.Decision{}, false, &ErrValidation{Msg: "seed decision lifecycle " + lifecycle + " must be proposed|accepted|superseded|rejected|retired"}
	}
	parentID, supersededByID := in.ParentID, in.SupersededByID
	if parentID != "" {
		parentID, err = s.resolveIfKnown(EntityDecision, parentID)
		if err != nil {
			return store.Decision{}, false, err
		}
	}
	if supersededByID != "" {
		supersededByID, err = s.resolveIfKnown(EntityDecision, supersededByID)
		if err != nil {
			return store.Decision{}, false, err
		}
	}
	if s.IdentityEnforced() {
		incomingUser := authority == store.AuthorityUser && lifecycle == store.LifecycleAccepted
		var existing *store.Decision
		if existed {
			d0, err := s.store.GetDecision(id)
			if err != nil {
				return store.Decision{}, false, err
			}
			existing = &d0
		}
		existingUser := existing != nil && existing.ChangeAuthority == store.AuthorityUser &&
			existing.Lifecycle == store.LifecycleAccepted
		if incomingUser || existingUser {
			if existing != nil && s.seedDecisionIdentical(*existing, in, authority, lifecycle, parentID, supersededByID) {
				return *existing, false, nil // identical row: skip, no proof needed
			}
			scopes := in.AppliesTo
			if scopes == nil && existing != nil {
				scopes, _ = s.store.DecisionScopesFor(id)
			}
			if err := s.requireUserProof(ctx, UserAction{
				Action: "seed-import", Actor: "user", Target: id,
				Title: in.Title, Rule: in.Rule, Why: in.Body,
				Authority: authority, Layer: in.Layer, ParentID: parentID,
				AppliesTo: scopes,
			}, proofFrom(ctx, "")); err != nil {
				return store.Decision{}, false, &ErrAuthority{
					DecisionID: id, Authority: store.AuthorityUser,
					Msg: fmt.Sprintf("seed import: decision %q is an accepted user-authority decision and a user public key is configured; unsigned import may not create or alter it — run the import as the user with the private key available (TRACE_USER_KEY), or import it as lifecycle=proposed for the user to accept", id),
				}
			}
		}
	}
	d, err := s.store.UpsertDecision(store.Decision{
		ID: id, ShortID: in.ShortID, Title: strings.TrimSpace(in.Title), Body: in.Body,
		SourceType: src, Status: status,
		ParentID: parentID, Layer: in.Layer, Rule: in.Rule,
		DecidedBy: in.DecidedBy, DecidedByModel: in.DecidedByModel, Confidence: in.Confidence, ChangeAuthority: authority, SessionID: in.SessionID, ParentSessionID: in.ParentSessionID, SpawnedBy: in.SpawnedBy,
		Lifecycle: lifecycle, SupersededByID: supersededByID,
		NeedsReview: in.NeedsReview,
	})
	if err == nil && in.AppliesTo != nil {
		err = s.store.SetDecisionScopes(d.ID, in.AppliesTo)
	}
	if err != nil {
		return store.Decision{}, false, err
	}
	if err := s.restoreSeedTimestamps("decisions", d.ID, in.CreatedAt, in.UpdatedAt); err != nil {
		return d, false, err
	}
	if err := s.upsertEntityCreated(EntityDecision, d.ID, d.Title, existed); err != nil {
		return store.Decision{}, false, err
	}
	return d, !existed, nil
}

// seedDecisionIdentical reports whether the seed record matches the
// stored row on every seed-carried field (normalized as import
// writes them), so re-importing an export is a provable no-op.
func (s *Service) seedDecisionIdentical(existing store.Decision, in SeedEntity, authority, lifecycle, parentID, supersededByID string) bool {
	if existing.Title != strings.TrimSpace(in.Title) || existing.Body != in.Body ||
		existing.ParentID != parentID || existing.Layer != in.Layer ||
		existing.Rule != in.Rule || existing.DecidedBy != in.DecidedBy ||
		existing.DecidedByModel != in.DecidedByModel ||
		existing.Confidence != in.Confidence ||
		existing.SessionID != in.SessionID ||
		existing.ParentSessionID != in.ParentSessionID ||
		existing.SpawnedBy != in.SpawnedBy ||
		existing.ChangeAuthority != authority ||
		existing.Lifecycle != lifecycle ||
		existing.SupersededByID != supersededByID ||
		existing.NeedsReview != in.NeedsReview {
		return false
	}
	if in.AppliesTo != nil {
		stored, err := s.store.DecisionScopesFor(existing.ID)
		if err != nil || !sameStringSet(stored, in.AppliesTo) {
			return false
		}
	}
	return true
}

// ImportSeedAssumption upserts an assumption; entity.created only on first insert.
func (s *Service) ImportSeedAssumption(ctx context.Context, in SeedEntity) (store.Assumption, bool, error) {
	_ = ctx
	src, status, err := applyProvenance(in.Title, "", "")
	if err != nil {
		return store.Assumption{}, false, err
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	existed, err := seedEntityExists(s.store, EntityAssumption, id)
	if err != nil {
		return store.Assumption{}, false, err
	}
	a, err := s.store.UpsertAssumption(store.Assumption{
		ID: id, Title: strings.TrimSpace(in.Title), Body: in.Body,
		SourceType: src, Status: status,
	})
	if err != nil {
		return store.Assumption{}, false, err
	}
	if err := s.restoreSeedTimestamps("assumptions", a.ID, in.CreatedAt, in.UpdatedAt); err != nil {
		return a, false, err
	}
	if err := s.upsertEntityCreated(EntityAssumption, a.ID, a.Title, existed); err != nil {
		return store.Assumption{}, false, err
	}
	return a, !existed, nil
}

// ImportSeedDiscovery upserts a discovery; entity.created only on first insert.
func (s *Service) ImportSeedDiscovery(ctx context.Context, in SeedEntity) (store.Discovery, bool, error) {
	_ = ctx
	src, status, err := applyProvenance(in.Title, "", "")
	if err != nil {
		return store.Discovery{}, false, err
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	existed, err := seedEntityExists(s.store, EntityDiscovery, id)
	if err != nil {
		return store.Discovery{}, false, err
	}
	d, err := s.store.UpsertDiscovery(store.Discovery{
		ID: id, Title: strings.TrimSpace(in.Title), Body: in.Body,
		SourceType: src, Status: status, Severity: store.SeverityINFO,
	})
	if err != nil {
		return store.Discovery{}, false, err
	}
	if err := s.restoreSeedTimestamps("discoveries", d.ID, in.CreatedAt, in.UpdatedAt); err != nil {
		return d, false, err
	}
	if err := s.upsertEntityCreated(EntityDiscovery, d.ID, d.Title, existed); err != nil {
		return store.Discovery{}, false, err
	}
	return d, !existed, nil
}

// ImportSeedPlanChange upserts a plan_change; entity.created only on first insert.
func (s *Service) ImportSeedPlanChange(ctx context.Context, in SeedEntity) (store.PlanChange, bool, error) {
	_ = ctx
	src, status, err := applyProvenance(in.Title, "", "")
	if err != nil {
		return store.PlanChange{}, false, err
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	existed, err := seedEntityExists(s.store, EntityPlanChange, id)
	if err != nil {
		return store.PlanChange{}, false, err
	}
	p, err := s.store.UpsertPlanChange(store.PlanChange{
		ID: id, Title: strings.TrimSpace(in.Title), Body: in.Body,
		SourceType: src, Status: status,
	})
	if err != nil {
		return store.PlanChange{}, false, err
	}
	if err := s.restoreSeedTimestamps("plan_changes", p.ID, in.CreatedAt, in.UpdatedAt); err != nil {
		return p, false, err
	}
	if err := s.upsertEntityCreated(EntityPlanChange, p.ID, p.Title, existed); err != nil {
		return store.PlanChange{}, false, err
	}
	return p, !existed, nil
}

// ImportSeedClaim upserts a claim; entity.created only on first insert.
func (s *Service) ImportSeedClaim(ctx context.Context, in SeedEntity) (store.Claim, bool, error) {
	_ = ctx
	src, status, err := applyProvenance(in.Title, "", "")
	if err != nil {
		return store.Claim{}, false, err
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	existed, err := seedEntityExists(s.store, EntityClaim, id)
	if err != nil {
		return store.Claim{}, false, err
	}
	c, err := s.store.UpsertClaim(store.Claim{
		ID: id, Title: strings.TrimSpace(in.Title), Body: in.Body,
		SourceType: src, Status: status,
	})
	if err != nil {
		return store.Claim{}, false, err
	}
	if err := s.restoreSeedTimestamps("claims", c.ID, in.CreatedAt, in.UpdatedAt); err != nil {
		return c, false, err
	}
	if err := s.upsertEntityCreated(EntityClaim, c.ID, c.Title, existed); err != nil {
		return store.Claim{}, false, err
	}
	return c, !existed, nil
}

// ImportSeedEvidence upserts evidence; entity.created only on first insert.
func (s *Service) ImportSeedEvidence(ctx context.Context, in SeedEntity) (store.Evidence, bool, error) {
	_ = ctx
	src, status, err := applyProvenance(in.Title, "", "")
	if err != nil {
		return store.Evidence{}, false, err
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	existed, err := seedEntityExists(s.store, EntityEvidence, id)
	if err != nil {
		return store.Evidence{}, false, err
	}
	e, err := s.store.UpsertEvidence(store.Evidence{
		ID: id, Title: strings.TrimSpace(in.Title), Body: in.Body,
		SourceType: src, Status: status,
	})
	if err != nil {
		return store.Evidence{}, false, err
	}
	if err := s.restoreSeedTimestamps("evidence", e.ID, in.CreatedAt, in.UpdatedAt); err != nil {
		return e, false, err
	}
	if err := s.upsertEntityCreated(EntityEvidence, e.ID, e.Title, existed); err != nil {
		return store.Evidence{}, false, err
	}
	return e, !existed, nil
}

// ImportSeedLink idempotently imports a seed link (duplicate endpoints no-op).
func (s *Service) ImportSeedLink(ctx context.Context, l SeedLink) error {
	_, err := s.importSeedLink(ctx, l)
	return err
}

// importSeedLink is ImportSeedLink reporting whether a new link row (or,
// for goal_has_task, a changed goal_id) was written.
func (s *Service) importSeedLink(ctx context.Context, l SeedLink) (bool, error) {
	_ = ctx
	from := strings.TrimSpace(l.From)
	if from == "" {
		from = strings.TrimSpace(l.FromID)
	}
	to := strings.TrimSpace(l.To)
	if to == "" {
		to = strings.TrimSpace(l.ToID)
	}
	if from == "" || to == "" {
		return false, &ErrValidation{Msg: "link endpoints required (from/to or from_id/to_id)"}
	}
	meta := LinkMeta{}
	if st := strings.TrimSpace(l.SourceType); st != "" {
		meta.SourceType = st
	}
	if l.Confidence != 0 {
		meta.Confidence = l.Confidence
	}
	meta.CreatedAt = l.CreatedAt
	switch l.Rel {
	case RelGoalHasTaskEvent, "goal-task":
		return s.importSeedGoalTaskLink(ctx, from, to, meta)
	case RelDecisionAffectsTask, "decision-task":
		return s.importSeedEntityLink(ctx, EntityDecision, from, RelDecisionAffectsTask, EntityTask, to, meta)
	case RelDiscoveryCausesPlanChange, "discovery-plan-change":
		return s.importSeedEntityLink(ctx, EntityDiscovery, from, RelDiscoveryCausesPlanChange, EntityPlanChange, to, meta)
	case RelClaimHasEvidence, "claim-evidence":
		return s.importSeedEntityLink(ctx, EntityClaim, from, RelClaimHasEvidence, EntityEvidence, to, meta)
	case RelDiscoveryMentionsTask, "discovery-mentions-task":
		return s.importSeedEntityLink(ctx, EntityDiscovery, from, RelDiscoveryMentionsTask, EntityTask, to, meta)
	case RelScopeMember, "scope-member":
		return s.importSeedScopeMemberLink(ctx, from, to, meta)
	case RelAPIContract, "api-contract":
		return s.importSeedEntityLink(ctx, EntityTask, from, RelAPIContract, EntityTask, to, meta)
	case RelImplements:
		return s.importSeedImplementsLink(ctx, from, to, meta)
	case RelBlocks:
		return s.importSeedEntityLink(ctx, EntityTask, from, RelBlocks, EntityTask, to, meta)
	default:
		return false, &ErrValidation{Msg: "unknown link rel " + l.Rel}
	}
}

func (s *Service) importSeedGoalTaskLink(ctx context.Context, goalID, taskID string, meta LinkMeta) (bool, error) {
	_ = ctx
	if goalID == "" || taskID == "" {
		return false, &ErrValidation{Msg: "goalID and taskID are required"}
	}
	var err error
	if goalID, err = s.resolve(EntityGoal, goalID); err != nil {
		return false, err
	}
	if taskID, err = s.resolve(EntityTask, taskID); err != nil {
		return false, err
	}
	task, err := s.store.GetTask(taskID)
	if err != nil {
		return false, err
	}
	if task.GoalID != nil && *task.GoalID == goalID {
		return false, nil
	}
	gid := goalID
	task.GoalID = &gid
	if _, err := s.store.UpsertTaskFromSeed(task); err != nil {
		return false, err
	}
	meta = meta.withDefaults()
	if err := s.appendLinked(EntityGoal, goalID, RelGoalHasTaskEvent, EntityTask, taskID, meta); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) importSeedEntityLink(ctx context.Context, fromType, fromID, rel, toType, toID string, meta LinkMeta) (bool, error) {
	_ = ctx
	if fromID == "" || toID == "" {
		return false, &ErrValidation{Msg: "link endpoints required"}
	}
	var err error
	if fromType, fromID, err = s.resolveEntityRef(fromType, fromID); err != nil {
		return false, err
	}
	if toType, toID, err = s.resolveEntityRef(toType, toID); err != nil {
		return false, err
	}
	meta = meta.withDefaults()
	inserted, _, err := s.store.InsertLinkOrIgnore(store.EntityLink{
		FromType: fromType, FromID: fromID, Rel: rel,
		ToType: toType, ToID: toID,
		SourceType: meta.SourceType, Confidence: meta.Confidence, CreatedAt: meta.CreatedAt,
	})
	if err != nil {
		return false, err
	}
	if !inserted {
		return false, nil
	}
	if err := s.appendLinked(fromType, fromID, rel, toType, toID, meta); err != nil {
		return false, err
	}
	return true, nil
}

// ImportSeedScope upserts a thin graph scope; entity.created only on first insert.
func (s *Service) ImportSeedScope(ctx context.Context, in SeedScope) (store.Scope, bool, error) {
	_ = ctx
	slug := strings.TrimSpace(in.Slug)
	title := strings.TrimSpace(in.Title)
	kind := strings.TrimSpace(in.Kind)
	if slug == "" || title == "" {
		return store.Scope{}, false, &ErrValidation{Msg: "scope slug and title required"}
	}
	switch kind {
	case store.ScopeKindFeature, store.ScopeKindLayer, store.ScopeKindBusiness:
	default:
		return store.Scope{}, false, &ErrValidation{Msg: "scope kind must be feature, layer, or business: " + slug}
	}

	id := strings.TrimSpace(in.ID)
	if existing, err := s.store.GetScopeBySlug(slug); err == nil {
		if id == "" {
			id = existing.ID
		} else if existing.ID != id {
			return store.Scope{}, false, &ErrValidation{Msg: fmt.Sprintf("scope slug %q already exists with id %s while seed has id %s", slug, existing.ID, id)}
		}
	} else if !isNotFoundErr(err) {
		return store.Scope{}, false, err
	}

	if id == "" {
		id = uuid.NewString()
	}

	existed, err := scopeExists(s.store, id)
	if err != nil {
		return store.Scope{}, false, err
	}
	sc, err := s.store.UpsertScope(store.Scope{
		ID: id, Slug: slug, Title: title, Kind: kind,
	})
	if err != nil {
		return store.Scope{}, false, err
	}
	if err := s.restoreSeedTimestamps("scopes", sc.ID, in.CreatedAt, in.UpdatedAt); err != nil {
		return sc, false, err
	}
	if err := s.upsertEntityCreated(EntityScope, sc.ID, sc.Title, existed); err != nil {
		return store.Scope{}, false, err
	}
	return sc, !existed, nil
}

func (s *Service) importSeedScopeMemberLink(ctx context.Context, fromID, scopeID string, meta LinkMeta) (bool, error) {
	_ = ctx
	fromType, fromID, err := s.resolveLinkableEntity(fromID)
	if err != nil {
		return false, err
	}
	return s.importSeedEntityLink(ctx, fromType, fromID, RelScopeMember, EntityScope, scopeID, meta)
}

func (s *Service) importSeedImplementsLink(ctx context.Context, fromID, toTaskID string, meta LinkMeta) (bool, error) {
	fromType, fromID, err := s.resolveTaskOrDecision(fromID)
	if err != nil {
		return false, err
	}
	return s.importSeedEntityLink(ctx, fromType, fromID, RelImplements, EntityTask, toTaskID, meta)
}

// ImportSeedFinding upserts an impact finding by id.
func (s *Service) ImportSeedFinding(ctx context.Context, decisionID string, in SeedFinding) (store.DecisionImpactFinding, error) {
	_ = ctx
	class, err := NormalizeImpactClass(in.ImpactClass)
	if err != nil {
		return store.DecisionImpactFinding{}, err
	}
	kind, err := NormalizeFindingKind(in.Kind)
	if err != nil {
		return store.DecisionImpactFinding{}, err
	}
	unc, err := NormalizeUncertainty(in.Uncertainty)
	if err != nil {
		return store.DecisionImpactFinding{}, err
	}
	decisionID, err = s.resolve(EntityDecision, decisionID)
	if err != nil {
		return store.DecisionImpactFinding{}, err
	}
	out, err := s.store.UpsertDecisionImpactFinding(store.DecisionImpactFinding{
		ID: in.ID, DecisionID: decisionID,
		ImpactClass: class, Uncertainty: unc, Kind: kind, Body: in.Body,
		RelatedType: strings.TrimSpace(in.RelatedType), RelatedID: strings.TrimSpace(in.RelatedID),
	})
	if err != nil {
		return out, err
	}
	if err := s.restoreSeedTimestamps("decision_impact_findings", out.ID, in.CreatedAt, in.UpdatedAt); err != nil {
		return out, err
	}
	return out, nil
}

// ImportSeedAlternative upserts a decision alternative by id.
func (s *Service) ImportSeedAlternative(ctx context.Context, decisionID string, in SeedAlternative) (store.DecisionAlternative, error) {
	_ = ctx
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return store.DecisionAlternative{}, &ErrValidation{Msg: "alternative title is required"}
	}
	decisionID, err := s.resolve(EntityDecision, decisionID)
	if err != nil {
		return store.DecisionAlternative{}, err
	}
	out, err := s.store.UpsertDecisionAlternative(store.DecisionAlternative{
		ID: in.ID, DecisionID: decisionID,
		Title: title, Body: in.Body, IsRecommended: in.Recommended,
	})
	if err != nil {
		return out, err
	}
	if err := s.restoreSeedTimestamps("decision_alternatives", out.ID, in.CreatedAt, in.UpdatedAt); err != nil {
		return out, err
	}
	return out, nil
}

// ImportSeedPlanPhase upserts a plan phase by id.
func (s *Service) ImportSeedTransition(ctx context.Context, tr SeedTransition) error {
	taskID, err := s.resolve(EntityTask, tr.TaskID)
	if err != nil {
		return err
	}
	tr.TaskID = taskID
	task, err := s.store.GetTask(tr.TaskID)
	if err != nil {
		return err
	}
	if task.WorkState == tr.To {
		return nil
	}
	actor := tr.Actor
	if actor == "" {
		actor = "seed"
	}
	return s.TransitionTask(ctx, tr.TaskID, tr.To, TransitionOptions{
		Actor:                  actor,
		Reason:                 tr.Reason,
		AllowDoneWithoutReview: tr.AllowDone,
		AllowOperatorDone:      tr.AsOperator,
	})
}

// ImportSeedDecisionReconsideration upserts a decision reconsideration by id.
func (s *Service) ImportSeedDecisionReconsideration(ctx context.Context, in SeedDecisionReconsideration) (store.DecisionReconsideration, error) {
	_ = ctx
	decisionID, err := s.resolveIfKnown(EntityDecision, in.DecisionID)
	if err != nil {
		return store.DecisionReconsideration{}, err
	}
	return s.store.UpsertDecisionReconsideration(store.DecisionReconsideration{
		ID: in.ID, DecisionID: decisionID, Trigger: in.Trigger, Status: in.Status,
		Reason: in.Reason, RelatedType: in.RelatedType, RelatedID: in.RelatedID,
		ReconsiderAt: in.ReconsiderAt, CreatedAt: in.CreatedAt,
	})
}
