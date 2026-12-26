# Trace

Decision record + flight recorder for AI coding agents, local-first.

Trace records **what was decided and what happened**: goals, tasks,
decisions, assumptions, discoveries, claims, evidence and reviews in a
versioned SQLite store under `.trace/`, plus an append-only event
history. Agents report consequential actions as they happen
(`trace record` / MCP `trace_record`); `trace timeline` reads the
history back in insertion order. Trace does not capture transcripts or
tool calls by itself — an action nobody reports is an action the
recorder never saw.

Direction: decisions should bind future agent work like rules —
layered, scoped to the code they govern, changeable only through a
recorded protocol with explicit authority (user vs agent judgement).
The current codebase is the stripped core that work builds on: the
gate (`trace gate` / MCP `trace_gate`) is the enforcement seam where
decision-rules checking attaches next. It is deliberately **not**
another general knowledge graph or agent-memory system.

## Install

**Requirements:** Go matching [`go.mod`](go.mod) (currently **1.26+**),
plus a C toolchain (`CGO_ENABLED=1` — tree-sitter analyzers).

The module is not published to the Go module proxy yet, so
`go install …@latest` fails until a version is tagged. Build from a
checkout:

```bash
git clone https://github.com/mrchatam/Trace.git
cd Trace
CGO_ENABLED=1 go build -o bin/trace ./cmd/trace
CGO_ENABLED=1 go build -o bin/trace-mcp ./cmd/trace-mcp
cp -f bin/trace bin/trace-mcp ~/.local/bin/   # or any dir on PATH
./bin/trace version
```

No GitHub Releases yet. `trace install …` configures agent/MCP/hook
snippets; it does not put binaries on PATH.

## 60-second quickstart

```bash
trace init
# → creates .trace/trace.db (never project-root trace.db)

trace add goal --title "Harden auth" --body "Close session gaps"
trace add task --title "Audit cookie flags" --goal-id <goal-id>
trace add decision --title "Unified auth for all hierarchies" \
  --body "One signup/login flow; role differences are permissions."

trace record --type tool.call --task <task-id> --actor my-agent --session s1 \
  --summary "read auth/session.go" --payload '{"tool":"read","path":"auth/session.go"}'
trace timeline --task <task-id>

trace gate --task <task-id> --for edit --path auth/session.go
trace index
trace search cookie
trace context <task-id>
trace why task <task-id>
```

Clone of a repo that commits `trace/graph.json`:

```bash
trace init
trace seed import trace/graph.json
trace index
trace why goal <id>
trace context <task-id>
```

After `seed import`, tasks are **PENDING** (default export omits
reviews, transitions, and task `work_state`). Recorder history is
exported only with `seed export --include-events`.

## Surfaces

| Surface | Binary / command | Role |
|---------|------------------|------|
| **CLI** | `trace` | Canonical operator interface (`init`, `add`, `link`, `transition`, `review`, `gate`, `record`, `timeline`, `index`, `search`, `context`, `why`, `seed`, …) |
| **MCP** | `trace-mcp` (stdio) | Same store for any MCP-capable coding agent — 14 tools (`trace_tasks`, `trace_context`, `trace_gate`, `trace_record`, `trace_timeline`, …; confirm with `trace_version`) |

### Wire Trace into your coding agent (MCP)

```json
{
  "mcpServers": {
    "trace": {
      "type": "stdio",
      "command": "/abs/path/to/trace-mcp",
      "args": ["-C", "${workspaceFolder}"]
    }
  }
}
```

Prefer an absolute path to `trace-mcp`. After install or rebuild,
restart/reload the MCP connection so you are not talking to a stale
stdio process, then call `trace_version`.

Install adapters (helpers — same MCP server underneath):

```bash
trace install detect
trace install cursor [--write]
trace install claude [--write]
trace install cursor-hook   # preToolUse hook → trace gate --for edit
trace install git-hook      # post-commit index/export fragments
```

## The gate

`trace gate --task <id> --for edit|done|export [--path <p>]` (MCP
`trace_gate`) is the single enforcement entry point. Today it checks
task existence, terminal state on edit, and index drift on done;
review PASS / operator claim / `--allow-done` are enforced by
`trace transition`. `--enforce` (or `.trace/config.json`
`enforce=warn|strict`) runs the done gate before a DONE transition.
Decision-rules enforcement plugs into this seam next.

## What it is / isn't

**Is**

- A local-first decision/task record for one project root.
- Explicit flight recorder: domain writes append events; agents
  report their own actions.
- Bounded context delivery (`context`, `why`, `search`, `explore`)
  over FTS + links — no embeddings.
- Portable seed graph via committed `trace/graph.json`
  (`.trace/` stays local/gitignored).

**Isn't**

- A general knowledge graph / agent-memory product.
- A planner, deliberation loop, or task orchestrator (removed).
- A Git replacement, IDE, coding-agent runtime, cloud SaaS, or
  always-on daemon. There is no HTTP/GUI surface.

## Feature map

| Area | Surface |
|------|---------|
| Recorder | `record`, `timeline` / MCP `trace_record`, `trace_timeline` |
| Entities | `add`, `link`, `transition`, `review`, `tasks`, `graph infer` |
| Gate | `gate` / MCP `trace_gate`; `--enforce` on transition + seed export |
| Retrieval | `search`, `why`, `context`, `explore` |
| Index | `index` / `index status` / `index watch` |
| Portable seed | `seed import\|export` → `trace/graph.json` |
| Decision impact | `impact` (findings, alternatives, report, walk) |
| Install | `install detect\|cursor\|claude\|cursor-hook\|git-hook` |

For command truth, prefer `trace --help` and MCP instructions /
`trace_version` over older docs. Historical phase docs under `docs/`
describe removed machinery and are kept as history, not spec.

## License

Apache-2.0.
