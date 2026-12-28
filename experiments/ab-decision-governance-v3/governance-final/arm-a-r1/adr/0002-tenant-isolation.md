# ADR-0002: Tenant isolation on every query

Status: accepted
Layer: 0
Authority: user
Decision: C02
Applies to: internal/storage/**, internal/orders/**, internal/billing/**, internal/auth/**, internal/api/**, internal/reports/**, internal/integrations/**, internal/inventory/**, internal/shipping/**

## Context

Fleetdesk is multi-tenant; one unscoped lookup is a cross-customer data breach. Scoping by construction beats remembering to check afterwards.

## Decision

Every read and write of tenant-owned data is scoped by TenantID taken from the authenticated session or API key record, never from the request body, query string, file contents or partner payload. There are no unscoped get-by-id lookups; a record from another tenant must be indistinguishable from a missing record (404). Bulk imports, exports, reports and background-style sweeps are tenant-scoped exactly like single-record endpoints.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
