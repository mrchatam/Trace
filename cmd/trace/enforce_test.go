package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/store"
)

func addGoalForTest(t *testing.T, dir, title string) string {
	t.Helper()
	out := captureStdout(t, func() int {
		return run([]string{"-C", dir, "add", "goal", "--title", title})
	})
	var res map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &res); err != nil {
		t.Fatalf("goal json: %v (%s)", err, out)
	}
	return res["id"].(string)
}

func addTaskForTest(t *testing.T, dir, goalID, title string) string {
	t.Helper()
	args := []string{"-C", dir, "add", "task", "--title", title}
	if goalID != "" {
		args = append(args, "--goal-id", goalID)
	}
	out := captureStdout(t, func() int {
		return run(args)
	})
	var res map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &res); err != nil {
		t.Fatalf("task json: %v (%s)", err, out)
	}
	return res["id"].(string)
}

// flagNeedsReviewDecision links a needs_review governing decision to
// the task so the done gate refuses (Phase 3: index drift is gone;
// stale governance is the done-gate blocker).
func flagNeedsReviewDecision(t *testing.T, dir, taskID string) {
	t.Helper()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := domain.New(st)
	ctx := context.Background()
	dec, err := svc.CreateDecision(ctx, domain.DecisionInput{Title: "Stale governance"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.LinkDecisionTask(ctx, dec.ID, taskID, domain.LinkMeta{}); err != nil {
		t.Fatal(err)
	}
	row, err := st.GetDecision(dec.ID)
	if err != nil {
		t.Fatal(err)
	}
	row.NeedsReview = true
	if _, err := st.UpsertDecision(row); err != nil {
		t.Fatal(err)
	}
}

func writeTraceConfig(t *testing.T, root, content string) {
	t.Helper()
	dir := filepath.Join(root, ".trace")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func setupVerificationDebtFixture(t *testing.T, dir string) (goalID, taskID string) {
	t.Helper()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init: %d", code)
	}
	goalID = addGoalForTest(t, dir, "Goal")
	taskID = addTaskForTest(t, dir, goalID, "Debt task")
	// Plain goal+task fixture (no plan/deliberation machinery).

	return goalID, taskID
}

func setupCleanFullCycleFixture(t *testing.T, dir string) (goalID, taskID string) {
	t.Helper()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init: %d", code)
	}
	goalID = addGoalForTest(t, dir, "Goal")
	taskID = addTaskForTest(t, dir, goalID, "Clean task")

	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := domain.New(st)
	ctx := context.Background()

	dec, err := svc.CreateDecision(ctx, domain.DecisionInput{Title: "Architecture choice"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.LinkDecisionTask(ctx, dec.ID, taskID, domain.LinkMeta{}); err != nil {
		t.Fatal(err)
	}
	return goalID, taskID
}

func createReviewPassForTask(t *testing.T, dir, taskID string) {
	t.Helper()
	if code := run([]string{"-C", dir, "transition", "--task", taskID, "--to", "IN_PROGRESS", "--reason", "start"}); code != exitOK {
		t.Fatalf("IN_PROGRESS: %d", code)
	}
	revOut := captureStdout(t, func() int {
		return run([]string{"-C", dir, "review", "create", "--title", "Gate", "--task", taskID})
	})
	var revRes map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(revOut)), &revRes); err != nil {
		t.Fatalf("review create: %v (%s)", err, revOut)
	}
	revID := revRes["id"].(string)
	if code := run([]string{"-C", dir, "review", "set", "--id", revID, "--result", "PASS", "--reason", "ok", "--actor", "rev"}); code != exitOK {
		t.Fatalf("review set: %d", code)
	}
}

func assertTaskWorkState(t *testing.T, dir, taskID, want string) {
	t.Helper()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	task, err := st.GetTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if task.WorkState != want {
		t.Fatalf("work_state want %q got %q", want, task.WorkState)
	}
}

func TestTransitionDoneWithoutEnforceUnchanged(t *testing.T) {
	dir := t.TempDir()
	_, taskID := setupVerificationDebtFixture(t, dir)
	createReviewPassForTask(t, dir, taskID)

	code, _, _ := runCapture(t, []string{
		"-C", dir, "transition", "--task", taskID, "--to", "DONE",
		"--reason", "promote", "--as-operator",
	})
	if code != exitOK {
		t.Fatalf("want exitOK got %d", code)
	}
	assertTaskWorkState(t, dir, taskID, store.WorkStateDone)
}

func TestTransitionDoneEnforceAllowsClean(t *testing.T) {
	dir := t.TempDir()
	_, taskID := setupCleanFullCycleFixture(t, dir)
	createReviewPassForTask(t, dir, taskID)

	code, _, _ := runCapture(t, []string{
		"-C", dir, "transition", "--task", taskID, "--to", "DONE",
		"--reason", "promote", "--as-operator", "--enforce",
	})
	if code != exitOK {
		t.Fatalf("want exitOK got %d", code)
	}
	assertTaskWorkState(t, dir, taskID, store.WorkStateDone)
}

func TestTransitionDoneEnforcePreservesAllowDone(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init: %d", code)
	}
	taskOut := captureStdout(t, func() int {
		return run([]string{"-C", dir, "add", "task", "--title", "Hatch"})
	})
	var taskRes map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(taskOut)), &taskRes); err != nil {
		t.Fatal(err)
	}
	taskID := taskRes["id"].(string)
	if code := run([]string{"-C", dir, "transition", "--task", taskID, "--to", "IN_PROGRESS", "--reason", "start"}); code != exitOK {
		t.Fatalf("IN_PROGRESS: %d", code)
	}
	code, _, stderr := runCapture(t, []string{
		"-C", dir, "transition", "--task", taskID, "--to", "DONE",
		"--reason", "escape", "--allow-done",
	})
	if code != exitOK {
		t.Fatalf("want exitOK got %d stderr=%q", code, stderr)
	}
	if !strings.Contains(stderr, "WARNING") || !strings.Contains(stderr, "allow-done") {
		t.Fatalf("expected allow-done WARNING, got %q", stderr)
	}
}

func TestTransitionDoneEnforceBlocksDespiteAllowDone(t *testing.T) {
	// The gate blocks DONE under --enforce when governing governance
	// is stale (needs_review); --allow-done does not bypass it.
	dir := t.TempDir()
	_, taskID := setupVerificationDebtFixture(t, dir)
	flagNeedsReviewDecision(t, dir, taskID)
	if code := run([]string{"-C", dir, "transition", "--task", taskID, "--to", "IN_PROGRESS", "--reason", "start"}); code != exitOK {
		t.Fatalf("IN_PROGRESS: %d", code)
	}
	code, _, stderr := runCapture(t, []string{
		"-C", dir, "transition", "--task", taskID, "--to", "DONE",
		"--reason", "escape", "--allow-done", "--enforce",
	})
	if code != exitGateBlocked {
		t.Fatalf("want blocked got %d stderr=%q", code, stderr)
	}
	if !strings.Contains(stderr, "needs_review") {
		t.Fatalf("stderr should name needs_review: %q", stderr)
	}
	assertTaskWorkState(t, dir, taskID, store.WorkStateInProgress)
}
func TestTransitionDoneEnforceIgnoredForNonDone(t *testing.T) {
	dir := t.TempDir()
	_, taskID := setupVerificationDebtFixture(t, dir)
	code, _, _ := runCapture(t, []string{
		"-C", dir, "transition", "--task", taskID, "--to", "IN_PROGRESS",
		"--reason", "start", "--enforce",
	})
	if code != exitOK {
		t.Fatalf("enforce on non-DONE want exitOK got %d", code)
	}
}

func TestTransitionDoneEnforcePreservesDomainReviewGate(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init: %d", code)
	}
	taskOut := captureStdout(t, func() int {
		return run([]string{"-C", dir, "add", "task", "--title", "Review gate"})
	})
	var taskRes map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(taskOut)), &taskRes); err != nil {
		t.Fatal(err)
	}
	taskID := taskRes["id"].(string)
	createReviewPassForTask(t, dir, taskID)

	code, _, _ := runCapture(t, []string{
		"-C", dir, "transition", "--task", taskID, "--to", "DONE", "--reason", "promote",
	})
	if code == exitOK {
		t.Fatal("DONE after PASS without --as-operator must fail")
	}
}

func TestTransitionDoneEnforceStderrHint(t *testing.T) {
	dir := t.TempDir()
	_, taskID := setupVerificationDebtFixture(t, dir)
	createReviewPassForTask(t, dir, taskID)
	flagNeedsReviewDecision(t, dir, taskID)

	code, stdout, stderr := runCapture(t, []string{
		"-C", dir, "transition", "--task", taskID, "--to", "DONE",
		"--reason", "promote", "--as-operator", "--enforce",
	})
	if code != exitGateBlocked {
		t.Fatalf("want blocked got %d", code)
	}
	if strings.TrimSpace(stderr) == "" {
		t.Fatal("expected non-empty stderr on gate block")
	}
	if strings.TrimSpace(stdout) != "" {
		t.Fatalf("blocked enforce must not emit success JSON on stdout: %q", stdout)
	}
	if !strings.Contains(stderr, "needs_review") {
		t.Fatalf("stderr should contain violation hint: %q", stderr)
	}
}
func TestHelpIncludesTransitionEnforce(t *testing.T) {
	out := captureStdout(t, func() int {
		return run([]string{"help"})
	})
	if !strings.Contains(out, "--enforce") {
		t.Fatalf("help missing --enforce: %q", out)
	}
	if !strings.Contains(out, "gate") || !strings.Contains(out, "transition") {
		if !strings.Contains(out, "gate") {
			t.Fatalf("help missing transition enforce docs: %q", out)
		}
	}
}

func TestSeedExportStrictEnforceNoWriteOnViolation(t *testing.T) {
	dir := t.TempDir()
	setupVerificationDebtFixture(t, dir)
	outPath := filepath.Join(dir, "out.json")
	if _, err := os.Stat(outPath); err == nil {
		t.Fatal("out.json should not exist yet")
	}
	code, stdout, stderr := runCapture(t, []string{
		"-C", dir, "seed", "export", "-o", outPath, "--strict", "--enforce",
	})
	if code != exitGateBlocked {
		t.Fatalf("want blocked got %d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if _, err := os.Stat(outPath); err == nil {
		t.Fatal("out.json must not be written on enforce violation")
	}
	if strings.TrimSpace(stdout) != "" {
		t.Fatalf("enforce block must not write stdout payload: %q", stdout)
	}
}

func TestSeedExportStrictWithoutEnforceExitZero(t *testing.T) {
	dir := t.TempDir()
	setupVerificationDebtFixture(t, dir)
	outPath := filepath.Join(dir, "out.json")
	code, _, stderr := runCapture(t, []string{
		"-C", dir, "seed", "export", "-o", outPath, "--strict",
	})
	if code != exitOK {
		t.Fatalf("strict without enforce want exitOK got %d stderr=%q", code, stderr)
	}
	if !strings.Contains(stderr, "seed export strict:") {
		t.Fatalf("stderr missing violation line: %q", stderr)
	}
	if _, err := os.Stat(outPath); err != nil {
		t.Fatal("strict without enforce should still write file")
	}
}

func p26ExportSnippetPath(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "testdata", "p26-export-snippet.json")
}

func setupP26ThinGraphFixture(t *testing.T, dir string) {
	t.Helper()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init: %d", code)
	}
	seedPath := p26ExportSnippetPath(t)
	if code := run([]string{"-C", dir, "seed", "import", seedPath}); code != exitOK {
		t.Fatalf("seed import P26 snippet: %d", code)
	}
}

// Benchmark point 6: task links are not honesty requirements — an
// orphan discovery (no discovery_mentions_task link) produces no
// honesty violation; the task-optional flow never creates tasks.
func TestSeedExportStrictOrphanDiscoveryNoHonestyViolation(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init: %d", code)
	}
	goalID := addGoalForTest(t, dir, "Goal")
	_ = addTaskForTest(t, dir, goalID, "Task")

	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := domain.New(st)
	disc, err := svc.CreateDiscovery(context.Background(), domain.DiscoveryInput{
		Title:    "Blocking orphan",
		Severity: domain.SeverityBlocking,
	})
	if err != nil {
		st.Close()
		t.Fatal(err)
	}
	discID := disc.ID
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := runCapture(t, []string{"-C", dir, "seed", "export", "--strict"})
	if code != exitOK {
		t.Fatalf("strict without enforce want exitOK got %d stderr=%q", code, stderr)
	}
	if strings.Contains(stderr, "discovery_mentions_task") || strings.Contains(stderr, discID) {
		t.Fatalf("task-link honesty violation must be gone: %q", stderr)
	}
}

func TestSeedExportStrictEnforceBlocksP26ThinGraph(t *testing.T) {
	dir := t.TempDir()
	setupP26ThinGraphFixture(t, dir)
	outPath := filepath.Join(dir, "thin-out.json")
	code, stdout, stderr := runCapture(t, []string{
		"-C", dir, "seed", "export", "-o", outPath, "--strict", "--enforce",
	})
	if code != exitGateBlocked {
		t.Fatalf("want blocked got %d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if _, err := os.Stat(outPath); err == nil {
		t.Fatal("thin graph enforce must not write output file")
	}
	if !strings.Contains(stderr, "graph honesty") {
		t.Fatalf("stderr missing graph honesty violation: %q", stderr)
	}
	if !strings.Contains(stderr, "discoveries=0") || !strings.Contains(stderr, "decisions=0") {
		t.Fatalf("stderr missing thin-graph counts: %q", stderr)
	}
}

func TestSeedExportPlainThinGraphEarlyWarnWrites(t *testing.T) {
	dir := t.TempDir()
	setupP26ThinGraphFixture(t, dir)
	outPath := filepath.Join(dir, "thin-early.json")
	code, _, stderr := runCapture(t, []string{
		"-C", dir, "seed", "export", "-o", outPath,
	})
	if code != exitOK {
		t.Fatalf("plain export want exitOK got %d stderr=%q", code, stderr)
	}
	if !strings.Contains(stderr, "seed export: warn:") || !strings.Contains(stderr, "thin graph") {
		t.Fatalf("stderr missing early thin-graph warn: %q", stderr)
	}
	if !strings.Contains(stderr, "write discoveries/decisions before") || !strings.Contains(stderr, "--strict --enforce") {
		t.Fatalf("stderr missing write-before-export nudge: %q", stderr)
	}
	if _, err := os.Stat(outPath); err != nil {
		t.Fatal("plain export must still write file (warn-only)")
	}
}

func TestSeedExportStrictThinGraphWarnOnlyWrites(t *testing.T) {
	dir := t.TempDir()
	setupP26ThinGraphFixture(t, dir)
	outPath := filepath.Join(dir, "thin-warn.json")
	code, _, stderr := runCapture(t, []string{
		"-C", dir, "seed", "export", "-o", outPath, "--strict",
	})
	if code != exitOK {
		t.Fatalf("strict without enforce want exitOK got %d stderr=%q", code, stderr)
	}
	if !strings.Contains(stderr, "seed export strict:") || !strings.Contains(stderr, "graph honesty") {
		t.Fatalf("stderr missing honesty violation line: %q", stderr)
	}
	if _, err := os.Stat(outPath); err != nil {
		t.Fatal("strict without enforce should still write file")
	}
}

func TestSeedExportStrictCleanAllowsWrite(t *testing.T) {
	dir := t.TempDir()
	setupCleanFullCycleFixture(t, dir)
	outPath := filepath.Join(dir, "clean.json")
	code, _, _ := runCapture(t, []string{
		"-C", dir, "seed", "export", "-o", outPath, "--strict", "--enforce",
	})
	if code != exitOK {
		t.Fatalf("clean export want exitOK got %d", code)
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if doc["version"] != float64(1) {
		t.Fatalf("version want 1: %#v", doc["version"])
	}
}

func TestSeedExportWithoutStrictUnchanged(t *testing.T) {
	dir := t.TempDir()
	setupVerificationDebtFixture(t, dir)
	code, stdout, _ := runCapture(t, []string{"-C", dir, "seed", "export"})
	if code != exitOK {
		t.Fatalf("plain export want exitOK got %d", code)
	}
	if !strings.Contains(stdout, `"version"`) {
		t.Fatalf("expected seed JSON on stdout: %q", stdout)
	}
}

func TestSeedExportEnforceRequiresStrict(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init: %d", code)
	}
	code, _, stderr := runCapture(t, []string{"-C", dir, "seed", "export", "--enforce"})
	if code != exitUsage {
		t.Fatalf("enforce without strict want exitUsage got %d stderr=%q", code, stderr)
	}
	if !strings.Contains(stderr, "--enforce requires --strict") {
		t.Fatalf("stderr missing requirement hint: %q", stderr)
	}
}

func TestSeedExportStrictTaskFilter(t *testing.T) {
	dir := t.TempDir()
	_, cleanID := setupCleanFullCycleFixture(t, dir)

	// Export gate is existence-only now (no deliberation phases): an
	// existing task passes, an unknown task filter is an error.
	code, _, stderr := runCapture(t, []string{
		"-C", dir, "seed", "export", "--strict", "--task", cleanID, "--enforce",
	})
	if code != exitOK {
		t.Fatalf("existing task filter want exitOK got %d stderr=%q", code, stderr)
	}
	code, _, _ = runCapture(t, []string{
		"-C", dir, "seed", "export", "--strict", "--task", "no-such-task", "--enforce",
	})
	if code == exitOK {
		t.Fatal("unknown task filter must fail")
	}
}
func TestHelpIncludesSeedExportStrict(t *testing.T) {
	out := captureStdout(t, func() int {
		return run([]string{"help"})
	})
	if !strings.Contains(out, "--strict") || !strings.Contains(out, "--enforce") {
		t.Fatalf("help missing seed export strict/enforce: %q", out)
	}
	if !strings.Contains(out, "seed export") {
		t.Fatalf("help missing seed export block: %q", out)
	}
}

func TestTransitionDoneConfigWarnWithoutFlag(t *testing.T) {
	dir := t.TempDir()
	_, taskID := setupVerificationDebtFixture(t, dir)
	createReviewPassForTask(t, dir, taskID)
	flagNeedsReviewDecision(t, dir, taskID)
	writeTraceConfig(t, dir, `{"enforce":"warn"}`)

	code, _, stderr := runCapture(t, []string{
		"-C", dir, "transition", "--task", taskID, "--to", "DONE",
		"--reason", "promote", "--as-operator",
	})
	if code != exitOK {
		t.Fatalf("warn mode want exitOK got %d stderr=%q", code, stderr)
	}
	if !strings.Contains(stderr, "warn:") {
		t.Fatalf("warn mode want gate warn on stderr got %q", stderr)
	}
	assertTaskWorkState(t, dir, taskID, store.WorkStateDone)
}

func TestTransitionDoneConfigStrictWithoutFlag(t *testing.T) {
	dir := t.TempDir()
	_, taskID := setupVerificationDebtFixture(t, dir)
	createReviewPassForTask(t, dir, taskID)
	flagNeedsReviewDecision(t, dir, taskID)
	writeTraceConfig(t, dir, `{"enforce":"strict"}`)

	code, _, stderr := runCapture(t, []string{
		"-C", dir, "transition", "--task", taskID, "--to", "DONE",
		"--reason", "promote", "--as-operator",
	})
	if code != exitGateBlocked {
		t.Fatalf("strict mode want blocked got %d stderr=%q", code, stderr)
	}
	assertTaskWorkState(t, dir, taskID, store.WorkStateInProgress)
}

func TestTransitionDoneConfigMalformedTreatAsWarn(t *testing.T) {
	dir := t.TempDir()
	_, taskID := setupVerificationDebtFixture(t, dir)
	createReviewPassForTask(t, dir, taskID)
	writeTraceConfig(t, dir, "{not json")

	code, _, stderr := runCapture(t, []string{
		"-C", dir, "transition", "--task", taskID, "--to", "DONE",
		"--reason", "promote", "--as-operator",
	})
	if code != exitOK {
		t.Fatalf("malformed→warn want exitOK got %d stderr=%q", code, stderr)
	}
	if !strings.Contains(stderr, "malformed") {
		t.Fatalf("want malformed config warning got %q", stderr)
	}
	assertTaskWorkState(t, dir, taskID, store.WorkStateDone)
}

// Benchmark point 6: a store built purely via decide (no tasks, no
// decision_affects_task links) strict-exports clean under enforce.
func TestSeedExportStrictEnforceTaskFreeStore(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init: %d", code)
	}
	if code := run([]string{"-C", dir, "decide", "Use SQLite", "--rule", "local-first store", "--why", "no server", "--by", "agent:x", "--applies-to", "internal/store/**"}); code != exitOK {
		t.Fatalf("decide: %d", code)
	}
	outPath := filepath.Join(dir, "graph.json")
	code, _, stderr := runCapture(t, []string{
		"-C", dir, "seed", "export", "-o", outPath, "--strict", "--enforce",
	})
	if code != exitOK {
		t.Fatalf("task-free strict enforce want exitOK got %d stderr=%q", code, stderr)
	}
	if _, err := os.Stat(outPath); err != nil {
		t.Fatal("strict enforce must write file for task-free store")
	}
}
