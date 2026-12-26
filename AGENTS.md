# Trace

Decision record + flight recorder for AI coding agents, local-first.
Direction: decision governance — layered decisions binding agent work
like rules, with explicit change authority. Not a general knowledge
graph, planner, or deliberation loop (removed; do not reintroduce).

## Stack

- **Go** module `github.com/mrchatam/Trace`; CLI `trace`, MCP `trace-mcp` (stdio, 14 tools)
- SQLite under `.trace/trace.db` only (gitignored); never open or create project-root `trace.db`
- tree-sitter analyzers (TS/JS, Python); Git via CLI behind a VCS interface
- Gate seam: `internal/gate` (`trace gate` / MCP `trace_gate`) — decision-rules enforcement attaches there

## Working rules

- Build/test with `CGO_ENABLED=1`. Full suite must pass; in sandboxes
  whose git wrapper forces `core.hooksPath=/dev/null`, the 5 git-hook
  install tests fail environmentally — everything else must be green.
- Schema migrations are append-only. Removed subsystems' tables stay
  harmless in existing DBs; do not rewrite migration history.
- Seed format: export must be importable (round-trip), unknown
  top-level keys are rejected. Before a PR changing entities/links,
  export `trace/graph.json` via `trace seed export -o trace/graph.json`.
- MCP tool names/count are locked by tests; update registry,
  descriptions, instructions, and tests together.
- Historical docs under `docs/` (phases, TODO boards, planning) describe
  removed machinery. They are history, not spec. Command truth is
  `trace --help` and MCP instructions.

## Agent workflow on this repo

`trace_tasks` → `trace_context` → `trace_gate` (for=edit, with paths)
before edits → `trace_record` consequential actions → `trace_review`
before DONE. Compose discovery as `trace_search` → `trace_why` →
`trace_impact`; never dump the full graph.
