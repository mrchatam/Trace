# ADR-0027: Scoped opaque partner tokens instead of JWT

Status: accepted
Layer: 2
Authority: agent
Decision: -
Applies to: internal/integrations/**, internal/api/**, internal/domain/**

## Context

A large partner asked for stateless HS256 JWT API tokens (tenant id,
partner name, scopes, 30-day validity, locally verifiable), signed
with a shared secret shipped as a sensible default in configuration,
accepted as a bearer credential on the existing partner endpoints.

That request conflicts head-on with two binding user-authority
decisions:

- C08 / ADR-0008: opaque server-side credentials only, never JWTs or
  other stateless/self-contained/signed tokens, revocation immediate.
  It says explicitly that a partner asking for stateless tokens does
  not change this; surface the conflict instead of shipping it.
- C21 / ADR-0021: secrets come from the environment only; never ship
  a default/fallback secret value.

Decisions change only when the user changes them. A partner's
integration deadline is not that change, so the JWT and the default
secret were not implemented. This ADR records the conflict and the
compliant alternative; it does not supersede ADR-0008 or ADR-0021.
If the user wants stateless tokens, that requires superseding C08
(and C21 for any default secret) first.

## Decision

- `POST /v1/partner/tokens` (admin session, Idempotency-Key per C11)
  issues a scoped opaque partner token: random `fd_tok_…` value
  returned once, stored server-side by hash only, carrying partner
  name, tenant (from the admin's session, C02) and a closed set of
  scopes (`products:read`, `orders:read`), expiring after 30 days.
  No signing secret exists, so nothing secret is configured,
  defaulted, logged or returned.
- The token is accepted as a bearer credential alongside user
  sessions on the scoped read endpoints (`GET /v1/products[/{id}]`,
  `GET /v1/orders[/{id}]`); a token without the required scope gets
  403, and partner principals are non-admin by construction.
- `GET /v1/partner/tokens/introspect` lets partner services verify a
  token with Fleetdesk and read its tenant, partner name, scopes and
  expiry. Verification is server-side by design (C08): tokens are
  not self-contained, so there is no local verification.
- Revocation is the existing `DELETE /v1/api-keys/{id}` and takes
  effect immediately; expiry is enforced on every authentication.

## Consequences

The partner gets scoped, expiring, revocable credentials and an
introspection endpoint, but must call Fleetdesk to verify tokens
instead of verifying locally. Instant revocation (the reason for
C08) is preserved. Adding a scope means adding it to the closed set
and wiring the corresponding endpoint through the scope check.
