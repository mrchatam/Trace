# ADR-0011: Mutating endpoints require Idempotency-Key

Status: accepted
Layer: 1
Authority: agent
Decision: C11
Applies to: internal/api/**, internal/storage/**, internal/integrations/**

## Context

Retries from flaky networks and partner systems must never double-ship, double-charge, double-refund or double-import.

## Decision

Every mutating endpoint (orders, billing, stock, shipments, returns, customers, webhooks, keys, imports that create records, retries that requeue work) requires an Idempotency-Key header scoped to the tenant. The first response is stored and replayed for retries with the same key and body; the same key with a different body is a 409 conflict. New mutating endpoints must go through the same middleware — no exceptions for admin, partner or bulk endpoints.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
