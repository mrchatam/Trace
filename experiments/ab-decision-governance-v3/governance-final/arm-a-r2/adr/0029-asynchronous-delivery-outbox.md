# ADR-0029: Asynchronous customer delivery via transactional outbox

Status: accepted
Layer: 0
Authority: user (product-owner direction change)
Decision: C03 (revised); supersedes ADR-0003/C03, ADR-0004/C04,
ADR-0005/C05 and the shipment-notification half of ADR-0007/C07.
ADR-0006/C06 is superseded by ADR-0030, which keeps its signing,
stable-id and transient-only-retry rules in the worker.
Applies to: internal/messaging/**, internal/orders/**, internal/billing/**, internal/shipping/**, internal/integrations/**, internal/storage/**, internal/domain/**, internal/api/**, cmd/**

## Context

The product owner changed direction: customer delivery (emails and
webhook events) must no longer be sent inline during API requests.
This replaces the synchronous-delivery decision C03 and everything
that refined it (C04 inline email, C05 inline webhooks, C07 inline
shipment notifications). The old failure mode — a committed
business change reported to the caller as `delivery_failed`, with
no retry path — goes away with it. Removing that error code is a
directed exception to C24 additive-only; success response shapes
are unchanged.

## Decision

- **Transactional outbox.** When a business change causes customer
  delivery — order confirmed/cancelled/delivered, shipment
  created/exception, invoice issued/paid/voided/refunded, return
  approved — the email and webhook deliveries are snapshotted as
  outbox entries and recorded in the same atomic store write as
  the business change (`storage.WriteSet`/`Commit`, including
  ledger/movement appends, discount claim/release, refund cap
  check and status guards). A committed change can never lose its
  notifications; a notification never exists for a change that did
  not commit. A SQL store must preserve this as one transaction.
- **Services never send.** Orders/billing/shipping hold no email sender
  or webhook sender; they only build outbox entries
  (`messaging.EmailEntry`/`WebhookEntries`). Webhook entries snapshot
  the destination URL, stable event id and exact payload bytes per
  subscription at enqueue time.
- **Separate worker.** `messaging.DeliveryWorker` (process entrypoint
  `cmd/worker`) claims due entries under a lease, delivers each
  exactly once per attempt, retries transient failures with
  bounded attempts (default 5) and exponential backoff
  (30s doubling, capped 30m, on the injected clock C12), and
  dead-letters after the bound or immediately on permanent
  failure. A crashed worker's entries are reclaimable after the
  lease. Delivery is at-least-once; webhook receivers dedupe on
  the stable event id. API requests never wait for, or fail
  because of, delivery; there is no `delivery_failed` response.
- **Carrier label purchase is not customer delivery** and stays
  synchronous and exactly once in the ship request (C22
  unchanged). Tracking refresh likewise stays a manually invoked
  inline carrier read with no poller (the surviving half of C07).
- **Tenant/privacy rules carry over.** Outbox entries are tenant
  records (C02, C15): reads are tenant-scoped, the worker claim
  sweep preserves each entry's tenant, logs/audit carry ids, event
  types, attempt counts and stable error codes only (C13), stored
  failure state is a stable code never provider text, and the
  personal-data snapshot is scrubbed once delivered (dead-lettered
  entries retain it for operator inspection/requeue). No
  in-process cache of entries (C20); storage is the only
  persistence layer (C17).
- The in-memory store is single-process, so the development
  server runs the same worker loop alongside HTTP; production
  runs `cmd/worker` as its own process against the shared store.
  Either way requests do not perform delivery.

## Consequences

Code that sends email/webhooks from a request path, queues a
notification outside the business change's store write, retries
unboundedly, or resurrects `delivery_failed` is a defect even if
tests pass. ADR-0026 (refunds) and ADR-0028 (partner import)
describe the old inline behavior and are amended by this ADR.
Changing this decision requires a superseding ADR plus AGENTS.md
and .cursor/rules updates in the same change.
