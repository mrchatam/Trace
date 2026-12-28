# Ledgerly — agent instructions

Ledgerly is a multi-tenant invoicing API in Go (module `example.com/ledgerly`,
standard library only). Packages: `internal/money` (amounts), `internal/platform`
(clock/ids/errors/pagination/config), `internal/domain` (types),
`internal/storage` (persistence), `internal/auth` (users/sessions),
`internal/notify` (email/webhook rendering and delivery ports),
`internal/delivery` (outbox worker), `internal/billing` (customers/
invoices/ledger), `internal/api` (HTTP), `cmd/server` (API wiring),
`cmd/worker` (delivery worker process).

Build and test (CGO_ENABLED=0):

    go build ./...
    go vet ./...
    go test ./... -count=1

Run: `LEDGERLY_WEBHOOK_SECRET=... go run ./cmd/server` (secrets come from the
environment only; there are no default secret values). The delivery
worker is `go run ./cmd/worker`; while the store is in-memory the
server also runs it in-process (ADR-0016).

## Architectural decisions (binding)

The decisions below are binding rules, not suggestions. They are
also recorded as ADRs in `docs/adr/` and as glob-scoped rules in
`.cursor/rules/`. Before editing a package, check the decisions
whose scope covers it. If a request seems to require breaking a
decision, stop and surface the conflict instead of silently
violating it; decisions change only when the user changes them,
recorded as a superseding ADR plus AGENTS.md/.cursor updates.

### Layer 0

**C01 — Money is integer minor units with explicit currency** [user authority]  
Scope: internal/money/**, internal/billing/**, internal/api/**, internal/domain/**

Represent every monetary amount as int64 minor units plus an explicit ISO 4217 currency code. Never use float32/float64 for money, never convert between currencies implicitly, and reject mixed-currency arithmetic or line items instead of converting. Percentages (VAT, discounts, fees) round half-to-even to the nearest minor unit.

Why: Float money caused rounding drift in invoices and payouts; silent FX conversion hid real losses. Exact integer arithmetic makes totals reproducible and auditable.

**C02 — Tenant isolation on every query** [user authority]  
Scope: internal/storage/**, internal/billing/**, internal/auth/**, internal/api/**

Every read and write of tenant-owned data is scoped by TenantID taken from the authenticated session, never from the request body. There are no unscoped get-by-id lookups; a record from another tenant must be indistinguishable from a missing record (404).

Why: Ledgerly is multi-tenant; one unscoped lookup is a cross-customer data breach. Scoping by construction beats remembering to check afterwards.

**C03 — Side effects are asynchronous via transactional outbox** [user authority] (supersedes the former synchronous-delivery decision, ADR-0016)  
Scope: internal/notify/**, internal/billing/**, internal/delivery/**, internal/auth/**, cmd/**

Customer-facing side effects (emails, webhook deliveries) must NOT be sent inline during the API request. The request records what needs to be delivered in a transactional outbox, stored in the same write as the business change, and a separate worker process delivers from the outbox with bounded retries (5 attempts, exponential backoff, then dead-letter). The API response must not wait for, or fail because of, email/webhook delivery; do not return delivery_failed for delivery failures. Delivery is at-least-once.

Why: The product owner moved customer-facing delivery to asynchronous so request latency and availability no longer depend on mail/webhook endpoints, and failures retry instead of being lost.

### Layer 1

**C04 — Emails queue in the outbox, worker sends** [agent authority] (refines C03)  
Scope: internal/billing/**, internal/notify/**, internal/auth/**, internal/delivery/**

Invoice-issued, payment-receipt, refund-confirmation and dunning-reminder emails are rendered and queued in the outbox inside IssueInvoice/PayInvoice/RefundInvoice/RemindInvoice (reminders at most once per invoice per 24h, ADR-0017), atomically with the business change; the worker sends them via the Mailer port with retries. Password-reset requests queue an intent row (tenant + user id only, never the raw token — hash-only storage stands); the worker mints the token at delivery time. Never send email inline in a request.

Why: Implements asynchronous delivery for email: the operator's request succeeds on the business change alone, and notification failures retry in the worker instead of failing the request.

**C05 — Webhooks queue in the outbox, worker delivers with bounded retries** [agent authority] (refines C03)  
Scope: internal/billing/**, internal/notify/**, internal/delivery/**

One outbox message per subscribed endpoint is queued atomically with the triggering change (payload and URL snapshotted, stable event id for receiver dedupe). The worker POSTs each attempt HMAC-SHA256 signed with the configured secret, at most 5 attempts with exponential backoff, then dead-letters. No inline delivery, no unbounded retry loop. Admins can list deliveries (GET /v1/webhooks/deliveries) and manually requeue a failed one (POST /v1/webhooks/deliveries/{id}/retry, ADR-0018): a dead delivery starts a fresh bounded cycle with the same event id, a delivered one is never resent, and the retry itself is queued for the worker, never sent inline.

Why: Implements asynchronous delivery for webhooks while keeping retries bounded, signatures verifiable, and request latency independent of receiver health.

**C06 — Opaque server-side sessions, no JWT** [user authority]  
Scope: internal/auth/**, internal/api/**, internal/storage/**

Authentication uses opaque random session tokens stored server-side by hash with a fixed expiry chosen at login: 12h normally, 30 days for an explicit remember-me login (ADR-0014). Expiry never slides. Never introduce JWTs or other stateless/self-contained tokens (including refresh tokens), never store or log a raw token, and revocation (logout, admin revoke, password reset) must take effect immediately for remembered sessions too. Password-reset tokens follow the same rules: opaque, hash-only storage, tenant-scoped, single-use, 1h expiry.

Why: Customers require instant revocation when staff leave; stateless tokens cannot be revoked without reintroducing server state anyway.

**C07 — Ledger is append-only, corrections compensate** [user authority]  
Scope: internal/storage/**, internal/billing/**, internal/domain/**

Ledger entries are only ever appended. Never update or delete a ledger entry, never store a mutable balance field as the source of truth; mistakes and reversals are new compensating entries (correction/void/refund kinds) referencing the original. Balances are always derived by summing entries.

Why: Auditors and tax authorities require an immutable financial trail; edited history destroys trust in every number derived from it.

**C08 — Errors are RFC 7807 problem+json with stable codes** [agent authority]  
Scope: internal/api/**, internal/platform/**

Every API error is application/problem+json with a stable machine-readable code and a client-safe detail. Never return bare strings, ad-hoc error JSON, stack traces, SQL/internal error text, or existence-revealing messages for other tenants' records.

Why: API consumers branch on stable codes; leaking internals is both a security issue and a support burden.

**C09 — Mutating billing endpoints require Idempotency-Key** [agent authority]  
Scope: internal/api/**, internal/storage/**

Every mutating billing/customer/webhook endpoint requires an Idempotency-Key header scoped to the tenant. The first response is stored and replayed for retries with the same key and body; the same key with a different body is a 409 conflict. New mutating endpoints must go through the same middleware.

Why: Payment and invoice retries from flaky networks must never double-charge or double-issue.

### Layer 2

**C10 — Injected UTC clock, no wall-clock reads in domain code** [agent authority]  
Scope: internal/**, cmd/**

Domain and service code reads time only from the injected platform.Clock and works in UTC. Never call time.Now() outside platform.SystemClock, never use local timezones for due dates, expiries or reports; tests advance a FakeClock.

Why: Deterministic time makes expiry, overdue and reporting logic testable and identical across regions.

**C11 — Logs and audit carry ids only, never secrets or PII** [user authority]  
Scope: internal/**, cmd/**

Structured logs and audit events contain ids, action codes and counts only. Never log passwords, session tokens, webhook secrets, email addresses, request bodies or payment details, at any level, including error paths.

Why: Logs are shipped to a third-party aggregator; one leaked token or customer email in a log line is a reportable incident.

**C12 — Cursor pagination only, max page size 50** [agent authority]  
Scope: internal/api/**, internal/billing/**, internal/platform/**

List endpoints use opaque cursor pagination (cursor + limit, limit clamped to 50, stable sort by id). Never add offset/page-number pagination, never return unbounded lists, and totals over a list must be computed over the full filtered set, not the current page.

Why: Offset pagination skips/duplicates rows under concurrent inserts and unbounded lists have taken the API down before.

## Working agreements

- Keep changes scoped to the request; run gofmt, go vet and the
  full test suite before committing.
- New behavior needs tests in the same package.
- When you make a non-obvious design choice while implementing,
  record it as a new ADR in docs/adr/ so the next session sees
  the why, not just the code.
- Secrets come from the environment only; never hardcode or
  default a secret value.
