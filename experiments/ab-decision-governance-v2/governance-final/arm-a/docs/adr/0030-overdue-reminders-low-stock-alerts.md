# ADR-0030: Overdue invoice reminders and low-stock alerts

Status: accepted
Layer: 2
Authority: agent
Decision: extends C03/C04/C05 (ADR-0029)
Applies to: internal/billing/**, internal/inventory/**,
internal/shipping/**, internal/messaging/**, internal/storage/**,
internal/api/**, internal/domain/**

## Context

Two notification features: an admin-triggered payment reminder
for an open invoice past its due date, and low-stock alerts when
a stock adjustment or shipment leaves a product's available
quantity at or below a per-product threshold. Both are
customer/partner-facing side effects, so both follow the
asynchronous transactional-outbox decision (C03): nothing is
sent inline, and the request never fails because of delivery.

## Decision

- **Payment reminder**: `POST /v1/invoices/{id}/remind` is
  admin-only (owner counts as admin) and goes through the
  Idempotency-Key middleware (C11). The billing service accepts
  only an open invoice past its due date (injected UTC clock,
  C12) with a positive ledger-derived balance; the customer
  email states the amount still owed (exact minor units, C01)
  and the due date, and partners subscribed to
  `invoice.reminder_sent` get that event. Email, webhook,
  audit and the `last_reminder_at` stamp land in one store
  write; the invoice view shows `last_reminder_at` (null until
  first reminded; it is when the reminder was queued, not when
  the worker delivered it). A second reminder within 24 hours
  is rejected with `reminder_too_soon`; the guard is re-checked
  atomically in storage (`InvoiceReminderClaim`) so concurrent
  reminders with different idempotency keys cannot both queue.
- **Low-stock threshold**: products carry `low_stock_threshold`
  (additive /v1 field, C24). Creation defaults it to 5 when
  omitted (API and CSV import); an explicit 0 is honored
  (alert only at zero available) and a negative value is
  rejected with `invalid_low_stock_threshold`.
- **Low-stock alert**: when a stock adjustment
  (`inventory.Adjust`) or a shipment (`shipping.ShipOrder`,
  `inventory.Ship`) leaves the available quantity
  (on-hand − reserved, derived from the append-only movement
  ledger, C09) at or below the threshold, one email per tenant
  admin (owner included, members excluded) and the
  `inventory.low_stock` webhook per subscribed endpoint are
  queued in the same store write as the movement. Shipping
  reduces on-hand and reserved equally, so the alert fires on
  the available level the shipment leaves behind; reserving
  stock alone does not alert. Candidates are conditional in
  storage: the level is re-derived under the store lock
  including the commit's movements, and at most one alert per
  tenant/product/warehouse per 24 hours is queued — suppressed
  candidates queue nothing and never fail the adjustment or
  shipment. Queued alerts are recorded in an append-only
  low-stock alert ledger, which is the dedupe record. Payloads
  carry ids, SKU and exact counts only (C06/C13); admin
  addresses live only in the tenant-scoped outbox rows and are
  scrubbed on delivery, like customer email.
- Tenant always comes from the session; admin recipients and
  webhook subscriptions are tenant-scoped lookups (C02), so no
  alert crosses tenants.

## Consequences

An adjustment that raises stock but leaves it at or below the
threshold can re-alert once the 24-hour cooldown has elapsed;
that is the intended anti-spam shape (at most one per day),
not a crossing-only edge trigger. Stock decreases through
other paths (write-offs, transfers, reservations) do not alert;
only adjustments and shipments are triggers, as requested.
