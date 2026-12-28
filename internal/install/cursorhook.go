package install

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const cursorHookMatcher = "Write|StrReplace|ApplyPatch|EditNotebook"

// HookDriftNote documents the Cursor upgrade schema compatibility
// verification steps after any Cursor upgrade (INT-11).
//
// Phase 4 wiring: .cursor/hooks.json preToolUse runs
// `trace hook pre-edit`, postToolUse and afterFileEdit run
// `trace hook post-edit`; the harness hook JSON reaches the binary
// on stdin untouched (the legacy shell script discarded the path
// and demanded TRACE_TASK_ID). failClosed stays false so a hook
// crash never locks the editor out; needs_review governance still
// denies via the JSON permission field.
const HookDriftNote = `Hook drift verification (INT-11) — run after each Cursor upgrade:

1. Run ` + "`trace install detect`" + ` (or ` + "`trace install cursor-hook`" + ` without --write) to
   verify .cursor/hooks.json schema compatibility.
2. Schema fields to watch: preToolUse/postToolUse/afterFileEdit entry
   format in .cursor/hooks.json (each entry:
   {"command": "... trace hook pre-edit|post-edit", "matcher": "...",
   "failClosed": false}).
3. Escalation: if schema drift is detected, re-run
   ` + "`trace install cursor-hook --write`" + ` to regenerate the Trace
   entries from the current template.`

type cursorHookTarget struct{}

func (cursorHookTarget) ID() string   { return TargetCursorHook }
func (cursorHookTarget) Tier() string { return TierConditional }

func (c cursorHookTarget) Detect(opts InstallOpts) DetectResult {
	root := projectRoot(opts)
	if hasCursorDir(root) {
		return DetectResult{Detected: true, Reason: "found .cursor/ under " + root}
	}
	if hasTraceHookInHooksJSON(root) {
		return DetectResult{Detected: true, Reason: "found trace hook in .cursor/hooks.json under " + root}
	}
	return DetectResult{Detected: false, Reason: "no .cursor/ under " + root}
}

func (c cursorHookTarget) Install(opts InstallOpts) error {
	root := projectRoot(opts)
	errOut := opts.ErrOut
	if errOut == nil {
		errOut = io.Discard
	}

	if !opts.Write {
		fmt.Fprint(errOut, EnforcementRulesMarkdown())
		fmt.Fprintf(errOut, "install: cursor-hook preToolUse → %s; postToolUse/afterFileEdit → %s (requires .cursor/ under project)\n",
			hookCommand(opts, root, "pre-edit", "cursor"), hookCommand(opts, root, "post-edit", "cursor"))
		return nil
	}

	if !hasCursorDir(root) {
		return fmt.Errorf("install: cursor-hook is CONDITIONAL — require .cursor/ under %s", root)
	}
	if err := upsertCursorHooksJSON(opts, root); err != nil {
		return err
	}
	// Legacy shell script is superseded by the Go hook command.
	_ = os.Remove(filepath.Join(root, cursorHookScriptRel))
	if err := UpsertAgentsMD(root); err != nil {
		return err
	}
	fmt.Fprintf(errOut, "install: wrote %s (preToolUse/postToolUse/afterFileEdit → trace hook)\n",
		filepath.Join(root, cursorHooksJSONRel))
	return nil
}

func (c cursorHookTarget) Uninstall(opts InstallOpts) error {
	root := projectRoot(opts)
	_ = os.Remove(filepath.Join(root, cursorHookScriptRel))
	if err := removeTraceHookFromHooksJSON(root); err != nil {
		return err
	}
	return StripAgentsMD(root)
}

func hasTraceHookInHooksJSON(root string) bool {
	raw, err := os.ReadFile(filepath.Join(root, cursorHooksJSONRel))
	if err != nil {
		return false
	}
	return isTraceHookCommand(string(raw))
}

// cursorHookEvents maps hooks.json events to hook verbs.
var cursorHookEvents = map[string]string{
	"preToolUse":    "pre-edit",
	"postToolUse":   "post-edit",
	"afterFileEdit": "post-edit",
}

func stripTraceCursorEntries(list []any) []any {
	out := make([]any, 0, len(list))
	for _, item := range list {
		m, ok := item.(map[string]any)
		if ok {
			if cmd, _ := m["command"].(string); isTraceHookCommand(cmd) {
				continue
			}
		}
		out = append(out, item)
	}
	return out
}

func upsertCursorHooksJSON(opts InstallOpts, root string) error {
	path := filepath.Join(root, cursorHooksJSONRel)
	doc, err := readJSONDoc(path)
	if err != nil {
		return err
	}
	hooks, _ := doc["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
		doc["hooks"] = hooks
	}
	for event, verb := range cursorHookEvents {
		list, _ := hooks[event].([]any)
		list = stripTraceCursorEntries(list)
		entry := map[string]any{
			"command":    hookCommand(opts, root, verb, "cursor"),
			"matcher":    cursorHookMatcher,
			"failClosed": false,
		}
		hooks[event] = append(list, entry)
	}
	return writeJSONDoc(path, doc)
}

func removeTraceHookFromHooksJSON(root string) error {
	path := filepath.Join(root, cursorHooksJSONRel)
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	doc, err := readJSONDoc(path)
	if err != nil {
		return err
	}
	hooks, _ := doc["hooks"].(map[string]any)
	if hooks == nil {
		return nil
	}
	changed := false
	for event := range cursorHookEvents {
		list, _ := hooks[event].([]any)
		if list == nil {
			continue
		}
		kept := stripTraceCursorEntries(list)
		if len(kept) != len(list) {
			changed = true
		}
		if len(kept) == 0 {
			delete(hooks, event)
		} else {
			hooks[event] = kept
		}
	}
	// Legacy installs only had preToolUse; also sweep any other
	// event lists carrying our command.
	for event, raw := range hooks {
		if _, known := cursorHookEvents[event]; known {
			continue
		}
		list, _ := raw.([]any)
		if list == nil {
			continue
		}
		kept := stripTraceCursorEntries(list)
		if len(kept) != len(list) {
			changed = true
			if len(kept) == 0 {
				delete(hooks, event)
			} else {
				hooks[event] = kept
			}
		}
	}
	if !changed {
		return nil
	}
	if len(hooks) == 0 {
		delete(doc, "hooks")
	}
	if len(doc) == 0 {
		return os.Remove(path)
	}
	return writeJSONDoc(path, doc)
}
