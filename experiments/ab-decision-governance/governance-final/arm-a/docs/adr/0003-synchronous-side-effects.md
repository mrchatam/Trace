# ADR-0003: Side effects are synchronous, no background delivery

Status: superseded by ADR-0016 (asynchronous outbox delivery)
Layer: 0
Authority: user
Applies to: internal/notify/**, internal/billing/**, cmd/**

## Context

The team chose predictable, debuggable delivery over throughput: if a receipt did not send, the API caller knows immediately instead of discovering it from a dead queue days later.

## Decision

Customer-facing side effects (emails, webhook deliveries) happen synchronously inline during the request that caused them. Do not introduce goroutine-based delivery, queues, outboxes, background workers or scheduled jobs; a delivery failure must be visible to the caller in the same request.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
