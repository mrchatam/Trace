package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/mrchatam/Trace/internal/config"
	"github.com/mrchatam/Trace/internal/store"
)

// Skill/tool routing (#50): deterministic recommendations for which
// tools/skills an agent should reach for on a task, derived from the
// task text, the paths it touches, and the decisions governing those
// paths/task — plus custom routes from .trace/config.json
// (config.Routes). No LLM, no network: the same inputs always rank
// the same way, and every recommendation carries its reasons so the
// agent can disagree informedly. Advisory only: routing never blocks
// work (the gate does that) and writes nothing unless Record /
// RecordDecision is set, in which case the routing itself becomes
// flight-recorder history (route.recommended event) and/or an
// agent-authority decision other agents inherit.

// RouteInput selects what to route.
type RouteInput struct {
	// TaskRef is a task short id / UUID / prefix / exact title. Its
	// title+body become routing text and its linked decisions join
	// the governing set.
	TaskRef string
	// Text is free-form task description, alone or augmenting TaskRef.
	Text string
	// Paths are project-relative paths the work will touch. Path-like
	// tokens in the text are added automatically.
	Paths []string
	// Limit caps recommendations (default 8, max 20).
	Limit int
	// Custom are config routes (.trace/config.json "routes").
	Custom []config.Route
	// Record appends a route.recommended flight-recorder event
	// (scoped to the task, or to SessionID when no task).
	Record bool
	// RecordDecision also records the routing as an agent-authority
	// decision (layer 1, applies_to = paths or **) so later agents
	// inherit it as a rule. Implies the event too when a scope exists.
	RecordDecision  bool
	Actor           string
	Model           string
	SessionID       string
	ParentSessionID string
	SpawnedBy       string
}

// RouteRecommendation is one ranked tool/skill suggestion.
type RouteRecommendation struct {
	Rank    int      `json:"rank"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"` // trace_tool|tool|skill|command
	Command string   `json:"command,omitempty"`
	Score   int      `json:"score"`
	Source  string   `json:"source"` // builtin|custom|builtin+custom
	Reasons []string `json:"reasons"`
}

// RouteTaskRef identifies the routed task, when one was given.
type RouteTaskRef struct {
	ID        string `json:"id"`
	ShortID   string `json:"short_id,omitempty"`
	Title     string `json:"title"`
	WorkState string `json:"work_state,omitempty"`
}

// RouteResult is the routing packet.
type RouteResult struct {
	Task            *RouteTaskRef         `json:"task,omitempty"`
	Text            string                `json:"text,omitempty"`
	Paths           []string              `json:"paths,omitempty"`
	Governing       []string              `json:"governing_decisions,omitempty"`
	Warnings        []string              `json:"warnings,omitempty"`
	Recommendations []RouteRecommendation `json:"recommendations"`
	Count           int                   `json:"count"`
	RecordedEventID string                `json:"recorded_event_id,omitempty"`
	DecisionRef     string                `json:"decision_ref,omitempty"`
	Note            string                `json:"note"`
}

const routeNote = "Deterministic routing (#50): ranked from task text, touched paths, governing decisions and config routes; advisory — follow governing rules and the gate, use judgement on the rest. --record stores this routing as a route.recommended event."

// routeEntry is one built-in catalog row.
type routeEntry struct {
	name     string
	kind     string
	command  string // may contain %s = first path
	keywords []string
	// pathSignals are substrings/extensions matched against paths.
	pathSignals []string
	base        int // baseline score when the entry applies at all
	// applies gates baseline inclusion: "always", "task", "paths",
	// "task_or_paths", "signal" (only on keyword/path/decision hit).
	applies string
	reason  string // baseline reason
}

var routeCatalog = []routeEntry{
	{name: "trace_rules", kind: "trace_tool", command: "trace rules --for %s", base: 70, applies: "task_or_paths",
		reason: "governing decisions bind like rules — read them before editing"},
	{name: "trace_context", kind: "trace_tool", command: "trace context <task-ref>", base: 55, applies: "task",
		reason: "rules-first context packet for the task (decisions, provenance, impact)"},
	{name: "trace_gate", kind: "trace_tool", command: "trace gate --task <task-ref> --for edit --path %s", base: 45, applies: "task_or_paths",
		keywords: []string{"edit", "implement", "change", "fix", "refactor", "done", "finish", "ship", "export"},
		reason:   "gate check before edits (blocks on needs_review governance, warns on overlapping claims)"},
	{name: "trace_search", kind: "trace_tool", command: "trace search <query>", base: 20, applies: "signal",
		keywords: []string{"search", "find", "where", "locate", "investigate", "unknown", "discover", "explore", "look up", "which"},
		reason:   "decisions-first search before code search"},
	{name: "code-search", kind: "skill", command: "rg <terms>", base: 15, applies: "signal",
		keywords: []string{"search", "find", "where", "locate", "grep", "usage", "callers", "references"},
		reason:   "symbol/text search across the codebase"},
	{name: "trace_why", kind: "trace_tool", command: "trace why <type> <ref>", base: 20, applies: "signal",
		keywords: []string{"why", "history", "rationale", "reason", "origin", "background", "decision"},
		reason:   "causal explanation for why things are as they are"},
	{name: "trace_impact", kind: "trace_tool", command: "trace impact report --decision <ref>", base: 20, applies: "signal",
		keywords: []string{"impact", "refactor", "rename", "remove", "delete", "migrate", "replace", "deprecate", "blast"},
		reason:   "impact walk before changing governed structure"},
	{name: "trace_decide", kind: "trace_tool", command: "trace decide \"<title>\" --rule … --why …", base: 15, applies: "signal",
		keywords: []string{"decide", "decision", "architecture", "design", "choose", "choice", "policy", "convention", "propose", "supersede"},
		reason:   "record settled project-shaping choices as binding rules"},
	{name: "trace_tasks", kind: "trace_tool", command: "trace tasks", base: 25, applies: "signal",
		keywords: []string{"next task", "pick", "backlog", "queue", "todo", "tasks", "plan"},
		reason:   "pick/list work from the task queue"},
	{name: "trace_review", kind: "trace_tool", command: "trace review create --task <task-ref>", base: 20, applies: "signal",
		keywords: []string{"review", "verify", "validate", "done", "finish", "ship", "acceptance"},
		reason:   "review verdict before DONE"},
	{name: "trace_record", kind: "trace_tool", command: "trace record --type tool.call --task <task-ref> --summary …", base: 10, applies: "task",
		reason: "flight-recorder: report consequential actions as they happen"},
	{name: "trace_actors", kind: "trace_tool", command: "trace actors --for %s", base: 15, applies: "signal",
		keywords: []string{"concurrent", "parallel", "other agent", "claim", "coordinate", "conflict"},
		reason:   "see other sessions' claims before editing shared paths"},
	{name: "debugging", kind: "skill", base: 20, applies: "signal",
		keywords: []string{"bug", "fix", "failing", "failure", "error", "crash", "debug", "broken", "regression", "flaky"},
		reason:   "reproduce first, then bisect the cause"},
	{name: "test-and-build", kind: "skill", base: 20, applies: "signal",
		keywords:    []string{"test", "tests", "build", "implement", "feature", "fix", "refactor", "regression", "coverage"},
		pathSignals: []string{".go", ".ts", ".tsx", ".js", ".jsx", ".py", ".rs", "go.mod", "package.json", "Makefile"},
		reason:      "run the project's tests/build to prove the change"},
	{name: "security-review", kind: "skill", base: 25, applies: "signal",
		keywords:    []string{"auth", "security", "token", "password", "secret", "injection", "permission", "crypto", "session", "login", "vulnerability"},
		pathSignals: []string{"auth", "security", "token", "password", "secret", "crypto"},
		reason:      "auth/secrets surface: review trust boundaries before shipping"},
	{name: "database-migration", kind: "skill", base: 20, applies: "signal",
		keywords:    []string{"schema", "migration", "migrate", "database", "sql", "table", "index"},
		pathSignals: []string{"migration", ".sql", "schema"},
		reason:      "schema changes are append-only and need a migration path"},
	{name: "frontend", kind: "skill", base: 15, applies: "signal",
		keywords:    []string{"ui", "frontend", "component", "page", "css", "layout", "button", "form"},
		pathSignals: []string{".tsx", ".jsx", ".css", ".html", "components/", "pages/"},
		reason:      "user-facing surface: check rendering, not just logic"},
	{name: "backend-api", kind: "skill", base: 15, applies: "signal",
		keywords:    []string{"api", "endpoint", "server", "handler", "route", "request", "response"},
		pathSignals: []string{"api/", "handlers/", "server/"},
		reason:      "API surface: contract and error shapes matter to callers"},
	{name: "documentation", kind: "skill", base: 15, applies: "signal",
		keywords:    []string{"docs", "documentation", "readme", "guide", "changelog"},
		pathSignals: []string{".md", "docs/"},
		reason:      "docs are part of the deliverable, keep them in sync"},
	{name: "web-research", kind: "skill", base: 15, applies: "signal",
		keywords: []string{"research", "latest", "pricing", "compare", "evaluate", "vendor", "external"},
		reason:   "external facts need current sources, not memory"},
	{name: "git-workflow", kind: "skill", command: "git status", base: 15, applies: "signal",
		keywords: []string{"commit", "push", "branch", "merge", "pull request", "pr", "release", "tag", "rebase"},
		reason:   "version-control steps: branch, commit, PR, release hygiene"},
	{name: "performance", kind: "skill", base: 15, applies: "signal",
		keywords: []string{"performance", "slow", "optimize", "latency", "benchmark", "profile", "memory"},
		reason:   "measure before optimizing; budget first"},
	{name: "data-analysis", kind: "skill", base: 15, applies: "signal",
		keywords:    []string{"data", "csv", "chart", "analysis", "dataset", "metrics"},
		pathSignals: []string{".csv", ".parquet", ".ipynb"},
		reason:      "inspect the data before modelling it"},
}

var routePathToken = regexp.MustCompile(`[A-Za-z0-9_.\-]+(?:/[A-Za-z0-9_.\-]+)+`)

// Route computes ranked tool/skill recommendations. Deterministic:
// score desc, then name asc.
func (s *Service) Route(ctx context.Context, in RouteInput) (RouteResult, error) {
	limit := in.Limit
	if limit <= 0 {
		limit = 8
	}
	if limit > 20 {
		return RouteResult{}, &ErrValidation{Msg: "route: limit must be 1..20"}
	}
	var task *store.Task
	text := strings.TrimSpace(in.Text)
	if strings.TrimSpace(in.TaskRef) != "" {
		t, err := s.GetTask(ctx, in.TaskRef)
		if err != nil {
			return RouteResult{}, err
		}
		task = &t
		text = strings.TrimSpace(t.Title + "\n" + t.Body + "\n" + text)
	}
	paths := dedupeStrings(in.Paths)
	for _, tok := range routePathToken.FindAllString(text, -1) {
		tok = strings.Trim(tok, ".,;:()[]{}\"'`")
		if strings.Contains(path.Base(tok), ".") || strings.HasSuffix(tok, "/") {
			paths = dedupeStrings(append(paths, tok))
		}
	}
	if task == nil && text == "" && len(paths) == 0 {
		return RouteResult{}, &ErrValidation{Msg: "route: give --task <ref>, --text <description>, and/or --for <path>"}
	}

	// Governing decisions for the paths/task.
	taskID := ""
	if task != nil {
		taskID = task.ID
	}
	governingByID := map[string]DecisionView{}
	var warnings []string
	collect := func(rr RulesResult) {
		for _, d := range rr.Rules {
			governingByID[d.ID] = d
		}
		for _, p := range rr.Pending {
			warnings = append(warnings, fmt.Sprintf("pending proposal %s (%s) touches governing decisions — route includes trace_decide", labelOf(p), p.Title))
		}
		for _, w := range rr.Warnings {
			// Per-path conflict-pair counts would repeat with
			// different numbers; keep the first.
			if strings.Contains(w, "possible-conflict pairs") {
				dup := false
				for _, existing := range warnings {
					if strings.Contains(existing, "possible-conflict pairs") {
						dup = true
					}
				}
				if dup {
					continue
				}
			}
			warnings = append(warnings, w)
		}
	}
	if len(paths) == 0 && taskID != "" {
		rr, err := s.RulesFor(ctx, "", taskID)
		if err != nil {
			return RouteResult{}, err
		}
		collect(rr)
	}
	for _, p := range paths {
		rr, err := s.RulesFor(ctx, p, taskID)
		if err != nil {
			return RouteResult{}, err
		}
		collect(rr)
	}
	var governing []DecisionView
	for _, d := range governingByID {
		governing = append(governing, d)
	}
	sort.Slice(governing, func(i, j int) bool {
		if governing[i].Layer != governing[j].Layer {
			return governing[i].Layer < governing[j].Layer
		}
		return labelOf(governing[i]) < labelOf(governing[j])
	})
	warnings = dedupeStrings(warnings)

	lowerText := " " + strings.ToLower(text) + " "
	recs := map[string]*RouteRecommendation{}
	add := func(name, kind, command, source string, score int, reason string) {
		r, ok := recs[name]
		if !ok {
			r = &RouteRecommendation{Name: name, Kind: kind, Command: command, Source: source}
			recs[name] = r
		} else if r.Source != source && !strings.Contains(r.Source, source) {
			r.Source = "builtin+custom"
			if command != "" {
				r.Command = command
			}
			if kind != "" {
				r.Kind = kind
			}
		}
		r.Score += score
		if reason != "" && !containsString(r.Reasons, reason) {
			r.Reasons = append(r.Reasons, reason)
		}
	}

	for _, e := range routeCatalog {
		kwHits := keywordHits(lowerText, e.keywords)
		pathHit := pathSignalHit(paths, e.pathSignals)
		// Governing-decision signal: decision text hits the same
		// keywords, or names the tool explicitly.
		var decNamed, decKeyword []string
		for _, d := range governing {
			dtext := " " + strings.ToLower(d.Title+" "+d.Rule+" "+d.Why) + " "
			if strings.Contains(dtext, strings.ToLower(e.name)) {
				decNamed = append(decNamed, fmt.Sprintf("governing %s names %s", labelOf(d), e.name))
			} else if hits := keywordHits(dtext, e.keywords); len(hits) > 0 {
				decKeyword = append(decKeyword, fmt.Sprintf("governing %s mentions %q", labelOf(d), hits[0]))
			}
		}
		// A governing decision naming a tool routes to it outright.
		// Keyword mentions only amplify an entry the task/paths
		// already signalled — generic words ("decision", "why",
		// "change") appear in nearly every rule and must not create
		// relevance by themselves. Contribution is capped.
		decHits := decNamed
		if len(kwHits) > 0 || pathHit != "" {
			decHits = append(decHits, decKeyword...)
		}
		if len(decHits) > 3 {
			decHits = decHits[:3]
		}
		applies := false
		switch e.applies {
		case "always":
			applies = true
		case "task":
			applies = task != nil
		case "paths":
			applies = len(paths) > 0
		case "task_or_paths":
			applies = task != nil || len(paths) > 0
		}
		if !applies && len(kwHits) == 0 && pathHit == "" && len(decHits) == 0 {
			continue
		}
		cmd := e.command
		if strings.Contains(cmd, "%s") {
			p := "<path>"
			if len(paths) > 0 {
				p = paths[0]
			}
			cmd = fmt.Sprintf(cmd, p)
		}
		if e.name == "test-and-build" {
			cmd = testCommandFor(paths)
		}
		score := 0
		if applies {
			score += e.base
			add(e.name, e.kind, cmd, "builtin", score, e.reason)
			score = 0
		}
		if len(kwHits) > 0 {
			s2 := 30 + 5*min(len(kwHits)-1, 3)
			add(e.name, e.kind, cmd, "builtin", s2,
				fmt.Sprintf("task text mentions %s", quoteJoin(kwHits, 3)))
		}
		if pathHit != "" {
			add(e.name, e.kind, cmd, "builtin", 25,
				fmt.Sprintf("path %s matches this surface", pathHit))
		}
		for i, dh := range decHits {
			score := 20
			if i == 2 {
				score = 10 // cap total decision contribution at 50
			}
			add(e.name, e.kind, cmd, "builtin", score, dh)
		}
		if !applies && len(kwHits) == 0 && pathHit == "" && len(decHits) == 0 {
			delete(recs, e.name)
		}
		// Signal-only entries that fired still get their baseline
		// reason, so the recommendation explains itself.
		if !applies {
			if r, ok := recs[e.name]; ok {
				r.Score += e.base
				if !containsString(r.Reasons, e.reason) {
					r.Reasons = append(r.Reasons, e.reason)
				}
			}
		}
	}

	// Task-state routing.
	if task != nil {
		switch task.WorkState {
		case "AWAITING_REVIEW":
			add("trace_review", "trace_tool", "trace review create --task <task-ref>", "builtin", 40,
				"task is AWAITING_REVIEW")
		case "BLOCKED":
			add("trace_why", "trace_tool", "trace why task <task-ref>", "builtin", 30,
				"task is BLOCKED — find what blocks it before editing")
			add("trace_search", "trace_tool", "trace search <query>", "builtin", 20,
				"task is BLOCKED — search prior decisions/discoveries")
		case "DONE":
			add("trace_review", "trace_tool", "trace review create --task <task-ref>", "builtin", 20,
				"task is DONE — verify evidence/review rather than re-editing")
		}
	}
	// Governance friction routes to trace_decide.
	for _, d := range governing {
		if d.NeedsReview {
			add("trace_decide", "trace_tool", "trace decisions reconfirm "+labelOf(d), "builtin", 35,
				fmt.Sprintf("governing %s is needs_review — reconfirm or propose before relying on it", labelOf(d)))
		}
	}
	if len(warnings) > 0 {
		add("trace_decide", "trace_tool", "trace decisions", "builtin", 15,
			"governance warnings/pending proposals need a decision pass")
	}
	if len(governing) > 0 {
		if r, ok := recs["trace_rules"]; ok {
			refs := make([]string, 0, len(governing))
			for _, d := range governing {
				refs = append(refs, labelOf(d))
			}
			reason := "governed by " + strings.Join(refs, ", ")
			if !containsString(r.Reasons, reason) {
				r.Reasons = append(r.Reasons, reason)
			}
			r.Score += 5 * min(len(governing), 4)
		}
	}

	// Custom config routes.
	for _, c := range in.Custom {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			return RouteResult{}, &ErrValidation{Msg: "route: custom route with empty name (see .trace/config.json routes)"}
		}
		kwHits := keywordHits(lowerText, c.When)
		var pathHit string
		for _, g := range c.Paths {
			for _, p := range paths {
				if store.MatchPathGlob(g, p) {
					pathHit = p
					break
				}
			}
		}
		if len(kwHits) == 0 && pathHit == "" {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(c.Kind))
		if kind == "" {
			kind = "tool"
		}
		score := c.Priority
		reason := strings.TrimSpace(c.Reason)
		if len(kwHits) > 0 {
			score += 40 + 5*min(len(kwHits)-1, 3)
			add(name, kind, c.Command, "custom", score,
				fmt.Sprintf("custom route: task text mentions %s", quoteJoin(kwHits, 3)))
			score = 0
		}
		if pathHit != "" {
			add(name, kind, c.Command, "custom", score+40,
				fmt.Sprintf("custom route: path %s matches %s", pathHit, strings.Join(c.Paths, ", ")))
		}
		if reason != "" {
			if r, ok := recs[name]; ok && !containsString(r.Reasons, reason) {
				r.Reasons = append(r.Reasons, reason)
			}
		}
	}

	var out []RouteRecommendation
	for _, r := range recs {
		if r.Score <= 0 {
			continue
		}
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > limit {
		out = out[:limit]
	}
	for i := range out {
		out[i].Rank = i + 1
	}
	if out == nil {
		out = []RouteRecommendation{}
	}

	res := RouteResult{
		Text: strings.TrimSpace(in.Text), Paths: paths, Warnings: warnings,
		Recommendations: out, Count: len(out), Note: routeNote,
	}
	if task != nil {
		res.Task = &RouteTaskRef{ID: task.ID, ShortID: task.ShortID, Title: task.Title, WorkState: task.WorkState}
		if res.Text == "" {
			res.Text = task.Title
		}
	}
	for _, d := range governing {
		res.Governing = append(res.Governing, labelOf(d))
	}

	if in.Record || in.RecordDecision {
		if err := s.recordRoute(ctx, in, task, &res); err != nil {
			return RouteResult{}, err
		}
	}
	return res, nil
}

func (s *Service) recordRoute(ctx context.Context, in RouteInput, task *store.Task, res *RouteResult) error {
	names := make([]string, 0, len(res.Recommendations))
	for _, r := range res.Recommendations {
		names = append(names, fmt.Sprintf("%s(%d)", r.Name, r.Score))
	}
	summary := "route: " + strings.Join(names, ", ")
	if in.RecordDecision {
		applies := res.Paths
		if len(applies) == 0 {
			applies = []string{"**"}
		}
		layer := 1
		title := "Tool routing"
		if task != nil {
			title += " for " + labelTask(task)
		} else if res.Text != "" {
			t := res.Text
			if len(t) > 60 {
				t = t[:60] + "…"
			}
			title += " for " + t
		}
		actor := strings.TrimSpace(in.Actor)
		if actor == "" {
			actor = "agent:route"
		}
		v, err := s.Decide(ctx, DecideInput{
			Title: title, Layer: &layer, Authority: "agent", Actor: actor,
			Model: in.Model, SessionID: in.SessionID, ParentSessionID: in.ParentSessionID, SpawnedBy: in.SpawnedBy,
			AppliesTo: applies,
			Rule:      "For this work reach first for: " + strings.Join(names, ", "),
			Why:       "Deterministic routing (#50) from task text, paths and governing decisions (" + strings.Join(res.Governing, ", ") + "); advisory, supersede when reality differs",
		})
		if err != nil {
			return err
		}
		res.DecisionRef = labelOf(v)
	}
	if in.Record || (in.RecordDecision && (task != nil || strings.TrimSpace(in.SessionID) != "")) {
		if task == nil && strings.TrimSpace(in.SessionID) == "" {
			return &ErrValidation{Msg: "route: --record needs --task or a session (TRACE_SESSION_ID/config session_id) to scope the event"}
		}
		payload, _ := json.Marshal(map[string]any{
			"recommendations": res.Recommendations,
			"paths":           res.Paths,
			"governing":       res.Governing,
			"decision_ref":    res.DecisionRef,
		})
		rin := RecordInput{
			Type: "route.recommended", Actor: in.Actor, Model: in.Model,
			SessionID: in.SessionID, ParentSessionID: in.ParentSessionID, SpawnedBy: in.SpawnedBy,
			Summary: summary, Payload: payload,
		}
		if task != nil {
			rin.TaskID = task.ID
		}
		ev, err := s.RecordEvent(ctx, rin)
		if err != nil {
			return err
		}
		res.RecordedEventID = ev.ID
	}
	return nil
}

func labelOf(d DecisionView) string {
	if d.ShortID != "" {
		return d.ShortID
	}
	return d.ID
}

func labelTask(t *store.Task) string {
	if t.ShortID != "" {
		return t.ShortID
	}
	return t.Title
}

// keywordHits returns catalog keywords present in padded lower-case
// text as whole words/phrases (so "auth" does not fire on "author").
func keywordHits(paddedLower string, keywords []string) []string {
	var hits []string
	for _, kw := range keywords {
		kw = strings.ToLower(strings.TrimSpace(kw))
		if kw == "" {
			continue
		}
		if strings.Contains(paddedLower, " "+kw+" ") ||
			strings.Contains(paddedLower, " "+kw+"\n") ||
			strings.Contains(paddedLower, "\n"+kw+" ") ||
			strings.Contains(paddedLower, " "+kw+",") ||
			strings.Contains(paddedLower, " "+kw+".") ||
			strings.Contains(paddedLower, " "+kw+":") ||
			strings.Contains(paddedLower, " "+kw+";") ||
			strings.Contains(paddedLower, " "+kw+")") ||
			strings.Contains(paddedLower, "("+kw+" ") {
			hits = append(hits, kw)
		}
	}
	return hits
}

func pathSignalHit(paths, signals []string) string {
	for _, p := range paths {
		lp := strings.ToLower(p)
		for _, sig := range signals {
			if strings.Contains(lp, strings.ToLower(sig)) {
				return p
			}
		}
	}
	return ""
}

// testCommandFor infers the project's test/build command from paths.
func testCommandFor(paths []string) string {
	joined := strings.ToLower(strings.Join(paths, " "))
	switch {
	case strings.Contains(joined, ".go") || strings.Contains(joined, "go.mod"):
		return "CGO_ENABLED=1 go test ./..."
	case strings.Contains(joined, "package.json") || strings.Contains(joined, ".ts") ||
		strings.Contains(joined, ".tsx") || strings.Contains(joined, ".js"):
		return "npm test"
	case strings.Contains(joined, ".py"):
		return "pytest"
	case strings.Contains(joined, ".rs") || strings.Contains(joined, "cargo.toml"):
		return "cargo test"
	case strings.Contains(joined, "makefile"):
		return "make test"
	default:
		return ""
	}
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func containsString(in []string, v string) bool {
	for _, s := range in {
		if s == v {
			return true
		}
	}
	return false
}

func quoteJoin(in []string, max int) string {
	if len(in) > max {
		in = in[:max]
	}
	quoted := make([]string, len(in))
	for i, s := range in {
		quoted[i] = fmt.Sprintf("%q", s)
	}
	return strings.Join(quoted, ", ")
}
