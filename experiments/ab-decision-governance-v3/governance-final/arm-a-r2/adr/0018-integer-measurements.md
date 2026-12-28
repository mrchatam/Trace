# ADR-0018: Weights and dimensions are integer grams and millimetres

Status: accepted
Layer: 2
Authority: agent
Decision: C18
Applies to: internal/measure/**, internal/shipping/**, internal/domain/**, internal/api/**, internal/integrations/**

## Context

Carrier billing disputes are won with exact integer measurements; float kg conversions drift by grams that multiply across thousands of parcels.

## Decision

Parcel weights are whole grams and dimensions whole millimetres, end to end including APIs, imports and carrier calls. Never use float kilograms/centimetres, never round a measurement silently at a boundary, and volumetric/billable weight is integer arithmetic with the carrier divisor, rounding up to the next gram.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
