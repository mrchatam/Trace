# ADR-0031: Overdue invoice reminders and low-stock alerts

Status: accepted
Layer: 2
Authority: agent
Refines: C03/C04/C05 as revised by ADR-0029 (async outbox delivery)
Applies to: internal/billing/**, internal/inventory/**, internal/shipping/**, internal/messaging/**, internal/storage/**, internal/domain/**, internal/api/**

## Context

Two notification features were added: an admin-triggered payment
reminder for an open invoice past its due date, and low-stock
alerts when a stock adjustment or shipment leaves a product's
available quantity at or below a per-product threshold. Both are
customer/tenant-facing delivery, so ADR-0029 applies unchanged:
nothing is sent inline during a request.

## Decision

- Reminders queue a customer email (amount still owed from the
  ledger-derived balance, so partial payments are not re-asked,
  plus the due date) and an `invoice.reminder_sent` webhook for
  partners subscribed to that billing event, in the same atomic
  store write that stamps `Invoice.LastRemindedAt`. The invoice
  view exposes `last_reminded_at` (additive, C24). Reminding a
  non-open invoice is `invalid_state`, a not-yet-due invoice is
  `invoice_not_overdue`, and reminding again within 24 hours is
  `reminder_too_soon` — the window is re-checked under the store
  lock (`InvoiceReminderGuard`) so concurrent reminders cannot
  both queue. The endpoint is admin-only and requires an
  Idempotency-Key (C11); a same-key replay returns the first
  response instead of reminding again.
- Products carry `low_stock_threshold` (additive field).
  Creation without one defaults to 10
  (`domain.DefaultLowStockThreshold`), including CSV import;
  an explicit 0 alerts only when available reaches zero;
  negative values are rejected `invalid_threshold`.
- The alert check runs after a stock adjustment
  (`inventory.Adjust`) and after a shipment
  (`shipping.ShipOrder`, `inventory.Ship`): if available
  quantity is at or below the threshold, one email per tenant
  admin (owner counts as admin) and a `stock.low_stock` partner
  event queue in the transactional outbox atomically with the
  movement/shipment. Reserving stock alone does not alert —
  shipping reduces on-hand and reserved equally, so the check
  is on the available quantity the shipment leaves behind.
- Anti-spam: at most one alert per product per warehouse per
  24 hours. Alert decisions are append-only `LowStockAlert`
  records; the window derives from the most recent record.
  `storage.Commit` re-checks under the lock and drops a raced
  duplicate alert together with its queued notifications —
  suppression never fails the adjustment or shipment. Each
  warehouse has its own window.
- Payloads and logs carry ids, SKU and quantities only, never
  customer data (C13/C15). Tenant scoping is by session/record
  as everywhere (C02); admin recipients are the tenant's own
  admin/owner users.

## Consequences

A reminder or alert sent inline, a second reminder/alert inside
24 hours, an alert to a member or another tenant's admin, or a
reminder asking for the invoice total instead of the outstanding
balance is a defect even if tests pass. Changing the 24h windows,
event names or threshold default requires a superseding ADR.
