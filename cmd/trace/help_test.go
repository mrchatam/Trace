package main

import (
	"strings"
	"testing"
)

func TestHelpIncludesCoreCommands(t *testing.T) {
	out := captureStdout(t, func() int { return run([]string{"help"}) })
	checks := []string{
		"search <query>",
		"install git-hook",
		"add task --from-discovery <id>",
		"gate --task <id>",
		"gate --task",
		"graph infer",
		"Does not run on trace index",
	}
	for _, want := range checks {
		if !strings.Contains(out, want) {
			t.Fatalf("help missing %q", want)
		}
	}
}

// TestHelpBuildNoteCGO locks the build note to the verified CGO reality:
// `trace` links the tree-sitter analyzers and fails to build with
// CGO_ENABLED=0 ("build constraints exclude all Go files" in the bindings),
// while `trace-mcp` has no tree-sitter in its dependency graph and the
// store is modernc.org/sqlite, so trace-mcp builds pure-Go. (Pre-strip,
// trace-mcp pulled analyzers in via retrieval/compiler and also needed CGO;
// that is no longer true — CI's CGO_ENABLED=0 floor job guards it.)
func TestHelpBuildNoteCGO(t *testing.T) {
	out := captureStdout(t, func() int { return run([]string{"help"}) })
	if !strings.Contains(out, "CGO_ENABLED=1 go build -o bin/trace ./cmd/trace") {
		t.Fatalf("help build note must build trace with CGO_ENABLED=1; got:\n%s", out)
	}
	if !strings.Contains(out, "CGO_ENABLED=0 go build -o bin/trace-mcp ./cmd/trace-mcp") {
		t.Fatalf("help build note must build trace-mcp with CGO_ENABLED=0 (pure Go); got:\n%s", out)
	}
}

// Every subcommand --help/-h prints usage on stdout and exits 0 —
// including hand-rolled dispatchers (install/auth/seed/…) that used
// to report "--help" as an unknown subcommand, and flag-based
// commands that treated flag.ErrHelp as a usage error.
func TestEverySubcommandHelpExitsZero(t *testing.T) {
	commands := [][]string{
		{"init"}, {"index"}, {"index", "status"}, {"index", "watch"},
		{"reindex"}, {"add"}, {"add", "decision"}, {"link"},
		{"graph"}, {"graph", "infer"}, {"transition"},
		{"review"}, {"review", "create"}, {"review", "set"},
		{"review", "get"}, {"review", "list"}, {"review", "residual"},
		{"review", "residual", "add"},
		{"impact"}, {"impact", "finding"}, {"impact", "finding", "add"},
		{"impact", "alternative", "recommend"}, {"impact", "report"},
		{"impact", "walk"},
		{"seed"}, {"seed", "import"}, {"seed", "export"},
		{"tasks"}, {"tasks", "conflicts"}, {"why"}, {"context"},
		{"gate"}, {"migrate"}, {"migrate", "status"},
		{"backup"}, {"restore"},
		{"auth"}, {"auth", "set"}, {"auth", "clear"}, {"auth", "status"},
		{"install"}, {"install", "detect"}, {"install", "cursor"},
		{"install", "claude"}, {"install", "cursor-hook"},
		{"install", "git-hook"}, {"install", "uninstall"},
		{"search"}, {"decide"}, {"extract"}, {"rules"}, {"decisions"},
		{"decisions", "reconfirm"}, {"decisions", "retire"},
		{"decisions", "relayer"}, {"decisions", "relate"},
		{"decisions", "conflicts"}, {"decisions", "export-files"},
		{"decisions", "import-files"}, {"propose"}, {"supersede"},
		{"accept"}, {"reject"}, {"record"}, {"timeline"},
		{"config"}, {"config", "set"}, {"version"},
	}
	for _, cmd := range commands {
		for _, flag := range []string{"--help", "-h"} {
			args := append(append([]string{}, cmd...), flag)
			out := captureStdout(t, func() int { return run(args) })
			if !strings.HasPrefix(out, "usage: trace ") {
				t.Fatalf("%v: want usage on stdout, got %q", args, out)
			}
		}
	}
	// help <cmd> form, and dispatcher help word.
	out := captureStdout(t, func() int { return run([]string{"help", "decide"}) })
	if !strings.HasPrefix(out, "usage: trace decide") {
		t.Fatalf("help decide: %q", out)
	}
	out = captureStdout(t, func() int { return run([]string{"install", "help"}) })
	if !strings.HasPrefix(out, "usage: trace install") {
		t.Fatalf("install help: %q", out)
	}
	// Unknown command stays a usage error even with --help.
	if code := run([]string{"bogus", "--help"}); code != exitUsage {
		t.Fatalf("bogus --help exit = %d want %d", code, exitUsage)
	}
}
