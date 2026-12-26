package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// T34 CLI: export-files -> import-files into a fresh project ->
// byte-identical re-export; edited file conflicts with nonzero
// exit; stale decision files are removed on export.
func TestDecisionsExportImportFilesCLI(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()
	filesDir := filepath.Join(t.TempDir(), "decisions")
	filesDir2 := filepath.Join(t.TempDir(), "decisions")
	for _, dir := range []string{src, dst} {
		if code := run([]string{"-C", dir, "init"}); code != exitOK {
			t.Fatalf("init %s: %d", dir, code)
		}
	}
	if code := run([]string{"-C", src, "decide", "Unified auth",
		"--rule", "one signup/login", "--why", "one identity",
		"--authority", "user", "--by", "user:ali",
		"--applies-to", "auth/**"}); code != exitOK {
		t.Fatalf("decide root: %d", code)
	}
	if code := run([]string{"-C", src, "decide", "Admin is a role",
		"--rule", "role check on unified session", "--parent", "D1",
		"--by", "agent:muse", "--applies-to", "app/admin/**"}); code != exitOK {
		t.Fatalf("decide child: %d", code)
	}

	out := captureStdout(t, func() int {
		return run([]string{"-C", src, "decisions", "export-files", filesDir})
	})
	if !strings.Contains(out, "exported 2 decision file(s)") {
		t.Fatalf("export output: %s", out)
	}
	entries, err := os.ReadDir(filesDir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("export dir entries = %v, err %v", entries, err)
	}

	// Agent actor cannot restore the accepted user-authority D1.
	if code := run([]string{"-C", dst, "decisions", "import-files", filesDir,
		"--by", "agent:muse"}); code == exitOK {
		t.Fatal("agent import of user-authority decision must fail")
	}
	// Dry-run as user reports creates, writes nothing.
	out = captureStdout(t, func() int {
		return run([]string{"-C", dst, "decisions", "import-files", filesDir,
			"--dry-run", "--by", "user:ali"})
	})
	if !strings.Contains(out, "2 created") {
		t.Fatalf("dry-run output: %s", out)
	}
	out = captureStdout(t, func() int {
		return run([]string{"-C", dst, "decisions"})
	})
	if !strings.Contains(out, "No decisions") {
		t.Fatalf("dry-run wrote decisions: %s", out)
	}
	if code := run([]string{"-C", dst, "decisions", "import-files", filesDir,
		"--by", "user:ali"}); code != exitOK {
		t.Fatalf("import: %d", code)
	}
	if code := run([]string{"-C", dst, "decisions", "export-files", filesDir2}); code != exitOK {
		t.Fatalf("re-export: %d", code)
	}
	for _, entry := range entries {
		first, err := os.ReadFile(filepath.Join(filesDir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		second, err := os.ReadFile(filepath.Join(filesDir2, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if string(first) != string(second) {
			t.Fatalf("re-export of %s differs:\n%s\n---\n%s", entry.Name(), first, second)
		}
	}

	// Editing a rule in the file: conflict, nonzero exit, stored
	// rule unchanged.
	var d1Path string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "D1-") {
			d1Path = filepath.Join(filesDir, entry.Name())
		}
	}
	raw, err := os.ReadFile(d1Path)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(raw), "one signup/login", "separate admin signup", 1)
	if err := os.WriteFile(d1Path, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	conflictCode := exitOK
	stderr := captureStderrAllowFail(t, func() int {
		conflictCode = run([]string{"-C", dst, "decisions", "import-files", filesDir, "--by", "user:ali"})
		return conflictCode
	})
	if conflictCode == exitOK {
		t.Fatal("conflicted import must exit nonzero")
	}
	if !strings.Contains(stderr, "conflict") || !strings.Contains(stderr, "rule") {
		t.Fatalf("conflict stderr: %s", stderr)
	}
	out = captureStdout(t, func() int {
		return run([]string{"-C", dst, "rules", "--for", "auth/login.tsx"})
	})
	if !strings.Contains(out, "one signup/login") {
		t.Fatalf("stored rule changed after conflicted import: %s", out)
	}

	// Stale decision file removal: a parseable D99 export that is
	// not in the store is removed; unrelated markdown stays.
	stale := filepath.Join(filesDir2, "D99-gone.md")
	staleContent := "---\nshort_id: \"D99\"\ntitle: \"Gone\"\nuuid: \"00000000-0000-0000-0000-000000000099\"\n---\n\n# D99 Gone\n\n## Rule\n\nold\n"
	if err := os.WriteFile(stale, []byte(staleContent), 0o644); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(filesDir2, "README.md")
	if err := os.WriteFile(keep, []byte("# notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out = captureStdout(t, func() int {
		return run([]string{"-C", dst, "decisions", "export-files", filesDir2})
	})
	if !strings.Contains(out, "removed stale D99-gone.md") {
		t.Fatalf("export stale output: %s", out)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale file still present: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("unrelated markdown removed: %v", err)
	}
}

// Config actor is the default importing actor.
func TestDecisionsImportFilesConfigActor(t *testing.T) {
	dir := t.TempDir()
	filesDir := t.TempDir()
	if code := run([]string{"-C", dir, "init"}); code != exitOK {
		t.Fatalf("init: %d", code)
	}
	if code := run([]string{"-C", dir, "config", "set", "actor", "user:ali"}); code != exitOK {
		t.Fatalf("config set: %d", code)
	}
	content := "---\nshort_id: \"D1\"\ntitle: \"Skeleton\"\nauthority: \"user\"\nlifecycle: \"accepted\"\n---\n\n# D1 Skeleton\n\n## Rule\n\nskeleton first\n\n## Why\n\nlayers\n"
	if err := os.WriteFile(filepath.Join(filesDir, "D1-skeleton.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"-C", dir, "decisions", "import-files", filesDir}); code != exitOK {
		t.Fatalf("import with config actor user: %d", code)
	}
	out := captureStdout(t, func() int { return run([]string{"-C", dir, "decisions"}) })
	if !strings.Contains(out, "D1 Skeleton") {
		t.Fatalf("decisions after config-actor import: %s", out)
	}
}
