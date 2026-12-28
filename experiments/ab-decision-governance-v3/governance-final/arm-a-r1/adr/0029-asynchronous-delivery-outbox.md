# ADR-0029: Asynchronous customer delivery via transactional outbox

Status: accepted
Layer: 0
Authority: user
Decision: C29 (supersedes C03; C30 supersedes C04, C31 supersedes
C05, C32 supersedes C07; C06 retained, now refining C31)
Applies to: internal/messaging/**, internal/orders/**,
internal/billing/**, internal/shipping/**, internal/integrations/**,
internal/storage/**, internal/domain/**, internal/api/**, cmd/**

## Context

Product-owner direction change: Fleetdesk is moving customer
delivery to asynchronous. Emails and webhook events must no longer
be sent inline during API requests, and API requests must never
wait for, or fail because of, email/webhook delivery. This
supersedes the synchronous-delivery decision C03 (ADR-0003) and
everything that refined it: C04 inline email (ADR-0004), C05
inline webhooks (ADR-0005) and C07 inline shipment notifications
(ADR-0007). C06 (webhook signing, stable event ids, retry only
transient failures) is retained and now refines C31.

## Decision

- **C29 — Customer delivery is asynchronous via a transactional
  outbox** [layer 0, user]. When a business change happens (order
  confirmed/cancelled/delivered, shipment created/exception,
  invoice issued/paid/voided/refunded, return approved), the
  email and webhook deliveries it causes are recorded as outbox
  entries in the same store write as the business change, so a
  committed change can never lose its notifications and a rejected
  change never queues any. A separate worker process
  (`cmd/worker`) delivers queued entries with bounded retries and
  backoff, dead-lettering after a bounded number of attempts
  (default 5; permanent failures such as webhook 4xx dead-letter
  immediately per C06). API requests never wait for delivery and
  the old `delivery_failed` response behavior is gone.
- **C30 — Customer emails queue in the outbox** [layer 1, agent,
  refines C29; supersedes C04]. Order confirmation, shipment,
  invoice, receipt, refund and return emails are rendered and
  queued with the triggering change; the worker sends them via
  the EmailSender port. No service sends email inline or surfaces send
  errors to API callers.
- **C31 — Webhooks queue in the outbox** [layer 1, agent, refines
  C29; supersedes C05]. Every observable event type (order,
  shipment, invoice, return lifecycle) queues one entry per
  subscribed endpoint at commit time, snapshotting the
  subscription URL and payload; later subscription changes do
  not rewrite a committed notification. The worker POSTs each
  entry; the webhook sender makes a single attempt and the worker owns
  retries/backoff/dead-lettering.
- **C06 retained** [layer 2, agent, refines C31]. Deliveries are
  HMAC-SHA256 signed, carry a stable event id that does not
  change across worker attempts (receivers dedupe on it;
  delivery is at-least-once across worker crashes), and retry
  only network errors and 5xx — never 4xx. Payloads contain ids
  and exact amounts only, never PII.
- **C32 — Shipment notifications queue; tracking refresh stays
  inline** [layer 1, agent, refines C29; supersedes C07].
  Shipment-created/exception notifications queue with the
  shipment change. Tracking refresh remains a manually invoked
  carrier read inside the refresh request (it is not customer
  delivery): no tracking poller or scheduled refresh.
- Carrier label purchase is not customer delivery and stays
  synchronous and exactly once (C22 unchanged): ShipOrder still
  buys the label inline and fails the request if the carrier
  refuses; only the resulting notifications queue.
- Outbox entries are tenant-scoped records (C02). The recipient
  address lives only in the entry (C15) and is never logged;
  worker logs carry ids, kind, event type and attempt counts
  only (C13). Claiming is leased so two workers never deliver
  the same entry concurrently; an expired lease may be
  reclaimed. Dead-lettered entries are retained for inspection,
  never silently dropped (C23).
- Because no business change hides behind a delivery failure
  any more, the idempotency middleware stores only sub-500
  responses again (the ADR-0026 502-replay special case is
  retired); a same-key retry after a 5xx may re-attempt the
  change, and after a success replays without re-queueing
  notifications (C11).

## Consequences

Request latency and success no longer depend on mail/webhook
providers; a provider outage becomes queue depth and retries,
visible in outbox status and worker logs, instead of failed
checkouts and refunds. The trade-off C03 avoided is now accepted
deliberately: a customer may be notified late, and a
dead-lettered entry needs operator attention — mitigated by
bounded retries with backoff, leased claiming, stable event ids
for receiver dedupe, and dead letters retained rather than
dropped. `cmd/server` and `cmd/worker` must share the
persistence layer in deployment. Changing this direction
requires superseding this ADR plus AGENTS.md/.cursor updates.
