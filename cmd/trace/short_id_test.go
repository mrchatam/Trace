package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCLIShortIDsSmoke(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init: %d", code)
	}
	add := func(args ...string) map[string]any {
		t.Helper()
		out := captureStdout(t, func() int {
			return run(append([]string{"-C", dir}, args...))
		})
		var m map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &m); err != nil {
			t.Fatalf("%v: %v (%q)", args, err, out)
		}
		return m
	}
	goal := add("add", "goal", "--title", "Ship it")
	if goal["short_id"] != "G1" {
		t.Fatalf("goal: %v", goal)
	}
	task := add("add", "task", "--title", "Wire it", "--goal-id", "G1")
	if task["short_id"] != "T1" {
		t.Fatalf("task: %v", task)
	}
	taskID := task["id"].(string)
	dec := add("add", "decision", "--title", "Root rule", "--rule", "always", "--by", "user")
	if dec["short_id"] != "D1" {
		t.Fatalf("decision: %v", dec)
	}
	decID := dec["id"].(string)

	// decide --parent + --rel by short id / title
	childOut := captureStdout(t, func() int {
		return run([]string{"-C", dir, "decide", "Child rule", "--rule", "sometimes",
			"--why", "w", "--parent", "D1", "--rel", "depends_on:Root rule", "--json"})
	})
	if !strings.Contains(childOut, `"short_id": "D2"`) && !strings.Contains(childOut, `"short_id":"D2"`) {
		t.Fatalf("child decide: %s", childOut)
	}
	// link + rules + tree show short id alongside UUID
	if code := run([]string{"-C", dir, "link", "decision-task", "--from", "D1", "--to", "T1"}); code != exitOK {
		t.Fatalf("link by short ids: %d", code)
	}
	rulesJSON := captureStdout(t, func() int {
		return run([]string{"-C", dir, "rules", "--task", "T1", "--json"})
	})
	if !strings.Contains(rulesJSON, `"short_id": "D1"`) && !strings.Contains(rulesJSON, `"short_id":"D1"`) {
		t.Fatalf("rules json missing short_id: %s", rulesJSON)
	}
	if !strings.Contains(rulesJSON, decID) {
		t.Fatalf("rules json missing uuid: %s", rulesJSON)
	}
	rulesHuman := captureStdout(t, func() int {
		return run([]string{"-C", dir, "rules", "--task", "Wire it"})
	})
	if !strings.Contains(rulesHuman, "D1") {
		t.Fatalf("rules human missing D1: %s", rulesHuman)
	}
	tree := captureStdout(t, func() int {
		return run([]string{"-C", dir, "decisions"})
	})
	// Short id is the human handle; UUID is --json-only.
	if !strings.Contains(tree, "D1 Root rule") || strings.Contains(tree, decID) {
		t.Fatalf("tree must show D1 without uuid: %s", tree)
	}
	tasks := captureStdout(t, func() int {
		return run([]string{"-C", dir, "tasks", "--goal", "G1"})
	})
	if !strings.Contains(tasks, `"short_id": "T1"`) && !strings.Contains(tasks, `"short_id":"T1"`) {
		t.Fatalf("tasks missing short_id: %s", tasks)
	}
	// gate/context/why/record/timeline/transition by short id or title/prefix
	for _, args := range [][]string{
		{"context", "T1", "--format", "json"},
		{"why", "task", "T1"},
		{"why", "decision", decID[:8]},
		{"record", "--type", "agent.note", "--task", "T1", "--summary", "hi"},
		{"timeline", "--task", "T1", "--json"},
		{"transition", "--task", "Wire it", "--to", "IN_PROGRESS", "--reason", "start"},
	} {
		if code := run(append([]string{"-C", dir}, args...)); code != exitOK {
			t.Fatalf("%v: exit %d", args, code)
		}
	}
	if code := run([]string{"-C", dir, "gate", "--task", "T1", "--for", "edit"}); code == exitUsage {
		t.Fatalf("gate by T1: usage exit")
	}
	// propose by short id, accept by title
	propOut := captureStdout(t, func() int {
		return run([]string{"-C", dir, "propose", "D1", "--why", "change", "--title", "Root rule v2", "--rule", "always v2", "--by", "agent", "--json"})
	})
	if !strings.Contains(propOut, "D3") {
		t.Fatalf("propose: %s", propOut)
	}
	if code := run([]string{"-C", dir, "accept", "Root rule v2", "--by", "user"}); code != exitOK {
		t.Fatalf("accept by title: %d", code)
	}
	// Ambiguous title lists candidates.
	add("add", "task", "--title", "Wire it")
	code, _, stderr := runCapture(t, []string{"-C", dir, "transition", "--task", "Wire it", "--to", "BLOCKED", "--reason", "x"})
	if code == exitOK || !strings.Contains(stderr, "T1") || !strings.Contains(stderr, "ambiguous") {
		t.Fatalf("ambiguous: code=%d stderr=%q", code, stderr)
	}
	_ = taskID
}
