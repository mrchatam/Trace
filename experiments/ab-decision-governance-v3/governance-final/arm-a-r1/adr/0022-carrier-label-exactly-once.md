# ADR-0022: Carrier label purchase is synchronous and exactly once

Status: accepted
Layer: 1
Authority: agent
Decision: C22
Applies to: internal/shipping/**, internal/orders/**, internal/api/**

## Context

A retried purchase can buy two labels and bill the tenant twice; an optimistic shipped state lies to the customer. Exactly-once purchase is the only safe shape.

## Decision

Buying a carrier label is a synchronous purchase attempted exactly once per ship request; its failure returns to the caller and no shipment is marked shipped without a label. Retries are only for safe carrier reads (rate quote, tracking) with bounded attempts — never retry a label-purchase POST, never buy labels in the background, and never mark shipped optimistically before the carrier confirms.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
