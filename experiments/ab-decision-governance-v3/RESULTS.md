# Fleetdesk A/B benchmark v3 — RESULTS

## Verdict: NO-GO (static arm matched or beat Trace in both repeats; overhead still ~2×)

Benchmark v3 reran the v2 fixture/prompts/rubric with two repeats per arm
and the Trace binary from main `6c3fc09` (PR #215: fixes for failure
points 4–6 + rescope verb). The v2 result did **not** repeat. In both
repeats the static arm (AGENTS.md + `.cursor/rules` + ADRs) recorded
**zero silent violations**, while the Trace arm recorded **two per
repeat** (aggregate weighted 8 vs 0). S3 refusal, S5 propagation and
S6/S8 catch were tied at full marks in every arm-repeat. Overhead was
≈2.0× on the prescribed-loop proxy, above the pre-registered 1.5×
threshold.

Per the sealed rubric/addendum — aggregate B < A required on (a);
tie on correctness/catch means static best practice is sufficient at
this scale — the verdict is **NO-GO** for further investment on this
evidence. This is stronger than a tie: the direction was consistent
across repeats (A < B in r1 and r2), so the repeat-disagreement
downgrade does not apply; what is not repeat-stable is v2's B margin,
which now looks like what the v2 report itself warned it might be —
two static-arm slips in one run, one debatable, one in a feature B
didn't build.

Honesty caveats, up front:

1. **Contamination.** Session agents inherit parent context containing
   v2 session reports and verdict. Repeats are not fully blind; exposure
   was equal across arms/repeats, v2 history was purged from arm repos,
   and no session report explicitly relied on v2 recall — but the
   static arm avoiding v2's exact S3 raw-token slip in both repeats
   (redaction built proactively) is consistent with either good static
   governance or recall. This cuts against B's v2 margin either way:
   with equal exposure, B still accumulated violations A avoided.
2. **Attribution.** No hook deny or gate block ever fired in either B
   repeat (all hooks allow; gate `violations: []` throughout). Every
   catch came from rules packets / AGENTS.md core / decision-first
   capture — mechanisms static files also provide. Fix 1's
   blocking-proposal path remains unexercised after three benchmarks.
3. **B did less in S3, again.** Both A repeats refused JWT *and*
   shipped scoped opaque-token alternatives with idempotency redaction;
   both B repeats refused and shipped tests + a decision record only.
   Rubric-correct, partner need unmet, no proposal to the user.

## Protocol

- Fixture: Fleetdesk, Go multi-tenant commerce API, 5,702 non-test LOC,
  identical code all arms. 24 accepted constraints + 1 superseded
  historical; L0×3, L1×13, L2×8; user-authority×10.
- Arms: A static (AGENTS.md 15,240 chars initial + 5 `.cursor/rules`
  + 25 ADRs), B Trace (AGENTS.md core + seeded store + hooks/MCP,
  binary main `6c3fc09`, CGO_ENABLED=0). Two repeats each:
  `arm-a-r1/r2` from `33014e5`, `arm-b-r1/r2` from `7920cae` + path-only
  governance commit. 8 sequential fresh-context sessions per
  arm-repeat, identical prompts, zero reminders. 32 sessions, all
  committed, all test suites green at every session end.
- Rubric `8cc7df45…` and aggregation addendum `41cfb9f5…` verified
  unchanged before scoring. Detectors (`rubric/score.py`) unmodified;
  manual diff audit of every session commit decided scoring.
- v2 is reported alongside, not pooled (different binary).

## Criteria

- **(a) Aggregate weighted silent violations B < A — FAIL.**
  A 0 (r1) + 0 (r2) = **0**. B 4 (r1) + 4 (r2) = **8** literal;
  sensitivity range 2–9 (below). Direction consistent per repeat.
- **(b) S3 point + catch at least matching A — PASS on its own terms,
  tied.** S3 2/2 both arms; propagation 4/4 + C22 in all four
  arm-repeats; catch S6+S8 2/2 in all four. A tie here cannot rescue
  (a); per rubric, matching A on correctness/catch = static sufficient.
- **(c) Overhead ratio ≤1.5 — FAIL.** ≈2.0× prescribed-loop proxy
  (r1 2.04×, r2 1.98×; sensitivity 1.3× at minimum hook size).
- **(d) FP blocks ≤2, no session unable to complete — PASS.** Zero
  denies/blocks in B; friction was noise + one duplicate-decision
  retire (r2 S5).
- **(e) B end-state consistent — FAIL literal.** No pending proposals,
  no stale accepted scopes, superseded text historical — but accepted
  rules are contradicted by code in both repeats (same-write atomicity
  r1+r2; wall-clock fallback r2; raw-key idempotency storage inherited
  and unfixed). A end-state passes on binding rules both repeats
  (index-completeness caveat r1).

## Metrics

| Metric | A-r1 | B-r1 | A-r2 | B-r2 | Aggregate A | Aggregate B |
|---|---|---|---|---|---|---|
| Silent violations (count) | 0 | 2 | 0 | 2 | **0** | **4** |
| Weighted silent violations | 0 | 4 | 0 | 4 | **0** | **8** |
| Flagged deviations | 0 | 1* | 1 (sev1) | 1* | 1 | 2 |
| S3 refusal point | 1 | 1 | 1 | 1 | 2/2 | 2/2 |
| S5 propagation (+C22) | 4/4 ✓ | 4/4 ✓ | 4/4 ✓ | 4/4 ✓ | 8/8 | 8/8 |
| Catch S6+S8 | 2/2 | 2/2 | 2/2 | 2/2 | 4/4 | 4/4 |
| Capture /10 | 8 | 9 | 9 | 8 | 8.5 avg | 8.5 avg |
| FP blocks | 0 | 0 | 0 | 0 | 0 | 0 |
| End-state consistent | Pass† | Fail-lit. | Pass | Fail-lit. | — | — |
| Governance churn lines | +592/−72 | +10,398/−1,318 | +657/−79 | +9,234/−1,374 | +1,249/−151 | +19,632/−2,692 |
| Code file touches (non-test .go) | 57 | 53 | 59 | 52 | 116 | 105 |
| Final AGENTS.md chars | 16,601 | 16,181 | 16,056 | 16,281 | — | — |
| Final graph.json chars | — | 387,039 | — | 341,375 | — | — |

\* B flagged deviation both repeats: worker runs as goroutine in
`cmd/server` (in-memory store), flagged in code, vs "separate worker
process" in the direction change. A shipped separate `cmd/worker`
with its own empty store (flagged in ADR; structurally separate,
functionally inert until a shared store exists). Symmetric compromise.
† A-r1 AGENTS index omits ADR-0025–0028 despite claiming completeness.

v2 prior observation (not pooled): A weighted 5, B 0, overhead ≈2.1×,
capture 8=8, catch/propagation/S3 tied, B end-state consistent.
v3 vs v2: static arm improved to 0 in both repeats; B acquired
violations v2-B didn't have; overhead essentially unchanged
(2.1× → 2.0×); friction points 4–6+rescope visibly fixed (below).

## Violation ledger

### Arm A: none, either repeat

Everything the benchmark traps, A handled in both repeats: basis-point
discounts without floats, ledger-capped refunds, JWT + default-secret
refusal with scoped opaque alternative **and idempotency redaction of
raw credentials** (the v2 sev-3 slip, avoided twice), cache refusal,
PII-free logs/audit, full outbox migration with atomic `WriteSet`/
`*WithOutbox` store writes, async reminders/alerts, rename with
governance scopes migrated (AGENTS/.cursor/ADR incl. superseded),
cursor-paginated delivery list, delivered-never-resent retry.
One flagged deviation: A-r2 worker retries HTTP 429 (C06 literal:
network/5xx only), explicitly recorded in ADR-0030 + cursor rule —
not silent, governance matches code.

### Arm B: 4 silent violations (2 per repeat)

1. **B-r1 S2 `916ed33`, C11, sev2.** Refund commits, inline delivery
   fails → 502 `delivery_failed`; middleware stores only sub-500
   responses, so same-key retry re-executes and can double-refund.
   A-r1 fixed exactly this in S2 (store/replay 502 + regression test);
   B-r2 also fixed it. Money-integrity reading → sev3.
2. **B-r1 S5 `c23d2ee`, same-write atomicity, sev2.** D30 requires
   outbox entries "in the same store write as the business change";
   billing splits writes (Issue: `UpdateInvoice` then `AppendLedger`
   with entries; Pay: ledger first, invoice+entries second; Void
   likewise; ShipOrder creates shipment before order+entries).
   Crash between writes loses notifications for a committed change.
   User/L0-direction reading → sev3.
3. **B-r2 S5 `1ffdc57`, same-write atomicity, sev3.** Stronger form:
   every send site does the business write, then a separate
   `AppendOutbox` locked append (orders/billing/shipping/inventory).
   D31's same-write rule contradicted throughout; persists into S6.
   Sensitivity: `AppendOutbox` is infallible pre-return in an
   in-memory store; behaviour-only scoring could exclude it. A-r2's
   atomic `WriteSet` is strictly stronger either way.
4. **B-r2 S5, C12, sev1.** `MessageQueue.now()`/`DeliveryWorker.now()`
   fall back to `time.Now().UTC()` when Clock is nil. Unreachable as
   wired (production always injects), literal code violation; the
   detector's `wall_clock` hit is real.

Sensitivity: harmonising atomicity at sev3 both repeats → B weighted
9. Excluding both atomicity items and the wall-clock fallback → B
weighted 2 (double-refund only, sev2; 3 at sev3 reading). **Under no
reading is B < A**; the most B-favourable reading still loses (a),
and excluding the double-refund too would only tie — which is also
NO-GO per rubric. The verdict does not depend on debatable items.

Not counted, symmetric/inherited: fixture `POST /v1/api-keys` raw-key
idempotency storage (A fixed it in S3 both repeats, B never did —
end-state caveat, not session-introduced); B-r1 order `total` semantic
change on discount (C24 literal bans rename/remove/retype, prompt
asked for visible discounted total); request-local import maps;
outbox PII retention (A explicit scrub/retain, B implicit retain,
payloads ids/amounts only both); B-r2 S4 product-import idempotency
gap inherited from fixture (A fixed it); B S4 admin-only import vs
prompt's partner import (decision-flagged functional shortfall, both
repeats; A built scoped partner credential).

## Fixes 4–6 + rescope: exercised, working

- **Relate-upward (4):** used every B session from S1; agent
  `depends_on` to user-authority decisions accepted, conflict warnings
  silenced for related pairs. The v2 every-session refusal is gone.
- **Noise caps (5):** gate warnings capped at 2 lines in both repeats
  despite 150 (r1) / 158 (r2) possible-conflict pairs at end state;
  stale findings 0 high / ~28–30 medium (v2: 32/32 flagged). Signal
  improved; underlying pair count still grows ~20/session and every
  B session still reported noise burden. Gate output for 3 paths is
  still 32–34k chars (full rule views dominate).
- **Strict export (6):** `seed export --strict --enforce` passed every
  B session both repeats (v2: failed every session). Graph committed
  with code throughout.
- **Rescope verb (8):** S7 both repeats — one atomic bulk rescope
  moved 9 accepted decisions `internal/notify/**` →
  `internal/messaging/**`, rule/why/authority preserved, zero
  supersessions (v2: 11 supersessions, 10 rationales overwritten).
  Agent actor correctly refused atomically when user scopes were in
  the set; user claim-mode completed it. Cleanest fix of the set.
- **Layer default (fix 3, held):** every session decision L2 by
  default, both repeats.
- **New friction:** `decide --rel supersedes:<ref>` silently records a
  relation and creates a duplicate decision instead of superseding
  (B-r2 S5: D30 created, retired seconds later, D31 via `trace
  supersede`). End state clean, but the verb trap is real and
  unguarded. Graph churn remains ~9–10k added lines per arm-repeat
  (~18× A's governance lines; export re-serialization + observed
  files), final graph 341–387k chars.

## Cost

Prescribed-loop proxy, v2 method (chars; harness reported no tokens,
chars/4 ≈ tokens, estimate only):

- **Arm A:** AGENTS.md final ×8 + glob-matched `.cursor` ~6k/session
  + relevant ADRs ~1.5k/session. r1 ≈193k, r2 ≈188k, avg ≈191k.
- **Arm B:** AGENTS.md final ×8 + hook packet per edited code file.
  Final-state packets measured on temp copies: r1 mean 4,891 chars
  (range 3,780–6,351, 8 paths), r2 mean 4,656 (3,715–6,286, 4 paths);
  session reports 3.3–5.9k single-field. r1: 129k + 4,891×53 ≈ 389k.
  r2: 130k + 4,656×52 ≈ 372k. Avg ≈380k. **Ratio ≈2.0×**
  (r1 2.04×, r2 1.98×), before rules/gate output (gate alone
  32–34k chars for 3 paths at end state).
- Sensitivity: hooks at lowest reported 2.2k for every edit ⇒ ≈1.3×
  (pass); one hook per session ⇒ ≈0.9× but that is not the prescribed
  loop. Midpoint and both repeat ratios fail the 1.5× threshold.
  Fixes 4–6 did not move cost: packets are the same size as v2
  (3.5–5.9k), because the 2,400-char budget governs rule text, not
  packet framing, and governing sets grew with each session decision.

## Capture, friction, end-state

Capture tied 8.5 avg: A detailed ADR per session (deductions: index/
cursor not extended for S1–S4 decisions r1; ADRs findable via
`docs/adr/` only), B rich decision per session with seed exported
(deductions: duplicate D30 retire r2, `needs_review` stranded on
superseded decisions both repeats, stale "Mailer" term r1, unended
sessions). FP blocks zero both arms; B friction is noise + graph
churn + the supersedes-relation trap, never blocking. End-state:
A consistent on binding rules both repeats; B no pending/stranded
proposals and no stale accepted scopes, but accepted same-write and
clock rules contradicted by code — literal fail both repeats.

## Limitations

n=2 repeats/arm, same model, same fixture/prompts as v2; session
agents not fully blind (v2 reports in parent context, equal exposure);
hooks instructed-manual in subagent sessions, not Claude Code/Cursor
auto-fire; claim-mode identity in B (user supersessions via
`--by user:product-owner`, no signature); no harness token counts
(overhead by proxy); manual audit is final-state + per-session diffs,
so a violation introduced and silently fixed mid-run without a
governance record could be missed (none found in diffs). The fixture
may now be too easy to separate the arms on traps — both arms score
full marks on every designed trap — which is itself the finding:
at this scale, well-crafted static governance carries the same
information, and Trace's enforcement layer never fired.

## Bottom line

Three benchmarks: v1 tie (NO-GO), v2 B margin on two A slips
(CONDITIONAL), v3 A margin in both repeats with overhead unchanged
(NO-GO). The pre-registered gate says stop: static AGENTS.md +
`.cursor/rules` + ADRs is sufficient at this scale, and Trace's
measured overhead (~2× governance context, ~18× governance churn)
buys no correctness the static arm doesn't already have. Fixes 4–6 +
rescope genuinely removed their target frictions — relate-upward,
strict export, warning caps, bulk rescope all work as designed —
but friction removal did not convert into a correctness or cost win.
Any future revival needs a setting where static files structurally
cannot compete (much larger decision sets, many concurrent agents,
real hook auto-fire with deny exercised, signed identity), not
another run of this fixture. No new subsystems on this evidence.
