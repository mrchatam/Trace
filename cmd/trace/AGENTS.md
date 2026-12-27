# begin-trace-enforcement
## Trace continuity loop (every agent, every session)

Trace keeps decisions consistent across agents and sessions — the
user's decisions and your own. A new session inherits settled choices
as rules with reasons, instead of re-deciding or silently undoing them.

1. **Rules before edits (unconditional):** before editing a path, run
   `trace rules --for <path>` (or MCP `trace_rules`) and follow the
   governing decisions, ancestors first — including decisions previous
   agents recorded. Never silently break or drift from one: if reality
   contradicts a decision, propose a change with why
   (`trace propose <id> --why …` / MCP `trace_decide action=propose`)
   and keep following the current rule until it is accepted.
   `needs_review` rules must be re-confirmed before you rely on them.
2. **Session lineage:** start with `trace session start` (MCP
   `trace_decide action=session_start`); spawning a child agent, pass
   `TRACE_PARENT_SESSION_ID=<your session> TRACE_SPAWNED_BY=agent:<you>`
   so its decisions/events carry the spawn chain. `trace whoami`
   shows effective identity; `trace decisions lineage <ref>` traces a
   decision to actor/model/session chain. Concurrent actors:
   `trace actors --for <path>` (MCP `trace_decide action=actors`)
   shows other sessions' relevant claims + recent decisions;
   `trace claim --path <p>` (action=claim) announces your presence
   until expiry — gate overlap warns, never blocks; session end
   releases your claims.
3. **Decide as you shape:** when you settle a project-shaping choice
   (skeleton, pages, contents, styles, architecture, auth, data model),
   record your own decision before building on it:
   `trace decide "<title>" --rule "…" --why "…" --applies-to '<glob>' --authority agent|user --by agent:<you>`
   (or MCP `trace_decide action=decide`). Rule = the enforceable
   statement, why = the reason the next agent needs, applies_to = the
   code it governs. Agent-authority decisions bind immediately;
   user-authority decisions you can only propose — the user accepts or
   rejects, with the reason recorded. Changing an agent decision:
   supersede it with a recorded why, never edit history away.
4. **Record consequential actions:** `trace record` / MCP
   `trace_record` each consequential action as it happens
   (session.started/ended, tool.call, command.run, file.edited).
   Trace does not capture what nobody reports.
5. **Gate before done:** `trace gate --for done` (add
   `--task "$TRACE_TASK_ID"` when a seed task is active) and resolve
   `violations[]`, including `needs_review` governance, before
   marking work DONE. Before edits under an active task, also
   `trace gate --task "$TRACE_TASK_ID" --for edit`.

Secondary task mechanics: when a Trace seed task is active, set
`TRACE_TASK_ID` to its UUID; `--enforce` on DONE / seed export and
`.trace/config.json` `enforce` (default off) are opt-in strictness.

After completing build work, run a mandatory gap pass:
0. **Continuity check:** every project-shaping decision you made this session is recorded (`trace decide` with rule + why + applies_to), so the next agent/session inherits it. Unrecorded shaping choices are gaps.
1. Run `trace decisions sweep` — resolve ranked contradiction findings (relate/supersede/retire/propose) or record why they compose. Then call `trace gate --task "$TRACE_TASK_ID" --for done` to surface open gaps (violations/warnings), and `trace rules --for <path>` for governing decisions.
2. For each BLOCKING gap: either fix inline or spawn a new task via `trace add task`.
3. **Post-discovery nudge (FM-08):** after `trace add discovery` / MCP `trace_add` kind=discovery (especially BLOCKING), promote to a task via `trace add task --from-discovery <id>` **before product edits** — prefer the task/promotion path; do not discovery-only then edit.
4. After `trace seed import`, read stdout `promotion_candidates` and promote or explicitly decline — do not invent task UUIDs.
5. **Write-before-export (required):** before any `trace seed export --strict --enforce`, record ≥1 discovery OR ≥1 decision linked to `$TRACE_TASK_ID` (`trace add discovery`, or a governed decision via `trace decide --rule …` linked to the task). Do not export first and backfill later — thin graphs (discoveries=0 decisions=0) fail `--strict --enforce`.
6. Only after those writes: `trace seed export -o trace/graph.json --strict --enforce`.
7. Do not mark the task DONE until `violations[]` is empty.
Parent orchestrator TRACE_TASK_ID ownership (INT-04 / FM-04):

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

Implementation path: see CursorLoopGateHookScript in internal/install/enforcement.go.
# end-trace-enforcement
