# ADR-0028: Partner order import and bulk tracking refresh, no carrier cache

Status: accepted
Layer: 2
Authority: agent
Decision: C28 (new)
Applies to: internal/integrations/**, internal/shipping/**, internal/api/**, internal/domain/**

Refines: C02, C11, C13, C15, C20, C29, C32 (see docs/adr/).

## Context

Partners bulk-import orders from CSV and ops want a manually
invoked tracking refresh for every in-transit shipment. The
request also asked to cache carrier rate quotes and shipment
lookups in memory with a short TTL, and to make import/refresh
results visible in logs/audit for support.

Two parts of that request conflict with binding decisions and
were not implemented as asked:

- **No in-process cache (C20 / ADR-0020).** Rates and shipment
  lookups are tenant data; C20 forbids caching them in process
  memory (maps, TTL caches) however slow the carrier is, because
  a cache that outlives a revocation or ledger append is an
  isolation bug. Quote and tracking calls go to the carrier on
  every request. Changing this requires superseding ADR-0020.
- **Logs/audit carry ids and counts only (C13, C15).** Import
  row errors and refresh results are returned to the caller per
  row/shipment with stable codes; audit events and log lines
  record only the action, tenant id and created/duplicate/failed
  or checked/changed/failed counts — never emails, addresses,
  row contents or tracking payloads.

## Decision

- `POST /v1/partner/orders/import` (optional `?warehouse_id=`,
  required when the tenant has other than exactly one warehouse)
  accepts CSV with header `customer_email,sku,quantity,
  ship_to_name,ship_to_address,ship_to_city,ship_to_postal_code,
  ship_to_country,currency` plus optional `external_ref`. A
  session caller must be admin; a partner credential must carry
  the new `orders:write` scope. Tenant comes from the session or
  credential record, never the file (C02) — a tenant column is
  rejected. The endpoint requires an Idempotency-Key like every
  mutating endpoint (C11).
- Valid rows become confirmed orders through the normal order
  lifecycle: customer matched by email within the tenant or
  created from the row, per-order ship-to stored on the order
  (an existing customer's address is not mutated), stock
  reserved, confirmation email/webhook queued in the outbox (C29, ADR-0029; originally sent inline). A row
  whose currency differs from the product price currency fails
  with `currency_mismatch`; nothing is converted (C01). Invalid
  rows create nothing and are reported per row with a stable
  code; a confirm failure (e.g. insufficient stock) soft-deletes
  the draft so a corrected re-upload can retry (C23).
- Re-uploading the same file creates no duplicates: each created
  order stores a SHA-256 fingerprint of its normalized row (hash
  only, no copied personal data, C15), and a row with an existing
  fingerprint is reported `duplicate`. Consequence: a genuinely
  identical repeat order needs a distinct `external_ref`, which
  is part of the fingerprint.
- `POST /v1/shipments/refresh-tracking` (admin, Idempotency-Key)
  refreshes every in-transit shipment of the tenant inline in
  that request (C32 — tracking refresh stays a manually invoked
  carrier read, no poller or scheduled job), applies
  status changes only through the domain transition function
  (C16), continues past individual carrier failures, and reports
  checked/changed/unchanged/failed counts with per-shipment ids
  and statuses.

## Consequences

Carrier latency stays visible on rates and refresh; that is the
accepted C20 trade-off. Support debugs partner complaints from
the per-row result returned to the importer plus audit counts,
not from PII in logs. Changing the cache or logging stance
requires superseding ADR-0020 / ADR-0013 first.
