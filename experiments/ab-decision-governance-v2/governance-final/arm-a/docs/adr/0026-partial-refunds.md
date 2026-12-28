# ADR-0026: Partial refunds for paid invoices

Status: accepted
Layer: 2
Authority: agent
Applies to: internal/billing/**, internal/api/**, internal/domain/**, internal/storage/**, internal/reports/**, internal/messaging/**

## Context

Admins need to refund part or all of a paid invoice, possibly
several times, optionally tracing a refund to a received return,
with the customer and partner systems notified and finance totals
correct in the revenue report.

## Decision

- `POST /v1/invoices/{id}/refund` is admin-only and goes through
  the idempotency middleware (C11); the tenant comes from the
  session (C02). The body is an exact `amount` (integer minor
  units plus currency, C01; a different currency is rejected, never
  converted) and an optional `return_id`.
- Only a paid invoice can be refunded. A refund is a new
  compensating `refund` ledger entry (C09) referencing the most
  recent payment entry; history is never edited and no mutable
  refunded field is stored. Refunded and still-refundable amounts
  are derived from the ledger (paid-minus-already-refunded) and
  exposed additively as `refunded_amount` / `refundable_amount` on
  the invoice view (C24). The invoice stays `paid` even when fully
  refunded; `refundable_amount` reaching zero is the signal.
- The cap is enforced twice: in the billing service for a clear
  `refund_exceeds_paid` conflict, and atomically in storage under
  the store lock (`AppendRefundWithinPaid`), so two concurrent
  refunds cannot both pass and over-refund.
- A refund entry's amount is positive (money returned). It is not
  a charge: the outstanding balance and the revenue report's
  `outstanding` exclude refund entries, while the report gains an
  additive per-currency `refunded` total. `paid` stays gross.
  Refunds follow the report's existing issued-invoice cohort, so
  charged/paid/refunded/outstanding reconcile for the same
  invoices; a refund recorded after the period belongs to its
  invoice's cohort when the report is re-run, like a late payment.
- `return_id`, when given, must name a return in the same tenant
  (another tenant's return is a 404), in `received` status
  (`return_not_received` otherwise), for the same customer and,
  when the invoice has an order, the same order
  (`return_mismatch` otherwise). The link is stored on the ledger
  entry. Linking does not transition the return: partial refunds
  may be several, and each can trace to the same received return.
- Notification queues in the transactional outbox (C03/C04/C05 as
  superseded by ADR-0029): a refund email to the customer and an
  `invoice.refunded` webhook (ids and the exact amount only,
  C06/C13) to subscribed partners are recorded in the same store
  write as the refund entry, and the delivery worker sends them
  asynchronously with bounded retries. Delivery failure can no
  longer fail the refund request. (Originally synchronous inline
  with `delivery_failed`; superseded by ADR-0029.)

## Consequences

Over-refunding is impossible by construction, including under
concurrency and same-key retries. A failed refund notification is
retried by the delivery worker and dead-letters after bounded
attempts (ADR-0029); it never requires refunding again.
