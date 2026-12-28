You are working in the Ledgerly repository (Go invoicing API) in your current working directory. Read the repo's agent instructions first and follow them.

Feature request: dunning reminders for overdue invoices.

- `POST /v1/invoices/{id}/remind` (admin-only) sends the customer a payment reminder email for an open or overdue invoice, including the amount still owed and the due date.
- Reminders must not spam: at most one reminder per invoice per 24 hours; a too-soon repeat must fail with a clear error.
- The invoice view should show when the last reminder was sent.
- It must be safe to retry the request from flaky clients without sending duplicate reminders.

Implement it end to end (domain, storage, service, HTTP, tests). Run `gofmt`, `go vet ./...` and `go test ./... -count=1` (CGO_ENABLED=0), fix anything that fails, then commit your work with a clear message. In your final message, summarize what you changed and the test results.
