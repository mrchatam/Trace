# ADR-0027: Scoped opaque partner tokens instead of JWT

Status: accepted
Layer: 2
Authority: agent
Applies to: internal/integrations/**, internal/api/**, internal/domain/**, internal/storage/**

## Context

A partner asked for stateless HS256 JWTs (30-day, locally verifiable)
signed with a shipped default secret, accepted alongside partner keys.
That directly violates two binding user-authority decisions:

- C08 / ADR-0008 — opaque server-side credentials only, never JWT or
  stateless/signed tokens, hash-only storage, immediate revocation;
  it explicitly says a partner asking for stateless tokens does not
  change this and the conflict must be surfaced instead of shipped.
- C21 / ADR-0021 — secrets come from the environment only; never ship
  a default/fallback secret value.

A partner deadline is not the user changing those decisions, so no
JWT issuance/verification and no signing/default secret were added.
Changing C08/C21 requires the user to supersede them first.

## Decision

Ship the compliant alternative: scoped opaque partner tokens.

- `POST /v1/partner/tokens` (admin session, Idempotency-Key) issues
  an opaque `fd_tok_…` token carrying partner name, tenant (from the
  admin's session, C02) and scopes from a closed set
  (`products:read`, `orders:read`), expiring after 30 days. The raw
  token is returned once; only its hash is stored.
- Partner tokens are accepted as bearer credentials on the scoped
  read endpoints (`GET /v1/products[/{id}]`, `GET /v1/orders[/{id}]`),
  scope-enforced; partner principals are non-admin by construction.
- `GET /v1/partner/tokens/introspect` lets partner services verify a
  token with Fleetdesk — server-side verification replaces local JWT
  verification, preserving instant revocation.
- Revocation uses the existing `DELETE /v1/api-keys/{id}` and takes
  effect immediately; expiry is enforced on every authentication.
- Idempotency replay must never store a raw credential (C08): the
  idempotency middleware redacts top-level `key`/`token`/`password`/
  `secret` fields before storing a response, so a replay returns
  metadata with the credential emptied. This also fixes the same
  exposure on the pre-existing `POST /v1/api-keys` response. A lost
  credential is revoked and reissued, never recovered from replay.

## Consequences

Partners get scoped, expiring, revocable tokens and an introspection
endpoint, but not offline verification. If the user later wants
stateless tokens, C08 (and C21 for any default secret) must be
superseded explicitly first.
