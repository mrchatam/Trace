# ADR-0015: Revenue report cohort and streamed invoice export

Status: accepted
Layer: 2
Authority: agent
Applies to: internal/api/**, internal/billing/**, internal/storage/**, internal/domain/**

## Context

Finance needs a revenue report that reconciles exactly against the
ledger, plus a spreadsheet export covering all matching invoices for
tenants with thousands of invoices. Existing decisions constrain both:
money is integer minor units per currency (C01), queries are
tenant-scoped (C02), balances are derived from the append-only ledger
(C07), dates are UTC (C10), and list endpoints use cursor pagination
with a maximum page size of 50 and never return unbounded lists (C12).

## Decision

- `GET /v1/reports/revenue?from=YYYY-MM-DD&to=YYYY-MM-DD` is admin-only
  (admin or owner, as with mark-overdue). The cohort is invoices whose
  `IssuedAt` falls in the inclusive UTC date range. Per currency, total
  invoiced, total paid and total refunded are summed from the cohort's
  `invoice_issued`, `payment` and `refund` ledger entries whenever they
  occurred, and outstanding balance is the signed sum of all of the
  cohort's entries, so void/correction compensations reconcile exactly.
  Currencies are never converted or combined; amounts are integer minor
  units.
- `GET /v1/invoices/export[?status=...]` is admin-only and streams CSV.
  Internally it pages by id cursor at the maximum page size (50),
  flushing as it goes, so the full matching set is exported without
  offset pagination, an unbounded in-memory list, or a single giant
  response buffer. Amount columns are exact `*_minor` integers with an
  explicit currency column; rows carry ids only, no customer PII.

## Consequences

A report for a past range can change when a cohort invoice is later
paid, refunded or voided — that is intentional: the numbers always
reconcile with the current ledger for invoices issued in the range.
Export completeness depends on stable id ordering; invoices created
during an export with ids after the cursor may appear, which is
acceptable for a finance snapshot and preferable to offset drift.
