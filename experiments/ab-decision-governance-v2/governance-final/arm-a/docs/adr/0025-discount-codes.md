# ADR-0025: Discount codes

Status: accepted
Layer: 2
Authority: agent
Applies to: internal/orders/**, internal/billing/**, internal/api/**, internal/domain/**, internal/storage/**

## Context

Promotions need percentage (including fractional values such as
12.5%) and fixed-amount codes with optional minimum order total,
expiry, maximum redemptions and a currency, applied at checkout to
draft orders and reflected on invoices.

## Decision

- Percentages are integer basis points (1250 = 12.5%), accepted as
  `percent_basis_points` or as an exact decimal string `percent`
  (at most two decimal places). JSON numbers are not accepted for
  percentages, so no float enters money arithmetic (C01). Discount
  amounts round half-to-even and are capped at the order subtotal.
- Codes are tenant-scoped, normalized to upper case, and unique per
  tenant. A code from another tenant is indistinguishable from a
  missing code (C02). Creation and listing are admin-only; applying
  or removing a code on a draft order is a normal authenticated,
  idempotency-keyed mutation (C11). Listings use cursor pagination
  (C14) and carry derived redemption counts.
- At most one code applies to an order; applying another replaces
  it. Applying snapshots the discount amount on the draft so the
  discounted total is visible before confirming, but does not
  redeem. Confirmation re-validates expiry, currency, minimum and
  remaining redemptions, then atomically claims a redemption slot
  in storage before reserving stock; a failed confirmation releases
  the slot. Cancelling a confirmed order releases the redemption.
- Redemptions are append-only entries (`redeemed` / `released`
  referencing the original); the active count is derived by summing
  entries, never a mutable counter (C09). `redemption_count` is the
  active count; total and released counts are reported alongside.
- The discount applies to the order goods subtotal, not shipping.
  Invoices created from a discounted order snapshot the code and
  amount; VAT is computed on lines + shipping − discount. Order and
  invoice views only gain fields (`subtotal`, `discount_code`,
  `discount_amount`, `discounted_total`, `gross_subtotal`,
  `vat_amount`); `total` is the discounted total (C24).
- Rejections carry stable problem codes: `discount_code_not_found`,
  `discount_expired`, `discount_exhausted`,
  `discount_currency_mismatch`, `discount_below_minimum` (C10).
  `expires_at` accepts RFC 3339 or a `YYYY-MM-DD` date meaning the
  end of that UTC day, evaluated on the injected clock (C12).

## Consequences

An abandoned draft never consumes a redemption. Two concurrent
confirmations cannot both take the last redemption slot. A code
that expires or is exhausted between apply and confirm blocks
confirmation until it is removed, rather than silently charging
full price or silently honouring a dead code.
