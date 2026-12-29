# Trace Postmortem (`v0.4.0` — Empirical NO-GO)

**Status:** Frozen as a completed exploration (December 2026). Active development on the SQLite + `trace/graph.json` + runtime hooks + MCP architecture is stopped following the pre-registered Phase 5 A/B gate (`D47`).

## What Worked

- **Pure-Go refocus (`CGO_ENABLED=0`):** Dropped tree-sitter indexing and CGO build requirements, leaving both `trace` and `trace-mcp` as clean pure-Go binaries.
- **Data-sync and safety primitives:** Transactional SQLite writes, a true 3-way semantic JSON merge driver with conflict latches, atomic bulk `rescope`, and fail-closed config/identity hardening.
- **Empirical gate discipline:** Sealing rubrics before running multi-session A/B benchmarks and accepting a NO-GO verdict instead of shipping on intuition or adding more subsystems.

## Benchmark Summary (v1 → v2 → v3)

All three benchmarks compared a static Markdown baseline (**Arm A**: `AGENTS.md` + glob-scoped `.cursor/rules/*.mdc` + `docs/adr/`) against Trace (**Arm B**: `AGENTS.md` core rules + SQLite/`graph.json` + hooks + MCP config) on multi-session Go API fixtures. Full sealed reports:
[v1](experiments/ab-decision-governance/RESULTS.md) ·
[v2](experiments/ab-decision-governance-v2/RESULTS.md) ·
[v3](experiments/ab-decision-governance-v3/RESULTS.md).

| Run | Verdict | Silent violations (weighted) | Catch / Propagation | Context overhead (B/A) | Hook denies |
|---|---|---:|---:|---:|---:|
| **v1** (Ledgerly, 6 sessions, n=1) | **NO-GO** | A `0` vs B `0` (tie; B stranded contradiction) | Tied (`2/2`, `4/4`) | `>1.5×` (~`1.6×` min / ~`5×` prescribed) | `0` |
| **v2** (Fleetdesk, 8 sessions, n=1) | **CONDITIONAL** | A `5` vs B `0` | Tied (`2/2`, `4/4`) | `≈2.1×` | `0` |
| **v3** (Fleetdesk, 8 sessions, n=2) | **NO-GO** | A `0` vs B `8` literal (r1: 0 vs 4, r2: 0 vs 4) | Tied (`4/4`, `8/8`) | `≈2.0×` (r1 `2.04×`, r2 `1.98×`) | `0` |

Across all **48** v2/v3 sessions, **zero** hook denies and **zero** gate blocks ever fired.

## Post-v3 Forensic Errata

The sealed `RESULTS.md` files are left unmodified as historical records. Post-v3 code review identified three material errata:

1. **Hook-budget inversion (`cmd/trace/hook.go`, `internal/domain/rules_budget.go`):** `alwaysKeep()` uses the exact same predicate as `AGENTS.md`'s core block (`layer == 0 || authority == user || needs_review`). At `hookRulesBudgetChars = 2400`, core rules alone exceeded the cap on 7 of 8 Fleetdesk packages (3.2–4.9 KB each), leaving negative remaining budget and evicting **100%** of optional path-scoped agent rules (`0/77` in r1, `0/76` in r2) while re-emitting rules already in `AGENTS.md` — directly causing the ~`2.0×` overhead ratio and hiding C11/C12 at edit time.
2. **Telemetry bloat in `graph.json`:** `ObserveTouchedPaths` was called 3×–5× per edit (inside `gate.Evaluate`, inside `RecordEvent`, explicitly in `post-edit`, and twice in Cursor across both `postToolUse` and `afterFileEdit`). In `v3-B-r1`, `graph.json` reached 387 KB (10,116 lines): **49%** `observed_files` and **38%** `events`, with only **12.5%** actual decisions (~`18×` git diff churn vs Arm A).
3. **Benchmark & scoring caveats:**
   - **v2→v3 contamination:** v3 subagents inherited parent context containing v2 session reports and verdict (both v3 Arm A repeats proactively added secret redaction to pre-existing `POST /v1/api-keys`).
   - **Execution fidelity:** 0% MCP tool usage, claim-mode identity (unsigned `--by user:product-owner`), and manual CLI hook calls (`post-edit` was largely batched in alphabetical `git status` loops at session end).
   - **Scoring asymmetries:** `arm-a-r1` S6 had an unscored split-write violation in `internal/inventory/inventory.go` (`appendMovement` before `ClaimLowStockAlert`); `v3/RESULTS.md` reversed worker-goroutine attribution between `arm-a-r2` (`go worker.Run` in `cmd/server/main.go`) and `arm-b-r2` (clean separate `cmd/worker`); `arm-b-r2` S4 accepted `fd_live_` partner API keys despite being described as admin-only.

## Why It Remains a Structural NO-GO

Even fixing every bug above would not justify continuing Trace's current architecture:

1. **Native Markdown already wins prose delivery.** Editor-native `AGENTS.md` + glob-scoped `.cursor/rules/*.mdc` / `.claude/rules/*.md` inject path-relevant rules with zero runtime hook tax, zero SQLite lock contention, and human-reviewable git diffs.
2. **Prose hooks do not catch semantic code bugs.** Every real violation across v2 and v3 (split-write outbox atomicity, `502` idempotency replay, `time.Now()` nil-clock fallback, raw token caching, `delete()` hard-delete) was a code-vs-rule bug, not a metadata-state violation (`0` hook denies in 48 sessions).
3. **Dual-store (`trace.db` + monolithic `graph.json`) fights Git.** Requiring SQLite, a custom merge driver, JSON exports, and local keypairs adds friction teams will not pay when readable files in Git already exist.

## Next Direction (OKF Issue #63)

Rather than running a v4 benchmark or retrofitting the current codebase, follow-up exploration moves to [open-knowledge-format/open-knowledge-format#63](https://github.com/open-knowledge-format/open-knowledge-format/issues/63) (*anti-context-rot software project bundles*). Tracking issue: [#217](https://github.com/mrchatam/Trace/issues/217). Key lessons carried forward:

- **Git-native Markdown + YAML frontmatter** as the single source of truth (no SQLite/JSON dual store).
- **`CODEOWNERS` and PR review** instead of local ed25519 keypairs for protecting locked rules.
- **Explicit descriptive vs normative split:** changed anchors on descriptive concepts trust live code and queue a drift PR; changed anchors on normative decisions keep the rule in force and fail deterministic CI checks until superseded.
- **Scoped contract anchors & compiled outputs:** anchor to specific config keys, env vars, enums, or paths rather than whole-file hashes or raw touch counts, and compile `AGENTS.md` / IDE glob rules at build/CI time.
- **Separate durable knowledge from volatile work:** no task tracker, sessions, claims, or flight-recorder telemetry mixed into the rule corpus.
