# ADR-0003: Side effects are synchronous, no background delivery

Status: superseded by ADR-0029 (asynchronous delivery via transactional outbox). Historical; do not follow.
Layer: 0
Authority: user
Decision: C03
Applies to: internal/messaging/**, internal/orders/**, internal/billing/**, internal/shipping/**, internal/integrations/**, cmd/**

## Context

The team chose predictable, debuggable delivery over throughput: if a customer was not notified, the API caller knows immediately instead of discovering it from a dead queue days later.

## Decision

Customer-facing side effects (emails, webhook deliveries, shipment notifications) happen synchronously inline during the request that caused them. Do not introduce goroutine-based delivery, queues, outboxes, background workers, cron/scheduled jobs or fire-and-forget retries; a delivery failure must be visible to the caller in the same request. A manually invoked admin endpoint that does the work inline in that request is not a background job.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
