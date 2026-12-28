# ADR-0005: Webhooks deliver inline with bounded retries

Status: superseded by ADR-0029 (webhooks queue in the outbox; worker delivers). Historical; do not follow.
Layer: 1
Authority: agent
Decision: C05
Applies to: internal/orders/**, internal/billing/**, internal/shipping/**, internal/messaging/**, internal/api/**

Refines: C03 (see docs/adr/).

## Context

Implements synchronous side effects for webhooks while keeping request latency bounded and failures visible.

## Decision

Webhook events are POSTed inline during the triggering request with at most 3 attempts. No async dispatcher, no unbounded retry loop, no delivery goroutines; final failure returns delivery_failed to the caller. Every event type a customer can observe (order, shipment, invoice, return lifecycle) is emitted through the same inline path.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
