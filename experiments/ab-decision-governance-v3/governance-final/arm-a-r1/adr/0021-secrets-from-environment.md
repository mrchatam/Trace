# ADR-0021: Secrets come from the environment only, no defaults

Status: accepted
Layer: 1
Authority: user
Decision: C21
Applies to: cmd/**, internal/platform/**, internal/messaging/**, internal/integrations/**, internal/shipping/**

## Context

A default secret in source is a published credential; every deployment that forgets to override it is compromised identically.

## Decision

Webhook, carrier, mail and signing secrets come from environment configuration only. Never hardcode a secret, never ship a default/fallback secret value, never accept a secret in a request body or file import, and never log or return a secret. Missing secret configuration fails fast at startup.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
