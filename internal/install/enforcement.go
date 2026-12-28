package install

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	enforcementBeginMarker = "# begin-trace-enforcement"
	enforcementEndMarker   = "# end-trace-enforcement"

	cursorRulesRelPath  = ".cursor/rules/trace-enforcement.mdc"
	claudeFallbackRules = ".claude/trace-enforcement-rules.md"
	cursorHookScriptRel = ".cursor/hooks/trace-loop-gate.sh"
	cursorHooksJSONRel  = ".cursor/hooks.json"
)

// ParentOrchestratorRule documents task-optional governance
// (Phase 4): hooks and the gate are path-scoped, TRACE_TASK_ID is
// an optional seed-task link, never a precondition for editing.
const ParentOrchestratorRule = `Parent orchestrator — task-optional governance (Phase 4):

1. Hooks govern by path: pre-edit injects governing decisions and
   denies needs_review governance; post-edit logs file.edited +
   observed affects. No TRACE_TASK_ID is required to edit.
2. When a seed task is active, set TRACE_TASK_ID to its short id or
   UUID so records/decisions link to it; workers inherit it via env.
   Absence of a task never blocks governed work by itself.
3. Parent owns the Trace graph for the active task: gap pass,
   discoveries, and decisions. Do not offload graph-only work to
   workers while the parent edits unrecorded.
4. Worker inheritance: pass TRACE_TASK_ID (when set),
   TRACE_PARENT_SESSION_ID and TRACE_SPAWNED_BY in every worker
   prompt; do not assume the harness inherits parent env.
5. failClosed stays false in installed hook config so a hook crash
   never locks the editor out; a needs_review deny still travels in
   the hook JSON permission field.`

// ContinuityLoopMarkdown is the shared agent-decision continuity loop
// installed into every agent instruction surface (AGENTS.md, CLAUDE.md,
// Cursor rules). Trace is not only a record of the user's decisions:
// agents record their own shaping decisions so consistency survives an
// agent or session change.
func ContinuityLoopMarkdown() string {
	return `## Trace continuity loop (every agent, every session)

Trace keeps decisions consistent across agents and sessions — the
user's decisions and your own. A new session inherits settled choices
as rules with reasons, instead of re-deciding or silently undoing them.

1. **Rules before edits (unconditional):** before editing a path, run
   ` + "`trace rules --for <path>`" + ` (or MCP ` + "`trace_rules`" + `) and follow the
   governing decisions, ancestors first — including decisions previous
   agents recorded. Never silently break or drift from one: if reality
   contradicts a decision, propose a change with why
   (` + "`trace propose <id> --why …`" + ` / MCP ` + "`trace_propose action=propose`" + `)
   and keep following the current rule until it is accepted. While a
   proposal targeting a governing decision is pending, hooks/gate
   deny edits to governed paths — resolve it (user accepts/rejects,
   or the author withdraws: ` + "`trace withdraw <id> --by <author> --why …`" + `)
   instead of building against either rule. One pending proposal per
   decision; a second is refused naming the existing one.
   ` + "`needs_review`" + ` rules must be re-confirmed before you rely on them.
2. **Session lineage:** start with ` + "`trace session start`" + `; spawning a child agent, pass
   ` + "`TRACE_PARENT_SESSION_ID=<your session> TRACE_SPAWNED_BY=agent:<you>`" + `
   so its decisions/events carry the spawn chain. ` + "`trace whoami`" + `
   shows effective identity; ` + "`trace decisions lineage <ref>`" + ` traces a
   decision to actor/model/session chain. Concurrent actors:
   ` + "`trace actors --for <path>`" + ` shows other sessions' relevant
   claims + recent decisions; ` + "`trace claim --path <p>`" + ` announces your presence
   until expiry — gate overlap warns, never blocks; session end
   releases your claims.
3. **Decide as you shape:** when you settle a project-shaping choice
   (skeleton, pages, contents, styles, architecture, auth, data model),
   record your own decision before building on it:
   ` + "`trace decide \"<title>\" --rule \"…\" --why \"…\" --applies-to '<glob>' --authority agent|user --by agent:<you>`" + `
   (or MCP ` + "`trace_decide action=decide`" + `). Rule = the enforceable
   statement, why = the reason the next agent needs, applies_to = the
   code it governs. Agent-authority decisions bind immediately;
   user-authority decisions you can only propose — the user accepts or
   rejects, with the reason recorded (you may withdraw your own
   proposal). Root agent decisions default to layer 2; layer 0 is the
   user's skeleton — pass --layer explicitly only when you mean it.
   Changing an agent decision:
   supersede it with a recorded why, never edit history away.
4. **Record consequential actions:** ` + "`trace record`" + ` / MCP
   ` + "`trace_timeline action=record`" + ` each consequential action as it happens
   (session.started/ended, tool.call, command.run, file.edited).
   Installed hooks report edits automatically; Trace does not
   capture what nobody reports.
5. **Gate before done:** ` + "`trace gate --for done --changed`" + ` (add
   ` + "`--task \"$TRACE_TASK_ID\"`" + ` when a seed task is active) and resolve
   ` + "`violations[]`" + `, including ` + "`needs_review`" + ` governance, before
   marking work DONE. Installed pre-edit hooks gate each edit by
   path; without hooks, run ` + "`trace gate --for edit --path <p>`" + ` first.

Secondary task mechanics: when a Trace seed task is active, set
` + "`TRACE_TASK_ID`" + ` to its UUID; ` + "`--enforce`" + ` on DONE / seed export and
` + "`.trace/config.json`" + ` ` + "`enforce`" + ` (default off) are opt-in strictness.
`
}

// EnforcementRulesMarkdown returns the shared enforcement rules body (stderr hint / docs).
func EnforcementRulesMarkdown() string {
	return ContinuityLoopMarkdown() + `
Installed by trace install. Environment: ` + "`TRACE_TASK_ID`" + ` (active task UUID, when a seed task is active), ` + "`TRACE_PROJECT_ROOT`" + ` (optional -C root). Local config: ` + "`.trace/config.json`" + ` (` + "`enforce`" + `, default off).
`
}

// AgentsEnforcementBlock returns the AGENTS.md / CLAUDE.md marker-delimited block.
func AgentsEnforcementBlock() string {
	return enforcementBeginMarker + "\n" + ContinuityLoopMarkdown() + "\n" + GapPassPrompt + "\n" + ParentOrchestratorRule + "\n" + enforcementEndMarker + "\n"
}

func cursorRulesMDCContent() string {
	return `---
description: Trace continuity loop — rules before edits, decide as you shape
alwaysApply: true
---

` + ContinuityLoopMarkdown() + "\n" + GapPassPrompt + "\n" + ParentOrchestratorRule + "\n"
}

func claudeFallbackRulesContent() string {
	return "# Trace continuity loop (installed by trace install claude --write)\n\n" + ContinuityLoopMarkdown() + "\n" + GapPassPrompt + "\n" + ParentOrchestratorRule + "\n"
}

// UpsertAgentsMD merges the enforcement block into AGENTS.md under root.
func UpsertAgentsMD(root string) error {
	path := filepath.Join(root, "AGENTS.md")
	var existing []byte
	if raw, err := os.ReadFile(path); err == nil {
		existing = raw
	} else if !os.IsNotExist(err) {
		return err
	}
	block := AgentsEnforcementBlock()
	updated := UpsertMarkedFragment(string(existing), enforcementBeginMarker, enforcementEndMarker, block)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(updated), 0o644)
}

// StripAgentsMD removes the enforcement block from AGENTS.md.
func StripAgentsMD(root string) error {
	path := filepath.Join(root, "AGENTS.md")
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	updated := RemoveMarkedFragment(string(raw), enforcementBeginMarker, enforcementEndMarker)
	if updated == string(raw) {
		return nil
	}
	if strings.TrimSpace(updated) == "" {
		return os.Remove(path)
	}
	return os.WriteFile(path, []byte(updated), 0o644)
}

// UpsertClaudeRules writes enforcement rules into CLAUDE.md or fallback file.
func UpsertClaudeRules(root string) error {
	claudeMD := filepath.Join(root, "CLAUDE.md")
	if _, err := os.Stat(claudeMD); err == nil {
		raw, err := os.ReadFile(claudeMD)
		if err != nil {
			return err
		}
		block := AgentsEnforcementBlock()
		updated := UpsertMarkedFragment(string(raw), enforcementBeginMarker, enforcementEndMarker, block)
		return os.WriteFile(claudeMD, []byte(updated), 0o644)
	}
	claudeDir := filepath.Join(root, ".claude")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(root, claudeFallbackRules)
	return os.WriteFile(path, []byte(claudeFallbackRulesContent()), 0o644)
}

// StripClaudeRules removes enforcement rules from CLAUDE.md or fallback file.
func StripClaudeRules(root string) error {
	claudeMD := filepath.Join(root, "CLAUDE.md")
	if raw, err := os.ReadFile(claudeMD); err == nil {
		updated := RemoveMarkedFragment(string(raw), enforcementBeginMarker, enforcementEndMarker)
		if updated != string(raw) {
			if strings.TrimSpace(updated) == "" {
				return os.Remove(claudeMD)
			}
			return os.WriteFile(claudeMD, []byte(updated), 0o644)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	path := filepath.Join(root, claudeFallbackRules)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// WriteCursorRulesMDC writes .cursor/rules/trace-enforcement.mdc.
func WriteCursorRulesMDC(root string) error {
	path := filepath.Join(root, cursorRulesRelPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(cursorRulesMDCContent()), 0o644)
}

// RemoveCursorRulesMDC deletes the Cursor rules file.
func RemoveCursorRulesMDC(root string) error {
	path := filepath.Join(root, cursorRulesRelPath)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func hasCursorDir(root string) bool {
	cursorDir := filepath.Join(root, ".cursor")
	st, err := os.Stat(cursorDir)
	return err == nil && st.IsDir()
}

func enforcementPrintHint(errOut interface{ Write([]byte) (int, error) }) {
	if errOut == nil {
		return
	}
	fmt.Fprint(errOut, EnforcementRulesMarkdown())
}
