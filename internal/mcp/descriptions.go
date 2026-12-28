package mcp

import "fmt"

// Tool descriptions are generated from the shared vocabularies in schema.go so
// a description and its input-schema enum cannot drift apart (#159). The drift
// guard is TestToolDescriptionsCoverSchemaEnums.

// refNote documents short-id/prefix/title refs on id-accepting tools.
const refNote = " Ids may be short ids (D<n>/T<n>/G<n>), UUIDs, UUID prefixes (>=6 chars), or exact titles."

var (
	descWhy = "Explain why an entity exists via causal neighborhood (retrieval.Why). Mirrors `trace why <type> <id>`." + refNote

	descContext = fmt.Sprintf(
		"Compile a rules-first task context packet: governing rules + pending proposals, task/goal core, linked provenance, decisions-first search hits, impact, optional why_trace (no graph-expansion sections). Mirrors `trace context`. "+
			"depth %s; max_layer %s; format %s (default json; prefer json, both emits a loud warning and ~2x tokens); "+
			"optional query merges agent FTS hits; task_id required.",
		join([]string{"1", "2"}), join([]string{"1", "2", "3"}), join(contextFormats)) + refNote

	descAdd = fmt.Sprintf(
		"Create a domain entity (%s). status is provenance (%s), default ACTIVE. Prefer the task/promotion path "+
			"over discovery-only edits: after a BLOCKING discovery, promote with trace_add kind=task or loop apply "+
			"spawned_tasks with discovery_id before product edits — do not discovery-only then edit. An id that "+
			"already exists is refused unless replace=true. Mirrors `trace add`.",
		join(addKinds), join(provenanceStatus)) + refNote

	descLink = fmt.Sprintf(
		"Link two entities (%s). from and to must differ. Mirrors `trace link`.", join(linkRels)) + refNote

	descTransition = fmt.Sprintf(
		"Transition a task work_state (to_state=%s). DONE requires linked Review PASS + as_operator with no linked "+
			"FAIL, or allow_done hatch (returns warning); as_operator is a conscious claim (flag≠identity / not "+
			"verified operator identity); evidence_ids alone do not authorize DONE; actor is not authorization; "+
			"missing caps fail-closed unless allow_missing_caps; allow_done does not bypass missing caps. "+
			"Mirrors `trace transition`.",
		join(workStates)) + refNote

	descReview = fmt.Sprintf(
		"Create a review (optional task link) or set result %s. action=%s. Mirrors `trace review`.",
		join(reviewResults), join(reviewActions)) + refNote

	descTasks = fmt.Sprintf(
		"List tasks (bounded). Returns {items,count,truncated,next_cursor?}. Optional goal_id, work_state (%s), "+
			"work_states, limit (default 50, cap 500), cursor. all=true is hard-capped at 500 (prefer cursor). "+
			"Ordered by created_at ASC then id ASC; rows created in the same second tie-break on id, so use cursor for "+
			"stable paging. Mirrors `trace tasks`.",
		join(workStates)) + refNote

	descImpact = fmt.Sprintf(
		"Decision impact: action=%s; finding/alternative op=%s. walk reports graph_sync_honesty. Mirrors `trace impact`.",
		join(impactActions), join(impactOps)) + refNote

	descVersion = "Return live MCP process identity {ok,name,version,project_initialized,project_root} so agents can detect a stale " +
		"stdio server after rebuild/install. Answers without an initialized store so it still works on an uninitialized " +
		"or locked project. "

	descSearch = fmt.Sprintf(
		"Decisions-first full-text search over indexed entities: decision hits rank above other "+
			"governance entities, which rank above file/symbol code hits. Args: query (required), "+
			"limit (optional, default 32, cap 64), matcher=%s, kind=%s (default all; kind=symbol for "+
			"code-symbol lookup). matcher=and (default) AND-joins the query terms; matcher=ops honors "+
			"AND|OR|NOT|NEAR, \"phrase\" and a trailing *. When a query contains operators that the "+
			"active mode did not use, the response carries query_note. Reports graph_sync_honesty. "+
			"Mirrors `trace search`.",
		join(matchers), join(searchKinds))

	descGate = fmt.Sprintf(
		"Gate check before edit/done/export: task_id required, for=%s (default edit), optional paths the action touches. "+
			"Returns {allowed, violations[], rules, warnings, claims}; other sessions' overlapping actor claims warn, never block. Resolve violations before proceeding. Mirrors `trace gate`.",
		join(gateFors)) + refNote

	descRecord = "Flight recorder: append one agent action as it happens " +
		"(type=tool.call|command.run|file.edited|session.started|session.ended|agent.note or other lowercase dotted type; " +
		"scope with task_id, entity_type+entity_id, or session_id; actor/session_id/summary stamped into payload; actor defaults from .trace/config.json). " +
		"Explicit reporting only — Trace does not capture transcripts or tool calls by itself. Mirrors `trace record`." + refNote

	descDecide = fmt.Sprintf(
		"Decision governance: action=%s; authority=%s. Record layered decisions as binding rules "+
			"(title, rule, why, parent_id, applies_to path globs). Follow accepted rules; never silently drift — "+
			"propose changes with why instead. user-authority decisions: agents may only propose, the user accepts/rejects; "+
			"agent/provisional decisions may be superseded directly with recorded why; retire ends governance without a successor, relayer moves a mis-filed layer (both why-required, audited). actor is a claimed string "+
			"(user[:name] claims the user, else agent); when a user_public_key is configured (trace auth keygen), user-authority actions require an explicit caller-supplied ed25519 signature (proof param; MCP never auto-signs from a host key) and unsigned user claims are rejected or become proposals; action=decide defaults actor/authority/applies_to from .trace/config.json when omitted. Coordination: action=claim (path and/or task_id, ttl_minutes) announces advisory presence with expiry, claim_release/claims manage it, action=actors (path/task_id) is the relevance-scoped other-actor view (overlapping claims + recent decisions, never a full dump). Routing: action=route (task_id and/or text and/or paths) returns deterministic ranked tool/skill recommendations with reasons from task text, paths, governing decisions and config routes; record=true stores a route.recommended event, record_decision=true an agent decision. Mirrors `trace decide|propose|supersede|accept|reject|decisions|claim|actors|route`.",
		join(decideActions), join(authorities)) + refNote

	descRules = "Governing accepted decisions for a path and/or task_id, ancestors first, with pending proposals and " +
		"needs_review/provisional warnings. Call BEFORE editing governed paths and follow the rules returned. " +
		"Optional budget (estimated chars) or budget_tokens (~tokens, 4 chars/token) trims low-relevance rules by " +
		"relevance score (layer/authority/scope specificity/observed affects/recency), always keeping layer-0/" +
		"user-authority/needs_review; dropped[] explains each trim with its score and sufficiency signals " +
		"full|sufficient|partial|over_budget_core. Mirrors `trace rules --for <path> [--budget <chars|Nt>]`." + refNote

	descTimeline = "Flight-recorder history in chronological (insertion) order: domain events plus recorded agent actions. " +
		"Optional task_id or entity_type+entity_id scope; unscoped = most recent across the project (limit default 50, cap 500). " +
		"Mirrors `trace timeline`." + refNote
)
