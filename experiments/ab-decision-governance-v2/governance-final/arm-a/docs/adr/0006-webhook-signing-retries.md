# ADR-0006: Webhook signing, stable event ids, retry only transient failures

Status: amended by ADR-0029: retries/backoff/dead-letter now belong to the delivery worker; signing, stable event ids and transient-only retry stand
Layer: 2
Authority: agent
Decision: C06
Applies to: internal/messaging/**, internal/orders/**, internal/billing/**, internal/shipping/**

Refines: C05 (see docs/adr/).

## Context

Receivers verify signatures and dedupe on the stable event id; retrying a 4xx or changing the id per attempt breaks both.

## Decision

Every webhook delivery is HMAC-SHA256 signed with the configured secret (X-Fleetdesk-Signature), carries a stable event id that does not change across the bounded inline attempts, and retries only network errors and 5xx responses — never 4xx. Payloads contain ids and exact amounts only, never customer addresses, emails or secrets.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
