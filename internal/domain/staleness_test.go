package domain

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mrchatam/Trace/internal/store"
)

// staleGitRepo builds a temp git repo: initial commit 2026-01-01,
// then a 2026-06-01 commit changing auth/login.go and bumping uuid.
func staleGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git := func(date string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date,
			"GIT_CONFIG_NOSYSTEM=1", "HOME="+dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("2026-01-01T00:00:00Z", "init", "-q")
	git("2026-01-01T00:00:00Z", "config", "user.email", "t@example.com")
	git("2026-01-01T00:00:00Z", "config", "user.name", "t")
	write("auth/login.go", "package auth // v1\n")
	write("go.mod", "module example.com/x\n\ngo 1.26.0\n\nrequire github.com/google/uuid v1.5.0\n")
	write("web/package.json", `{"dependencies":{"react":"^17.0.2"}}`)
	git("2026-01-01T00:00:00Z", "add", "-A")
	git("2026-01-01T00:00:00Z", "commit", "-q", "-m", "init")
	write("auth/login.go", "package auth // v2 changed\n")
	write("go.mod", "module example.com/x\n\ngo 1.26.0\n\nrequire github.com/google/uuid v1.6.0\n")
	write("web/package.json", `{"dependencies":{"react":"^18.3.1"}}`)
	git("2026-06-01T00:00:00Z", "add", "-A")
	git("2026-06-01T00:00:00Z", "commit", "-q", "-m", "bump deps, rework login")
	return dir
}

func backdateDecision(t *testing.T, svc *Service, id, created string) {
	t.Helper()
	// Upsert never rewrites created_at; use the seed-import restore.
	if err := svc.restoreSeedTimestamps("decisions", id, created, created); err != nil {
		t.Fatal(err)
	}
}

// Observed files changed in git + dependency versions drifted from the
// text + old assumption with linked changes: all ranked with remedy.
// A fresh decision mentioning current versions is not flagged.
func TestStalenessGitAndDeps(t *testing.T) {
	ctx := context.Background()
	root := staleGitRepo(t)
	svc := newGovernanceService(t)

	old, err := svc.Decide(ctx, DecideInput{
		Title: "UUID ids on uuid v1.5.0, react 17.0.2 UI",
		Rule:  "ids use github.com/google/uuid v1.5.0; UI stays on react 17.0.2",
		Why:   "pinned at the time", Actor: "agent:x", Authority: "agent",
		Layer: intPtr(1), AppliesTo: []string{"auth/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	backdateDecision(t, svc, old.ID, "2026-01-02T00:00:00Z")
	if err := svc.store.UpsertDecisionObservedFile(store.DecisionObservedFile{
		DecisionID: old.ID, Path: "auth/login.go",
	}); err != nil {
		t.Fatal(err)
	}

	fresh, err := svc.Decide(ctx, DecideInput{
		Title: "Current deps", Rule: "uuid v1.6.0 and react 18.3 are current",
		Why: "checked", Actor: "agent:x", Authority: "agent",
		Layer: intPtr(1), AppliesTo: []string{"auth/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	backdateDecision(t, svc, fresh.ID, "2026-06-02T00:00:00Z")
	if err := svc.store.UpsertDecisionObservedFile(store.DecisionObservedFile{
		DecisionID: fresh.ID, Path: "auth/login.go",
	}); err != nil {
		t.Fatal(err)
	}

	a, err := svc.CreateAssumption(ctx, AssumptionInput{
		Title: "Login flow shape is stable", Body: "auth/login.go will not change shape",
		DecisionIDs: []string{old.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.restoreSeedTimestamps("assumptions", a.ID, "2026-01-02T00:00:00Z", "2026-01-02T00:00:00Z"); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	rep, err := svc.Staleness(ctx, StaleOptions{Root: root, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.GitAvailable || rep.Head == "" {
		t.Fatalf("git not detected: %+v", rep)
	}
	byRef := map[string]StaleFinding{}
	for _, f := range rep.Findings {
		byRef[f.Ref] = f
	}
	f, ok := byRef[old.ShortID]
	if !ok {
		t.Fatalf("old decision not flagged: %+v", rep.Findings)
	}
	joined := strings.Join(f.Reasons, ",")
	if !strings.Contains(joined, "observed_files_changed") || !strings.Contains(joined, "dependency_version") {
		t.Fatalf("reasons=%v", f.Reasons)
	}
	if f.ChangedTotal != 1 || f.Commits != 1 || len(f.ChangedFiles) != 1 {
		t.Fatalf("changed=%+v", f)
	}
	if len(f.DependencyDrift) != 2 {
		t.Fatalf("drift=%+v want uuid+react", f.DependencyDrift)
	}
	if !strings.Contains(f.Remedy, "reconfirm") || !strings.Contains(f.Remedy, "supersede") {
		t.Fatalf("remedy=%q", f.Remedy)
	}
	if _, ok := byRef[fresh.ShortID]; ok {
		t.Fatalf("fresh decision flagged: %+v", byRef[fresh.ShortID])
	}
	af, ok := byRef["assumption:"+shortIDOr(a.ID)]
	if !ok {
		t.Fatalf("old assumption not flagged: %+v", rep.Findings)
	}
	if af.AgeDays < 90 || !strings.Contains(strings.Join(af.Reasons, ","), "assumption_age") {
		t.Fatalf("assumption finding=%+v", af)
	}
	// Ranked: decision (observed+2 deps) above assumption.
	if rep.Findings[0].Ref != old.ShortID {
		t.Fatalf("ranking=%+v", rep.Findings)
	}
}

// Reconfirm stamps last_verified_at and clears observed-file staleness.
func TestStalenessReconfirmClears(t *testing.T) {
	ctx := context.Background()
	root := staleGitRepo(t)
	svc := newGovernanceService(t)
	d, err := svc.Decide(ctx, DecideInput{
		Title: "Login shape", Rule: "one login flow", Why: "w",
		Actor: "agent:x", Authority: "agent", Layer: intPtr(1), AppliesTo: []string{"auth/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	backdateDecision(t, svc, d.ID, "2026-01-02T00:00:00Z")
	if err := svc.store.UpsertDecisionObservedFile(store.DecisionObservedFile{
		DecisionID: d.ID, Path: "auth/login.go",
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	rep, err := svc.Staleness(ctx, StaleOptions{Root: root, Now: now})
	if err != nil || rep.Count != 1 {
		t.Fatalf("pre-reconfirm rep=%+v err=%v", rep, err)
	}
	// Reconfirm requires needs_review (Phase 2 hardening): flag it
	// as a superseded ancestor would, then reconfirm stamps it.
	row, err := svc.store.GetDecision(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	row.NeedsReview = true
	if _, err := svc.store.UpsertDecision(row); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ReconfirmDecision(ctx, d.ShortID, "agent:x"); err != nil {
		t.Fatal(err)
	}
	got, err := svc.store.GetDecision(d.ID)
	if err != nil || got.LastVerifiedAt == nil {
		t.Fatalf("last_verified_at not stamped: %+v err=%v", got, err)
	}
	rep, err = svc.Staleness(ctx, StaleOptions{Root: root, Now: time.Now().Add(time.Hour)})
	if err != nil || rep.Count != 0 {
		t.Fatalf("post-reconfirm rep=%+v err=%v", rep, err)
	}
}

// No git repo: still checks dependency versions + assumption age,
// and says git was unavailable instead of pretending freshness.
func TestStalenessNoGit(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"),
		[]byte("module example.com/x\n\ngo 1.26.0\n\nrequire github.com/google/uuid v1.6.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := newGovernanceService(t)
	d, err := svc.Decide(ctx, DecideInput{
		Title: "github.com/google/uuid v1.5.0 ids", Rule: "use github.com/google/uuid v1.5.0", Why: "w",
		Actor: "agent:x", Authority: "agent", Layer: intPtr(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := svc.Staleness(ctx, StaleOptions{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if rep.GitAvailable || rep.Count != 1 || rep.Findings[0].Ref != d.ShortID {
		t.Fatalf("rep=%+v", rep)
	}
	if !strings.Contains(rep.Note, "git history unavailable") {
		t.Fatalf("note=%q", rep.Note)
	}
}

func TestVersionMatches(t *testing.T) {
	for _, tc := range []struct {
		mentioned, current string
		want               bool
	}{
		{"v1.5.0", "v1.6.0", false},
		{"v1.6.0", "v1.6.0", true},
		{"18.3", "^18.3.1", true},
		{"17.0.2", "^18.3.1", false},
		{"1.26", "1.26.0", true},
		{"1.25.1", "1.26.0", false},
	} {
		if got := versionMatches(tc.mentioned, tc.current); got != tc.want {
			t.Errorf("versionMatches(%q,%q)=%v want %v", tc.mentioned, tc.current, got, tc.want)
		}
	}
}
