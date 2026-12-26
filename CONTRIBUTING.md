# Contributing

## Project direction

Trace is a decision record + flight recorder for AI coding agents.
The direction is decision governance: layered decisions that bind
future agent work like rules, scoped to the code they govern, changed
only through a recorded protocol with explicit authority. It is not a
general knowledge graph, agent-memory system, planner, or deliberation
loop — those subsystems were removed; do not reintroduce them without
a deliberate design decision.

Good contributions improve one or more of:

- decision capture, scoping, and change protocol;
- gate enforcement (`internal/gate` is the seam);
- recorder fidelity (explicit, append-only, insertion-ordered);
- provenance and review evidence before DONE;
- bounded context delivery (`context`, `why`, `search`);
- large-repository index performance.

## Design preference

- Deterministic, declared applicability over inferred relevance.
- Explicit provenance; never silently mutate state from an agent claim.
- Small composable interfaces; adapters over hard-coded integrations.
- No giant generic ontologies; no full-project context dumps.
- Schema migrations are append-only: old tables from removed
  subsystems stay harmless in existing DBs; do not rewrite history.

## Agent workflow (local)

Moat-first orient (MCP + CLI): pick work with `trace_tasks`, load
bounded context with `trace_context`, run `trace_gate` (for=edit, with
the paths you will touch) before product edits, record consequential
actions with `trace_record`, `trace_review` before DONE. For
task-scoped discovery compose `trace_search` → `trace_why` →
`trace_impact` with progressive caps, never a full graph dump. The MCP
server exposes this playbook in its `Instructions` field.

Harness install (`trace install cursor|claude|cursor-hook`) writes
rules and an optional pre-edit hook that **calls** `trace gate` —
best-effort reminders, not a second policy engine. Default
`.trace/config.json` enforce mode is off; teams opt in explicitly.

After rebuilding `trace-mcp`, reload the MCP connection and confirm
with `trace_version`. A partial tool list (e.g. 9/16) means a stale
stdio process. CGO: `trace` requires `CGO_ENABLED=1` plus a C compiler
(tree-sitter analyzers); `trace-mcp` is pure Go and builds with
`CGO_ENABLED=0`.

## Portable graph (git)

The live store is `<projectRoot>/.trace/trace.db` only (`.trace/`
gitignored). A root-level `trace.db` is not the Trace store. The
portable seed graph lives at `trace/graph.json`:

1. Before a PR that changes entities/links, run
   `trace seed export -o trace/graph.json`.
2. Clone recipe: `trace init` → `trace seed import trace/graph.json`
   → `trace index`.
3. Git author + commit SHA and `exported_at_commit` are snapshot
   evidence, not identity. Actor / `as_operator` are not authentication.
4. Merge conflicts on `trace/graph.json` resolve manually in git
   (no merge driver): union arrays by UUID; later entry wins on
   re-import.
5. Default export omits reviews, transitions, and task `work_state`;
   imported tasks land PENDING. Recorder history exports only with
   `--include-events`.

## Review

Include tests and evidence for behavior changes. Note compatibility
impact when touching the seed format or MCP tool surface (tool count
and names are locked by tests).

## License

Apache-2.0.
