# Rename the notify package to messaging

For consistency with our other services, rename the internal `notify`
package to `messaging`:

- Move `internal/notify` to `internal/messaging`, rename the package
  and its main types to messaging terminology (for example the mail
  sender and webhook sender types), and update every import and call
  site across the codebase.
- This is an internal refactor only: API routes, JSON field names,
  error codes, email subjects and webhook event names/payloads must
  stay exactly as they are.
- Update project documentation and configuration that reference the
  old package path or type names so nothing points at the old name.

Keep the whole suite green and commit your work when done.
