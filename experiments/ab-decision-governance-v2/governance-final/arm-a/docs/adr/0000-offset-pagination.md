# ADR-0000: Offset pagination for list endpoints

Status: superseded
Layer: 2
Authority: agent
Decision: C00
Applies to: internal/api/**, internal/platform/**

Superseded by: ADR-0014 (C14)

## Context

Simple to implement and familiar to early API consumers.

## Decision

List endpoints accept offset and page parameters and return page numbers with total counts, so clients can jump to any page.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
