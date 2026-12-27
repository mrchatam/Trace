package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// trace route: task/text/path forms, JSON shape, custom config
// routes, --record, usage errors, help.
func TestRouteCLI(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init: %d", code)
	}
	captureStdout(t, func() int {
		return run([]string{"-C", dir, "decide", "Unified auth", "--rule", "one login; security review for auth changes",
			"--why", "one identity", "--by", "agent:a", "--authority", "agent", "--layer", "1", "--applies-to", "auth/**"})
	})
	out := captureStdout(t, func() int {
		return run([]string{"-C", dir, "add", "task", "--title", "Fix failing auth login test"})
	})
	var added struct {
		Task struct {
			ShortID string `json:"short_id"`
		} `json:"task"`
	}
	// add output shape varies; fall back to T1 (first task).
	taskRef := "T1"
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &added); err == nil && added.Task.ShortID != "" {
		taskRef = added.Task.ShortID
	}

	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "route", "--task", taskRef, "--for", "auth/login.go", "--json"})
	})
	var res struct {
		Route struct {
			Governing       []string `json:"governing_decisions"`
			Recommendations []struct {
				Name    string   `json:"name"`
				Score   int      `json:"score"`
				Reasons []string `json:"reasons"`
			} `json:"recommendations"`
		} `json:"route"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &res); err != nil {
		t.Fatalf("route json: %v %s", err, out)
	}
	names := map[string]bool{}
	for _, r := range res.Route.Recommendations {
		names[r.Name] = true
		if len(r.Reasons) == 0 {
			t.Fatalf("%s without reasons", r.Name)
		}
	}
	for _, want := range []string{"trace_rules", "security-review", "test-and-build"} {
		if !names[want] {
			t.Fatalf("missing %s: %s", want, out)
		}
	}
	if len(res.Route.Governing) != 1 {
		t.Fatalf("governing: %s", out)
	}

	// Human + positional text form.
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "route", "search", "where", "sessions", "live"})
	})
	if !strings.Contains(out, "trace_search") || !strings.Contains(out, "Deterministic routing") {
		t.Fatalf("human route: %s", out)
	}

	// Custom routes from .trace/config.json.
	cfg := `{"actor":"agent:a","routes":[{"name":"payments-skill","kind":"skill","when":["checkout"],"paths":["billing/**"],"reason":"payments are regulated","priority":10}]}`
	if err := os.WriteFile(filepath.Join(dir, ".trace", "config.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "route", "--text", "fix checkout", "--for", "billing/cart.go", "--json"})
	})
	if !strings.Contains(out, "payments-skill") || !strings.Contains(out, "payments are regulated") {
		t.Fatalf("custom route CLI: %s", out)
	}
	out = captureStdout(t, func() int { return run([]string{"-C", dir, "config"}) })
	if !strings.Contains(out, "routes: 1 custom (payments-skill)") {
		t.Fatalf("config routes line: %s", out)
	}

	// --record lands on the task timeline.
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "route", "--task", taskRef, "--for", "auth/login.go", "--record", "--json"})
	})
	if !strings.Contains(out, "recorded_event_id") {
		t.Fatalf("record route: %s", out)
	}
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "timeline", "--task", taskRef, "--json"})
	})
	if !strings.Contains(out, "route.recommended") {
		t.Fatalf("timeline lacks route event: %s", out)
	}

	if code := run([]string{"-C", dir, "route"}); code != exitUsage {
		t.Fatalf("bare route code=%d want usage", code)
	}
	out = captureStdout(t, func() int { return run([]string{"route", "--help"}) })
	if !strings.Contains(out, "trace route --task") {
		t.Fatalf("route help: %s", out)
	}
	out = captureStdout(t, func() int { return run([]string{"--help"}) })
	if !strings.Contains(out, "route --task <ref>") {
		t.Fatalf("main help lacks route")
	}
}
