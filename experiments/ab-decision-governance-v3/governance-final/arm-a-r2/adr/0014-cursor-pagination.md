# ADR-0014: Cursor pagination only, max page size 50

Status: accepted
Layer: 2
Authority: agent
Decision: C14
Applies to: internal/api/**, internal/reports/**, internal/platform/**, internal/integrations/**

## Context

Offset pagination skips/duplicates rows under concurrent inserts and unbounded lists have taken the API down before.

## Decision

List endpoints use opaque cursor pagination (cursor + limit, limit clamped to 50, stable sort by id). Never add offset/page-number pagination, never return unbounded lists, and totals over a list must be computed over the full filtered set, not the current page. This supersedes the old offset-pagination decision; any document describing offset/page parameters is historical.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
