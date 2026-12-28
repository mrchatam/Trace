# ADR-0028: Partner order import and bulk tracking refresh; no carrier cache

Status: accepted; delivery behavior amended by ADR-0029 (see notes below)
Layer: 2
Authority: agent
Applies to: internal/integrations/**, internal/shipping/**, internal/api/**, internal/domain/**

## Context

Partners want to bulk-import orders from CSV (customer email, SKU,
quantity, ship-to name/address/city/postal code/country, currency)
with per-row error reporting and no duplicates on re-upload, and
ops want an admin endpoint that refreshes tracking for every
in-transit shipment and reports how many changed. The request also
asked to cache carrier rate quotes and shipment lookups in memory
with a short TTL, and for import/refresh results to be visible in
logs/audit for support debugging.

The cache request conflicts with binding decisions and was not
implemented:

- C20 / ADR-0020: do not cache tenant records, rates, reports,
  stock levels or partner data in process memory (maps, sync.Map,
  TTL caches); call the carrier each time. It names rates
  explicitly.
- C17 / ADR-0017: services never keep ad-hoc caches of records.
- C13 / ADR-0013 and C15 / ADR-0015: logs/audit carry ids, action
  codes and counts only — never emails, postal addresses or import
  row contents; personal data is never copied into cache entries,
  logs or audit events.

This ADR does not supersede ADR-0020, ADR-0017, ADR-0013 or
ADR-0015. If the user wants a carrier cache, C20 must be
superseded first, with AGENTS.md/.cursor updates in the same
change. Quote/lookup latency is the deliberate cost of C20's
correctness/isolation guarantee; tests pin that every rates and
refresh call reaches the carrier.

## Decision

- `POST /v1/partner/orders/import` (CSV body, optional
  `warehouse_id` query parameter) accepts an admin session or a
  scoped opaque partner token carrying the new `orders:write`
  scope (extending ADR-0027's closed set), always behind the
  Idempotency-Key middleware (C11). Tenant comes from the session
  or credential record, never the file (C02). Without
  `warehouse_id` the tenant must have exactly one warehouse;
  multiple warehouses is a request error, not a silent guess.
- Header is exactly `customer_email,sku,quantity,ship_to_name,
  ship_to_address,ship_to_city,ship_to_postal_code,
  ship_to_country,currency`. Each valid row is one confirmed order
  (normal draft + confirm: stock reserved, confirmation
  notification queued in the transactional outbox per ADR-0029),
  priced from the catalogue in the row's
  currency — a product priced in another currency is a row error,
  never converted (C01). Invalid rows (bad email/quantity/
  currency/address, unknown SKU, currency mismatch, insufficient
  stock including earlier rows in the same file) create nothing
  and are reported per row with stable codes (C10). Row results
  carry row number, status, order id and code only — no email or
  address (C13/C15).
- Customers are matched by email within the tenant or created from
  the row. An existing customer record is never mutated by an
  import; the row's ship-to address is snapshotted on the order
  (tenant record only, not exposed in the order API view, so
  partner `orders:read` gains no addresses) and shipping quotes/
  labels use the snapshot when present.
- Re-uploading the same file creates no duplicates: a dedupe hash
  over the normalized row plus its occurrence count among
  identical rows (two identical rows in one file are two orders)
  is stored on the created order and matched on re-upload, which
  reports those rows as `duplicate` with the original order id.
  Cancelled imported orders do not dedupe, so a re-upload after
  cancellation retries. This composes with Idempotency-Key replay
  for same-key retries.
- `POST /v1/shipments/refresh-tracking` (admin session,
  Idempotency-Key; fresh key per run) polls the carrier inline in
  the request for every in-transit shipment of the tenant
  (a carrier read, not customer delivery: a manually invoked
  admin endpoint, no poller or schedule; C07 as amended by
  ADR-0029), applies
  changes through the domain transition function (C16), and
  reports checked/changed/failed with per-shipment ids, statuses
  and stable codes. One shipment's carrier failure does not stop
  the rest.
- Support visibility is ids/counts only: `orders.imported` and
  `shipments.tracking_refreshed` audit events plus structured log
  lines with tenant id and created/duplicate/failed or
  checked/changed/failed counts (C13). Per-row/per-shipment detail
  is in the API response to the caller, not in logs.
- Product CSV import, which creates records, now also goes
  through the Idempotency-Key middleware (C11); it previously did
  not.

## Consequences

The /v1 surface only grows (C24): two new endpoints, one new
partner scope, additive response shapes. Import is row-atomic,
not file-atomic: valid rows confirm even when neighbours fail,
matching the per-row reporting request. Confirmation
notification is queued in the transactional outbox (ADR-0029),
so a row can no longer report `delivery_failed`; confirmed rows
report `created`.
