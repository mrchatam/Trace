package domain

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"github.com/mrchatam/Trace/internal/store"
)

// Temporary bridge (strip stage B): helpers formerly in changes.go, still
// used by outcomes/regressions/improvements/coordinate (cut in B3).
// Delete this file with them.

var gitCommitOID = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

func normalizeGitCommit(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if !gitCommitOID.MatchString(s) {
		return "", &ErrValidation{Msg: "git_commit must be a hex OID (7-64 chars)"}
	}
	return strings.ToLower(s), nil
}

func failClosedMaxBytes(label, s string, max int) error {
	if len(s) > max {
		return &ErrValidation{Msg: label + " exceeds " + strconv.Itoa(max) + " bytes"}
	}
	return nil
}

type ChangePathInput struct {
	Path     string
	Status   string
	SymbolID string
}

type ExpectedEffectInput struct {
	Dimension  string
	Expected   string
	Confidence float64
	SourceType string
}

type ChangeInput struct {
	TaskID         string
	GitCommit      string
	ParentChangeID string
	Actor          string
	Reason         string
	Paths          []ChangePathInput
	Expected       []ExpectedEffectInput
	DecisionID     string
	SourceType     string
	Confidence     float64
}

type RecordActualEffectInput struct {
	Dimension        string
	Actual           string
	Comparison       string
	Confidence       float64
	EvidenceIDs      []string
	EmitDiscovery    bool
	DiscoveryTitle   string
	DiscoveryBody    string
	HypothesisID     string
	CreateHypothesis bool
	HypothesisTitle  string
	HypothesisBody   string
}

// CreateChange is bridge-only fixture support for dependents cut in B3/B4.
func (s *Service) CreateChange(ctx context.Context, in ChangeInput) (store.Change, error) {
	_ = ctx
	commit, err := normalizeGitCommit(in.GitCommit)
	if err != nil {
		return store.Change{}, err
	}
	status := store.ChangeStatusOpen
	if commit != "" {
		status = store.ChangeStatusRecorded
	}
	ch, err := s.store.UpsertChange(store.Change{
		TaskID: in.TaskID, GitCommit: commit, ParentChangeID: in.ParentChangeID,
		Actor: in.Actor, Reason: in.Reason, Status: status,
		SourceType: in.SourceType, Confidence: in.Confidence,
	})
	if err != nil {
		return store.Change{}, err
	}
	for _, p := range in.Paths {
		if _, err := s.store.InsertChangePath(store.ChangePath{
			ChangeID: ch.ID, Path: store.NormalizePath(p.Path), Status: p.Status, SymbolID: p.SymbolID,
		}); err != nil {
			return store.Change{}, err
		}
	}
	for _, e := range in.Expected {
		if _, err := s.store.UpsertEffect(store.Effect{
			ChangeID: ch.ID, Dimension: e.Dimension, Expected: e.Expected,
			Confidence: e.Confidence, SourceType: e.SourceType,
		}); err != nil {
			return store.Change{}, err
		}
	}
	return ch, nil
}

func (s *Service) RecordActualEffect(ctx context.Context, changeID string, in RecordActualEffectInput) (store.Effect, *store.Discovery, error) {
	_ = ctx
	effects, err := s.store.ListEffectsByChangeID(changeID)
	if err != nil {
		return store.Effect{}, nil, err
	}
	for _, e := range effects {
		if e.Dimension == in.Dimension {
			e.Actual = in.Actual
			e.Comparison = in.Comparison
			if in.Confidence != 0 {
				e.Confidence = in.Confidence
			}
			out, err := s.store.UpsertEffect(e)
			if err != nil {
				return out, nil, err
			}
			return out, nil, s.bridgeHypothesisLink(ctx, out.ID, in)
		}
	}
	out, err := s.store.UpsertEffect(store.Effect{
		ChangeID: changeID, Dimension: in.Dimension, Actual: in.Actual,
		Comparison: in.Comparison, Confidence: in.Confidence,
	})
	if err != nil {
		return out, nil, err
	}
	return out, nil, s.bridgeHypothesisLink(ctx, out.ID, in)
}

func (s *Service) RefreshChangePatterns(ctx context.Context) (int, error) {
	_ = ctx
	return 0, nil
}

func (s *Service) bridgeHypothesisLink(ctx context.Context, effectID string, in RecordActualEffectInput) error {
	hypID := in.HypothesisID
	if in.CreateHypothesis {
		h, err := s.CreateHypothesis(ctx, HypothesisInput{Title: in.HypothesisTitle, Body: in.HypothesisBody})
		if err != nil {
			return err
		}
		hypID = h.ID
	}
	if hypID == "" {
		return nil
	}
	_, _, err := s.store.InsertLinkOrIgnore(store.EntityLink{
		FromType: EntityHypothesis, FromID: hypID,
		ToType: EntityEffect, ToID: effectID, Rel: RelHypothesisExplainsEffect,
	})
	return err
}
