# ADR-0018: Webhook delivery visibility, manual retry, invoice.overdue event

Status: accepted (refines ADR-0016; supersedes only its
"dead-lettered … never retried" clause — asynchronous outbox
delivery, bounded automatic retries and at-least-once semantics
stand unchanged)
Layer: 1 (refines C03/C05)
Authority: user (feature request: richer webhook events and delivery
visibility)
Applies to: internal/billing/**, internal/api/**,
internal/storage/**, internal/domain/**, internal/delivery/**

## Context

Operators could not see webhook delivery state: the outbox held
pending/delivering/delivered/dead rows, but no endpoint exposed them,
and a dead-lettered delivery could never be sent again even after
the receiver was fixed (ADR-0016: "never retried"). Two billing
events were also missing from the webhook catalogue's coverage:
refunds already emitted `invoice.refunded`, but an invoice becoming
overdue emitted nothing.

## Decision

- **Events.** `MarkOverdue` queues one `invoice.overdue` webhook per
  subscribed endpoint in the same write as the status transition and
  audit event, payload snapshotted with amount owed (derived from
  the ledger) and due date. The transition is conditional in
  storage (still open and past due, checked under the commit lock),
  so concurrent mark-overdue runs emit the event exactly once per
  invoice. `invoice.refunded` already existed and is unchanged. No
  email is added for overdue — dunning reminders remain the email
  path (ADR-0017).
- **Visibility.** `GET /v1/webhooks/deliveries` (admin-only, owner
  included) lists the tenant's webhook deliveries — event type,
  target subscription id, status, attempt count, created /
  next-attempt / last-attempt / delivered timestamps — newest
  first, cursor-paginated with page size clamped to 50 (C12; the
  cursor encodes the (created_at, id) sort key, never an offset).
  Payloads and target URLs are not exposed. Tenant scoping is by
  construction (C02): another tenant's deliveries are invisible.
- **Manual retry.** `POST /v1/webhooks/deliveries/{id}/retry`
  (admin-only, Idempotency-Key required per C09) requeues a failed
  delivery for the worker; it never delivers inline (C03/C05), so
  the response never waits for the receiver. A dead-lettered
  delivery starts a fresh bounded cycle (attempts reset, due now,
  same stable event id so receivers can dedupe); a pending delivery
  waiting out its backoff becomes due now with its attempt count
  kept. A delivered delivery is returned unchanged and is never
  sent again, and a delivering one is left to the worker holding
  it — repeating the call is always safe. Requeues are audited
  (`webhook.delivery_retried`, ids only per C11). A missing,
  cross-tenant or non-webhook id is a 404, indistinguishable from
  any other missing record. 202 means queued/in flight; 200 means
  it had already succeeded.

## Consequences

Automatic delivery is unchanged: at most 5 attempts with
exponential backoff, then dead-letter. Only an explicit admin
action starts a new cycle, and each cycle is bounded the same way,
so there is still no unbounded retry loop. Delivery remains
at-least-once: a manual retry after a crash-after-send can
re-deliver, which is why the event id stays stable across cycles.
AGENTS.md (C05) and `.cursor/rules/delivery.mdc` are updated in the
same change.
