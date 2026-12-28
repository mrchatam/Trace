package mcp

import "fmt"

// Tool descriptions are generated from the shared vocabularies in
// schema.go so a description and its input-schema enum cannot drift
// apart (#159). Phase 4 slim surface: 6 tools, terse prose, locked
// by the token-budget regression test (<7,500 chars total prose
// across descriptions + instructions + schema descriptions).

const refNote = " Ids: short id (D<n>/T<n>), UUID, prefix >=6, or exact title."

var (
	descRules = "Governing accepted decisions for a path/task, ancestors first, with pending proposals. Call before editing; follow the rules. Optional budget/budget_tokens trims low-relevance rules (dropped[] explains). core=true returns always-on core rules." + refNote

	descDecide = fmt.Sprintf(
		"Record/change decisions: action=%s; authority=%s. Accepted decisions bind like rules; never drift silently — supersede agent decisions with why, propose user-authority changes via trace_propose. MCP never auto-signs: user-authority needs caller proof or it proposes/fails closed.",
		join(decideActions), join(authorities)) + refNote

	descPropose = fmt.Sprintf(
		"Proposal flow: action=%s. propose a change with why (current rule binds; edits to governed paths block while pending; one pending proposal per decision); accept/reject (authority agent|user|provisional; user-authority only by the user, with proof when enforced); withdraw takes back your own proposal.",
		join(proposeActions)) + refNote

	descGate = fmt.Sprintf(
		"Gate before edit/done/export: for=%s (default edit), task_id optional when paths or changed=true given. Returns {allowed,violations,rules,warnings,claims}; edit/done block on needs_review and pending proposals targeting governing decisions; claims warn only.",
		join(gateFors)) + refNote

	descWhy = fmt.Sprintf(
		"Read/discovery: action=%s. why explains an entity; impact reports a decision's declared+observed blast radius; stale lists drifted decisions; search is decisions-first FTS (matcher=%s, kind=%s).",
		join(whyActions), join(matchers), join(searchKinds)) + refNote

	descTimeline = fmt.Sprintf(
		"Flight recorder: action=%s. record one consequential action as it happens (type e.g. tool.call|command.run|file.edited|agent.note); list reads history back (task/entity scope, limit). Explicit reporting only.",
		join(timelineActions)) + refNote
)

// toolDescriptions maps registered tool name to its description;
// the token-budget test sums these with instructions + schema prose.
func toolDescriptions() map[string]string {
	return map[string]string{
		"trace_rules":    descRules,
		"trace_decide":   descDecide,
		"trace_propose":  descPropose,
		"trace_gate":     descGate,
		"trace_why":      descWhy,
		"trace_timeline": descTimeline,
	}
}
