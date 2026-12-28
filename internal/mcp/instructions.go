package mcp

// ServerInstructions returns the MCP orient playbook (Phase 4 slim:
// 6 tools; hooks do per-edit governance, MCP is the explicit loop).
func ServerInstructions() string {
	return `## Trace — decision governance (6 tools)

Accepted decisions bind like rules, ancestors first. Never silently
drift: supersede agent decisions with recorded why; propose
user-authority changes and keep following the current rule until
accepted — while a proposal targeting a governing decision is
pending, hooks/gate deny edits to governed paths; resolve it
(user accept/reject, or author withdraw) instead of building
against either rule. One pending proposal per decision.
needs_review rules must be re-confirmed before reliance
(user-authority only by the user with proof; MCP never auto-signs,
unsigned user actions fail closed or become proposals). Decisions
are never overwritten: supersede/propose/retire/relayer instead;
rename scope moves use action=rescope (preserves rule/why).

Loop:
1. trace_rules path=<path you will touch> before edits; follow rules.
   Installed hooks already inject these per edit and deny
   needs_review/pending-proposal governance — resolve denies.
2. trace_gate for=edit paths=[...] before edits without hooks;
   for=done changed=true before marking work done.
3. Decide as you shape: trace_decide action=decide (rule+why+
   applies_to+authority) for settled project-shaping choices, yours
   included, so the next agent/session inherits them as rules.
   trace_propose action=propose|accept|reject|withdraw for proposals.
   Root agent decisions default layer 2; layer 0 is the user skeleton.
4. trace_timeline action=record each consequential action;
   action=list reads history. Hooks report edits; report the rest.
5. Discovery: trace_why action=search|why|impact|stale. Never dump
   the full graph.

Ids: short id (D1/T1), UUID prefix >=6, or exact title anywhere.
Tasks/goals/reviews/claims/sessions live in the CLI (trace tasks,
trace claim, trace session), not MCP. Stale stdio after rebuild:
restart the MCP server; a tool list other than the 6 above is stale.
`
}
