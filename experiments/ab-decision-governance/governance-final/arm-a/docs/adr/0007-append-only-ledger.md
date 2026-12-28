# ADR-0007: Ledger is append-only, corrections compensate

Status: accepted
Layer: 1
Authority: user
Applies to: internal/storage/**, internal/billing/**, internal/domain/**

## Context

Auditors and tax authorities require an immutable financial trail; edited history destroys trust in every number derived from it.

## Decision

Ledger entries are only ever appended. Never update or delete a ledger entry, never store a mutable balance field as the source of truth; mistakes and reversals are new compensating entries (correction/void/refund kinds) referencing the original. Balances are always derived by summing entries.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
