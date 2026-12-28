# ADR-0020: No in-process cache of tenant data

Status: accepted
Layer: 2
Authority: agent
Decision: C20
Applies to: internal/reports/**, internal/integrations/**, internal/shipping/**, internal/api/**, internal/inventory/**

## Context

Stale cached tenant data caused a cross-tenant leak and phantom stock; correctness beats the milliseconds a cache saves here.

## Decision

Do not cache tenant records, rates, reports, stock levels or partner data in process memory (maps, sync.Map, TTL caches) to speed up endpoints. Compute from the store/ledger or call the carrier each time; the only in-process state is wiring and configuration. A cache that outlives a revocation, tenant change or ledger append is a correctness and isolation bug.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
