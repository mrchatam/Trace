package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// Git merge driver for trace/graph.json (#138).
//
// Semantic 3-way merge of seed documents: collections merge by entity
// identity, entities merge field by field (one-side change wins,
// both-same ok, both-different is a conflict), set-like arrays
// (applies_to) merge as sets, events/links/relations union by identity.
// Decision governance is never auto-picked: if one side supersedes or
// retires a decision while the other side edits it, that is a conflict
// even when the edited fields do not overlap. After a clean merge,
// descendants of a newly superseded/retired decision are flagged
// needs_review, mirroring the supersede verb.
//
// Conflict contract (git merge driver): the merged result is written to
// %A with conflicted fields keeping the "ours" value and a top-level
// "_merge_conflicts" report embedded; the driver exits nonzero. Resolve
// by editing the fields, deleting "_merge_conflicts", and `git add`.
// "_merge_conflicts" is deliberately not a valid seed key, so an
// unresolved file cannot be imported silently.

// MergeConflict is one unresolved both-sides change.
type MergeConflict struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
	Field      string `json:"field,omitempty"`
	Reason     string `json:"reason"`
	Base       any    `json:"base,omitempty"`
	Ours       any    `json:"ours,omitempty"`
	Theirs     any    `json:"theirs,omitempty"`
}

// SeedMergeResult is the outcome of MergeSeedDocuments.
type SeedMergeResult struct {
	Merged    []byte
	Conflicts []MergeConflict
	Notes     []string
}

// seedCollections maps collection name -> identity fields. Empty means
// identity is the whole record (union semantics).
var seedCollections = map[string][]string{
	"goals":                     {"id"},
	"tasks":                     {"id"},
	"decisions":                 {"id"},
	"assumptions":               {"id"},
	"discoveries":               {"id"},
	"plan_changes":              {"id"},
	"claims":                    {"id"},
	"evidence":                  {"id"},
	"findings":                  {"id"},
	"alternatives":              {"id"},
	"scopes":                    {"id"},
	"decision_reconsiderations": {"id"},
	"sessions":                  {"id"},
	"actor_claims":              {"id"},
	"events":                    {"id"},
	"links":                     {"rel", "from", "to", "from_id", "to_id"},
	"decision_relations":        {"from_id", "to_id", "kind"},
	"decision_observed_files":   {"decision_id", "path"},
	"transitions":               {},
}

var seedTopOrder = []string{
	"version", "goals", "tasks", "decisions", "assumptions", "discoveries",
	"plan_changes", "claims", "evidence", "links", "findings",
	"alternatives", "scopes", "decision_reconsiderations",
	"decision_relations", "decision_observed_files", "sessions", "actor_claims",
	"exported_at_commit", "transitions", "events", "_merge_conflicts",
}

var seedFieldOrder = []string{
	"id", "short_id", "title", "body", "goal_id", "parent_id", "layer",
	"rule", "decided_by", "decided_by_model", "session_id",
	"parent_session_id", "spawned_by", "confidence", "change_authority",
	"lifecycle", "superseded_by_id", "needs_review", "applies_to",
	"decision_id", "impact_class", "kind", "uncertainty", "recommended",
	"rel", "from", "to", "from_id", "to_id", "source_type", "slug",
	"actor", "model", "started_at", "ended_at", "summary", "path",
	"first_seen_at", "last_seen_at", "touch_count", "last_commit",
	"last_source", "ts", "type", "entity_type", "entity_id", "payload",
	"trigger", "status", "reason", "related_type", "related_id",
	"reconsider_at", "task_id", "note", "claimed_at", "expires_at",
	"allow_done", "as_operator",
	"created_at", "updated_at",
}

func parseSeedDoc(data []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, nil
	}
	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if doc == nil {
		doc = map[string]any{}
	}
	return doc, nil
}

// MergeSeedDocuments 3-way merges seed JSON documents.
func MergeSeedDocuments(baseData, oursData, theirsData []byte) (SeedMergeResult, error) {
	base, err := parseSeedDoc(baseData)
	if err != nil {
		return SeedMergeResult{}, fmt.Errorf("merge-driver: ancestor: %w", err)
	}
	ours, err := parseSeedDoc(oursData)
	if err != nil {
		return SeedMergeResult{}, fmt.Errorf("merge-driver: ours: %w", err)
	}
	theirs, err := parseSeedDoc(theirsData)
	if err != nil {
		return SeedMergeResult{}, fmt.Errorf("merge-driver: theirs: %w", err)
	}
	m := &driverMerger{}
	merged := map[string]any{}
	keys := map[string]bool{}
	for _, d := range []map[string]any{base, ours, theirs} {
		for k := range d {
			keys[k] = true
		}
	}
	delete(keys, "_merge_conflicts")
	for k := range keys {
		bv, bok := base[k]
		ov, ook := ours[k]
		tv, tok := theirs[k]
		if _, isColl := seedCollections[k]; isColl {
			merged[k] = m.mergeCollection(k, asList(bv), asList(ov), asList(tv))
			continue
		}
		if k == "exported_at_commit" {
			// Non-semantic provenance stamp: never a conflict.
			if ook {
				merged[k] = ov
			} else if tok {
				merged[k] = tv
			}
			continue
		}
		if v, ok := m.mergeValue(k, "", "", bv, bok, ov, ook, tv, tok); ok {
			merged[k] = v
		}
	}
	m.remapShortIDCollisions(merged)
	propagateNeedsReview(base, merged)
	if len(m.conflicts) > 0 {
		report := make([]any, 0, len(m.conflicts))
		for _, c := range m.conflicts {
			b, _ := json.Marshal(c)
			var v any
			_ = json.Unmarshal(b, &v)
			report = append(report, v)
		}
		merged["_merge_conflicts"] = report
	}
	out, err := marshalOrdered(merged)
	if err != nil {
		return SeedMergeResult{}, err
	}
	return SeedMergeResult{Merged: out, Conflicts: m.conflicts, Notes: m.notes}, nil
}

type driverMerger struct {
	conflicts []MergeConflict
	notes     []string
}

func asList(v any) []any {
	if l, ok := v.([]any); ok {
		return l
	}
	return nil
}

func identityOf(coll string, rec any) string {
	fields := seedCollections[coll]
	m, ok := rec.(map[string]any)
	if !ok || len(fields) == 0 {
		b, _ := json.Marshal(rec)
		return string(b)
	}
	parts := make([]string, len(fields))
	for i, f := range fields {
		parts[i] = fmt.Sprintf("%v", m[f])
	}
	return strings.Join(parts, "\x00")
}

func indexByID(coll string, list []any) (map[string]any, []string) {
	idx := map[string]any{}
	var order []string
	for _, rec := range list {
		id := identityOf(coll, rec)
		if _, dup := idx[id]; !dup {
			order = append(order, id)
		}
		idx[id] = rec
	}
	return idx, order
}

func (m *driverMerger) mergeCollection(coll string, base, ours, theirs []any) []any {
	bIdx, bOrder := indexByID(coll, base)
	oIdx, oOrder := indexByID(coll, ours)
	tIdx, tOrder := indexByID(coll, theirs)
	// Deterministic order: base order, then ours additions, then theirs.
	var order []string
	seen := map[string]bool{}
	for _, list := range [][]string{bOrder, oOrder, tOrder} {
		for _, id := range list {
			if !seen[id] {
				seen[id] = true
				order = append(order, id)
			}
		}
	}
	var out []any
	for _, id := range order {
		bv, bok := bIdx[id]
		ov, ook := oIdx[id]
		tv, tok := tIdx[id]
		switch {
		case bok && !ook && !tok:
			// Deleted both sides.
		case bok && !ook: // ours deleted
			if !reflect.DeepEqual(bv, tv) {
				m.conflicts = append(m.conflicts, MergeConflict{Collection: coll, ID: displayID(id), Reason: "deleted by ours, modified by theirs", Base: bv, Theirs: tv})
				out = append(out, tv)
			}
		case bok && !tok: // theirs deleted
			if !reflect.DeepEqual(bv, ov) {
				m.conflicts = append(m.conflicts, MergeConflict{Collection: coll, ID: displayID(id), Reason: "modified by ours, deleted by theirs", Base: bv, Ours: ov})
				out = append(out, ov)
			}
		case !bok && ook && !tok:
			out = append(out, ov)
		case !bok && !ook && tok:
			out = append(out, tv)
		default:
			out = append(out, m.mergeRecord(coll, id, bv, bok, ov, tv))
		}
	}
	if coll == "events" {
		sort.SliceStable(out, func(i, j int) bool {
			a, _ := out[i].(map[string]any)
			b, _ := out[j].(map[string]any)
			if a["ts"] != b["ts"] {
				return fmt.Sprintf("%v", a["ts"]) < fmt.Sprintf("%v", b["ts"])
			}
			return fmt.Sprintf("%v", a["id"]) < fmt.Sprintf("%v", b["id"])
		})
	}
	if out == nil {
		out = []any{}
	}
	return out
}

func displayID(id string) string {
	return strings.ReplaceAll(id, "\x00", "|")
}

func (m *driverMerger) mergeRecord(coll, id string, base any, hasBase bool, ours, theirs any) any {
	if reflect.DeepEqual(ours, theirs) {
		return ours
	}
	if hasBase && reflect.DeepEqual(base, ours) {
		return theirs
	}
	if hasBase && reflect.DeepEqual(base, theirs) {
		return ours
	}
	bm, _ := base.(map[string]any)
	om, ook := ours.(map[string]any)
	tm, tok := theirs.(map[string]any)
	if !ook || !tok {
		m.conflicts = append(m.conflicts, MergeConflict{Collection: coll, ID: displayID(id), Reason: "both sides changed record differently", Base: base, Ours: ours, Theirs: theirs})
		return ours
	}
	if coll == "decisions" && hasBase {
		if reason := governanceClash(bm, om, tm); reason != "" {
			m.conflicts = append(m.conflicts, MergeConflict{Collection: coll, ID: displayID(id), Reason: reason, Base: base, Ours: ours, Theirs: theirs})
			return ours
		}
	}
	if coll == "decision_observed_files" {
		return mergeObserved(bm, om, tm)
	}
	merged := map[string]any{}
	keys := map[string]bool{}
	for _, d := range []map[string]any{bm, om, tm} {
		for k := range d {
			keys[k] = true
		}
	}
	for k := range keys {
		bv, bok := bm[k]
		ov, ook2 := om[k]
		tv, tok2 := tm[k]
		if v, ok := m.mergeValue(coll, id, k, bv, bok, ov, ook2, tv, tok2); ok {
			merged[k] = v
		}
	}
	return merged
}

// governanceClash reports a supersede/retire-vs-edit clash: one side
// changed lifecycle/superseded_by_id/change_authority while the
// other side changed anything else. Governance outcomes — including
// who may change a decision — are never auto-picked.
func governanceClash(base, ours, theirs map[string]any) string {
	gov := func(side map[string]any) bool {
		return !reflect.DeepEqual(base["lifecycle"], side["lifecycle"]) ||
			!reflect.DeepEqual(base["superseded_by_id"], side["superseded_by_id"]) ||
			!reflect.DeepEqual(base["change_authority"], side["change_authority"])
	}
	changed := func(side map[string]any) bool { return !reflect.DeepEqual(base, side) }
	switch {
	case gov(ours) && changed(theirs) && !gov(theirs):
		return "ours superseded/retired this decision while theirs edited it; governance change is never auto-merged"
	case gov(theirs) && changed(ours) && !gov(ours):
		return "theirs superseded/retired this decision while ours edited it; governance change is never auto-merged"
	case gov(ours) && gov(theirs):
		return "both sides changed lifecycle/superseded_by_id/change_authority differently"
	}
	return ""
}

// mergeObserved combines observed-affects rows arithmetically:
// touch_count sums both sides' deltas, first_seen is the min,
// last_seen/commit/source come from the later touch.
func mergeObserved(base, ours, theirs map[string]any) any {
	out := map[string]any{}
	for k, v := range ours {
		out[k] = v
	}
	num := func(m map[string]any, k string) float64 {
		f, _ := m[k].(float64)
		return f
	}
	out["touch_count"] = num(base, "touch_count") +
		(num(ours, "touch_count") - num(base, "touch_count")) +
		(num(theirs, "touch_count") - num(base, "touch_count"))
	str := func(m map[string]any, k string) string { s, _ := m[k].(string); return s }
	first := str(ours, "first_seen_at")
	if t := str(theirs, "first_seen_at"); t != "" && (first == "" || t < first) {
		first = t
	}
	out["first_seen_at"] = first
	if str(theirs, "last_seen_at") > str(ours, "last_seen_at") {
		out["last_seen_at"] = theirs["last_seen_at"]
		out["last_commit"] = theirs["last_commit"]
		out["last_source"] = theirs["last_source"]
	}
	for k, v := range out {
		if v == nil || v == "" {
			delete(out, k)
		}
	}
	return out
}

// mergeValue 3-way merges one field. Returns (value, present).
func (m *driverMerger) mergeValue(coll, id, field string, bv any, bok bool, ov any, ook bool, tv any, tok bool) (any, bool) {
	if ook && tok && reflect.DeepEqual(ov, tv) {
		return ov, true
	}
	if bok && ook && reflect.DeepEqual(bv, ov) {
		return tv, tok
	}
	if bok && tok && reflect.DeepEqual(bv, tv) {
		return ov, ook
	}
	if !bok && ook && !tok {
		return ov, true
	}
	if !bok && !ook && tok {
		return tv, true
	}
	if bok && !ook && !tok {
		return nil, false
	}
	// Both sides changed (or added) differently.
	if oa, ok1 := ov.([]any); ok1 {
		if ta, ok2 := tv.([]any); ok2 {
			if merged, ok := mergeSet(asList(bv), oa, ta); ok {
				return merged, true
			}
		}
	}
	if om, ok1 := ov.(map[string]any); ok1 {
		if tm, ok2 := tv.(map[string]any); ok2 {
			bm, _ := bv.(map[string]any)
			merged := map[string]any{}
			keys := map[string]bool{}
			for _, d := range []map[string]any{bm, om, tm} {
				for k := range d {
					keys[k] = true
				}
			}
			for k := range keys {
				b2, bok2 := bm[k]
				o2, ook2 := om[k]
				t2, tok2 := tm[k]
				if v, ok := m.mergeValue(coll, id, field+"."+k, b2, bok2, o2, ook2, t2, tok2); ok {
					merged[k] = v
				}
			}
			return merged, true
		}
	}
	m.conflicts = append(m.conflicts, MergeConflict{
		Collection: coll, ID: displayID(id), Field: field,
		Reason: "both sides changed field differently",
		Base:   bv, Ours: ov, Theirs: tv,
	})
	if ook {
		return ov, true
	}
	return tv, tok
}

// mergeSet merges scalar arrays as sets: base minus deletions from
// either side, plus additions from both. Non-scalar arrays union by
// canonical JSON.
func mergeSet(base, ours, theirs []any) ([]any, bool) {
	key := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	in := func(list []any, k string) bool {
		for _, v := range list {
			if key(v) == k {
				return true
			}
		}
		return false
	}
	var out []any
	seen := map[string]bool{}
	add := func(v any) {
		if k := key(v); !seen[k] {
			seen[k] = true
			out = append(out, v)
		}
	}
	for _, v := range base {
		if in(ours, key(v)) && in(theirs, key(v)) {
			add(v)
		}
	}
	for _, v := range ours {
		if !in(base, key(v)) {
			add(v)
		}
	}
	for _, v := range theirs {
		if !in(base, key(v)) {
			add(v)
		}
	}
	if out == nil {
		out = []any{}
	}
	return out, true
}

// remapShortIDCollisions renumbers duplicate short ids (two branches
// allocating D28 independently). References use UUIDs, so renumbering
// the later record is safe; the first (base/ours order) keeps its id.
func (m *driverMerger) remapShortIDCollisions(doc map[string]any) {
	for _, coll := range []string{"decisions", "tasks", "goals"} {
		list := asList(doc[coll])
		maxN := map[string]int{}
		seen := map[string]bool{}
		for _, rec := range list {
			rm, _ := rec.(map[string]any)
			sid, _ := rm["short_id"].(string)
			if sid == "" {
				continue
			}
			prefix, n := splitShortID(sid)
			if n > maxN[prefix] {
				maxN[prefix] = n
			}
			seen[sid] = true
		}
		kept := map[string]bool{}
		for _, rec := range list {
			rm, _ := rec.(map[string]any)
			sid, _ := rm["short_id"].(string)
			if sid == "" {
				continue
			}
			if !kept[sid] {
				kept[sid] = true
				continue
			}
			prefix, _ := splitShortID(sid)
			for {
				maxN[prefix]++
				cand := prefix + strconv.Itoa(maxN[prefix])
				if !seen[cand] {
					seen[cand] = true
					kept[cand] = true
					rm["short_id"] = cand
					m.notes = append(m.notes, fmt.Sprintf("%s %v: short_id %s already allocated on the other branch, renumbered to %s", coll, rm["id"], sid, cand))
					break
				}
			}
		}
	}
}

func splitShortID(sid string) (string, int) {
	i := len(sid)
	for i > 0 && sid[i-1] >= '0' && sid[i-1] <= '9' {
		i--
	}
	n, _ := strconv.Atoi(sid[i:])
	return sid[:i], n
}

// propagateNeedsReview flags accepted descendants of decisions that
// became superseded/retired in the merge (vs ancestor), mirroring the
// supersede verb's descendant flagging.
func propagateNeedsReview(base, merged map[string]any) {
	baseDec := map[string]map[string]any{}
	for _, rec := range asList(base["decisions"]) {
		if rm, ok := rec.(map[string]any); ok {
			baseDec[fmt.Sprintf("%v", rm["id"])] = rm
		}
	}
	decisions := asList(merged["decisions"])
	byID := map[string]map[string]any{}
	children := map[string][]map[string]any{}
	for _, rec := range decisions {
		rm, ok := rec.(map[string]any)
		if !ok {
			continue
		}
		byID[fmt.Sprintf("%v", rm["id"])] = rm
		if p, _ := rm["parent_id"].(string); p != "" {
			children[p] = append(children[p], rm)
		}
	}
	var flag func(rm map[string]any, seen map[string]bool)
	flag = func(rm map[string]any, seen map[string]bool) {
		id := fmt.Sprintf("%v", rm["id"])
		if seen[id] {
			return
		}
		seen[id] = true
		if lc, _ := rm["lifecycle"].(string); lc == "" || lc == "accepted" {
			rm["needs_review"] = true
		}
		for _, c := range children[id] {
			flag(c, seen)
		}
	}
	for id, rm := range byID {
		lc, _ := rm["lifecycle"].(string)
		if lc != "superseded" && lc != "retired" {
			continue
		}
		blc := ""
		if b := baseDec[id]; b != nil {
			blc, _ = b["lifecycle"].(string)
		}
		if blc == lc {
			continue // already terminal in ancestor; flags already applied there
		}
		seen := map[string]bool{id: true}
		for _, c := range children[id] {
			flag(c, seen)
		}
		// Children reparented to the successor by the superseding side
		// were descendants in the ancestor; flag them too.
		if succ, _ := rm["superseded_by_id"].(string); succ != "" {
			for _, rec := range asList(base["decisions"]) {
				bm, _ := rec.(map[string]any)
				if bm != nil && bm["parent_id"] == id {
					if cur := byID[fmt.Sprintf("%v", bm["id"])]; cur != nil {
						flag(cur, seen)
					}
				}
			}
		}
	}
}

// marshalOrdered renders JSON with seed field order (unknown keys
// sorted after known ones), 2-space indent, trailing newline — close
// to seed export formatting so merges do not reformat the whole file.
func marshalOrdered(doc map[string]any) ([]byte, error) {
	var buf bytes.Buffer
	if err := writeOrdered(&buf, doc, 0, seedTopOrder); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func orderedKeys(m map[string]any, priority []string) []string {
	rank := map[string]int{}
	for i, k := range priority {
		rank[k] = i
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		ri, iok := rank[keys[i]]
		rj, jok := rank[keys[j]]
		switch {
		case iok && jok:
			return ri < rj
		case iok:
			return true
		case jok:
			return false
		default:
			return keys[i] < keys[j]
		}
	})
	return keys
}

func writeOrdered(buf *bytes.Buffer, v any, depth int, priority []string) error {
	indent := strings.Repeat("  ", depth)
	inner := strings.Repeat("  ", depth+1)
	switch t := v.(type) {
	case map[string]any:
		if len(t) == 0 {
			buf.WriteString("{}")
			return nil
		}
		buf.WriteString("{\n")
		keys := orderedKeys(t, priority)
		for i, k := range keys {
			kb, _ := json.Marshal(k)
			buf.WriteString(inner)
			buf.Write(kb)
			buf.WriteString(": ")
			if err := writeOrdered(buf, t[k], depth+1, seedFieldOrder); err != nil {
				return err
			}
			if i < len(keys)-1 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(indent + "}")
	case []any:
		if len(t) == 0 {
			buf.WriteString("[]")
			return nil
		}
		buf.WriteString("[\n")
		for i, e := range t {
			buf.WriteString(inner)
			if err := writeOrdered(buf, e, depth+1, seedFieldOrder); err != nil {
				return err
			}
			if i < len(t)-1 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(indent + "]")
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		buf.Write(b)
	}
	return nil
}
