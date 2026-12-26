package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigSetShowRoundTrip(t *testing.T) {
	dir := t.TempDir()
	out := captureStdout(t, func() int { return run([]string{"-C", dir, "config"}) })
	if !strings.Contains(out, filepath.Join(dir, ".trace", "config.json")) ||
		!strings.Contains(out, "trace config set actor") {
		t.Fatalf("config show (missing): %s", out)
	}
	for _, args := range [][]string{
		{"config", "set", "actor", "agent:claude"},
		{"config", "set", "default_applies_to", "cmd/**,internal/**"},
		{"config", "set", "default_authority", "agent"},
	} {
		captureStdout(t, func() int { return run(append([]string{"-C", dir}, args...)) })
	}
	out = captureStdout(t, func() int { return run([]string{"-C", dir, "config", "--json"}) })
	var resp struct {
		Path   string `json:"path"`
		Exists bool   `json:"exists"`
		Config struct {
			Actor            string   `json:"actor"`
			DefaultAppliesTo []string `json:"default_applies_to"`
			DefaultAuthority string   `json:"default_authority"`
		} `json:"config"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("config --json: %v (%s)", err, out)
	}
	if !resp.Exists || resp.Config.Actor != "agent:claude" ||
		resp.Config.DefaultAuthority != "agent" || len(resp.Config.DefaultAppliesTo) != 2 {
		t.Fatalf("config --json = %+v", resp)
	}
	// Empty clears.
	captureStdout(t, func() int {
		return run([]string{"-C", dir, "config", "set", "default_authority", ""})
	})
	out = captureStdout(t, func() int { return run([]string{"-C", dir, "config"}) })
	if !strings.Contains(out, "default_authority: (unset") || !strings.Contains(out, "actor: agent:claude") {
		t.Fatalf("after clear: %s", out)
	}
	if code := run([]string{"-C", dir, "config", "set", "bogus", "x"}); code != exitUsage {
		t.Fatalf("unknown field exit = %d want usage", code)
	}
}

// Config defaults apply to decide/add decision/record; explicit flags win.
func TestConfigDefaultsCapturePrecedence(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init %d", code)
	}
	for _, kv := range [][2]string{
		{"actor", "agent:claude"},
		{"default_applies_to", "cmd/**"},
		{"default_authority", "agent"},
	} {
		captureStdout(t, func() int {
			return run([]string{"-C", dir, "config", "set", kv[0], kv[1]})
		})
	}
	// decide with no --by/--authority/--applies-to takes config.
	out := captureStdout(t, func() int {
		return run([]string{"-C", dir, "decide", "Layered skeleton", "--rule", "skeleton first", "--json"})
	})
	var dec struct {
		Decision struct {
			ShortID         string   `json:"short_id"`
			DecidedBy       string   `json:"decided_by"`
			ChangeAuthority string   `json:"change_authority"`
			Lifecycle       string   `json:"lifecycle"`
			AppliesTo       []string `json:"applies_to"`
		} `json:"decision"`
	}
	if err := json.Unmarshal([]byte(out), &dec); err != nil {
		t.Fatalf("decide json: %v (%s)", err, out)
	}
	d := dec.Decision
	if d.DecidedBy != "agent:claude" || d.ChangeAuthority != "agent" ||
		d.Lifecycle != "accepted" || len(d.AppliesTo) != 1 || d.AppliesTo[0] != "cmd/**" {
		t.Fatalf("config-default decision = %+v", d)
	}
	// Explicit flags beat config (user actor + user authority accepted).
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "decide", "User rule", "--rule", "r",
			"--by", "user:ali", "--authority", "user", "--applies-to", "docs/**", "--json"})
	})
	if err := json.Unmarshal([]byte(out), &dec); err != nil {
		t.Fatal(err)
	}
	d = dec.Decision
	if d.DecidedBy != "user:ali" || d.ChangeAuthority != "user" ||
		len(d.AppliesTo) != 1 || d.AppliesTo[0] != "docs/**" {
		t.Fatalf("explicit decision = %+v", d)
	}
	// add decision takes the same defaults.
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "add", "decision", "--title", "Added", "--rule", "r2"})
	})
	if !strings.Contains(out, `"short_id"`) {
		t.Fatalf("add decision: %s", out)
	}
	out = captureStdout(t, func() int { return run([]string{"-C", dir, "decisions", "--json"}) })
	if !strings.Contains(out, "Added") || !strings.Contains(out, "agent:claude") {
		t.Fatalf("decisions tree missing config actor: %s", out)
	}
	// record takes config actor; explicit --actor wins.
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "record", "--type", "agent.note",
			"--session", "s1", "--summary", "hi"})
	})
	if !strings.Contains(out, "agent:claude") {
		t.Fatalf("record config actor: %s", out)
	}
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "record", "--type", "agent.note",
			"--session", "s1", "--actor", "agent:other", "--summary", "hi2"})
	})
	if !strings.Contains(out, "agent:other") {
		t.Fatalf("record explicit actor: %s", out)
	}
}

func TestInvalidConfigCaptureErrors(t *testing.T) {
	dir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init %d", code)
	}
	bad := filepath.Join(dir, ".trace", "config.json")
	if err := os.WriteFile(bad, []byte(`{"default_authority":"root"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"config"},
		{"decide", "T", "--rule", "r"},
		{"add", "decision", "--title", "T", "--rule", "r"},
		{"record", "--type", "agent.note", "--session", "s1"},
	} {
		var code int
		stderr := captureStderrAllowFail(t, func() int {
			code = run(append([]string{"-C", dir}, args...))
			return code
		})
		if code != exitFail {
			t.Fatalf("%v exit = %d want %d (stderr %s)", args, code, exitFail, stderr)
		}
		if !strings.Contains(stderr, "config.json") || !strings.Contains(stderr, "default_authority") {
			t.Fatalf("%v stderr must name file/field: %s", args, stderr)
		}
	}
	// Nothing was recorded under a silently-ignored config.
	out := captureStdout(t, func() int { return run([]string{"-C", dir, "decisions"}) })
	if !strings.Contains(out, "No decisions") {
		t.Fatalf("invalid config must write nothing: %s", out)
	}
}

// Init's missing-config warning must point at the remedy: trace config.
func TestInitWarningPointsAtTraceConfig(t *testing.T) {
	dir := t.TempDir()
	stderr := captureStderrAllowFail(t, func() int {
		return run([]string{"-C", dir, "init"})
	})
	if !strings.Contains(stderr, "trace config set actor") {
		t.Fatalf("init warning: %s", stderr)
	}
	// Once config exists the warning is gone.
	captureStdout(t, func() int {
		return run([]string{"-C", dir, "config", "set", "actor", "agent:claude"})
	})
	stderr = captureStderrAllowFail(t, func() int {
		return run([]string{"-C", dir, "init"})
	})
	if strings.Contains(stderr, "without config.json") {
		t.Fatalf("init warning after config set: %s", stderr)
	}
}
