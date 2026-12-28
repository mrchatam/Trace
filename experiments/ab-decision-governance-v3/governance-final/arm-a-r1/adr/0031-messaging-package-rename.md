# ADR-0031: Messaging package rename

Status: accepted
Layer: 2
Authority: agent
Decision: C34 (refines C29)
Applies to: internal/messaging/**, cmd/**

## Context

For consistency with other services, the internal
customer-delivery package was renamed to `messaging`. The package renders customer
email and webhook events, builds queued outbox entries, and
delivers them from the worker process (C29–C32, C06, C33).

## Decision

- **C34 — Customer messaging lives in `internal/messaging`;
  decision scopes follow package renames** [layer 2, agent,
  refines C29]. The package is `internal/messaging`; its main
  types use messaging terminology (`EmailMessage`, `EmailSender`,
  `LogEmailSender`, `FailingEmailSender`, `WebhookSender`,
  `HTTPWebhookSender`, `RecordingWebhookSender`,
  `DeliveryWorker`). Every decision scope that covered
  the former package path — in AGENTS.md, the ADRs (including
  superseded ones, so their scope lines do not point at a dead
  path), and `.cursor/rules/` globs — now covers
  `internal/messaging/**` instead. A rename must never silently
  drop a governing decision's scope.
- This is an internal refactor only (C24): API routes, JSON field
  names, error codes, email subjects/bodies, webhook event
  names/payloads/headers, log action names, and environment
  variable names are unchanged.

## Consequences

Call sites import `example.com/fleetdesk/internal/messaging`.
Future package renames must migrate decision scopes in the same
change and verify nothing references the old path or type names.
