# ADR-0005: Webhooks deliver inline with bounded retries

Status: superseded by ADR-0016 (asynchronous outbox delivery)
Layer: 1
Authority: agent
Applies to: internal/billing/**, internal/notify/**

Refines: ADR for C03 (see docs/adr/).

## Context

Implements synchronous side effects for webhooks while keeping request latency bounded and signatures verifiable.

## Decision

Webhook events are POSTed inline during the triggering request with at most 3 attempts, HMAC-SHA256 signed with the configured secret. No async dispatcher, no unbounded retry loop, no delivery goroutines; final failure returns delivery_failed.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
