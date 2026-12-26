package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSeedImportMergeCLI(t *testing.T) {
	dir := t.TempDir()
	seed := `{"version":1,"goals":[{"id":"11111111-2222-4333-8444-555555555501","short_id":"G1","title":"Goal","body":"g"}],"tasks":[{"id":"11111111-2222-4333-8444-555555555503","short_id":"T1","title":"Task","body":"t","goal_id":"11111111-2222-4333-8444-555555555501"}],"decisions":[],"assumptions":[],"discoveries":[],"plan_changes":[],"claims":[],"evidence":[],"links":[],"findings":[],"alternatives":[]}`
	path := filepath.Join(dir, "seed.json")
	if err := os.WriteFile(path, []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	// Clean merge into a fresh store exits 0 with per-kind counts.
	code, stdout, stderr := runCapture(t, []string{"-C", dir, "seed", "import", "--merge", path})
	if code != exitOK {
		t.Fatalf("merge exit %d stderr %s", code, stderr)
	}
	var sum struct {
		Merge  bool `json:"merge"`
		Counts map[string]struct {
			Inserted  int `json:"inserted"`
			Skipped   int `json:"skipped"`
			Conflicts int `json:"conflicts"`
		} `json:"counts"`
		Conflicts []any `json:"conflicts"`
	}
	if err := json.Unmarshal([]byte(stdout), &sum); err != nil {
		t.Fatalf("summary JSON: %v\n%s", err, stdout)
	}
	if !sum.Merge || sum.Counts["goal"].Inserted != 1 || sum.Counts["task"].Inserted != 1 {
		t.Fatalf("summary: %s", stdout)
	}
	// Identical re-merge (flag after file, --json accepted): all skip, exit 0.
	code, stdout, stderr = runCapture(t, []string{"-C", dir, "seed", "import", path, "--merge", "--json"})
	if code != exitOK {
		t.Fatalf("re-merge exit %d stderr %s", code, stderr)
	}
	if err := json.Unmarshal([]byte(stdout), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.Counts["goal"].Skipped != 1 || len(sum.Conflicts) != 0 {
		t.Fatalf("re-merge summary: %s", stdout)
	}
	// Differing same-UUID content: conflict reported, exit nonzero,
	// stored row unchanged (a following identical merge still skips).
	changed := strings.Replace(seed, `"body":"g"`, `"body":"changed"`, 1)
	if err := os.WriteFile(path, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = runCapture(t, []string{"-C", dir, "seed", "import", "--merge", path})
	if code == exitOK {
		t.Fatalf("conflicting merge exit 0, stdout %s", stdout)
	}
	if !strings.Contains(stderr, "conflict") || !strings.Contains(stdout, `"fields"`) {
		t.Fatalf("conflict not reported: stdout %s stderr %s", stdout, stderr)
	}
	if err := os.WriteFile(path, []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = runCapture(t, []string{"-C", dir, "seed", "import", "--merge", path})
	if code != exitOK {
		t.Fatalf("stored row was overwritten by conflict merge: exit %d stderr %s", code, stderr)
	}
}
