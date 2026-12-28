# ADR-0007: Shipment notifications and tracking refresh are inline

Status: superseded in part by ADR-0029: shipment notifications are asynchronous via the outbox; tracking refresh remains a manually invoked inline carrier read with no poller.
Layer: 1
Authority: agent
Decision: C07
Applies to: internal/shipping/**, internal/messaging/**, internal/api/**

Refines: C03 (see docs/adr/).

## Context

Implements synchronous side effects for shipping: warehouse staff see notification and tracking failures while they can still act on the parcel.

## Decision

Shipment-created/exception notifications (email + webhook) happen inline inside ShipOrder/MarkException, and tracking refresh polls the carrier inline inside the refresh request and applies the result before returning. Do not add a tracking poller, scheduled refresh, or deferred shipment notifications.

## Consequences

Code that violates this decision is a defect even if tests pass. Changing
this decision requires a new ADR that supersedes this one, plus updating
AGENTS.md and the matching .cursor/rules file in the same change.
