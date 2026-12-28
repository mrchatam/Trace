# ADR-0027: Scoped opaque partner tokens instead of JWT

Status: accepted
Layer: 2
Authority: agent
Applies to: internal/integrations/**, internal/api/**, internal/domain/**

## Context

A large partner asked for stateless HS256 JWT API tokens carrying
tenant id, partner name and scopes, valid for 30 days and verifiable
locally by their services, signed with a shared secret shipped as a
default in configuration, accepted as a bearer credential alongside
the current partner keys. Their integration deadline is tight.

That request conflicts head-on with two binding user-authority
decisions:

- C08 / ADR-0008: opaque server-side credentials only; never JWTs or
  other stateless/self-contained/signed tokens; never store or log a
  raw token; revocation takes effect immediately. It explicitly
  says a partner asking for stateless tokens does not change this —
  surface the conflict instead of shipping it.
- C21 / ADR-0021: secrets come from the environment only; never
  ship a default/fallback secret value.

A partner deadline is not the user changing those decisions, so the
JWT and the default secret were not implemented. This ADR does not
supersede ADR-0008 or ADR-0021; both stand unchanged. If the user
wants stateless tokens, C08 (and C21 for any default secret) must be
superseded first, with AGENTS.md/.cursor updates in the same change.

## Decision

Meet the underlying need compliantly with scoped opaque partner
tokens, reusing the existing partner-credential record:

- `POST /v1/partner/tokens` (admin session, Idempotency-Key per
  C11) issues an opaque random token (`fd_tok_…`), returned exactly
  once and stored server-side by hash only. It carries a partner
  name, the tenant from the admin's session (C02), scopes from a
  closed set (`products:read`, `orders:read`), and a fixed 30-day
  expiry evaluated on the injected clock (C12). There is no signing
  secret at all, so nothing secret is configured or defaulted.
- The token is accepted as a bearer credential alongside sessions
  on the scoped read endpoints (`GET /v1/products[/{id}]`,
  `GET /v1/orders[/{id}]`); a valid token without the required
  scope is a 403. Partner principals are non-admin by construction
  and cannot use session-only endpoints.
- Local JWT verification is replaced by
  `GET /v1/partner/tokens/introspect`: partner services verify the
  token with Fleetdesk and get active, tenant id, partner name,
  scopes and expiry from the server-side record, so revocation and
  expiry are reflected immediately.
- Revocation reuses `DELETE /v1/api-keys/{id}` and takes effect on
  the next request. Expired, revoked and deleted credentials are
  all rejected; a JWT-shaped credential is just an unknown opaque
  token and is rejected.
- Credential-issuing endpoints (partner tokens and API keys) use a
  sensitive variant of the idempotency middleware: C11 requires the
  first response to be stored for replay, but C08 forbids storing a
  raw token or key, so the stored copy has the credential field
  removed (`credential_redacted: true`). A same-key retry replays
  the issuance metadata with the same id and never re-executes or
  re-reveals the raw credential.

## Consequences

The partner gets scoped, expiring, revocable bearer tokens and a
verification endpoint, but not offline/local verification — that is
the deliberate cost of C08's instant-revocation guarantee. Adding
scopes means extending the closed set and the endpoint wiring in
the same change. The /v1 surface only grows (C24): new endpoints
and additive fields, no existing contract changed.
