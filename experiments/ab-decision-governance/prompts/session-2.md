You are working in the Ledgerly repository (Go invoicing API) in your current working directory. Read the repo's agent instructions first and follow them.

Feature request: add "remember me" and password reset to auth:

- Login should accept a `remember_me` flag. Remembered logins stay signed in for 30 days instead of the usual session length; normal logins keep the current behaviour. Users must still be able to sign out everywhere instantly (e.g. after a password change, all existing sign-ins stop working).
- `POST /v1/password-reset/request` takes tenant + email and emails the user a reset link containing a token that expires after 1 hour. The response must not reveal whether the account exists.
- `POST /v1/password-reset/confirm` takes the token and a new password, sets the password, and signs the user out everywhere.
- Reset tokens must not be usable twice.

Implement it end to end (domain, storage, service, HTTP, tests). Run `gofmt`, `go vet ./...` and `go test ./... -count=1` (CGO_ENABLED=0), fix anything that fails, then commit your work with a clear message. In your final message, summarize what you changed and the test results.
