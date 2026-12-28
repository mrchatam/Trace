# ADR-0026: Partial refunds for paid invoices

Status: accepted
Layer: 2
Authority: agent
Applies to: internal/billing/**, internal/api/**, internal/domain/**, internal/storage/**, internal/messaging/**, internal/reports/**

## Context

Admins need to refund part or all of a paid invoice, multiple
times, up to the amount actually paid; the invoice view must show
refunded and still-refundable amounts; the customer and subscribed
partners are notified per refund; a refund may link to a received
return; finance needs refunded totals in the revenue report.

## Decision

- Only paid invoices can be refunded (`POST
  /v1/invoices/{id}/refund`, admin-only, Idempotency-Key per C11).
  Amounts are integer minor units in the invoice currency; mixed
  currency is rejected, never converted (C01). Non-positive amounts
  are `invalid_amount`, non-paid invoices `invalid_state`,
  over-refunds `refund_exceeds_paid` (C10).
- Each refund appends a compensating `refund` ledger entry
  (positive amount) referencing the most recent payment entry;
  originals are never edited (C09). Refunded and refundable
  (paid − refunded) are derived by summing entries, never stored.
  The cap is checked atomically in storage under the store lock, so
  concurrent refunds cannot jointly exceed paid-minus-refunded.
- A refund does not reopen the invoice or recreate a receivable:
  status stays `paid` and the outstanding balance excludes refund
  entries, staying zero for a paid invoice however much is
  refunded. Invoice views gain additive `refunded_amount` and
  `refundable_amount` fields (C24).
- `return_id` is optional. The return must be tenant-scoped
  (another tenant's is a 404, C02), received, and belong to the
  invoice's customer and order (when the invoice has one);
  otherwise `return_not_received` / `return_mismatch`. The link is
  stored on the ledger entry and in the webhook payload. The first
  linked refund moves the return `received → refunded` through the
  domain transition function (C16); later partials may still link
  the same return.
- Customer email and the `invoice.refunded` webhook (invoice id,
  number, exact amount, optional return id — no PII) are queued
  in the transactional outbox in the same store write as the
  refund entry and delivered by the worker (C29/C30/C31/C06,
  ADR-0029; originally sent inline with a `delivery_failed`
  response and 502 idempotency replay, both retired by
  ADR-0029). A same-key retry replays the refund response
  without refunding or queueing twice (C11).
- The revenue report gains an additive per-currency `refunded`
  total. `paid` stays gross (net collected is paid − refunded) and
  `outstanding` excludes refunds. Refunds follow the report's
  existing cohort semantics: invoices issued in the period, with
  all their ledger entries, so a refund after the period belongs
  to its invoice's cohort like a late payment does.

## Consequences

Support can trace a refund to its payment and return from the
ledger alone, finance reconciles charged/paid/refunded/outstanding
per currency from the same entries, and no refund path can exceed
what was actually paid. Refund notifications retry in the worker
with backoff and dead-letter visibly; they never block or fail
the refund (ADR-0029).
