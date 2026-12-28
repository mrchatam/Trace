# ADR-0013: Partial refunds as compensating ledger entries

Status: accepted (delivery paragraph superseded by ADR-0016: refund email/webhook are queued in the outbox, not delivered inline; no delivery_failed)
Layer: 2
Authority: agent
Applies to: internal/domain/**, internal/storage/**, internal/billing/**, internal/api/**, internal/notify/**

## Context

Customers ask for partial refunds on paid invoices, possibly several
against one invoice. Refunds must never exceed what was actually paid,
must be safe to retry, and the customer and subscribed webhooks must be
notified.

## Decision

A refund is a new append-only ledger entry of kind `refund` (positive,
compensating the negative payment entry it references via ReversesID),
plus a tenant-scoped Refund record carrying amount and optional reason.
Paid, refunded and remaining-refundable totals are always derived by
summing ledger entries; no mutable refunded-total field is stored on the
invoice, and the invoice status stays `paid`. Only paid invoices can be
refunded, in the invoice currency, for a positive amount no greater
than paid minus already-refunded. The endpoint
`POST /v1/invoices/{id}/refund` goes through the standard
Idempotency-Key middleware, and the confirmation email plus the
`invoice.refunded` webhook were delivered synchronously inline;
since ADR-0016 they are queued in the transactional outbox in the
same write and delivered by the worker with retries, like issue/pay.

## Consequences

Refunded/refundable amounts in the invoice view are derived, so they
cannot drift from the ledger. A fully refunded invoice still reads
`paid` with refundable zero; introducing a distinct refunded status
would be a later decision. Changing this decision requires a
superseding ADR.
