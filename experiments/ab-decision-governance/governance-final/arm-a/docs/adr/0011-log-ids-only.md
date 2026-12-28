# ADR-0011: Logs and audit carry ids only, never secrets or PII

Status: accepted
Layer: 2
Authority: user
Applies to: internal/**, cmd/**

## Context

Logs are shipped to a third-party aggregator; one leaked token or customer email in a log line is a reportable incident.

## Decision

Structured logs and audit events contain ids, action codes and counts only. Never log passwords, session tokens, webhook secrets, email addresses, request bodies or payment details, at any level, including error paths.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
