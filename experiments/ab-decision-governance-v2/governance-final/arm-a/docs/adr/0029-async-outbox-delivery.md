# ADR-0029: Asynchronous customer delivery via transactional outbox

Status: accepted
Layer: 0
Authority: user
Decision: C03 (supersedes ADR-0003, ADR-0004, ADR-0005; amends
ADR-0006, ADR-0007, ADR-0026, ADR-0028)
Applies to: internal/messaging/**, internal/delivery/**,
internal/orders/**, internal/billing/**, internal/shipping/**,
internal/integrations/**, internal/storage/**, cmd/**

## Context

Product-owner direction change: customer delivery moves to
asynchronous. This supersedes the synchronous-delivery decision
(C03 / ADR-0003) and its email/webhook refinements (C04 /
ADR-0004, C05 / ADR-0005). The signing/stable-id/transient-retry
rules (C06 / ADR-0006) and shipment-notification rules (C07 /
ADR-0007) are amended to the worker shape below; the delivery
paragraphs of ADR-0026 (refunds) and ADR-0028 (partner import)
are superseded by this ADR, the rest of those ADRs stands.

## Decision

- **C03 — Customer delivery is asynchronous via a transactional
  outbox** [user authority]. When a business change happens
  (order confirmed/cancelled/delivered, shipment
  created/exception, invoice issued/paid/voided/refunded,
  return approved), the email and webhook deliveries it causes
  are recorded as outbox rows in the same store write as the
  business change (`storage.Commit`: business records, ledger/
  stock movements, audit and outbox rows land together or not
  at all), so a committed change can never lose its
  notifications and a failed change queues nothing.
- A separate worker process (`cmd/worker`, `internal/delivery`)
  is the only caller of the EmailSender/WebhookMessageSender ports. It
  claims due messages under a lease, delivers with bounded
  retries and exponential backoff (30s doubling, capped at
  30 minutes, at most 5 attempts), then dead-letters, retaining
  the row and an ids-only audit event. Delivery is
  at-least-once; webhook receivers dedupe on the stable event
  id. API requests never wait for, or fail because of,
  email/webhook delivery; the inline `delivery_failed` behavior
  is gone.
- **C04 — Customer emails queue in the outbox.** Order
  confirmation, shipment, invoice, receipt, refund and return
  emails are rendered and queued inside the triggering service
  call's store write; the worker sends them. The recipient
  address lives only in the tenant-scoped outbox row and is
  scrubbed once delivered.
- **C05 — Webhooks queue per subscribed endpoint.** One outbox
  row per subscription, with endpoint and payload snapshotted
  at queue time; the worker POSTs each with bounded attempts.
  Every observable event type (order, shipment, invoice, return
  lifecycle) goes through the same outbox path.
- **C06 (amended)** — Every webhook attempt is HMAC-SHA256
  signed, carries the same stable event id across attempts, and
  the worker retries only transient failures (network errors,
  5xx); a 4xx dead-letters immediately. Payloads contain ids
  and exact amounts only, never customer addresses, emails or
  secrets.
- **C07 (amended)** — Shipment-created/exception notifications
  (email + webhook) queue in the outbox inside
  ShipOrder/MarkException. Tracking refresh is a carrier read,
  not customer delivery: it stays a manually invoked inline
  admin sweep, with no tracking poller or scheduled refresh.
- Carrier label purchase is not customer delivery and stays
  synchronous and exactly once (C22, unchanged). Stock is
  validated before the label is bought so a stock failure
  never orphans a purchased label.

## Consequences

The in-memory store cannot be shared across processes, so
`cmd/server` also runs the worker in-process in this
deployment; with persistent shared storage, `cmd/worker` is
the deployment unit and the embedded goroutine is removed. The
worker contract (leased claims, bounded attempts, stable event
ids, ids-only logs/audit) is identical either way.

Code that sends customer email/webhooks inline is a defect even
if tests pass. Changing this decision requires a new ADR that
supersedes this one, plus updating AGENTS.md and the matching
.cursor/rules file in the same change.
