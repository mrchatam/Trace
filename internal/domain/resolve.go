package domain

import (
	"context"
	"errors"
	"strings"

	"github.com/mrchatam/Trace/internal/store"
)

// Reference resolution: every id-accepting domain entry point resolves
// its refs here so CLI and MCP inherit the same behavior. A ref may be
// a short id (D3/T2/G1), a UUID, an unambiguous UUID prefix of at
// least 6 chars, or an exact title. Ambiguous refs error with the
// candidate list; unknown refs error clearly. See store.ResolveRef.

// ResolveRef resolves ref for kind to the row's UUID.
func (s *Service) ResolveRef(ctx context.Context, kind, ref string) (string, error) {
	_ = ctx
	return s.store.ResolveRef(kind, ref)
}

// resolve is ResolveRef for a required ref (callers check emptiness
// first when empty has its own validation message).
func (s *Service) resolve(kind, ref string) (string, error) {
	return s.store.ResolveRef(kind, strings.TrimSpace(ref))
}

// resolveOptional resolves ref when non-empty; empty stays empty.
func (s *Service) resolveOptional(kind, ref string) (string, error) {
	if strings.TrimSpace(ref) == "" {
		return "", nil
	}
	return s.resolve(kind, ref)
}

// resolveAny resolves a ref whose kind is one of kinds (link from-sides).
func (s *Service) resolveAny(kinds []string, ref string) (string, string, error) {
	return s.store.ResolveRefAny(kinds, ref)
}

// resolveIfKnown resolves ref when it names a row of kind; unknown refs
// pass through verbatim (free-form labels such as transition evidence
// ids, which are payload, not authority). Ambiguity still errors.
func (s *Service) resolveIfKnown(kind, ref string) (string, error) {
	id, err := s.resolve(kind, ref)
	if err == nil {
		return id, nil
	}
	if errors.Is(err, store.ErrNotFound) {
		return ref, nil
	}
	return "", err
}

// resolveEntityRef resolves entityID when entityType is a known kind;
// free-form recorder types (session, …) pass through verbatim.
func (s *Service) resolveEntityRef(entityType, entityID string) (string, string, error) {
	canon := store.NormalizeRefKind(entityType)
	if canon == "" {
		return entityType, entityID, nil
	}
	id, err := s.resolve(canon, entityID)
	if err != nil {
		return "", "", err
	}
	return canon, id, nil
}

// resolveEntityRefIfKnown is resolveEntityRef for optional related
// pointers: known refs resolve, free-form labels pass through.
func (s *Service) resolveEntityRefIfKnown(entityType, entityID string) (string, string, error) {
	canon := store.NormalizeRefKind(entityType)
	if canon == "" {
		return entityType, entityID, nil
	}
	id, err := s.resolveIfKnown(canon, entityID)
	if err != nil {
		return "", "", err
	}
	return canon, id, nil
}
