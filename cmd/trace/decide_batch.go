package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/mrchatam/Trace/internal/domain"
)

// Batch capture: trace decide --from-file decisions.md [--dry-run]
//
// One markdown file records a whole skeleton in one command instead
// of one decide invocation per decision. Format:
//
//	# Decisions            (optional document title / prose, ignored)
//
//	## Unified auth, all hierarchies
//	- rule: one signup/login; roles are permissions, never separate flows
//	- why: one identity system
//	- layer: 0
//	- authority: user
//	- applies-to: auth/**, app/**/signup*
//	- by: user:ali
//
//	## Admin is a role, not a realm
//	- rule: admin screens check the admin role on the unified session
//	- parent: Unified auth, all hierarchies
//	- rel: constrains:Unified auth, all hierarchies
//
// Fields (bullet list under each ## heading): rule (required), why,
// layer, authority (user|agent|provisional), applies-to (comma list,
// repeatable), parent, rel (kind:ref, repeatable), by, propose
// (true|false). parent/rel refs are short ids, UUID/prefix, exact
// titles of existing decisions, or the title of an earlier heading in
// the same file. Prose lines under a heading append to why; indented
// lines continue the previous field. Unknown/duplicate fields are
// errors with line context. The batch is all-or-nothing: everything
// is validated first, then inserted in one transaction.

type batchEntry struct {
	line      int // heading line, 1-based
	parentRef string
	in        domain.DecideInput
}

var batchHeading = regexp.MustCompile(`^##\s+(.+?)\s*$`)
var batchField = regexp.MustCompile(`^[-*]\s+([A-Za-z][A-Za-z_-]*)\s*:\s*(.*)$`)

func parseDecisionsMarkdown(content string) ([]batchEntry, error) {
	var entries []batchEntry
	var cur *batchEntry
	seen := map[string]bool{}
	lastField := ""
	inFence := false
	inComment := false
	lines := strings.Split(content, "\n")
	for i, raw := range lines {
		lineNo := i + 1
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		// HTML comments are annotations (e.g. trace extract's
		// source/confidence lines), never rationale prose.
		if inComment {
			if strings.Contains(trimmed, "-->") {
				inComment = false
			}
			continue
		}
		if strings.HasPrefix(trimmed, "<!--") {
			if !strings.Contains(trimmed[4:], "-->") {
				inComment = true
			}
			continue
		}
		if m := batchHeading.FindStringSubmatch(line); m != nil {
			entries = append(entries, batchEntry{line: lineNo})
			cur = &entries[len(entries)-1]
			cur.in.Title = strings.TrimSpace(m[1])
			seen = map[string]bool{}
			lastField = ""
			continue
		}
		if strings.HasPrefix(line, "###") {
			return nil, fmt.Errorf("line %d: only ## headings start a decision (got %q)", lineNo, trimmed)
		}
		if cur == nil {
			if batchField.MatchString(trimmed) {
				return nil, fmt.Errorf("line %d: field outside any ## decision heading", lineNo)
			}
			continue // document title / intro prose
		}
		if trimmed == "" {
			continue
		}
		// Indented continuation of the previous field (wrapped rule/why).
		if (strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t")) && lastField != "" && !batchField.MatchString(trimmed) {
			appendBatchField(cur, lastField, trimmed)
			continue
		}
		m := batchField.FindStringSubmatch(trimmed)
		if m == nil {
			// Free prose under a heading is rationale.
			appendBatchField(cur, "why", trimmed)
			lastField = "why"
			continue
		}
		key := strings.ToLower(strings.ReplaceAll(m[1], "_", "-"))
		value := strings.TrimSpace(m[2])
		ctx := fmt.Sprintf("line %d (## %s)", lineNo, cur.in.Title)
		if value == "" {
			return nil, fmt.Errorf("%s: field %q is empty", ctx, key)
		}
		repeatable := key == "applies-to" || key == "rel"
		if seen[key] && !repeatable {
			return nil, fmt.Errorf("%s: duplicate field %q", ctx, key)
		}
		seen[key] = true
		lastField = key
		switch key {
		case "rule":
			cur.in.Rule = value
		case "why":
			appendBatchField(cur, "why", value)
		case "layer":
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("%s: layer %q must be an integer >= 0", ctx, value)
			}
			cur.in.Layer = &n
		case "authority":
			switch strings.ToLower(value) {
			case "user", "agent", "provisional":
				cur.in.Authority = strings.ToLower(value)
			default:
				return nil, fmt.Errorf("%s: authority %q must be user|agent|provisional", ctx, value)
			}
		case "applies-to":
			for _, p := range strings.Split(value, ",") {
				p = strings.TrimSpace(p)
				if p == "" {
					return nil, fmt.Errorf("%s: applies-to has an empty entry in %q", ctx, value)
				}
				cur.in.AppliesTo = append(cur.in.AppliesTo, p)
			}
		case "parent":
			cur.in.ParentID = value
			cur.parentRef = value
		case "rel":
			kind, to, ok := strings.Cut(value, ":")
			if !ok || strings.TrimSpace(to) == "" {
				return nil, fmt.Errorf("%s: rel must be kind:ref (e.g. constrains:D1), got %q", ctx, value)
			}
			cur.in.Relations = append(cur.in.Relations, domain.DecisionRelationInput{
				Kind: strings.TrimSpace(kind), ToID: strings.TrimSpace(to),
			})
		case "by", "actor":
			cur.in.Actor = value
		case "model":
			cur.in.Model = value
		case "confidence":
			f, err := strconv.ParseFloat(value, 64)
			if err != nil || f < 0 || f > 1 {
				return nil, fmt.Errorf("%s: confidence %q must be a number 0..1", ctx, value)
			}
			cur.in.Confidence = &f
		case "propose":
			b, err := strconv.ParseBool(value)
			if err != nil {
				return nil, fmt.Errorf("%s: propose %q must be true|false", ctx, value)
			}
			cur.in.Propose = b
		default:
			return nil, fmt.Errorf("%s: unknown field %q (want rule|why|layer|authority|applies-to|parent|rel|by|model|confidence|propose)", ctx, key)
		}
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("no ## decision headings found")
	}
	for _, e := range entries {
		if strings.TrimSpace(e.in.Rule) == "" {
			return nil, fmt.Errorf("line %d (## %s): rule is required (a decision without a rule binds nothing)", e.line, e.in.Title)
		}
	}
	return entries, nil
}

func appendBatchField(e *batchEntry, key, text string) {
	join := func(dst string) string {
		if dst == "" {
			return text
		}
		return dst + " " + text
	}
	switch key {
	case "rule":
		e.in.Rule = join(e.in.Rule)
	case "why":
		e.in.Why = join(e.in.Why)
	}
}

// cmdDecideBatch implements decide --from-file. flagActor/flagAuthority/
// flagApplies are batch-wide defaults from --by/--authority/--applies-to;
// precedence per entry: entry field > flag > config > built-in.
func cmdDecideBatch(root, fromFile string, dryRun, asJSON bool, flagActor, flagAuthority string, flagApplies []string) int {
	var raw []byte
	var err error
	source := fromFile
	if fromFile == "-" {
		raw, err = io.ReadAll(os.Stdin)
		source = "stdin"
	} else {
		raw, err = os.ReadFile(fromFile)
		if err != nil && !filepath.IsAbs(fromFile) {
			if abs, rerr := resolveRoot(root); rerr == nil {
				if raw2, err2 := os.ReadFile(filepath.Join(abs, fromFile)); err2 == nil {
					raw, err = raw2, nil
				}
			}
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "decide --from-file: %v\n", err)
		return exitFail
	}
	entries, err := parseDecisionsMarkdown(string(raw))
	if err != nil {
		fmt.Fprintf(os.Stderr, "decide --from-file %s: %v\n", source, err)
		return exitUsage
	}
	cfg, code := loadCaptureConfig(root, "decide")
	if code != exitOK {
		return code
	}
	inputs := make([]domain.DecideInput, len(entries))
	for i, e := range entries {
		in := e.in
		if in.Actor == "" {
			in.Actor = flagActor
		}
		if in.Authority == "" {
			in.Authority = flagAuthority
		}
		if len(in.AppliesTo) == 0 {
			in.AppliesTo = flagApplies
		}
		in.Actor, in.Authority, in.AppliesTo = cfg.ApplyDecisionDefaults(in.Actor, in.Authority, in.AppliesTo)
		if in.Model == "" {
			in.Model = cfg.DefaultModel
		}
		in.Proof = signUserAction(root, domain.UserAction{
			Action: "decide", Actor: in.Actor, Title: in.Title, Rule: in.Rule, Why: in.Why,
		})
		inputs[i] = in
	}
	st, svc, code := openGovernance(root, "decide")
	if st == nil {
		return code
	}
	defer st.Close()
	views, err := svc.DecideBatch(context.Background(), inputs, dryRun)
	if err != nil {
		fmt.Fprintf(os.Stderr, "decide --from-file %s: %s (nothing written)\n", source, batchErrContext(err, entries))
		return exitFail
	}
	if asJSON {
		out := map[string]any{"ok": true, "dry_run": dryRun, "decisions": views, "count": len(views)}
		if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
			fmt.Fprintf(os.Stderr, "decide: %v\n", err)
			return exitFail
		}
		return exitOK
	}
	if dryRun {
		fmt.Printf("dry run: %d decision(s) would be created (nothing written)\n", len(views))
		for i, v := range views {
			note := ""
			if v.Lifecycle == "proposed" && v.ChangeAuthority == "user" && !domain.IsUserActor(v.DecidedBy) && !entries[i].in.Propose {
				note = " (agent recording a user-authority decision → proposal; current rules keep binding until the user accepts)"
			}
			fmt.Printf("- %s [%s · authority=%s · layer %d] %s%s\n", v.ShortID, v.Lifecycle, v.ChangeAuthority, v.Layer, v.Title, note)
			fmt.Printf("  rule: %s\n", v.Rule)
			if entries[i].parentRef != "" {
				fmt.Printf("  parent: %s\n", entries[i].parentRef)
			}
			if len(v.AppliesTo) > 0 {
				fmt.Printf("  applies_to: %s\n", strings.Join(v.AppliesTo, ", "))
			}
			if v.DecidedBy != "" {
				fmt.Printf("  by: %s\n", v.DecidedBy)
			}
		}
		return exitOK
	}
	fmt.Printf("created %d decision(s):\n", len(views))
	for _, v := range views {
		printDecision(v, false)
	}
	return exitOK
}

var batchDecisionIndex = regexp.MustCompile(`^decision (\d+) `)

// batchErrContext adds the heading line to a domain batch error.
func batchErrContext(err error, entries []batchEntry) string {
	m := batchDecisionIndex.FindStringSubmatch(err.Error())
	if m == nil {
		return err.Error()
	}
	n, _ := strconv.Atoi(m[1])
	if n >= 1 && n <= len(entries) {
		return fmt.Sprintf("line %d (## %s): %v", entries[n-1].line, entries[n-1].in.Title, err)
	}
	return err.Error()
}
