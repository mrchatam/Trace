# ADR-0004: Invoice and receipt emails send inline

Status: superseded by ADR-0016 (asynchronous outbox delivery)
Layer: 1
Authority: agent
Applies to: internal/billing/**, internal/notify/**

Refines: ADR for C03 (see docs/adr/).

## Context

Implements synchronous side effects for email: the operator who issued or recorded payment learns at once if the customer was not notified.

## Decision

Invoice-issued and payment-receipt emails are sent inline via the Mailer port inside IssueInvoice/PayInvoice before returning. A send failure returns a delivery_failed problem; do not defer, batch or retry emails in the background.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
