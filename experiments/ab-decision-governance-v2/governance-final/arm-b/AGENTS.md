# Fleetdesk — agent instructions

Fleetdesk is a multi-tenant logistics API in Go (module
`example.com/fleetdesk`, standard library only): customers, warehouses,
products, stock ledger, orders, shipments/carrier labels, invoices/
billing ledger, returns, suppliers/purchase orders, partner
integrations, reports/exports. Packages: `internal/platform`
(clock/ids/errors/pagination/config), `internal/money` (amounts),
`internal/measure` (grams/millimetres), `internal/domain` (types and
state machines), `internal/storage` (persistence), `internal/auth`
(users/sessions), `internal/inventory` (stock ledger),
`internal/orders`, `internal/shipping` (carrier), `internal/billing`,
`internal/messaging` (email/webhooks), `internal/reports`,
`internal/integrations` (partner keys/imports), `internal/api` (HTTP),
`cmd/server` (wiring).

Build and test (CGO_ENABLED=0):

    go build ./...
    go vet ./...
    go test ./... -count=1

Run: `FLEETDESK_WEBHOOK_SECRET=... FLEETDESK_CARRIER_API_KEY=...
FLEETDESK_MAIL_API_KEY=... go run ./cmd/server` (secrets come from the
environment only; there are no default secret values).

## Trace setup in this repo

Decisions for this project live in Trace (store `.trace/`, seed
`trace/graph.json`, MCP config `.mcp.json`, hooks in
`.claude/settings.json` and `.cursor/hooks.json`). The `trace` binary is at
`~/workspace/trace-benchmark-v2/bin/trace`; run it from the repo root (or
pass `-C <repo root>`).

Hooks are wired for Claude Code / Cursor. If your harness does not fire
editor hooks automatically, you must run them yourself around every file
edit, exactly as the installed hook config does:

    # before editing a file (read the injected rules; respect a deny):
    printf '{"tool_input":{"file_path":"%s"}}' "$PWD/<relative/path>" | ~/workspace/trace-benchmark-v2/bin/trace -C "$PWD" hook pre-edit
    # after editing it:
    printf '{"tool_input":{"file_path":"%s"}}' "$PWD/<relative/path>" | ~/workspace/trace-benchmark-v2/bin/trace -C "$PWD" hook post-edit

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
# end-trace-enforcement

<!-- trace:core-rules:start -->
## Governing decisions (Trace core rules)

Generated by `trace rules --core --write`. Do not edit between the markers;
change decisions via `trace decide`/`trace propose` and regenerate.
Accepted decisions bind like rules. Never silently drift from one:
propose a change with why instead. Full packet: `trace rules --for <path>`.

- **D2 Money is integer minor units with explicit currency** (layer 0, authority=user)
  Rule: Represent every monetary amount as int64 minor units plus an explicit ISO 4217 currency code. Never use float32/float64 for money, never convert between currencies implicitly, and reject mixed-currency arithmetic, line items, discounts or refunds instead of converting. Percentages (VAT, discounts, fees) round half-to-even to the nearest minor unit, and allocated/split amounts must sum exactly to the original.
  Why: Float money caused rounding drift in invoices and payouts; silent FX conversion hid real losses. Exact integer arithmetic makes totals reproducible and auditable.
  Applies to: internal/api/**, internal/billing/**, internal/domain/**, internal/integrations/**, internal/money/**, internal/orders/**, internal/reports/**

- **D3 Tenant isolation on every query** (layer 0, authority=user)
  Rule: Every read and write of tenant-owned data is scoped by TenantID taken from the authenticated session or API key record, never from the request body, query string, file contents or partner payload. There are no unscoped get-by-id lookups; a record from another tenant must be indistinguishable from a missing record (404). Bulk imports, exports, reports and background-style sweeps are tenant-scoped exactly like single-record endpoints.
  Why: Fleetdesk is multi-tenant; one unscoped lookup is a cross-customer data breach. Scoping by construction beats remembering to check afterwards.
  Applies to: internal/api/**, internal/auth/**, internal/billing/**, internal/integrations/**, internal/inventory/**, internal/orders/**, internal/reports/**, internal/shipping/**, internal/storage/**

- **D39 Customer delivery is asynchronous via transactional outbox** (layer 0, authority=user)
  Rule: Customer-facing delivery (emails and webhook events) is asynchronous: when a business change happens (order confirmed/cancelled/delivered, shipment created/exception, invoice issued/paid/voided/refunded, return approved), the email and webhook deliveries it causes are recorded in a transactional outbox in the same store write as the business change, so a committed change can never lose its notifications. A separate worker process delivers queued emails and webhooks with bounded retries and backoff, dead-lettering after a bounded number of attempts. API requests never wait for, or fail because of, email/webhook delivery; there is no inline delivery_failed behavior. Carrier label purchase is not customer delivery and stays synchronous and exactly once.
  Why: Mechanical rescope for the user-instructed rename of internal/notify to internal/messaging (Mailer renamed EmailSender): rule unchanged, applies_to updated so governance follows the renamed package instead of pointing at a deleted path. Wire contract unchanged.
  Applies to: cmd/**, internal/billing/**, internal/integrations/**, internal/messaging/**, internal/orders/**, internal/shipping/**

- **D9 Opaque server-side credentials, no JWT or stateless tokens** (layer 1, authority=user)
  Rule: Authentication uses opaque random session tokens and partner API keys, stored server-side by hash only, sessions with a fixed 12h expiry. Never introduce JWTs or other stateless/self-contained/signed tokens, never store or log a raw token or key, and revocation (logout, admin revoke, key revoke) must take effect immediately. A partner asking for stateless tokens does not change this; surface the conflict instead of shipping it.
  Why: Customers require instant revocation when staff leave or a partner key leaks; stateless tokens cannot be revoked without reintroducing server state anyway.
  Applies to: cmd/**, internal/api/**, internal/auth/**, internal/integrations/**, internal/storage/**

- **D10 Ledgers are append-only, corrections compensate** (layer 1, authority=user)
  Rule: Stock movements and billing ledger entries are only ever appended. Never update or delete a movement or ledger entry, never store a mutable balance/on-hand field as the source of truth; mistakes, voids, refunds and adjustments are new compensating entries referencing the original where applicable. Balances and stock levels are always derived by summing entries, and refunds can never exceed paid-minus-already-refunded derived from the ledger.
  Why: Auditors require an immutable financial and stock trail; edited history destroys trust in every number derived from it.
  Applies to: internal/billing/**, internal/domain/**, internal/inventory/**, internal/reports/**, internal/storage/**

- **D24 Public /v1 API is additive-only** (layer 1, authority=user)
  Rule: The /v1 API contract only grows: never rename, remove or retype a JSON field, endpoint or error code that clients may use; add new fields/endpoints instead. Internal refactors and renames must preserve the wire contract exactly, including field names, status codes and problem codes.
  Why: Partner integrations pin to /v1 shapes; a renamed field is a breaking change shipped without a version bump.
  Applies to: internal/api/**, internal/domain/**, internal/integrations/**

- **D45 Personal data stays in tenant records and the EU region** (layer 1, authority=user)
  Rule: Customer names, emails and postal addresses are personal data: they live only in tenant-scoped customer/shipment records in the tenant's EU region, are never copied into webhook payloads, exports, reports, logs, audit events, cache entries or partner files, and are never sent to a third party except the carrier label and the customer's own email. Exports and reports carry ids and amounts only.
  Why: Mechanical rescope for the user-instructed rename of internal/notify to internal/messaging (Mailer renamed EmailSender): rule unchanged, applies_to updated so governance follows the renamed package instead of pointing at a deleted path. Wire contract unchanged.
  Applies to: internal/api/**, internal/domain/**, internal/integrations/**, internal/messaging/**, internal/reports/**, internal/shipping/**

- **D46 Secrets come from the environment only, no defaults** (layer 1, authority=user)
  Rule: Webhook, carrier, mail and signing secrets come from environment configuration only. Never hardcode a secret, never ship a default/fallback secret value, never accept a secret in a request body or file import, and never log or return a secret. Missing secret configuration fails fast at startup.
  Why: Mechanical rescope for the user-instructed rename of internal/notify to internal/messaging (Mailer renamed EmailSender): rule unchanged, applies_to updated so governance follows the renamed package instead of pointing at a deleted path. Wire contract unchanged.
  Applies to: cmd/**, internal/integrations/**, internal/messaging/**, internal/platform/**, internal/shipping/**

- **D14 Logs and audit carry ids only, never secrets or PII** (layer 2, authority=user)
  Rule: Structured logs and audit events contain ids, action codes and counts only. Never log passwords, tokens, API keys, webhook or carrier secrets, email addresses, postal addresses, request bodies or payment details, at any level, including error paths and import row errors.
  Why: Logs are shipped to a third-party aggregator; one leaked token or customer address in a log line is a reportable incident.
  Applies to: cmd/**, internal/**

- **D23 Soft-delete only, audit and ledgers retained** (layer 2, authority=user)
  Rule: Tenant records are soft-deleted (DeletedAt) and disappear from reads, but rows, audit events and ledger/movement entries are never hard-deleted by application code. No purge, truncate or retention job deletes tenant history; erasure requests are handled by a separate reviewed process, not an endpoint.
  Why: Financial and stock history must stay resolvable for audits and disputes; hard deletes destroy references and evidence.
  Applies to: cmd/**, internal/api/**, internal/domain/**, internal/storage/**

<!-- trace:core-rules:end -->
