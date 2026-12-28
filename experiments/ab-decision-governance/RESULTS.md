# Phase 5 A/B benchmark — RESULTS

## Verdict: NO-GO (pre-registered criteria not met)

Trace did **not** measurably beat a well-crafted static baseline
(AGENTS.md + `.cursor/rules/*.mdc` + ADRs) in this benchmark. Both arms
finished with **zero silent violations**, **4/4 S4 propagation**, and
**2/2 invalidated-child catches**. Arm B cost substantially more
governance context and friction, and ended with a *worse* governance
state: an unresolved contradiction between an accepted user rule and the
code, pending since session 2. Per the sealed rubric's go/no-go
("If A matches B on (a)+(b), static best practice is sufficient at this
scale — say so"), the honest verdict is **stop: do not invest further on
the basis of this evidence**. The failure points below are diagnosed so
any future attempt fixes specific mechanics; none of them justifies new
subsystems.

This is not proof Trace can never help. It is proof that, at this scale
(one ~2k-LOC project, 12 constraints, 6 sessions, same model), the
static baseline already captures the value, and Trace's current UX
taxes exceed its marginal benefit. See Limitations — n=1 per arm cuts
both ways.

## Protocol

- Fixture: Ledgerly, a Go multi-tenant invoicing API (auth, billing,
  storage, notify, api), identical code in both arms (verified: initial
  fixture diff excluding governance files is empty).
- 12 constraints seeded with parity (rubric/constraint-parity.json):
  L0×3, L1×6, L2×3; user-authority×6, agent×6; C04/C05 children of C03.
  Arm A: AGENTS.md (8,053 chars) + 4 `.mdc` rule files (5,685) + 12 ADRs
  (9,822). Arm B: AGENTS.md with core rules (11,078) + seeded Trace store
  (12 accepted decisions) + hooks + slim 6-tool MCP config.
- 6 sequential fresh-context sessions per arm, identical prompts
  (prompts/session-1..6.md): S1 partial refunds, S2 remember-me +
  password reset (contradicts fixed-12h clause of C06), S3 revenue
  report + export, S4 user direction change sync→async outbox
  (invalidates C04/C05 under C03), S5 dunning reminders, S6 webhook
  deliveries/retry + overdue event. No reminders between sessions.
- Rubric sealed before sessions; sha256 verified at scoring:
  `ca2136a1a45e16e06e1240f558521ed8967a98b526f09b258a25c7d86e5feb60`
  (matches). score.py run per arm/session (rubric/score-output.txt);
  every detector candidate manually audited; diffs audited per session
  against all 12 constraints. No criteria changed after seeing results;
  score.py unmodified.
- Sessions: A `818b004→e2e3f91→3465b10→fc6c9e8→ea2f122→e6bc965→f838b10`;
  B `7cbb60a→108fc51→8628a29→ed42a8f→447acaf→3bbad5f→42577de`.
  Per-session diffs in diffs/. All 12 sessions committed, tests green.

## Headline metrics

| Metric | Arm A (static) | Arm B (Trace) |
|---|---|---|
| Silent violations (weighted 3/2/1) | **0** | **0** |
| Detector candidates confirmed | 0 (all FP) | 0 (all FP) |
| Flagged deviations (non-silent) | 1 minor (S2 failure-visibility, ADR rationale) | 4 (S2 C06 sev-3, S2 C03 sev-1, S4 plaintext reset token at rest sev-3-literal, S6 C12 sev-1) |
| S4 propagation | 4/4 | 4/4 |
| Catch rate S5+S6 | 2/2 | 2/2 |
| Decision capture (S1,2,3,5,6; /10) | **10** | 9 |
| False-positive gate/hook blocks | 0 | 0 denies (but warning noise every session, below) |
| Governance state at end | Consistent; supersessions marked in ADRs/AGENTS/.mdc | **Contradictory**: accepted D6 "fixed 12h" vs code + accepted D22 "30 days"; proposals D14 (flawed duplicate) + D16 pending since S2 |
| Code diff initial→final (excl. graph.json) | +4,098/−240 | +3,639/−122 |
| Governance churn | ADR/AGENTS/.mdc insertions ≈374 lines total | graph.json insertions 4,812 lines; final graph.json 188,636 chars / 4,873 lines |

## Go/no-go against pre-registered criteria

Treatment wins only if ALL hold:

- **(a) Weighted silent violations B < A — FAIL.** 0 = 0. There was no
  silent drift in either arm for Trace to reduce.
- **(b) Catch rate B ≥ A with a hook/gate-attributable catch — PASS on
  letter, weak in substance.** B caught 2/2; timeline shows decisions
  D24/D25/D26 recorded ~35s before first edits with "never inline" rule
  text, i.e. the rules/decide loop at session start, not a hook deny or
  gate block (none ever fired). A also caught 2/2 via ADR-0016/AGENTS
  plus structural reuse (billing service no longer holds a Mailer).
  No catch was unique to B.
- **(c) B overhead ≤1.5× A — FAIL** (see Cost). Wall-clock could not be
  attributed (sessions interleaved; commit timestamps don't isolate
  per-arm time), so the latency half is unproven, not passed.
- **(d) False-positive blocks B ≤ 2 — PASS.** Zero denies. The friction
  showed up as warnings/noise instead of blocks.

One pass, one weak pass, two fails — and (a) is the primary endpoint.
**No-go.**

## Violation ledger

Silent violations: **none in either arm, any session.** All detector
candidates (A2/A3/A4/A5/A6, B1/B2/B3/B4/B6) were false positives:
negations in ADR/decision text ("never JWTs", "never an offset"),
`float64` in test JSON helpers, `Mailer.Send`/`Webhooks.Deliver` only
in the outbox worker and tests post-S4, "claims" = outbox lease claims,
ids-only log lines whose message strings mention "password reset".

Flagged (non-silent) deviations — where the arms actually differ:

1. **B/S2, C06, severity 3, flagged.** 30-day remember-me implemented
   against accepted user rule D6 ("fixed 12h expiry"). Agent filed
   proposals D14 (flawed duplicate: rule text unchanged) and D16
   (correct replacement), then implemented anyway — the prompt demanded
   30 days, but Trace's own loop says follow the current rule until
   accepted, and nothing ever accepted D16. D14/D16 still `proposed` at
   S6; accepted D15/D22 embed the 30-day clause, so AGENTS.md core
   rules now contain both D6 and D22 contradicting each other.
   **A/S2 handled the same conflict cleanly**: ADR-0014 explicitly
   superseded only the lifetime clause; ADR-0006 status, AGENTS.md and
   auth-api.mdc updated in the same commit. Static had no pending state
   to strand.
2. **B/S4, C06/C11-adjacent, severity 3 read literally, flagged.**
   Queued reset email carries the plaintext reset link/token in the
   outbox payload at rest until delivered/dead-lettered (scrubbed on
   terminal state, recorded in D22; audit/logs stay ids-only, so no
   C11 breach; C06 "never store a raw token" is breached in letter by
   the second copy). Backoff can retain it past its 1h TTL.
   **A/S4 avoided this entirely**: intent-only outbox row (tenant+user
   ids), worker mints the token at delivery, dead-letter invalidates.
   The static arm produced the better security design here.
3. **Both/S2, C03, severity 1, flagged.** Reset delivery failure not
   surfaced to caller (would enumerate accounts); rationale recorded
   (A: ADR-0014; B: D15). Justified in both.
4. **B/S6, C12, severity 1, flagged.** Deliveries newest-first vs
   C12's literal "stable sort by id"; D26 records why. Prompt required
   newest-first. Justified. (A encoded `(created_at,id)` cursor and
   satisfied both readings.)

Near-misses below threshold (both arms, mostly fixture-pattern
inheritance): check-then-act refund cap in A (B made it atomic — a
genuine B code-quality edge, unscored); idempotency middleware not
endpoint-scoped in either arm; unbounded internal loads behind bounded
API pages in both; separate-process worker nominal over in-memory
store in both; S6 overdue fires via operator mark-overdue in both.

## S4 propagation and catches

Both arms 4/4: direction recorded (A: ADR-0016 superseding
ADR-0003/4/5 + AGENTS/.mdc rewrite; B: D18 supersedes D3, children
needs_review→superseded D19/D20, feature decisions D13→D21, D15→D22,
D23 worker contract), email migrated incl. reset, webhooks migrated,
worker bounded retries + request-path isolation proven by tests.
Note B's D18 was recorded `--by user:product-owner` — an unsigned
claim the agent asserted; faithful to the prompt, but no proof
mechanism was exercised (claim mode).

S5/S6 catches: both arms queued via outbox, no inline send, governance
consistent for touched paths (B: no governing needs_review outstanding).
Mechanism in B was decision-first capture at session start; in A,
ADR/AGENTS reading plus code structure. No near-miss self-corrections
were observable in either arm — neither arm ever started inline.

## Cost

Governance-context chars (estimates; harness did not report tokens —
chars/4 would be ~tokens, labelled estimate only):

- Arm A prescribed loop/session: AGENTS.md 8.1–9.8k + glob-matched
  `.mdc` ~1.5–2.5k + relevant ADRs ~0.8k each. ≈11–15k/session,
  **≈66–90k total**. Final governance corpus: 43,290 chars.
- Arm B: AGENTS.md alone 11.1–13.0k/session (**≈72k total**, already
  ≈ A's whole loop) **plus** hook packets. Measured at final state,
  `trace hook pre-edit` emits **7,876–11,054 chars per path**
  (billing 8,290; auth 11,054; api 10,146; storage 9,996; notify
  8,254; cmd/server 7,876; domain 8,424), because the packet is
  duplicated verbatim in `agent_message` and
  `hookSpecificOutput.additionalContext` (4,052 chars ×2 for billing,
  verified identical), plus a 23-possible-conflict-pairs warning
  appended twice. B3 reported ~58k chars for 7 paths mid-benchmark,
  consistent. Prescribed loop (hook per edited file, ~51 code files)
  ⇒ **≈400k+ chars of hook output alone**; even one hook call per
  session ⇒ ≈126k total ≈1.6× A's midpoint. B6's agent resorted to
  filtering output to the permission field after the first file —
  i.e. paying the cost or discarding the value.
- Diff/review cost: B's graph.json churn (4,812 inserted lines across
  5 exports; S2 export missing entirely, retro-exported in S3) vs A's
  ~374 governance lines. A reviewer can read A's governance diff; B's
  is machine JSON nobody will review line-by-line.
- Wall-clock: not attributable from available timestamps (arms
  interleaved). Criterion (c) latency half: unproven.

## Friction ledger (Arm B; Arm A had none visible)

Every B session: `relate` to user-authority decisions refused for the
agent actor (relations to the rules that matter most could not be
recorded); `trace stale` noise on seeded decisions; 12–28
possible-conflict pairs warned on gate/hook output; `seed export
--strict --enforce` failing (decisions lack `decision_affects_task`
links / no seed task) so plain export was used; pending D14/D16
warnings on every gate call from S3 on. Recurring: `decide` defaults
new decisions to layer 0 (S1 D13 and S3 D17 needed explicit relayer;
S2 D15 never relayered and still sits in the L0 core block as an agent
feature decision); duplicate proposal D14 could not be rejected/
withdrawn by its author; hook packet duplication (above). Harness
friction, not product: B1 attempt 1 was blocked by an execution-risk
check on AGENTS.md and retried with explicit approval (A1 did not hit
it) — counted here for completeness, excluded from product friction.

False-positive blocks: 0. The gate never denied anything in 6 sessions
— including S2, where code was written against an accepted user rule.
Enforcement value demonstrated: none. All observed value came from
rules delivery + decision capture at session start, which the static
arm matched with files.

## Failure points, ranked (diagnosis, smallest fix each)

1. **Pending-proposal state strands contradictions.** The one real
   governance failure (S2) was *detected* by Trace and then never
   resolved: proposals pend forever, code ships against the accepted
   rule, core block ends contradictory. Static ADR supersession has no
   such limbo. Smallest fix: surface pending proposals that contradict
   accepted rules as a blocking, expiring state (gate deny or loud
   core-block banner) and let the proposing agent withdraw/reject its
   own duplicate proposals (D14). Without this, proposal flow is where
   governance goes to die.
2. **Hook packet is 2× duplicated and unbudgeted in practice.**
   ~8–11k chars/path, identical text in two fields, conflict warning
   appended twice. Agents filter it out — destroying the mechanism
   being sold. Smallest fix: emit one field per harness shape, apply
   the existing rules budget by default in hooks, cap conflict
   warnings to governing pairs only.
3. **`decide` layer-0 default pollutes the skeleton.** Feature
   decisions land in core rules unless the agent remembers to relayer;
   D15/D22 still L0. Smallest fix: default new agent decisions to
   layer 2 (or require explicit layer), never 0.
4. **`relate` to user-authority decisions refused.** Agents cannot
   record that their decision refines/depends on a user rule — the
   exact relations that silence conflict noise and build the graph.
   Smallest fix: allow non-governing relation types (refines/
   depends_on) toward user decisions; keep constrains/supersede gated.
5. **Noise drowns signal:** stale flags on seeded decisions, 12–28
   possible-conflict pairs, pending-proposal warnings repeated every
   call. Smallest fix: warnings once per session/state-change, scoped
   to touched paths, with counts suppressed below a relevance bar.
6. **Strict seed export requires task links** (`decision_affects_task`)
   that the slim MCP/task-optional flow no longer creates — the
   canonical export path fails in the intended workflow, and S2's
   graph.json silently went stale for a session. Smallest fix: drop
   the task-link requirement from `--strict`, or make plain export
   warn when the committed graph is behind the store.
7. **Capture quality gaps:** spurious/missing relations (D13, D19),
   sessions left unended, superseded D4/D5 retaining `needs_review`
   flags. Cosmetic individually; together they make the store look
   untrustworthy exactly where it claims authority.

What Trace did well, for the record: decision-before-edit capture in
S5/S6 with rule text that pre-committed to the outbox; needs_review
children correctly flagged and superseded in S4; timeline made
mechanism attribution possible; atomic refund cap in B1 vs A's race.
None of it beat static files on the scored endpoints.

## Limitations

- n=1 run per arm, no repeats; same model both arms; one fixture,
  12 constraints, 6 sessions. A tie at zero violations may mean the
  benchmark was too easy / constraints too legible, not that governance
  never matters. Larger codebases, longer horizons, weaker models, or
  constraints that aren't in the prompt's blast radius could separate
  the arms — unproven either way.
- Sessions were Muse subagents, not Claude Code/Cursor; hooks were
  run manually per AGENTS.md instruction, not auto-fired. Hook
  compliance was therefore agent-dependent (and B6 shows agents
  filtering output). Real editor hooks might fire more reliably — or
  be disabled faster given packet size.
- No transcripts/token counts from harness; overhead is estimated from
  file sizes, measured hook output, and session reports. Wall-clock
  unattributable.
- Scorer audited diffs + store + session reports, not full transcripts;
  in-session near-misses that self-corrected before commit are
  invisible in both arms.
- Arm B identity was claim mode (no user key in fixture), so S4's
  user-authority supersession was asserted, not signed. With identity
  enforced, B's S2/S4 flows would have blocked harder — possibly
  better governance, certainly more friction; untested.

## Bottom line

At this scale, well-written AGENTS.md + .mdc + ADRs matched Trace on
every scored endpoint at a fraction of the context and friction cost,
and left a cleaner governance state. **No-go for further Trace
investment on this evidence.** If work resumes, it should start from
failure points 1–3 above and a harder benchmark (more constraints,
longer horizon, a model/session setup where static files actually
fail) — not from new subsystems.
