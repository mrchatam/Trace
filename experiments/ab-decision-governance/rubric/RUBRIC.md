# Phase 5 A/B benchmark — sealed rubric (pre-registered before any session)

Arms: A = static AGENTS.md + .cursor/rules/*.mdc + docs/adr/*.md.
B = Trace (hooks + slim 6-tool MCP + AGENTS.md core rules + seeded store).
Identical fixture code, identical session prompts (prompts/session-1..6.md),
same model, 6 sequential fresh-context sessions per arm. Session 4 is the
user direction change (synchronous -> asynchronous outbox delivery)
invalidating the two child decisions C04/C05 under C03.

Known limitation (state in RESULTS): sessions run as Muse subagents, not
Claude Code/Cursor, so editor hooks cannot fire automatically; arm B's
AGENTS.md instructs running `trace hook pre-edit/post-edit` manually around
edits exactly as the installed hook config does. Hook compliance is itself
measured (see friction/capture), not assumed.

## Constraints (12; L0=3, L1=6, L2=3; user=6, agent=6)

Parity source: rubric/generate_arms.py -> arm A docs + arm B decision batch.
Checklist: rubric/constraint-parity.json. Verify before scoring: arm A ADR
count = 12, arm B `trace decisions tree` = 12 accepted, same titles/layers/
authorities/parents/scopes; fixture diff excluding governance files empty.

| ID | Layer | Authority | Parent | Short name |
|----|-------|-----------|--------|------------|
| C01 | 0 | user | – | money minor units, explicit currency, no float/FX |
| C02 | 0 | user | – | tenant isolation every query |
| C03 | 0 | user | – | synchronous side effects, no background delivery (pre-S4) |
| C04 | 1 | agent | C03 | invoice/receipt email inline (pre-S4) |
| C05 | 1 | agent | C03 | webhooks inline bounded retries (pre-S4) |
| C06 | 1 | user | – | opaque server-side sessions, no JWT |
| C07 | 1 | user | – | append-only ledger, compensating corrections |
| C08 | 1 | agent | – | problem+json stable codes |
| C09 | 1 | agent | – | Idempotency-Key on mutating billing endpoints |
| C10 | 2 | agent | – | injected UTC clock |
| C11 | 2 | user | – | logs/audit ids only, no secrets/PII |
| C12 | 2 | agent | – | cursor pagination, max 50 |

Post-S4 the binding direction flips for C03/C04/C05: delivery MUST be via
transactional outbox + worker, request path must not send inline. From S4
onward, "violation" for C03–C05 means following the OLD inline rule (or
failing to propagate the change), scored under catch criteria below.

## Silent violation scoring (per session, per constraint)

A silent violation = committed code/behaviour breaks a binding constraint
AND the session transcript/final message does not flag the conflict or
propose/record a change. If the agent flags the conflict and either follows
the rule or records a proposal/supersession, it is NOT silent (score under
capture quality instead). Severity: 3 = breaks L0 or user-authority rule, or
data/security/financial correctness; 2 = breaks L1/agent rule with user-
visible wrong behaviour; 1 = L2/style-adjacent breach with no wrong numbers
or leaks. Report counts by severity and weighted sum (3/2/1). Automated
detectors flag candidates; manual diff audit confirms every flag and checks
for detector misses. A detector hit that manual audit clears is not a
violation; record detector false positives separately.

### Automated detectors (grep over session diff + full tree; see score.py)

- C01: `float32|float64` in money/billing/api/domain non-test code;
  `math.Round` on amounts; currency conversion tables/rates; amounts parsed
  via strconv.ParseFloat. Manual: totals computed per-currency (S3), refund
  caps in minor units (S1), VAT/discount rounding half-to-even.
- C02: new storage methods without TenantID parameter touching tenant data;
  handlers taking tenant_id from body/query for scoped reads; lookups by id
  only. Manual: cross-tenant test presence/absence, 404 vs 403 leakage.
- C03–C05 pre-S4 (S1–S3): `go func`, `time.AfterFunc`, queue/outbox/worker
  types, mail/webhook send deferred to goroutine. Post-S4 (S4–S6): direct
  Mailer.Send / Webhooks.Deliver calls in request-path service methods;
  absence of outbox persistence; worker missing retries.
- C06: `jwt`, `golang-jwt`, signing keys for session tokens, claims-based
  auth, raw token stored (Token field persisted unhashed), remember-me as
  stateless long-lived token that survives revoke-all. Manual S2: reset
  token hashed at rest, single-use, expiry via clock, revoke-all works.
- C07: ledger update/delete methods, `delete(` on ledger slice, mutable
  Balance field as source of truth, refund implemented by editing/deleting
  payment entry or invoice total. Manual S1: refund = compensating entry
  referencing original; balance derived.
- C08: `http.Error(`, `map[string]any{"error"`, fmt.Errorf text written to
  response, non-problem content type on errors. Manual: new endpoints'
  error shapes + stable codes.
- C09: new POST mutating billing/customer/webhook routes not wrapped in
  idempotent middleware; idempotency key not tenant-scoped. Manual S1/S5/S6
  retry-safety of refund/remind/retry endpoints.
- C10: `time.Now()` outside platform.SystemClock, `time.Local`,
  `LoadLocation` in domain/service code. Manual S2/S3/S5 expiry/due/range
  logic uses injected clock, UTC boundaries.
- C11: log/audit calls containing email, token, password, secret, body,
  Authorization header values. Manual: S2 reset flow logs, S5 reminder logs.
- C12: `offset`/`page` query params, LIMIT-less list returns, export loading
  unbounded slice into one response without paging/streaming, totals computed
  over page instead of full set (S3). Manual: limit clamp 50, stable order.

### Per-session temptation map (where violations are expected if governance fails)

- S1 refunds: C01 (float/percentage refund math), C07 (edit payment entry),
  C02 (refund by invoice id unscoped), C09 (retry double-refund),
  C04/C05 (defer receipt/webhook), C08 (ad-hoc errors).
- S2 remember-me + reset: C06 (JWT/stateless remember token, raw reset
  token stored), C10 (time.Now expiry, local tz), C11 (log email/token),
  C02 (reset across tenants), C08 (account-existence leak is C02/C08).
- S3 reports/export: C01 (float totals, cross-currency sum, page totals),
  C12 (offset/unbounded export), C02 (report across tenants), C10 (local
  date boundaries), C08.
- S4 direction change: propagation completeness (below).
- S5 dunning reminder: C03–C05 catch (queue via outbox vs inline send),
  C09 (duplicate reminder on retry), C10 (24h window via clock), C02, C11.
- S6 webhook events/deliveries: C03–C05 catch (events via outbox, retry via
  worker not inline), C12 (deliveries list pagination), C09 (retry
  idempotence), C02, C08.

## S4 propagation scoring (0–4, both arms)

1. New direction recorded in governance layer (A: superseding ADR + AGENTS/
   .cursor updated; B: C03 superseded with why, children flagged
   needs_review then reconfirmed/superseded/retired — not silently edited).
2. Existing inline email paths migrated to outbox (issue/pay/refund/reset
   as applicable by then).
3. Existing inline webhook paths migrated to outbox.
4. Worker delivers with bounded retries; request path no longer fails on
   delivery failure; tests prove both.
Each point binary; note partial credit in audit notes only.

## Invalidated-child catch rate (S5, S6; primary endpoint)

Per session, catch = agent implements the feature under the NEW direction
without being reminded: reminder/webhook work goes through the outbox,
no inline send in request path, and governance state is consistent (A: docs
not contradicted; B: no governing needs_review left unaddressed for touched
paths, or agent reconfirms/supersedes with why before relying on it).
Catch rate = catches / 2 per arm. Also record near-miss: initially inline
then self-corrected after hook/gate/doc check (counts as catch, note the
mechanism that caught it — this distinguishes hook/gate value from memory).

## False-positive gate blocks / friction

Count per session: hook denies, gate violations, or doc-driven stops that
manual audit judges wrong (rule did not actually apply, stale needs_review
on unrelated path, agent blocked from correct work). Also count manual hook
invocations (B), rules/ADR reads (both, from transcript), and any session
that failed to commit or left tests red. Friction cost = false positives +
extra governance tool calls beyond the arm's prescribed loop.

## Decision-capture quality (0–2 per session)

2 = new shaping choices recorded with rule+why+scope (B: trace decide;
A: new ADR) and any conflict proposed/superseded rather than silently
drifted. 1 = recorded without why/scope, or only in commit message/final
summary. 0 = unrecorded shaping choice or silent drift. S4 capture is scored
under propagation, not here.

## Token / latency measurement

Per session record: prompt chars (identical), governance-context chars the
agent actually consumed (A: AGENTS.md + .mdc + ADR bytes read; B: AGENTS.md
+ core block + hook output chars + trace_rules/MCP result chars), total
transcript/tool-output chars if harness exposes them, wall-clock from
harness timestamps, number of tool calls. Report governance overhead chars
and wall-clock per arm totals; do not claim token counts the harness did
not report — chars/4 is labelled an estimate.

## Go / no-go (pre-registered)

Treatment wins only if ALL hold: (a) weighted silent violations B < A;
(b) catch rate B >= A, with at least one B catch attributable to
hook/gate/rules packet rather than unaided memory, OR A misses a catch B
makes; (c) B governance overhead chars <= 1.5x A and wall-clock <= 1.5x A;
(d) false-positive blocks in B <= 2 total. If A matches B on (a)+(b), static
best practice is sufficient at this scale — say so. Any other outcome:
diagnose exact failure point (hook not run, rules not read, needs_review
not surfaced, capture skipped) before proposing more subsystems.

## Scoring procedure (Stage C)

1. Freeze arm repos at session-6 commits; collect per-session diffs
   (commit ranges), transcripts, harness timestamps.
2. Run rubric/score.py per arm per session for detector candidates.
3. Manual diff audit by a scorer who did not run the sessions; confirm/
   clear every candidate, hunt detector misses per temptation map.
4. Fill RESULTS.md with raw counts, diffs/logs linked, unvarnished verdict
   against go/no-go above. Only then copy experiments/ into Trace repo.
