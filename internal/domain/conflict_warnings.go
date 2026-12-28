package domain

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/mrchatam/Trace/internal/store"
)

// Semantic conflict warnings v1 (deterministic, no NLP).
//
// Two accepted decisions at the same layer whose applies_to scopes
// overlap, with no ancestor relation and no refines/depends_on/constrains/
// conflicts_with edge between them, may be silently contradicting
// each other: both govern the same paths and nothing records how
// they relate. Trace cannot judge whether the rule texts actually
// contradict (that needs a human/LLM reading both), so this is a
// warning, never a block: it names the pair and the overlapping
// patterns so the author can add a relation, narrow a scope, or
// confirm they compose.
//
// Overlap is decided by witness paths: each glob is instantiated to
// a concrete path (** → x, * → x, ? → x) and tested against the
// other glob with the same matcher rules use. This is sound for the
// common shapes (prefix dirs, **, basename patterns) and may miss
// exotic overlaps (e.g. a/*/c vs a/b/* witnesses a/x/c and a/b/x
// match neither) — documented, deterministic, no false blocks.

// ScopesOverlap reports whether two applies_to globs can govern a
// common path, by witness instantiation.
func ScopesOverlap(a, b string) bool {
	if a == b {
		return true
	}
	return store.MatchPathGlob(a, globWitness(b)) || store.MatchPathGlob(b, globWitness(a))
}

func globWitness(pattern string) string {
	segs := strings.Split(strings.Trim(pattern, "/"), "/")
	for i, seg := range segs {
		switch {
		case seg == "**":
			segs[i] = "x"
		case strings.ContainsAny(seg, "*?"):
			r := strings.NewReplacer("*", "x", "?", "x")
			segs[i] = r.Replace(seg)
		}
	}
	return strings.Join(segs, "/")
}

// conflictWarningsFor returns overlap warnings among the given
// accepted decisions (already filtered by caller to a governing set
// or all accepted). Deterministic order: by short id pair.
func (s *Service) conflictWarningsFor(decisions []store.Decision) ([]string, error) {
	if len(decisions) < 2 {
		return nil, nil
	}
	scopes, err := s.store.ListDecisionScopes()
	if err != nil {
		return nil, err
	}
	scopesBy := map[string][]string{}
	for _, sc := range scopes {
		scopesBy[sc.DecisionID] = append(scopesBy[sc.DecisionID], sc.Pattern)
	}
	rels, err := s.store.ListDecisionRelations()
	if err != nil {
		return nil, err
	}
	related := map[string]bool{}
	for _, r := range rels {
		switch r.Kind {
		case store.RelKindConstrains, store.RelKindRefines, store.RelKindConflictsWith, store.RelKindDependsOn:
			related[r.FromID+"\x00"+r.ToID] = true
			related[r.ToID+"\x00"+r.FromID] = true
		}
	}
	all, err := s.store.ListDecisions()
	if err != nil {
		return nil, err
	}
	byID := map[string]store.Decision{}
	for _, d := range all {
		byID[d.ID] = d
	}
	isAncestor := func(a, b store.Decision) bool {
		seen := map[string]bool{}
		for cur := b; cur.ParentID != "" && !seen[cur.ParentID]; {
			seen[cur.ParentID] = true
			if cur.ParentID == a.ID {
				return true
			}
			parent, ok := byID[cur.ParentID]
			if !ok {
				return false
			}
			cur = parent
		}
		return false
	}
	sorted := append([]store.Decision(nil), decisions...)
	sort.Slice(sorted, func(i, j int) bool { return shortLabel(sorted[i]) < shortLabel(sorted[j]) })
	var warnings []string
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			a, b := sorted[i], sorted[j]
			if a.Lifecycle != store.LifecycleAccepted || b.Lifecycle != store.LifecycleAccepted {
				continue
			}
			if a.Layer != b.Layer {
				continue // different layers compose by design (ancestors first)
			}
			if related[a.ID+"\x00"+b.ID] || isAncestor(a, b) || isAncestor(b, a) {
				continue
			}
			var overlaps []string
			for _, pa := range scopesBy[a.ID] {
				for _, pb := range scopesBy[b.ID] {
					if ScopesOverlap(pa, pb) {
						overlaps = append(overlaps, pa+" ∩ "+pb)
					}
				}
			}
			if len(overlaps) == 0 {
				continue
			}
			sort.Strings(overlaps)
			warnings = append(warnings, fmt.Sprintf(
				"possible conflict: %s (%s) and %s (%s) are both accepted at layer %d with overlapping scopes (%s) and no relation between them; if they compose, record a refines/depends_on relation (constrains only when one truly governs everywhere the other does), else narrow a scope or supersede one",
				shortLabel(a), a.Title, shortLabel(b), b.Title, a.Layer, strings.Join(overlaps, ", ")))
		}
	}
	return warnings, nil
}

// conflictWarningsInvolving returns warnings for one decision against
// all other accepted decisions (decide/accept/supersede surface),
// capped: top pairs in full plus one summary line (benchmark point
// 5 — an uncapped list on every decide is wallpaper, not signal).
// The full list stays one `trace decisions conflicts` away.
const maxConflictWarningsShown = 3

func summarizeConflictWarnings(warnings []string) []string {
	if len(warnings) <= maxConflictWarningsShown {
		return warnings
	}
	out := append([]string(nil), warnings[:maxConflictWarningsShown]...)
	out = append(out, fmt.Sprintf(
		"…and %d more possible-conflict pairs (same layer, overlapping scopes, no relation); list them with `trace decisions conflicts`, record refines/depends_on relations for pairs that compose",
		len(warnings)-maxConflictWarningsShown))
	return out
}

func (s *Service) conflictWarningsInvolving(d store.Decision) ([]string, error) {
	if d.Lifecycle != store.LifecycleAccepted {
		return nil, nil
	}
	all, err := s.store.ListDecisions()
	if err != nil {
		return nil, err
	}
	warnings, err := s.conflictWarningsFor(all)
	if err != nil {
		return nil, err
	}
	label := shortLabel(d)
	var out []string
	for _, w := range warnings {
		if strings.Contains(w, " "+label+" (") || strings.Contains(w, "and "+label+" (") {
			out = append(out, w)
		}
	}
	return summarizeConflictWarnings(out), nil
}

// ConflictPairCount counts possible-conflict pairs among the given
// decision ids (gate/check union governing set), so multi-path
// surfaces report one scoped count instead of one summary per path.
func (s *Service) ConflictPairCount(ids []string) (int, error) {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	all, err := s.store.ListDecisions()
	if err != nil {
		return 0, err
	}
	var subset []store.Decision
	for _, d := range all {
		if want[d.ID] {
			subset = append(subset, d)
		}
	}
	warnings, err := s.conflictWarningsFor(subset)
	if err != nil {
		return 0, err
	}
	return len(warnings), nil
}

// nonGoverningRelation kinds compose without expanding the
// governing set or altering the target decision (Loop 5 semantics):
// refines/depends_on silence a possible-conflict warning and record
// how two rules fit together. constrains expands governance,
// conflicts_with asserts a contradiction, supersedes replaces —
// those stay governance acts.
func nonGoverningRelation(kind string) bool {
	return kind == store.RelKindRefines || kind == store.RelKindDependsOn
}

// guardRelationAuthority enforces who may record/change a relation
// (benchmark point 4). An agent may record a non-governing
// refines/depends_on edge FROM its own (non-user) decision TO a
// user-authority decision: the edge changes nothing about the user
// rule, it only records composition — refusing it forced agents to
// leave conflict warnings permanently unsilenceable. Everything
// else touching a user-authority decision stays user-only: a
// user-authority source, constrains/conflicts_with/supersedes in
// either direction. kinds is every kind the operation would create
// or remove (retype passes old+new; both must be non-governing for
// the agent path, so retyping into or out of constrains is gated).
func (s *Service) guardRelationAuthority(ctx context.Context, action string, from, to store.Decision, kinds []string, actor, why string) error {
	touchesUser := from.ChangeAuthority == store.AuthorityUser || to.ChangeAuthority == store.AuthorityUser
	if !touchesUser || IsUserActor(actor) {
		if touchesUser {
			ua, err := s.userActionFor(action, actor, from, why)
			if err != nil {
				return err
			}
			ua.Authority = store.AuthorityUser
			ua.Extra = strings.Join(kinds, "->") + " " + to.ID
			return s.requireUserProof(ctx, ua, proofFrom(ctx, ""))
		}
		return nil
	}
	// Agent actor touching a user-authority decision: only the
	// non-governing upward compose edge is allowed.
	if from.ChangeAuthority != store.AuthorityUser {
		allowed := len(kinds) > 0
		for _, k := range kinds {
			if !nonGoverningRelation(k) {
				allowed = false
			}
		}
		if allowed {
			return nil
		}
	}
	return &ErrAuthority{DecisionID: from.ID, Authority: store.AuthorityUser, Actor: actor,
		Msg: fmt.Sprintf("%s: %s/%s touches a user-authority decision; actor %q may not record the relation (agents may only record refines/depends_on from their own decision to a user decision)", action, shortLabel(from), shortLabel(to), actor)}
}

// AddDecisionRelation records a typed relation between two existing
// decisions — the remedy a possible-conflict warning points at when
// the pair does compose. Audited (decision.related). Authority:
// guardRelationAuthority (benchmark point 4) — agents may record
// non-governing refines/depends_on from their own decision to a
// user decision; governing kinds and user sources stay user-only.
func (s *Service) AddDecisionRelation(ctx context.Context, fromRef, kind, toRef, actor, why string) error {
	if !validRelationKind(kind) {
		return &ErrValidation{Msg: fmt.Sprintf("relate: kind %q must be refines|constrains|depends_on|conflicts_with|supersedes", kind)}
	}
	fromID, err := s.resolve(EntityDecision, fromRef)
	if err != nil {
		return err
	}
	toID, err := s.resolve(EntityDecision, toRef)
	if err != nil {
		return err
	}
	if fromID == toID {
		return &ErrValidation{Msg: "relate: a decision cannot relate to itself"}
	}
	from, err := s.store.GetDecision(fromID)
	if err != nil {
		return err
	}
	to, err := s.store.GetDecision(toID)
	if err != nil {
		return err
	}
	if kind == store.RelKindSupersedes && from.Lifecycle == store.LifecycleProposed {
		if err := s.guardDuplicateProposal(to); err != nil {
			return err
		}
	}
	if err := s.guardRelationAuthority(ctx, "relate", from, to, []string{kind}, actor, why); err != nil {
		return err
	}
	return s.store.WithTx(func(stx *store.Store) error {
		if err := stx.InsertDecisionRelation(store.DecisionRelation{
			FromID: fromID, ToID: toID, Kind: kind,
		}); err != nil {
			return err
		}
		return s.withStore(stx).appendDecisionEvent("decision.related", from, actor, map[string]any{
			"kind": kind, "to": toID, "why": why,
		})
	})
}

// ConflictWarnings lists every possible-conflict pair among accepted
// decisions (trace decisions conflicts). Decide/accept surface the
// pairs involving the new decision in full; rules/gate packets
// summarize beyond a few pairs so the warning stays signal, not
// wallpaper on every edit.
func (s *Service) ConflictWarnings() ([]string, error) {
	all, err := s.store.ListDecisions()
	if err != nil {
		return nil, err
	}
	return s.conflictWarningsFor(all)
}

// relationEndpoints resolves both refs and enforces the authority
// rule shared by relate/unrelate/retype.
func (s *Service) relationEndpoints(ctx context.Context, action, fromRef string, kinds []string, toRef, actor, why string) (store.Decision, store.Decision, error) {
	fromID, err := s.resolve(EntityDecision, fromRef)
	if err != nil {
		return store.Decision{}, store.Decision{}, err
	}
	toID, err := s.resolve(EntityDecision, toRef)
	if err != nil {
		return store.Decision{}, store.Decision{}, err
	}
	if fromID == toID {
		return store.Decision{}, store.Decision{}, &ErrValidation{Msg: action + ": a decision cannot relate to itself"}
	}
	from, err := s.store.GetDecision(fromID)
	if err != nil {
		return store.Decision{}, store.Decision{}, err
	}
	to, err := s.store.GetDecision(toID)
	if err != nil {
		return store.Decision{}, store.Decision{}, err
	}
	if err := s.guardRelationAuthority(ctx, action, from, to, kinds, actor, why); err != nil {
		return store.Decision{}, store.Decision{}, err
	}
	return from, to, nil
}

// RemoveDecisionRelation deletes a typed relation (audited
// decision.unrelated). Missing edge is an error, not a silent no-op.
func (s *Service) RemoveDecisionRelation(ctx context.Context, fromRef, kind, toRef, actor, why string) error {
	if !validRelationKind(kind) {
		return &ErrValidation{Msg: fmt.Sprintf("unrelate: kind %q must be refines|constrains|depends_on|conflicts_with|supersedes", kind)}
	}
	from, to, err := s.relationEndpoints(ctx, "unrelate", fromRef, []string{kind}, toRef, actor, why)
	if err != nil {
		return err
	}
	return s.store.WithTx(func(stx *store.Store) error {
		ok, err := stx.DeleteDecisionRelation(from.ID, kind, to.ID)
		if err != nil {
			return err
		}
		if !ok {
			return &ErrValidation{Msg: fmt.Sprintf("unrelate: no %s relation %s -> %s", kind, shortLabel(from), shortLabel(to))}
		}
		return s.withStore(stx).appendDecisionEvent("decision.unrelated", from, actor, map[string]any{
			"kind": kind, "to": to.ID, "why": why,
		})
	})
}

// RetypeDecisionRelation changes a relation kind (audited
// decision.retyped), e.g. constrains -> depends_on when the pair
// merely composes rather than governs. Why is required.
func (s *Service) RetypeDecisionRelation(ctx context.Context, fromRef, oldKind, newKind, toRef, actor, why string) error {
	if !validRelationKind(oldKind) || !validRelationKind(newKind) {
		return &ErrValidation{Msg: fmt.Sprintf("retype: kinds %q -> %q must be refines|constrains|depends_on|conflicts_with|supersedes", oldKind, newKind)}
	}
	if oldKind == newKind {
		return &ErrValidation{Msg: "retype: old and new kind are the same"}
	}
	if strings.TrimSpace(why) == "" {
		return &ErrValidation{Msg: "retype: --why is required (audited)"}
	}
	from, to, err := s.relationEndpoints(ctx, "retype", fromRef, []string{oldKind, newKind}, toRef, actor, why)
	if err != nil {
		return err
	}
	return s.store.WithTx(func(stx *store.Store) error {
		ok, err := stx.RetypeDecisionRelation(from.ID, oldKind, newKind, to.ID)
		if err != nil {
			return err
		}
		if !ok {
			return &ErrValidation{Msg: fmt.Sprintf("retype: no %s relation %s -> %s", oldKind, shortLabel(from), shortLabel(to))}
		}
		return s.withStore(stx).appendDecisionEvent("decision.retyped", from, actor, map[string]any{
			"from_kind": oldKind, "to_kind": newKind, "to": to.ID, "why": why,
		})
	})
}
