package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/mrchatam/Trace/internal/store"
)

// Seed merge (`trace seed import --merge`) unions a seed document into an
// existing store without ever silently overwriting local content. It
// differs from plain import, which upserts: re-importing a changed entity
// under the same UUID replaces the stored row.
//
// Merge semantics, per record keyed by UUID/id:
//   - absent            -> inserted (short id preserved when free; on
//     collision with a different UUID a fresh short id is assigned and
//     reported in ShortIDRemaps, same as import)
//   - present, identical seed-carried fields -> skipped
//   - present, differing seed-carried fields -> conflict: the stored row
//     is left untouched and the differing field names are reported.
//     Non-conflicting records still apply; the CLI exits nonzero when
//     any conflict was reported so the divergence cannot pass unnoticed.
//   - links, decision relations, decision applies_to patterns and graph
//     scopes union (idempotent inserts; applies_to is unioned, never
//     replaced, and only for decisions that are not themselves in
//     conflict). A goal_has_task link that would move a task to a
//     different goal is a conflict, not a move. A scope slug owned by a
//     different UUID is a conflict, not an error.
//   - findings, alternatives, reconsiderations union by id with the
//     same identical-skip / differing-conflict rule.
//   - events are idempotent by id; a same-id event with different
//     content is a conflict (history is append-only, never rewritten).
//   - transitions apply only to tasks inserted by this merge; a
//     transition that would change a pre-existing task's work_state is
//     a conflict, one already satisfied is skipped.
//
// Comparison covers only seed-carried fields, normalized the way import
// would write them (trimmed titles, decision lifecycle/authority
// defaults), so merging a store's own export back into itself is all
// skips. Local-only state (task work_state, discovery severity,
// timestamps, provenance) never conflicts.
//
// The whole merge runs in one transaction: a hard error (unknown link
// endpoint, invalid record, …) rolls everything back. Conflicts are
// reports, not errors, and do not roll back the non-conflicting union.

// SeedMergeKindCounts is the per-kind merge tally.
type SeedMergeKindCounts struct {
	Inserted  int `json:"inserted"`
	Skipped   int `json:"skipped"`
	Conflicts int `json:"conflicts"`
	Remaps    int `json:"remaps"`
}

// SeedMergeConflict is one same-id record whose seed content differs
// from the stored row. The stored row was not modified.
type SeedMergeConflict struct {
	Kind    string   `json:"kind"`
	ID      string   `json:"id"`
	ShortID string   `json:"short_id,omitempty"`
	Fields  []string `json:"fields"`
}

// SeedMergeSummary is the merge result for CLI JSON output.
type SeedMergeSummary struct {
	OK            bool                           `json:"ok"`
	Merge         bool                           `json:"merge"`
	Counts        map[string]SeedMergeKindCounts `json:"counts"`
	Created       map[string][]string            `json:"created"`
	Conflicts     []SeedMergeConflict            `json:"conflicts"`
	ShortIDRemaps []ShortIDRemap                 `json:"short_id_remaps,omitempty"`
}

// HasConflicts reports whether any record conflicted.
func (s SeedMergeSummary) HasConflicts() bool { return len(s.Conflicts) > 0 }

type seedMerger struct {
	svc     *Service
	summary *SeedMergeSummary
	// insertedTasks tracks tasks created by this merge (transition rule).
	insertedTasks map[string]bool
}

func (m *seedMerger) count(kind string, f func(*SeedMergeKindCounts)) {
	c := m.summary.Counts[kind]
	f(&c)
	m.summary.Counts[kind] = c
}

func (m *seedMerger) inserted(kind, id string) {
	m.count(kind, func(c *SeedMergeKindCounts) { c.Inserted++ })
	m.summary.Created[kind] = append(m.summary.Created[kind], id)
}

func (m *seedMerger) skipped(kind string) {
	m.count(kind, func(c *SeedMergeKindCounts) { c.Skipped++ })
}

func (m *seedMerger) conflict(kind, id, shortID string, fields []string) {
	sort.Strings(fields)
	m.count(kind, func(c *SeedMergeKindCounts) { c.Conflicts++ })
	m.summary.Conflicts = append(m.summary.Conflicts, SeedMergeConflict{
		Kind: kind, ID: id, ShortID: shortID, Fields: fields,
	})
}

func (m *seedMerger) remap(kind, id, requested, assigned string) {
	if requested != "" && !strings.EqualFold(requested, assigned) {
		m.count(kind, func(c *SeedMergeKindCounts) { c.Remaps++ })
		m.summary.ShortIDRemaps = append(m.summary.ShortIDRemaps, ShortIDRemap{
			Kind: kind, ID: id, Requested: strings.ToUpper(requested), Assigned: assigned,
		})
	}
}

// diffFields collects names of fields whose values differ.
type diffFields []string

func (d *diffFields) str(name, stored, seed string) {
	if stored != seed {
		*d = append(*d, name)
	}
}
func (d *diffFields) num(name string, stored, seed int) {
	if stored != seed {
		*d = append(*d, name)
	}
}
func (d *diffFields) boolean(name string, stored, seed bool) {
	if stored != seed {
		*d = append(*d, name)
	}
}

// MergeSeedDocument unions doc into the store per the semantics above.
func (s *Service) MergeSeedDocument(ctx context.Context, doc SeedDocument) (SeedMergeSummary, error) {
	summary := SeedMergeSummary{
		OK: true, Merge: true,
		Counts:    map[string]SeedMergeKindCounts{},
		Created:   map[string][]string{},
		Conflicts: []SeedMergeConflict{},
	}
	err := s.store.WithTx(func(stx *store.Store) error {
		m := &seedMerger{svc: s.withStore(stx), summary: &summary, insertedTasks: map[string]bool{}}
		return m.merge(ctx, doc)
	})
	if err != nil {
		summary.OK = false
		summary.Counts = map[string]SeedMergeKindCounts{}
		summary.Created = map[string][]string{}
		summary.Conflicts = []SeedMergeConflict{}
		summary.ShortIDRemaps = nil
		return summary, err
	}
	return summary, nil
}

func (m *seedMerger) merge(ctx context.Context, doc SeedDocument) error {
	s := m.svc
	if len(doc.Events) > 0 {
		s.suppressCreatedEvents = true
	}

	for _, g := range doc.Goals {
		if g.ID != "" {
			if existing, err := s.store.GetGoal(g.ID); err == nil {
				var d diffFields
				d.str("title", existing.Title, strings.TrimSpace(g.Title))
				d.str("body", existing.Body, g.Body)
				m.remap(EntityGoal, g.ID, g.ShortID, existing.ShortID)
				if len(d) > 0 {
					m.conflict(EntityGoal, g.ID, existing.ShortID, d)
				} else {
					m.skipped(EntityGoal)
				}
				continue
			} else if !isNotFoundErr(err) {
				return err
			}
		}
		ent, _, err := s.ImportSeedGoal(ctx, g)
		if err != nil {
			return err
		}
		m.inserted(EntityGoal, ent.ID)
		m.remap(EntityGoal, ent.ID, g.ShortID, ent.ShortID)
	}

	for _, t := range doc.Tasks {
		goalID := t.GoalID
		if goalID != "" {
			resolved, err := s.resolveIfKnown(EntityGoal, goalID)
			if err != nil {
				return err
			}
			goalID = resolved
		}
		if t.ID != "" {
			if existing, err := s.store.GetTask(t.ID); err == nil {
				storedGoal := ""
				if existing.GoalID != nil {
					storedGoal = *existing.GoalID
				}
				var d diffFields
				d.str("title", existing.Title, strings.TrimSpace(t.Title))
				d.str("body", existing.Body, t.Body)
				d.str("goal_id", storedGoal, goalID)
				m.remap(EntityTask, t.ID, t.ShortID, existing.ShortID)
				if len(d) > 0 {
					m.conflict(EntityTask, t.ID, existing.ShortID, d)
				} else {
					m.skipped(EntityTask)
				}
				continue
			} else if !isNotFoundErr(err) {
				return err
			}
		}
		var gid *string
		if goalID != "" {
			gid = &goalID
		}
		seedTask := t
		seedTask.GoalID = goalID
		ent, _, err := s.ImportSeedTask(ctx, seedTask, gid)
		if err != nil {
			return err
		}
		m.inserted(EntityTask, ent.ID)
		m.insertedTasks[ent.ID] = true
		m.remap(EntityTask, ent.ID, t.ShortID, ent.ShortID)
	}

	for _, sess := range doc.Sessions {
		if sess.ID == "" {
			return &ErrValidation{Msg: "seed session requires id"}
		}
		if _, err := s.store.GetSession(sess.ID); err == nil {
			m.skipped("session")
			continue
		} else if !isNotFoundErr(err) {
			return err
		}
		if err := s.store.RestoreSession(store.Session{
			ID: sess.ID, Actor: sess.Actor, Model: sess.Model,
			ParentSessionID: sess.ParentSessionID, SpawnedBy: sess.SpawnedBy,
			StartedAt: sess.StartedAt, EndedAt: sess.EndedAt, Summary: sess.Summary,
		}); err != nil {
			return err
		}
		m.inserted("session", sess.ID)
	}

	for _, c := range doc.ActorClaims {
		if c.ID == "" {
			return &ErrValidation{Msg: "seed actor_claim requires id"}
		}
		if !claimActiveAt(store.ActorClaim{ExpiresAt: c.ExpiresAt}, time.Now().UTC()) {
			m.skipped("actor_claim")
			continue
		}
		if _, err := s.store.GetActorClaim(c.ID); err == nil {
			m.skipped("actor_claim")
			continue
		} else if !isNotFoundErr(err) {
			return err
		}
		if _, err := s.store.UpsertActorClaim(store.ActorClaim{
			ID: c.ID, SessionID: c.SessionID, Actor: c.Actor,
			TaskID: c.TaskID, Path: c.Path, Note: c.Note,
			ClaimedAt: c.ClaimedAt, ExpiresAt: c.ExpiresAt,
		}); err != nil {
			return err
		}
		m.inserted("actor_claim", c.ID)
	}

	for _, in := range doc.Decisions {
		if err := m.mergeDecision(ctx, in); err != nil {
			return err
		}
	}

	// Plain title/body entities.
	plain := []struct {
		kind string
		docs []SeedEntity
		get  func(string) (string, string, error)
		imp  func(context.Context, SeedEntity) (string, error)
	}{
		{EntityAssumption, doc.Assumptions,
			func(id string) (string, string, error) {
				e, err := s.store.GetAssumption(id)
				return e.Title, e.Body, err
			},
			func(ctx context.Context, e SeedEntity) (string, error) {
				v, _, err := s.ImportSeedAssumption(ctx, e)
				return v.ID, err
			}},
		{EntityDiscovery, doc.Discoveries,
			func(id string) (string, string, error) {
				e, err := s.store.GetDiscovery(id)
				return e.Title, e.Body, err
			},
			func(ctx context.Context, e SeedEntity) (string, error) {
				v, _, err := s.ImportSeedDiscovery(ctx, e)
				return v.ID, err
			}},
		{EntityPlanChange, doc.PlanChanges,
			func(id string) (string, string, error) {
				e, err := s.store.GetPlanChange(id)
				return e.Title, e.Body, err
			},
			func(ctx context.Context, e SeedEntity) (string, error) {
				v, _, err := s.ImportSeedPlanChange(ctx, e)
				return v.ID, err
			}},
		{EntityClaim, doc.Claims,
			func(id string) (string, string, error) { e, err := s.store.GetClaim(id); return e.Title, e.Body, err },
			func(ctx context.Context, e SeedEntity) (string, error) {
				v, _, err := s.ImportSeedClaim(ctx, e)
				return v.ID, err
			}},
		{EntityEvidence, doc.Evidence,
			func(id string) (string, string, error) {
				e, err := s.store.GetEvidence(id)
				return e.Title, e.Body, err
			},
			func(ctx context.Context, e SeedEntity) (string, error) {
				v, _, err := s.ImportSeedEvidence(ctx, e)
				return v.ID, err
			}},
	}
	for _, p := range plain {
		for _, e := range p.docs {
			if e.ID != "" {
				title, body, err := p.get(e.ID)
				if err == nil {
					var d diffFields
					d.str("title", title, strings.TrimSpace(e.Title))
					d.str("body", body, e.Body)
					if len(d) > 0 {
						m.conflict(p.kind, e.ID, "", d)
					} else {
						m.skipped(p.kind)
					}
					continue
				} else if !isNotFoundErr(err) {
					return err
				}
			}
			id, err := p.imp(ctx, e)
			if err != nil {
				return err
			}
			m.inserted(p.kind, id)
		}
	}

	for _, sc := range doc.Scopes {
		if err := m.mergeScope(ctx, sc); err != nil {
			return err
		}
	}

	for _, l := range doc.Links {
		if err := m.mergeLink(ctx, l); err != nil {
			return err
		}
	}

	for _, f := range doc.Findings {
		if err := m.mergeFinding(ctx, f); err != nil {
			return err
		}
	}
	for _, a := range doc.Alternatives {
		if err := m.mergeAlternative(ctx, a); err != nil {
			return err
		}
	}

	if err := m.mergeRelations(doc.DecisionRelations); err != nil {
		return err
	}
	if err := m.mergeObservedFiles(doc.DecisionObservedFiles); err != nil {
		return err
	}
	for _, r := range doc.DecisionReconsiderations {
		if err := m.mergeReconsideration(ctx, r); err != nil {
			return err
		}
	}
	if err := m.mergeEvents(doc.Events); err != nil {
		return err
	}
	for _, tr := range doc.Transitions {
		if err := m.mergeTransition(ctx, tr); err != nil {
			return err
		}
	}
	return nil
}

func (m *seedMerger) mergeDecision(ctx context.Context, in SeedEntity) error {
	s := m.svc
	// Normalize exactly as ImportSeedDecision writes.
	authority := in.ChangeAuthority
	if authority == "" {
		authority = store.AuthorityAgent
	}
	if _, err := normalizeAuthority(authority, in.Layer, in.DecidedBy); err != nil {
		return err
	}
	lifecycle := in.Lifecycle
	if lifecycle == "" {
		lifecycle = store.LifecycleAccepted
	}
	switch lifecycle {
	case store.LifecycleProposed, store.LifecycleAccepted, store.LifecycleSuperseded, store.LifecycleRejected, store.LifecycleRetired:
	default:
		return &ErrValidation{Msg: "seed decision lifecycle " + lifecycle + " must be proposed|accepted|superseded|rejected|retired"}
	}
	parentID, supersededByID := in.ParentID, in.SupersededByID
	var err error
	if parentID != "" {
		if parentID, err = s.resolveIfKnown(EntityDecision, parentID); err != nil {
			return err
		}
	}
	if supersededByID != "" {
		if supersededByID, err = s.resolveIfKnown(EntityDecision, supersededByID); err != nil {
			return err
		}
	}

	if in.ID != "" {
		existing, err := s.store.GetDecision(in.ID)
		if err == nil {
			var d diffFields
			d.str("title", existing.Title, strings.TrimSpace(in.Title))
			d.str("body", existing.Body, in.Body)
			d.str("parent_id", existing.ParentID, parentID)
			d.num("layer", existing.Layer, in.Layer)
			d.str("rule", existing.Rule, in.Rule)
			d.str("decided_by", existing.DecidedBy, in.DecidedBy)
			d.str("decided_by_model", existing.DecidedByModel, in.DecidedByModel)
			d.str("session_id", existing.SessionID, in.SessionID)
			d.str("parent_session_id", existing.ParentSessionID, in.ParentSessionID)
			d.str("spawned_by", existing.SpawnedBy, in.SpawnedBy)
			d.str("change_authority", existing.ChangeAuthority, authority)
			d.str("lifecycle", existing.Lifecycle, lifecycle)
			d.str("superseded_by_id", existing.SupersededByID, supersededByID)
			d.boolean("needs_review", existing.NeedsReview, in.NeedsReview)
			m.remap(EntityDecision, in.ID, in.ShortID, existing.ShortID)
			if len(d) > 0 {
				m.conflict(EntityDecision, in.ID, existing.ShortID, d)
				return nil // conflicted decision untouched, applies_to included
			}
			m.skipped(EntityDecision)
			return m.unionDecisionScopes(ctx, existing, in.AppliesTo)
		} else if !isNotFoundErr(err) {
			return err
		}
	}
	ent, _, err := s.ImportSeedDecision(ctx, in)
	if err != nil {
		return err
	}
	m.inserted(EntityDecision, ent.ID)
	m.remap(EntityDecision, ent.ID, in.ShortID, ent.ShortID)
	return nil
}

// unionDecisionScopes adds missing applies_to patterns without removing
// stored ones (plain import replaces via SetDecisionScopes).
func (m *seedMerger) unionDecisionScopes(ctx context.Context, existing store.Decision, patterns []string) error {
	decisionID := existing.ID
	if patterns == nil {
		return nil
	}
	stored, err := m.svc.store.DecisionScopesFor(decisionID)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, p := range stored {
		have[p] = true
	}
	union := append([]string{}, stored...)
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p != "" && !have[p] {
			union = append(union, p)
			have[p] = true
		}
	}
	if len(union) == len(stored) {
		return nil
	}
	// Widening an accepted user-authority decision's scope is an
	// alteration: same identity rule as plain seed import.
	if m.svc.IdentityEnforced() && existing.ChangeAuthority == store.AuthorityUser &&
		existing.Lifecycle == store.LifecycleAccepted {
		if err := m.svc.requireUserProof(ctx, UserAction{
			Action: "seed-import", Actor: "user", Target: decisionID,
			Title: existing.Title, Rule: existing.Rule, Why: existing.Body,
			Authority: existing.ChangeAuthority, Layer: existing.Layer,
			ParentID: existing.ParentID, AppliesTo: union,
		}, proofFrom(ctx, "")); err != nil {
			return &ErrAuthority{
				DecisionID: decisionID, Authority: store.AuthorityUser,
				Msg: fmt.Sprintf("seed import --merge: widening applies_to of accepted user-authority decision %q requires a verified user proof; unsigned merge may not alter it", decisionID),
			}
		}
	}
	return m.svc.store.SetDecisionScopes(decisionID, union)
}

// mergeObservedFiles unions decision_observed_files by
// (decision_id, path): absent rows insert verbatim, identical rows
// skip, differing rows conflict and stay untouched — the same rule
// as every other merged record. (Plain import restores verbatim;
// the git merge driver combines arithmetically.)
func (m *seedMerger) mergeObservedFiles(rows []SeedDecisionObservedFile) error {
	s := m.svc
	stored, err := s.store.ListAllDecisionObservedFiles()
	if err != nil {
		return err
	}
	byKey := map[string]store.DecisionObservedFile{}
	for _, o := range stored {
		byKey[o.DecisionID+"\x00"+o.Path] = o
	}
	for _, o := range rows {
		if o.DecisionID == "" || o.Path == "" {
			return &ErrValidation{Msg: "seed decision_observed_files requires decision_id and path"}
		}
		key := o.DecisionID + "\x00" + o.Path
		if existing, ok := byKey[key]; ok {
			var d diffFields
			d.str("first_seen_at", existing.FirstSeenAt, o.FirstSeenAt)
			d.str("last_seen_at", existing.LastSeenAt, o.LastSeenAt)
			d.num("touch_count", existing.TouchCount, o.TouchCount)
			d.str("last_commit", existing.LastCommit, o.LastCommit)
			d.str("last_source", existing.LastSource, o.LastSource)
			if len(d) > 0 {
				m.conflict("decision_observed_file", o.DecisionID, "", d)
			} else {
				m.skipped("decision_observed_file")
			}
			continue
		}
		row := store.DecisionObservedFile{
			DecisionID: o.DecisionID, Path: o.Path, FirstSeenAt: o.FirstSeenAt,
			LastSeenAt: o.LastSeenAt, TouchCount: o.TouchCount,
			LastCommit: o.LastCommit, LastSource: o.LastSource,
		}
		if err := s.store.RestoreDecisionObservedFile(row); err != nil {
			return err
		}
		byKey[key] = row
		m.count("decision_observed_file", func(c *SeedMergeKindCounts) { c.Inserted++ })
		m.summary.Created["decision_observed_file"] = append(m.summary.Created["decision_observed_file"], o.DecisionID+" "+o.Path)
	}
	return nil
}

func (m *seedMerger) mergeScope(ctx context.Context, in SeedScope) error {
	s := m.svc
	slug, title, kind := strings.TrimSpace(in.Slug), strings.TrimSpace(in.Title), strings.TrimSpace(in.Kind)
	if in.ID != "" {
		if existing, err := s.store.GetScope(in.ID); err == nil {
			var d diffFields
			d.str("slug", existing.Slug, slug)
			d.str("title", existing.Title, title)
			d.str("kind", existing.Kind, kind)
			if len(d) > 0 {
				m.conflict(EntityScope, in.ID, "", d)
			} else {
				m.skipped(EntityScope)
			}
			return nil
		} else if !isNotFoundErr(err) {
			return err
		}
	}
	if slug != "" {
		if bySlug, err := s.store.GetScopeBySlug(slug); err == nil {
			// Slug owned by another UUID (or seed id absent): never steal it.
			if in.ID == "" && bySlug.Title == title && bySlug.Kind == kind {
				m.skipped(EntityScope)
			} else {
				m.conflict(EntityScope, in.ID, "", []string{"slug"})
			}
			return nil
		} else if !isNotFoundErr(err) {
			return err
		}
	}
	ent, _, err := s.ImportSeedScope(ctx, in)
	if err != nil {
		return err
	}
	m.inserted(EntityScope, ent.ID)
	return nil
}

func (m *seedMerger) mergeLink(ctx context.Context, l SeedLink) error {
	s := m.svc
	// goal_has_task would move the task's goal_id: conflict if it
	// already belongs to a different goal, union otherwise.
	if l.Rel == RelGoalHasTaskEvent || l.Rel == "goal-task" {
		from := strings.TrimSpace(l.From)
		if from == "" {
			from = strings.TrimSpace(l.FromID)
		}
		to := strings.TrimSpace(l.To)
		if to == "" {
			to = strings.TrimSpace(l.ToID)
		}
		if from != "" && to != "" {
			goalID, err := s.resolve(EntityGoal, from)
			if err != nil {
				return err
			}
			taskID, err := s.resolve(EntityTask, to)
			if err != nil {
				return err
			}
			task, err := s.store.GetTask(taskID)
			if err != nil {
				return err
			}
			if task.GoalID != nil && *task.GoalID != "" && *task.GoalID != goalID {
				m.conflict("link", taskID, task.ShortID, []string{"goal_id"})
				return nil
			}
		}
	}
	inserted, err := s.importSeedLink(ctx, l)
	if err != nil {
		return err
	}
	if inserted {
		m.count("link", func(c *SeedMergeKindCounts) { c.Inserted++ })
	} else {
		m.skipped("link")
	}
	return nil
}

func (m *seedMerger) mergeFinding(ctx context.Context, f SeedFinding) error {
	s := m.svc
	if strings.TrimSpace(f.DecisionID) == "" {
		return &ErrValidation{Msg: "finding decision_id required"}
	}
	class, err := NormalizeImpactClass(f.ImpactClass)
	if err != nil {
		return err
	}
	kind, err := NormalizeFindingKind(f.Kind)
	if err != nil {
		return err
	}
	unc, err := NormalizeUncertainty(f.Uncertainty)
	if err != nil {
		return err
	}
	decisionID, err := s.resolve(EntityDecision, f.DecisionID)
	if err != nil {
		return err
	}
	if f.ID != "" {
		if existing, err := s.store.GetDecisionImpactFinding(f.ID); err == nil {
			var d diffFields
			d.str("decision_id", existing.DecisionID, decisionID)
			d.str("impact_class", existing.ImpactClass, class)
			d.str("kind", existing.Kind, kind)
			d.str("uncertainty", existing.Uncertainty, unc)
			d.str("body", existing.Body, f.Body)
			d.str("related_type", existing.RelatedType, strings.TrimSpace(f.RelatedType))
			d.str("related_id", existing.RelatedID, strings.TrimSpace(f.RelatedID))
			if len(d) > 0 {
				m.conflict("finding", f.ID, "", d)
			} else {
				m.skipped("finding")
			}
			return nil
		} else if !isNotFoundErr(err) {
			return err
		}
	}
	ent, err := s.ImportSeedFinding(ctx, f.DecisionID, f)
	if err != nil {
		return err
	}
	m.inserted("finding", ent.ID)
	return nil
}

func (m *seedMerger) mergeAlternative(ctx context.Context, a SeedAlternative) error {
	s := m.svc
	if strings.TrimSpace(a.DecisionID) == "" {
		return &ErrValidation{Msg: "alternative decision_id required"}
	}
	decisionID, err := s.resolve(EntityDecision, a.DecisionID)
	if err != nil {
		return err
	}
	if a.ID != "" {
		if existing, err := s.store.GetDecisionAlternative(a.ID); err == nil {
			var d diffFields
			d.str("decision_id", existing.DecisionID, decisionID)
			d.str("title", existing.Title, strings.TrimSpace(a.Title))
			d.str("body", existing.Body, a.Body)
			d.boolean("recommended", existing.IsRecommended, a.Recommended)
			if len(d) > 0 {
				m.conflict("alternative", a.ID, "", d)
			} else {
				m.skipped("alternative")
			}
			return nil
		} else if !isNotFoundErr(err) {
			return err
		}
	}
	ent, err := s.ImportSeedAlternative(ctx, a.DecisionID, a)
	if err != nil {
		return err
	}
	m.inserted("alternative", ent.ID)
	return nil
}

func (m *seedMerger) mergeRelations(rels []SeedDecisionRelation) error {
	s := m.svc
	existing, err := s.store.ListDecisionRelations()
	if err != nil {
		return err
	}
	have := map[SeedDecisionRelation]bool{}
	for _, r := range existing {
		have[SeedDecisionRelation{FromID: r.FromID, ToID: r.ToID, Kind: r.Kind}] = true
	}
	for _, r := range rels {
		key := SeedDecisionRelation{FromID: r.FromID, ToID: r.ToID, Kind: r.Kind}
		if !validRelationKind(r.Kind) {
			return &ErrValidation{Msg: "seed decision relation kind " + r.Kind + " must be refines|constrains|depends_on|conflicts_with|supersedes"}
		}
		if have[key] {
			m.skipped("decision_relation")
			continue
		}
		if err := s.store.InsertDecisionRelation(store.DecisionRelation{
			FromID: r.FromID, ToID: r.ToID, Kind: r.Kind, CreatedAt: r.CreatedAt,
		}); err != nil {
			return err
		}
		if err := s.store.RestoreDecisionRelationCreatedAt(r.FromID, r.Kind, r.ToID, r.CreatedAt); err != nil {
			return err
		}
		have[key] = true
		m.count("decision_relation", func(c *SeedMergeKindCounts) { c.Inserted++ })
	}
	return nil
}

func (m *seedMerger) mergeReconsideration(ctx context.Context, in SeedDecisionReconsideration) error {
	s := m.svc
	decisionID, err := s.resolveIfKnown(EntityDecision, in.DecisionID)
	if err != nil {
		return err
	}
	if in.ID != "" {
		if existing, err := s.store.GetDecisionReconsideration(in.ID); err == nil {
			var d diffFields
			d.str("decision_id", existing.DecisionID, decisionID)
			d.str("trigger", existing.Trigger, in.Trigger)
			// Empty seed status/timestamps are unspecified (import
			// defaults them), so they never conflict.
			if in.Status != "" {
				d.str("status", existing.Status, in.Status)
			}
			d.str("reason", existing.Reason, in.Reason)
			d.str("related_type", existing.RelatedType, in.RelatedType)
			d.str("related_id", existing.RelatedID, in.RelatedID)
			if in.ReconsiderAt != "" {
				d.str("reconsider_at", existing.ReconsiderAt, in.ReconsiderAt)
			}
			if in.CreatedAt != "" {
				d.str("created_at", existing.CreatedAt, in.CreatedAt)
			}
			if len(d) > 0 {
				m.conflict("decision_reconsideration", in.ID, "", d)
			} else {
				m.skipped("decision_reconsideration")
			}
			return nil
		} else if !isNotFoundErr(err) {
			return err
		}
	}
	ent, err := s.ImportSeedDecisionReconsideration(ctx, in)
	if err != nil {
		return err
	}
	m.inserted("decision_reconsideration", ent.ID)
	return nil
}

func (m *seedMerger) mergeEvents(events []SeedEvent) error {
	if len(events) == 0 {
		return nil
	}
	s := m.svc
	stored, err := s.store.ListAllEvents()
	if err != nil {
		return err
	}
	byID := map[string]store.Event{}
	for _, e := range stored {
		byID[e.ID] = e
	}
	for _, ev := range events {
		if ev.ID == "" || ev.Type == "" || ev.EntityType == "" || ev.EntityID == "" {
			return &ErrValidation{Msg: "seed event requires id, type, entity_type, entity_id"}
		}
		if existing, ok := byID[ev.ID]; ok {
			var d diffFields
			if ev.TS != "" {
				d.str("ts", existing.TS, ev.TS)
			}
			d.str("type", existing.Type, ev.Type)
			d.str("entity_type", existing.EntityType, ev.EntityType)
			d.str("entity_id", existing.EntityID, ev.EntityID)
			if !jsonEqual(existing.PayloadJSON, string(ev.Payload)) {
				d = append(d, "payload")
			}
			if len(d) > 0 {
				m.conflict("event", ev.ID, "", d)
			} else {
				m.skipped("event")
			}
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
		byID[ev.ID] = store.Event{ID: ev.ID, TS: ev.TS, Type: ev.Type,
			EntityType: ev.EntityType, EntityID: ev.EntityID, PayloadJSON: payload}
		m.count("event", func(c *SeedMergeKindCounts) { c.Inserted++ })
	}
	return nil
}

func jsonEqual(a, b string) bool {
	if b == "" {
		b = "{}"
	}
	var av, bv any
	if err := json.Unmarshal([]byte(a), &av); err != nil {
		return a == b
	}
	if err := json.Unmarshal([]byte(b), &bv); err != nil {
		return false
	}
	return reflect.DeepEqual(av, bv)
}

func (m *seedMerger) mergeTransition(ctx context.Context, tr SeedTransition) error {
	s := m.svc
	if strings.TrimSpace(tr.Reason) == "" {
		return &ErrValidation{Msg: "transition reason required"}
	}
	taskID, err := s.resolve(EntityTask, tr.TaskID)
	if err != nil {
		return err
	}
	task, err := s.store.GetTask(taskID)
	if err != nil {
		return err
	}
	if task.WorkState == tr.To {
		m.skipped("transition")
		return nil
	}
	if !m.insertedTasks[taskID] {
		m.conflict("transition", taskID, task.ShortID, []string{"work_state"})
		return nil
	}
	if err := s.ImportSeedTransition(ctx, tr); err != nil {
		return err
	}
	m.count("transition", func(c *SeedMergeKindCounts) { c.Inserted++ })
	return nil
}
