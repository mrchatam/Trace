package domain

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/mrchatam/Trace/internal/store"
)

// ClaimInput creates a Claim (honesty path; create+link).
type ClaimInput struct {
	ID             string
	Title          string
	Body           string
	SourceType     string
	Confidence     float64
	Status         string
	LastVerifiedAt *string
}

// EvidenceInput creates Evidence (honesty path).
type EvidenceInput struct {
	ID             string
	Title          string
	Body           string
	SourceType     string
	Confidence     float64
	Status         string
	LastVerifiedAt *string
}

// CreateClaim persists a claim and appends entity.created.
func (s *Service) CreateClaim(ctx context.Context, in ClaimInput) (store.Claim, error) {
	_ = ctx
	src, status, err := applyProvenance(in.Title, in.SourceType, in.Status, in.Confidence)
	if err != nil {
		return store.Claim{}, err
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	var c store.Claim
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		var err error
		c, err = stx.UpsertClaim(store.Claim{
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
		return tx.appendCreated(EntityClaim, c.ID, c.Title)
	})
	if err != nil {
		return store.Claim{}, err
	}
	return c, nil
}

// CreateEvidence persists an evidence and appends entity.created.
func (s *Service) CreateEvidence(ctx context.Context, in EvidenceInput) (store.Evidence, error) {
	_ = ctx
	src, status, err := applyProvenance(in.Title, in.SourceType, in.Status, in.Confidence)
	if err != nil {
		return store.Evidence{}, err
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	var e store.Evidence
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		var err error
		e, err = stx.UpsertEvidence(store.Evidence{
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
		return tx.appendCreated(EntityEvidence, e.ID, e.Title)
	})
	if err != nil {
		return store.Evidence{}, err
	}
	return e, nil
}

// LinkClaimEvidence inserts entity_links rel=claim_has_evidence.
func (s *Service) LinkClaimEvidence(ctx context.Context, claimID, evidenceID string, meta LinkMeta) error {
	_ = ctx
	if claimID == "" || evidenceID == "" {
		return &ErrValidation{Msg: "claimID and evidenceID are required"}
	}
	var err error
	if claimID, err = s.resolve(EntityClaim, claimID); err != nil {
		return err
	}
	if evidenceID, err = s.resolve(EntityEvidence, evidenceID); err != nil {
		return err
	}
	meta = meta.withDefaults()
	return s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		if _, err := stx.InsertLink(store.EntityLink{
			FromType:   EntityClaim,
			FromID:     claimID,
			Rel:        RelClaimHasEvidence,
			ToType:     EntityEvidence,
			ToID:       evidenceID,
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
		return tx.appendLinked(EntityClaim, claimID, RelClaimHasEvidence, EntityEvidence, evidenceID, meta)
	})
}

// GetClaim / GetEvidence thin wrappers.

func (s *Service) GetClaim(ctx context.Context, id string) (store.Claim, error) {
	_ = ctx
	resolved, err := s.resolve(EntityClaim, id)
	if err != nil {
		return store.Claim{}, err
	}
	return s.store.GetClaim(resolved)
}

func (s *Service) GetEvidence(ctx context.Context, id string) (store.Evidence, error) {
	_ = ctx
	resolved, err := s.resolve(EntityEvidence, id)
	if err != nil {
		return store.Evidence{}, err
	}
	return s.store.GetEvidence(resolved)
}
