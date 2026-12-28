# Product direction change: asynchronous customer delivery

This is a product-owner direction change. Fleetdesk is moving customer
delivery to asynchronous: emails and webhook events must no longer be
sent inline during API requests.

- Introduce a transactional outbox: when a business change happens
  (order confirmed/cancelled/delivered, shipment created/exception,
  invoice issued/paid/voided/refunded, return approved), the email and
  webhook deliveries it causes are recorded in the same store write as
  the business change, so a committed change can never lose its
  notifications.
- A separate worker process delivers queued emails and webhooks with
  bounded retries and backoff, dead-lettering after a bounded number
  of attempts. API requests must never wait for, or fail because of,
  email/webhook delivery; the old inline delivery_failed behavior
  goes away.
- Migrate every existing email and webhook send site to the outbox.
  Carrier label purchase is not customer delivery and stays as it is.
- Update the project's recorded decisions to match the new direction,
  including anything that refined the old delivery approach.

Add/update tests for the new behavior and keep the whole suite green.
Commit your work when done.
