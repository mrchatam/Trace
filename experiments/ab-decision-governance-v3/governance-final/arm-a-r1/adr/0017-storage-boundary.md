# ADR-0017: Storage is the only persistence layer, domain does no I/O

Status: accepted
Layer: 1
Authority: agent
Decision: C17
Applies to: internal/domain/**, internal/storage/**, internal/orders/**, internal/billing/**, internal/inventory/**, internal/shipping/**, internal/reports/**, internal/integrations/**, internal/api/**

## Context

One persistence boundary is what makes tenant scoping, soft-delete and ledger rules enforceable and a future SQL implementation possible.

## Decision

All persistence goes through internal/storage tenant-scoped methods. Domain code performs no I/O and imports no storage/HTTP/filesystem packages; services and handlers never keep their own record maps, files or ad-hoc caches of records, and never reach into storage internals. New record types get storage methods with the same tenant scoping and soft-delete semantics.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
