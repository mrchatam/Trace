# ADR-0030: Webhook signing, stable event ids, retry only transient failures (worker)

Status: accepted
Layer: 2
Authority: agent
Decision: C06 (revised); supersedes ADR-0006
Refines: C05 as revised by ADR-0029
Applies to: internal/messaging/**, internal/orders/**, internal/billing/**, internal/shipping/**

## Context

ADR-0006/C06 refined inline webhook delivery (ADR-0005/C05).
ADR-0029 moved delivery to the outbox worker; the signing,
stable-id and retry-classification rules still hold and are
restated here for the worker so nothing silently lapses with the
superseded ADR.

## Decision

Every webhook delivery is HMAC-SHA256 signed with the configured
secret (X-Fleetdesk-Signature), carries a stable event id that
does not change across worker attempts, and sends byte-identical
payload bytes on every attempt (snapshotted in the outbox entry).
The worker retries only transient failures — network errors, 5xx
and 429 — with bounded attempts and backoff; other 4xx responses
and invalid destinations are permanent and dead-letter at once,
never retried. Payloads contain ids and exact amounts only, never
customer addresses, emails or secrets.

## Consequences

Code that re-marshals a payload per attempt, changes the event id
per attempt, retries a 4xx, or puts PII in a payload is a defect
even if tests pass. Changing this decision requires a superseding
ADR plus AGENTS.md and .cursor/rules updates in the same change.
