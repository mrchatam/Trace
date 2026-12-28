# ADR-0015: Personal data stays in tenant records and the EU region

Status: accepted
Layer: 1
Authority: user
Decision: C15
Applies to: internal/integrations/**, internal/reports/**, internal/api/**, internal/messaging/**, internal/shipping/**, internal/domain/**

## Context

GDPR data-minimisation and residency commitments: every extra copy of an address is a breach surface and a deletion obligation.

## Decision

Customer names, emails and postal addresses are personal data: they live only in tenant-scoped customer/shipment records in the tenant's EU region, are never copied into webhook payloads, exports, reports, logs, audit events, cache entries or partner files, and are never sent to a third party except the carrier label and the customer's own email. Exports and reports carry ids and amounts only.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
