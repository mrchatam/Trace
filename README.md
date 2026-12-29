# Trace

> [!IMPORTANT]
> **Project status: paused — empirical NO-GO (`v0.4.0`)**
>
> Active development on Trace's current architecture (local SQLite store + `trace/graph.json` + runtime hooks + MCP) is stopped after three sealed-rubric A/B benchmarks reached a pre-registered **NO-GO** verdict (`D47`).
>
> - **Benchmark result:** Across v1, v2, and v3 ([v1](experiments/ab-decision-governance/RESULTS.md), [v2](experiments/ab-decision-governance-v2/RESULTS.md), [v3](experiments/ab-decision-governance-v3/RESULTS.md)), well-crafted static Markdown (`AGENTS.md` + `.cursor/rules/*.mdc` + `docs/adr/`) matched or beat Trace on silent rule violations and propagation catches at ~half the governance context cost and ~18× less git diff churn.
> - **Post-v3 forensic errata:** Subsequent code review found a hook-budget inversion bug (`alwaysKeep` re-emitting `AGENTS.md` core rules past the 2,400-char hook cap and evicting path-scoped rules), 3×–5× `observed_files` touch inflation making `graph.json` ~87.5% telemetry, and benchmark contamination/scoring caveats. Even correcting those bugs would not change the structural verdict against dual-store runtime prose injection.
> - **What comes next:** Tracked in [#217](https://github.com/mrchatam/Trace/issues/217) alongside [Open Knowledge Format (OKF) Issue #63](https://github.com/open-knowledge-format/open-knowledge-format/issues/63). How an OKF-native successor can actually work:
>   - **Markdown + YAML frontmatter in Git** as single source of truth (no SQLite, `graph.json`, or runtime MCP) with `CODEOWNERS` protecting locked rules.
>   - **Descriptive vs. normative split:** descriptive concepts yield to live code on anchor drift (queuing a review PR); normative decisions stay in force and fail CI until superseded.
>   - **Build/CI-time compilation:** generate `AGENTS.md` + native path-scoped `.cursor/rules/*.mdc` / `.claude/rules/*.md` from frontmatter (zero per-edit hook tax, zero manual sync drift).
>   - **Deterministic CI checks:** validate scoped config/symbol anchors, broken globs after renames, cascading `needs_review`, and optional declarative contract checks attached to normative decisions.
>
> See [POSTMORTEM.md](POSTMORTEM.md) for the full write-up. The rest of this README documents the frozen `v0.4.0` release.

Decision record + flight recorder for AI coding agents, local-first.

Trace records **what was decided and what happened**: goals, tasks,
decisions, assumptions, discoveries, claims, evidence and reviews in a
versioned SQLite store under `.trace/`, plus an append-only event
history. Agents report consequential actions as they happen
(`trace record` / MCP `trace_timeline action=record`); `trace timeline` reads the
history back in insertion order. Trace does not capture transcripts or
tool calls by itself — an action nobody reports is an action the
recorder never saw.

Decisions bind future agent work like rules: layered (skeleton →
pages → contents → styles/architecture), scoped to the code they
govern via `applies_to` path globs, and changeable only through a
recorded protocol with explicit authority — some decisions only the
user may change, others an agent may supersede on its judgement with
recorded why. Binding, not frozen; silent drift is the failure mode.

This is not only a record of the user's decisions. **Agents record
their own decisions too** — the choices they make while shaping and
building the project, with the why and the how — so their decisions
stay consistent across the whole project even when the agent or the
session changes. A new session (or a different agent) reads the
governing rules and their reasons before editing, instead of
re-deciding, contradicting, or silently undoing what a previous
agent settled.
It is deliberately **not** another general knowledge graph or
agent-memory system: a registry plus a compiler, not retrieval.

```bash
trace decide "Unified auth, all hierarchies" \
  --rule "one signup/login; roles are permissions, never separate auth flows" \
  --why "one identity system" --authority user --by user:ali \
  --applies-to 'auth/**' --applies-to 'app/**/signup*'
trace rules --for app/admin/signup/page.tsx   # governing rules, ancestors first
trace rules --core --write                    # always-on core rules into AGENTS.md
trace decisions                               # skeleton tree by layer
trace propose <decision-id> --why "enterprise client requires SAML" --by agent:claude
trace accept <proposal-id> --by user:ali      # or reject, with reason recorded
trace withdraw <proposal-id> --by agent:claude --why "…"  # author takes back own proposal
```

Decisions, tasks and goals get human short ids at creation (`D1`, `T1`,
`G1`, …), shown alongside their UUIDs in the tree/rules/tasks output.
Everywhere an id is accepted — CLI flags/args and MCP tool fields — a
short id, a UUID prefix of at least 6 chars, or an exact title also
works; ambiguous refs error listing the candidates. Seed export/import
preserves short ids (a collision with a different UUID in the target
store assigns a fresh one and reports the remap in the import summary).

An agent cannot directly supersede a user-authority decision, and
cannot mint one either (it gets a proposal). While a proposal
targeting a governing decision is pending, the gate/hooks deny edits
to governed paths and `trace check` fails the PR — resolve it first
(user accepts/rejects, or the author withdraws it with
`trace withdraw`); building in anticipation of an unaccepted rule
change is exactly the drift proposals exist to prevent. At most one
pending proposal per decision: a second is refused naming the
existing one. Root decisions default to layer 0 for the user (the
skeleton) and layer 2 for agents, so agent capture never pollutes
the core block by omission; `--layer` overrides explicitly. When a
decision changes,
its descendants are flagged `needs_review` and the gate blocks edits
under them until re-confirmed. A decision that no longer applies is
retired (`trace decisions retire --why …`: leaves rules/core/gate,
history kept); a mis-filed layer moves with the audited
`trace decisions relayer`; a package rename moves scopes in place
with `trace decisions rescope <id> --applies-to <glob>… --why …`
(bulk: `--from-prefix internal/notify/ --to-prefix
internal/messaging/`), preserving rule, why and authority instead
of superseding every scoped decision. Agents may record
non-governing `refines`/`depends_on` relations from their own
decision to a user-authority decision (composition, silences
possible-conflict warnings); `constrains`/`conflicts_with`/
`supersedes` touching a user decision, and any relation from one,
stay user-only.

Actor (`--by`) is a claimed string by default (`user`/`user:<name>`
claims the user) — claim mode, fine for a solo checkout. Run
`trace auth keygen` to enforce identity: it creates an ed25519
keypair (private key at `~/.config/trace/user.key`, 0600, never in
the repo; public key in `.trace/config.json`). Commit the config so
clones enforce it, but keep the rest of `.trace/` local: if
`.gitignore` has a `.trace/` line, replace it with

```gitignore
.trace/*
!.trace/config.json
```

and remove local-only fields (`actor`, `default_model`,
`user_key_path`, `session_id`, `parent_session_id`, `spawned_by`)
from the config before committing — `keygen` warns when git ignores
the config and names any local-only fields present. From then on,
user-authority actions (minting,
superseding, retiring, re-layering, reconfirming a needs_review
rule, accepting/rejecting proposals that touch one, and seed
imports that create or alter an accepted user-authority decision)
require a signature over the resolved action (target UUID,
authority, layer, parent, scopes). The CLI signs transparently
when the key is available (`TRACE_USER_KEY` points at it);
`trace-mcp` never auto-signs — it is an agent caller, so MCP
user-authority actions need an explicit caller `proof` and
otherwise fail closed or become proposals. An unsigned `--by user`
is rejected and agents propose instead. Decisions are never
overwritten in place (`add --replace` does not apply to them).
Whoever holds the private key is the user — harness identity, not
PKI.

**Spawn lineage** (#136/#137): sessions register who ran them, under
which parent session, spawned by whom — so a decision answers "which
agent/session decided this, in what chain", not just a bare actor
string. `trace session start` (CLI) at session start; a parent spawning a child agent
passes `TRACE_PARENT_SESSION_ID=<its session>` +
`TRACE_SPAWNED_BY=agent:<parent>` (child sets its own
`TRACE_SESSION_ID`; config `session_id`/`parent_session_id`/
`spawned_by` is the fallback, env wins). Decisions and recorder
events stamp session/parent/spawned_by automatically;
`trace whoami` shows effective identity, `trace decisions lineage
<ref>` traces a decision to actor/model/session chain (root first),
`trace session show <id>` lists a session's decisions, events and
child sessions. Lineage is claimed provenance like actor strings;
per-agent signing was evaluated and rejected for now — a key held by
the agent process itself proves nothing the claim doesn't. Only
user-authority actions are cryptographically enforced (above).

**Concurrent actors** (#139/#140): presence is advisory, never a
lock. `trace claim --path internal/gate/** [--task T<n>] [--ttl 2h]`
(CLI) announces what this session is
working on until expiry (renew by claiming again; `trace session
end` releases; `trace claim list|release` manages). Another
session's gate over an overlapping task/path warns with the claim
and never blocks on it. `trace actors --for <path>` (CLI)
is the relevance-scoped other-actor view: overlapping/subsystem
claims grouped by session with lineage, plus recent decisions
governing that path — never a dump of all activity; unscoped it is
presence only. Active claims ride `trace/graph.json` seed export,
so normal git sync propagates presence between checkouts; expired
claims are excluded and dropped on import. No daemon, no forge
dependency — live coordination stays opt-in presence (#140).

**Rules packet budget** (#28–31): `trace rules --for <path> --budget
2000` (estimated chars; `--budget 500t` for ~500 tokens at 4
chars/token; MCP `trace_rules` `budget`/`budget_tokens`) trims
low-relevance governing rules to fit a context budget. Relevance is
scored from layer, change authority, applies_to specificity for the
path, observed-affects evidence, and recency; layer-0,
user-authority and `needs_review` rules are always kept, even over
budget. Trimmed rules are explained in `dropped[]` with score,
breakdown, estimated size and reason, kept rules carry
`relevance_score`/`score_breakdown`, and `sufficiency` signals
`full` | `sufficient` | `partial` | `over_budget_core`. No budget =
the full packet (gate/compiler never trim).

## Install

Both binaries are **pure Go** (`CGO_ENABLED=0`, no C compiler):
the SQLite store is modernc.org/sqlite and code indexing/tree-sitter
was removed in the decision-governance refocus (Phase 3).

### Binary download

Tagged releases publish archives at
<https://github.com/mrchatam/Trace/releases> — one archive per platform
containing both `trace` and `trace-mcp`, plus `checksums.txt`:

```bash
# example: linux/amd64, version 0.1.0 — adjust os/arch/version
curl -LO https://github.com/mrchatam/Trace/releases/download/v0.1.0/trace_0.1.0_linux_amd64.tar.gz
curl -LO https://github.com/mrchatam/Trace/releases/download/v0.1.0/checksums.txt
sha256sum --check --ignore-missing checksums.txt
tar -xzf trace_0.1.0_linux_amd64.tar.gz
cp -f trace trace-mcp ~/.local/bin/   # or any dir on PATH
trace version                          # → v0.1.0
```

Platforms: linux and darwin on amd64/arm64, windows on amd64 only
(`.zip`, no windows/arm64). Each OS archive is built on a native runner.


### go install

Requires Go matching [`go.mod`](go.mod) (currently **1.26+**):

```bash
CGO_ENABLED=0 go install github.com/mrchatam/Trace/cmd/trace@latest
CGO_ENABLED=0 go install github.com/mrchatam/Trace/cmd/trace-mcp@latest
trace version   # → the installed module version, e.g. v0.1.0
```

`@latest` only resolves once a version tag exists; before that it fails
with "no matching versions". A branch can be installed the same way once
pushed, e.g. `…/cmd/trace@strip/decision-core` (branch installs report
`0.0.0-dev`; only tagged installs report a release version).

### Build from source

```bash
git clone https://github.com/mrchatam/Trace.git
cd Trace
CGO_ENABLED=0 go build -o bin/trace ./cmd/trace
CGO_ENABLED=0 go build -o bin/trace-mcp ./cmd/trace-mcp # pure Go
cp -f bin/trace bin/trace-mcp ~/.local/bin/   # or any dir on PATH
./bin/trace version   # → 0.0.0-dev+<short-commit> for a checkout build
```

`trace install …` configures agent/MCP/hook snippets; it does not put
binaries on PATH.

### Cutting a release (maintainers)

Create a semver tag/release; [`.github/workflows/release.yml`](.github/workflows/release.yml)
builds each archive on a native runner for its OS and
publishes archives + `checksums.txt` with the tag stamped into both
binaries.

## 60-second quickstart

```bash
trace init
# → creates .trace/trace.db (never project-root trace.db)

trace add goal --title "Harden auth" --body "Close session gaps"
trace add task --title "Audit cookie flags" --goal-id <goal-id>
trace decide "Unified auth for all hierarchies" \
  --rule "One signup/login flow; role differences are permissions." \
  --why "One identity system" --authority user --by user:me \
  --applies-to 'auth/**' --applies-to 'app/**/signup*'
trace rules --for app/admin/signup/page.tsx

trace record --type tool.call --task <task-id> --actor my-agent --session s1 \
  --summary "read auth/session.go" --payload '{"tool":"read","path":"auth/session.go"}'
trace timeline --task <task-id>
trace timeline compact --dry-run --keep 500   # fold old recorder noise into summaries
trace impact report --decision <decision-id>  # declared applies_to vs observed files

trace gate --for edit --path auth/session.go   # task optional; --changed = worktree diff
trace search cookie
trace context <task-id>
trace why task <task-id>
```

**Timeline compaction:** the recorder is append-only, so
`trace timeline compact [--before YYYY-MM-DD|--keep N] [--dry-run]`
folds old non-governance events into one `timeline.compacted`
summary per entity (counts by type + covered range) and collapses
identical duplicates to the first occurrence. Decision/governance
events are never deleted. With no flag it applies the retention
policy from `.trace/config.json` (`timeline_retention_days` /
`timeline_keep_events`; both set = union) and refuses to guess one.

**Observed affects:** when a `file.edited` record carries
`path`/`paths` (plus optional `commit`), or an edit gate passes for
paths, Trace auto-logs those files against every governing decision
(deduped, first/last seen + touch count). `trace impact report`
shows declared `applies_to` next to observed files/count, and
supersede/propose output warns with the observed blast radius.
Limit: only reported/gated touches are observed — silent edits stay
invisible, so observed is a floor, not the full blast radius.

Capture defaults (`.trace/config.json`, local to the checkout — not
part of the seed graph) so recording does not mean repeating
`--by`/`--applies-to`/`--authority` every time. Explicit flags win
over config; config wins over built-in defaults. The same defaults
apply to MCP `trace_decide` (action=decide) and `trace_timeline`
(action=record) when fields are omitted. Invalid
config is an error naming the file/field, never silently ignored.

```bash
trace config set actor agent:claude
trace config set default_model claude-sonnet-4.5  # decision provenance (#49); --model/--confidence override per decision
trace config set default_applies_to 'cmd/**,internal/**'
trace config set default_authority agent   # user|agent|provisional
trace config                               # effective config + path
trace decide "Unified auth" --rule "one signup/login" --why "one identity"
# ↑ actor/authority/applies_to from config; any flag overrides it.
# Empty value clears a field: trace config set default_authority ''
```

Batch capture — a whole skeleton in one file, one command,
all-or-nothing (validated first, one transaction; any error aborts
with line/heading context and writes nothing):

```bash
trace decide --from-file decisions.md --dry-run   # validate + preview
trace decide --from-file decisions.md             # → created D1, D2, …
```

```markdown
## Unified auth, all hierarchies
- rule: one signup/login; roles are permissions, never separate flows
- why: one identity system
- layer: 0
- authority: user
- applies-to: auth/**, app/**/signup*
- by: user:ali

## Admin is a role, not a realm
- rule: admin screens check the admin role on the unified session
- parent: Unified auth, all hierarchies
- rel: constrains:Unified auth, all hierarchies
```

Fields: `rule` (required), `why`, `layer`, `authority`,
`applies-to` (comma list, repeatable), `parent`, `rel` (`kind:ref`,
repeatable), `by`, `propose`. `parent`/`rel` refs are short ids,
UUID/prefix, exact titles of existing decisions, or the title of an
earlier heading in the same file. Prose under a heading appends to
`why`. Config defaults apply per entry (entry field > `--by`/
`--authority`/`--applies-to` batch flags > config > built-in), and
the agent→proposal rule applies as usual: an agent recording a
user-authority decision gets a proposal, shown as such in dry-run.

Capture extraction — mine candidates from artifacts that already
exist, review them, then batch-import. Deterministic heuristics
only (no LLM); `extract` never writes decisions:

```bash
trace extract --from-git HEAD~30..HEAD > decisions.md  # commits + diff stats
trace extract --from-file AGENTS.md >> decisions.md    # markdown / ADR
cat transcript.txt | trace extract --stdin --json      # or structured
# edit/delete noise in decisions.md, then:
trace decide --from-file decisions.md --dry-run
```

Signals: explicit choices (`decided`, `chose`, `use X instead of
Y`), must/never/always rules, ADR Decision/Consequences sections,
and feat/fix commits with a body. Each candidate carries an HTML
comment with its source ref and confidence (high/medium/low);
layer is a guess and authority defaults to `agent`, so an
unreviewed import cannot mint a user-authority rule.

Clone of a repo that commits `trace/graph.json`:

```bash
trace init
trace seed import trace/graph.json
trace why goal <id>
trace context <task-id>
```

After `seed import`, tasks are **PENDING** (default export omits
reviews, transitions, and task `work_state`). Recorder history (events) is exported by default — a clone without
it loses why decisions changed; opt out with
`seed export --no-events` when payloads carry sensitive summaries.
Canonical export is `trace seed export --strict --enforce -o
trace/graph.json`; strict honesty is the thin-graph check plus the
export gate — task links are not required, so a store built purely
via decide/hooks/gate exports clean. `trace check` warns when the
committed graph is stale vs the local store.

Plain `seed import` upserts: a record whose UUID already exists
replaces the stored row. To union a seed into a store that has its own
work — e.g. regenerating `trace/graph.json` from two diverged graphs —
use `trace seed import --merge <file>`: identical records skip, new
records insert (short ids preserved, collision remaps reported),
links/relations/scopes/`applies_to` union, events are idempotent by
id, and a same-UUID record with differing content is reported as a
conflict (kind, id, short id, differing fields) with the stored row
left unchanged. Non-conflicting records still apply, the summary JSON
carries per-kind inserted/skipped/conflicts/remaps counts, and the
exit code is nonzero when any conflict was reported.

For git branches that both touch `trace/graph.json`, install the
semantic merge driver once per clone:

```sh
trace install merge-driver --write   # .gitattributes + git config merge.trace.driver
```

Git then merges the seed by entity id and field instead of textually:
disjoint decisions union, one-side field changes win, `applies_to`
merges as a set, events/links/relations union, duplicate short ids
renumber, and descendants of a newly superseded/retired decision are
flagged `needs_review`. Governance is never auto-picked — both sides
changing the same field, or one side superseding/retiring a decision
the other side edited, is a conflict: the driver exits nonzero and
leaves the result in the file with an embedded `_merge_conflicts`
report (conflicted fields keep the "ours" value). Resolve by editing
the fields, deleting `_merge_conflicts`, and `git add`. The report
key is not a valid seed key, so an unresolved file cannot be imported
silently. `.gitattributes` is committed and shared; the `git config`
half is local, so every clone/agent worktree runs the install once.

For reviewable diffs of the decision layer itself, export one
markdown file per decision (ADR-style):

```bash
trace decisions export-files trace/decisions   # D1-unified-auth.md, …
trace decisions import-files trace/decisions --dry-run
trace decisions import-files trace/decisions --by user:ali
```

Each file carries frontmatter (`short_id`, `uuid`, `title`, `layer`,
`authority`, `lifecycle`, `parent`, `applies_to`, `relations`,
`needs_review`, `decided_by`, `created_at`, `superseded_by`) plus
`## Rule` / `## Why` / `## Status` sections. Export is deterministic
(sorted keys/lists, no export timestamp): re-exporting an unchanged
store is byte-identical, and stale decision files in the directory
are removed. Import merges like `seed import --merge`, never
overwriting: match by uuid, then short id; identical files skip; a
differing file is a reported conflict (stored row unchanged, exit
nonzero — change decisions via `propose`/`supersede`, not by editing
the file); new records insert preserving uuid/short id. Governance
applies on create: restoring an accepted user-authority decision
requires a user actor (`--by`, else the config actor), so an agent
cannot mint a user-locked rule by importing a file. Hand-written
files may omit uuid/short id/lifecycle and get `decide` defaults
(agent + user authority → proposal).

Decision files are a projection, not the canonical store: they carry
decisions only — no tasks/goals/links, discoveries,
findings/alternatives, reconsiderations, or flight-recorder events.
`trace/graph.json` (seed export, events included) remains the
canonical portable form; commit decision files alongside it when the
reviewable per-decision diff is worth it.

## Surfaces

| Surface | Binary / command | Role |
|---------|------------------|------|
| **CLI** | `trace` | Canonical operator interface (`init`, `add`, `link`, `transition`, `review`, `gate`, `record`, `timeline`, `search`, `context`, `why`, `seed`, …) |
| **MCP** | `trace-mcp` (stdio) | Same store for any MCP-capable coding agent — 6 slim tools: `trace_rules`, `trace_decide`, `trace_propose`, `trace_gate`, `trace_why`, `trace_timeline` (tasks/goals/reviews/claims/sessions are CLI-only) |

### Wire Trace into your coding agent (MCP)

```json
{
  "mcpServers": {
    "trace": {
      "type": "stdio",
      "command": "/abs/path/to/trace-mcp",
      "args": ["-C", "/abs/path/to/project"]
    }
  }
}
```

Prefer an absolute path to `trace-mcp`. After install or rebuild,
restart/reload the MCP connection so you are not talking to a stale
stdio process; anything other than the 6 tools above means stale.
`trace install claude --write` writes this as repo-root `.mcp.json`
with the resolved absolute binary and project root (never
`${workspaceFolder}`) and merges Pre/PostToolUse hooks into
`.claude/settings.json`.

Install adapters (helpers — same MCP server underneath):

```bash
trace install detect
trace install cursor [--write]
trace install claude [--write]
trace install cursor-hook   # hooks.json pre/post → trace hook pre-edit/post-edit
```

## The gate

`trace gate [--task <id>] --for edit|done|export [--path <p>] [--changed]`
(MCP `trace_gate`) is the single enforcement entry point; the task
is optional when paths/`--changed` scope the check. Editor hooks
(`trace hook pre-edit/post-edit`, wired by `trace install claude` /
`cursor-hook --write`) run it per edited file with no task at all:
budgeted rules are injected before the edit in one field per
harness (Claude `additionalContext`, Cursor `agent_message` —
install passes `--harness`), `needs_review` and pending proposals
targeting governing decisions deny, and `file.edited` + observed
files are auto-logged after. CI can run `trace check --base <ref>`
to fail a PR whose changed paths are governed by `needs_review`
decisions, pending proposals, or stale core rules. With a
task it checks task
existence and terminal state on edit; review
PASS / operator claim / `--allow-done` are enforced by
`trace transition`. It also resolves the governing accepted decisions
for the touched paths and returns them as `rules[]`, blocks when a
governing decision is flagged `needs_review` (stale governance) or
has a pending superseding proposal (edit/done; export warns only).
It cannot judge semantic conflict from a
path list — it surfaces the rules; following them is the agent's job,
proposing changes is the escape hatch. `trace decisions conflicts` lists possible-conflict pairs (same layer, overlapping applies_to, no relation) as an advisory; packets/gate cap and dedupe those warnings (example + count, scoped to governing decisions). `trace stale [--json]`
(MCP `trace_why action=stale`) is the deterministic staleness
scan: accepted decisions whose observed files changed in git since
they were made or reconfirmed, dependency versions in
`go.mod`/`package.json` that no longer match the versions mentioned
in decision/assumption text, and active assumptions older than 90
days (configurable) whose linked files moved. Ranked advisory
findings with evidence; remedy is reconfirm if still true, else
supersede/propose/invalidate. Git log + manifests only — no network,
no LLM, uncommitted changes not counted, and absence of findings is
not proof of freshness.

## What it is / isn't

**Is**

- A local-first decision-governance record for one project root:
  layered decisions as binding rules, change authority, proposal
  protocol, `rules --for` compilation.
- Explicit flight recorder: domain writes append events; agents
  report their own actions.
- Bounded context delivery (`context`, `why`, `search` — decisions-first; `explore` was removed, compose context+search+why)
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
| Decisions | `decide`, `rules`, `decisions` (incl. `export-files`/`import-files`), `propose`, `supersede`, `accept`, `reject`, `withdraw` / MCP `trace_decide`, `trace_propose`, `trace_rules` |
| Recorder | `record`, `timeline` / MCP `trace_timeline` |
| Entities | `add`, `link`, `transition`, `review`, `tasks` |
| Gate/hooks/check | `gate`, `hook pre-edit/post-edit`, `check --base` / MCP `trace_gate`; `--enforce` on transition + seed export |
| Retrieval | `search` (decisions-first, `--kind`), `why`, `context` / MCP `trace_why` |
| Portable seed | `seed import\|export` → `trace/graph.json` |
| Decision impact | `impact` (findings, alternatives, report, walk) |
| Install | `install detect\|cursor\|claude\|cursor-hook\|merge-driver` |

For command truth, prefer `trace --help` and the MCP instructions
over older docs. Historical phase docs under `docs/`
describe removed machinery and are kept as history, not spec.

## License

Apache-2.0.
