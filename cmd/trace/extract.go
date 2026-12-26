package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Capture extraction: trace extract --from-git <range> |
// --from-file <path> | --stdin [--json]
//
// Deterministic heuristics only (no LLM, no store access): scan commit
// messages + diff stats, a markdown/ADR/AGENTS.md file, or transcript
// text for decision-ish statements and print batch-capture markdown
// compatible with `trace decide --from-file`. Extract NEVER writes
// decisions; the output is a review artifact — a human/agent edits,
// deletes noise, then imports via decide --from-file --dry-run first.
//
// Signals, strongest first:
//   high   explicit choice: decided / decision: / chose / settled on /
//          use X instead of Y / rather than / in favor of / adopted /
//          agreed to; any item in an ADR "Decision" section
//   medium binding-rule language: must / never / always / do not /
//          shall / required / forbidden; conventional feat/fix/perf
//          commit whose body carries a rationale
//   low    softer guidance: should / prefer / avoid / ensure /
//          by default; feat/fix commit with a body but no rationale;
//          non-signal items in an ADR "Consequences" section
//
// Skipped: code fences, HTML comments, the generated trace:core-rules
// block (extracting it would be circular), batch-capture field lines
// (- rule: … — already captured), questions, URL-only lines,
// undecided/TBD statements, ADR "Alternatives"/"Open questions"
// sections (rejected options are not rules), merge commits.
// Near-identical candidates are deduped, keeping the higher
// confidence. Layer is a guess (0 skeleton keywords, 2 path/flag
// specifics, else 1); authority defaults to agent so an unreviewed
// import can never mint a user-authority rule.

type extractCandidate struct {
	Title      string `json:"title"`
	Rule       string `json:"rule"`
	Why        string `json:"why"`
	Layer      int    `json:"layer"`
	Authority  string `json:"authority"`
	Confidence string `json:"confidence"` // high|medium|low
	Source     string `json:"source"`     // git:<sha> | <path>:<line> | stdin:<line>
	Signal     string `json:"signal"`
}

const extractNextStep = "review/edit the candidates, save to a file (e.g. decisions.md), then: trace decide --from-file decisions.md --dry-run"

func cmdExtract(root string, args []string) int {
	var fromGit, fromFile string
	var useStdin, asJSON bool
	sources := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, value, hasValue := a, "", false
		if eq := strings.IndexByte(a, '='); strings.HasPrefix(a, "--") && eq >= 0 {
			name, value, hasValue = a[:eq], a[eq+1:], true
		}
		takeValue := func() (string, bool) {
			if hasValue {
				return value, value != ""
			}
			if i+1 < len(args) {
				i++
				return args[i], true
			}
			return "", false
		}
		switch name {
		case "--from-git":
			v, ok := takeValue()
			if !ok {
				fmt.Fprintln(os.Stderr, "extract: --from-git requires a git range (e.g. HEAD~30..HEAD)")
				return exitUsage
			}
			fromGit, sources = v, sources+1
		case "--from-file":
			v, ok := takeValue()
			if !ok {
				fmt.Fprintln(os.Stderr, "extract: --from-file requires a path")
				return exitUsage
			}
			fromFile, sources = v, sources+1
		case "--stdin":
			useStdin, sources = true, sources+1
		case "--json":
			asJSON = true
		default:
			fmt.Fprintf(os.Stderr, "extract: unknown argument %q\n", a)
			printCommandUsage(os.Stderr, "extract")
			return exitUsage
		}
	}
	if sources != 1 {
		fmt.Fprintln(os.Stderr, "extract: exactly one source required: --from-git <range> | --from-file <path> | --stdin")
		printCommandUsage(os.Stderr, "extract")
		return exitUsage
	}

	var candidates []extractCandidate
	var sourceDesc string
	switch {
	case fromGit != "":
		sourceDesc = "git " + fromGit
		cs, err := extractFromGit(root, fromGit)
		if err != nil {
			fmt.Fprintf(os.Stderr, "extract --from-git %s: %v\n", fromGit, err)
			return exitFail
		}
		candidates = cs
	case fromFile != "":
		raw, err := readExtractFile(root, fromFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "extract --from-file: %v\n", err)
			return exitFail
		}
		sourceDesc = fromFile
		if fromFile == "-" {
			sourceDesc = "stdin"
		}
		candidates = extractFromText(string(raw), sourceDesc)
	case useStdin:
		raw, err := io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintf(os.Stderr, "extract --stdin: %v\n", err)
			return exitFail
		}
		sourceDesc = "stdin"
		candidates = extractFromText(string(raw), sourceDesc)
	}
	candidates = finalizeCandidates(candidates)

	if asJSON {
		if candidates == nil {
			candidates = []extractCandidate{}
		}
		out := map[string]any{
			"ok": true, "source": sourceDesc, "count": len(candidates),
			"candidates": candidates, "next_step": extractNextStep,
			"writes": "none — extract never writes decisions",
		}
		if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
			fmt.Fprintf(os.Stderr, "extract: %v\n", err)
			return exitFail
		}
		return exitOK
	}
	fmt.Print(renderExtractMarkdown(candidates, sourceDesc))
	// Hint on stderr so stdout stays a clean file when redirected.
	fmt.Fprintf(os.Stderr, "extract: %d candidate(s), nothing written. Next: %s\n", len(candidates), extractNextStep)
	return exitOK
}

func readExtractFile(root, path string) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(os.Stdin)
	}
	raw, err := os.ReadFile(path)
	if err != nil && !filepath.IsAbs(path) {
		if abs, rerr := resolveRoot(root); rerr == nil {
			if raw2, err2 := os.ReadFile(filepath.Join(abs, path)); err2 == nil {
				return raw2, nil
			}
		}
	}
	return raw, err
}

// finalizeCandidates dedupes near-identical candidates and makes
// titles unique (batch capture requires unique titles).
func finalizeCandidates(in []extractCandidate) []extractCandidate {
	out := dedupeCandidates(in)
	seen := map[string]int{}
	for i := range out {
		base := out[i].Title
		seen[base]++
		if seen[base] > 1 {
			out[i].Title = fmt.Sprintf("%s (%d)", base, seen[base])
		}
	}
	return out
}

func renderExtractMarkdown(candidates []extractCandidate, sourceDesc string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<!-- trace extract: %d candidate(s) from %s; deterministic heuristics, no LLM. Nothing was written. -->\n",
		len(candidates), commentSafe(sourceDesc))
	fmt.Fprintf(&b, "<!-- Next: %s -->\n", extractNextStep)
	if len(candidates) == 0 {
		b.WriteString("<!-- no decision candidates found -->\n")
		return b.String()
	}
	for _, c := range candidates {
		fmt.Fprintf(&b, "\n<!-- source: %s | confidence: %s | signal: %s -->\n",
			commentSafe(c.Source), c.Confidence, commentSafe(c.Signal))
		fmt.Fprintf(&b, "## %s\n", c.Title)
		fmt.Fprintf(&b, "- rule: %s\n", c.Rule)
		fmt.Fprintf(&b, "- why: %s\n", c.Why)
		fmt.Fprintf(&b, "- layer: %d\n", c.Layer)
		fmt.Fprintf(&b, "- authority: %s\n", c.Authority)
	}
	return b.String()
}

func commentSafe(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "-->", "->"), "\n", " ")
}

// --- classification -------------------------------------------------

var (
	// Bare "instead of"/"chosen"/"requires" are descriptive in commit
	// bodies ("instead of erroring", "user-chosen", "no longer
	// requires") and must not fire: explicit choice needs a chooser
	// verb, binding needs must/never-style language.
	reExplicitChoice = regexp.MustCompile(`(?i)\b(decided|decision\s*:|decision (is|was)|chose|chosen option|settled on|going with|go with|adopted|adopting|agreed (to|that|on)|in favou?r of)\b`)
	reChooseOver     = regexp.MustCompile(`(?i)\b(choose|choosing|chose|use|using|prefer|adopt|switch(ed|ing)?|go|going|picked|selected)\b.{0,80}\b(over|instead of|rather than)\b`)
	reBindingRule    = regexp.MustCompile(`(?i)\b(must|never|always|do not|don't|shall|(is|are) required|forbidden|prohibited|not allowed|only ever)\b`)
	reSoftRule       = regexp.MustCompile(`(?i)\b(should|prefer|preferred|avoid|ensure|make sure|recommended|recommends?|by default|defaults? to)\b`)
	reUndecided      = regexp.MustCompile(`(?i)\b(undecided|not (yet )?decided|to be decided|tbd|open question|still deciding)\b`)
	reURL            = regexp.MustCompile(`https?://\S+`)
)

// classifySentence returns confidence+signal for one cleaned sentence,
// or ok=false when it carries no decision signal or must be skipped.
func classifySentence(s string) (confidence, signal string, ok bool) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" || strings.Contains(trimmed, "?") {
		return "", "", false
	}
	words := strings.Fields(trimmed)
	if len(words) < 3 || len(trimmed) < 12 || len(trimmed) > 600 {
		return "", "", false
	}
	// URL-only (or URL-plus-filler) lines carry no rule.
	if stripped := strings.TrimSpace(reURL.ReplaceAllString(trimmed, "")); len(strings.Fields(stripped)) < 3 {
		return "", "", false
	}
	lower := strings.ToLower(trimmed)
	if reUndecided.MatchString(lower) {
		return "", "", false
	}
	if strings.HasPrefix(lower, "if ") || strings.HasPrefix(lower, "whether ") {
		return "", "", false
	}
	// "always-on" is an adjective, not a binding rule.
	probe := strings.ReplaceAll(lower, "always-on", "alwayson")
	switch {
	case reExplicitChoice.MatchString(probe) || reChooseOver.MatchString(probe):
		return "high", "explicit choice", true
	case reBindingRule.MatchString(probe):
		return "medium", "must/never rule", true
	case reSoftRule.MatchString(probe):
		return "low", "should/prefer guidance", true
	}
	return "", "", false
}

func confidenceRank(c string) int {
	switch c {
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	}
	return 0
}

// --- text (markdown / ADR / AGENTS.md / transcript) -----------------

type textBlock struct {
	text    string
	line    int
	section string // heading stack, e.g. "Decision > Serve lifecycle"
	table   bool
}

var (
	reHeading     = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*\s*$`)
	reBullet      = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+(.*)$`)
	reBatchField  = regexp.MustCompile(`(?i)^[-*]\s+(rule|why|layer|authority|applies-to|parent|rel|by|actor|propose)\s*:`)
	reSpeaker     = regexp.MustCompile(`^(?:\[[^\]]{1,20}\]\s*)?(user|assistant|human|agent|system|developer)\s*:\s*`)
	reTimestamp   = regexp.MustCompile(`^\[[0-9:.\- ]+\]\s*`)
	reTableSep    = regexp.MustCompile(`^\|?[\s:|-]+\|?$`)
	reMDLink      = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	reHTMLTag     = regexp.MustCompile(`<[^>]+>`)
	reSectionSkip = regexp.MustCompile(`(?i)alternative|open questions?|rejected options`)
)

// extractFromText scans markdown/transcript text. sourceName is the
// ref prefix ("AGENTS.md", "stdin"); candidate sources are
// "<sourceName>:<line>".
func extractFromText(content, sourceName string) []extractCandidate {
	blocks := parseTextBlocks(content, sourceName == "stdin")
	// An ADR Decision section with ### subsections collapses to one
	// candidate per subsection (table-heavy ADRs otherwise flood the
	// review file with one candidate per row). Direct Decision items
	// (no subsection) stay individual.
	type adrGroup struct {
		name  string
		line  int
		items []string
	}
	groups := map[string]*adrGroup{}
	groupKey := func(blk textBlock) (string, string, bool) {
		parts := strings.Split(blk.section, " > ")
		for i, part := range parts {
			if isADRDecisionSection(strings.ToLower(strings.TrimSpace(part))) && i+1 < len(parts) && strings.TrimSpace(parts[i+1]) != "" {
				return blk.section, strings.TrimSpace(parts[len(parts)-1]), true
			}
		}
		return "", "", false
	}
	for _, blk := range blocks {
		key, name, ok := groupKey(blk)
		if !ok {
			continue
		}
		g := groups[key]
		if g == nil {
			g = &adrGroup{name: name, line: blk.line}
			groups[key] = g
		}
		for _, sentence := range splitSentences(blk.text) {
			if sentenceUsable(sentence) {
				g.items = append(g.items, cleanInline(sentence))
			}
		}
	}

	var out []extractCandidate
	emittedGroup := map[string]bool{}
	for _, blk := range blocks {
		section := strings.ToLower(blk.section)
		if reSectionSkip.MatchString(section) {
			continue
		}
		if key, _, ok := groupKey(blk); ok {
			if emittedGroup[key] {
				continue
			}
			emittedGroup[key] = true
			g := groups[key]
			if len(g.items) == 0 {
				continue
			}
			// Rule = strongest-signal item in the subsection, else first.
			rule, best := g.items[0], -1
			for _, item := range g.items {
				if conf, _, ok := classifySentence(item); ok &&
					(confidenceRank(conf) > best || confidenceRank(conf) == best && len(item) > len(rule)) {
					rule, best = item, confidenceRank(conf)
				}
			}
			src := fmt.Sprintf("%s:%d", sourceName, g.line)
			out = append(out, extractCandidate{
				Title: makeTitle(g.name), Rule: rule,
				Why: fmt.Sprintf("ADR Decision subsection %q (%d item(s)) at %s; read the subsection before importing.",
					g.name, len(g.items), src),
				Layer: guessLayer(g.name + " " + rule), Authority: "agent",
				Confidence: "high", Source: src, Signal: "ADR Decision subsection",
			})
			continue
		}
		isDecision, isConsequences := false, strings.Contains(section, "consequence")
		for _, part := range strings.Split(section, " > ") {
			if isADRDecisionSection(strings.TrimSpace(part)) {
				isDecision = true
			}
		}
		for _, sentence := range splitSentences(blk.text) {
			conf, signal, ok := classifySentence(sentence)
			switch {
			case isDecision && sentenceUsable(sentence):
				// Every item in an ADR Decision section is a decision,
				// signal words or not. Table rows are decision details,
				// so they rank medium unless a signal says otherwise.
				if blk.table {
					if !ok {
						conf, signal = "medium", "ADR Decision table"
					}
				} else if !ok || confidenceRank(conf) < 3 {
					conf, signal = "high", "ADR Decision section"
				}
				ok = true
			case isConsequences && sentenceUsable(sentence):
				if !ok {
					conf, signal, ok = "low", "ADR Consequences section", true
				} else if confidenceRank(conf) < 2 {
					conf, signal = "medium", signal+" (ADR Consequences)"
				}
			}
			if !ok {
				continue
			}
			rule := cleanInline(sentence)
			src := fmt.Sprintf("%s:%d", sourceName, blk.line)
			out = append(out, extractCandidate{
				Title:      makeTitle(rule),
				Rule:       rule,
				Why:        fmt.Sprintf("Extracted from %s (signal: %s); review before importing.", src, signal),
				Layer:      guessLayer(rule),
				Authority:  "agent",
				Confidence: conf,
				Source:     src,
				Signal:     signal,
			})
		}
	}
	return out
}

// isADRDecisionSection matches "Decision", "Decision Outcome",
// "3. Decision" but not "Decisions" (a list heading, e.g. core rules)
// or "Decision record" prose headings.
func isADRDecisionSection(sectionLower string) bool {
	s := strings.TrimSpace(sectionLower)
	s = regexp.MustCompile(`^\d+[.)]?\s*`).ReplaceAllString(s, "")
	return s == "decision" || strings.HasPrefix(s, "decision ") && !strings.HasPrefix(s, "decision record")
}

func sentenceUsable(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" || strings.Contains(trimmed, "?") || reUndecided.MatchString(strings.ToLower(trimmed)) {
		return false
	}
	if len(strings.Fields(trimmed)) < 3 || len(trimmed) < 12 || len(trimmed) > 600 {
		return false
	}
	stripped := strings.TrimSpace(reURL.ReplaceAllString(trimmed, ""))
	return len(strings.Fields(stripped)) >= 3
}

// parseTextBlocks unwraps paragraphs and bullets into blocks with
// their start line and current section heading, skipping code
// fences, HTML comments, and the generated core-rules block.
// perLine (transcripts): each line is its own block, so a speaker
// turn never merges with the next plain line.
func parseTextBlocks(content string, perLine bool) []textBlock {
	lines := strings.Split(content, "\n")
	var blocks []textBlock
	var sectionStack []string
	section := func() string { return strings.Join(sectionStack, " > ") }
	inFence, inComment, inCoreRules := false, false, false
	var para []string
	paraLine := 0
	flush := func() {
		if len(para) > 0 {
			blocks = append(blocks, textBlock{text: strings.Join(para, " "), line: paraLine, section: section()})
			para = nil
		}
		paraLine = 0
	}
	for i, raw := range lines {
		lineNo := i + 1
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if strings.Contains(trimmed, "trace:core-rules:start") {
			flush()
			inCoreRules = true
			continue
		}
		if strings.Contains(trimmed, "trace:core-rules:end") {
			inCoreRules = false
			continue
		}
		if inCoreRules {
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			flush()
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if inComment {
			if strings.Contains(trimmed, "-->") {
				inComment = false
			}
			continue
		}
		if strings.HasPrefix(trimmed, "<!--") {
			flush()
			if !strings.Contains(trimmed[4:], "-->") {
				inComment = true
			}
			continue
		}
		if m := reHeading.FindStringSubmatch(line); m != nil {
			flush()
			level := len(m[1])
			for len(sectionStack) >= level {
				sectionStack = sectionStack[:len(sectionStack)-1]
			}
			for len(sectionStack) < level-1 {
				sectionStack = append(sectionStack, "")
			}
			sectionStack = append(sectionStack, cleanInline(m[2]))
			continue
		}
		if trimmed == "" {
			flush()
			continue
		}
		// Table rows: "| Command | Opt-in trace serve only |" becomes
		// "Command: Opt-in trace serve only". Header row (followed by
		// a separator) and separator rows are skipped.
		if strings.HasPrefix(trimmed, "|") {
			flush()
			if reTableSep.MatchString(trimmed) && strings.Contains(trimmed, "-") {
				continue
			}
			if i+1 < len(lines) {
				next := strings.TrimSpace(lines[i+1])
				if strings.HasPrefix(next, "|") && reTableSep.MatchString(next) && strings.Contains(next, "-") {
					continue // header row
				}
			}
			cells := []string{}
			for _, c := range strings.Split(strings.Trim(trimmed, "|"), "|") {
				if c = cleanInline(c); c != "" {
					cells = append(cells, c)
				}
			}
			if len(cells) >= 2 {
				blocks = append(blocks, textBlock{text: strings.Join(cells, ": "), line: lineNo, section: section(), table: true})
			} else if len(cells) == 1 {
				blocks = append(blocks, textBlock{text: cells[0], line: lineNo, section: section(), table: true})
			}
			continue
		}
		if reBatchField.MatchString(trimmed) {
			flush()
			continue // already batch-captured; extracting it is circular
		}
		text := strings.TrimSpace(strings.TrimPrefix(trimmed, ">"))
		isBullet := false
		if m := reBullet.FindStringSubmatch(line); m != nil {
			flush()
			text, isBullet = strings.TrimSpace(m[1]), true
		}
		// Transcript speaker labels start a fresh block.
		if loc := reSpeaker.FindStringIndex(strings.ToLower(text)); loc != nil && loc[0] == 0 {
			flush()
			text = strings.TrimSpace(text[loc[1]:])
		}
		text = reTimestamp.ReplaceAllString(text, "")
		if text == "" {
			continue
		}
		if isBullet {
			blocks = append(blocks, textBlock{text: text, line: lineNo, section: section()})
			// Indented continuation lines append via paragraph path
			// keyed to the bullet: emulate by seeding para.
			para, paraLine = []string{}, lineNo
			continue
		}
		if len(para) == 0 && paraLine == 0 {
			paraLine = lineNo
		}
		para = append(para, text)
		if perLine {
			flush()
		}
	}
	flush()
	// Drop empty blocks left by bullet-continuation seeding; merge a
	// continuation paragraph back into its bullet when lines adjoin.
	var merged []textBlock
	for _, b := range blocks {
		if strings.TrimSpace(b.text) == "" {
			continue
		}
		if n := len(merged); n > 0 && b.line == merged[n-1].line && b.section == merged[n-1].section {
			merged[n-1].text += " " + b.text
			continue
		}
		merged = append(merged, b)
	}
	return merged
}

// splitSentences splits on sentence-final punctuation followed by a
// capital/digit/quote, so "AGENTS.md" and "e.g. foo" stay intact.
func splitSentences(text string) []string {
	text = strings.Join(strings.Fields(text), " ")
	var out []string
	start := 0
	runes := []rune(text)
	for i, r := range runes {
		if r != '.' && r != '!' {
			continue
		}
		if i+2 >= len(runes) || runes[i+1] != ' ' {
			continue
		}
		next := runes[i+2]
		if unicode.IsUpper(next) || unicode.IsDigit(next) || next == '"' || next == '(' {
			// Abbreviation guard: "e.g. Foo" / single-letter initial.
			if i >= 1 && unicode.IsLetter(runes[i-1]) && (i < 2 || runes[i-2] == ' ' || runes[i-2] == '.') {
				continue
			}
			out = append(out, strings.TrimSpace(string(runes[start:i+1])))
			start = i + 2
		}
	}
	if rest := strings.TrimSpace(string(runes[start:])); rest != "" {
		out = append(out, rest)
	}
	return out
}

func cleanInline(s string) string {
	s = reMDLink.ReplaceAllString(s, "$1")
	s = reHTMLTag.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	s = strings.ReplaceAll(s, "`", "")
	return strings.Join(strings.Fields(s), " ")
}

var reTitlePrefix = regexp.MustCompile(`(?i)^(decision|rule)\s*:\s*|^(we|i)\s+(have\s+)?(decided|agreed)\s+(to|that)\s+|^decided\s+to\s+|^(we|i)\s+(chose|choose|will use|use)\s+`)

// makeTitle derives a short heading from a rule sentence: strip
// decision prefixes, cut rationale clauses, truncate at a word edge.
func makeTitle(rule string) string {
	t := reTitlePrefix.ReplaceAllString(strings.TrimSpace(rule), "")
	for _, cut := range []string{" because ", " so that ", ", so ", "; "} {
		if idx := strings.Index(strings.ToLower(t), cut); idx >= 20 {
			t = t[:idx]
			break
		}
	}
	t = strings.TrimRight(t, " .,;:—-")
	if len([]rune(t)) > 72 {
		runes := []rune(t)
		t = strings.TrimRight(string(runes[:72]), " ")
		if idx := strings.LastIndex(t, " "); idx > 30 {
			t = t[:idx]
		}
		t = strings.TrimRight(t, " .,;:—-")
	}
	if t == "" {
		t = "Extracted decision"
	}
	r := []rune(t)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

var (
	reLayer0 = regexp.MustCompile(`(?i)\b(architecture|auth|authentication|authorization|identity|security|schema|data model|storage|database|api contract|governance|direction|system-wide|all hierarchies|core principle|local-first|single source of truth|skeleton|knowledge graph)\b`)
	reLayer2 = regexp.MustCompile(`(?i)(\b[\w.-]+/[\w./*-]*|\b\w+\.(go|ts|tsx|js|py|md|json|yaml|yml|toml|sql)\b|\b(flag|endpoint|column|function|naming|file format)\b)`)
)

// guessLayer: 2 for path/flag specifics, 0 for skeleton keywords,
// else 1. A guess for review, never authority-bearing.
func guessLayer(text string) int {
	if reLayer2.MatchString(text) && !reLayer0.MatchString(text) {
		return 2
	}
	if reLayer0.MatchString(text) {
		return 0
	}
	if reLayer2.MatchString(text) {
		return 2
	}
	return 1
}

// --- dedupe ---------------------------------------------------------

var stopwords = map[string]bool{
	"the": true, "a": true, "an": true, "to": true, "of": true,
	"for": true, "in": true, "on": true, "and": true, "or": true,
	"is": true, "are": true, "be": true, "will": true, "we": true,
	"it": true, "this": true, "that": true, "with": true, "as": true,
	"by": true, "at": true, "from": true,
	// Signal words: "we should use X" and "we decided to use X" are
	// the same candidate at different confidences.
	"should": true, "decided": true, "decision": true, "chose": true,
	"chosen": true, "probably": true,
}

func ruleTokens(rule string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(rule), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if !stopwords[w] {
			out[w] = true
		}
	}
	return out
}

// dedupeCandidates drops near-identical rules (token Jaccard >= 0.75
// or containment >= 0.9), keeping the higher-confidence copy in the
// position of the first occurrence.
func dedupeCandidates(in []extractCandidate) []extractCandidate {
	var out []extractCandidate
	var tokenSets []map[string]bool
	for _, c := range in {
		tokens := ruleTokens(c.Rule)
		dup := -1
		for i, kept := range tokenSets {
			if nearIdentical(tokens, kept) && samePolarity(c.Rule, out[i].Rule) {
				dup = i
				break
			}
		}
		if dup < 0 {
			out = append(out, c)
			tokenSets = append(tokenSets, tokens)
			continue
		}
		if confidenceRank(c.Confidence) > confidenceRank(out[dup].Confidence) {
			out[dup] = c
			tokenSets[dup] = tokens
		}
	}
	return out
}

// samePolarity guards dedupe against merging opposites:
// "never log secrets …" vs "always log secrets …".
func samePolarity(a, b string) bool {
	neg := func(s string) bool {
		lower := " " + strings.ToLower(s) + " "
		return strings.Contains(lower, " never ") || strings.Contains(lower, " not ") ||
			strings.Contains(lower, " no ") || strings.Contains(lower, " don't ")
	}
	return neg(a) == neg(b)
}

func nearIdentical(a, b map[string]bool) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	inter := 0
	for t := range a {
		if b[t] {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	jaccard := float64(inter) / float64(union)
	min := len(a)
	if len(b) < min {
		min = len(b)
	}
	containment := float64(inter) / float64(min)
	return jaccard >= 0.75 || containment >= 0.9
}

// --- git ------------------------------------------------------------

type gitCommit struct {
	hash    string
	subject string
	body    string
	files   []string
	added   int
	deleted int
}

func (c gitCommit) short() string {
	if len(c.hash) > 7 {
		return c.hash[:7]
	}
	return c.hash
}

func (c gitCommit) statSummary() string {
	if len(c.files) == 0 {
		return "no file changes"
	}
	names := c.files
	suffix := ""
	if len(names) > 5 {
		names, suffix = names[:5], ", …"
	}
	return fmt.Sprintf("%d file(s) changed (+%d/-%d): %s%s",
		len(c.files), c.added, c.deleted, strings.Join(names, ", "), suffix)
}

func extractFromGit(root, gitRange string) ([]extractCandidate, error) {
	if strings.HasPrefix(gitRange, "-") {
		return nil, fmt.Errorf("range %q must not start with '-'", gitRange)
	}
	abs, err := resolveRoot(root)
	if err != nil {
		return nil, err
	}
	// \x1e record sep, \x1f field sep; numstat follows the STAT marker.
	format := "%x1e%H%x1f%s%x1f%b%x1fSTAT"
	cmd := exec.Command("git", "-C", abs, "log", "--reverse", "--no-merges",
		"--numstat", "--format="+format, gitRange, "--")
	out, err := cmd.Output()
	if err != nil {
		msg := err.Error()
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			msg = strings.TrimSpace(strings.SplitN(string(ee.Stderr), "\n", 2)[0])
		}
		return nil, fmt.Errorf("git log %s: %s", gitRange, msg)
	}
	return candidatesFromCommits(parseGitLog(string(out))), nil
}

func parseGitLog(out string) []gitCommit {
	var commits []gitCommit
	for _, chunk := range strings.Split(out, "\x1e") {
		chunk = strings.TrimLeft(chunk, "\n")
		if strings.TrimSpace(chunk) == "" {
			continue
		}
		parts := strings.SplitN(chunk, "\x1f", 4)
		if len(parts) < 4 {
			continue
		}
		c := gitCommit{
			hash:    strings.TrimSpace(parts[0]),
			subject: strings.TrimSpace(parts[1]),
			body:    strings.TrimSpace(parts[2]),
		}
		stat := strings.TrimPrefix(parts[3], "STAT")
		for _, line := range strings.Split(stat, "\n") {
			fields := strings.Split(line, "\t")
			if len(fields) != 3 {
				continue
			}
			if n, err := strconv.Atoi(fields[0]); err == nil {
				c.added += n
			}
			if n, err := strconv.Atoi(fields[1]); err == nil {
				c.deleted += n
			}
			c.files = append(c.files, strings.TrimSpace(fields[2]))
		}
		commits = append(commits, c)
	}
	return commits
}

var (
	reConventional = regexp.MustCompile(`^(\w+)(?:\(([^)]*)\))?!?:\s*(.+)$`)
	reTrailer      = regexp.MustCompile(`(?i)^(co-authored-by|signed-off-by|reviewed-by|acked-by|tested-by):`)
	reRationale    = regexp.MustCompile(`(?i)\b(because|so that|in order to|to avoid|rationale|trade-?off|why:)\b`)
)

// candidatesFromCommits: explicit-choice sentences anywhere in the
// message win (high). Otherwise a feat/fix/perf commit with a body is
// one candidate titled by its subject (medium with a rationale
// marker, low without). Otherwise binding-rule sentences in subject
// or body are medium candidates. Chore/docs/test subjects with no
// signal yield nothing.
func candidatesFromCommits(commits []gitCommit) []extractCandidate {
	var out []extractCandidate
	for _, c := range commits {
		src := "git:" + c.short()
		typ, core := "", c.subject
		if m := reConventional.FindStringSubmatch(c.subject); m != nil {
			typ, core = strings.ToLower(m[1]), m[3]
		}
		bodyText := unwrapCommitBody(c.body)
		sentences := append(splitSentences(core), splitSentences(bodyText)...)

		var explicit []string
		for _, s := range sentences {
			if conf, _, ok := classifySentence(s); ok && conf == "high" {
				explicit = append(explicit, s)
			}
		}
		if len(explicit) > 0 {
			if len(explicit) > 3 {
				explicit = explicit[:3]
			}
			for _, s := range explicit {
				rule := cleanInline(s)
				out = append(out, extractCandidate{
					Title: makeTitle(rule), Rule: rule,
					Why: fmt.Sprintf("From commit %s %q (%s); review before importing.",
						c.short(), c.subject, c.statSummary()),
					Layer: guessLayer(rule), Authority: "agent",
					Confidence: "high", Source: src, Signal: "explicit choice in commit",
				})
			}
			continue
		}

		if (typ == "feat" || typ == "fix" || typ == "perf") && bodyText != "" {
			conf, signal := "low", typ+" commit with body"
			whySentence := firstSentence(bodyText)
			for _, s := range splitSentences(bodyText) {
				if reRationale.MatchString(s) {
					conf, signal, whySentence = "medium", typ+" commit with rationale", s
					break
				}
			}
			rule := cleanInline(core)
			out = append(out, extractCandidate{
				Title: makeTitle(rule), Rule: rule,
				Why: fmt.Sprintf("%s From commit %s %q (%s); review before importing.",
					truncateText(cleanInline(whySentence), 280), c.short(), c.subject, c.statSummary()),
				Layer: guessLayer(rule), Authority: "agent",
				Confidence: conf, Source: src, Signal: signal,
			})
			continue
		}

		// No conventional feat/fix body: binding-rule sentences only.
		emitted := 0
		for _, s := range sentences {
			if emitted >= 2 {
				break
			}
			if conf, signal, ok := classifySentence(s); ok && conf == "medium" {
				rule := cleanInline(s)
				out = append(out, extractCandidate{
					Title: makeTitle(rule), Rule: rule,
					Why: fmt.Sprintf("From commit %s %q (%s); review before importing.",
						c.short(), c.subject, c.statSummary()),
					Layer: guessLayer(rule), Authority: "agent",
					Confidence: conf, Source: src, Signal: signal + " in commit",
				})
				emitted++
			}
		}
	}
	return out
}

func unwrapCommitBody(body string) string {
	var kept []string
	for _, line := range strings.Split(body, "\n") {
		if reTrailer.MatchString(strings.TrimSpace(line)) {
			continue
		}
		kept = append(kept, line)
	}
	// Paragraphs join with spaces; bullet markers drop.
	text := strings.Join(kept, " ")
	text = regexp.MustCompile(`^\s*[-*]\s+`).ReplaceAllString(text, "")
	text = regexp.MustCompile(`\s+[-*]\s+`).ReplaceAllString(text, " ")
	return strings.Join(strings.Fields(text), " ")
}

func firstSentence(text string) string {
	if ss := splitSentences(text); len(ss) > 0 {
		return ss[0]
	}
	return text
}

func truncateText(s string, max int) string {
	if len([]rune(s)) <= max {
		return s
	}
	r := []rune(s)[:max]
	if idx := strings.LastIndex(string(r), " "); idx > max/2 {
		r = r[:idx]
	}
	return strings.TrimRight(string(r), " .,;:") + "…"
}
