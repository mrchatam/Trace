package domain

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/mrchatam/Trace/internal/store"
)

// Rescope (benchmark point 8): change a decision's applies_to
// scopes in place, preserving rule, rationale (why/body), authority,
// layer, parent, lifecycle and needs_review. A package rename
// (benchmark v2 S7) previously forced one supersession per scoped
// decision, overwriting each rationale with mechanical-rescope text.
// Rescope is curation like relayer: audited (decision.rescoped with
// old/new scopes + why), authority-checked like supersede — a
// user-authority decision rescopes only by the user (signed when
// identity is enforced; claim mode: --by user). It never changes
// what the rule says, only where it governs.

// RescopeResult is one rescoped decision with its scope delta.
type RescopeResult struct {
	Decision  DecisionView `json:"decision"`
	OldScopes []string     `json:"old_scopes,omitempty"`
	NewScopes []string     `json:"new_scopes,omitempty"`
}

func normalizeScopes(scopes []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, sc := range scopes {
		sc = strings.TrimSpace(sc)
		if sc == "" || seen[sc] {
			continue
		}
		seen[sc] = true
		out = append(out, sc)
	}
	sort.Strings(out)
	return out
}

func sameScopes(a, b []string) bool {
	a, b = normalizeScopes(a), normalizeScopes(b)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// guardRescopeAuthority: user-authority decisions rescope only by
// the user actor (proof when identity enforced). The signed action
// binds the NEW scopes, so a signature cannot be replayed onto a
// different rescope.
func (s *Service) guardRescopeAuthority(ctx context.Context, d store.Decision, newScopes []string, actor, why string) error {
	if d.ChangeAuthority != store.AuthorityUser {
		return nil
	}
	if !IsUserActor(actor) {
		return &ErrAuthority{DecisionID: d.ID, Authority: d.ChangeAuthority, Actor: actor,
			Msg: fmt.Sprintf("rescope: decision %s (%s) has change_authority=user; actor %q may not move its scopes — the user rescopes it, or propose a change", shortLabel(d), d.Title, actor)}
	}
	action, err := s.userActionFor("rescope", actor, d, why)
	if err != nil {
		return err
	}
	action.AppliesTo = newScopes
	action.Extra = "applies_to=" + strings.Join(newScopes, ",")
	return s.requireUserProof(ctx, action, proofFrom(ctx, ""))
}

func (s *Service) rescopeOne(stx *store.Store, d store.Decision, oldScopes, newScopes []string, actor, why string) error {
	if err := stx.SetDecisionScopes(d.ID, newScopes); err != nil {
		return err
	}
	return s.withStore(stx).appendDecisionEvent(EventDecisionRescoped, d, actor, map[string]any{
		"why": why, "old_applies_to": oldScopes, "new_applies_to": newScopes,
	})
}

func liveForRescope(d store.Decision) error {
	if d.Lifecycle == store.LifecycleSuperseded || d.Lifecycle == store.LifecycleRejected || d.Lifecycle == store.LifecycleRetired {
		return &ErrValidation{Msg: fmt.Sprintf("rescope: decision %s is %s; only live decisions move scopes", shortLabel(d), d.Lifecycle)}
	}
	return nil
}

// RescopeDecision replaces one decision's applies_to scopes.
func (s *Service) RescopeDecision(ctx context.Context, ref string, appliesTo []string, actor, why string) (RescopeResult, error) {
	if strings.TrimSpace(why) == "" {
		return RescopeResult{}, &ErrValidation{Msg: "rescope: --why is required (the move must be auditable)"}
	}
	newScopes := normalizeScopes(appliesTo)
	if len(newScopes) == 0 {
		return RescopeResult{}, &ErrValidation{Msg: "rescope: at least one --applies-to glob is required (clearing scopes would silently orphan governance; retire the decision instead)"}
	}
	id, err := s.resolve(EntityDecision, ref)
	if err != nil {
		return RescopeResult{}, err
	}
	d, err := s.store.GetDecision(id)
	if err != nil {
		return RescopeResult{}, err
	}
	if err := liveForRescope(d); err != nil {
		return RescopeResult{}, err
	}
	oldScopes, err := s.store.DecisionScopesFor(d.ID)
	if err != nil {
		return RescopeResult{}, err
	}
	oldScopes = normalizeScopes(oldScopes)
	if sameScopes(oldScopes, newScopes) {
		return RescopeResult{}, &ErrValidation{Msg: fmt.Sprintf("rescope: decision %s already applies to %s; nothing to move", shortLabel(d), strings.Join(newScopes, ", "))}
	}
	if err := s.guardRescopeAuthority(ctx, d, newScopes, actor, why); err != nil {
		return RescopeResult{}, err
	}
	err = s.store.WithTx(func(stx *store.Store) error {
		return s.rescopeOne(stx, d, oldScopes, newScopes, actor, why)
	})
	if err != nil {
		return RescopeResult{}, err
	}
	v, err := s.viewOf(d)
	if err != nil {
		return RescopeResult{}, err
	}
	return RescopeResult{Decision: v, OldScopes: oldScopes, NewScopes: newScopes}, nil
}

// RescopePrefix is the rename bulk form: every live decision whose
// applies_to pattern is the from-prefix itself or under it gets the
// prefix swapped, atomically. If any matching decision is
// user-authority and the actor is not the user, the whole bulk is
// refused (no partial rename stranding half the governance).
func (s *Service) RescopePrefix(ctx context.Context, fromPrefix, toPrefix, actor, why string) ([]RescopeResult, error) {
	if strings.TrimSpace(why) == "" {
		return nil, &ErrValidation{Msg: "rescope: --why is required (the move must be auditable)"}
	}
	from := strings.Trim(strings.TrimSpace(fromPrefix), "/")
	to := strings.Trim(strings.TrimSpace(toPrefix), "/")
	if from == "" || to == "" {
		return nil, &ErrValidation{Msg: "rescope: --from-prefix and --to-prefix are required (e.g. internal/notify/ -> internal/messaging/)"}
	}
	if from == to {
		return nil, &ErrValidation{Msg: "rescope: --from-prefix and --to-prefix are the same"}
	}
	swap := func(pattern string) (string, bool) {
		if pattern == from {
			return to, true
		}
		if strings.HasPrefix(pattern, from+"/") {
			return to + pattern[len(from):], true
		}
		return pattern, false
	}
	decisions, err := s.store.ListDecisions()
	if err != nil {
		return nil, err
	}
	type pending struct {
		d         store.Decision
		oldScopes []string
		newScopes []string
	}
	var batch []pending
	for _, d := range decisions {
		if liveForRescope(d) != nil {
			continue
		}
		oldScopes, err := s.store.DecisionScopesFor(d.ID)
		if err != nil {
			return nil, err
		}
		changed := false
		newScopes := make([]string, 0, len(oldScopes))
		for _, pat := range oldScopes {
			np, ok := swap(pat)
			changed = changed || ok
			newScopes = append(newScopes, np)
		}
		if !changed {
			continue
		}
		batch = append(batch, pending{d: d, oldScopes: normalizeScopes(oldScopes), newScopes: normalizeScopes(newScopes)})
	}
	if len(batch) == 0 {
		return nil, &ErrValidation{Msg: fmt.Sprintf("rescope: no live decision applies under %s/; nothing to move", from)}
	}
	// Authority for the whole batch before any write.
	for _, p := range batch {
		if err := s.guardRescopeAuthority(ctx, p.d, p.newScopes, actor, why); err != nil {
			return nil, err
		}
	}
	err = s.store.WithTx(func(stx *store.Store) error {
		for _, p := range batch {
			if err := s.rescopeOne(stx, p.d, p.oldScopes, p.newScopes, actor, why); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]RescopeResult, 0, len(batch))
	for _, p := range batch {
		v, err := s.viewOf(p.d)
		if err != nil {
			return nil, err
		}
		out = append(out, RescopeResult{Decision: v, OldScopes: p.oldScopes, NewScopes: p.newScopes})
	}
	sort.Slice(out, func(i, j int) bool { return shortNum(out[i].Decision.ShortID) < shortNum(out[j].Decision.ShortID) })
	return out, nil
}
