# ADR-0033: Webhook delivery visibility and manual retry

Status: accepted
Layer: 2
Authority: agent
Refines: C05/C06 as revised by ADR-0029/ADR-0030 (async outbox delivery)
Applies to: internal/api/**, internal/storage/**, internal/messaging/**, internal/domain/**

## Context

Partners keep asking what happened to their webhook events, and
ops had no way to redeliver an event after a partner fixed a
broken endpoint: dead-lettered deliveries retained their snapshot
but nothing could requeue them.

## Decision

- `GET /v1/webhook-deliveries` (admin only, tenant from the
  session, C02) lists the tenant's webhook deliveries newest
  first — event id/type, subscription, aggregate, status,
  attempt count, manual-retry count, last error code and
  timestamps — cursor-paginated at max 50 per page (C14), so
  thousands of deliveries never materialize as one response.
  The cursor names the last delivery of the previous page;
  deliveries queued while paging never shift later pages, and
  a cursor naming another tenant's delivery (or an email
  entry) is `invalid_cursor`, revealing nothing.
- Status uses the partner vocabulary, mapped from the outbox
  lifecycle: `pending` (queued, never attempted, or held by a
  worker), `failed` (attempted, awaiting its next bounded
  retry), `delivered`, `dead` (dead-lettered). The view never
  carries the destination URL or payload (C13/C15); storage
  returns scrubbed copies.
- The subscription id is snapshotted onto the outbox entry at
  enqueue time, like the URL and payload, so visibility
  survives the subscription being deleted. Entries queued
  before this change list with an empty `subscription_id`.
- `POST /v1/webhook-deliveries/{id}/retry` (admin only, behind
  the Idempotency-Key middleware — C11 explicitly covers
  retries that requeue work) requeues a `failed` or `dead`
  delivery for the worker, atomically under the store lock so
  it can never race a worker claim into a double send. The
  exact same event is redelivered: same entry, stable event
  id, destination and payload snapshot (C06). The request
  sends nothing itself and never waits for delivery (C03).
- Manual retry restarts the bounded attempt cycle
  (`attempts` back to 0) because the partner fixed their
  endpoint and a transient blip should not dead-letter the
  event again at once; `manual_retries` preserves how often
  ops intervened. It also bypasses any remaining backoff.
- Refusals are stable problem codes (C10): a delivered
  delivery is `delivery_already_delivered` and is never sent
  again; one a worker currently holds is
  `delivery_in_progress` (an expired lease is a crashed
  attempt and may be requeued); one that has not failed yet
  is `delivery_not_failed`; a dead letter whose snapshot is
  gone is `delivery_not_retryable` rather than redelivering
  an invented payload. Another tenant's delivery and email
  entries are 404, indistinguishable from missing. Retries
  are audited by id only (`webhook_delivery.retry_requested`).
