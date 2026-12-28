# Trace continuity loop (installed by trace install claude --write)

## Trace continuity loop (every agent, every session)

Trace keeps decisions consistent across agents and sessions — the
user's decisions and your own. A new session inherits settled choices
as rules with reasons, instead of re-deciding or silently undoing them.

1. **Rules before edits (unconditional):** before editing a path, run
   `trace rules --for <path>` (or MCP `trace_rules`) and follow the
   governing decisions, ancestors first — including decisions previous
   agents recorded. Never silently break or drift from one: if reality
   contradicts a decision, propose a change with why
   (`trace propose <id> --why …` / MCP `trace_propose action=propose`)
   and keep following the current rule until it is accepted. While a
   proposal targeting a governing decision is pending, hooks/gate
   deny edits to governed paths — resolve it (user accepts/rejects,
   or the author withdraws: `trace withdraw <id> --by <author> --why …`)
   instead of building against either rule. One pending proposal per
   decision; a second is refused naming the existing one.
   `needs_review` rules must be re-confirmed before you rely on them.
2. **Session lineage:** start with `trace session start`; spawning a child agent, pass
   `TRACE_PARENT_SESSION_ID=<your session> TRACE_SPAWNED_BY=agent:<you>`
   so its decisions/events carry the spawn chain. `trace whoami`
   shows effective identity; `trace decisions lineage <ref>` traces a
   decision to actor/model/session chain. Concurrent actors:
   `trace actors --for <path>` shows other sessions' relevant
   claims + recent decisions; `trace claim --path <p>` announces your presence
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
   rejects, with the reason recorded (you may withdraw your own
   proposal). Root agent decisions default to layer 2; layer 0 is the
   user's skeleton — pass --layer explicitly only when you mean it.
   Changing an agent decision:
   supersede it with a recorded why, never edit history away.
4. **Record consequential actions:** `trace record` / MCP
   `trace_timeline action=record` each consequential action as it happens
   (session.started/ended, tool.call, command.run, file.edited).
   Installed hooks report edits automatically; Trace does not
   capture what nobody reports.
5. **Gate before done:** `trace gate --for done --changed` (add
   `--task "$TRACE_TASK_ID"` when a seed task is active) and resolve
   `violations[]`, including `needs_review` governance, before
   marking work DONE. Installed pre-edit hooks gate each edit by
   path; without hooks, run `trace gate --for edit --path <p>` first.

Secondary task mechanics: when a Trace seed task is active, set
`TRACE_TASK_ID` to its UUID; `--enforce` on DONE / seed export and
`.trace/config.json` `enforce` (default off) are opt-in strictness.

After completing build work, run a mandatory gap pass:
0. **Continuity check:** every project-shaping decision you made this session is recorded (`trace decide` with rule + why + applies_to), so the next agent/session inherits it. Unrecorded shaping choices are gaps.
1. Check `trace decisions conflicts` for possible-conflict pairs and `trace stale` for drifted decisions — resolve by relate/supersede/retire/propose or record why they compose. Then call `trace gate --for done --changed` (task optional) to surface open gaps (violations/warnings), and `trace rules --for <path>` for governing decisions.
2. For each BLOCKING gap: either fix inline or spawn a new task via `trace add task`.
3. **Post-discovery nudge (FM-08):** after `trace add discovery` (CLI) (especially BLOCKING), promote to a task via `trace add task --from-discovery <id>` **before product edits** — prefer the task/promotion path; do not discovery-only then edit.
4. After `trace seed import`, read stdout `promotion_candidates` and promote or explicitly decline — do not invent task UUIDs.
5. **Write-before-export (required):** before any `trace seed export --strict --enforce`, record ≥1 discovery OR ≥1 decision linked to `$TRACE_TASK_ID` (`trace add discovery`, or a governed decision via `trace decide --rule …` linked to the task). Do not export first and backfill later — thin graphs (discoveries=0 decisions=0) fail `--strict --enforce`.
6. Only after those writes: `trace seed export -o trace/graph.json --strict --enforce`.
7. Do not mark the task DONE until `violations[]` is empty.
Parent orchestrator — task-optional governance (Phase 4):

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
   the hook JSON permission field.
