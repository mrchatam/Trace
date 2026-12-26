package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func candidateTitles(cs []extractCandidate) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Confidence+" "+c.Title)
	}
	return out
}

func TestExtractTextSignalsAndSkips(t *testing.T) {
	md := `# Notes

We decided to use Postgres instead of MySQL because transactions matter.
Sessions must be server-side, never stored in localStorage.
We should probably add caching later.
Should we use Redis or Memcached?
https://example.com/only-a-url
That part is not decided yet, we must revisit it.
The deploy finished at noon yesterday.

` + "```" + `
We decided to use MongoDB instead of Postgres.
` + "```" + `

- rule: already batch-captured, never extract this
- Always run the full test suite before merging.

<!-- trace:core-rules:start -->
- **D1 Existing** (layer 0, authority=user)
  Rule: never extract the generated core block
<!-- trace:core-rules:end -->
`
	cs := finalizeCandidates(extractFromText(md, "notes.md"))
	got := strings.Join(candidateTitles(cs), "\n")
	for _, want := range []string{
		"high Use Postgres instead of MySQL",
		"medium Sessions must be server-side, never stored in localStorage",
		"low We should probably add caching later",
		"medium Always run the full test suite before merging",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if len(cs) != 4 {
		t.Fatalf("want exactly 4 candidates (question/URL/undecided/fence/batch-field/core-rules skipped), got %d:\n%s", len(cs), got)
	}
	for _, c := range cs {
		if c.Authority != "agent" || !strings.HasPrefix(c.Source, "notes.md:") ||
			!strings.Contains(c.Why, c.Source) {
			t.Fatalf("candidate missing authority/source/why-ref: %+v", c)
		}
	}
}

func TestExtractADRSections(t *testing.T) {
	adr := `# ADR-001: Use server sessions

## Status

Accepted

## Context

The app needs sessions. Cookies are available everywhere.

## Decision

- Use opaque server-side session ids for all hierarchies.
- Admin is a role on the unified session, not a separate login.

### Storage

| Item | Decision |
|------|----------|
| Store | Postgres table, never Redis |
| TTL | 30 days sliding |

## Consequences

- Session revocation is immediate.
- Operators must monitor the sessions table size.

## Alternatives rejected

- JWTs everywhere, never server state.
`
	cs := finalizeCandidates(extractFromText(adr, "adr.md"))
	got := strings.Join(candidateTitles(cs), "\n")
	for _, want := range []string{
		"high Use opaque server-side session ids for all hierarchies",
		"high Admin is a role on the unified session, not a separate login",
		"high Storage", // subsection collapses its table rows into one
		"low Session revocation is immediate",
		"medium Operators must monitor the sessions table size",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "JWT") {
		t.Fatalf("rejected alternative extracted as a rule:\n%s", got)
	}
	if len(cs) != 5 {
		t.Fatalf("want 5 candidates, got %d:\n%s", len(cs), got)
	}
	// Auth/session skeleton language guesses layer 0.
	if cs[0].Layer != 0 && cs[1].Layer != 0 {
		t.Fatalf("session/auth candidates should guess layer 0: %+v", cs[:2])
	}
}

func TestExtractTranscript(t *testing.T) {
	transcript := `User: Should we use Redis or Postgres?
Assistant: We decided to use Postgres instead of Redis because we need transactions.
User: Never store passwords in plain text.
Assistant: ok https://example.com
We should probably add caching later.
`
	cs := finalizeCandidates(extractFromText(transcript, "stdin"))
	if len(cs) != 3 {
		t.Fatalf("want 3, got %v", candidateTitles(cs))
	}
	if cs[0].Confidence != "high" || cs[0].Source != "stdin:2" {
		t.Fatalf("first = %+v", cs[0])
	}
	if cs[1].Confidence != "medium" || cs[2].Confidence != "low" {
		t.Fatalf("confidences = %v", candidateTitles(cs))
	}
}

func TestExtractDedupeAndUniqueTitles(t *testing.T) {
	md := `We should use Postgres for the main database store.
We decided to use Postgres for the main database store.
Never log secrets or tokens anywhere in the system.
Never log tokens or secrets anywhere in the system.
Always back up the database before every migration run.
`
	cs := finalizeCandidates(extractFromText(md, "x.md"))
	if len(cs) != 3 {
		t.Fatalf("near-duplicates not deduped: %v", candidateTitles(cs))
	}
	// Higher-confidence copy wins the dedupe.
	if cs[0].Confidence != "high" {
		t.Fatalf("dedupe kept %q, want high: %v", cs[0].Confidence, candidateTitles(cs))
	}
	// Same title, different rules -> uniquified for batch capture.
	dup := finalizeCandidates([]extractCandidate{
		{Title: "Same", Rule: "always do the first thing carefully", Confidence: "medium"},
		{Title: "Same", Rule: "never do the second thing at all", Confidence: "medium"},
	})
	if len(dup) != 2 || dup[0].Title == dup[1].Title {
		t.Fatalf("titles not uniquified: %+v", dup)
	}
}

func TestExtractGitCannedLog(t *testing.T) {
	// \x1e record, \x1f field separators, STAT marker then numstat.
	log := "\x1eaaaaaaa1111\x1ffeat(auth): unified session for all hierarchies\x1f" +
		"One signup/login because separate admin realms drifted apart.\n" +
		"Co-authored-by: Someone <s@example.com>\n\x1fSTAT\n10\t2\tcmd/auth.go\n5\t0\tinternal/session.go\n" +
		"\x1ebbbbbbb2222\x1ffix(cli): --json accepted everywhere\x1f" +
		"Governance commands define it; others strip it as a no-op.\n\x1fSTAT\n3\t1\tcmd/root.go\n" +
		"\x1eccccccc3333\x1fchore(graph): regenerate graph.json\x1f" +
		"Regenerated from the merged store, 19 decisions.\n\x1fSTAT\n100\t90\ttrace/graph.json\n" +
		"\x1eddddddd4444\x1fdocs: refresh README\x1f" +
		"We decided to keep the README short instead of duplicating help text.\n\x1fSTAT\n2\t8\tREADME.md\n" +
		"\x1eeeeeeee5555\x1ffix(install): gap pass guidance\x1f\x1fSTAT\n1\t1\tcmd/install.go\n"
	commits := parseGitLog(log)
	if len(commits) != 5 {
		t.Fatalf("parsed %d commits", len(commits))
	}
	if commits[0].added != 15 || commits[0].deleted != 2 || len(commits[0].files) != 2 {
		t.Fatalf("stat parse = %+v", commits[0])
	}
	cs := finalizeCandidates(candidatesFromCommits(commits))
	got := strings.Join(candidateTitles(cs), "\n")
	for _, want := range []string{
		"medium Unified session for all hierarchies", // feat + because rationale
		"low --json accepted everywhere",             // fix + body, no rationale
		"high Keep the README short instead of duplicating help text",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if len(cs) != 3 {
		t.Fatalf("chore and body-less fix must yield nothing; got %d:\n%s", len(cs), got)
	}
	if !strings.Contains(cs[0].Why, "git") && !strings.Contains(cs[0].Why, "aaaaaaa") {
		t.Fatalf("why must carry commit ref: %q", cs[0].Why)
	}
	if !strings.Contains(cs[0].Why, "2 file(s) changed (+15/-2)") {
		t.Fatalf("why must carry diff stat: %q", cs[0].Why)
	}
	if cs[0].Source != "git:aaaaaaa" || cs[0].Layer != 0 {
		t.Fatalf("auth candidate = %+v", cs[0])
	}
}

func TestExtractOutputParsesAsBatch(t *testing.T) {
	cs := finalizeCandidates(extractFromText(
		"We decided to use Postgres instead of MySQL because transactions matter.\n"+
			"Sessions must be server-side, never stored in localStorage.\n", "notes.md"))
	md := renderExtractMarkdown(cs, "notes.md")
	entries, err := parseDecisionsMarkdown(md)
	if err != nil {
		t.Fatalf("extract output does not parse as batch capture: %v\n%s", err, md)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d\n%s", len(entries), md)
	}
	for _, e := range entries {
		if e.in.Rule == "" || e.in.Authority != "agent" || e.in.Layer == nil {
			t.Fatalf("entry = %+v", e.in)
		}
		if strings.Contains(e.in.Why, "confidence") || strings.Contains(e.in.Why, "<!--") {
			t.Fatalf("HTML comment leaked into why: %q", e.in.Why)
		}
		if !strings.Contains(e.in.Why, "notes.md:") {
			t.Fatalf("why missing source ref: %q", e.in.Why)
		}
	}
	if !strings.Contains(md, "confidence: high") || !strings.Contains(md, "decide --from-file") {
		t.Fatalf("markdown missing confidence comment / next-step hint:\n%s", md)
	}
}

func TestExtractCLI(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(path, []byte("# Rules\n\nNever commit secrets to the repository.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := captureStdout(t, func() int { return run([]string{"-C", dir, "extract", "--from-file", path}) })
	if !strings.Contains(out, "## Never commit secrets") || !strings.Contains(out, "- authority: agent") {
		t.Fatalf("extract --from-file:\n%s", out)
	}
	// --json structured form.
	out = captureStdout(t, func() int {
		return run([]string{"-C", dir, "extract", "--from-file", path, "--json"})
	})
	var resp struct {
		OK         bool               `json:"ok"`
		Count      int                `json:"count"`
		Candidates []extractCandidate `json:"candidates"`
		NextStep   string             `json:"next_step"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("extract json: %v (%s)", err, out)
	}
	if !resp.OK || resp.Count != 1 || len(resp.Candidates) != 1 ||
		resp.Candidates[0].Confidence != "medium" || !strings.Contains(resp.NextStep, "--dry-run") {
		t.Fatalf("extract json = %+v", resp)
	}
	// Exactly one source; unknown flags are usage errors. Extract
	// needs no store: dir was never init'ed and nothing was written.
	for _, args := range [][]string{
		{"-C", dir, "extract"},
		{"-C", dir, "extract", "--from-file", path, "--stdin"},
		{"-C", dir, "extract", "--bogus"},
		{"-C", dir, "extract", "--from-git"},
	} {
		if code := run(args); code != exitUsage {
			t.Fatalf("%v exit = %d, want usage", args, code)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".trace")); !os.IsNotExist(err) {
		t.Fatalf("extract created a store: %v", err)
	}
	// Missing file is an operational failure, not usage.
	if code := run([]string{"-C", dir, "extract", "--from-file", filepath.Join(dir, "nope.md")}); code != exitFail {
		t.Fatalf("missing file exit = %d, want %d", code, exitFail)
	}
}

func TestExtractGitTempRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	commit := func(file, content, subject, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		git("add", file)
		git("commit", "-q", "-m", subject, "-m", body)
	}
	commit("a.txt", "a\n", "chore: initial commit", "Seed the repo.")
	commit("b.txt", "b\n", "feat(auth): unified session", "One login for all hierarchies because separate realms drift.")
	commit("c.txt", "c\n", "chore(graph): regenerate", "Regenerated output only.")

	out := captureStdout(t, func() int {
		return run([]string{"-C", dir, "extract", "--from-git", "HEAD~2..HEAD", "--json"})
	})
	var resp struct {
		Count      int                `json:"count"`
		Candidates []extractCandidate `json:"candidates"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("git extract json: %v (%s)", err, out)
	}
	if resp.Count != 1 || resp.Candidates[0].Confidence != "medium" ||
		!strings.HasPrefix(resp.Candidates[0].Source, "git:") ||
		!strings.Contains(resp.Candidates[0].Why, "file(s) changed") {
		t.Fatalf("git extract = %+v", resp)
	}
	// Bad range fails operationally with git's message.
	if code := run([]string{"-C", dir, "extract", "--from-git", "nope..HEAD"}); code != exitFail {
		t.Fatalf("bad range exit = %d, want %d", code, exitFail)
	}
}

func TestExtractLayerGuess(t *testing.T) {
	cases := map[string]int{
		"Unified auth for all hierarchies, one identity system": 0,
		"SQLite is the storage engine for the local database":   0,
		"The --json flag on cmd/trace/root.go defaults to off":  2,
		"Always run the full test suite before merging":         1,
	}
	for text, want := range cases {
		if got := guessLayer(text); got != want {
			t.Fatalf("guessLayer(%q) = %d, want %d", text, got, want)
		}
	}
}
