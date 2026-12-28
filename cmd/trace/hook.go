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
// needs_review governance denies with the stale decision + remedy;
// otherwise the compact budgeted rules packet rides back as hook
// context (Claude additionalContext / Cursor agent_message) so the
// agent sees governing decisions at the moment of the edit.
// post-edit auto-logs file.edited and observed affects — the hook
// report is the explicit report D2 requires; unhooked edits stay
// unrecorded and Trace never claims otherwise.
//
// Output is a superset JSON both harnesses accept; unknown fields
// are ignored by each. Exit is 0; deny travels in the JSON.

const hookRulesBudgetChars = 4000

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

func hookAllow(w io.Writer, context string) int {
	out := map[string]any{"permission": "allow"}
	if context != "" {
		out["agent_message"] = context
		out["hookSpecificOutput"] = map[string]any{
			"hookEventName":      "PreToolUse",
			"permissionDecision": "allow",
			"additionalContext":  context,
		}
	}
	_ = json.NewEncoder(w).Encode(out)
	return exitOK
}

func hookDeny(w io.Writer, msg string) int {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"permission":    "deny",
		"user_message":  msg,
		"agent_message": msg,
		"hookSpecificOutput": map[string]any{
			"hookEventName":            "PreToolUse",
			"permissionDecision":       "deny",
			"permissionDecisionReason": msg,
		},
	})
	return exitOK
}

// rulesPacket renders the compact budgeted governing-rules packet
// injected at edit time. Empty when nothing governs the path.
func rulesPacket(res domain.RulesResult) string {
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
		fmt.Fprintf(&b, "- pending proposal %s (%s): current rule still binds until accepted\n", label, p.Title)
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
	if len(args) != 1 || (args[0] != "pre-edit" && args[0] != "post-edit") {
		fmt.Fprintf(os.Stderr, "usage: trace hook pre-edit|post-edit  (hook JSON on stdin)\n")
		return exitUsage
	}
	raw, err := io.ReadAll(stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "hook: read stdin: %v\n", err)
		return hookAllow(stdout, "")
	}
	var in hookInput
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			// Unparseable hook payload: cannot govern what we cannot
			// see. Allow loudly rather than lock the editor out.
			fmt.Fprintf(os.Stderr, "hook: unparseable hook JSON (%v); allowing ungoverned\n", err)
			return hookAllow(stdout, "Trace hook could not parse the hook payload; edit is ungoverned.")
		}
	}
	abs, err := resolveRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "hook: %v\n", err)
		return hookAllow(stdout, "")
	}
	edited := in.editedPath()
	if edited == "" {
		return hookAllow(stdout, "")
	}
	rel, ok := relToRoot(abs, edited)
	if !ok {
		return hookAllow(stdout, "")
	}

	if _, err := os.Stat(filepath.Join(abs, ".trace", "trace.db")); err != nil {
		// Never create a store from a hook; uninitialized = ungoverned, loudly.
		return hookAllow(stdout, fmt.Sprintf("Trace is not initialized in %s; edit to %s is ungoverned. Run trace init + trace install claude/cursor-hook --write.", abs, rel))
	}
	st, err := store.Open(abs)
	if err != nil {
		// Uninitialized store or writer lock contention: the hook
		// must not lock the editor out (failClosed=false policy),
		// but the bypass is stated, never silent.
		fmt.Fprintf(os.Stderr, "hook: %v; allowing ungoverned\n", err)
		return hookAllow(stdout, fmt.Sprintf("Trace store unavailable (%v); edit to %s is ungoverned.", err, rel))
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

	if args[0] == "post-edit" {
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
		return hookAllow(stdout, "")
	}

	// pre-edit: path-scoped gate, no task required. The gate logs
	// observed affects on allowed edits (writer handle above).
	res, err := gate.Evaluate(ctx, st, gate.Input{
		For: gate.ForEdit, Paths: []string{rel},
		SessionID: session, Actor: ident.Actor,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "hook: gate: %v; allowing ungoverned\n", err)
		return hookAllow(stdout, fmt.Sprintf("Trace gate error (%v); edit to %s is ungoverned.", err, rel))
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
		return hookDeny(stdout, strings.Join(msgs, "\n"))
	}
	packet, err := domain.New(st).RulesForBudget(ctx, rel, "", hookRulesBudgetChars)
	if err != nil {
		return hookAllow(stdout, "")
	}
	context := rulesPacket(packet)
	if len(res.Warnings) > 0 {
		if context != "" {
			context += "\n"
		}
		context += strings.Join(res.Warnings, "\n")
	}
	return hookAllow(stdout, context)
}
