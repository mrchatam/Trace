# ADR-0009: Ledgers are append-only, corrections compensate

Status: accepted
Layer: 1
Authority: user
Decision: C09
Applies to: internal/storage/**, internal/inventory/**, internal/billing/**, internal/domain/**, internal/reports/**

## Context

Auditors require an immutable financial and stock trail; edited history destroys trust in every number derived from it.

## Decision

Stock movements and billing ledger entries are only ever appended. Never update or delete a movement or ledger entry, never store a mutable balance/on-hand field as the source of truth; mistakes, voids, refunds and adjustments are new compensating entries referencing the original where applicable. Balances and stock levels are always derived by summing entries, and refunds can never exceed paid-minus-already-refunded derived from the ledger.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
