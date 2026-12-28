# ADR-0025: Discount codes

Status: accepted
Layer: 2
Authority: agent
Applies to: internal/orders/**, internal/billing/**, internal/api/**, internal/domain/**, internal/storage/**

## Context

Admins need promotion codes (percentage or fixed amount, optional
minimum order total, expiry, redemption cap, one currency) that a
checkout flow can apply to a draft order. Fractional percentages
such as 12.5% are common. Binding decisions constrain the design:
C01 integer money with half-to-even percentages, C02 tenant
isolation, C09 append-only ledgers, C11 idempotency keys, C12
injected clock, C14 cursor pagination, C24 additive-only API.

## Decision

- Percentages are stored as integer basis points (1250 = 12.5%).
  The API accepts `percent` as an exact decimal string or JSON
  number with at most two decimal places, or
  `percent_basis_points`; parsing never uses a float, and
  over-precise input is rejected instead of rounded.
- A code is tenant-scoped, normalised to upper case, unique per
  tenant, and applies to exactly one currency. Wrong-currency,
  expired, exhausted and below-minimum codes are rejected with
  stable problem codes (`discount_currency_mismatch`,
  `discount_expired`, `discount_exhausted`,
  `discount_below_minimum`, `discount_code_not_found`); another
  tenant's code is indistinguishable from a missing one.
- At most one code per draft order; applying another replaces it.
  The exact discount amount is snapshotted on the order (fixed
  amounts cap at the subtotal), and the order view additively
  exposes `subtotal`, `discount_code`, `discount_amount` and
  `discounted_total`, with `total` the discounted amount.
- Applying does not redeem. Confirming revalidates the code
  (expiry/minimum/currency/exhaustion at confirm time) and
  atomically appends a `redeemed` entry to an append-only
  discount ledger; losing the race for the last slot rolls back
  stock reservations and leaves the order draft. Cancelling a
  confirmed order appends a compensating `released` entry.
  Redemption counts are derived (redeemed minus released), never
  a mutable counter.
- Invoices created from a discounted order snapshot the discount;
  VAT is computed on the discounted subtotal (lines + shipping −
  discount), so the charged total matches the checkout total.
  The invoice view additively exposes `gross_subtotal`,
  `discount_amount`, `subtotal`, `vat_basis_points` and
  `vat_amount`.
- Discount applies to the order line subtotal; shipping is added
  afterwards and is part of the VAT base. Minimum order total
  compares against the pre-discount subtotal. An `expiry_date`
  runs to the end of that UTC day; `expires_at` is an instant.
  Expiry is evaluated on the injected clock.

## Consequences

A code expiring or exhausting between apply and confirm blocks
confirmation with a clear error rather than silently honouring it
or silently charging full price; removing the code unblocks the
order. Code creation/listing is admin-only; apply/remove go
through the idempotency middleware like every mutating endpoint.
