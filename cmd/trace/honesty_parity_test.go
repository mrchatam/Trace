package main

import (
	"strings"
	"testing"
)

// CLI mirrors MCP trace_add fail-closed guards (#150/#151).
func TestCLIAddRefusesOverwriteAndNonUUID(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init: %d", code)
	}
	id := "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	out := captureStdout(t, func() int {
		return run([]string{"-C", dir, "add", "goal", "--title", "ORIGINAL", "--id", id})
	})
	if !strings.Contains(out, `"created":true`) {
		t.Fatalf("first add: %s", out)
	}
	if code := run([]string{"-C", dir, "add", "goal", "--title", "REPLACED", "--id", id}); code == exitOK {
		t.Fatal("overwrite without --replace must fail")
	}
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "add", "goal", "--title", "REPLACED", "--id", id, "--replace"})
	})
	if !strings.Contains(out, `"created":false`) {
		t.Fatalf("replace add: %s", out)
	}
	if code := run([]string{"-C", dir, "add", "task", "--title", "bad", "--id", "not-a-uuid"}); code == exitOK {
		t.Fatal("non-UUID id must fail")
	}
	if code := run([]string{"-C", dir, "add", "goal", "--title", "conf", "--confidence", "2"}); code == exitOK {
		t.Fatal("confidence > 1 must fail")
	}
}

// CLI search reports matcher/query_note/graph_sync_honesty like MCP
// (#149/#153); tasks validates work_state (#154).
func TestCLISearchHonestyAndTasksValidation(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init: %d", code)
	}
	out := captureStdout(t, func() int {
		return run([]string{"-C", dir, "decide", "Cache layer", "--rule", "cache session tokens",
			"--why", "speed", "--by", "agent:test", "--authority", "agent", "--applies-to", "cache/**"})
	})
	_ = out
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "search", "cache OR zeppelin"})
	})
	if !strings.Contains(out, `"query_note"`) || !strings.Contains(out, `"matcher":"and"`) {
		t.Fatalf("operator search must carry query_note: %s", out)
	}
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "search", "cache OR zeppelin", "--matcher", "ops"})
	})
	if !strings.Contains(out, `"matcher":"ops"`) || strings.Contains(out, `"count":0`) {
		t.Fatalf("ops search must match: %s", out)
	}
	if code := run([]string{"-C", dir, "tasks", "--work-state", "NOPE"}); code == exitOK {
		t.Fatal("invalid work_state must fail, not return empty list")
	}
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "tasks", "--work-state", "PENDING"})
	})
	if !strings.Contains(out, `"count":0`) {
		t.Fatalf("valid work_state: %s", out)
	}
}
