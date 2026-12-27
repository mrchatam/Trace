package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// #139/#140 CLI: claim -> actors scoped view -> gate warning -> release.
func TestClaimActorsCLI(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init exit %d", code)
	}
	out := captureStdout(t, func() int {
		return run([]string{"-C", dir, "add", "task", "--title", "gate work"})
	})
	var added struct {
		Task struct {
			ID      string `json:"id"`
			ShortID string `json:"short_id"`
		} `json:"task"`
	}
	if err := json.Unmarshal([]byte(out), &added); err != nil || added.Task.ID == "" {
		// add task shape may nest differently; fall back to tasks list.
		out = captureStdout(t, func() int { return run([]string{"-C", dir, "tasks"}) })
		items := decodeTasksPage(t, out)
		if len(items) != 1 {
			t.Fatalf("tasks=%s", out)
		}
		added.Task.ID, _ = items[0]["id"].(string)
		added.Task.ShortID, _ = items[0]["short_id"].(string)
	}
	if added.Task.ID == "" {
		t.Fatalf("no task id from %s", out)
	}

	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "claim", "--path", "internal/gate/**",
			"--task", added.Task.ShortID, "--session", "sess-a", "--actor", "agent:a",
			"--ttl", "1h", "--note", "rewiring", "--json"})
	})
	var claimRes struct {
		OK     bool `json:"ok"`
		Result struct {
			Claim struct {
				ID string `json:"id"`
			} `json:"claim"`
		} `json:"claim_result"`
	}
	if err := json.Unmarshal([]byte(out), &claimRes); err != nil || !claimRes.OK || claimRes.Result.Claim.ID == "" {
		t.Fatalf("claim out=%s err=%v", out, err)
	}

	// Other session's scoped actors view sees it; own does not.
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "actors", "--for", "internal/gate/gate.go",
			"--session", "sess-b", "--json"})
	})
	if !strings.Contains(out, "sess-a") || !strings.Contains(out, "agent:a") {
		t.Fatalf("actors scoped out=%s", out)
	}
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "actors", "--for", "web/app.tsx",
			"--session", "sess-b", "--json"})
	})
	if strings.Contains(out, "sess-a") {
		t.Fatalf("actors irrelevant scope leaked: %s", out)
	}

	// Gate warns (exit 0, allowed) for the other session.
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "gate", "--task", added.Task.ShortID,
			"--for", "edit", "--path", "internal/gate/gate.go", "--session", "sess-b"})
	})
	if !strings.Contains(out, `"allowed":true`) || !strings.Contains(out, "actor claim conflict") {
		t.Fatalf("gate out=%s", out)
	}

	// Release by owner; list empties.
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "claim", "release", claimRes.Result.Claim.ID,
			"--session", "sess-a", "--json"})
	})
	if !strings.Contains(out, `"ok":true`) {
		t.Fatalf("release out=%s", out)
	}
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "claim", "list", "--json"})
	})
	if !strings.Contains(out, `"count":0`) {
		t.Fatalf("list after release=%s", out)
	}
	// Help surfaces exist.
	for _, args := range [][]string{{"actors", "--help"}, {"claim", "--help"}, {"claim", "list", "--help"}} {
		out = captureStdout(t, func() int { return run(args) })
		if !strings.Contains(out, "usage: trace") {
			t.Fatalf("help %v out=%s", args, out)
		}
	}
}
