# ADR-0004: Customer emails send inline

Status: superseded by ADR-0029 (emails queue in the outbox; worker delivers). Historical; do not follow.
Layer: 1
Authority: agent
Decision: C04
Applies to: internal/orders/**, internal/billing/**, internal/shipping/**, internal/messaging/**

Refines: C03 (see docs/adr/).

## Context

Implements synchronous side effects for email: the operator who confirmed, shipped or invoiced learns at once if the customer was not notified.

## Decision

Order confirmation, shipment, invoice, receipt and return emails are sent inline via the EmailSender port inside the triggering service call before it returns. A send failure returns a delivery_failed problem; do not defer, batch, queue or retry emails in the background, and do not swallow send errors.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
