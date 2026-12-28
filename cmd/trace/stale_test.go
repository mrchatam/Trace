package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// trace stale [--json]: dependency drift flagged with remedy; clean
// project reports none; bad flag is usage.
func TestStaleCLI(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"),
		[]byte("module example.com/x\n\ngo 1.26.0\n\nrequire github.com/google/uuid v1.6.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init: %d", code)
	}
	out := captureStdout(t, func() int { return run([]string{"-C", dir, "stale", "--json"}) })
	if !strings.Contains(out, `"count":0`) {
		t.Fatalf("clean stale: %s", out)
	}
	captureStdout(t, func() int {
		return run([]string{"-C", dir, "decide", "github.com/google/uuid v1.5.0 ids", "--rule", "use github.com/google/uuid v1.5.0",
			"--why", "pinned", "--by", "agent:a", "--authority", "agent", "--layer", "1"})
	})
	out = captureStdout(t, func() int { return run([]string{"-C", dir, "stale", "--json"}) })
	var res struct {
		Stale struct {
			Count    int `json:"count"`
			Findings []struct {
				Ref     string   `json:"ref"`
				Reasons []string `json:"reasons"`
				Remedy  string   `json:"remedy"`
			} `json:"findings"`
		} `json:"stale"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &res); err != nil {
		t.Fatalf("stale json: %v %s", err, out)
	}
	if res.Stale.Count != 1 || len(res.Stale.Findings) != 1 ||
		!strings.Contains(strings.Join(res.Stale.Findings[0].Reasons, ","), "dependency_version") ||
		!strings.Contains(res.Stale.Findings[0].Remedy, "reconfirm") {
		t.Fatalf("stale findings: %s", out)
	}
	out = captureStdout(t, func() int { return run([]string{"-C", dir, "stale"}) })
	if !strings.Contains(out, "may be stale") || !strings.Contains(out, "remedy:") {
		t.Fatalf("human stale: %s", out)
	}
	if code := run([]string{"-C", dir, "stale", "--assumption-age-days", "0"}); code != exitUsage {
		t.Fatalf("age 0 code=%d want usage", code)
	}
}
