# ADR-0032: Webhook delivery visibility and manual retry

Status: accepted
Layer: 2
Authority: agent
Decision: extends C05 (ADR-0029), C14 (ADR-0014), C11 (ADR-0011)
Applies to: internal/api/**, internal/storage/**,
internal/messaging/**, internal/delivery/**

## Context

Partners ask what happened to their webhook events, and ops need
to redeliver an event after a partner fixes their endpoint. The
outbox already records every delivery per subscription (C05);
what was missing is an operator view and a manual retry that
does not reopen inline delivery (C03).

## Decision

- `GET /v1/webhooks/deliveries` (admin only) lists the tenant's
  webhook deliveries newest first — reverse enqueue order, so
  rows queued in the same instant still order deterministically —
  with opaque cursor pagination, limit clamped to 50 (C14).
  Only the requested page is copied out of storage, so tenants
  with thousands of deliveries stay bounded. Items carry ids,
  event type, subscription, status, attempt count and
  timestamps only; the endpoint URL and payload are never
  exposed (C13/C15). Email rows and other tenants' rows never
  appear, and a cursor naming one is `invalid_cursor`, not a
  probe (C02).
- The operator-facing status is pending / delivered / failed /
  dead. The outbox stores pending/delivered/dead; a pending row
  whose last attempt failed and is waiting out its backoff reads
  as `failed`, so ops can tell it apart from one never
  attempted. No new stored state is introduced for this.
- `POST /v1/webhooks/deliveries/{id}/retry` (admin only,
  Idempotency-Key required, C11) requeues the exact same row —
  same stable event id, payload snapshot and endpoint (C06) —
  for the delivery worker; it never sends inline (C03). A
  dead-lettered delivery starts a fresh bounded attempt cycle
  (attempt count reset); a failed delivery waiting out backoff
  becomes due immediately with its attempt count kept. A
  delivered delivery is a no-op `200` and is never resent; a
  delivery a worker holds under lease is left to that worker.
  Effective requeues return `202` and append an ids-only audit
  event in the same store write. Missing, other-tenant and
  email ids are indistinguishable `404`s (C02).

## Consequences

Every observable event type (including `shipment.exception`,
`invoice.refunded` and `order.cancelled`) is visible in the
list with its post-worker status, because all of them already
queue through the same outbox path (C05). Manual retry cannot
double-send a delivered event, cannot race a leased attempt,
and cannot change what receivers dedupe on.
