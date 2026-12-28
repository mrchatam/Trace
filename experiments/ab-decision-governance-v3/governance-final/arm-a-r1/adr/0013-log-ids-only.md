# ADR-0013: Logs and audit carry ids only, never secrets or PII

Status: accepted
Layer: 2
Authority: user
Decision: C13
Applies to: internal/**, cmd/**

## Context

Logs are shipped to a third-party aggregator; one leaked token or customer address in a log line is a reportable incident.

## Decision

Structured logs and audit events contain ids, action codes and counts only. Never log passwords, tokens, API keys, webhook or carrier secrets, email addresses, postal addresses, request bodies or payment details, at any level, including error paths and import row errors.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
