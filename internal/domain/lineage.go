package domain

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mrchatam/Trace/internal/store"
)

// Spawn lineage (#136/#137): every decision/event can carry which
// session produced it, that session's parent, and who spawned it —
// so a later agent can answer "which agent/session decided this, in
// what chain" instead of trusting a bare actor string. Identity
// honesty: lineage is claimed provenance like actor strings; only
// user-authority actions are cryptographically enforced (ed25519
// user key). Per-agent signing was evaluated and rejected for now:
// an agent key held by the agent process itself proves nothing the
// claim doesn't (same process can sign anything); it only becomes
// meaningful when a harness holds keys per agent — revisit then.

// SessionInput starts/registers one session.
type SessionInput struct {
	ID              string // empty = generate
	Actor           string
	Model           string
	ParentSessionID string
	SpawnedBy       string
	Summary         string
}

// StartSession registers a session (idempotent enrich) and records
// session.started. Returns the session as stored.
func (s *Service) StartSession(in SessionInput) (store.Session, error) {
	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = "sess-" + uuid.NewString()[:8]
	}
	if strings.TrimSpace(in.ParentSessionID) == id {
		return store.Session{}, &ErrValidation{Msg: "session: parent_session_id cannot be itself"}
	}
	out, err := s.store.UpsertSession(store.Session{
		ID: id, Actor: strings.TrimSpace(in.Actor), Model: strings.TrimSpace(in.Model),
		ParentSessionID: strings.TrimSpace(in.ParentSessionID),
		SpawnedBy:       strings.TrimSpace(in.SpawnedBy), Summary: strings.TrimSpace(in.Summary),
	})
	if err != nil {
		return store.Session{}, err
	}
	// Ensure the parent exists as a stub so chains never dangle.
	if out.ParentSessionID != "" {
		if _, err := s.store.UpsertSession(store.Session{ID: out.ParentSessionID, Actor: out.SpawnedBy}); err != nil {
			return store.Session{}, err
		}
	}
	payload, _ := json.Marshal(map[string]any{
		"actor": out.Actor, "model": out.Model, "session_id": out.ID,
		"parent_session_id": out.ParentSessionID, "spawned_by": out.SpawnedBy,
		"summary": out.Summary,
	})
	if _, err := s.store.AppendEvent(store.Event{
		Type: EventSessionStarted, EntityType: "session", EntityID: out.ID, PayloadJSON: string(payload),
	}); err != nil {
		return store.Session{}, err
	}
	return out, nil
}

// EndSession stamps ended_at + records session.ended.
func (s *Service) EndSession(id, actor, summary string) (store.Session, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return store.Session{}, &ErrValidation{Msg: "session end: session id required"}
	}
	cur, err := s.store.GetSession(id)
	if err != nil {
		return store.Session{}, err
	}
	cur.EndedAt = "" // UpsertSession preserves; set via restore below
	out, err := s.store.UpsertSession(store.Session{ID: id, Actor: actor, Summary: summary, EndedAt: endedNow()})
	if err != nil {
		return store.Session{}, err
	}
	_ = cur
	payload, _ := json.Marshal(map[string]any{
		"actor": actor, "session_id": id, "parent_session_id": out.ParentSessionID,
		"spawned_by": out.SpawnedBy, "summary": summary,
	})
	if _, err := s.store.AppendEvent(store.Event{
		Type: EventSessionEnded, EntityType: "session", EntityID: id, PayloadJSON: string(payload),
	}); err != nil {
		return store.Session{}, err
	}
	// Presence ends with the session: release its actor claims
	// (#139/#140) so others stop seeing it as working here.
	if _, err := s.ReleaseSessionClaims(id); err != nil {
		return store.Session{}, err
	}
	return out, nil
}

func endedNow() string {
	// store timestamps are RFC3339Nano UTC; reuse via a throwaway
	// session read is overkill — format here.
	return time.Now().UTC().Format(time.RFC3339Nano)
}

// ensureSession registers lineage for a decision/record write.
func (s *Service) ensureSession(id, parentID, spawnedBy, actor, model string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	if _, err := s.store.UpsertSession(store.Session{
		ID: id, Actor: strings.TrimSpace(actor), Model: strings.TrimSpace(model),
		ParentSessionID: strings.TrimSpace(parentID), SpawnedBy: strings.TrimSpace(spawnedBy),
	}); err != nil {
		return err
	}
	if p := strings.TrimSpace(parentID); p != "" && p != id {
		_, err := s.store.UpsertSession(store.Session{ID: p, Actor: strings.TrimSpace(spawnedBy)})
		return err
	}
	return nil
}

// sessionChain returns root-first ancestry incl. id itself; missing
// links become stubs, cycles are cut.
func (s *Service) sessionChain(id string) ([]store.Session, error) {
	chain := []store.Session{}
	seen := map[string]bool{}
	cur := strings.TrimSpace(id)
	for cur != "" && !seen[cur] {
		seen[cur] = true
		sess, err := s.store.GetSession(cur)
		if err != nil {
			sess = store.Session{ID: cur}
		}
		chain = append([]store.Session{sess}, chain...)
		cur = sess.ParentSessionID
	}
	return chain, nil
}

// DecisionLineage is decision -> actor/model/session/parent chain.
type DecisionLineage struct {
	Decision DecisionView    `json:"decision"`
	Chain    []store.Session `json:"session_chain,omitempty"` // root first
}

// LineageForDecision resolves a decision ref to its provenance chain.
func (s *Service) LineageForDecision(ref string) (DecisionLineage, error) {
	id, err := s.resolve(EntityDecision, ref)
	if err != nil {
		return DecisionLineage{}, err
	}
	d, err := s.store.GetDecision(id)
	if err != nil {
		return DecisionLineage{}, err
	}
	v, err := s.viewOf(d)
	if err != nil {
		return DecisionLineage{}, err
	}
	out := DecisionLineage{Decision: v}
	if d.SessionID != "" {
		out.Chain, err = s.sessionChain(d.SessionID)
		if err != nil {
			return DecisionLineage{}, err
		}
	}
	return out, nil
}

// SessionLineage is session -> chain + its decisions/events/children.
type SessionLineage struct {
	Session   store.Session   `json:"session"`
	Chain     []store.Session `json:"session_chain"` // root first
	Children  []store.Session `json:"children,omitempty"`
	Decisions []DecisionView  `json:"decisions,omitempty"`
	Events    []RecordedEvent `json:"events,omitempty"`
}

// LineageForSession returns everything a session produced.
func (s *Service) LineageForSession(id string) (SessionLineage, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return SessionLineage{}, &ErrValidation{Msg: "session lineage: session id required"}
	}
	sess, err := s.store.GetSession(id)
	if err != nil {
		return SessionLineage{}, err
	}
	chain, err := s.sessionChain(id)
	if err != nil {
		return SessionLineage{}, err
	}
	out := SessionLineage{Session: sess, Chain: chain}
	all, err := s.store.ListSessions()
	if err != nil {
		return SessionLineage{}, err
	}
	for _, c := range all {
		if c.ParentSessionID == id {
			out.Children = append(out.Children, c)
		}
	}
	decisions, err := s.store.ListDecisions()
	if err != nil {
		return SessionLineage{}, err
	}
	for _, d := range decisions {
		if d.SessionID == id {
			v, err := s.viewOf(d)
			if err != nil {
				return SessionLineage{}, err
			}
			out.Decisions = append(out.Decisions, v)
		}
	}
	events, err := s.store.ListAllEvents()
	if err != nil {
		return SessionLineage{}, err
	}
	for _, e := range events {
		if e.EntityType == "session" && e.EntityID == id {
			out.Events = append(out.Events, recordedEvent(e))
			continue
		}
		var p map[string]any
		if json.Unmarshal([]byte(e.PayloadJSON), &p) == nil {
			if sid, _ := p["session_id"].(string); sid == id {
				out.Events = append(out.Events, recordedEvent(e))
			}
		}
	}
	if len(out.Events) > MaxTimelineLimit {
		out.Events = out.Events[len(out.Events)-MaxTimelineLimit:]
	}
	return out, nil
}
