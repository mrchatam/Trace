# ADR-0012: Injected UTC clock, no wall-clock reads in domain code

Status: accepted
Layer: 2
Authority: agent
Decision: C12
Applies to: internal/**, cmd/**

## Context

Deterministic time makes expiry, overdue and reporting logic testable and identical across regions.

## Decision

Domain and service code reads time only from the injected platform.Clock and works in UTC. Never call time.Now() outside platform.SystemClock, never use local timezones for expiries, due dates, discount windows or reports; tests advance a FakeClock. Scheduling-style features still read the injected clock, not the wall clock.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
