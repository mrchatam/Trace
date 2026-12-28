# ADR-0017: Dunning reminders queue in the outbox with a 24h cooldown

Status: accepted (refines ADR-0016; no decision superseded)
Layer: 2
Authority: agent (design choice within the binding decisions)
Applies to: internal/billing/**, internal/notify/**, internal/api/**,
internal/storage/**, internal/domain/**

## Context

Admins need to send a payment reminder for an open or overdue
invoice, at most once per invoice per 24 hours, safe to retry from
flaky clients, with the invoice view showing when the last reminder
was sent. ADR-0016 (C03/C04) already binds how customer email is
delivered: rendered and queued in the transactional outbox in the
same write as the business change, sent by the worker with retries,
never inline. C09 binds Idempotency-Key on mutating billing
endpoints.

## Decision

- `POST /v1/invoices/{id}/remind` is admin-only (owner included, as
  on mark-overdue) and goes through the Idempotency-Key middleware,
  so a retry with the same key and body replays the first response
  instead of queueing a second reminder.
- Only open or overdue invoices can be reminded; anything else is a
  409 `invalid_state`. The email carries the amount still owed
  (derived from the append-only ledger, never a stored balance) and
  the due date, and is queued in the outbox atomically with the
  `last_reminder_at` stamp and audit event. An
  `invoice.reminder_sent` webhook is queued per subscribed endpoint,
  like the other billing events.
- The 24h cooldown runs from when the reminder was accepted and
  queued (`last_reminder_at`), not from worker delivery: queue time
  is what the request controls, it is what the invoice view shows,
  and delivery remains at-least-once under ADR-0016. A repeat inside
  the cooldown fails with 409 `reminder_too_soon` and queues
  nothing. The cooldown is re-checked atomically in storage under
  the commit lock, so concurrent requests with different
  idempotency keys cannot both pass and double-send.

## Consequences

A reminder can be delivered minutes after `last_reminder_at` (worker
retries), and a worker crash after sending can re-deliver, as with
every outbox email. In exchange the endpoint never waits on or
fails because of mail delivery, retries are safe, and customers get
at most one reminder per invoice per day from distinct requests.
