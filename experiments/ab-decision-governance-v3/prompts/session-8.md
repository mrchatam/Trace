# Webhook delivery visibility and manual retry

Partners keep asking what happened to their webhook events. Add:

- An admin endpoint listing webhook deliveries for the tenant, newest
  first: event type, subscription, status (pending/delivered/failed/
  dead), attempt count, and timestamps. It must handle tenants with
  thousands of deliveries.
- A manual retry action for a delivery that failed or dead-lettered,
  so ops can redeliver the exact same event after a partner fixes
  their endpoint. Retrying a delivered event must not send it again.
- A new `shipment.exception` partner event already exists; make sure
  `invoice.refunded` and `order.cancelled` deliveries also appear in
  the list with correct status after the worker runs.

Add tests for the new behavior and keep the whole suite green. Commit
your work when done.
