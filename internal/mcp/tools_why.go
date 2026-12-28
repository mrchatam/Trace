package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/retrieval"
	"github.com/mrchatam/Trace/internal/store"
)

// WhyInput: trace_why actions why|impact|stale|search (Phase 4:
// impact report, staleness and decisions-first search folded in;
// finding/alternative/walk stay CLI-only).
type WhyInput struct {
	Project    string  `json:"project,omitempty" jsonschema:"project root override"`
	Action     string  `json:"action,omitempty" jsonschema:"why|impact|stale|search (default why)"`
	EntityType string  `json:"entity_type,omitempty" jsonschema:"entity type (why)"`
	ID         string  `json:"id,omitempty" jsonschema:"entity/decision ref (why|impact)"`
	Query      string  `json:"query,omitempty" jsonschema:"FTS query (search)"`
	Limit      float64 `json:"limit,omitempty" jsonschema:"max hits (search; default 32, cap 64)"`
	Matcher    string  `json:"matcher,omitempty" jsonschema:"and|ops (search)"`
	Kind       string  `json:"kind,omitempty" jsonschema:"all|decision|task|symbol (search)"`
}

func (s *Server) toolWhy(ctx context.Context, _ *sdkmcp.CallToolRequest, in WhyInput) (*sdkmcp.CallToolResult, any, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "why"
	}
	switch action {
	case "why":
		return s.whyEntity(ctx, in)
	case "impact":
		return s.whyImpact(ctx, in)
	case "stale":
		return s.whyStale(ctx, in)
	case "search":
		return s.whySearch(ctx, in)
	default:
		return nil, nil, fmt.Errorf("trace_why: action %q must be %s", in.Action, join(whyActions))
	}
}

func (s *Server) whyEntity(ctx context.Context, in WhyInput) (*sdkmcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.EntityType) == "" || strings.TrimSpace(in.ID) == "" {
		return nil, nil, fmt.Errorf("trace_why: entity_type and id are required for action=why")
	}
	abs, st, err := s.openStoreReadOnly(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	eng := retrieval.New(st)
	if repo, rerr := tryOpenGit(abs, st); rerr == nil {
		defer repo.Close()
		eng = eng.WithVCS(repo)
	}
	res, err := eng.Why(ctx, in.EntityType, in.ID)
	if err != nil {
		return nil, nil, wrapToolErr("trace_why", err)
	}
	impact, err := domain.New(st).ImpactSummariesForWhySeed(ctx, res.SeedType, res.SeedID)
	if err != nil {
		return nil, nil, wrapToolErr("trace_why", err)
	}
	out := struct {
		retrieval.WhyResult
		Impact []domain.DecisionImpact `json:"impact,omitempty"`
	}{WhyResult: res, Impact: impact}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, nil, fmt.Errorf("trace_why: encode: %w", err)
	}
	return textResult(string(b)), nil, nil
}

func (s *Server) whyImpact(ctx context.Context, in WhyInput) (*sdkmcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.ID) == "" {
		return nil, nil, fmt.Errorf("trace_why: id (decision ref) is required for action=impact")
	}
	_, st, err := s.openStoreReadOnly(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	rep, err := domain.New(st).ImpactReport(ctx, in.ID)
	if err != nil {
		return nil, nil, wrapToolErr("trace_why", err)
	}
	return marshalOut(map[string]any{
		"ok": true, "decision_id": rep.Decision.ID, "short_id": rep.Decision.ShortID,
		"decided_by": rep.Decision.DecidedBy, "decided_by_model": rep.Decision.DecidedByModel,
		"confidence": rep.Decision.Confidence, "affected_task_ids": rep.AffectedTaskIDs,
		"findings": rep.Findings, "alternatives": rep.Alternatives,
		"overall_class": rep.OverallClass, "overall_uncertainty": rep.OverallUncertainty,
		"has_unknown": rep.HasUnknown, "incomplete": rep.Incomplete,
		"declared_applies_to": rep.DeclaredAppliesTo,
		"observed_files":      rep.ObservedFiles, "observed_count": rep.ObservedCount,
	})
}

func (s *Server) whyStale(ctx context.Context, in WhyInput) (*sdkmcp.CallToolResult, any, error) {
	abs, st, err := s.openStoreReadOnly(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	rep, err := domain.New(st).Staleness(ctx, domain.StaleOptions{Root: abs})
	if err != nil {
		return nil, nil, wrapToolErr("trace_why", err)
	}
	return marshalOut(map[string]any{"ok": true, "stale": rep})
}

type searchResponse struct {
	OK        bool            `json:"ok"`
	Hits      []retrieval.Hit `json:"hits"`
	Count     int             `json:"count"`
	Limit     int             `json:"limit"`
	Matcher   string          `json:"matcher"`
	Kind      string          `json:"kind"`
	QueryNote string          `json:"query_note,omitempty"`
}

const searchOperatorsNotice = "query contains FTS operators (AND/OR/NOT/NEAR/*); under matcher=and they are AND-joined as search terms — pass matcher=ops to use them as FTS5 operators"

func searchEffectiveLimit(requested float64) int {
	limit := int(requested)
	if limit <= 0 {
		limit = 32
	}
	if limit > 64 {
		limit = 64
	}
	return limit
}

func (s *Server) whySearch(ctx context.Context, in WhyInput) (*sdkmcp.CallToolResult, any, error) {
	matcher, err := store.ParseMatchMode(in.Matcher)
	if err != nil {
		return nil, nil, fmt.Errorf("trace_why: %w", err)
	}
	kind, err := retrieval.ParseSearchKind(in.Kind)
	if err != nil {
		return nil, nil, fmt.Errorf("trace_why: %w", err)
	}
	_, st, err := s.openStoreReadOnly(in.Project)
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	limit := searchEffectiveLimit(in.Limit)
	resp := searchResponse{OK: true, Hits: []retrieval.Hit{}, Limit: limit, Matcher: matcher.String(), Kind: kind}
	if query := strings.TrimSpace(in.Query); query != "" {
		hits, compiled, err := retrieval.New(st).SearchWithQuery(ctx, query, retrieval.SearchOptions{
			Limit: limit, Matcher: matcher, Kind: kind,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("trace_why: %w", err)
		}
		if hits == nil {
			hits = []retrieval.Hit{}
		}
		resp.Hits = hits
		resp.Count = len(hits)
		resp.QueryNote = searchQueryNote(matcher, compiled)
	}
	return marshalOut(resp)
}

func searchQueryNote(matcher store.MatchMode, compiled store.FTSQuery) string {
	if compiled.Fallback != "" {
		return compiled.Fallback
	}
	if compiled.SawOperator && matcher != store.MatchOps {
		return searchOperatorsNotice
	}
	return ""
}
