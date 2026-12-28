package mcp

// ServerInstructions returns the MCP orient playbook for connected agents.
func ServerInstructions() string {
	return `## Trace MCP — start here (moat-first)

1. **Rules before edits:** trace_rules path=<path you will touch> (or task_id) — accepted decisions govern like rules, ancestors first. Follow them. Never silently break or drift from one: if reality contradicts a decision, record that and propose a change (trace_decide action=propose, with why) instead of improvising. user-authority decisions change only when the user accepts; agent/provisional decisions you may supersede directly (action=supersede) with recorded why. needs_review rules must be re-confirmed (action=reconfirm) before you rely on them — user-authority ones only by the user with a valid proof (MCP never auto-signs; unsigned user-authority actions fail closed or become proposals). Decisions are never overwritten in place: supersede/propose/retire/relayer instead. A decision that no longer applies is retired (action=retire, why required; user-authority only by the user), not deleted; a mis-filed layer/parent is fixed with action=relayer (audited).
2. **Pick work:** trace_tasks (creation order; capped page; default limit 50 — pass cursor/limit/work_state, all=true caps at 500) → trace_context task_id=<T<n>|uuid|title> [query=<optional agent query>] (prefer format=json; avoid format=both)
3. **Gate before edits:** trace_gate for=edit with the paths you will touch — or CLI trace gate --for edit; resolve violations[] before proceeding. The gate returns governing rules and blocks on needs_review governance.
4. **Review path:** trace_review before DONE; trace_transition with evidence
5. **Session lineage:** at session start call trace_decide action=session_start (or CLI trace session start) with actor/model; spawning a child agent, pass TRACE_PARENT_SESSION_ID=<your session> + TRACE_SPAWNED_BY=agent:<you> (child sets own TRACE_SESSION_ID) so decisions/events carry the spawn chain. action=lineage decision_id=<ref> traces a decision to actor/model/session chain; action=session_show session_id=<id> lists its decisions/events/children.
6. **Concurrent actors:** before editing shared paths, trace_decide action=actors path=<path> shows other sessions' relevant claims + recent decisions (relevance-scoped, not a dump); action=claim path=<path-or-glob> [task_id] announces your presence until expiry (default 2h) — the gate warns on overlap, never blocks; session_end releases your claims. CLI: trace actors --for <path>, trace claim --path <p>.
7. **Decide as you shape:** when a project-shaping choice is settled (skeleton, pages, architecture, auth, styles), record it with trace_decide action=decide (rule + why + applies_to globs + authority) so the next agent inherits it as a rule, not a rumor.
8. **Contradiction sweep:** trace_decide action=sweep (CLI trace decisions sweep) in the gap pass — deterministic polarity/antonym scan across accepted decisions + discoveries/assumptions vs rules; ranked advisory findings, resolve by relate/supersede/retire/propose, never ignore silently. **Staleness:** trace_decide action=stale (CLI trace stale) — decisions whose observed files changed in git since made/reconfirmed, dependency versions in go.mod/package.json that no longer match versions the text mentions, and old assumptions whose linked files moved; ranked advisory findings, remedy reconfirm if still true else supersede/propose/invalidate.
9. **Tool routing:** trace_decide action=route task_id=<ref> [paths=[…]] (CLI trace route --task <ref> --for <path>) — deterministic ranked tool/skill recommendations with reasons from task text, touched paths, governing decisions and .trace/config.json custom routes; advisory, record=true stores the routing as a route.recommended event.
10. **Flight recorder:** trace_record each consequential action as it happens (tool.call, command.run, file.edited, session.started/ended) scoped to the task; trace_timeline reads the history back. Trace does not capture actions you do not report.

Decisions/tasks/goals have short ids (D1/T1/G1…); anywhere an id is accepted, a short id, UUID prefix (>=6 chars), or exact title works too.

## Read tools (compose-first)

When task-scoped discovery needed, rank: trace_search → trace_why → trace_impact
Use progressive caps; never request full graph dump; trace_tasks all=true is hard-capped at 500.

There is no single explore/graph-dump tool (removed): compose trace_context + trace_search (decisions-first; kind=decision|task|symbol) + trace_why + trace_impact.

## Stale server hygiene (9/15)

After rebuilding trace-mcp: call trace_version; reload Cursor MCP / restart window.
Partial tool list (e.g. 9/15) = stale stdio process — not intentional surface reduction.

## Codegraph complement (optional)

For symbol-level code exploration in indexed repos, use separate codegraph MCP per CONTRIBUTING dual-stack section (Phase 39 S02).
Trace owns decisions, tasks, gate + evidence; Codegraph owns code graph reads.
`
}
