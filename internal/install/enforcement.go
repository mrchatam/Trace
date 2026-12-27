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

// ParentOrchestratorRule documents the parent-orchestrator TRACE_TASK_ID ownership
// contract (INT-04 / FM-04). This is a document-level constant; the enforcement
// implementation is the existing CursorLoopGateHookScript preToolUse path.
//
// failClosed policy (Option A): When TRACE_TASK_ID is absent and
// .trace/config.json has enforce=strict, deny the edit. off/warn/missing
// preserve default-off allow. Option B (parent-orchestrator detection) is out.
const ParentOrchestratorRule = `Parent orchestrator TRACE_TASK_ID ownership (INT-04 / FM-04):

1. The parent orchestrator MUST set TRACE_TASK_ID to the active seed task UUID
   before any product-code edit and before delegating work to any subagent.
2. Parent owns the Trace graph for the active task: gap pass, discoveries, and
   decisions. Do not complete an edit path by offloading graph-only work to
   workers while the parent edits without TRACE_TASK_ID / gate.
3. Worker inheritance: before each worker, set TRACE_TASK_ID and
   TRACE_PROJECT_ROOT; put workspace path + task UUID in every worker prompt;
   workers must export the same env before product edits. Do not assume Cursor
   Multitask inherits parent env automatically.
4. preToolUse deny fires when a Write/edit is attempted without an active
   TRACE_TASK_ID under enforce=strict — enforced via CursorLoopGateHookScript
   (.cursor/hooks/trace-loop-gate.sh). Option A applies per process to that
   process's TRACE_TASK_ID.
5. failClosed (Option A): When TRACE_TASK_ID is absent AND .trace/config.json
   enforce=strict, deny the edit rather than allowing untracked work.
   off/warn/missing/invalid enforce still allow (default-off preserved).
6. Multitask limit: Trace cannot product-enforce worker env inheritance or
   detect "parent orchestrator" (Option B deferred). Rules + Option A hook are
   the harness choke points; orchestrators still verify board order.

Implementation path: see CursorLoopGateHookScript in internal/install/enforcement.go.`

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
   (` + "`trace propose <id> --why …`" + ` / MCP ` + "`trace_decide action=propose`" + `)
   and keep following the current rule until it is accepted.
   ` + "`needs_review`" + ` rules must be re-confirmed before you rely on them.
2. **Session lineage:** start with ` + "`trace session start`" + ` (MCP
   ` + "`trace_decide action=session_start`" + `); spawning a child agent, pass
   ` + "`TRACE_PARENT_SESSION_ID=<your session> TRACE_SPAWNED_BY=agent:<you>`" + `
   so its decisions/events carry the spawn chain. ` + "`trace whoami`" + `
   shows effective identity; ` + "`trace decisions lineage <ref>`" + ` traces a
   decision to actor/model/session chain. Concurrent actors:
   ` + "`trace actors --for <path>`" + ` (MCP ` + "`trace_decide action=actors`" + `)
   shows other sessions' relevant claims + recent decisions;
   ` + "`trace claim --path <p>`" + ` (action=claim) announces your presence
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
   rejects, with the reason recorded. Changing an agent decision:
   supersede it with a recorded why, never edit history away.
4. **Record consequential actions:** ` + "`trace record`" + ` / MCP
   ` + "`trace_record`" + ` each consequential action as it happens
   (session.started/ended, tool.call, command.run, file.edited).
   Trace does not capture what nobody reports.
5. **Gate before done:** ` + "`trace gate --for done`" + ` (add
   ` + "`--task \"$TRACE_TASK_ID\"`" + ` when a seed task is active) and resolve
   ` + "`violations[]`" + `, including ` + "`needs_review`" + ` governance, before
   marking work DONE. Before edits under an active task, also
   ` + "`trace gate --task \"$TRACE_TASK_ID\" --for edit`" + `.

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

// CursorLoopGateHookScript is the preToolUse shell script body.
// Option A failClosed: empty TRACE_TASK_ID + enforce=strict → deny; otherwise
// empty task allows (default-off). Task set → existing gate path.
func CursorLoopGateHookScript() string {
	return `#!/usr/bin/env bash
set -euo pipefail
input="$(cat)"
task_id="${TRACE_TASK_ID:-}"
root="${TRACE_PROJECT_ROOT:-$PWD}"
if [[ -z "$task_id" ]]; then
  # Option A: failClosed only when enforce=strict (mirror LoadEnforceMode fail-open).
  cfg="$root/.trace/config.json"
  if [[ -f "$cfg" ]] && grep -q '"enforce"[[:space:]]*:[[:space:]]*"strict"' "$cfg" 2>/dev/null; then
    echo '{"permission":"deny","user_message":"TRACE_TASK_ID required when .trace/config.json enforce=strict. Set TRACE_TASK_ID to the active seed task UUID before editing.","agent_message":"Set TRACE_TASK_ID to the active seed task UUID before editing product code."}'
    exit 2
  fi
  echo '{"permission":"allow"}'
  exit 0
fi
if ! command -v trace >/dev/null 2>&1; then
  echo '{"permission":"allow"}'
  exit 0
fi
if trace -C "$root" gate --task "$task_id" --for edit >/dev/null 2>&1; then
  echo '{"permission":"allow"}'
  exit 0
fi
msg="Trace gate blocked edit for task ${task_id}. Run: trace gate --task ${task_id} --for edit"
# JSON string escape (quotes/backslashes); avoid bash %q which is not JSON.
msg_json=${msg//\\/\\\\}
msg_json=${msg_json//\"/\\\"}
printf '{"permission":"deny","user_message":"%s","agent_message":"Resolve gate violations (trace gate --for edit) before editing product code."}\n' "$msg_json"
exit 2
`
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
