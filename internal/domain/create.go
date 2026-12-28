package domain

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	"github.com/mrchatam/Trace/internal/store"
)

// GoalInput creates a Goal.
type GoalInput struct {
	ID             string
	Title          string
	Body           string
	SourceType     string
	Confidence     float64
	Status         string
	LastVerifiedAt *string
}

// DecisionInput creates a Decision.
type DecisionInput struct {
	ID             string
	Title          string
	Body           string
	SourceType     string
	Confidence     float64
	Status         string
	LastVerifiedAt *string
}

// AssumptionInput creates an Assumption.
type AssumptionInput struct {
	ID             string
	Title          string
	Body           string
	SourceType     string
	Confidence     float64
	Status         string
	LastVerifiedAt *string
	DecisionIDs    []string // optional assumption_supports_decision
	TaskIDs        []string // optional assumption_affects_task
}

// TaskInput creates a Task. GoalID optional.
type TaskInput struct {
	ID             string
	GoalID         *string
	Title          string
	Body           string
	SourceType     string
	Confidence     float64
	Status         string
	WorkState      string
	LastVerifiedAt *string
	Actor          string // recorded on entity.created event when set
}

// DiscoveryInput creates a Discovery.
type DiscoveryInput struct {
	ID             string
	Title          string
	Body           string
	SourceType     string
	Confidence     float64
	Status         string
	Severity       string // optional; default INFO; INFO|PLAN_AFFECTING|BLOCKING
	LastVerifiedAt *string
}

// PlanChangeInput creates a PlanChange.
type PlanChangeInput struct {
	ID             string
	Title          string
	Body           string
	SourceType     string
	Confidence     float64
	Status         string
	LastVerifiedAt *string
}

// applyProvenance validates title and, when supplied, provenance
// confidence range 0..1 (#158: schema range and domain agree).
func applyProvenance(title, sourceType, status string, confidence ...float64) (string, string, error) {
	if strings.TrimSpace(title) == "" {
		return "", "", &ErrValidation{Msg: "title is required"}
	}
	for _, c := range confidence {
		if c < 0 || c > 1 {
			return "", "", &ErrValidation{Msg: "confidence must be between 0 and 1"}
		}
	}
	if sourceType == "" {
		sourceType = DefaultSourceType
	}
	if status == "" {
		status = store.StatusActive
	}
	return sourceType, status, nil
}

func (s *Service) appendCreated(entityType, entityID, title string) error {
	return s.appendCreatedBy(entityType, entityID, title, "")
}

func (s *Service) appendCreatedBy(entityType, entityID, title, actor string) error {
	fields := map[string]string{"title": title}
	if strings.TrimSpace(actor) != "" {
		fields["actor"] = strings.TrimSpace(actor)
	}
	payload, _ := json.Marshal(fields)
	_, err := s.store.AppendEvent(store.Event{
		Type:        EventEntityCreated,
		EntityType:  entityType,
		EntityID:    entityID,
		PayloadJSON: string(payload),
	})
	return err
}

// CreateGoal persists a goal and appends entity.created.
func (s *Service) CreateGoal(ctx context.Context, in GoalInput) (store.Goal, error) {
	_ = ctx
	src, status, err := applyProvenance(in.Title, in.SourceType, in.Status, in.Confidence)
	if err != nil {
		return store.Goal{}, err
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	var g store.Goal
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		var err error
		g, err = stx.UpsertGoal(store.Goal{
			ID:             id,
			Title:          strings.TrimSpace(in.Title),
			Body:           in.Body,
			SourceType:     src,
			Confidence:     in.Confidence,
			Status:         status,
			LastVerifiedAt: in.LastVerifiedAt,
		})
		if err != nil {
			return err
		}
		if tx.afterCreateMutateHook != nil {
			if err := tx.afterCreateMutateHook(); err != nil {
				return err
			}
		}
		return tx.appendCreated(EntityGoal, g.ID, g.Title)
	})
	if err != nil {
		return store.Goal{}, err
	}
	return g, nil
}

// CreateDecision persists a decision and appends entity.created.
func (s *Service) CreateDecision(ctx context.Context, in DecisionInput) (store.Decision, error) {
	_ = ctx
	src, status, err := applyProvenance(in.Title, in.SourceType, in.Status, in.Confidence)
	if err != nil {
		return store.Decision{}, err
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	var d store.Decision
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		var err error
		d, err = stx.UpsertDecision(store.Decision{
			ID:             id,
			Title:          strings.TrimSpace(in.Title),
			Body:           in.Body,
			SourceType:     src,
			Confidence:     in.Confidence,
			Status:         status,
			LastVerifiedAt: in.LastVerifiedAt,
		})
		if err != nil {
			return err
		}
		if tx.afterCreateMutateHook != nil {
			if err := tx.afterCreateMutateHook(); err != nil {
				return err
			}
		}
		return tx.appendCreated(EntityDecision, d.ID, d.Title)
	})
	if err != nil {
		return store.Decision{}, err
	}
	return d, nil
}

// CreateAssumption persists an assumption and appends entity.created.
func (s *Service) CreateAssumption(ctx context.Context, in AssumptionInput) (store.Assumption, error) {
	_ = ctx
	src, status, err := applyProvenance(in.Title, in.SourceType, in.Status, in.Confidence)
	if err != nil {
		return store.Assumption{}, err
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	for i, did := range in.DecisionIDs {
		did = strings.TrimSpace(did)
		if did == "" {
			return store.Assumption{}, &ErrValidation{Msg: "decision id is required"}
		}
		resolved, err := s.resolve(EntityDecision, did)
		if err != nil {
			return store.Assumption{}, err
		}
		in.DecisionIDs[i] = resolved
	}
	for i, tid := range in.TaskIDs {
		tid = strings.TrimSpace(tid)
		if tid == "" {
			return store.Assumption{}, &ErrValidation{Msg: "task id is required"}
		}
		resolved, err := s.resolve(EntityTask, tid)
		if err != nil {
			return store.Assumption{}, err
		}
		in.TaskIDs[i] = resolved
	}
	var a store.Assumption
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		var err error
		a, err = stx.UpsertAssumption(store.Assumption{
			ID:             id,
			Title:          strings.TrimSpace(in.Title),
			Body:           in.Body,
			SourceType:     src,
			Confidence:     in.Confidence,
			Status:         status,
			LastVerifiedAt: in.LastVerifiedAt,
		})
		if err != nil {
			return err
		}
		for _, did := range in.DecisionIDs {
			if err := tx.insertTypedLink(EntityAssumption, a.ID, RelAssumptionSupportsDecision, EntityDecision, strings.TrimSpace(did)); err != nil {
				return err
			}
		}
		for _, tid := range in.TaskIDs {
			if err := tx.insertTypedLink(EntityAssumption, a.ID, RelAssumptionAffectsTask, EntityTask, strings.TrimSpace(tid)); err != nil {
				return err
			}
		}
		if tx.afterCreateMutateHook != nil {
			if err := tx.afterCreateMutateHook(); err != nil {
				return err
			}
		}
		return tx.appendCreated(EntityAssumption, a.ID, a.Title)
	})
	if err != nil {
		return store.Assumption{}, err
	}
	return a, nil
}

// CreateTask persists a task (default work_state PENDING) and appends entity.created.
func (s *Service) CreateTask(ctx context.Context, in TaskInput) (store.Task, error) {
	_ = ctx
	src, status, err := applyProvenance(in.Title, in.SourceType, in.Status, in.Confidence)
	if err != nil {
		return store.Task{}, err
	}
	ws := in.WorkState
	if ws == "" {
		ws = store.WorkStatePending
	}
	if in.GoalID != nil && strings.TrimSpace(*in.GoalID) != "" {
		goalID, err := s.resolve(EntityGoal, *in.GoalID)
		if err != nil {
			return store.Task{}, err
		}
		in.GoalID = &goalID
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	var t store.Task
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		var err error
		t, err = stx.UpsertTask(store.Task{
			ID:             id,
			GoalID:         in.GoalID,
			Title:          strings.TrimSpace(in.Title),
			Body:           in.Body,
			SourceType:     src,
			Confidence:     in.Confidence,
			Status:         status,
			WorkState:      ws,
			LastVerifiedAt: in.LastVerifiedAt,
		})
		if err != nil {
			return err
		}
		if tx.afterCreateMutateHook != nil {
			if err := tx.afterCreateMutateHook(); err != nil {
				return err
			}
		}
		return tx.appendCreatedBy(EntityTask, t.ID, t.Title, in.Actor)
	})
	if err != nil {
		return store.Task{}, err
	}
	return t, nil
}

// CreateDiscovery persists a discovery and appends entity.created.
func (s *Service) CreateDiscovery(ctx context.Context, in DiscoveryInput) (store.Discovery, error) {
	_ = ctx
	src, status, err := applyProvenance(in.Title, in.SourceType, in.Status, in.Confidence)
	if err != nil {
		return store.Discovery{}, err
	}
	sev, err := NormalizeSeverity(in.Severity)
	if err != nil {
		return store.Discovery{}, err
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	var d store.Discovery
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		var err error
		d, err = stx.UpsertDiscovery(store.Discovery{
			ID:             id,
			Title:          strings.TrimSpace(in.Title),
			Body:           in.Body,
			SourceType:     src,
			Confidence:     in.Confidence,
			Status:         status,
			Severity:       sev,
			LastVerifiedAt: in.LastVerifiedAt,
		})
		if err != nil {
			return err
		}
		if tx.afterCreateMutateHook != nil {
			if err := tx.afterCreateMutateHook(); err != nil {
				return err
			}
		}
		return tx.appendCreated(EntityDiscovery, d.ID, d.Title)
	})
	if err != nil {
		return store.Discovery{}, err
	}
	return d, nil
}

// SetDiscoverySeverity updates a discovery's severity (validated enum).
func (s *Service) SetDiscoverySeverity(ctx context.Context, discoveryID, severity string) error {
	_ = ctx
	if strings.TrimSpace(discoveryID) == "" {
		return &ErrValidation{Msg: "discoveryID is required"}
	}
	sev, err := NormalizeSeverity(severity)
	if err != nil {
		return err
	}
	discoveryID, err = s.resolve(EntityDiscovery, discoveryID)
	if err != nil {
		return err
	}
	d, err := s.store.GetDiscovery(discoveryID)
	if err != nil {
		return err
	}
	d.Severity = sev
	_, err = s.store.UpsertDiscovery(d)
	return err
}

// CreatePlanChange persists a plan_change and appends entity.created.
func (s *Service) CreatePlanChange(ctx context.Context, in PlanChangeInput) (store.PlanChange, error) {
	_ = ctx
	src, status, err := applyProvenance(in.Title, in.SourceType, in.Status, in.Confidence)
	if err != nil {
		return store.PlanChange{}, err
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	var p store.PlanChange
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		var err error
		p, err = stx.UpsertPlanChange(store.PlanChange{
			ID:             id,
			Title:          strings.TrimSpace(in.Title),
			Body:           in.Body,
			SourceType:     src,
			Confidence:     in.Confidence,
			Status:         status,
			LastVerifiedAt: in.LastVerifiedAt,
		})
		if err != nil {
			return err
		}
		if tx.afterCreateMutateHook != nil {
			if err := tx.afterCreateMutateHook(); err != nil {
				return err
			}
		}
		return tx.appendCreated(EntityPlanChange, p.ID, p.Title)
	})
	if err != nil {
		return store.PlanChange{}, err
	}
	return p, nil
}

// GetGoal / GetTask / GetDecision / GetDiscovery / GetAssumption / GetPlanChange thin wrappers.

func (s *Service) GetGoal(ctx context.Context, id string) (store.Goal, error) {
	_ = ctx
	resolved, err := s.resolve(EntityGoal, id)
	if err != nil {
		return store.Goal{}, err
	}
	return s.store.GetGoal(resolved)
}

func (s *Service) GetTask(ctx context.Context, id string) (store.Task, error) {
	_ = ctx
	resolved, err := s.resolve(EntityTask, id)
	if err != nil {
		return store.Task{}, err
	}
	return s.store.GetTask(resolved)
}

func (s *Service) GetDecision(ctx context.Context, id string) (store.Decision, error) {
	_ = ctx
	resolved, err := s.resolve(EntityDecision, id)
	if err != nil {
		return store.Decision{}, err
	}
	return s.store.GetDecision(resolved)
}

func (s *Service) GetAssumption(ctx context.Context, id string) (store.Assumption, error) {
	_ = ctx
	resolved, err := s.resolve(EntityAssumption, id)
	if err != nil {
		return store.Assumption{}, err
	}
	return s.store.GetAssumption(resolved)
}

func (s *Service) GetDiscovery(ctx context.Context, id string) (store.Discovery, error) {
	_ = ctx
	resolved, err := s.resolve(EntityDiscovery, id)
	if err != nil {
		return store.Discovery{}, err
	}
	return s.store.GetDiscovery(resolved)
}

func (s *Service) GetPlanChange(ctx context.Context, id string) (store.PlanChange, error) {
	_ = ctx
	resolved, err := s.resolve(EntityPlanChange, id)
	if err != nil {
		return store.PlanChange{}, err
	}
	return s.store.GetPlanChange(resolved)
}

// insertTypedLink records a typed entity link plus its linked event.
// Relocated from cognitive.go in Phase 3 (cognitive surface removed;
// assumption creation still links through here).
func (s *Service) insertTypedLink(fromType, fromID, rel, toType, toID string) error {
	meta := LinkMeta{}.withDefaults()
	if _, err := s.store.InsertLink(store.EntityLink{
		FromType:   fromType,
		FromID:     fromID,
		Rel:        rel,
		ToType:     toType,
		ToID:       toID,
		SourceType: meta.SourceType,
		Confidence: meta.Confidence,
	}); err != nil {
		return err
	}
	return s.appendLinked(fromType, fromID, rel, toType, toID, meta)
}
