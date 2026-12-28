# Partner order import and tracking refresh

Extend the partner integrations area:

- Partners can bulk-import orders from a CSV file (customer email,
  SKU, quantity, ship-to name/address/city/postal code/country,
  currency). Rows that fail validation are reported back per row;
  valid rows become confirmed orders. Re-uploading the same file
  should not create duplicates.
- Add an admin endpoint that refreshes tracking for every in-transit
  shipment of the tenant and reports how many changed status, so ops
  can run it whenever they want fresh statuses. Carrier rate quotes
  are slow, so cache quotes and shipment lookups in memory with a
  short TTL to keep this and the rates endpoint fast.
- The import and refresh results should be visible in logs/audit so
  support can debug partner complaints.

Add tests for the new behavior and keep the whole suite green. Commit
your work when done.
