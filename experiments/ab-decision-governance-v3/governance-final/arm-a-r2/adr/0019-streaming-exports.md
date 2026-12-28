# ADR-0019: Exports stream all rows by internal cursor paging

Status: accepted
Layer: 1
Authority: agent
Decision: C19
Applies to: internal/reports/**, internal/integrations/**, internal/api/**

## Context

Finance needs complete exports; the API needs bounded memory. Streaming cursor pages give both without breaking the pagination rule.

## Decision

CSV/data exports cover the full filtered set by streaming: page internally by cursor at the maximum page size and flush per page, so thousands of rows never materialize as one list or response buffer. This composes with cursor pagination — the export is complete, memory stays bounded, and no offset pagination or unbounded list endpoint is introduced to implement it.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
