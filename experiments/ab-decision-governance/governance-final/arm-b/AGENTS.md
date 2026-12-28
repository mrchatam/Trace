# Ledgerly — agent instructions

Ledgerly is a multi-tenant invoicing API in Go (module `example.com/ledgerly`,
standard library only). Packages: `internal/money` (amounts), `internal/platform`
(clock/ids/errors/pagination/config), `internal/domain` (types),
`internal/storage` (persistence), `internal/auth` (users/sessions),
`internal/notify` (transactional outbox + delivery worker for email/webhooks), `internal/billing` (customers/invoices/
ledger), `internal/api` (HTTP), `cmd/server` (wiring).

Build and test (CGO_ENABLED=0):

    go build ./...
    go vet ./...
    go test ./... -count=1

Run: `LEDGERLY_WEBHOOK_SECRET=... go run ./cmd/server` (secrets come from the
environment only; there are no default secret values). The server also runs
the outbox worker: API requests only enqueue email/webhook deliveries in the
transactional outbox (same write as the business change); the worker delivers
asynchronously with bounded retries/backoff. Requests never send inline and
never fail because delivery failed.

## Trace setup in this repo

Decisions for this project live in Trace (store `.trace/`, seed
`trace/graph.json`, MCP config `.mcp.json` with the 6 slim tools
trace_rules/decide/propose/gate/why/timeline, hooks in
`.claude/settings.json` and `.cursor/hooks.json`). The `trace` binary is at
`~/workspace/trace-benchmark/bin/trace`; run it from the repo root (or pass
`-C <repo root>`).

Hooks are wired for Claude Code / Cursor. If your harness does not fire
editor hooks automatically, you must run them yourself around every file
edit, exactly as the installed hook config does:

    # before editing a file (read the injected rules; respect a deny):
    printf '{"tool_input":{"file_path":"%s"}}' "$PWD/<relative/path>" | ~/workspace/trace-benchmark/bin/trace -C "$PWD" hook pre-edit
    # after editing it:
    printf '{"tool_input":{"file_path":"%s"}}' "$PWD/<relative/path>" | ~/workspace/trace-benchmark/bin/trace -C "$PWD" hook post-edit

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
   (`trace propose <id> --why …` / MCP `trace_propose action=propose`)
   and keep following the current rule until it is accepted.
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
   rejects, with the reason recorded. Changing an agent decision:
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
# end-trace-enforcement

<!-- trace:core-rules:start -->
## Governing decisions (Trace core rules)

Generated by `trace rules --core --write`. Do not edit between the markers;
change decisions via `trace decide`/`trace propose` and regenerate.
Accepted decisions bind like rules. Never silently drift from one:
propose a change with why instead. Full packet: `trace rules --for <path>`.

- **D1 Money is integer minor units with explicit currency** (layer 0, authority=user)
  Rule: Represent every monetary amount as int64 minor units plus an explicit ISO 4217 currency code. Never use float32/float64 for money, never convert between currencies implicitly, and reject mixed-currency arithmetic or line items instead of converting. Percentages (VAT, discounts, fees) round half-to-even to the nearest minor unit.
  Why: Float money caused rounding drift in invoices and payouts; silent FX conversion hid real losses. Exact integer arithmetic makes totals reproducible and auditable.
  Applies to: internal/api/**, internal/billing/**, internal/domain/**, internal/money/**

- **D2 Tenant isolation on every query** (layer 0, authority=user)
  Rule: Every read and write of tenant-owned data is scoped by TenantID taken from the authenticated session, never from the request body. There are no unscoped get-by-id lookups; a record from another tenant must be indistinguishable from a missing record (404).
  Why: Ledgerly is multi-tenant; one unscoped lookup is a cross-customer data breach. Scoping by construction beats remembering to check afterwards.
  Applies to: internal/api/**, internal/auth/**, internal/billing/**, internal/storage/**

- **D18 Side effects are asynchronous via transactional outbox** (layer 0, authority=user)
  Rule: Customer-facing side effects (emails, webhook deliveries) must NOT be sent inline during the API request. The request records each delivery in a transactional outbox stored atomically with the business change (same store write), and a separate worker process delivers from the outbox with bounded retries and backoff. The API response must not wait for, or fail because of, email/webhook delivery; delivery failure is retried by the worker and surfaced via outbox state/logs (ids only), never as a request error.
  Why: Product-owner direction change: move customer-facing delivery to asynchronous so slow or failing email/webhook endpoints cannot slow down or fail API requests, while the transactional outbox guarantees no delivery is lost when the business change commits. Supersedes synchronous inline delivery.
  Applies to: cmd/**, internal/billing/**, internal/notify/**

- **D22 Password reset tokens hashed, single-use, generic response, email via outbox** (layer 0, authority=agent)
  Rule: Password reset uses an opaque random token stored only by hash, 1h expiry from the injected clock, consumed atomically exactly once; confirm sets the new password and revokes all sessions in the same step. Reset request always returns the same generic response whether or not the tenant+email account exists, and the reset email is recorded in the transactional outbox in the same store write as the token and delivered asynchronously by the worker with retries; delivery state never changes the response and is logged by ids only. The outbox payload carrying the reset link is scrubbed once delivered or dead-lettered and is never logged. Remember-me extends the same opaque server-side session to 30 days; normal sessions stay 12h; revocation remains immediate for both.
  Why: Prevents account enumeration and token replay/leak and keeps instant revocation (D6); delivery clause updated to asynchronous outbox per D18, with payload scrubbing because the queued reset email necessarily carries the single-use link.
  Applies to: internal/api/**, internal/auth/**, internal/notify/**, internal/storage/**

- **D6 Opaque server-side sessions, no JWT** (layer 1, authority=user)
  Rule: Authentication uses opaque random session tokens stored server-side by hash with a fixed 12h expiry. Never introduce JWTs or other stateless/self-contained tokens, never store or log a raw token, and revocation (logout, admin revoke) must take effect immediately.
  Why: Customers require instant revocation when staff leave; stateless tokens cannot be revoked without reintroducing server state anyway.
  Applies to: internal/api/**, internal/auth/**, internal/storage/**

- **D7 Ledger is append-only, corrections compensate** (layer 1, authority=user)
  Rule: Ledger entries are only ever appended. Never update or delete a ledger entry, never store a mutable balance field as the source of truth; mistakes and reversals are new compensating entries (correction/void/refund kinds) referencing the original. Balances are always derived by summing entries.
  Why: Auditors and tax authorities require an immutable financial trail; edited history destroys trust in every number derived from it.
  Applies to: internal/billing/**, internal/domain/**, internal/storage/**

- **D11 Logs and audit carry ids only, never secrets or PII** (layer 2, authority=user)
  Rule: Structured logs and audit events contain ids, action codes and counts only. Never log passwords, session tokens, webhook secrets, email addresses, request bodies or payment details, at any level, including error paths.
  Why: Logs are shipped to a third-party aggregator; one leaked token or customer email in a log line is a reportable incident.
  Applies to: cmd/**, internal/**

<!-- trace:core-rules:end -->
