package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/mrchatam/Trace/internal/store"
)

// Timeline compaction (#34-36).
//
// The flight recorder is append-only, so a long-lived project accretes
// thousands of tool.call/command.run rows that bury the history that
// matters. CompactTimeline is the one deliberate exception to
// append-only, and it is narrow:
//
//   - Decision/governance events are NEVER deleted (see
//     isGovernanceEvent): anything on a decision entity, any
//     decision.* type, review results, assumption invalidations,
//     links to/from a decision, and prior compaction summaries.
//     The decision record is the product; compaction only ever
//     touches recorder noise around it.
//   - Old non-governance events (before a date, and/or beyond the
//     newest N kept) are replaced per entity by one
//     timeline.compacted summary event carrying counts by type and
//     the covered time range, so the timeline still shows that
//     activity happened, when, and how much of it there was.
//   - Byte-identical duplicates (same type, entity, and canonical
//     payload — e.g. a harness retrying a record) collapse to the
//     first occurrence regardless of age; the summary records how
//     many duplicates were folded in.
//   - A group of one lone candidate is left alone (replacing one
//     event with a summary loses detail for no gain) unless it also
//     had duplicates folded in.
//   - Deletion + summary insertion is one transaction; --dry-run
//     computes the identical report and writes nothing.
//
// Summaries are ordinary events, so seed export --include-events /
// import round-trips a compacted timeline verbatim.

// EventTimelineCompacted is the summary event compaction leaves behind.
const EventTimelineCompacted = "timeline.compacted"

// CompactInput selects what compaction may fold away. At least one of
// Before/Keep must be set (the CLI fills them from flags or the
// timeline_retention_* config); both set means union.
type CompactInput struct {
	// Before: non-governance events with ts strictly before this
	// instant are candidates.
	Before *time.Time
	// Keep: only the newest Keep non-governance events survive
	// summarization (governance events are always kept on top).
	Keep *int
	// DryRun computes the report without deleting or appending.
	DryRun bool
	// Actor is stamped into summary payloads when non-empty.
	Actor string
}

// CompactSummary is one per-entity summary event compaction creates
// (or would create, on dry-run).
type CompactSummary struct {
	EntityType string         `json:"entity_type"`
	EntityID   string         `json:"entity_id"`
	Removed    int            `json:"removed"`
	Summarized int            `json:"summarized"`
	Deduped    int            `json:"deduped"`
	FromTS     string         `json:"from_ts"`
	ToTS       string         `json:"to_ts"`
	Types      map[string]int `json:"types"`
}

// CompactReport is the wire shape of one compaction run.
type CompactReport struct {
	DryRun            bool             `json:"dry_run"`
	Before            string           `json:"before,omitempty"`
	Keep              *int             `json:"keep,omitempty"`
	Scanned           int              `json:"scanned"`
	Protected         int              `json:"protected"` // governance events, never deleted
	Deduped           int              `json:"deduped"`   // identical duplicates removed
	Compacted         int              `json:"compacted"` // old events summarized away
	SummariesCreated  int              `json:"summaries_created"`
	SkippedSingletons int              `json:"skipped_singletons"`
	Remaining         int              `json:"remaining"` // events after compaction
	ByType            map[string]int   `json:"by_type"`   // removed events by type
	Summaries         []CompactSummary `json:"summaries"`
	Note              string           `json:"note"`
}

// isGovernanceEvent reports whether an event is part of the decision
// record and therefore exempt from compaction forever.
func isGovernanceEvent(e store.Event) bool {
	if e.EntityType == EntityDecision || strings.HasPrefix(e.Type, "decision.") {
		return true
	}
	switch e.Type {
	case EventReviewResult, EventAssumptionInvalidated, EventTimelineCompacted, "residual.status", EventTaskTransition:
		return true
	}
	// entity.linked rows naming a decision on either side are part of
	// that decision's provenance even when filed under the other end.
	if e.Type == EventEntityLinked {
		var p struct {
			FromType string `json:"from_type"`
			ToType   string `json:"to_type"`
		}
		if json.Unmarshal([]byte(e.PayloadJSON), &p) == nil &&
			(p.FromType == EntityDecision || p.ToType == EntityDecision) {
			return true
		}
	}
	return false
}

// canonicalPayload normalizes a payload for identity comparison:
// key order and whitespace in the stored JSON must not defeat dedupe.
func canonicalPayload(raw string) string {
	var v any
	if json.Unmarshal([]byte(raw), &v) != nil {
		return raw
	}
	out, err := json.Marshal(v)
	if err != nil {
		return raw
	}
	return string(out)
}

type compactGroup struct {
	entityType, entityID string
	summarized, deduped  []store.Event
}

// CompactTimeline folds old/duplicate non-governance events into
// per-entity timeline.compacted summaries. See package comment above.
func (s *Service) CompactTimeline(ctx context.Context, in CompactInput) (CompactReport, error) {
	_ = ctx
	if in.Before == nil && in.Keep == nil {
		return CompactReport{}, &ErrValidation{Msg: "timeline compact: pass --before <date> or --keep <N> (or set timeline_retention_days/timeline_keep_events in .trace/config.json)"}
	}
	if in.Keep != nil && *in.Keep < 0 {
		return CompactReport{}, &ErrValidation{Msg: "timeline compact: --keep must be >= 0"}
	}
	events, err := s.store.ListAllEvents()
	if err != nil {
		return CompactReport{}, err
	}
	rep := CompactReport{
		DryRun:    in.DryRun,
		Keep:      in.Keep,
		Scanned:   len(events),
		ByType:    map[string]int{},
		Summaries: []CompactSummary{},
	}
	if in.Before != nil {
		rep.Before = in.Before.UTC().Format(time.RFC3339)
	}

	// Pass 1: split governance (untouchable) from recorder events and
	// mark identical duplicates among the latter (first wins).
	var recorder []store.Event
	seen := map[string]bool{}
	duplicates := map[string]bool{} // event id -> identical to an earlier one
	for _, e := range events {
		if isGovernanceEvent(e) {
			rep.Protected++
			continue
		}
		recorder = append(recorder, e)
		key := e.Type + "\x00" + e.EntityType + "\x00" + e.EntityID + "\x00" + canonicalPayload(e.PayloadJSON)
		if seen[key] {
			duplicates[e.ID] = true
		} else {
			seen[key] = true
		}
	}

	// Pass 2: summarization candidates among first occurrences.
	// Keep counts recorder events only; governance rides on top.
	keepFrom := len(recorder) // index into recorder; >= keepFrom survives --keep
	if in.Keep != nil && *in.Keep < len(recorder) {
		keepFrom = len(recorder) - *in.Keep
	}
	groups := map[string]*compactGroup{}
	var groupOrder []string
	groupFor := func(e store.Event) *compactGroup {
		k := e.EntityType + "\x00" + e.EntityID
		g, ok := groups[k]
		if !ok {
			g = &compactGroup{entityType: e.EntityType, entityID: e.EntityID}
			groups[k] = g
			groupOrder = append(groupOrder, k)
		}
		return g
	}
	for i, e := range recorder {
		if duplicates[e.ID] {
			g := groupFor(e)
			g.deduped = append(g.deduped, e)
			continue
		}
		candidate := in.Keep != nil && i < keepFrom
		if in.Before != nil {
			if ts, perr := time.Parse(time.RFC3339Nano, e.TS); perr == nil && ts.Before(*in.Before) {
				candidate = true
			}
		}
		if candidate {
			g := groupFor(e)
			g.summarized = append(g.summarized, e)
		}
	}

	// Pass 3: decide groups. A lone summarized event with no
	// duplicates stays (no gain); anything else folds into a summary.
	var deleteIDs []string
	type pendingSummary struct {
		summary CompactSummary
		payload string
		ts      string
	}
	var pending []pendingSummary
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, k := range groupOrder {
		g := groups[k]
		removed := append(append([]store.Event{}, g.summarized...), g.deduped...)
		if len(g.summarized) == 1 && len(g.deduped) == 0 {
			rep.SkippedSingletons++
			continue
		}
		sort.Slice(removed, func(i, j int) bool { return removed[i].TS < removed[j].TS })
		types := map[string]int{}
		for _, e := range removed {
			types[e.Type]++
			rep.ByType[e.Type]++
			deleteIDs = append(deleteIDs, e.ID)
		}
		rep.Compacted += len(g.summarized)
		rep.Deduped += len(g.deduped)
		sum := CompactSummary{
			EntityType: g.entityType, EntityID: g.entityID,
			Removed: len(removed), Summarized: len(g.summarized), Deduped: len(g.deduped),
			FromTS: removed[0].TS, ToTS: removed[len(removed)-1].TS, Types: types,
		}
		rep.Summaries = append(rep.Summaries, sum)
		payload := map[string]any{
			"summary": fmt.Sprintf("compacted %d events (%d summarized, %d identical duplicates) from %s to %s",
				len(removed), len(g.summarized), len(g.deduped), sum.FromTS, sum.ToTS),
			"compacted_count": len(g.summarized),
			"deduped_count":   len(g.deduped),
			"removed_count":   len(removed),
			"from_ts":         sum.FromTS,
			"to_ts":           sum.ToTS,
			"types":           types,
			"compacted_at":    now,
		}
		if in.Before != nil {
			payload["before"] = rep.Before
		}
		if in.Keep != nil {
			payload["keep"] = *in.Keep
		}
		if actor := strings.TrimSpace(in.Actor); actor != "" {
			payload["actor"] = actor
		}
		raw, merr := json.Marshal(payload)
		if merr != nil {
			return CompactReport{}, fmt.Errorf("timeline compact: encode summary: %w", merr)
		}
		// TS = last covered event: the summary sits where the activity
		// it replaces ended; compacted_at carries the real run time.
		pending = append(pending, pendingSummary{summary: sum, payload: string(raw), ts: sum.ToTS})
	}
	rep.SummariesCreated = len(pending)
	rep.Remaining = rep.Scanned - len(deleteIDs) + len(pending)
	rep.Note = "decision/governance events are never compacted; summaries preserve counts by type and the covered range"
	if in.DryRun {
		rep.Note = "dry run: nothing deleted or appended; " + rep.Note
		return rep, nil
	}
	if len(deleteIDs) == 0 {
		return rep, nil
	}
	err = s.store.WithTx(func(stx *store.Store) error {
		deleted, derr := stx.DeleteEvents(deleteIDs)
		if derr != nil {
			return derr
		}
		if deleted != len(deleteIDs) {
			return fmt.Errorf("timeline compact: deleted %d of %d planned events; aborting", deleted, len(deleteIDs))
		}
		for _, p := range pending {
			if _, aerr := stx.AppendEvent(store.Event{
				TS: p.ts, Type: EventTimelineCompacted,
				EntityType: p.summary.EntityType, EntityID: p.summary.EntityID,
				PayloadJSON: p.payload,
			}); aerr != nil {
				return aerr
			}
		}
		return nil
	})
	if err != nil {
		return CompactReport{}, err
	}
	return rep, nil
}
