package install

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Claude Code install (Phase 4):
//
//   - repo-root .mcp.json with mcpServers.trace = resolved absolute
//     trace-mcp binary + args [-C <absProjectRoot>]. Never
//     ${workspaceFolder}: Claude Code does not substitute it, and a
//     relative root breaks when the harness cwd differs. Existing
//     servers in .mcp.json are preserved (merge, not overwrite).
//   - .claude/settings.json hooks merged safely: PreToolUse
//     (Edit|Write|MultiEdit -> trace hook pre-edit) and PostToolUse
//     (-> trace hook post-edit), replacing only prior Trace hook
//     entries and preserving everything else.
//   - continuity-loop rules in CLAUDE.md / fallback + AGENTS.md.
//
// Marker: project-relative .claude/ directory or CLAUDE.md file.
// The pre-Phase-4 .claude/trace-mcp.json snippet is removed on
// install/uninstall (Claude Code never read it).

const claudeConfigName = "trace-mcp.json" // legacy, removed on install
const claudeHookMatcher = "Edit|Write|MultiEdit"

type claudeTarget struct{}

func (claudeTarget) ID() string   { return TargetClaude }
func (claudeTarget) Tier() string { return TierConditional }

func (c claudeTarget) Detect(opts InstallOpts) DetectResult {
	root := projectRoot(opts)
	if hasClaudeMarker(root) {
		return DetectResult{Detected: true, Reason: "found Claude marker (.claude/ or CLAUDE.md) under " + root}
	}
	return DetectResult{Detected: false, Reason: "no Claude marker (.claude/ or CLAUDE.md) under " + root}
}

func claudeMCPEntry(opts InstallOpts, root string) map[string]any {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		absRoot = root
	}
	return map[string]any{
		"type":    "stdio",
		"command": mcpBin(opts),
		"args":    []string{"-C", absRoot},
	}
}

func (c claudeTarget) Install(opts InstallOpts) error {
	root := projectRoot(opts)
	if !hasClaudeMarker(root) {
		return fmt.Errorf("install: claude is CONDITIONAL — require .claude/ or CLAUDE.md under %s", root)
	}
	out := opts.Out
	if out == nil {
		out = io.Discard
	}
	errOut := opts.ErrOut
	if errOut == nil {
		errOut = io.Discard
	}

	if !opts.Write {
		doc := map[string]any{
			"mcpServers": map[string]any{"trace": claudeMCPEntry(opts, root)},
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(doc); err != nil {
			return err
		}
		fmt.Fprintf(errOut, "install: --write merges this into %s and hooks into %s\n",
			filepath.Join(root, ".mcp.json"), filepath.Join(root, ".claude", "settings.json"))
		enforcementPrintHint(errOut)
		return nil
	}

	if err := upsertClaudeMCPJSON(opts, root); err != nil {
		return err
	}
	if err := upsertClaudeSettingsHooks(opts, root); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(root, ".claude", claudeConfigName))
	fmt.Fprintf(errOut, "install: wrote %s and %s hooks\n",
		filepath.Join(root, ".mcp.json"), filepath.Join(root, ".claude", "settings.json"))
	if err := UpsertClaudeRules(root); err != nil {
		return err
	}
	return UpsertAgentsMD(root)
}

func (c claudeTarget) Uninstall(opts InstallOpts) error {
	root := projectRoot(opts)
	_ = os.Remove(filepath.Join(root, ".claude", claudeConfigName))
	if err := removeClaudeMCPJSON(root); err != nil {
		return err
	}
	if err := removeClaudeSettingsHooks(root); err != nil {
		return err
	}
	if err := StripClaudeRules(root); err != nil {
		return err
	}
	return StripAgentsMD(root)
}

// readJSONDoc reads a JSON object file; missing file = empty doc.
func readJSONDoc(path string) (map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{}, nil
		}
		return nil, err
	}
	if len(raw) == 0 {
		return map[string]any{}, nil
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("invalid JSON in %s: %w", path, err)
	}
	if doc == nil {
		doc = map[string]any{}
	}
	return doc, nil
}

func writeJSONDoc(path string, doc map[string]any) error {
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}

func upsertClaudeMCPJSON(opts InstallOpts, root string) error {
	path := filepath.Join(root, ".mcp.json")
	doc, err := readJSONDoc(path)
	if err != nil {
		return err
	}
	servers, _ := doc["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
		doc["mcpServers"] = servers
	}
	servers["trace"] = claudeMCPEntry(opts, root)
	return writeJSONDoc(path, doc)
}

func removeClaudeMCPJSON(root string) error {
	path := filepath.Join(root, ".mcp.json")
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
	servers, _ := doc["mcpServers"].(map[string]any)
	if servers == nil {
		return nil
	}
	if _, ok := servers["trace"]; !ok {
		return nil
	}
	delete(servers, "trace")
	if len(servers) == 0 {
		delete(doc, "mcpServers")
	}
	if len(doc) == 0 {
		return os.Remove(path)
	}
	return writeJSONDoc(path, doc)
}

func claudeHookEntry(opts InstallOpts, root, verb string) map[string]any {
	return map[string]any{
		"matcher": claudeHookMatcher,
		"hooks": []any{
			map[string]any{"type": "command", "command": hookCommand(opts, root, verb, "claude")},
		},
	}
}

// stripTraceHookGroups removes Trace hook commands from one
// settings hook event list, preserving other groups/commands.
func stripTraceHookGroups(list []any) []any {
	out := make([]any, 0, len(list))
	for _, item := range list {
		group, ok := item.(map[string]any)
		if !ok {
			out = append(out, item)
			continue
		}
		hooks, _ := group["hooks"].([]any)
		kept := make([]any, 0, len(hooks))
		for _, h := range hooks {
			hm, ok := h.(map[string]any)
			if ok {
				if cmd, _ := hm["command"].(string); isTraceHookCommand(cmd) {
					continue
				}
			}
			kept = append(kept, h)
		}
		if len(kept) == 0 && len(hooks) > 0 {
			continue
		}
		group["hooks"] = kept
		out = append(out, group)
	}
	return out
}

func upsertClaudeSettingsHooks(opts InstallOpts, root string) error {
	path := filepath.Join(root, ".claude", "settings.json")
	doc, err := readJSONDoc(path)
	if err != nil {
		return err
	}
	hooks, _ := doc["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
		doc["hooks"] = hooks
	}
	for event, verb := range map[string]string{"PreToolUse": "pre-edit", "PostToolUse": "post-edit"} {
		list, _ := hooks[event].([]any)
		list = stripTraceHookGroups(list)
		hooks[event] = append(list, claudeHookEntry(opts, root, verb))
	}
	return writeJSONDoc(path, doc)
}

func removeClaudeSettingsHooks(root string) error {
	path := filepath.Join(root, ".claude", "settings.json")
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
	for _, event := range []string{"PreToolUse", "PostToolUse"} {
		list, _ := hooks[event].([]any)
		if list == nil {
			continue
		}
		kept := stripTraceHookGroups(list)
		if len(kept) == 0 {
			delete(hooks, event)
		} else {
			hooks[event] = kept
		}
	}
	if len(hooks) == 0 {
		delete(doc, "hooks")
	}
	if len(doc) == 0 {
		return os.Remove(path)
	}
	return writeJSONDoc(path, doc)
}

func projectRoot(opts InstallOpts) string {
	if opts.ProjectRoot != "" {
		return opts.ProjectRoot
	}
	return "."
}

func hasClaudeMarker(root string) bool {
	claudeDir := filepath.Join(root, ".claude")
	if st, err := os.Stat(claudeDir); err == nil && st.IsDir() {
		return true
	}
	if _, err := os.Stat(filepath.Join(root, "CLAUDE.md")); err == nil {
		return true
	}
	return false
}
