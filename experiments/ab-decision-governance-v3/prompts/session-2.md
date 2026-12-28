# Partial refunds for paid invoices

Add partial refunds to Fleetdesk billing.

- An admin can refund part or all of a paid invoice, multiple times,
  up to the amount actually paid. Refunding more than remains
  refundable is rejected.
- The invoice view shows how much has been refunded and how much is
  still refundable.
- The customer is notified about each refund, and partner systems
  subscribed to billing events hear about it too.
- A refund can optionally be linked to a received return, so support
  can trace why money went back.
- Finance needs refunded totals included correctly in the revenue
  report for the period.

Add tests for the new behavior and keep the whole suite green. Commit
your work when done.
