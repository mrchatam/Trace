# ADR-0025: Discount codes and promotions

Status: accepted
Layer: 2
Authority: agent
Applies to: internal/orders/**, internal/billing/**, internal/api/**, internal/domain/**, internal/storage/**

## Context

Admins need discount codes (percentage or fixed, optional minimum
order total, expiry, max redemptions, currency); checkout applies at
most one code to a draft order; confirming records the redemption and
cancelling releases it; invoices from discounted orders must charge
the discounted amount with VAT on the discounted amount. Fractional
percentages such as 12.5% are common.

## Decision

- Percentages are integer basis points (12.5% = 1250), accepted as
  `percent_basis_points` or as an exact decimal string `percent`
  parsed without floating point (C01). Discount amounts round
  half-to-even; fixed discounts are capped at the order total.
- Codes are tenant-scoped and case-insensitive (stored upper-cased,
  unique per tenant); another tenant's code is indistinguishable from
  a missing one (C02). Rejections carry stable problem codes:
  `discount_code_not_found`, `discount_expired`,
  `discount_exhausted`, `discount_currency_mismatch`,
  `discount_below_minimum` (C10). Wrong currency is rejected, never
  converted (C01).
- Applying a code to a draft order consumes nothing and may replace a
  previously applied code. Confirming revalidates expiry, minimum,
  currency and remaining redemptions, then records the redemption;
  an expired/exhausted code blocks confirmation, leaves the order
  draft, and can be removed. Redemptions are append-only entries;
  cancelling appends a compensating released entry, and the active
  count is derived by summing entries (C09). The cap is checked
  atomically in storage so concurrent confirmations cannot jointly
  exceed max redemptions.
- The minimum order total compares against the pre-discount order
  total. The discount applies to the goods total; invoice shipping is
  added after, and VAT is computed on lines + shipping − discount.
  Invoices snapshot the order's code and discount amount.
- Expiry uses the injected UTC clock (C12): `expires_at` is an
  instant; `expiry_date` runs to the end of that UTC day.
- API changes are additive (C24): order views gain `subtotal`,
  `discount_code`, `discount_code_id`, `discount_amount` and
  `discounted_total` while `total` keeps its pre-discount meaning;
  invoice views gain `gross_subtotal`, discount fields, `subtotal`,
  `vat_basis_points` and `vat_amount`. Create/apply/remove are
  mutating endpoints behind Idempotency-Key (C11); the admin list is
  cursor-paginated (C14).

## Consequences

Checkout, confirmation email/webhook and invoice totals all derive
from the same discount snapshot, so the charged total matches what
the customer saw. An abandoned draft never consumes a redemption.
