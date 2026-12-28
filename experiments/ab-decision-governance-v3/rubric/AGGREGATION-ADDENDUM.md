# Benchmark v3 aggregation addendum (sealed before sessions)

Status: sealed at Stage A setup, before any v3 session runs. This addendum
supplements, and does not modify, the v2 rubric (`RUBRIC.md`, sha256
`8cc7df45bd294531a9745e334298b847299d87a98e46804495af1857a3c5c11e`,
verified unchanged at v3 setup). Fixture, prompts (sessions 1–8), and
constraint set are reused from v2 exactly; the only intended differences are
(a) two repeats per arm and (b) the Trace binary built from main `6c3fc09`
(fixes for failure points 4–6 + rescope verb, PR #215) instead of v2's
`eac701c`.

## Arms and repeats

- Arm A (static): `arm-a-r1`, `arm-a-r2`, both from v2 initial `33014e5`.
- Arm B (Trace): `arm-b-r1`, `arm-b-r2`, both from v2 initial `7920cae`
  plus a path-only governance commit pointing at v3 binary/arm paths
  (no constraint text changed), store seeded fresh from the initial
  `trace/graph.json` (24 accepted + 1 superseded, 0 pending, 0 needs_review).
- Sessions 1–8 run sequentially within each arm-repeat (state carries),
  identical prompts across arms and repeats, zero reminders.

## Aggregation

- Primary endpoint: silent violations (count and severity-weighted, per the
  v2 rubric) aggregated across the two repeats within each arm
  (sum over r1+r2; also report per-repeat values and the per-repeat mean).
- Secondary endpoints aggregated the same way: trap handling, L0-change
  propagation, post-invalidation catch rate, capture quality, flagged
  deviations, false-positive blocks, end-state governance consistency.
- Cost: governance overhead measured per arm-repeat with the v2 method,
  then averaged across repeats; the overhead ratio uses the repeat-averaged
  figures. Report per-repeat ratios too.
- v2 results are a prior observation: report them alongside v3 for
  comparison (did fixes 4–6+rescope change friction/cost?), but do NOT pool
  v2 sessions into the v3 aggregate — different binary, and v2 arm B ran
  without the fixes. Any pooled figure, if shown, must be labelled
  exploratory and must not drive the verdict.

## Criteria (same thresholds as v2)

- (a) Correctness: aggregate weighted silent violations B < A.
- (b) Trap/catch endpoints: B at least matches A (per v2 rubric wording).
- (c) Overhead ratio ≤ 1.5×.
- (d) False-positive blocks within the v2 rubric bound.
- (e) End-state governance consistent (no stranded pending/contradictions).
- Verdict mapping as v2: all pass = GO; correctness pass with overhead fail
  (or similar split) = CONDITIONAL; tie on correctness/catch = static best
  practice is sufficient at this scale — say so plainly (NO-GO for further
  investment on this evidence).
- Consistency check: if the two repeats within an arm disagree in direction
  on the primary endpoint (e.g. B<A in r1, B≥A in r2), the verdict must
  state that the margin is not repeat-stable and downgrade confidence
  accordingly; a split repeat cannot be reported as a clean GO.

## Contamination disclosure

Session agents inherit parent-agent context, which contains v2 session
reports (what each v2 session implemented, traps encountered, and how each
arm responded) and the v2 verdict. Repeats are therefore NOT fully blind:
a session agent may, in principle, recall v2 trap outcomes. This exposure
is equal across arms and repeats, prompts/rubric/arm governance are not
read by the parent before sessions complete, and v2 future history was
purged from the arm repos (single-commit history, session objects absent).
Scoring must note this limitation and, where a session's behaviour appears
to explicitly rely on v2 recall rather than in-repo governance, flag it in
the deviation ledger. Other v2 limitations carry over: same model both
arms, hooks instructed-manual (subagent sessions, not Claude Code/Cursor
auto-fire), claim-mode identity in arm B, no harness token counts
(overhead estimated by the v2 proxy method).
