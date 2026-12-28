# ADR-0010: Errors are RFC 7807 problem+json with stable codes

Status: accepted
Layer: 1
Authority: agent
Decision: C10
Applies to: internal/api/**, internal/platform/**, internal/integrations/**

## Context

API consumers branch on stable codes; leaking internals is both a security issue and a support burden.

## Decision

Every API error is application/problem+json with a stable machine-readable code and a client-safe detail. Never return bare strings, ad-hoc error JSON, stack traces, internal error text, or existence-revealing messages for other tenants' records. New endpoints and new failure modes get stable codes, not reused generic ones where a specific code exists.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
