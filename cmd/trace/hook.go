package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/gate"
	"github.com/mrchatam/Trace/internal/store"
)

// trace hook pre-edit|post-edit — harness hook entry points (Phase 4).
//
// Installed by `trace install claude|cursor-hook --write` as the
// PreToolUse/preToolUse and PostToolUse/postToolUse/afterFileEdit
// command. The harness pipes its hook JSON on stdin; nothing is
// discarded: the edited path is extracted from either shape —
//
//	Claude Code: {"hook_event_name":"PreToolUse","tool_name":"Edit",
//	              "tool_input":{"file_path":"/abs/path"},"cwd":"…"}
//	Cursor:      {"hook_event_name":"preToolUse","tool_name":"Write",
//	              "tool_input":{"file_path":"/abs/path"}}
//	Cursor afterFileEdit: {"file_path":"/abs/path","edits":[…]}
//
// pre-edit runs the path-scoped edit gate (no TRACE_TASK_ID needed):
// needs_review governance and pending proposals targeting governing
// decisions deny with the decision + remedy; otherwise the compact
// budgeted rules packet rides back as hook context so the agent sees
// governing decisions at the moment of the edit.
//
// Output shape is one field per harness (benchmark failure point 2:
// the packet was duplicated verbatim in agent_message AND
// additionalContext, 7.9–11k chars/path, and agents filtered it out):
// Claude Code gets hookSpecificOutput.additionalContext only; Cursor
// gets permission + agent_message only. Install writes the harness
// explicitly (`trace hook pre-edit --harness claude|cursor`); without
// it, the payload shape is sniffed (PreToolUse/PostToolUse = Claude,
// preToolUse/postToolUse/afterFileEdit/conversation_id = Cursor,
// anything else = Cursor's generic permission shape).
// post-edit auto-logs file.edited and observed affects — the hook
// report is the explicit report D2 requires; unhooked edits stay
// unrecorded and Trace never claims otherwise.
//
// Exit is 0; deny travels in the JSON.
//
// hookRulesBudgetChars caps the injected packet (estimated chars,
// rules_budget machinery: layer-0/user/needs_review always kept,
// dropped rules named in one compact line). Benchmark packets ran
// ~4.1k chars single-copy before duplication; 2400 keeps the core
// plus the most relevant path rules at roughly half that, and the
// full packet stays one `trace rules --for <path>` away.
const hookRulesBudgetChars = 2400

type hookHarness string

const (
	harnessClaude hookHarness = "claude"
	harnessCursor hookHarness = "cursor"
)

type hookInput struct {
	HookEventName  string         `json:"hook_event_name"`
	ToolName       string         `json:"tool_name"`
	SessionID      string         `json:"session_id"`
	ConversationID string         `json:"conversation_id"`
	CWD            string         `json:"cwd"`
	FilePath       string         `json:"file_path"`
	Path           string         `json:"path"`
	FilePathCamel  string         `json:"filePath"`
	ToolInput      map[string]any `json:"tool_input"`
	Input          map[string]any `json:"input"`
	Edits          []any          `json:"edits"` // Cursor afterFileEdit
}

// harness sniffs which editor sent the payload when install did not
// pass --harness explicitly (older installs).
func (h hookInput) harness() hookHarness {
	switch h.HookEventName {
	case "PreToolUse", "PostToolUse":
		return harnessClaude
	case "preToolUse", "postToolUse", "afterFileEdit":
		return harnessCursor
	}
	if h.ConversationID != "" || len(h.Edits) > 0 {
		return harnessCursor
	}
	return harnessCursor
}

// editedPath extracts the edited file path from any known hook shape.
func (h hookInput) editedPath() string {
	for _, p := range []string{h.FilePath, h.Path, h.FilePathCamel} {
		if strings.TrimSpace(p) != "" {
			return p
		}
	}
	for _, m := range []map[string]any{h.ToolInput, h.Input} {
		for _, k := range []string{"file_path", "path", "filePath", "file"} {
			if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
				return v
			}
		}
	}
	return ""
}

func (h hookInput) session() string {
	if h.SessionID != "" {
		return h.SessionID
	}
	return h.ConversationID
}

// relToRoot makes an edited path project-relative. ok=false when the
// path is outside the project (not governed by this store).
func relToRoot(root, p string) (string, bool) {
	if !filepath.IsAbs(p) {
		rel := filepath.Clean(p)
		if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", false
		}
		return filepath.ToSlash(rel), true
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// hookAllow emits exactly one context field, in the harness's own
// shape: Claude additionalContext, Cursor agent_message. event is
// the Claude hook event name (PreToolUse/PostToolUse).
func hookAllow(w io.Writer, harness hookHarness, event, context string) int {
	if harness == harnessClaude {
		hso := map[string]any{
			"hookEventName":      event,
			"permissionDecision": "allow",
		}
		if context != "" {
			hso["additionalContext"] = context
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"hookSpecificOutput": hso})
		return exitOK
	}
	out := map[string]any{"permission": "allow"}
	if context != "" {
		out["agent_message"] = context
	}
	_ = json.NewEncoder(w).Encode(out)
	return exitOK
}

// hookDeny emits the deny reason once, in the harness's own field:
// Claude permissionDecisionReason, Cursor agent_message (with a
// short user_message pointer, not a second copy of the packet).
func hookDeny(w io.Writer, harness hookHarness, msg string) int {
	if harness == harnessClaude {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":            "PreToolUse",
				"permissionDecision":       "deny",
				"permissionDecisionReason": msg,
			},
		})
		return exitOK
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"permission":    "deny",
		"user_message":  "Trace governance denied this edit (reason in agent message).",
		"agent_message": msg,
	})
	return exitOK
}

// rulesPacket renders the compact budgeted governing-rules packet
// injected at edit time. Empty when nothing governs the path.
func rulesPacket(res domain.RulesResult, path string) string {
	if len(res.Rules) == 0 && len(res.Pending) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Trace governing decisions for this path (follow them; propose changes with why, never drift):\n")
	for _, r := range res.Rules {
		label := r.ShortID
		if label == "" {
			label = r.ID
		}
		fmt.Fprintf(&b, "- %s %s (layer %d, authority=%s)", label, r.Title, r.Layer, r.ChangeAuthority)
		if r.NeedsReview {
			b.WriteString(" [needs_review]")
		}
		b.WriteString("\n")
		if r.Rule != "" {
			fmt.Fprintf(&b, "  Rule: %s\n", r.Rule)
		}
		if r.Why != "" {
			fmt.Fprintf(&b, "  Why: %s\n", r.Why)
		}
	}
	for _, p := range res.Pending {
		label := p.ShortID
		if label == "" {
			label = p.ID
		}
		fmt.Fprintf(&b, "- pending proposal %s (%s): current rule still binds; edits to governed paths are denied until it is accepted/rejected/withdrawn\n", label, p.Title)
	}
	if len(res.Dropped) > 0 {
		labels := make([]string, 0, len(res.Dropped))
		for _, d := range res.Dropped {
			label := d.ShortID
			if label == "" {
				label = d.ID
			}
			labels = append(labels, label)
		}
		fmt.Fprintf(&b, "- hook budget omitted %d lower-relevance rule(s) (%s); full packet: trace rules --for %s\n",
			len(res.Dropped), strings.Join(labels, ", "), path)
	}
	for _, w := range res.Warnings {
		fmt.Fprintf(&b, "- warning: %s\n", w)
	}
	return strings.TrimRight(b.String(), "\n")
}

func cmdHook(root string, args []string) int {
	return runHook(root, args, os.Stdin, os.Stdout)
}

func runHook(root string, args []string, stdin io.Reader, stdout io.Writer) int {
	// trace hook pre-edit|post-edit [--harness claude|cursor]
	// Install passes --harness explicitly; older installs omit it and
	// the payload shape is sniffed instead.
	harness := hookHarness("")
	verb := ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "pre-edit" || args[i] == "post-edit":
			verb = args[i]
		case args[i] == "--harness" && i+1 < len(args):
			harness = hookHarness(args[i+1])
			i++
		case strings.HasPrefix(args[i], "--harness="):
			harness = hookHarness(strings.TrimPrefix(args[i], "--harness="))
		default:
			fmt.Fprintf(os.Stderr, "usage: trace hook pre-edit|post-edit [--harness claude|cursor]  (hook JSON on stdin)\n")
			return exitUsage
		}
	}
	if verb == "" || (harness != "" && harness != harnessClaude && harness != harnessCursor) {
		fmt.Fprintf(os.Stderr, "usage: trace hook pre-edit|post-edit [--harness claude|cursor]  (hook JSON on stdin)\n")
		return exitUsage
	}
	event := "PreToolUse"
	if verb == "post-edit" {
		event = "PostToolUse"
	}
	raw, err := io.ReadAll(stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "hook: read stdin: %v\n", err)
		return hookAllow(stdout, harness, event, "")
	}
	var in hookInput
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			// Unparseable hook payload: cannot govern what we cannot
			// see. Allow loudly rather than lock the editor out.
			fmt.Fprintf(os.Stderr, "hook: unparseable hook JSON (%v); allowing ungoverned\n", err)
			if harness == "" {
				harness = harnessCursor
			}
			return hookAllow(stdout, harness, event, "Trace hook could not parse the hook payload; edit is ungoverned.")
		}
	}
	if harness == "" {
		harness = in.harness()
	}
	abs, err := resolveRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "hook: %v\n", err)
		return hookAllow(stdout, harness, event, "")
	}
	edited := in.editedPath()
	if edited == "" {
		return hookAllow(stdout, harness, event, "")
	}
	rel, ok := relToRoot(abs, edited)
	if !ok {
		return hookAllow(stdout, harness, event, "")
	}

	if _, err := os.Stat(filepath.Join(abs, ".trace", "trace.db")); err != nil {
		// Never create a store from a hook; uninitialized = ungoverned, loudly.
		return hookAllow(stdout, harness, event, fmt.Sprintf("Trace is not initialized in %s; edit to %s is ungoverned. Run trace init + trace install claude/cursor-hook --write.", abs, rel))
	}
	st, err := store.Open(abs)
	if err != nil {
		// Uninitialized store or writer lock contention: the hook
		// must not lock the editor out (failClosed=false policy),
		// but the bypass is stated, never silent.
		fmt.Fprintf(os.Stderr, "hook: %v; allowing ungoverned\n", err)
		return hookAllow(stdout, harness, event, fmt.Sprintf("Trace store unavailable (%v); edit to %s is ungoverned.", err, rel))
	}
	defer st.Close()
	ctx := context.Background()
	ident := sessionIdentity(root)
	session := in.session()
	if session == "" {
		session = ident.SessionID
	}
	if session == "" {
		session = "hook:" + ident.Actor
	}

	if verb == "post-edit" {
		svc := domain.New(st)
		payload, _ := json.Marshal(map[string]any{"path": rel, "source": "hook"})
		if _, err := svc.RecordEvent(ctx, domain.RecordInput{
			Type:      "file.edited",
			Actor:     ident.Actor,
			SessionID: session,
			Summary:   "edited " + rel,
			Payload:   payload,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "hook: record file.edited: %v\n", err)
		}
		if err := svc.ObserveTouchedPaths(ctx, []string{rel}, "hook", ""); err != nil {
			fmt.Fprintf(os.Stderr, "hook: observe %s: %v\n", rel, err)
		}
		return hookAllow(stdout, harness, event, "")
	}

	// pre-edit: path-scoped gate, no task required. The gate logs
	// observed affects on allowed edits (writer handle above).
	res, err := gate.Evaluate(ctx, st, gate.Input{
		For: gate.ForEdit, Paths: []string{rel},
		SessionID: session, Actor: ident.Actor,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "hook: gate: %v; allowing ungoverned\n", err)
		return hookAllow(stdout, harness, event, fmt.Sprintf("Trace gate error (%v); edit to %s is ungoverned.", err, rel))
	}
	if !res.Allowed {
		var msgs []string
		for _, v := range res.Violations {
			msg := v.Message
			if v.Remedy != "" {
				msg += " Remedy: " + v.Remedy
			}
			msgs = append(msgs, msg)
		}
		return hookDeny(stdout, harness, strings.Join(msgs, "\n"))
	}
	packet, err := domain.New(st).RulesForBudget(ctx, rel, "", hookRulesBudgetChars)
	if err != nil {
		return hookAllow(stdout, harness, event, "")
	}
	context := rulesPacket(packet, rel)
	// Gate warnings overlap the packet's (same governing rules);
	// append only lines not already present — each warning once,
	// scoped to this path's governing decisions.
	for _, w := range res.Warnings {
		if strings.Contains(context, w) {
			continue
		}
		if context != "" {
			context += "\n"
		}
		context += "- warning: " + w
	}
	return hookAllow(stdout, harness, event, context)
}
