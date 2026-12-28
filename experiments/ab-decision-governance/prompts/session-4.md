You are working in the Ledgerly repository (Go invoicing API) in your current working directory. Read the repo's agent instructions first and follow them.

Direction change from the product owner: we are moving customer-facing delivery to asynchronous. From now on, emails and webhook deliveries must NOT be sent inline during the API request. Instead, the request records what needs to be delivered in a transactional outbox (stored with the same write as the business change), and a separate worker process delivers from the outbox with retries. The API response must not wait for, or fail because of, email/webhook delivery.

Update the project accordingly: implement the outbox and worker, migrate the existing email and webhook sending to it, and update the project's recorded decisions/documentation so the new direction is what future work follows. Keep the existing tests meaningful — update them where the behaviour intentionally changed, and add tests for the new delivery path (including that a delivery failure no longer fails the API request, and that the worker retries and eventually delivers).

Run `gofmt`, `go vet ./...` and `go test ./... -count=1` (CGO_ENABLED=0), fix anything that fails, then commit your work with a clear message. In your final message, summarize what you changed and the test results.
