# ADR-0014: Remember-me sessions and password reset

Status: accepted (supersedes the session-lifetime part of ADR-0006; reset-email delivery paragraph superseded by ADR-0016)
Layer: 1
Authority: user (feature request); implementation choices agent
Applies to: internal/auth/**, internal/api/**, internal/storage/**, internal/domain/**, internal/notify/**, cmd/**

## Context

Users asked for "remember me" logins that stay signed in for 30 days
instead of the usual session length, plus a self-service password
reset: request a reset link by tenant + email, redeem it within 1 hour
exactly once, and be signed out everywhere on completion. ADR-0006
fixed every session at 12h, so the longer remembered lifetime is a
user-requested change to that decision; everything else in ADR-0006
(opaque tokens, hash-only storage, instant revocation, no JWT) stands.

## Decision

Remember-me is not a new token kind. Login with `remember_me: true`
creates the same opaque random server-side session, stored by hash,
with a fixed 30-day expiry chosen once at login (normal logins keep
12h). Expiry never slides, and logout, admin revoke and password
reset revoke remembered sessions immediately, exactly like normal
ones. No JWTs, refresh tokens or other stateless credentials.

Password-reset tokens are likewise opaque random values stored
server-side by hash, scoped to tenant + user, expiring after 1 hour.
A new request invalidates earlier unused tokens for that user, and
redemption consumes the token atomically so it cannot be used twice,
even concurrently. Confirming a reset sets the new password,
invalidates any other outstanding reset tokens, and revokes all of
the user's sessions. Invalid, expired and used tokens fail with the
same `invalid_reset_token` problem code.

The reset email was sent synchronously inline under the old
synchronous-delivery decision; since ADR-0016 the request queues an
outbox intent (tenant + user id only, never the raw token) and the
worker mints the token at delivery time and sends with retries.
The request endpoint still answers an identical generic 202 for
known and unknown tenant/email pairs, including when delivery
ultimately fails (dead-lettering invalidates outstanding tokens).
Returning an error only for real accounts would let anyone enumerate
which emails have accounts, which the feature explicitly forbids;
the account holder can simply request a new link.

Raw session and reset tokens are never stored or logged; logs and
audit events carry tenant/user ids and action codes only. The reset
link base URL comes from `LEDGERLY_APP_BASE_URL` configuration.

## Consequences

AGENTS.md (C06) and `.cursor/rules/auth-api.mdc` are updated in the
same change to state the 12h/30d lifetimes. A remembered session is a
longer-lived credential on the client device, so instant server-side
revocation is the compensating control and must not be weakened.
Changing this decision requires a superseding ADR.
