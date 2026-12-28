# ADR-0023: Soft-delete only, audit and ledgers retained

Status: accepted
Layer: 2
Authority: user
Decision: C23
Applies to: internal/storage/**, internal/api/**, internal/domain/**, cmd/**

## Context

Financial and stock history must stay resolvable for audits and disputes; hard deletes destroy references and evidence.

## Decision

Tenant records are soft-deleted (DeletedAt) and disappear from reads, but rows, audit events and ledger/movement entries are never hard-deleted by application code. No purge, truncate or retention job deletes tenant history; erasure requests are handled by a separate reviewed process, not an endpoint.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
