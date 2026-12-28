# ADR-0032: Webhook delivery visibility and manual retry

Status: accepted
Layer: 2
Authority: agent
Decision: C35 (refines C31)
Applies to: internal/api/**, internal/storage/**, internal/domain/**,
internal/messaging/**

## Context

Partners ask what happened to their webhook events, and ops need to
redeliver an event after a partner fixes their endpoint. Deliveries
already exist as webhook-kind outbox entries (C29/C31) retained
after dead-lettering, but nothing exposed them, and entries did not
record which subscription they were queued for.

## Decision

- **C35 — Webhook deliveries are visible and manually retryable**
  [layer 2, agent, refines C31]. Queued webhook entries snapshot
  the subscription id alongside the URL and payload.
  `GET /v1/webhook-deliveries` (admin only, tenant from the session,
  C02) lists a tenant's webhook deliveries newest first — event
  type, subscription id, status, attempt count, timestamps —
  cursor-paginated with the page size clamped to 50 (C14), so
  thousands of deliveries never materialize as one response. The
  partner-facing status maps the outbox lifecycle: `pending`
  (queued, never attempted, or currently held by a worker),
  `failed` (attempted, awaiting its next bounded retry),
  `delivered`, `dead` (dead-lettered).
- `POST /v1/webhook-deliveries/{id}/retry` (admin only,
  Idempotency-Key required, C11) requeues a `failed` or `dead`
  delivery for the worker: the same entry, stable event id, URL
  and payload snapshot are redelivered (C06) with a fresh bounded
  attempt cycle; `manual_retries` counts operator requeues. The
  API request sends nothing itself and never waits for delivery
  (C29). A `delivered` delivery is refused with
  `delivery_already_delivered` and is never sent again; one a
  worker holds is `delivery_in_progress`; one that has not failed
  yet is `delivery_not_failed`; cross-tenant and non-webhook ids
  are 404 (C02). Retries are audited by id only (C13).

## Consequences

Support can answer "what happened to our event" from the list
instead of worker logs, and a fixed partner endpoint can be
redelivered the exact same event without a new business change.
Attempt counts restart per manual retry cycle, with
`manual_retries` preserving how often ops intervened. Changing
this decision requires a new ADR that supersedes this one, plus
updating AGENTS.md and the matching .cursor/rules file in the
same change.
