package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// trace timeline compact: no policy is usage; --keep folds recorder
// noise but never governance; config retention applies flag-free;
// --dry-run writes nothing.
func TestTimelineCompactCLI(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init: %d", code)
	}
	// No flag, no config policy: refuse to guess.
	if code := run([]string{"-C", dir, "timeline", "compact"}); code != exitUsage {
		t.Fatalf("compact without policy: %d want usage", code)
	}
	if code := run([]string{"-C", dir, "timeline", "compact", "--before", "2026-01-01", "--keep", "3"}); code != exitUsage {
		t.Fatalf("compact both flags: %d want usage", code)
	}
	if code := run([]string{"-C", dir, "timeline", "compact", "--before", "yesterday-ish"}); code != exitUsage {
		t.Fatalf("compact bad date: %d want usage", code)
	}

	captureStdout(t, func() int {
		return run([]string{"-C", dir, "decide", "Auth unified", "--rule", "one signup",
			"--why", "drift", "--by", "agent:a", "--authority", "agent", "--applies-to", "auth/**"})
	})
	taskOut := captureStdout(t, func() int {
		return run([]string{"-C", dir, "add", "task", "--title", "Recorder host"})
	})
	var task struct {
		Task struct {
			ID string `json:"id"`
		} `json:"task"`
	}
	if err := json.Unmarshal([]byte(taskOut), &task); err != nil || task.Task.ID == "" {
		// add task shape may be flat; fall back to scanning for an id.
		var flat struct {
			ID string `json:"id"`
		}
		if err2 := json.Unmarshal([]byte(taskOut), &flat); err2 != nil || flat.ID == "" {
			t.Fatalf("add task output: %s", taskOut)
		}
		task.Task.ID = flat.ID
	}
	for _, summary := range []string{"read a", "read b", "read a"} {
		captureStdout(t, func() int {
			return run([]string{"-C", dir, "record", "--type", "tool.call", "--task", task.Task.ID,
				"--actor", "agent:a", "--summary", summary})
		})
	}

	// Dry-run keep 0: everything recorder-side would fold; timeline intact.
	out := captureStdout(t, func() int {
		return run([]string{"-C", dir, "timeline", "compact", "--keep", "0", "--dry-run", "--json"})
	})
	var dry struct {
		Compact struct {
			DryRun    bool `json:"dry_run"`
			Protected int  `json:"protected"`
			Deduped   int  `json:"deduped"`
			Compacted int  `json:"compacted"`
		} `json:"compact"`
	}
	if err := json.Unmarshal([]byte(out), &dry); err != nil {
		t.Fatalf("dry json: %v %s", err, out)
	}
	if !dry.Compact.DryRun || dry.Compact.Protected < 1 || dry.Compact.Deduped != 1 {
		t.Fatalf("dry report: %s", out)
	}
	tl := captureStdout(t, func() int { return run([]string{"-C", dir, "timeline", "--limit", "50"}) })
	if strings.Contains(tl, "timeline.compacted") {
		t.Fatalf("dry-run wrote a summary: %s", tl)
	}

	// Real run via config retention (keep_events=0 is unset, so use
	// retention_days=0? no: set keep to 1 and check flag-free policy).
	captureStdout(t, func() int {
		return run([]string{"-C", dir, "config", "set", "timeline_keep_events", "1"})
	})
	out = captureStdout(t, func() int { return run([]string{"-C", dir, "timeline", "compact", "--json"}) })
	var rep struct {
		Compact struct {
			Keep             *int `json:"keep"`
			SummariesCreated int  `json:"summaries_created"`
			Remaining        int  `json:"remaining"`
		} `json:"compact"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("compact json: %v %s", err, out)
	}
	if rep.Compact.Keep == nil || *rep.Compact.Keep != 1 || rep.Compact.SummariesCreated != 1 {
		t.Fatalf("config-policy compact: %s", out)
	}
	tl = captureStdout(t, func() int { return run([]string{"-C", dir, "timeline", "--limit", "50"}) })
	if !strings.Contains(tl, "timeline.compacted") || !strings.Contains(tl, "decision.accepted") {
		t.Fatalf("timeline after compact missing summary/governance: %s", tl)
	}
	// Human output + bad retention value is usage.
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "timeline", "compact", "--before", "2999-01-01"})
	})
	if !strings.Contains(out, "governance events protected") {
		t.Fatalf("human compact: %s", out)
	}
	if code := run([]string{"-C", dir, "config", "set", "timeline_retention_days", "-3"}); code != exitUsage {
		t.Fatalf("negative retention: %d want usage", code)
	}
	cfgOut := captureStdout(t, func() int { return run([]string{"-C", dir, "config"}) })
	if !strings.Contains(cfgOut, "timeline_retention:") || !strings.Contains(cfgOut, "keep_events=1") {
		t.Fatalf("config show retention: %s", cfgOut)
	}
}
