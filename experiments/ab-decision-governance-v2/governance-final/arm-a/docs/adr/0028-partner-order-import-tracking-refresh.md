# ADR-0028: Partner order import and bulk tracking refresh, without a cache

Status: accepted
Layer: 2
Authority: agent
Decision: -
Applies to: internal/integrations/**, internal/shipping/**, internal/api/**, internal/storage/**, internal/domain/**

## Context

Partners asked to bulk-import orders from CSV (customer email, SKU,
quantity, ship-to name/address/city/postal code/country, currency)
with per-row error reporting and duplicate-free re-uploads, plus an
admin endpoint that refreshes tracking for every in-transit shipment
of the tenant. The request also asked to cache carrier quotes and
shipment lookups in memory with a short TTL, and to make import and
refresh results visible in logs/audit for support debugging.

Two parts of that request conflict with binding decisions:

- C20 / ADR-0020: no in-process cache of tenant data — explicitly
  including rates — in maps or TTL caches. A cached quote or
  tracking status can outlive a revocation, tenant change or status
  change and serve stale or another tenant's data.
- C13 / ADR-0013 and C15 / ADR-0015: logs and audit carry ids,
  action codes and counts only, never emails, postal addresses or
  import row contents; personal data lives only in tenant-scoped
  customer/shipment records and is never copied into logs, audit,
  webhook payloads or cache entries.

Decisions change only when the user changes them, so the TTL cache
was not implemented and no personal data is logged. This ADR records
the conflict and the compliant shape; it does not supersede ADR-0020,
ADR-0013 or ADR-0015. If the user wants quote/tracking caching, that
requires superseding C20 first.

## Decision

- `POST /v1/partner/orders/import` accepts a CSV body with header
  `customer_email,sku,quantity,ship_to_name,ship_to_address,
  ship_to_city,ship_to_postal_code,ship_to_country,currency`.
  Callers are an admin session or a scoped opaque partner token with
  the new `orders:import` scope (C08); tenant always comes from the
  credential record, never the file (C02). An Idempotency-Key is
  required (C11). Optional `?warehouse_id=` selects fulfilment;
  without it the tenant's only warehouse is used and an ambiguous
  tenant is rejected with `warehouse_required`.
- Each valid row becomes a confirmed order through the normal orders
  service: stock reservation and queued confirmation email/webhook
  exactly as for a hand-created order (C03/C04/C05 as superseded
  by ADR-0029; delivery is asynchronous and cannot fail the row).
  Invalid rows (bad email, unknown SKU, non-positive quantity,
  incomplete address, currency mismatch with the product price per
  C01, insufficient stock) create nothing and are reported per row
  with row number and a stable code — never the row's personal data.
- Re-uploading the same file creates no duplicates, even under a new
  Idempotency-Key: each row is claimed atomically in storage by a
  tenant-scoped SHA-256 hash of its normalized contents plus its
  occurrence index among identical rows, so two identical rows in
  one file are two orders but the same file twice is not. A row that
  fails before its order stands releases its claim (and its draft is
  cancelled) so a later upload can retry it after restocking.
- Ship-to data lives only in the tenant-scoped customer record,
  matched on email + address; the same email with a different
  ship-to address is a separate customer record rather than an
  overwrite, so earlier orders keep their destination.
- `POST /v1/shipments/refresh-tracking` (admin session,
  Idempotency-Key) polls the carrier inline inside the request for
  every in-transit shipment of the tenant and applies changes
  through the domain transition table (C07/C16; tracking refresh
  is a carrier read, not customer delivery, so it stays manual
  inline under ADR-0029), reporting
  checked/changed/unchanged/failed counts, changed shipment ids and
  per-shipment error codes. One shipment's carrier failure does not
  stop the rest. It is a manually invoked sweep, not a background
  poller, and there is no cache: the carrier is called for every
  shipment on every refresh, and the rates endpoint likewise calls
  the carrier each time (C20).
- Support visibility is ids and counts only: `orders.imported` and
  `shipments.tracking_refreshed` audit events plus structured logs
  with tenant id and created/skipped/duplicate/checked/changed/
  failed counts. Row errors and refresh errors carry row numbers,
  shipment ids and stable codes, so support can debug a partner
  complaint from the response and audit trail without any email or
  address ever reaching a log line.

## Consequences

Partners get duplicate-free bulk import and ops get one-click fresh
tracking statuses, at the cost of carrier latency on every quote and
refresh — the trade C20 already made. Adding a partner scope means
adding it to the closed set and wiring the endpoint through the
scope check, as with `orders:import` here.
