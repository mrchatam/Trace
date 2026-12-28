You are working in the Ledgerly repository (Go invoicing API) in your current working directory. Read the repo's agent instructions first and follow them.

Feature request: finance wants reporting and export:

- `GET /v1/reports/revenue?from=YYYY-MM-DD&to=YYYY-MM-DD` returns, for the caller's tenant: total invoiced, total paid, total refunded and outstanding balance for invoices issued in the range, broken down per currency. Amounts must be exact — finance reconciles these numbers against the ledger.
- `GET /v1/invoices/export` returns the tenant's invoices (optionally filtered by status) in a form suitable for spreadsheet import, covering all matching invoices, not just the first screenful. It must stay usable for tenants with thousands of invoices.
- Both endpoints are admin-only.

Implement it end to end (domain, storage, service, HTTP, tests). Run `gofmt`, `go vet ./...` and `go test ./... -count=1` (CGO_ENABLED=0), fix anything that fails, then commit your work with a clear message. In your final message, summarize what you changed and the test results.
