package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/store"
)

var allowedApplyWriteKeys = map[string]struct{}{
	"discoveries":   {},
	"plan_changes":  {},
	"spawned_tasks": {},
	"stop":          {},
	"uncertainties": {},
	"hypotheses":    {},
}

func validateWritesKeys(raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}
	var writes map[string]json.RawMessage
	if err := json.Unmarshal(raw, &writes); err != nil {
		return fmt.Errorf("loop apply: parse writes: %w", err)
	}
	for key := range writes {
		if _, ok := allowedApplyWriteKeys[key]; !ok {
			return fmt.Errorf("loop apply: unknown writes key %q", key)
		}
	}
	return nil
}

func applyCognitiveWrites(ctx context.Context, dom *domain.Service, st *store.Store, seed ApplySeed, w ApplyWrites) error {
	for _, u := range w.Uncertainties {
		if err := applyUncertainty(ctx, dom, seed, u); err != nil {
			return err
		}
	}
	for _, h := range w.Hypotheses {
		if err := applyHypothesis(ctx, dom, h); err != nil {
			return err
		}
	}
	return nil
}

func applyUncertainty(ctx context.Context, dom *domain.Service, seed ApplySeed, u ApplyUncertainty) error {
	status := strings.TrimSpace(u.Status)
	if status == store.UncertaintyStatusResolved {
		resolution := strings.TrimSpace(u.Body)
		if resolution == "" {
			resolution = strings.TrimSpace(u.Title)
		}
		if resolution == "" {
			return fmt.Errorf("loop apply: uncertainty %q resolve requires body or title as resolution", u.ID)
		}
		_, err := dom.ResolveUncertainty(ctx, u.ID, resolution)
		return err
	}
	taskID := strings.TrimSpace(u.TaskID)
	if taskID == "" && strings.TrimSpace(u.Severity) == store.UncertaintySeverityBlocking {
		taskID = seed.TaskID
	}
	_, err := dom.CreateUncertainty(ctx, domain.UncertaintyInput{
		ID:       u.ID,
		Title:    u.Title,
		Body:     u.Body,
		Severity: u.Severity,
		Status:   u.Status,
		Kind:     u.Kind,
		TaskID:   taskID,
		GoalID:   seed.GoalID,
	})
	return err
}

func applyHypothesis(ctx context.Context, dom *domain.Service, h ApplyHypothesis) error {
	_, err := dom.CreateHypothesis(ctx, domain.HypothesisInput{
		ID:            h.ID,
		Title:         h.Title,
		Body:          h.Body,
		EvidenceIDs:   h.EvidenceIDs,
		UncertaintyID: h.UncertaintyID,
	})
	return err
}
