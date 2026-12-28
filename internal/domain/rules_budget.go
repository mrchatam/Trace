package domain

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mrchatam/Trace/internal/store"
)

// Rules packet relevance budgeting (#28-31): when a packet must fit a
// context budget, trim the least relevant governing rules — never
// silently, and never the core. Layer-0, user-authority and
// needs_review rules are always kept, even when they alone exceed the
// budget (the packet then reports sufficiency=over_budget_core so the
// caller knows the budget, not the rules, is the problem). Every
// dropped rule is explained in dropped[] with its relevance score and
// breakdown. No budget (the default, and what gate/compiler use) means
// the full packet, unchanged.

// ScoreBreakdown is the auditable relevance score of one rule in a
// budgeted packet. Components sum to Total.
type ScoreBreakdown struct {
	Layer       float64 `json:"layer"`
	Authority   float64 `json:"authority"`
	Scope       float64 `json:"scope_specificity"`
	Observed    float64 `json:"observed_affects"`
	Recency     float64 `json:"recency"`
	NeedsReview float64 `json:"needs_review,omitempty"`
	Total       float64 `json:"total"`
}

// DroppedRule explains one rule trimmed by the budget.
type DroppedRule struct {
	ID              string         `json:"id"`
	ShortID         string         `json:"short_id,omitempty"`
	Title           string         `json:"title"`
	Layer           int            `json:"layer"`
	ChangeAuthority string         `json:"change_authority"`
	Score           float64        `json:"score"`
	ScoreBreakdown  ScoreBreakdown `json:"score_breakdown"`
	EstimatedChars  int            `json:"estimated_chars"`
	EstimatedTokens int            `json:"estimated_tokens_approx"`
	Reason          string         `json:"reason"`
}

// Sufficiency signals for a budgeted packet.
const (
	SufficiencyFull           = "full"             // nothing dropped
	SufficiencySufficient     = "sufficient"       // only low-relevance rules dropped
	SufficiencyPartial        = "partial"          // a relevant rule was dropped; widen budget if possible
	SufficiencyOverBudgetCore = "over_budget_core" // always-keep core alone exceeds budget
)

// approxTokens converts chars to a rough token estimate (~4 chars/token).
func approxTokens(chars int) int {
	return (chars + 3) / 4
}

// ruleCostChars estimates the rendered size of one rule in a packet.
func ruleCostChars(v DecisionView) int {
	n := 48 // label/layer/authority/rule/why scaffolding
	for _, s := range []string{v.ShortID, v.Title, v.Rule, v.Why, v.ChangeAuthority} {
		n += utf8.RuneCountInString(s)
	}
	for _, p := range v.AppliesTo {
		n += utf8.RuneCountInString(p) + 2
	}
	return n
}

// scopeSpecificityScore rates how specifically a rule's applies_to
// targets the queried path: exact path > deep literal prefix >
// shallow glob > **. Rules governing only via ancestry/constrains
// (scope does not match the path) score low but non-zero.
func scopeSpecificityScore(patterns []string, path string) float64 {
	if path == "" {
		// Task-scoped packet: no path to be specific about.
		if len(patterns) == 0 {
			return 4
		}
		return 8
	}
	best := -1.0
	for _, p := range patterns {
		if !store.MatchPathGlob(p, path) {
			continue
		}
		// Scope specificity is weighted to rival layer: within the
		// hook budget, a path-specific rule for the file being
		// edited must beat a broad same-authority rule (benchmark
		// v2 packet omitted idempotency/pagination rules for api
		// paths while broad rules filled the budget). Always-keep
		// core (layer 0/user/needs_review) is unaffected.
		var score float64
		switch {
		case p == path:
			score = 30
		case p == "**" || p == "*":
			score = 2
		default:
			literal := 0
			segs := strings.Split(p, "/")
			for _, seg := range segs {
				if strings.ContainsAny(seg, "*?") {
					break
				}
				literal++
			}
			score = 10 + 4*float64(literal)
			// A partly-literal filename glob (signup*) is more
			// specific than a bare ** tail.
			if last := segs[len(segs)-1]; strings.ContainsAny(last, "*?") &&
				len(strings.Trim(last, "*?")) > 0 {
				score += 4
			}
			if score > 27 {
				score = 27
			}
		}
		if score > best {
			best = score
		}
	}
	if best >= 0 {
		return best
	}
	if len(patterns) == 0 {
		return 3 // inherited from an ancestor, no own scope
	}
	return 4 // constraining/inherited; its scope is elsewhere
}

// observedScore rates observed-affects evidence: this exact path was
// touched under the rule (strongest), else breadth/touches of files
// actually touched under it.
func observedScore(obs []store.DecisionObservedFile, path string) float64 {
	if len(obs) == 0 {
		return 0
	}
	touches := 0
	for _, o := range obs {
		touches += o.TouchCount
		if path != "" && o.Path == path {
			return 15
		}
	}
	score := 2*float64(len(obs)) + math.Min(4, float64(touches))
	if score > 10 {
		score = 10
	}
	return score
}

// recencyScore decays with age relative to the newest rule in the
// packet (deterministic; not wall-clock now): newest 10, ~90 days
// older 5, ~270 days older 2.5.
func recencyScore(createdAt string, newest time.Time) float64 {
	t, err := time.Parse(time.RFC3339Nano, createdAt)
	if err != nil || newest.IsZero() {
		return 5 // unknown age: neutral, never punish on missing data
	}
	ageDays := newest.Sub(t).Hours() / 24
	if ageDays < 0 {
		ageDays = 0
	}
	return 10 / (1 + ageDays/90)
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }

// scoreRule computes the relevance breakdown for one governing rule.
func scoreRule(v DecisionView, path string, obs []store.DecisionObservedFile, newest time.Time) ScoreBreakdown {
	b := ScoreBreakdown{}
	b.Layer = math.Max(0, 30-6*float64(v.Layer))
	switch v.ChangeAuthority {
	case store.AuthorityUser:
		b.Authority = 25
	case store.AuthorityAgent:
		b.Authority = 10
	default: // provisional
		b.Authority = 2
	}
	b.Scope = scopeSpecificityScore(v.AppliesTo, path)
	b.Observed = observedScore(obs, path)
	b.Recency = recencyScore(v.CreatedAt, newest)
	if v.NeedsReview {
		b.NeedsReview = 15
	}
	b.Layer, b.Scope, b.Observed, b.Recency = round2(b.Layer), round2(b.Scope), round2(b.Observed), round2(b.Recency)
	b.Total = round2(b.Layer + b.Authority + b.Scope + b.Observed + b.Recency + b.NeedsReview)
	return b
}

// alwaysKeep: core rules are never trimmed.
func alwaysKeep(v DecisionView) bool {
	return v.Layer == 0 || v.ChangeAuthority == store.AuthorityUser || v.NeedsReview
}

// applyRulesBudget trims res.Rules to budgetChars (estimated chars),
// filling dropped[]/sufficiency/estimates. Kept rules stay in
// ancestors-first packet order; selection is by relevance score.
func (s *Service) applyRulesBudget(res *RulesResult, budgetChars int) error {
	res.BudgetChars = budgetChars
	res.TotalRules = len(res.Rules)
	allObs, err := s.store.ListAllDecisionObservedFiles()
	if err != nil {
		return err
	}
	obsBy := map[string][]store.DecisionObservedFile{}
	for _, o := range allObs {
		obsBy[o.DecisionID] = append(obsBy[o.DecisionID], o)
	}
	var newest time.Time
	for _, v := range res.Rules {
		if t, err := time.Parse(time.RFC3339Nano, v.CreatedAt); err == nil && t.After(newest) {
			newest = t
		}
	}
	type candidate struct {
		view  DecisionView
		score ScoreBreakdown
		cost  int
		keep  bool
	}
	cands := make([]*candidate, 0, len(res.Rules))
	totalChars, coreChars := 0, 0
	for _, v := range res.Rules {
		c := &candidate{view: v, score: scoreRule(v, res.Path, obsBy[v.ID], newest), cost: ruleCostChars(v)}
		c.view.RelevanceScore = c.score.Total
		bd := c.score
		c.view.ScoreBreakdown = &bd
		totalChars += c.cost
		if alwaysKeep(v) {
			c.keep = true
			coreChars += c.cost
		}
		cands = append(cands, c)
	}
	res.TotalEstimatedChars = totalChars

	remaining := budgetChars - coreChars
	optional := []*candidate{}
	for _, c := range cands {
		if !c.keep {
			optional = append(optional, c)
		}
	}
	sort.Slice(optional, func(i, j int) bool {
		if optional[i].score.Total != optional[j].score.Total {
			return optional[i].score.Total > optional[j].score.Total
		}
		if optional[i].cost != optional[j].cost {
			return optional[i].cost < optional[j].cost
		}
		return optional[i].view.ID < optional[j].view.ID
	})
	keptChars := coreChars
	for _, c := range optional {
		if c.cost <= remaining {
			c.keep = true
			remaining -= c.cost
			keptChars += c.cost
		}
	}
	res.Rules = []DecisionView{}
	res.Dropped = []DroppedRule{}
	maxDroppedScore := 0.0
	for _, c := range cands { // original ancestors-first order
		if c.keep {
			res.Rules = append(res.Rules, c.view)
			continue
		}
		if c.score.Total > maxDroppedScore {
			maxDroppedScore = c.score.Total
		}
		res.Dropped = append(res.Dropped, DroppedRule{
			ID: c.view.ID, ShortID: c.view.ShortID, Title: c.view.Title,
			Layer: c.view.Layer, ChangeAuthority: c.view.ChangeAuthority,
			Score: c.score.Total, ScoreBreakdown: c.score,
			EstimatedChars: c.cost, EstimatedTokens: approxTokens(c.cost),
			Reason: fmt.Sprintf("budget %d chars (~%d tokens): relevance score %.2f did not fit after always-keep core and higher-scored rules; fetch the full packet (no --budget) before relying on its absence",
				budgetChars, approxTokens(budgetChars), c.score.Total),
		})
	}
	res.EstimatedChars = keptChars
	res.EstimatedTokens = approxTokens(keptChars)
	switch {
	case coreChars > budgetChars:
		res.Sufficiency = SufficiencyOverBudgetCore
		res.SufficiencyDetail = fmt.Sprintf("always-keep core (layer 0 / user-authority / needs_review) alone is ~%d chars, over the %d-char budget; core was kept anyway — raise the budget", coreChars, budgetChars)
	case len(res.Dropped) == 0:
		res.Sufficiency = SufficiencyFull
		res.SufficiencyDetail = fmt.Sprintf("all %d governing rules fit the %d-char budget (~%d chars used)", res.TotalRules, budgetChars, keptChars)
	case maxDroppedScore >= 50:
		res.Sufficiency = SufficiencyPartial
		res.SufficiencyDetail = fmt.Sprintf("%d of %d rules dropped, including relevance score %.2f; packet is partial — widen the budget or fetch unbudgeted before editing", len(res.Dropped), res.TotalRules, maxDroppedScore)
	default:
		res.Sufficiency = SufficiencySufficient
		res.SufficiencyDetail = fmt.Sprintf("%d of %d low-relevance rules dropped (max dropped score %.2f); core and path-specific rules kept", len(res.Dropped), res.TotalRules, maxDroppedScore)
	}
	return nil
}
