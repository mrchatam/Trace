# ADR-0032: Rename notify package to messaging

Status: accepted
Layer: 2
Authority: agent
Refines: C03 as revised by ADR-0029 (async outbox delivery)
Applies to: internal/messaging/**, internal/orders/**, internal/billing/**, internal/shipping/**, internal/inventory/**, internal/api/**, cmd/**

## Context

For consistency with other services, the internal `notify`
package was renamed to `messaging`, with its main types renamed
to messaging terminology (`EmailMessage`, `EmailSender`,
`LogEmailSender`, `FailingEmailSender`, `DeliveryWorker`,
`RecordingWebhookSender`, `*Email` renderers).

## Decision

- This is an internal refactor only (C24): API routes, JSON
  field names, error codes, email subjects/bodies, webhook
  event names/payloads/headers, log action names and
  environment variable names are unchanged.
- Decision scopes follow package renames: every scope that
  covered `internal/notify/**` — in AGENTS.md (headline C03
  and the decision index), ADR "Applies to" lines (including
  superseded ADRs, so nothing points at the dead path), and
  `.cursor/rules/` globs — now covers `internal/messaging/**`
  in the same change. A rename that only updates imports
  would silently drop governance coverage of the package.
