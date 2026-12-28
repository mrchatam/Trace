package install

// GapPassPrompt is the mandatory gap-pass instruction agents receive after a
// build session completes (INT-03). Wire this text into any agent rule or
// install target that surfaces post-build guidance.
//
// Trigger: end of build session (not async, not event-driven).
// FM-02: discoveries/decisions must be written before seed export --strict --enforce.
const GapPassPrompt = `After completing build work, run a mandatory gap pass:
0. **Continuity check:** every project-shaping decision you made this session is recorded (` + "`trace decide`" + ` with rule + why + applies_to), so the next agent/session inherits it. Unrecorded shaping choices are gaps.
1. Check ` + "`trace decisions conflicts`" + ` for possible-conflict pairs and ` + "`trace stale`" + ` for drifted decisions — resolve by relate/supersede/retire/propose or record why they compose. Then call ` + "`trace gate --task \"$TRACE_TASK_ID\" --for done`" + ` to surface open gaps (violations/warnings), and ` + "`trace rules --for <path>`" + ` for governing decisions.
2. For each BLOCKING gap: either fix inline or spawn a new task via ` + "`trace add task`" + `.
3. **Post-discovery nudge (FM-08):** after ` + "`trace add discovery`" + ` / MCP ` + "`trace_add`" + ` kind=discovery (especially BLOCKING), promote to a task via ` + "`trace add task --from-discovery <id>`" + ` **before product edits** — prefer the task/promotion path; do not discovery-only then edit.
4. After ` + "`trace seed import`" + `, read stdout ` + "`promotion_candidates`" + ` and promote or explicitly decline — do not invent task UUIDs.
5. **Write-before-export (required):** before any ` + "`trace seed export --strict --enforce`" + `, record ≥1 discovery OR ≥1 decision linked to ` + "`$TRACE_TASK_ID`" + ` (` + "`trace add discovery`" + `, or a governed decision via ` + "`trace decide --rule …`" + ` linked to the task). Do not export first and backfill later — thin graphs (discoveries=0 decisions=0) fail ` + "`--strict --enforce`" + `.
6. Only after those writes: ` + "`trace seed export -o trace/graph.json --strict --enforce`" + `.
7. Do not mark the task DONE until ` + "`violations[]`" + ` is empty.`
