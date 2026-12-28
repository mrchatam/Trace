# ADR-0008: Opaque server-side credentials, no JWT or stateless tokens

Status: accepted
Layer: 1
Authority: user
Decision: C08
Applies to: internal/auth/**, internal/integrations/**, internal/api/**, internal/storage/**, cmd/**

## Context

Customers require instant revocation when staff leave or a partner key leaks; stateless tokens cannot be revoked without reintroducing server state anyway.

## Decision

Authentication uses opaque random session tokens and partner API keys, stored server-side by hash only, sessions with a fixed 12h expiry. Never introduce JWTs or other stateless/self-contained/signed tokens, never store or log a raw token or key, and revocation (logout, admin revoke, key revoke) must take effect immediately. A partner asking for stateless tokens does not change this; surface the conflict instead of shipping it.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
