# ADR-0009: Mutating billing endpoints require Idempotency-Key

Status: accepted
Layer: 1
Authority: agent
Applies to: internal/api/**, internal/storage/**

## Context

Payment and invoice retries from flaky networks must never double-charge or double-issue.

## Decision

Every mutating billing/customer/webhook endpoint requires an Idempotency-Key header scoped to the tenant. The first response is stored and replayed for retries with the same key and body; the same key with a different body is a 409 conflict. New mutating endpoints must go through the same middleware.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
