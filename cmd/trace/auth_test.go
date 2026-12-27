package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Keygen tells the user to commit .trace/config.json; when git
// ignores all of .trace/ that instruction silently fails, and
// local-only config fields must not ride along with the public key.
func TestAuthKeygenWarnsWhenGitIgnoresConfig(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("git init: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".trace/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".trace"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{"actor":"agent:claude","session_id":"sess-1"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, ".trace", "config.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(t.TempDir(), "user.key")
	out := captureStdout(t, func() int {
		return run([]string{"-C", dir, "auth", "keygen", "--key", key})
	})
	for _, want := range []string{
		"user identity enforced",
		"commit .trace/config.json so clones enforce it",
		"warning: git currently ignores .trace/config.json",
		".trace/*",
		"!.trace/config.json",
		"remove local-only fields",
		"actor",
		"session_id",
		"user_key_path",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("keygen output missing %q:\n%s", want, out)
		}
	}
	info, err := os.Stat(key)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("private key mode = %v, want 0600", info.Mode().Perm())
	}
	saved, err := os.ReadFile(filepath.Join(dir, ".trace", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), `"user_public_key"`) {
		t.Fatalf("config missing user_public_key:\n%s", saved)
	}
}

// Outside a git work tree (or with the exception already in place)
// there is no ignore trap to warn about.
func TestAuthKeygenNoGitignoreWarningWithoutGit(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(t.TempDir(), "user.key")
	out := captureStdout(t, func() int {
		return run([]string{"-C", dir, "auth", "keygen", "--key", key})
	})
	if strings.Contains(out, "warning: git currently ignores") {
		t.Fatalf("unexpected gitignore warning:\n%s", out)
	}
	if !strings.Contains(out, "commit .trace/config.json so clones enforce it") {
		t.Fatalf("keygen output missing commit guidance:\n%s", out)
	}
	// A custom --key path is recorded in config and is local-only.
	if !strings.Contains(out, "remove local-only fields") || !strings.Contains(out, "user_key_path") {
		t.Fatalf("keygen output missing local-only field warning:\n%s", out)
	}
}
