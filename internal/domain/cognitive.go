package domain

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/mrchatam/Trace/internal/store"
)

// InvalidateAssumptionInput is the cognitive invalidation path (no DELETE).
type InvalidateAssumptionInput struct {
	Status         string // required STALE | SUPERSEDED
	Reason         string // required non-empty
	SupersededBy   string // optional assumption id when SUPERSEDED
	EmitDiscovery  bool
	DiscoveryTitle string
	DiscoveryBody  string
	TaskIDs        []string // optional RelDiscoveryMentionsTask when discovery emitted
}

// ReconsiderationInput records an append-only decision reconsideration.
type ReconsiderationInput struct {
	Trigger      string
	Status       string // empty → FIRED
	Reason       string
	RelatedType  string
	RelatedID    string
	ReconsiderAt string // empty → now
}

func normalizeReconsiderTrigger(trigger string) (string, error) {
	t := strings.TrimSpace(trigger)
	switch t {
	case store.ReconsiderTriggerContradictedEffect, store.ReconsiderTriggerNewEvidence, store.ReconsiderTriggerInvalidatedAssumption:
		return t, nil
	default:
		return "", &ErrValidation{Msg: "reconsideration trigger must be contradicted_effect, new_evidence, or invalidated_assumption"}
	}
}

func normalizeReconsiderStatus(status string) (string, error) {
	s := strings.TrimSpace(status)
	if s == "" {
		return store.ReconsiderStatusFired, nil
	}
	switch s {
	case store.ReconsiderStatusOpen, store.ReconsiderStatusFired:
		return s, nil
	default:
		return "", &ErrValidation{Msg: "reconsideration status must be OPEN or FIRED"}
	}
}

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

func (s *Service) appendNamed(eventType, entityType, entityID string, payload map[string]string) error {
	raw, _ := json.Marshal(payload)
	_, err := s.store.AppendEvent(store.Event{
		Type:        eventType,
		EntityType:  entityType,
		EntityID:    entityID,
		PayloadJSON: string(raw),
	})
	return err
}

// InvalidateAssumption sets STALE or SUPERSEDED on the existing row (no DELETE).
func (s *Service) InvalidateAssumption(ctx context.Context, assumptionID string, in InvalidateAssumptionInput) (store.Assumption, *store.Discovery, error) {
	assumptionID = strings.TrimSpace(assumptionID)
	if assumptionID == "" {
		return store.Assumption{}, nil, &ErrValidation{Msg: "assumptionID is required"}
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		return store.Assumption{}, nil, &ErrValidation{Msg: "reason is required"}
	}
	target := strings.ToUpper(strings.TrimSpace(in.Status))
	if target != store.StatusStale && target != store.StatusSuperseded {
		return store.Assumption{}, nil, &ErrValidation{Msg: "status must be STALE or SUPERSEDED"}
	}

	assumptionID, err := s.resolve(EntityAssumption, assumptionID)
	if err != nil {
		return store.Assumption{}, nil, err
	}
	a, err := s.store.GetAssumption(assumptionID)
	if err != nil {
		return store.Assumption{}, nil, err
	}
	switch a.Status {
	case store.StatusActive:
		// ACTIVE → STALE or SUPERSEDED
	case store.StatusStale:
		if target != store.StatusSuperseded {
			return store.Assumption{}, nil, &ErrValidation{Msg: "STALE assumption may only move to SUPERSEDED"}
		}
	case store.StatusSuperseded:
		return store.Assumption{}, nil, &ErrValidation{Msg: "SUPERSEDED assumption is terminal"}
	default:
		return store.Assumption{}, nil, &ErrValidation{Msg: "assumption status cannot be invalidated"}
	}

	supersededBy := strings.TrimSpace(in.SupersededBy)
	if supersededBy != "" {
		if target != store.StatusSuperseded {
			return store.Assumption{}, nil, &ErrValidation{Msg: "SupersededBy is only valid when status is SUPERSEDED"}
		}
		supersededBy, err = s.resolve(EntityAssumption, supersededBy)
		if err != nil {
			return store.Assumption{}, nil, err
		}
	}

	if in.EmitDiscovery && strings.TrimSpace(in.DiscoveryTitle) == "" {
		return store.Assumption{}, nil, &ErrValidation{Msg: "DiscoveryTitle is required when EmitDiscovery"}
	}

	a.Status = target
	out, err := s.store.UpsertAssumption(a)
	if err != nil {
		return store.Assumption{}, nil, err
	}
	payload := map[string]string{
		"reason": reason,
		"status": out.Status,
	}
	if supersededBy != "" {
		payload["superseded_by"] = supersededBy
	}
	if err := s.appendNamed(EventAssumptionInvalidated, EntityAssumption, out.ID, payload); err != nil {
		return store.Assumption{}, nil, err
	}

	links, err := s.store.ListLinksFrom(EntityAssumption, out.ID)
	if err != nil {
		return store.Assumption{}, nil, err
	}
	for _, l := range links {
		if l.Rel != RelAssumptionSupportsDecision || l.ToType != EntityDecision {
			continue
		}
		if _, err := s.AddImpactFinding(ctx, l.ToID, ImpactFindingInput{
			ImpactClass: ImpactClassCaution,
			Uncertainty: UncertaintyUNKNOWN,
			Kind:        FindingKindInvalidatedAssumption,
			Body:        reason,
			RelatedType: EntityAssumption,
			RelatedID:   out.ID,
		}); err != nil {
			return store.Assumption{}, nil, err
		}
		if _, err := s.RecordDecisionReconsideration(ctx, l.ToID, ReconsiderationInput{
			Trigger:     store.ReconsiderTriggerInvalidatedAssumption,
			Status:      store.ReconsiderStatusFired,
			Reason:      reason,
			RelatedType: EntityAssumption,
			RelatedID:   out.ID,
		}); err != nil {
			return store.Assumption{}, nil, err
		}
	}

	var disc *store.Discovery
	if in.EmitDiscovery {
		d, err := s.CreateDiscovery(ctx, DiscoveryInput{
			Title:    strings.TrimSpace(in.DiscoveryTitle),
			Body:     in.DiscoveryBody,
			Severity: SeverityPlanAffecting,
		})
		if err != nil {
			return store.Assumption{}, nil, err
		}
		if err := s.insertTypedLink(EntityDiscovery, d.ID, RelDiscoveryInvalidatesAssumption, EntityAssumption, out.ID); err != nil {
			return store.Assumption{}, nil, err
		}
		for _, tid := range in.TaskIDs {
			tid = strings.TrimSpace(tid)
			if tid == "" {
				continue
			}
			if err := s.LinkDiscoveryMentionsTask(ctx, d.ID, tid, LinkMeta{}); err != nil {
				return store.Assumption{}, nil, err
			}
		}
		disc = &d
	}
	return out, disc, nil
}

// RecordDecisionReconsideration appends a reconsideration child row. Does not delete Decision or alternatives.
func (s *Service) RecordDecisionReconsideration(ctx context.Context, decisionID string, in ReconsiderationInput) (store.DecisionReconsideration, error) {
	_ = ctx
	decisionID = strings.TrimSpace(decisionID)
	if decisionID == "" {
		return store.DecisionReconsideration{}, &ErrValidation{Msg: "decisionID is required"}
	}
	trigger, err := normalizeReconsiderTrigger(in.Trigger)
	if err != nil {
		return store.DecisionReconsideration{}, err
	}
	status, err := normalizeReconsiderStatus(in.Status)
	if err != nil {
		return store.DecisionReconsideration{}, err
	}
	decisionID, err = s.resolve(EntityDecision, decisionID)
	if err != nil {
		return store.DecisionReconsideration{}, err
	}
	relatedType, relatedID := strings.TrimSpace(in.RelatedType), strings.TrimSpace(in.RelatedID)
	if relatedType != "" && relatedID != "" {
		relatedType, relatedID, err = s.resolveEntityRefIfKnown(relatedType, relatedID)
		if err != nil {
			return store.DecisionReconsideration{}, err
		}
	}
	row, err := s.store.InsertDecisionReconsideration(store.DecisionReconsideration{
		DecisionID:   decisionID,
		Trigger:      trigger,
		Status:       status,
		Reason:       in.Reason,
		RelatedType:  relatedType,
		RelatedID:    relatedID,
		ReconsiderAt: strings.TrimSpace(in.ReconsiderAt),
	})
	if err != nil {
		return store.DecisionReconsideration{}, err
	}
	if err := s.appendNamed(EventDecisionReconsider, EntityDecision, decisionID, map[string]string{
		"trigger":       row.Trigger,
		"status":        row.Status,
		"reason":        row.Reason,
		"related_type":  row.RelatedType,
		"related_id":    row.RelatedID,
		"reconsider_at": row.ReconsiderAt,
	}); err != nil {
		return store.DecisionReconsideration{}, err
	}
	return row, nil
}
