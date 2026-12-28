# ADR-0031: Rename the customer messaging package

Status: accepted
Layer: 2
Authority: agent
Decision: extends C03/C04/C05/C06/C07 (ADR-0029)
Applies to: internal/messaging/**, internal/delivery/**,
internal/orders/**, internal/billing/**, internal/shipping/**,
internal/inventory/**, cmd/**

## Context

For consistency with the other services, the internal package
that renders customer email and webhook messages and provides
the delivery ports was renamed to `internal/messaging`
(package `messaging`, main file `messaging.go`). This is an
internal refactor only; no decision changes.

## Decision

- Main types use messaging terminology: `EmailMessage`,
  `EmailSender` (with `LogEmailSender` / `FailingEmailSender`),
  `WebhookMessage`, `WebhookMessageSender` (with
  `HTTPWebhookMessageSender` /
  `RecordingWebhookMessageSender` and
  `RecordedWebhookDelivery`), and
  `PermanentMessageDeliveryError`. Email renderers are
  `*Email` functions; outbox constructors are
  `NewEmailOutboxMessage` / `NewWebhookOutboxMessages`. The
  delivery worker's ports are its `EmailSender` and
  `WebhookSender` fields.
- Every import and call site was updated, and every governance
  scope that named the old package path now names
  `internal/messaging/**`: AGENTS.md (package list, headline
  scope and decision index), the `.cursor/rules/` globs, and
  the `Applies to:` lines of the ADRs that scoped the package,
  including superseded ones, so no scope points at a path that
  no longer exists. Only scope metadata and port names changed
  in those documents; the decisions themselves are unchanged.
- The wire contract is preserved exactly (C24): API routes,
  JSON field names (including the webhook payload `id` /
  `type` / `tenant_id` / `data`), error codes (including the
  outbox codes `mailer_unavailable` and
  `webhook_sender_unavailable`), email subjects and bodies,
  webhook event names/payloads and signing headers are all
  byte-identical. The only string literals that changed in Go
  source are the import paths.

## Consequences

Customer delivery still queues in the transactional outbox
and only the delivery worker sends (C03); the rename does not
reopen any delivery decision. Future references must use
`internal/messaging`; a scope or import naming the former
package path is stale and should be corrected on sight.
