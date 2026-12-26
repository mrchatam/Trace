package domain

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mrchatam/Trace/internal/store"
)

func (s *Service) appendLinked(fromType, fromID, rel, toType, toID string, meta LinkMeta) error {
	if s.suppressCreatedEvents {
		// Seed import replaying history verbatim: the original
		// entity.linked events arrive in doc.Events; do not re-emit.
		return nil
	}
	payload, _ := json.Marshal(map[string]any{
		"rel":       rel,
		"to_type":   toType,
		"to_id":     toID,
		"from_type": fromType,
		"from_id":   fromID,
	})
	_, err := s.store.AppendEvent(store.Event{
		Type:        EventEntityLinked,
		EntityType:  fromType,
		EntityID:    fromID,
		PayloadJSON: string(payload),
	})
	return err
}

// LinkGoalTask sets tasks.goal_id and appends entity.linked (rel goal_has_task in payload only).
func (s *Service) LinkGoalTask(ctx context.Context, goalID, taskID string, meta LinkMeta) error {
	_ = ctx
	if goalID == "" || taskID == "" {
		return &ErrValidation{Msg: "goalID and taskID are required"}
	}
	var err error
	if goalID, err = s.resolve(EntityGoal, goalID); err != nil {
		return err
	}
	if taskID, err = s.resolve(EntityTask, taskID); err != nil {
		return err
	}
	task, err := s.store.GetTask(taskID)
	if err != nil {
		return err
	}
	gid := goalID
	task.GoalID = &gid
	meta = meta.withDefaults()
	_ = meta // provenance for Goal→Task is on the task row; event records the link
	return s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		if _, err := stx.UpsertTask(task); err != nil {
			return err
		}
		if tx.afterLinkMutateHook != nil {
			if err := tx.afterLinkMutateHook(); err != nil {
				return err
			}
		}
		return tx.appendLinked(EntityGoal, goalID, RelGoalHasTaskEvent, EntityTask, taskID, meta)
	})
}

// LinkDecisionTask inserts entity_links rel=decision_affects_task and appends entity.linked.
func (s *Service) LinkDecisionTask(ctx context.Context, decisionID, taskID string, meta LinkMeta) error {
	_ = ctx
	if decisionID == "" || taskID == "" {
		return &ErrValidation{Msg: "decisionID and taskID are required"}
	}
	var err error
	if decisionID, err = s.resolve(EntityDecision, decisionID); err != nil {
		return err
	}
	if taskID, err = s.resolve(EntityTask, taskID); err != nil {
		return err
	}
	meta = meta.withDefaults()
	return s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		if _, err := stx.InsertLink(store.EntityLink{
			FromType:   EntityDecision,
			FromID:     decisionID,
			Rel:        RelDecisionAffectsTask,
			ToType:     EntityTask,
			ToID:       taskID,
			SourceType: meta.SourceType,
			Confidence: meta.Confidence,
		}); err != nil {
			return err
		}
		if tx.afterLinkMutateHook != nil {
			if err := tx.afterLinkMutateHook(); err != nil {
				return err
			}
		}
		return tx.appendLinked(EntityDecision, decisionID, RelDecisionAffectsTask, EntityTask, taskID, meta)
	})
}

// LinkDiscoveryMentionsTask inserts entity_links rel=discovery_mentions_task (DF-42).
// Used for multi-goal DPC attribution (discovery↔task endpoint).
func (s *Service) LinkDiscoveryMentionsTask(ctx context.Context, discoveryID, taskID string, meta LinkMeta) error {
	_ = ctx
	if discoveryID == "" || taskID == "" {
		return &ErrValidation{Msg: "discoveryID and taskID are required"}
	}
	var err error
	if discoveryID, err = s.resolve(EntityDiscovery, discoveryID); err != nil {
		return err
	}
	if taskID, err = s.resolve(EntityTask, taskID); err != nil {
		return err
	}
	meta = meta.withDefaults()
	return s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		if _, err := stx.InsertLink(store.EntityLink{
			FromType:   EntityDiscovery,
			FromID:     discoveryID,
			Rel:        RelDiscoveryMentionsTask,
			ToType:     EntityTask,
			ToID:       taskID,
			SourceType: meta.SourceType,
			Confidence: meta.Confidence,
		}); err != nil {
			return err
		}
		if tx.afterLinkMutateHook != nil {
			if err := tx.afterLinkMutateHook(); err != nil {
				return err
			}
		}
		return tx.appendLinked(EntityDiscovery, discoveryID, RelDiscoveryMentionsTask, EntityTask, taskID, meta)
	})
}

// LinkDiscoveryPlanChange inserts entity_links rel=discovery_causes_plan_change.
// The target must be a plan_changes row id (what `loop apply` echoes back as
// plan_change_ids); a plan_scopes id is rejected with both id spaces named.
func (s *Service) LinkDiscoveryPlanChange(ctx context.Context, discoveryID, planChangeID string, meta LinkMeta) error {
	_ = ctx
	if discoveryID == "" || planChangeID == "" {
		return &ErrValidation{Msg: "discoveryID and planChangeID are required"}
	}
	var err error
	if discoveryID, err = s.resolve(EntityDiscovery, discoveryID); err != nil {
		return err
	}
	if planChangeID, err = s.resolve(EntityPlanChange, planChangeID); err != nil {
		return err
	}
	meta = meta.withDefaults()
	return s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		if _, err := stx.InsertLink(store.EntityLink{
			FromType:   EntityDiscovery,
			FromID:     discoveryID,
			Rel:        RelDiscoveryCausesPlanChange,
			ToType:     EntityPlanChange,
			ToID:       planChangeID,
			SourceType: meta.SourceType,
			Confidence: meta.Confidence,
		}); err != nil {
			return err
		}
		if tx.afterLinkMutateHook != nil {
			if err := tx.afterLinkMutateHook(); err != nil {
				return err
			}
		}
		return tx.appendLinked(EntityDiscovery, discoveryID, RelDiscoveryCausesPlanChange, EntityPlanChange, planChangeID, meta)
	})
}

// ListLinksFrom returns entity_links from an entity.
func (s *Service) ListLinksFrom(ctx context.Context, entityType, entityID string) ([]store.EntityLink, error) {
	_ = ctx
	entityType, entityID, err := s.resolveEntityRef(entityType, entityID)
	if err != nil {
		return nil, err
	}
	return s.store.ListLinksFrom(entityType, entityID)
}

// PromoteBlockingDiscovery turns a BLOCKING discovery into a linked task
// (idempotent via the discovery_mentions_task link).
func (s *Service) PromoteBlockingDiscovery(ctx context.Context, discoveryID, goalID string) (string, bool, error) {
	discoveryID, err := s.resolve(EntityDiscovery, discoveryID)
	if err != nil {
		return "", false, err
	}
	if goalID != "" {
		goalID, err = s.resolve(EntityGoal, goalID)
		if err != nil {
			return "", false, err
		}
	}
	disc, err := s.store.GetDiscovery(discoveryID)
	if err != nil {
		return "", false, err
	}
	if disc.Severity != SeverityBlocking {
		return "", false, &ErrValidation{Msg: "discovery must have BLOCKING severity"}
	}
	links, err := s.store.ListLinksFrom(EntityDiscovery, discoveryID)
	if err != nil {
		return "", false, err
	}
	for _, link := range links {
		if link.Rel == RelDiscoveryMentionsTask && link.ToType == EntityTask {
			if _, err := s.store.GetTask(link.ToID); err == nil {
				return link.ToID, false, nil
			}
		}
	}
	if goalID == "" {
		return "", false, &ErrValidation{Msg: "goal_id is required when discovery is not yet linked"}
	}
	var taskID string
	var inserted bool
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		task, ins, err := tx.ImportSeedTask(ctx, SeedTask{
			ID: disc.ID, GoalID: goalID, Title: disc.Title,
		}, &goalID)
		if err != nil {
			return err
		}
		taskID, inserted = task.ID, ins
		if s.afterPromoteTaskHook != nil {
			if err := s.afterPromoteTaskHook(); err != nil {
				return err
			}
		}
		return tx.LinkDiscoveryMentionsTask(ctx, discoveryID, task.ID, LinkMeta{})
	})
	if err != nil {
		return "", false, err
	}
	return taskID, inserted, nil
}

// RelInput is a generic observed/causal relationship between entities.
type RelInput struct {
	FromType   string
	FromID     string
	ToType     string
	ToID       string
	Confidence float64
	SourceType string
}

func (s *Service) recordRelationship(in RelInput, rel string) (store.EntityLink, error) {
	if in.FromType == "" || in.FromID == "" || in.ToType == "" || in.ToID == "" {
		return store.EntityLink{}, &ErrValidation{Msg: "relationship endpoints are required"}
	}
	if in.Confidence < 0 || in.Confidence > 1 {
		return store.EntityLink{}, &ErrValidation{Msg: "confidence must be in [0, 1]"}
	}
	var err error
	if in.FromType, in.FromID, err = s.resolveEntityRef(in.FromType, in.FromID); err != nil {
		return store.EntityLink{}, err
	}
	if in.ToType, in.ToID, err = s.resolveEntityRef(in.ToType, in.ToID); err != nil {
		return store.EntityLink{}, err
	}
	src := in.SourceType
	if src == "" {
		src = DefaultSourceType
	}
	link, err := s.store.InsertLink(store.EntityLink{
		FromType: in.FromType, FromID: in.FromID, Rel: rel,
		ToType: in.ToType, ToID: in.ToID, SourceType: src, Confidence: in.Confidence,
	})
	if err != nil {
		return store.EntityLink{}, err
	}
	if err := s.appendLinked(link.FromType, link.FromID, rel, link.ToType, link.ToID,
		LinkMeta{SourceType: src, Confidence: in.Confidence}); err != nil {
		return store.EntityLink{}, err
	}
	return link, nil
}

// RecordObservedRelationship inserts observed_relationship. No evidence required.
func (s *Service) RecordObservedRelationship(ctx context.Context, in RelInput) (store.EntityLink, error) {
	_ = ctx
	return s.recordRelationship(in, RelObservedRelationship)
}

// RecordCausalRelationship inserts caused_by with required evidence.
func (s *Service) RecordCausalRelationship(ctx context.Context, in RelInput, evidenceIDs []string) (store.EntityLink, error) {
	_ = ctx
	if len(evidenceIDs) == 0 {
		return store.EntityLink{}, &ErrValidation{Msg: "evidence ids are required for caused_by"}
	}
	for i, eid := range evidenceIDs {
		resolved, err := s.resolve(EntityEvidence, eid)
		if err != nil {
			return store.EntityLink{}, err
		}
		evidenceIDs[i] = resolved
	}
	link, err := s.recordRelationship(in, RelCausedBy)
	if err != nil {
		return store.EntityLink{}, err
	}
	in.FromType, in.FromID = link.FromType, link.FromID
	for _, eid := range evidenceIDs {
		if _, _, err := s.store.InsertLinkOrIgnore(store.EntityLink{
			FromType: in.FromType, FromID: in.FromID, Rel: RelRelationshipSupportedBy,
			ToType: EntityEvidence, ToID: eid, SourceType: DefaultSourceType,
			Confidence: in.Confidence,
		}); err != nil {
			return store.EntityLink{}, err
		}
	}
	return link, nil
}

// ResolveLinkEndpoints resolves link from/to refs for a rel to UUIDs,
// so CLI/MCP can echo canonical ids. The Link* methods resolve again
// (idempotent on UUIDs).
func (s *Service) ResolveLinkEndpoints(rel, from, to string) (string, string, error) {
	var fromKind, toKind string
	switch rel {
	case "goal-task":
		fromKind, toKind = EntityGoal, EntityTask
	case "decision-task":
		fromKind, toKind = EntityDecision, EntityTask
	case "discovery-plan-change":
		fromKind, toKind = EntityDiscovery, EntityPlanChange
	case "discovery-mentions-task":
		fromKind, toKind = EntityDiscovery, EntityTask
	case "claim-evidence":
		fromKind, toKind = EntityClaim, EntityEvidence
	case "api-contract", "api_contract", "blocks":
		fromKind, toKind = EntityTask, EntityTask
	case "scope-member", "scope_member":
		_, fromID, err := s.resolveLinkableEntity(from)
		if err != nil {
			return "", "", fmt.Errorf("rel %s expects from=entity to=scope: from: %w", rel, err)
		}
		toID, err := s.resolve(EntityScope, to)
		if err != nil {
			return "", "", fmt.Errorf("rel %s expects from=entity to=scope: to: %w", rel, err)
		}
		return fromID, toID, nil
	case "implements":
		_, fromID, err := s.resolveTaskOrDecision(from)
		if err != nil {
			return "", "", fmt.Errorf("rel %s expects from=task|decision to=task: from: %w", rel, err)
		}
		toID, err := s.resolve(EntityTask, to)
		if err != nil {
			return "", "", fmt.Errorf("rel %s expects from=task|decision to=task: to: %w", rel, err)
		}
		return fromID, toID, nil
	default:
		return "", "", &ErrValidation{Msg: "unknown link rel " + rel}
	}
	fromID, err := s.resolve(fromKind, from)
	if err != nil {
		return "", "", fmt.Errorf("rel %s expects from=%s to=%s: from: %w", rel, fromKind, toKind, err)
	}
	toID, err := s.resolve(toKind, to)
	if err != nil {
		return "", "", fmt.Errorf("rel %s expects from=%s to=%s: to: %w", rel, fromKind, toKind, err)
	}
	return fromID, toID, nil
}
