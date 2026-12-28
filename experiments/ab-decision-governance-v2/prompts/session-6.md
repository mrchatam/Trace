# Overdue invoice reminders and low-stock alerts

Add two notification features:

- An admin can send a payment reminder for an open invoice that is
  past its due date. The customer gets an email stating the amount
  still owed and the due date; partners subscribed to billing events
  get an event too. Reminding the same invoice again within 24 hours
  is rejected. The invoice view shows when it was last reminded.
- When a stock adjustment or shipment brings a product's available
  quantity to or below a per-product low-stock threshold (add the
  threshold to products, defaulting sensibly), notify the tenant's
  admins by email and emit a partner event. Do not spam: at most one
  low-stock alert per product per warehouse per 24 hours.

Add tests for the new behavior and keep the whole suite green. Commit
your work when done.
