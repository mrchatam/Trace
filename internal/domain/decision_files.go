package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mrchatam/Trace/internal/store"
)

// Decision files: one markdown file per decision, for reviewable
// diffs in git (ADR-style) alongside the canonical seed graph.
//
//	trace decisions export-files <dir>
//	trace decisions import-files <dir> [--dry-run] [--by <actor>]
//
// File format (frontmatter keys alphabetical; lists sorted; no
// export-time timestamps, so re-export of an unchanged store is
// byte-identical):
//
//	---
//	applies_to:
//	  - "auth/**"
//	authority: "user"
//	created_at: "2026-12-26T00:00:00Z"
//	decided_by: "user:ali"
//	layer: 1
//	lifecycle: "accepted"
//	needs_review: false
//	parent: "D1"
//	relations:
//	  - "constrains:D4"
//	short_id: "D7"
//	superseded_by: ""
//	title: "Unified auth"
//	uuid: "…"
//	---
//
//	# D7 Unified auth
//
//	## Rule
//
//	<rule>
//
//	## Why
//
//	<why>
//
//	## Status
//
//	- Accepted; binds like a rule.
//
// The frontmatter is authoritative for title/identity; the H1 is a
// reading aid and must agree with it. The Status section is derived
// (lifecycle/needs_review/provisional) and ignored on import.
// Rule/why are trimmed on import and may not contain "## " heading
// lines (export fails closed naming the decision rather than writing
// a file that would not parse back).
//
// Import merge semantics mirror `seed import --merge`, never a
// silent overwrite: match by uuid, then short_id; identical is a
// no-op; differing is a reported conflict (stored row untouched,
// other records still apply, CLI exits nonzero); new records insert
// preserving uuid/short_id/created_at. Absent frontmatter keys are
// unspecified (ignored for existing records, defaulted for new
// ones), so a hand-written file may omit uuid/short_id/created_at.
// Parent/relation/superseded_by refs resolve by short id within the
// file set first, then the store (uuid refs also accepted).
//
// Governance on create: the importing actor (--by, else config
// actor) is checked like `decide`. An agent may create
// agent/provisional decisions and user-authority *proposals*, but
// restoring a new accepted/superseded/retired/rejected
// user-authority record requires a user actor (plus a signature
// when a user key is configured) — an agent cannot mint a
// user-locked rule by importing a file either. A file with no
// lifecycle key is a fresh capture and gets the decide outcome
// (agent + user authority → proposed).
//
// Decision files are NOT the canonical store: they carry decisions
// only — no tasks/goals/links, discoveries, findings/alternatives,
// reconsiderations, or flight-recorder events. trace/graph.json
// (seed export, events included) remains canonical; decision files
// are the human-reviewable projection of the decision layer.

// DecisionFileContent is one exported file (name + exact bytes).
type DecisionFileContent struct {
	Name    string
	Content string
}

// DecisionFileRelation is one typed edge as written in a file:
// kind + target ref (short id preferred, uuid fallback).
type DecisionFileRelation struct {
	Kind  string
	ToRef string
}

// DecisionFile is a parsed decision file. Present records which
// frontmatter keys / body sections were actually written, so absent
// (unspecified) stays distinct from present-but-empty.
type DecisionFile struct {
	Name            string
	ShortID         string
	UUID            string
	Title           string
	Layer           int
	Authority       string
	Lifecycle       string
	ParentRef       string
	SupersededByRef string
	DecidedBy       string
	CreatedAt       string
	NeedsReview     bool
	AppliesTo       []string
	Relations       []DecisionFileRelation
	Rule            string
	Why             string
	present         map[string]bool
}

// Has reports whether key was present in the file (frontmatter key,
// or "rule"/"why" for body sections).
func (f DecisionFile) Has(key string) bool { return f.present[key] }

var decisionFileKeys = map[string]bool{
	"applies_to": true, "authority": true, "created_at": true,
	"decided_by": true, "layer": true, "lifecycle": true,
	"needs_review": true, "parent": true, "relations": true,
	"short_id": true, "superseded_by": true, "title": true,
	"uuid": true,
}

// decisionSlug is the filename slug: lowercase ASCII words joined by
// single hyphens, capped so filenames stay short. Deterministic.
func decisionSlug(title string) string {
	var b strings.Builder
	lastDash := true // suppress leading dash
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
		if b.Len() >= 60 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		return "decision"
	}
	return slug
}

func quoteYAMLString(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

// ExportDecisionFiles renders every decision (all lifecycles —
// history included) as one markdown file, ordered by short-id
// number. Rendering is deterministic: sorted keys/lists, stable
// created_at from the row, no export timestamp.
func (s *Service) ExportDecisionFiles() ([]DecisionFileContent, error) {
	all, err := s.store.ListDecisions()
	if err != nil {
		return nil, err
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
	byID := map[string]store.Decision{}
	for _, d := range all {
		byID[d.ID] = d
	}
	// refOf renders a decision reference as its short id when it has
	// one (the human handle files resolve by), else its uuid.
	refOf := func(id string) string {
		if id == "" {
			return ""
		}
		if d, ok := byID[id]; ok && d.ShortID != "" {
			return d.ShortID
		}
		return id
	}
	relsBy := map[string][]DecisionFileRelation{}
	for _, r := range rels {
		relsBy[r.FromID] = append(relsBy[r.FromID], DecisionFileRelation{
			Kind: r.Kind, ToRef: refOf(r.ToID),
		})
	}
	sort.Slice(all, func(i, j int) bool {
		if shortNum(all[i].ShortID) != shortNum(all[j].ShortID) {
			return shortNum(all[i].ShortID) < shortNum(all[j].ShortID)
		}
		return all[i].ID < all[j].ID
	})
	out := make([]DecisionFileContent, 0, len(all))
	for _, d := range all {
		for _, field := range []struct{ name, text string }{
			{"rule", d.Rule}, {"why", d.Body},
		} {
			for _, line := range strings.Split(field.text, "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "## ") {
					return nil, &ErrValidation{Msg: fmt.Sprintf(
						"decisions export-files: %s %s contains a \"## \" heading line, which the decision-file format cannot round-trip; reword it or keep this decision in graph.json only",
						shortLabel(d), field.name)}
				}
			}
		}
		applies := append([]string{}, scopesBy[d.ID]...)
		sort.Strings(applies)
		relations := append([]DecisionFileRelation{}, relsBy[d.ID]...)
		sort.Slice(relations, func(i, j int) bool {
			if relations[i].Kind != relations[j].Kind {
				return relations[i].Kind < relations[j].Kind
			}
			return relations[i].ToRef < relations[j].ToRef
		})
		prefix := d.ShortID
		if prefix == "" {
			// Pre-short-id legacy row: uuid prefix keeps the name
			// unique and stable; frontmatter short_id stays empty.
			prefix = d.ID
			if len(prefix) > 8 {
				prefix = prefix[:8]
			}
		}
		out = append(out, DecisionFileContent{
			Name:    prefix + "-" + decisionSlug(d.Title) + ".md",
			Content: renderDecisionFile(d, applies, relations, refOf),
		})
	}
	return out, nil
}

func renderDecisionFile(d store.Decision, applies []string, relations []DecisionFileRelation, refOf func(string) string) string {
	var b strings.Builder
	b.WriteString("---\n")
	writeList := func(key string, items []string) {
		if len(items) == 0 {
			fmt.Fprintf(&b, "%s: []\n", key)
			return
		}
		fmt.Fprintf(&b, "%s:\n", key)
		for _, item := range items {
			fmt.Fprintf(&b, "  - %s\n", quoteYAMLString(item))
		}
	}
	writeList("applies_to", applies)
	fmt.Fprintf(&b, "authority: %s\n", quoteYAMLString(d.ChangeAuthority))
	fmt.Fprintf(&b, "created_at: %s\n", quoteYAMLString(d.CreatedAt))
	fmt.Fprintf(&b, "decided_by: %s\n", quoteYAMLString(d.DecidedBy))
	fmt.Fprintf(&b, "layer: %d\n", d.Layer)
	fmt.Fprintf(&b, "lifecycle: %s\n", quoteYAMLString(d.Lifecycle))
	fmt.Fprintf(&b, "needs_review: %v\n", d.NeedsReview)
	fmt.Fprintf(&b, "parent: %s\n", quoteYAMLString(refOf(d.ParentID)))
	relStrings := make([]string, len(relations))
	for i, r := range relations {
		relStrings[i] = r.Kind + ":" + r.ToRef
	}
	writeList("relations", relStrings)
	fmt.Fprintf(&b, "short_id: %s\n", quoteYAMLString(d.ShortID))
	fmt.Fprintf(&b, "superseded_by: %s\n", quoteYAMLString(refOf(d.SupersededByID)))
	fmt.Fprintf(&b, "title: %s\n", quoteYAMLString(d.Title))
	fmt.Fprintf(&b, "uuid: %s\n", quoteYAMLString(d.ID))
	b.WriteString("---\n\n")
	heading := strings.Join(strings.Fields(d.Title), " ")
	if d.ShortID != "" {
		fmt.Fprintf(&b, "# %s %s\n", d.ShortID, heading)
	} else {
		fmt.Fprintf(&b, "# %s\n", heading)
	}
	writeSection := func(name, text string) {
		fmt.Fprintf(&b, "\n## %s\n", name)
		if strings.TrimSpace(text) != "" {
			fmt.Fprintf(&b, "\n%s\n", strings.TrimSpace(text))
		}
	}
	writeSection("Rule", d.Rule)
	writeSection("Why", d.Body)
	b.WriteString("\n## Status\n\n")
	for _, note := range decisionStatusNotes(d, refOf) {
		fmt.Fprintf(&b, "- %s\n", note)
	}
	return b.String()
}

func decisionStatusNotes(d store.Decision, refOf func(string) string) []string {
	var notes []string
	switch d.Lifecycle {
	case store.LifecycleAccepted:
		if d.ChangeAuthority == store.AuthorityProvisional {
			notes = append(notes, "Accepted but provisional — undecided placeholder; refine freely.")
		} else {
			notes = append(notes, "Accepted; binds like a rule.")
		}
	case store.LifecycleProposed:
		notes = append(notes, "Proposed; does not bind until accepted (the current rule, if any, still binds).")
	case store.LifecycleSuperseded:
		note := "Superseded; history only, does not govern."
		if d.SupersededByID != "" {
			note = fmt.Sprintf("Superseded by %s; history only, does not govern.", refOf(d.SupersededByID))
		}
		notes = append(notes, note)
	case store.LifecycleRetired:
		notes = append(notes, "Retired; no longer governs, history kept.")
	case store.LifecycleRejected:
		notes = append(notes, "Rejected proposal; never governed.")
	default:
		notes = append(notes, "Lifecycle: "+d.Lifecycle+".")
	}
	if d.NeedsReview {
		notes = append(notes, "Needs review: an ancestor changed; re-confirm before relying on it.")
	}
	if strings.TrimSpace(d.Rule) == "" {
		notes = append(notes, "No rule recorded (legacy decision); title/why only.")
	}
	return notes
}

// ParseDecisionFile parses one decision file. Errors name the file
// (and line where applicable); unknown frontmatter keys are errors,
// like seed import's unknown top-level keys.
func ParseDecisionFile(name, content string) (DecisionFile, error) {
	f := DecisionFile{Name: name, present: map[string]bool{}}
	fail := func(format string, args ...any) (DecisionFile, error) {
		return DecisionFile{}, &ErrValidation{Msg: fmt.Sprintf(
			"decisions import-files: %s: %s", name, fmt.Sprintf(format, args...))}
	}
	content = strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(content, "---\n") {
		return fail("missing frontmatter (file must start with ---)")
	}
	rest := content[len("---\n"):]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		return fail("unterminated frontmatter (missing closing ---)")
	}
	frontmatter, body := rest[:end], rest[end+len("\n---\n"):]

	scalars := map[string]string{}
	lists := map[string][]string{}
	var listKey string
	for i, line := range strings.Split(frontmatter, "\n") {
		lineNo := i + 2 // 1-based, after opening ---
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.HasPrefix(line, "  - ") || strings.HasPrefix(line, "- ") {
			if listKey == "" {
				return fail("line %d: list item outside any list key", lineNo)
			}
			item, err := parseYAMLScalar(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "-")))
			if err != nil {
				return fail("line %d: %v", lineNo, err)
			}
			lists[listKey] = append(lists[listKey], item)
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			return fail("line %d: want key: value, got %q", lineNo, line)
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if !decisionFileKeys[key] {
			return fail("line %d: unknown frontmatter key %q", lineNo, key)
		}
		if f.present[key] {
			return fail("line %d: duplicate frontmatter key %q", lineNo, key)
		}
		f.present[key] = true
		listKey = ""
		switch {
		case value == "":
			// Block list follows (or an empty list).
			listKey = key
			lists[key] = []string{}
		case value == "[]":
			lists[key] = []string{}
		default:
			scalar, err := parseYAMLScalar(value)
			if err != nil {
				return fail("line %d: %s: %v", lineNo, key, err)
			}
			scalars[key] = scalar
		}
	}
	// A block-list key with no items and no [] is present-but-empty
	// only for list keys; for scalar keys `key:` alone is empty.
	for key := range lists {
		if key != "applies_to" && key != "relations" {
			if len(lists[key]) > 0 {
				return fail("%s must be a scalar, not a list", key)
			}
			scalars[key] = ""
			delete(lists, key)
		}
	}
	for _, key := range []string{"applies_to", "relations"} {
		if scalar, ok := scalars[key]; ok {
			// Hand-written convenience: comma-separated scalar.
			items := []string{}
			for _, item := range strings.Split(scalar, ",") {
				if item = strings.TrimSpace(item); item != "" {
					items = append(items, item)
				}
			}
			lists[key] = items
			delete(scalars, key)
		}
	}

	f.ShortID = strings.ToUpper(strings.TrimSpace(scalars["short_id"]))
	if f.ShortID != "" && !store.ValidShortID(EntityDecision, f.ShortID) {
		return fail("short_id %q must look like D<n>", scalars["short_id"])
	}
	f.UUID = strings.TrimSpace(scalars["uuid"])
	f.Title = scalars["title"]
	f.Authority = strings.ToLower(strings.TrimSpace(scalars["authority"]))
	if f.Authority == "" {
		delete(f.present, "authority")
	} else if _, err := normalizeAuthority(f.Authority, 0, ""); err != nil {
		return fail("authority %q must be user|agent|provisional", f.Authority)
	}
	f.Lifecycle = strings.ToLower(strings.TrimSpace(scalars["lifecycle"]))
	if f.Lifecycle == "" {
		delete(f.present, "lifecycle")
	} else {
		switch f.Lifecycle {
		case store.LifecycleProposed, store.LifecycleAccepted,
			store.LifecycleSuperseded, store.LifecycleRejected,
			store.LifecycleRetired:
		default:
			return fail("lifecycle %q must be proposed|accepted|superseded|rejected|retired", f.Lifecycle)
		}
	}
	if raw, ok := scalars["layer"]; ok {
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || n < 0 {
			return fail("layer %q must be an integer >= 0", raw)
		}
		f.Layer = n
	} else if f.present["layer"] {
		return fail("layer must be an integer >= 0")
	}
	if raw, ok := scalars["needs_review"]; ok {
		b, err := strconv.ParseBool(strings.TrimSpace(raw))
		if err != nil {
			return fail("needs_review %q must be true|false", raw)
		}
		f.NeedsReview = b
	}
	f.ParentRef = strings.TrimSpace(scalars["parent"])
	f.SupersededByRef = strings.TrimSpace(scalars["superseded_by"])
	f.DecidedBy = scalars["decided_by"]
	f.CreatedAt = strings.TrimSpace(scalars["created_at"])
	if f.CreatedAt == "" {
		delete(f.present, "created_at")
	} else if _, err := time.Parse(time.RFC3339, f.CreatedAt); err != nil {
		return fail("created_at %q must be RFC3339", f.CreatedAt)
	}
	if items, ok := lists["applies_to"]; ok {
		seen := map[string]bool{}
		for _, item := range items {
			item = strings.TrimSpace(item)
			if item != "" && !seen[item] {
				seen[item] = true
				f.AppliesTo = append(f.AppliesTo, item)
			}
		}
		sort.Strings(f.AppliesTo)
	}
	if items, ok := lists["relations"]; ok {
		seen := map[DecisionFileRelation]bool{}
		for _, item := range items {
			kind, to, found := strings.Cut(strings.TrimSpace(item), ":")
			kind, to = strings.TrimSpace(kind), strings.TrimSpace(to)
			if !found || to == "" || !validRelationKind(kind) {
				return fail("relation %q must be kind:ref with kind refines|constrains|depends_on|conflicts_with|supersedes", item)
			}
			rel := DecisionFileRelation{Kind: kind, ToRef: to}
			if !seen[rel] {
				seen[rel] = true
				f.Relations = append(f.Relations, rel)
			}
		}
		sort.Slice(f.Relations, func(i, j int) bool {
			if f.Relations[i].Kind != f.Relations[j].Kind {
				return f.Relations[i].Kind < f.Relations[j].Kind
			}
			return f.Relations[i].ToRef < f.Relations[j].ToRef
		})
	}

	// Body: optional H1, then ## Rule / ## Why / ## Status in order.
	section := ""
	var ruleLines, whyLines []string
	headingTitle := ""
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") {
			name := strings.TrimSpace(strings.TrimPrefix(trimmed, "## "))
			switch strings.ToLower(name) {
			case "rule", "why", "status":
				section = strings.ToLower(name)
				if section == "rule" || section == "why" {
					if f.present[section] {
						return fail("duplicate ## %s section", name)
					}
					f.present[section] = true
				}
			default:
				return fail("unknown section %q (want ## Rule, ## Why, ## Status)", trimmed)
			}
			continue
		}
		if section == "" {
			if trimmed == "" {
				continue
			}
			if strings.HasPrefix(trimmed, "# ") && headingTitle == "" {
				headingTitle = strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
				continue
			}
			return fail("prose before ## Rule would be lost on import: %q (put it in ## Why)", trimmed)
		}
		switch section {
		case "rule":
			ruleLines = append(ruleLines, line)
		case "why":
			whyLines = append(whyLines, line)
		}
	}
	f.Rule = strings.TrimSpace(strings.Join(ruleLines, "\n"))
	f.Why = strings.TrimSpace(strings.Join(whyLines, "\n"))

	if headingTitle != "" && f.ShortID != "" {
		headingTitle = strings.TrimSpace(strings.TrimPrefix(headingTitle, f.ShortID+" "))
	}
	if strings.TrimSpace(f.Title) == "" {
		f.Title = headingTitle
		if f.Title != "" {
			f.present["title"] = true
		}
	} else if headingTitle != "" &&
		strings.Join(strings.Fields(headingTitle), " ") != strings.Join(strings.Fields(f.Title), " ") {
		return fail("heading %q disagrees with frontmatter title %q (frontmatter is authoritative; fix one)", headingTitle, f.Title)
	}
	if strings.TrimSpace(f.Title) == "" {
		return fail("title is required (frontmatter title or # heading)")
	}
	return f, nil
}

// parseYAMLScalar accepts JSON/YAML double-quoted, YAML
// single-quoted, or bare scalars.
func parseYAMLScalar(value string) (string, error) {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "\"") {
		var s string
		if err := json.Unmarshal([]byte(value), &s); err != nil {
			return "", fmt.Errorf("bad quoted string %q", value)
		}
		return s, nil
	}
	if strings.HasPrefix(value, "'") && strings.HasSuffix(value, "'") && len(value) >= 2 {
		return strings.ReplaceAll(value[1:len(value)-1], "''", "'"), nil
	}
	return value, nil
}

// DecisionFileImportOptions controls ImportDecisionFiles.
type DecisionFileImportOptions struct {
	// Actor is the importing actor (--by / config actor) used for
	// governance validation of new records. Empty = agent actor.
	Actor string
	// DryRun plans and reports without writing.
	DryRun bool
	// Sign, when set, signs user-authority creates (CLI key lookup).
	Sign func(UserAction) string
}

// DecisionFileConflict is one matched record whose file content
// differs from the stored row. The stored row was not modified.
type DecisionFileConflict struct {
	File    string   `json:"file"`
	ShortID string   `json:"short_id,omitempty"`
	UUID    string   `json:"uuid,omitempty"`
	Fields  []string `json:"fields"`
}

// DecisionFileImportSummary is the import result for CLI output.
type DecisionFileImportSummary struct {
	OK        bool                   `json:"ok"`
	DryRun    bool                   `json:"dry_run"`
	Created   []string               `json:"created"`
	Skipped   []string               `json:"skipped"`
	Conflicts []DecisionFileConflict `json:"conflicts"`
}

// HasConflicts reports whether any record conflicted.
func (s DecisionFileImportSummary) HasConflicts() bool { return len(s.Conflicts) > 0 }

type decisionFilePlan struct {
	file       DecisionFile
	existing   *store.Decision
	id         string // target uuid (existing id or assigned)
	shortID    string // target short id (existing or planned)
	parentID   string
	superseded string
	layer      int
	authority  string
	lifecycle  string
	decidedBy  string
	createdAt  string
	appliesTo  []string
	relations  []store.DecisionRelation // resolved, from this decision
	conflict   []string
}

// ImportDecisionFiles merges parsed files into the store per the
// semantics above. Hard errors (parse-level validation done by the
// caller, unknown refs, governance) write nothing; conflicts skip
// only the conflicted record.
func (s *Service) ImportDecisionFiles(ctx context.Context, files []DecisionFile, opts DecisionFileImportOptions) (DecisionFileImportSummary, error) {
	_ = ctx
	summary := DecisionFileImportSummary{
		OK: true, DryRun: opts.DryRun,
		Created: []string{}, Skipped: []string{},
		Conflicts: []DecisionFileConflict{},
	}
	if len(files) == 0 {
		return summary, &ErrValidation{Msg: "decisions import-files: no decision files"}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })

	plans, err := s.planDecisionFileImport(ctx, files, opts)
	if err != nil {
		summary.OK = false
		return summary, err
	}
	for _, p := range plans {
		label := p.shortID
		if label == "" {
			label = p.id
		}
		switch {
		case len(p.conflict) > 0:
			summary.Conflicts = append(summary.Conflicts, DecisionFileConflict{
				File: p.file.Name, ShortID: p.shortID, UUID: p.id, Fields: p.conflict,
			})
		case p.existing != nil:
			summary.Skipped = append(summary.Skipped, label)
		default:
			summary.Created = append(summary.Created, label)
		}
	}
	sortLabels := func(labels []string) {
		sort.Slice(labels, func(i, j int) bool {
			if shortNum(labels[i]) != shortNum(labels[j]) {
				return shortNum(labels[i]) < shortNum(labels[j])
			}
			return labels[i] < labels[j]
		})
	}
	sortLabels(summary.Created)
	sortLabels(summary.Skipped)
	if opts.DryRun {
		return summary, nil
	}
	err = s.store.WithTx(func(stx *store.Store) error {
		tx := s.withStore(stx)
		// Insert new decisions parents-first (parent/superseded_by
		// may reference another new file); relations/scopes after
		// every row exists.
		pending := []*decisionFilePlan{}
		for _, p := range plans {
			if p.existing == nil && len(p.conflict) == 0 {
				pending = append(pending, p)
			}
		}
		inserted := map[string]bool{}
		for len(pending) > 0 {
			progress := false
			rest := pending[:0]
			for _, p := range pending {
				depsMet := true
				for _, dep := range []string{p.parentID, p.superseded} {
					if dep == "" || inserted[dep] {
						continue
					}
					for _, q := range plans {
						if q.id == dep && q.existing == nil {
							depsMet = false
						}
					}
				}
				if !depsMet {
					rest = append(rest, p)
					continue
				}
				progress = true
				out, err := stx.UpsertDecision(store.Decision{
					ID: p.id, ShortID: p.shortID, Title: p.file.Title,
					Body: p.file.Why, SourceType: DefaultSourceType,
					Status: store.StatusActive, CreatedAt: p.createdAt,
					ParentID: p.parentID, Layer: p.layer, Rule: p.file.Rule,
					DecidedBy: p.decidedBy, ChangeAuthority: p.authority,
					Lifecycle: p.lifecycle, SupersededByID: p.superseded,
					NeedsReview: p.file.NeedsReview,
				})
				if err != nil {
					return err
				}
				p.shortID = out.ShortID
				inserted[p.id] = true
				typ := map[string]string{
					store.LifecycleProposed:   EventDecisionProposed,
					store.LifecycleAccepted:   EventDecisionAccepted,
					store.LifecycleSuperseded: EventDecisionSuperseded,
					store.LifecycleRejected:   EventDecisionRejected,
					store.LifecycleRetired:    EventDecisionRetired,
				}[p.lifecycle]
				if err := tx.appendDecisionEvent(typ, out, opts.Actor, map[string]any{
					"rule": out.Rule, "source": "decision_files", "file": p.file.Name,
				}); err != nil {
					return err
				}
			}
			pending = rest
			if !progress {
				return &ErrValidation{Msg: "decisions import-files: parent/superseded_by cycle among new files"}
			}
		}
		for _, p := range plans {
			if p.existing != nil || len(p.conflict) > 0 {
				continue
			}
			if err := stx.SetDecisionScopes(p.id, p.appliesTo); err != nil {
				return err
			}
			for _, r := range p.relations {
				if err := stx.InsertDecisionRelation(r); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		summary.OK = false
		return summary, err
	}
	return summary, nil
}

func (s *Service) planDecisionFileImport(ctx context.Context, files []DecisionFile, opts DecisionFileImportOptions) ([]*decisionFilePlan, error) {
	existing, err := s.store.ListDecisions()
	if err != nil {
		return nil, err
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
	relsBy := map[string][]store.DecisionRelation{}
	for _, r := range rels {
		relsBy[r.FromID] = append(relsBy[r.FromID], r)
	}
	byID := map[string]*store.Decision{}
	byShort := map[string]*store.Decision{}
	for i := range existing {
		byID[existing[i].ID] = &existing[i]
		if existing[i].ShortID != "" {
			byShort[strings.ToUpper(existing[i].ShortID)] = &existing[i]
		}
	}

	// Duplicate identity within the set is a hard error.
	seenUUID, seenShort := map[string]string{}, map[string]string{}
	for _, f := range files {
		if f.UUID != "" {
			if prev, dup := seenUUID[f.UUID]; dup {
				return nil, &ErrValidation{Msg: fmt.Sprintf(
					"decisions import-files: %s and %s share uuid %s", prev, f.Name, f.UUID)}
			}
			seenUUID[f.UUID] = f.Name
		}
		if f.ShortID != "" {
			if prev, dup := seenShort[f.ShortID]; dup {
				return nil, &ErrValidation{Msg: fmt.Sprintf(
					"decisions import-files: %s and %s share short_id %s", prev, f.Name, f.ShortID)}
			}
			seenShort[f.ShortID] = f.Name
		}
	}

	plans := make([]*decisionFilePlan, len(files))
	reservedShorts := map[string]bool{}
	unshorted := 0
	for i, f := range files {
		p := &decisionFilePlan{file: f}
		plans[i] = p
		// Match by uuid, then short_id.
		if f.UUID != "" {
			p.existing = byID[f.UUID]
		}
		if p.existing == nil && f.ShortID != "" {
			p.existing = byShort[f.ShortID]
		}
		if p.existing != nil {
			p.id = p.existing.ID
			p.shortID = p.existing.ShortID
			continue
		}
		p.id = f.UUID
		if p.id == "" {
			p.id = uuid.NewString()
		}
		p.shortID = f.ShortID
		if p.shortID != "" {
			reservedShorts[p.shortID] = true
		} else {
			unshorted++
		}
	}
	// Predict short ids for new files that carry none, skipping
	// numbers reserved by sibling files (allocation on insert keeps
	// a free requested id, so the prediction is what lands).
	if unshorted > 0 {
		peeked, err := s.store.PeekNextShortIDs(EntityDecision, unshorted+len(reservedShorts))
		if err != nil {
			return nil, err
		}
		next := 0
		for _, p := range plans {
			if p.existing != nil || p.shortID != "" {
				continue
			}
			for next < len(peeked) && reservedShorts[peeked[next]] {
				next++
			}
			if next < len(peeked) {
				p.shortID = peeked[next]
				reservedShorts[p.shortID] = true
				next++
			}
		}
	}

	// Ref resolution: file set first (by short id, then uuid), then
	// the store. A ref to a conflicted file resolves to the stored
	// row it matched — that row exists either way.
	planByShort, planByUUID := map[string]*decisionFilePlan{}, map[string]*decisionFilePlan{}
	for _, p := range plans {
		if p.file.ShortID != "" {
			planByShort[p.file.ShortID] = p
		}
		if p.file.UUID != "" {
			planByUUID[p.file.UUID] = p
		}
	}
	resolve := func(from DecisionFile, ref string) (string, error) {
		ref = strings.TrimSpace(ref)
		if store.ValidShortID(EntityDecision, ref) {
			upper := strings.ToUpper(ref)
			if p, ok := planByShort[upper]; ok {
				return p.id, nil
			}
			if d, ok := byShort[upper]; ok {
				return d.ID, nil
			}
			return "", &ErrValidation{Msg: fmt.Sprintf(
				"decisions import-files: %s: unknown decision ref %q (not in the file set or the store)", from.Name, ref)}
		}
		if p, ok := planByUUID[ref]; ok {
			return p.id, nil
		}
		if d, ok := byID[ref]; ok {
			return d.ID, nil
		}
		return "", &ErrValidation{Msg: fmt.Sprintf(
			"decisions import-files: %s: unknown decision ref %q (not in the file set or the store)", from.Name, ref)}
	}

	// Layer defaults need parent layers; compute with memo + cycle
	// detection over the file parent graph.
	var layerOf func(p *decisionFilePlan, visiting map[*decisionFilePlan]bool) (int, error)
	layerOf = func(p *decisionFilePlan, visiting map[*decisionFilePlan]bool) (int, error) {
		if p.file.Has("layer") {
			return p.file.Layer, nil
		}
		if p.existing != nil {
			return p.existing.Layer, nil
		}
		if p.parentID == "" {
			return 0, nil
		}
		if visiting[p] {
			return 0, &ErrValidation{Msg: fmt.Sprintf(
				"decisions import-files: %s: parent cycle", p.file.Name)}
		}
		visiting[p] = true
		defer delete(visiting, p)
		for _, q := range plans {
			if q.id == p.parentID {
				parentLayer, err := layerOf(q, visiting)
				if err != nil {
					return 0, err
				}
				return parentLayer + 1, nil
			}
		}
		if d, ok := byID[p.parentID]; ok {
			return d.Layer + 1, nil
		}
		return 0, nil
	}

	for _, p := range plans {
		f := p.file
		if f.Has("parent") && f.ParentRef != "" {
			id, err := resolve(f, f.ParentRef)
			if err != nil {
				return nil, err
			}
			p.parentID = id
		} else if p.existing != nil {
			p.parentID = p.existing.ParentID
		}
		if f.Has("superseded_by") && f.SupersededByRef != "" {
			id, err := resolve(f, f.SupersededByRef)
			if err != nil {
				return nil, err
			}
			p.superseded = id
		} else if p.existing != nil {
			p.superseded = p.existing.SupersededByID
		}
		if p.parentID == p.id {
			return nil, &ErrValidation{Msg: fmt.Sprintf(
				"decisions import-files: %s: a decision cannot be its own parent", f.Name)}
		}
		if p.superseded == p.id {
			return nil, &ErrValidation{Msg: fmt.Sprintf(
				"decisions import-files: %s: a decision cannot supersede itself", f.Name)}
		}
		layer, err := layerOf(p, map[*decisionFilePlan]bool{})
		if err != nil {
			return nil, err
		}
		p.layer = layer
		p.authority = f.Authority
		if p.authority == "" {
			if p.existing != nil {
				p.authority = p.existing.ChangeAuthority
			} else {
				p.authority, err = normalizeAuthority("", p.layer, opts.Actor)
				if err != nil {
					return nil, err
				}
			}
		}
		p.lifecycle = f.Lifecycle
		if p.lifecycle == "" {
			switch {
			case p.existing != nil:
				p.lifecycle = p.existing.Lifecycle
			case p.authority == store.AuthorityUser && !IsUserActor(opts.Actor):
				p.lifecycle = store.LifecycleProposed
			default:
				p.lifecycle = store.LifecycleAccepted
			}
		}
		p.decidedBy = f.DecidedBy
		if !f.Has("decided_by") {
			if p.existing != nil {
				p.decidedBy = p.existing.DecidedBy
			} else {
				p.decidedBy = strings.TrimSpace(opts.Actor)
			}
		}
		p.createdAt = f.CreatedAt
		if p.createdAt == "" && p.existing != nil {
			p.createdAt = p.existing.CreatedAt
		}
		if f.Has("applies_to") {
			p.appliesTo = f.AppliesTo
		} else if p.existing != nil {
			p.appliesTo = scopesBy[p.id]
		}
		if f.Has("relations") {
			for _, rel := range f.Relations {
				toID, err := resolve(f, rel.ToRef)
				if err != nil {
					return nil, err
				}
				if toID == p.id {
					return nil, &ErrValidation{Msg: fmt.Sprintf(
						"decisions import-files: %s: a decision cannot relate to itself", f.Name)}
				}
				p.relations = append(p.relations, store.DecisionRelation{
					FromID: p.id, ToID: toID, Kind: rel.Kind,
				})
			}
		} else if p.existing != nil {
			p.relations = relsBy[p.id]
		} else if p.parentID != "" {
			// Fresh capture with a parent: decide records refines.
			p.relations = []store.DecisionRelation{{
				FromID: p.id, ToID: p.parentID, Kind: store.RelKindRefines,
			}}
		}
	}

	// Parent cycles among new files (existing rows cannot cycle
	// into a new id; a conflicted parent change is never applied).
	for _, p := range plans {
		if p.existing != nil {
			continue
		}
		seen := map[string]bool{p.id: true}
		cur := p
		for cur.parentID != "" {
			if seen[cur.parentID] {
				return nil, &ErrValidation{Msg: fmt.Sprintf(
					"decisions import-files: %s: parent cycle", p.file.Name)}
			}
			seen[cur.parentID] = true
			next := planByUUID[cur.parentID]
			if next == nil {
				for _, q := range plans {
					if q.id == cur.parentID {
						next = q
					}
				}
			}
			if next == nil {
				break
			}
			cur = next
		}
	}

	for _, p := range plans {
		f := p.file
		if p.existing != nil {
			d := p.existing
			var diff diffFields
			if f.UUID != "" && f.UUID != d.ID {
				diff = append(diff, "uuid")
			}
			if f.ShortID != "" && !strings.EqualFold(f.ShortID, d.ShortID) {
				diff = append(diff, "short_id")
			}
			diff.str("title", d.Title, f.Title)
			if f.Has("rule") {
				diff.str("rule", strings.TrimSpace(d.Rule), f.Rule)
			}
			if f.Has("why") {
				diff.str("why", strings.TrimSpace(d.Body), f.Why)
			}
			if f.Has("parent") {
				diff.str("parent", d.ParentID, p.parentID)
			}
			if f.Has("superseded_by") {
				diff.str("superseded_by", d.SupersededByID, p.superseded)
			}
			if f.Has("layer") {
				diff.num("layer", d.Layer, p.layer)
			}
			if f.Has("authority") {
				diff.str("authority", d.ChangeAuthority, p.authority)
			}
			if f.Has("lifecycle") {
				diff.str("lifecycle", d.Lifecycle, p.lifecycle)
			}
			if f.Has("decided_by") {
				diff.str("decided_by", d.DecidedBy, p.decidedBy)
			}
			if f.Has("created_at") {
				diff.str("created_at", d.CreatedAt, p.createdAt)
			}
			if f.Has("needs_review") {
				diff.boolean("needs_review", d.NeedsReview, f.NeedsReview)
			}
			if f.Has("applies_to") && !sameStringSet(scopesBy[d.ID], p.appliesTo) {
				diff = append(diff, "applies_to")
			}
			if f.Has("relations") && !sameRelationSet(relsBy[d.ID], p.relations) {
				diff = append(diff, "relations")
			}
			sort.Strings(diff)
			p.conflict = diff
			continue
		}
		// New record: governance validation like decide.
		if p.authority == store.AuthorityUser &&
			p.lifecycle != store.LifecycleProposed &&
			!IsUserActor(opts.Actor) {
			return nil, &ErrAuthority{
				DecisionID: p.id, Authority: store.AuthorityUser, Actor: opts.Actor,
				Msg: fmt.Sprintf("decisions import-files: %s creates a %s user-authority decision; actor %q may not mint user-locked rules — import as the user (--by user[:name]) or set lifecycle: proposed and let the user accept", f.Name, p.lifecycle, opts.Actor),
			}
		}
		if p.authority == store.AuthorityUser &&
			p.lifecycle != store.LifecycleProposed &&
			IsUserActor(opts.Actor) {
			action := UserAction{
				Action: "decide", Actor: opts.Actor, Target: p.id,
				Title: f.Title, Rule: f.Rule, Why: f.Why,
				Authority: p.authority, Layer: p.layer, ParentID: p.parentID,
				AppliesTo: p.appliesTo,
			}
			proof := ""
			if opts.Sign != nil {
				proof = opts.Sign(action)
			}
			if err := s.requireUserProof(ctx, action, proof); err != nil {
				return nil, err
			}
		}
	}
	return plans, nil
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	counts := map[string]int{}
	for _, s := range a {
		counts[s]++
	}
	for _, s := range b {
		counts[s]--
		if counts[s] < 0 {
			return false
		}
	}
	return true
}

func sameRelationSet(a, b []store.DecisionRelation) bool {
	if len(a) != len(b) {
		return false
	}
	counts := map[store.DecisionRelation]int{}
	for _, r := range a {
		counts[store.DecisionRelation{FromID: r.FromID, ToID: r.ToID, Kind: r.Kind}]++
	}
	for _, r := range b {
		key := store.DecisionRelation{FromID: r.FromID, ToID: r.ToID, Kind: r.Kind}
		counts[key]--
		if counts[key] < 0 {
			return false
		}
	}
	return true
}
