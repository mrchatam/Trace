# ADR-0026: Partial refunds for paid invoices

Status: accepted; delivery behavior amended by ADR-0029 (see note below)
Layer: 2
Authority: agent
Applies to: internal/billing/**, internal/api/**, internal/domain/**, internal/storage/**, internal/reports/**, internal/messaging/**

## Context

Admins need to refund part or all of a paid invoice, multiple
times, optionally linked to a received return, with the customer
and partner systems notified and finance seeing refunded totals.
Binding decisions constrain the design: C01 integer money and
mixed-currency rejection, C02 tenant isolation, C03/C04/C05
asynchronous outbox email/webhooks (ADR-0029), C09 append-only ledgers with
compensating entries, C11 idempotency keys, C13/C15 ids-only
logs/audit and no PII in webhook payloads, C16 domain transition
functions, C24 additive-only API.

## Decision

- `POST /v1/invoices/{id}/refund` is admin-only (owner counts as
  admin) and goes through the idempotency middleware. The body is
  an exact `amount` (integer minor units + currency) and an
  optional `return_id`. Only paid invoices can be refunded
  (`invalid_state`); mixed currency is rejected
  (`currency_mismatch`), never converted; non-positive amounts are
  `invalid_amount`; refunding more than remains refundable is
  `refund_exceeds_paid`. Another tenant's invoice or return is a
  404, indistinguishable from missing.
- Each refund appends a compensating `refund` ledger entry
  (positive amount returned) referencing the most recent payment
  entry, with the linked return id recorded on the entry when
  supplied. Refunded and refundable amounts are always derived
  from the ledger (paid minus already-refunded), never stored as
  a mutable field. The cap is checked in the service and
  re-checked atomically in storage under the store lock, so
  concurrent refunds cannot jointly over-refund. The invoice
  stays `paid` even when fully refunded; no new invoice status is
  introduced.
- Refund entries are excluded from the outstanding balance and
  from revenue `outstanding`: returning money does not recreate a
  receivable. The invoice view additively exposes
  `refunded_amount` and `refundable_amount` (the latter zero
  unless the invoice is paid).
- A linked return must be received (or already refunded by an
  earlier partial) and belong to the invoice's customer and, when
  the invoice has an order, that order (`return_not_received`,
  `return_mismatch` otherwise). The first linked refund moves the
  return to `refunded` through the domain transition function;
  later partial refunds may link the same return.
- The customer email and the `invoice.refunded` webhook (invoice
  id, number, exact amount, optional return id; no PII) are queued
  in the transactional outbox atomically with the refund entry and
  delivered asynchronously by the worker (ADR-0029, amending the
  original synchronous-inline design and its `delivery_failed`
  response). The idempotency middleware stores every first
  response so a same-key retry replays instead of
  double-refunding (C11).
- The revenue report additively exposes per-currency `refunded`
  totals. `paid` stays gross, so net collected is paid minus
  refunded. Refunds follow the report's existing issued-invoice
  cohort, like charges and payments, whenever the refund itself
  was made.

## Consequences

A failed refund notification is retried by the outbox worker
with backoff and dead-lettered after bounded attempts (ADR-0029);
the refund request itself never fails because of delivery.
