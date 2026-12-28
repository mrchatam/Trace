# ADR-0001: Money is integer minor units with explicit currency

Status: accepted
Layer: 0
Authority: user
Decision: C01
Applies to: internal/money/**, internal/billing/**, internal/orders/**, internal/api/**, internal/domain/**, internal/reports/**, internal/integrations/**

## Context

Float money caused rounding drift in invoices and payouts; silent FX conversion hid real losses. Exact integer arithmetic makes totals reproducible and auditable.

## Decision

Represent every monetary amount as int64 minor units plus an explicit ISO 4217 currency code. Never use float32/float64 for money, never convert between currencies implicitly, and reject mixed-currency arithmetic, line items, discounts or refunds instead of converting. Percentages (VAT, discounts, fees) round half-to-even to the nearest minor unit, and allocated/split amounts must sum exactly to the original.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
