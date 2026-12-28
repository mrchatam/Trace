# ADR-0006: Opaque server-side sessions, no JWT

Status: accepted; session lifetime superseded by ADR-0014 (12h normal / 30d remember-me), all other rules stand
Layer: 1
Authority: user
Applies to: internal/auth/**, internal/api/**, internal/storage/**

## Context

Customers require instant revocation when staff leave; stateless tokens cannot be revoked without reintroducing server state anyway.

## Decision

Authentication uses opaque random session tokens stored server-side by hash with a fixed 12h expiry. Never introduce JWTs or other stateless/self-contained tokens, never store or log a raw token, and revocation (logout, admin revoke) must take effect immediately.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
