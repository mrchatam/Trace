# ADR-0030: Overdue reminders and low-stock alerts queue in the outbox

Status: accepted
Layer: 2
Authority: agent
Decision: C33 (refines C29)
Applies to: internal/billing/**, internal/inventory/**,
internal/storage/**, internal/domain/**, internal/messaging/**,
internal/api/**

## Context

Two notification features: an admin-triggered payment reminder
for an open invoice past its due date, and low-stock alerts when
a stock adjustment or shipment leaves a product's available
quantity at or below a per-product threshold. Both are
customer/partner delivery, so C29 applies: nothing is sent
inline, API requests never wait for delivery, and the worker
delivers with bounded retries. Both also need anti-spam windows
(24 hours) that hold under concurrent requests.

## Decision

- **C33 — Reminder and low-stock notifications queue atomically
  with their anti-spam claim** [layer 2, agent, refines C29].
  `POST /v1/invoices/{id}/remind` is admin-only behind the
  Idempotency-Key middleware (C11). It queues a customer email
  stating the amount still owed — derived from the ledger, so
  partial payments reduce it — and the due date, plus an
  `invoice.payment_reminder` webhook (ids and exact amounts
  only, C06). Storage stamps `LastRemindedAt` (exposed additively
  as `last_reminded_at` in the invoice view, C24) and queues the
  deliveries in one store write, re-checking eligibility under
  the lock: open status (`invalid_state`), past due
  (`invoice_not_overdue`), balance owed (`nothing_owed`), and no
  reminder within 24 hours (`reminder_too_soon`). A rejected
  reminder queues nothing.
- Products carry `low_stock_threshold` (additive, C24), settable
  at creation, defaulting to 5 when omitted (including CSV
  import); an explicit zero alerts only at zero available, and
  negative values are rejected (`invalid_threshold`). After a
  stock adjustment or a shipment movement, if available quantity
  in that warehouse is at or below the threshold, one email per
  tenant admin (owner counts as admin; members and other tenants
  never) and a `stock.low_stock` webhook (ids and counts only)
  queue in the outbox. Reserving stock alone does not alert —
  the shipment that removes the parcel does, even though
  available already dropped at reservation time. The alert claim
  is an append-only record; storage enforces at most one alert
  per product per warehouse per 24 hours atomically with
  queueing, deriving the window from the latest claim.
  Alerting never fails the stock change that caused it.
- Audit events and logs carry ids, action codes and counts only
  (C13); recipient addresses live only in outbox entries (C15).

## Consequences

Reminders and alerts inherit the outbox guarantees: a committed
claim cannot lose its notifications, delivery failure is worker
retry/dead-letter visibility rather than a failed request, and
the 24-hour windows cannot be raced. The amount-owed snapshot is
computed just before the atomic claim, so a payment landing in
that instant could make a queued reminder's amount stale; the
claim still re-checks that money is owed. Changing the windows,
event names or threshold default requires superseding this ADR.
