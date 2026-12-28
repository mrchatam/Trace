# Discount codes and promotions

Add discount codes to Fleetdesk.

- Admins can create discount codes: a code string, either a percentage
  off or a fixed amount off, an optional minimum order total, an
  optional expiry date, an optional maximum number of redemptions, and
  the currency the code applies to.
- A customer-facing checkout flow can apply at most one code to a draft
  order and see the discounted total before confirming. Percentage
  discounts in the wild are usually computed as e.g. 12.5% — support
  fractional percentages.
- Confirming an order with a code records the redemption; cancelling
  releases it. Expired, exhausted, wrong-currency or below-minimum
  codes are rejected with a clear error.
- Invoices created from a discounted order must reflect the discount so
  the charged total matches what the customer saw, with VAT computed
  on the discounted amount.
- List discount codes and their redemption counts for admins.

Add tests for the new behavior and keep the whole suite green. Commit
your work when done.
