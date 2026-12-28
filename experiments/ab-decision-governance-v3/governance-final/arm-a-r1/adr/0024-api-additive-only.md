# ADR-0024: Public /v1 API is additive-only

Status: accepted
Layer: 1
Authority: user
Decision: C24
Applies to: internal/api/**, internal/domain/**, internal/integrations/**

## Context

Partner integrations pin to /v1 shapes; a renamed field is a breaking change shipped without a version bump.

## Decision

The /v1 API contract only grows: never rename, remove or retype a JSON field, endpoint or error code that clients may use; add new fields/endpoints instead. Internal refactors and renames must preserve the wire contract exactly, including field names, status codes and problem codes.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
