package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeBatchFile(t *testing.T, dir, content string) string {
	t.Helper()
	path := filepath.Join(dir, "decisions.md")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const batchFixture = `# Skeleton

## Unified auth, all hierarchies
- rule: one signup/login; roles are permissions, never separate flows
- why: one identity system
- layer: 0
- authority: user
- applies-to: auth/**, app/**/signup*
- by: user:ali

## Admin is a role, not a realm
- rule: admin screens check the admin role on the unified session
- parent: Unified auth, all hierarchies
- authority: agent
- by: agent:claude

## Sessions are server-side
- rule: opaque session ids, server-side store
- parent: Unified auth, all hierarchies
- rel: constrains:Admin is a role, not a realm
- by: agent:claude
`

func TestDecideBatchImportParentInFile(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init %d", code)
	}
	path := writeBatchFile(t, dir, batchFixture)
	out := captureStdout(t, func() int {
		return run([]string{"-C", dir, "decide", "--from-file", path})
	})
	for _, want := range []string{"created 3 decision(s)", "D1", "D2", "D3", "Unified auth"} {
		if !strings.Contains(out, want) {
			t.Fatalf("batch output missing %q: %s", want, out)
		}
	}
	// Tree: D2/D3 refine D1 (parent by in-file title).
	out = captureStdout(t, func() int { return run([]string{"-C", dir, "decisions", "--json"}) })
	var tree struct {
		Tree []struct {
			Decision struct {
				ShortID string `json:"short_id"`
				Layer   int    `json:"layer"`
			} `json:"decision"`
			Children []struct {
				Decision struct {
					ShortID  string `json:"short_id"`
					Layer    int    `json:"layer"`
					ParentID string `json:"parent_id"`
				} `json:"decision"`
			} `json:"children"`
		} `json:"tree"`
	}
	if err := json.Unmarshal([]byte(out), &tree); err != nil {
		t.Fatalf("tree json: %v (%s)", err, out)
	}
	if len(tree.Tree) != 1 || tree.Tree[0].Decision.ShortID != "D1" || len(tree.Tree[0].Children) != 2 {
		t.Fatalf("tree = %s", out)
	}
	for _, c := range tree.Tree[0].Children {
		if c.Decision.Layer != 1 || c.Decision.ParentID == "" {
			t.Fatalf("child = %+v", c.Decision)
		}
	}
	// A later batch may parent onto an existing decision by short id.
	path = writeBatchFile(t, dir, "## Child of D1\n- rule: r\n- parent: D1\n- by: agent:claude\n- authority: agent\n")
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "decide", "--from-file", path})
	})
	if !strings.Contains(out, "D4") {
		t.Fatalf("second batch: %s", out)
	}
	// Rules for a governed path include the skeleton root.
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "rules", "--for", "auth/session.go"})
	})
	if !strings.Contains(out, "Unified auth") {
		t.Fatalf("rules: %s", out)
	}
}

func TestDecideBatchDryRunWritesNothing(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init %d", code)
	}
	// Agent + user authority → proposal outcome must show in dry-run.
	path := writeBatchFile(t, dir, `## Agent wants a user rule
- rule: never do x
- authority: user
- by: agent:claude

## Agent rule
- rule: always do y
- layer: 2
- by: agent:claude
`)
	out := captureStdout(t, func() int {
		return run([]string{"-C", dir, "decide", "--from-file", path, "--dry-run"})
	})
	for _, want := range []string{"dry run: 2", "nothing written", "[proposed · authority=user",
		"agent recording a user-authority decision → proposal", "[accepted · authority=agent"} {
		if !strings.Contains(out, want) {
			t.Fatalf("dry-run missing %q: %s", want, out)
		}
	}
	out = captureStdout(t, func() int { return run([]string{"-C", dir, "decisions"}) })
	if !strings.Contains(out, "No decisions") {
		t.Fatalf("dry-run wrote something: %s", out)
	}
}

func TestDecideBatchAtomicAbort(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init %d", code)
	}
	cases := map[string]string{
		"bad parent":      "## Good\n- rule: r\n- by: user\n\n## Bad\n- rule: r2\n- parent: D99\n",
		"forward parent":  "## Child first\n- rule: r\n- parent: Parent later\n\n## Parent later\n- rule: r2\n",
		"duplicate title": "## Same\n- rule: r\n\n## Same\n- rule: r2\n",
		"bad rel kind":    "## A\n- rule: r\n- rel: likes:D1\n",
	}
	for name, content := range cases {
		path := writeBatchFile(t, dir, content)
		var code int
		stderr := captureStderrAllowFail(t, func() int {
			code = run([]string{"-C", dir, "decide", "--from-file", path})
			return code
		})
		if code == exitOK {
			t.Fatalf("%s: want failure, stderr %s", name, stderr)
		}
		if !strings.Contains(stderr, "nothing written") {
			t.Fatalf("%s: stderr must state atomicity: %s", name, stderr)
		}
		out := captureStdout(t, func() int { return run([]string{"-C", dir, "decisions"}) })
		if !strings.Contains(out, "No decisions") {
			t.Fatalf("%s: partial write leaked: %s", name, out)
		}
	}
	// Forward reference error tells the author how to fix it, with line.
	path := writeBatchFile(t, dir, cases["forward parent"])
	stderr := captureStderrAllowFail(t, func() int {
		return run([]string{"-C", dir, "decide", "--from-file", path})
	})
	if !strings.Contains(stderr, "line 1") || !strings.Contains(stderr, "move it earlier") {
		t.Fatalf("forward parent stderr: %s", stderr)
	}
}

func TestDecideBatchParseErrorsAndConfigDefaults(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init %d", code)
	}
	for name, content := range map[string]string{
		"missing rule":    "## No rule\n- why: because\n",
		"unknown field":   "## A\n- rule: r\n- owner: me\n",
		"duplicate field": "## A\n- rule: r\n- rule: r2\n",
		"bad layer":       "## A\n- rule: r\n- layer: deep\n",
		"empty file":      "# nothing here\n",
	} {
		path := writeBatchFile(t, dir, content)
		var code int
		stderr := captureStderrAllowFail(t, func() int {
			code = run([]string{"-C", dir, "decide", "--from-file", path})
			return code
		})
		if code != exitUsage || !strings.Contains(stderr, "decide --from-file") {
			t.Fatalf("%s: code=%d stderr=%s", name, code, stderr)
		}
	}
	// Config defaults apply per entry; entry fields win.
	for _, kv := range [][2]string{{"actor", "agent:claude"}, {"default_authority", "agent"}, {"default_applies_to", "cmd/**"}} {
		captureStdout(t, func() int { return run([]string{"-C", dir, "config", "set", kv[0], kv[1]}) })
	}
	path := writeBatchFile(t, dir, "## Defaulted\n- rule: r\n\n## Explicit\n- rule: r2\n- by: user:ali\n- authority: user\n- applies-to: docs/**\n")
	out := captureStdout(t, func() int {
		return run([]string{"-C", dir, "decide", "--from-file", path, "--json"})
	})
	var resp struct {
		Count     int `json:"count"`
		Decisions []struct {
			ShortID         string   `json:"short_id"`
			DecidedBy       string   `json:"decided_by"`
			ChangeAuthority string   `json:"change_authority"`
			AppliesTo       []string `json:"applies_to"`
		} `json:"decisions"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("batch json: %v (%s)", err, out)
	}
	if resp.Count != 2 || resp.Decisions[0].DecidedBy != "agent:claude" ||
		resp.Decisions[0].ChangeAuthority != "agent" ||
		len(resp.Decisions[0].AppliesTo) != 1 || resp.Decisions[0].AppliesTo[0] != "cmd/**" {
		t.Fatalf("defaulted entry = %+v", resp.Decisions)
	}
	if resp.Decisions[1].DecidedBy != "user:ali" || resp.Decisions[1].ChangeAuthority != "user" ||
		len(resp.Decisions[1].AppliesTo) != 1 || resp.Decisions[1].AppliesTo[0] != "docs/**" {
		t.Fatalf("explicit entry = %+v", resp.Decisions)
	}
	// --dry-run without --from-file, and title with --from-file, are usage.
	if code := run([]string{"-C", dir, "decide", "T", "--dry-run"}); code != exitUsage {
		t.Fatalf("dry-run alone exit = %d", code)
	}
	if code := run([]string{"-C", dir, "decide", "T", "--from-file", path}); code != exitUsage {
		t.Fatalf("title+from-file exit = %d", code)
	}
}
