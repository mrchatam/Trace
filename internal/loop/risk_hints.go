package loop

import (
	"context"
	"fmt"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/store"
)

const (
	maxRiskHintsCap  = 4
	riskHintBlocking = "blocking_uncertainty"
)

type RiskHint struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Detail   string `json:"detail"`
}

type RiskHintsSection struct {
	Freshness string     `json:"freshness"`
	Items     []RiskHint `json:"items"`
}

func buildRiskHintsSection(ctx context.Context, dom *domain.Service, st *store.Store, taskID, freshness string) (RiskHintsSection, error) {
	empty := RiskHintsSection{Freshness: freshness, Items: []RiskHint{}}
	if dom == nil || st == nil || taskID == "" {
		return empty, nil
	}

	items := make([]RiskHint, 0, maxRiskHintsCap)

	blocking, err := dom.CountBlockingUncertainties(ctx, taskID)
	if err != nil {
		return RiskHintsSection{}, fmt.Errorf("risk hints: blocking count: %w", err)
	}
	if blocking > 0 {
		items = append(items, RiskHint{
			Code:     riskHintBlocking,
			Severity: "high",
			Detail:   fmt.Sprintf("%d blocking uncertaint(y/ies) open", blocking),
		})
	}

	if len(items) > maxRiskHintsCap {
		items = items[:maxRiskHintsCap]
	}
	return RiskHintsSection{Freshness: freshness, Items: items}, nil
}
