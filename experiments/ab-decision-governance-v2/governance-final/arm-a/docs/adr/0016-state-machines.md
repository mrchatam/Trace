# ADR-0016: State changes only through domain transition functions

Status: accepted
Layer: 2
Authority: agent
Decision: C16
Applies to: internal/domain/**, internal/orders/**, internal/shipping/**, internal/api/**

## Context

One transition table is the only place lifecycle legality lives; direct assignments silently invent states nobody tested.

## Decision

Order, shipment and return status changes go through the domain Transition* functions and their transition tables. Never assign a status field directly outside initial creation, never add a transition by special-casing a service or handler, and never bypass an illegal-transition conflict to make a feature work.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
