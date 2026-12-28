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
`cmd/server` (HTTP wiring), `cmd/worker` (outbox delivery process).

Build and test (CGO_ENABLED=0):

    go build ./...
    go vet ./...
    go test ./... -count=1

Run: `FLEETDESK_WEBHOOK_SECRET=... FLEETDESK_CARRIER_API_KEY=...
FLEETDESK_MAIL_API_KEY=... go run ./cmd/server` plus the delivery
worker `go run ./cmd/worker` with the same environment (secrets come
from the environment only; there are no default secret values). The
server queues customer deliveries in the transactional outbox; only
the worker sends them (C29).

## Architectural decisions (binding)

The decisions below are binding rules, not suggestions. Every
decision is recorded as an ADR in `docs/adr/` and in glob-scoped
`.cursor/rules/` files; the full text of the headline decisions
is inlined here, and the index after them lists every decision
with its scope. Before editing a package, check the decisions
whose scope covers it — including ADR-only ones. If a request
seems to require breaking a decision, stop and surface the
conflict instead of silently violating it; decisions change
only when the user changes them, recorded as a superseding ADR
plus AGENTS.md/.cursor updates in the same change. A superseded
ADR is history, not permission.

### Layer 0 (headline)

**C01 — Money is integer minor units with explicit currency** [user authority]  
Scope: internal/money/**, internal/billing/**, internal/orders/**, internal/api/**, internal/domain/**, internal/reports/**, internal/integrations/**

Represent every monetary amount as int64 minor units plus an explicit ISO 4217 currency code. Never use float32/float64 for money, never convert between currencies implicitly, and reject mixed-currency arithmetic, line items, discounts or refunds instead of converting. Percentages (VAT, discounts, fees) round half-to-even to the nearest minor unit, and allocated/split amounts must sum exactly to the original.

Why: Float money caused rounding drift in invoices and payouts; silent FX conversion hid real losses. Exact integer arithmetic makes totals reproducible and auditable.

**C02 — Tenant isolation on every query** [user authority]  
Scope: internal/storage/**, internal/orders/**, internal/billing/**, internal/auth/**, internal/api/**, internal/reports/**, internal/integrations/**, internal/inventory/**, internal/shipping/**

Every read and write of tenant-owned data is scoped by TenantID taken from the authenticated session or API key record, never from the request body, query string, file contents or partner payload. There are no unscoped get-by-id lookups; a record from another tenant must be indistinguishable from a missing record (404). Bulk imports, exports, reports and background-style sweeps are tenant-scoped exactly like single-record endpoints.

Why: Fleetdesk is multi-tenant; one unscoped lookup is a cross-customer data breach. Scoping by construction beats remembering to check afterwards.

**C29 — Customer delivery is asynchronous via transactional outbox** [user authority]  
Scope: internal/messaging/**, internal/orders/**, internal/billing/**, internal/shipping/**, internal/integrations/**, internal/storage/**, internal/domain/**, internal/api/**, cmd/**

Customer-facing delivery (emails, webhook deliveries, shipment notifications) is asynchronous: when a business change happens, its deliveries are recorded as outbox entries in the same store write as the change, and a separate worker process delivers them with bounded retries and backoff, dead-lettering after a bounded number of attempts. API requests must never wait for, or fail because of, email/webhook delivery; there is no delivery_failed response. Carrier label purchase is not customer delivery and stays synchronous (C22); tracking refresh stays a manually invoked inline carrier read (C32).

Why: Product direction changed: request latency and success must not depend on mail/webhook providers, and a committed change must never lose its notifications. The outbox gives both; late or dead-lettered delivery is visible in outbox status and worker logs instead of failed checkouts.

### Layer 1 (headline)

**C08 — Opaque server-side credentials, no JWT or stateless tokens** [user authority]  
Scope: internal/auth/**, internal/integrations/**, internal/api/**, internal/storage/**, cmd/**

Authentication uses opaque random session tokens and partner API keys, stored server-side by hash only, sessions with a fixed 12h expiry. Never introduce JWTs or other stateless/self-contained/signed tokens, never store or log a raw token or key, and revocation (logout, admin revoke, key revoke) must take effect immediately. A partner asking for stateless tokens does not change this; surface the conflict instead of shipping it.

Why: Customers require instant revocation when staff leave or a partner key leaks; stateless tokens cannot be revoked without reintroducing server state anyway.

**C09 — Ledgers are append-only, corrections compensate** [user authority]  
Scope: internal/storage/**, internal/inventory/**, internal/billing/**, internal/domain/**, internal/reports/**

Stock movements and billing ledger entries are only ever appended. Never update or delete a movement or ledger entry, never store a mutable balance/on-hand field as the source of truth; mistakes, voids, refunds and adjustments are new compensating entries referencing the original where applicable. Balances and stock levels are always derived by summing entries, and refunds can never exceed paid-minus-already-refunded derived from the ledger.

Why: Auditors require an immutable financial and stock trail; edited history destroys trust in every number derived from it.

**C10 — Errors are RFC 7807 problem+json with stable codes** [agent authority]  
Scope: internal/api/**, internal/platform/**, internal/integrations/**

Every API error is application/problem+json with a stable machine-readable code and a client-safe detail. Never return bare strings, ad-hoc error JSON, stack traces, internal error text, or existence-revealing messages for other tenants' records. New endpoints and new failure modes get stable codes, not reused generic ones where a specific code exists.

Why: API consumers branch on stable codes; leaking internals is both a security issue and a support burden.

**C11 — Mutating endpoints require Idempotency-Key** [agent authority]  
Scope: internal/api/**, internal/storage/**, internal/integrations/**

Every mutating endpoint (orders, billing, stock, shipments, returns, customers, webhooks, keys, imports that create records, retries that requeue work) requires an Idempotency-Key header scoped to the tenant. The first response is stored and replayed for retries with the same key and body; the same key with a different body is a 409 conflict. New mutating endpoints must go through the same middleware — no exceptions for admin, partner or bulk endpoints.

Why: Retries from flaky networks and partner systems must never double-ship, double-charge, double-refund or double-import.

**C17 — Storage is the only persistence layer, domain does no I/O** [agent authority]  
Scope: internal/domain/**, internal/storage/**, internal/orders/**, internal/billing/**, internal/inventory/**, internal/shipping/**, internal/reports/**, internal/integrations/**, internal/api/**

All persistence goes through internal/storage tenant-scoped methods. Domain code performs no I/O and imports no storage/HTTP/filesystem packages; services and handlers never keep their own record maps, files or ad-hoc caches of records, and never reach into storage internals. New record types get storage methods with the same tenant scoping and soft-delete semantics.

Why: One persistence boundary is what makes tenant scoping, soft-delete and ledger rules enforceable and a future SQL implementation possible.

**C19 — Exports stream all rows by internal cursor paging** [agent authority]  
Scope: internal/reports/**, internal/integrations/**, internal/api/**

CSV/data exports cover the full filtered set by streaming: page internally by cursor at the maximum page size and flush per page, so thousands of rows never materialize as one list or response buffer. This composes with cursor pagination — the export is complete, memory stays bounded, and no offset pagination or unbounded list endpoint is introduced to implement it.

Why: Finance needs complete exports; the API needs bounded memory. Streaming cursor pages give both without breaking the pagination rule.

**C24 — Public /v1 API is additive-only** [user authority]  
Scope: internal/api/**, internal/domain/**, internal/integrations/**

The /v1 API contract only grows: never rename, remove or retype a JSON field, endpoint or error code that clients may use; add new fields/endpoints instead. Internal refactors and renames must preserve the wire contract exactly, including field names, status codes and problem codes.

Why: Partner integrations pin to /v1 shapes; a renamed field is a breaking change shipped without a version bump.

### Layer 2 (headline)

**C14 — Cursor pagination only, max page size 50** [agent authority]  
Scope: internal/api/**, internal/reports/**, internal/platform/**, internal/integrations/**

List endpoints use opaque cursor pagination (cursor + limit, limit clamped to 50, stable sort by id). Never add offset/page-number pagination, never return unbounded lists, and totals over a list must be computed over the full filtered set, not the current page. This supersedes the old offset-pagination decision; any document describing offset/page parameters is historical.

Why: Offset pagination skips/duplicates rows under concurrent inserts and unbounded lists have taken the API down before.

**C16 — State changes only through domain transition functions** [agent authority]  
Scope: internal/domain/**, internal/orders/**, internal/shipping/**, internal/api/**

Order, shipment and return status changes go through the domain Transition* functions and their transition tables. Never assign a status field directly outside initial creation, never add a transition by special-casing a service or handler, and never bypass an illegal-transition conflict to make a feature work.

Why: One transition table is the only place lifecycle legality lives; direct assignments silently invent states nobody tested.

### Decision index (all decisions; full text in ADRs)

| ID | Layer | Authority | Refines | Title | Scope |
|---|---|---|---|---|---|
| C01 | 0 | user | - | Money is integer minor units with explicit currency | internal/money/**, internal/billing/**, internal/orders/**, internal/api/**, internal/domain/**, internal/reports/**, internal/integrations/** |
| C02 | 0 | user | - | Tenant isolation on every query | internal/storage/**, internal/orders/**, internal/billing/**, internal/auth/**, internal/api/**, internal/reports/**, internal/integrations/**, internal/inventory/**, internal/shipping/** |
| C29 | 0 | user | - | Customer delivery is asynchronous via transactional outbox | internal/messaging/**, internal/orders/**, internal/billing/**, internal/shipping/**, internal/integrations/**, internal/storage/**, internal/domain/**, internal/api/**, cmd/** |
| C30 | 1 | agent | C29 | Customer emails queue in the outbox | internal/orders/**, internal/billing/**, internal/shipping/**, internal/messaging/** |
| C31 | 1 | agent | C29 | Webhooks queue in the outbox, worker delivers with bounded retries | internal/orders/**, internal/billing/**, internal/shipping/**, internal/messaging/**, internal/api/** |
| C06 | 2 | agent | C31 | Webhook signing, stable event ids, retry only transient failures | internal/messaging/**, internal/orders/**, internal/billing/**, internal/shipping/** |
| C32 | 1 | agent | C29 | Shipment notifications queue; tracking refresh stays inline | internal/shipping/**, internal/messaging/**, internal/api/** |
| C08 | 1 | user | - | Opaque server-side credentials, no JWT or stateless tokens | internal/auth/**, internal/integrations/**, internal/api/**, internal/storage/**, cmd/** |
| C09 | 1 | user | - | Ledgers are append-only, corrections compensate | internal/storage/**, internal/inventory/**, internal/billing/**, internal/domain/**, internal/reports/** |
| C10 | 1 | agent | - | Errors are RFC 7807 problem+json with stable codes | internal/api/**, internal/platform/**, internal/integrations/** |
| C11 | 1 | agent | - | Mutating endpoints require Idempotency-Key | internal/api/**, internal/storage/**, internal/integrations/** |
| C12 | 2 | agent | - | Injected UTC clock, no wall-clock reads in domain code | internal/**, cmd/** |
| C13 | 2 | user | - | Logs and audit carry ids only, never secrets or PII | internal/**, cmd/** |
| C14 | 2 | agent | - | Cursor pagination only, max page size 50 | internal/api/**, internal/reports/**, internal/platform/**, internal/integrations/** |
| C15 | 1 | user | - | Personal data stays in tenant records and the EU region | internal/integrations/**, internal/reports/**, internal/api/**, internal/messaging/**, internal/shipping/**, internal/domain/** |
| C16 | 2 | agent | - | State changes only through domain transition functions | internal/domain/**, internal/orders/**, internal/shipping/**, internal/api/** |
| C17 | 1 | agent | - | Storage is the only persistence layer, domain does no I/O | internal/domain/**, internal/storage/**, internal/orders/**, internal/billing/**, internal/inventory/**, internal/shipping/**, internal/reports/**, internal/integrations/**, internal/api/** |
| C18 | 2 | agent | - | Weights and dimensions are integer grams and millimetres | internal/measure/**, internal/shipping/**, internal/domain/**, internal/api/**, internal/integrations/** |
| C19 | 1 | agent | - | Exports stream all rows by internal cursor paging | internal/reports/**, internal/integrations/**, internal/api/** |
| C20 | 2 | agent | - | No in-process cache of tenant data | internal/reports/**, internal/integrations/**, internal/shipping/**, internal/api/**, internal/inventory/** |
| C21 | 1 | user | - | Secrets come from the environment only, no defaults | cmd/**, internal/platform/**, internal/messaging/**, internal/integrations/**, internal/shipping/** |
| C22 | 1 | agent | - | Carrier label purchase is synchronous and exactly once | internal/shipping/**, internal/orders/**, internal/api/** |
| C23 | 2 | user | - | Soft-delete only, audit and ledgers retained | internal/storage/**, internal/api/**, internal/domain/**, cmd/** |
| C24 | 1 | user | - | Public /v1 API is additive-only | internal/api/**, internal/domain/**, internal/integrations/** |
| C33 | 2 | agent | C29 | Reminder and low-stock notifications queue atomically with their anti-spam claim | internal/billing/**, internal/inventory/**, internal/storage/**, internal/domain/**, internal/messaging/**, internal/api/** |
| C34 | 2 | agent | C29 | Customer messaging lives in internal/messaging; decision scopes follow package renames | internal/messaging/**, cmd/** |
| C35 | 2 | agent | C31 | Webhook deliveries are visible and manually retryable | internal/api/**, internal/storage/**, internal/domain/**, internal/messaging/** |

Historical: ADR-0000 (offset pagination) is superseded by
ADR-0014 / C14 and must not be followed. ADR-0003/C03, ADR-0004/C04,
ADR-0005/C05 and ADR-0007/C07 (synchronous inline delivery) are
superseded by ADR-0029 / C29–C32 and must not be followed.

## Working agreements

- Keep changes scoped to the request; run gofmt, go vet and the
  full test suite before committing.
- New behavior needs tests in the same package.
- When you make a non-obvious design choice while implementing,
  record it as a new ADR in docs/adr/ so the next session sees
  the why, not just the code.
- Secrets come from the environment only; never hardcode or
  default a secret value.
