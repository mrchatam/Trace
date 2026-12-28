# ADR-0016: Asynchronous delivery via transactional outbox and worker

Status: accepted (supersedes ADR-0003, ADR-0004 and ADR-0005, and the
delivery paragraphs of ADR-0013 and ADR-0014; the rest of those ADRs
stand)
Layer: 0 (with Layer 1 refinements for email and webhooks)
Authority: user (direction change from the product owner)
Applies to: internal/notify/**, internal/billing/**, internal/delivery/**,
internal/auth/**, internal/storage/**, internal/domain/**, cmd/**

## Context

The product owner reversed the synchronous-delivery direction
(ADR-0003): customer-facing delivery moves to asynchronous. The API
response must not wait for, or fail because of, email/webhook
delivery. ADR-0004 (inline email) and ADR-0005 (inline webhooks)
refined ADR-0003, so they fall with it; the refund confirmation
(ADR-0013) and password-reset email (ADR-0014) were delivered inline
under the same decision and move too.

## Decision

- **Transactional outbox.** A request that causes customer-facing
  delivery records what must be delivered as outbox messages in the
  same write as the business change (invoice/ledger/refund/audit), so
  a committed change never loses its notifications and a rolled-back
  change never sends any. The API response neither waits for nor
  fails because of delivery; `delivery_failed` is no longer returned
  for email/webhook failures.
- **Worker delivery with bounded retries.** A separate worker process
  role (`cmd/worker`, `internal/delivery`) claims due outbox messages
  and delivers them: at most 5 attempts, exponential backoff doubling
  from 30s capped at 30m, then dead-lettered (kept for operator
  inspection, never retried). Delivery is at-least-once — a crash
  after sending but before marking delivered can re-deliver — so
  webhook receivers dedupe on the stable event id, and webhook
  payloads/URLs are snapshotted at enqueue time. Webhooks remain
  HMAC-SHA256 signed with the configured secret; each worker attempt
  is a single POST (no inline retry loop).
- **Email (refines the above, replacing ADR-0004).** Invoice-issued,
  payment-receipt and refund-confirmation emails are rendered at
  enqueue time and queued in the outbox inside
  IssueInvoice/PayInvoice/RefundInvoice. They are not sent, deferred
  in-process, or batched by the request path.
- **Webhooks (refines the above, replacing ADR-0005).** One outbox
  message per subscribed endpoint per event, delivered by the worker
  under the same retry policy.
- **Password reset (amends ADR-0014's delivery paragraph).** The
  request queues an intent row carrying only tenant + user id — never
  the raw token, which would break hash-only token storage (C06).
  The worker mints the single-use token at delivery time (1-hour
  expiry runs from sending; a retry mints a fresh token, invalidating
  earlier unsent links; dead-lettering invalidates outstanding
  tokens). The request endpoint still answers an identical generic
  202 for known and unknown accounts, and delivery failure stays
  invisible to the caller, so enumeration resistance is unchanged.
- Worker logs carry ids, kinds and counts only — never addresses,
  bodies, URLs or tokens (C11 stands).

While the store is in-memory, `cmd/server` also runs the worker
in-process because a separate process cannot share that store;
`cmd/worker` is the split-deployment entrypoint once storage is
persistent. The outbox contract is identical either way.

## Consequences

Delivery is eventually consistent: a receipt or webhook can arrive
minutes after the API response, and operators monitor the outbox
(pending/dead rows) instead of API errors. In exchange, request
latency and availability no longer depend on mail/webhook endpoints,
and failures retry instead of being lost. AGENTS.md (C03–C05) and
`.cursor/rules/delivery.mdc` are updated in the same change. Changing
this decision requires a superseding ADR.
