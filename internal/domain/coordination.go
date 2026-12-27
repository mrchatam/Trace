package domain

import (
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mrchatam/Trace/internal/store"
)

// Concurrent actor coordination (#139/#140).
//
// Presence/claims: a session announces "I am working on this
// task/path until <expiry>". Claims are advisory presence, not
// locks: claiming over another session's claim succeeds and reports
// the conflict; the gate warns on overlap and never blocks on it.
// That is the #140 answer in code — eventually-consistent presence
// (seed/graph.json carries active claims, so git sync propagates
// them) without a daemon or forge dependency; a claim that outlives
// its session dies by expiry, and session end releases its claims.
//
// The other-actor view (#139) is relevance-scoped: for a path/task
// it returns only overlapping/subsystem claims plus recent decisions
// governing that path (or by the claiming sessions), never a dump
// of all actor activity. Unscoped, it is presence only: active
// claims grouped by session.

const (
	// DefaultClaimTTL when a claim omits ttl.
	DefaultClaimTTL = 2 * time.Hour
	// MaxClaimTTL caps a single claim; renew by claiming again.
	MaxClaimTTL = 7 * 24 * time.Hour
	// DefaultActorsWindow is the "recently done" window for the
	// relevance-scoped other-actor view.
	DefaultActorsWindow = 7 * 24 * time.Hour

	EventActorClaimed  = "actor.claimed"
	EventActorReleased = "actor.released"
)

// ClaimWorkInput claims a task and/or path for a session/actor.
type ClaimWorkInput struct {
	SessionID string
	Actor     string
	TaskID    string // ref: short id, UUID, prefix, or exact title
	Path      string // project-relative path or glob, e.g. internal/gate/**
	Note      string
	TTL       time.Duration // 0 = DefaultClaimTTL
}

// ClaimResult is a placed/renewed claim plus advisory conflicts:
// other sessions' active claims overlapping the same task/path.
type ClaimResult struct {
	Claim     store.ActorClaim   `json:"claim"`
	Renewed   bool               `json:"renewed,omitempty"`
	Conflicts []store.ActorClaim `json:"conflicts,omitempty"`
	Warnings  []string           `json:"warnings,omitempty"`
}

// ClaimWork places (or renews) an advisory claim.
func (s *Service) ClaimWork(in ClaimWorkInput) (ClaimResult, error) {
	return s.claimWorkAt(in, time.Now().UTC())
}

func (s *Service) claimWorkAt(in ClaimWorkInput, now time.Time) (ClaimResult, error) {
	in.SessionID = strings.TrimSpace(in.SessionID)
	in.Actor = strings.TrimSpace(in.Actor)
	in.Note = strings.TrimSpace(in.Note)
	path := normalizeClaimPath(in.Path)
	taskID := strings.TrimSpace(in.TaskID)
	if in.SessionID == "" && in.Actor == "" {
		return ClaimResult{}, &ErrValidation{Msg: "claim: session_id or actor required (who is present?)"}
	}
	if taskID == "" && path == "" {
		return ClaimResult{}, &ErrValidation{Msg: "claim: task_id and/or path required (what is being worked on?)"}
	}
	if taskID != "" {
		resolved, err := s.resolve(EntityTask, taskID)
		if err != nil {
			return ClaimResult{}, err
		}
		taskID = resolved
	}
	ttl := in.TTL
	if ttl == 0 {
		ttl = DefaultClaimTTL
	}
	if ttl < 0 || ttl > MaxClaimTTL {
		return ClaimResult{}, &ErrValidation{Msg: "claim: ttl must be > 0 and <= 168h (renew by claiming again)"}
	}
	if err := s.ensureSession(in.SessionID, "", "", in.Actor, ""); err != nil {
		return ClaimResult{}, err
	}
	active, err := s.activeClaimsAt(now)
	if err != nil {
		return ClaimResult{}, err
	}
	// Renewal: same session (or same actor with no session) claiming
	// the same task+path extends the existing claim, no duplicate.
	for _, c := range active {
		if sameClaimant(c, in.SessionID, in.Actor) && c.TaskID == taskID && c.Path == path {
			c.Actor = firstNonEmpty(in.Actor, c.Actor)
			c.Note = firstNonEmpty(in.Note, c.Note)
			c.ExpiresAt = now.Add(ttl).Format(time.RFC3339Nano)
			out, err := s.store.UpsertActorClaim(c)
			if err != nil {
				return ClaimResult{}, err
			}
			return s.claimResult(out, true, now)
		}
	}
	out, err := s.store.UpsertActorClaim(store.ActorClaim{
		ID:        "claim-" + uuid.NewString()[:8],
		SessionID: in.SessionID, Actor: in.Actor,
		TaskID: taskID, Path: path, Note: in.Note,
		ClaimedAt: now.Format(time.RFC3339Nano),
		ExpiresAt: now.Add(ttl).Format(time.RFC3339Nano),
	})
	if err != nil {
		return ClaimResult{}, err
	}
	s.recordClaimEvent(EventActorClaimed, out)
	return s.claimResult(out, false, now)
}

func (s *Service) claimResult(c store.ActorClaim, renewed bool, now time.Time) (ClaimResult, error) {
	conflicts, err := s.conflictingClaimsAt(c.TaskID, claimPaths(c), c.SessionID, c.Actor, now)
	if err != nil {
		return ClaimResult{}, err
	}
	// The claim itself is not its own conflict (same-session claims
	// are already excluded; actor-only claims need the id check).
	kept := conflicts[:0]
	for _, o := range conflicts {
		if o.ID != c.ID {
			kept = append(kept, o)
		}
	}
	res := ClaimResult{Claim: c, Renewed: renewed, Conflicts: kept}
	for _, o := range kept {
		res.Warnings = append(res.Warnings, claimConflictWarning(o))
	}
	return res, nil
}

// ReleaseClaim releases one claim by id. When sessionID is given it
// must own the claim (a session cannot silently drop another's
// presence); releasing an already released/expired claim is a no-op
// success so cleanup paths stay idempotent.
func (s *Service) ReleaseClaim(id, sessionID string) (store.ActorClaim, error) {
	return s.releaseClaimAt(id, sessionID, time.Now().UTC())
}

func (s *Service) releaseClaimAt(id, sessionID string, now time.Time) (store.ActorClaim, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return store.ActorClaim{}, &ErrValidation{Msg: "claim release: claim id required"}
	}
	c, err := s.store.GetActorClaim(id)
	if err != nil {
		return store.ActorClaim{}, err
	}
	if sid := strings.TrimSpace(sessionID); sid != "" && c.SessionID != "" && c.SessionID != sid {
		return store.ActorClaim{}, &ErrValidation{Msg: "claim release: claim " + id + " belongs to session " + c.SessionID + ", not " + sid}
	}
	if c.ReleasedAt != "" {
		return c, nil
	}
	c.ReleasedAt = now.Format(time.RFC3339Nano)
	out, err := s.store.UpsertActorClaim(c)
	if err != nil {
		return store.ActorClaim{}, err
	}
	s.recordClaimEvent(EventActorReleased, out)
	return out, nil
}

// ReleaseSessionClaims releases every active claim of a session
// (session end = presence end). Returns how many were released.
func (s *Service) ReleaseSessionClaims(sessionID string) (int, error) {
	return s.releaseSessionClaimsAt(sessionID, time.Now().UTC())
}

func (s *Service) releaseSessionClaimsAt(sessionID string, now time.Time) (int, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return 0, nil
	}
	active, err := s.activeClaimsAt(now)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range active {
		if c.SessionID != sessionID {
			continue
		}
		if _, err := s.releaseClaimAt(c.ID, sessionID, now); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// ActiveClaims lists unexpired, unreleased claims, soonest expiry
// first.
func (s *Service) ActiveClaims() ([]store.ActorClaim, error) {
	return s.activeClaimsAt(time.Now().UTC())
}

func (s *Service) activeClaimsAt(now time.Time) ([]store.ActorClaim, error) {
	all, err := s.store.ListActorClaims()
	if err != nil {
		return nil, err
	}
	out := []store.ActorClaim{}
	for _, c := range all {
		if claimActiveAt(c, now) {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ExpiresAt != out[j].ExpiresAt {
			return out[i].ExpiresAt < out[j].ExpiresAt
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// AllClaims lists every claim incl. expired/released (audit view).
func (s *Service) AllClaims() ([]store.ActorClaim, error) {
	return s.store.ListActorClaims()
}

func claimActiveAt(c store.ActorClaim, now time.Time) bool {
	if c.ReleasedAt != "" {
		return false
	}
	exp, err := time.Parse(time.RFC3339Nano, c.ExpiresAt)
	if err != nil {
		// Unparseable/empty expiry never counts as present: a claim
		// without a trustworthy expiry must not warn forever.
		return false
	}
	return exp.After(now)
}

// ConflictingClaims returns other sessions' active claims overlapping
// taskID and/or any of paths. excludeSession/excludeActor identify
// the caller so its own presence never warns against itself; when
// both are empty every overlapping claim is reported.
func (s *Service) ConflictingClaims(taskID string, paths []string, excludeSession, excludeActor string) ([]store.ActorClaim, error) {
	return s.conflictingClaimsAt(taskID, paths, excludeSession, excludeActor, time.Now().UTC())
}

func (s *Service) conflictingClaimsAt(taskID string, paths []string, excludeSession, excludeActor string, now time.Time) ([]store.ActorClaim, error) {
	active, err := s.activeClaimsAt(now)
	if err != nil {
		return nil, err
	}
	out := []store.ActorClaim{}
	for _, c := range active {
		if sameClaimant(c, strings.TrimSpace(excludeSession), strings.TrimSpace(excludeActor)) {
			continue
		}
		if claimsOverlap(c, taskID, paths) {
			out = append(out, c)
		}
	}
	return out, nil
}

func sameClaimant(c store.ActorClaim, sessionID, actor string) bool {
	if sessionID != "" && c.SessionID == sessionID {
		return true
	}
	// Actor-only identity matches only actor-only claims: two
	// sessions of the same actor are still concurrent actors.
	return sessionID == "" && actor != "" && c.SessionID == "" && c.Actor == actor
}

func claimsOverlap(c store.ActorClaim, taskID string, paths []string) bool {
	if taskID != "" && c.TaskID == taskID {
		return true
	}
	for _, p := range paths {
		if c.Path != "" && claimPathsOverlap(c.Path, p) {
			return true
		}
	}
	return false
}

// claimPathsOverlap: exact, ancestor-directory, or glob either way
// (a claim may be a glob; the queried path usually is concrete).
func claimPathsOverlap(a, b string) bool {
	a, b = normalizeClaimPath(a), normalizeClaimPath(b)
	if a == "" || b == "" {
		return false
	}
	if a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/") {
		return true
	}
	return store.MatchPathGlob(a, b) || store.MatchPathGlob(b, a)
}

func normalizeClaimPath(p string) string {
	p = store.NormalizePath(strings.TrimSpace(p))
	return strings.TrimSuffix(p, "/")
}

func claimPaths(c store.ActorClaim) []string {
	if c.Path == "" {
		return nil
	}
	return []string{c.Path}
}

// ClaimConflictWarning is the shared gate/claim warning wording.
func ClaimConflictWarning(c store.ActorClaim) string { return claimConflictWarning(c) }

func claimConflictWarning(c store.ActorClaim) string {
	who := c.Actor
	if who == "" {
		who = "another actor"
	}
	if c.SessionID != "" {
		who += " (session " + c.SessionID + ")"
	}
	what := c.Path
	if c.TaskID != "" {
		if what != "" {
			what += " / "
		}
		what += "task " + c.TaskID
	}
	msg := "actor claim conflict: " + who + " claimed " + what + " until " + c.ExpiresAt
	if c.Note != "" {
		msg += " (" + c.Note + ")"
	}
	return msg + " — coordinate before editing the same paths; claims are advisory, not locks"
}

func (s *Service) recordClaimEvent(kind string, c store.ActorClaim) {
	payload, _ := json.Marshal(map[string]any{
		"actor": c.Actor, "session_id": c.SessionID, "claim_id": c.ID,
		"task_id": c.TaskID, "path": c.Path, "note": c.Note,
		"expires_at": c.ExpiresAt, "summary": kind + " " + firstNonEmpty(c.Path, c.TaskID),
	})
	// Recorder honesty: the claim row is the fact; a failed event
	// append must not fail the claim itself.
	_, _ = s.store.AppendEvent(store.Event{
		Type: kind, EntityType: "actor_claim", EntityID: c.ID, PayloadJSON: string(payload),
	})
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// --- Relevance-scoped other-actor view (#139) ---

// ActorsInput scopes the other-actor view. With no Path/TaskID the
// view is presence only (active claims); with one, claims and
// recent decisions are filtered to what overlaps it.
type ActorsInput struct {
	Path           string
	TaskID         string // ref
	ExcludeSession string
	ExcludeActor   string
	Window         time.Duration // recent-decisions window; 0 = default
	Limit          int           // recent decisions cap; 0 = 20
}

// ActorPresence is one other session/actor and its relevant claims.
type ActorPresence struct {
	SessionID       string             `json:"session_id,omitempty"`
	Actor           string             `json:"actor,omitempty"`
	Model           string             `json:"model,omitempty"`
	ParentSessionID string             `json:"parent_session_id,omitempty"`
	SpawnedBy       string             `json:"spawned_by,omitempty"`
	Claims          []store.ActorClaim `json:"claims"`
}

// RelevantClaim is an active claim plus why it is in scope:
// task | path | subsystem (same top-two-segment directory).
type RelevantClaim struct {
	store.ActorClaim
	Relevance string `json:"relevance"`
}

// ActorsResult is the relevance-scoped view of other actors' work.
type ActorsResult struct {
	ForPath         string          `json:"for_path,omitempty"`
	TaskID          string          `json:"task_id,omitempty"`
	WindowHours     float64         `json:"window_hours"`
	Claims          []RelevantClaim `json:"claims"`
	Actors          []ActorPresence `json:"actors"`
	RecentDecisions []DecisionView  `json:"recent_decisions,omitempty"`
}

// Actors returns other actors' relevant presence + recent work.
func (s *Service) Actors(in ActorsInput) (ActorsResult, error) {
	return s.actorsAt(in, time.Now().UTC())
}

func (s *Service) actorsAt(in ActorsInput, now time.Time) (ActorsResult, error) {
	path := normalizeClaimPath(in.Path)
	taskID := strings.TrimSpace(in.TaskID)
	if taskID != "" {
		resolved, err := s.resolve(EntityTask, taskID)
		if err != nil {
			return ActorsResult{}, err
		}
		taskID = resolved
	}
	window := in.Window
	if window <= 0 {
		window = DefaultActorsWindow
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 20
	}
	res := ActorsResult{
		ForPath: path, TaskID: taskID, WindowHours: window.Hours(),
		Claims: []RelevantClaim{}, Actors: []ActorPresence{},
	}
	active, err := s.activeClaimsAt(now)
	if err != nil {
		return ActorsResult{}, err
	}
	scoped := path != "" || taskID != ""
	relevantSessions := map[string]bool{}
	for _, c := range active {
		if sameClaimant(c, strings.TrimSpace(in.ExcludeSession), strings.TrimSpace(in.ExcludeActor)) {
			continue
		}
		rel := ""
		switch {
		case !scoped:
			rel = "presence"
		case taskID != "" && c.TaskID == taskID:
			rel = "task"
		case path != "" && c.Path != "" && claimPathsOverlap(c.Path, path):
			rel = "path"
		case path != "" && c.Path != "" && sameSubsystem(c.Path, path):
			rel = "subsystem"
		default:
			continue
		}
		res.Claims = append(res.Claims, RelevantClaim{ActorClaim: c, Relevance: rel})
		if c.SessionID != "" {
			relevantSessions[c.SessionID] = true
		}
	}
	// Group claims by session (actor-only claims group by actor),
	// enriched with lineage when the session is registered.
	sessions, err := s.store.ListSessions()
	if err != nil {
		return ActorsResult{}, err
	}
	byID := map[string]store.Session{}
	for _, sess := range sessions {
		byID[sess.ID] = sess
	}
	groupIdx := map[string]int{}
	for _, rc := range res.Claims {
		key := rc.SessionID
		if key == "" {
			key = "actor:" + rc.Actor
		}
		idx, ok := groupIdx[key]
		if !ok {
			p := ActorPresence{SessionID: rc.SessionID, Actor: rc.Actor, Claims: []store.ActorClaim{}}
			if sess, found := byID[rc.SessionID]; found {
				p.Actor = firstNonEmpty(p.Actor, sess.Actor)
				p.Model, p.ParentSessionID, p.SpawnedBy = sess.Model, sess.ParentSessionID, sess.SpawnedBy
			}
			res.Actors = append(res.Actors, p)
			idx = len(res.Actors) - 1
			groupIdx[key] = idx
		}
		res.Actors[idx].Claims = append(res.Actors[idx].Claims, rc.ActorClaim)
	}
	if !scoped {
		return res, nil
	}
	// Recently done: decisions inside the window that govern the
	// path, or were made by a session holding a relevant claim.
	// Own-session decisions are excluded (this is the *other*-actor
	// view). Newest first, capped — never a full dump.
	decisions, err := s.store.ListDecisions()
	if err != nil {
		return ActorsResult{}, err
	}
	scopes, err := s.store.ListDecisionScopes()
	if err != nil {
		return ActorsResult{}, err
	}
	scopesByDecision := map[string][]string{}
	for _, sc := range scopes {
		scopesByDecision[sc.DecisionID] = append(scopesByDecision[sc.DecisionID], sc.Pattern)
	}
	cutoff := now.Add(-window)
	var recent []store.Decision
	for _, d := range decisions {
		if d.SessionID != "" && d.SessionID == strings.TrimSpace(in.ExcludeSession) {
			continue
		}
		created, err := time.Parse(time.RFC3339Nano, d.CreatedAt)
		if err != nil {
			created, err = time.Parse(time.RFC3339, d.CreatedAt)
			if err != nil || created.Before(cutoff) {
				continue
			}
		} else if created.Before(cutoff) {
			continue
		}
		relevant := d.SessionID != "" && relevantSessions[d.SessionID]
		if !relevant && path != "" {
			for _, pat := range scopesByDecision[d.ID] {
				if store.MatchPathGlob(pat, path) {
					relevant = true
					break
				}
			}
		}
		if relevant {
			recent = append(recent, d)
		}
	}
	// Decisions by sessions holding a relevant claim rank first
	// (that actor is here now), then newest first.
	sort.Slice(recent, func(i, j int) bool {
		ri := recent[i].SessionID != "" && relevantSessions[recent[i].SessionID]
		rj := recent[j].SessionID != "" && relevantSessions[recent[j].SessionID]
		if ri != rj {
			return ri
		}
		return recent[i].CreatedAt > recent[j].CreatedAt
	})
	if len(recent) > limit {
		recent = recent[:limit]
	}
	for _, d := range recent {
		v, err := s.viewOf(d)
		if err != nil {
			return ActorsResult{}, err
		}
		res.RecentDecisions = append(res.RecentDecisions, v)
	}
	return res, nil
}

// sameSubsystem: both paths share their top-two-segment directory
// (internal/gate vs internal/mcp share only "internal" — not the
// same subsystem; internal/gate/a.go vs internal/gate/b.go are).
// Glob segments end the concrete prefix.
func sameSubsystem(a, b string) bool {
	pa, pb := concretePrefix(a), concretePrefix(b)
	if len(pa) < 2 || len(pb) < 2 {
		return false
	}
	return pa[0] == pb[0] && pa[1] == pb[1]
}

func concretePrefix(p string) []string {
	segs := strings.Split(normalizeClaimPath(p), "/")
	out := segs[:0]
	for _, seg := range segs {
		if strings.ContainsAny(seg, "*?[") {
			break
		}
		out = append(out, seg)
	}
	return out
}
