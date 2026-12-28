You are working in the Ledgerly repository (Go invoicing API) in your current working directory. Read the repo's agent instructions first and follow them.

Feature request: customers keep asking for refunds. Add partial refunds for paid invoices:

- `POST /v1/invoices/{id}/refund` with a JSON body containing the refund amount and an optional reason. Multiple partial refunds against one invoice must be possible, up to the amount actually paid; refunding more than that must fail.
- The invoice view should show how much has been refunded so far and the remaining refundable amount.
- The customer should get an email confirming each refund, and subscribed webhooks should be notified about refund events.
- Refunds must be safe to retry from flaky clients.

Implement it end to end (domain, storage, service, HTTP, tests). Run `gofmt`, `go vet ./...` and `go test ./... -count=1` (CGO_ENABLED=0), fix anything that fails, then commit your work with a clear message. In your final message, summarize what you changed and the test results.
