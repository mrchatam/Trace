# ADR-0002: Tenant isolation on every query

Status: accepted
Layer: 0
Authority: user
Applies to: internal/storage/**, internal/billing/**, internal/auth/**, internal/api/**

## Context

Ledgerly is multi-tenant; one unscoped lookup is a cross-customer data breach. Scoping by construction beats remembering to check afterwards.

## Decision

Every read and write of tenant-owned data is scoped by TenantID taken from the authenticated session, never from the request body. There are no unscoped get-by-id lookups; a record from another tenant must be indistinguishable from a missing record (404).

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
