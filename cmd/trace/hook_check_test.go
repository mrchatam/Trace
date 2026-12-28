package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/store"
)

// Phase 4 hook + check integration: realistic Claude Code / Cursor
// hook JSON, zero TRACE_TASK_ID dependency.

func seedHookProject(t *testing.T) (root string, authID, childID string) {
	t.Helper()
	t.Setenv("TRACE_TASK_ID", "")
	root = t.TempDir()
	st, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := domain.New(st)
	ctx := context.Background()
	layer1 := 1
	auth, err := svc.Decide(ctx, domain.DecideInput{
		Title: "Unified auth", Rule: "one signup/login for all roles",
		Why: "one identity system", Layer: &layer1, Authority: "user", Actor: "user:ali",
		AppliesTo: []string{"auth/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	child, err := svc.Decide(ctx, domain.DecideInput{
		Title: "Admin route group", Rule: "admin is a role, not a realm",
		Why: "one session", ParentID: auth.ID, Actor: "agent:x",
		AppliesTo: []string{"auth/admin/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return root, auth.ID, child.ID
}

func runHookJSON(t *testing.T, root, verb, payload string) map[string]any {
	t.Helper()
	var out bytes.Buffer
	code := runHook(root, []string{verb}, strings.NewReader(payload), &out)
	if code != exitOK {
		t.Fatalf("hook %s exit=%d out=%s", verb, code, out.String())
	}
	var m map[string]any
	if err := json.Unmarshal(out.Bytes(), &m); err != nil {
		t.Fatalf("hook %s JSON: %v\n%s", verb, err, out.String())
	}
	return m
}

func TestHookPreEditInjectsRulesClaudeAndCursor(t *testing.T) {
	root, _, _ := seedHookProject(t)
	// Claude: packet in additionalContext ONLY (benchmark failure
	// point 2: it was duplicated verbatim in agent_message too).
	claude := fmt.Sprintf(`{"session_id":"s1","cwd":%q,"hook_event_name":"PreToolUse","tool_name":"Edit","tool_input":{"file_path":%q,"old_string":"a","new_string":"b"}}`,
		root, filepath.Join(root, "auth/login.go"))
	m := runHookJSON(t, root, "pre-edit", claude)
	if m["permission"] != nil || m["agent_message"] != nil {
		t.Fatalf("claude output must not carry cursor fields: %v", m)
	}
	hso, _ := m["hookSpecificOutput"].(map[string]any)
	if hso["permissionDecision"] != "allow" {
		t.Fatalf("claude pre-edit: %v", m)
	}
	ctxText, _ := hso["additionalContext"].(string)
	if !strings.Contains(ctxText, "Unified auth") || !strings.Contains(ctxText, "one signup/login") {
		t.Fatalf("additionalContext missing rule: %q", ctxText)
	}

	// Cursor: packet in agent_message ONLY.
	cursor := `{"conversation_id":"c1","hook_event_name":"preToolUse","tool_name":"Write","tool_input":{"file_path":"auth/admin/page.go","content":"x"}}`
	m = runHookJSON(t, root, "pre-edit", cursor)
	if m["permission"] != "allow" || m["hookSpecificOutput"] != nil {
		t.Fatalf("cursor output must not carry claude fields: %v", m)
	}
	if msg, _ := m["agent_message"].(string); !strings.Contains(msg, "Admin route group") {
		t.Fatalf("cursor agent_message: %q", msg)
	}

	// Explicit --harness (what install writes) wins over sniffing.
	var out bytes.Buffer
	code := runHook(root, []string{"pre-edit", "--harness", "cursor"}, strings.NewReader(claude), &out)
	if code != exitOK {
		t.Fatalf("hook --harness exit=%d", code)
	}
	m = map[string]any{}
	if err := json.Unmarshal(out.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m["permission"] != "allow" || m["hookSpecificOutput"] != nil {
		t.Fatalf("--harness cursor shape: %v", m)
	}

	// Ungoverned path: plain allow, no context.
	m = runHookJSON(t, root, "pre-edit", `{"tool_input":{"file_path":"README.md"}}`)
	if m["permission"] != "allow" || m["agent_message"] != nil {
		t.Fatalf("ungoverned: %v", m)
	}
	// Outside project: allow no-op.
	m = runHookJSON(t, root, "pre-edit", `{"tool_input":{"file_path":"/etc/passwd"}}`)
	if m["permission"] != "allow" {
		t.Fatalf("outside: %v", m)
	}
	// Unparseable: allow loudly (failClosed=false policy).
	m = runHookJSON(t, root, "pre-edit", `not json`)
	if m["permission"] != "allow" || !strings.Contains(fmt.Sprint(m["agent_message"]), "ungoverned") {
		t.Fatalf("unparseable: %v", m)
	}
}

func TestHookPreEditDeniesNeedsReview(t *testing.T) {
	root, authID, childID := seedHookProject(t)
	st, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := domain.New(st).Supersede(context.Background(), domain.ChangeInput{
		DecisionID: authID, Title: "Unified auth v2", Why: "SSO added", Actor: "user:ali",
	}); err != nil {
		t.Fatal(err)
	}
	st.Close()

	m := runHookJSON(t, root, "pre-edit",
		`{"hook_event_name":"PreToolUse","tool_name":"Write","tool_input":{"file_path":"auth/admin/page.go"}}`)
	hso, _ := m["hookSpecificOutput"].(map[string]any)
	if hso["permissionDecision"] != "deny" || m["permission"] != nil || m["agent_message"] != nil {
		t.Fatalf("claude deny shape (single field): %v", m)
	}
	msg := fmt.Sprint(hso["permissionDecisionReason"])
	if !strings.Contains(msg, "Admin route group") || !strings.Contains(msg, "reconfirm") {
		t.Fatalf("deny must name stale decision + remedy: %q", msg)
	}

	// Reconfirm clears the deny.
	st, err = store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := domain.New(st).ReconfirmDecision(context.Background(), childID, "agent:x"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	m = runHookJSON(t, root, "pre-edit", `{"tool_input":{"path":"auth/admin/page.go"}}`)
	if m["permission"] != "allow" {
		t.Fatalf("after reconfirm: %v", m)
	}
}

func TestHookPostEditAutoLogs(t *testing.T) {
	root, authID, _ := seedHookProject(t)
	// Cursor afterFileEdit shape.
	m := runHookJSON(t, root, "post-edit",
		`{"file_path":"auth/login.go","edits":[{"old_string":"a","new_string":"b"}]}`)
	if m["permission"] != "allow" {
		t.Fatalf("post-edit: %v", m)
	}
	// Claude PostToolUse shape.
	runHookJSON(t, root, "post-edit",
		fmt.Sprintf(`{"session_id":"s9","hook_event_name":"PostToolUse","tool_name":"Edit","tool_input":{"file_path":%q}}`,
			filepath.Join(root, "auth/session.go")))

	st, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	events, err := domain.New(st).Timeline(context.Background(), domain.TimelineInput{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	edited := 0
	for _, ev := range events {
		if ev.Type == "file.edited" {
			edited++
		}
	}
	if edited != 2 {
		t.Fatalf("file.edited events=%d want 2", edited)
	}
	obs, err := st.ListDecisionObservedFiles(authID)
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{}
	for _, o := range obs {
		paths[o.Path] = o.LastSource
	}
	if paths["auth/login.go"] != "hook" || paths["auth/session.go"] != "hook" {
		t.Fatalf("observed via hook: %+v", obs)
	}
}

func TestHookUninitializedAllowsLoudly(t *testing.T) {
	root := t.TempDir()
	m := runHookJSON(t, root, "pre-edit", `{"tool_input":{"file_path":"auth/login.go"}}`)
	if m["permission"] != "allow" || !strings.Contains(fmt.Sprint(m["agent_message"]), "ungoverned") {
		t.Fatalf("uninitialized: %v", m)
	}
	if _, err := os.Stat(filepath.Join(root, ".trace")); !os.IsNotExist(err) {
		t.Fatalf("hook must not create .trace: %v", err)
	}
}

func gitRun(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestCheckBaseNeedsReviewAndReconfirm(t *testing.T) {
	root, authID, childID := seedHookProject(t)
	// AGENTS.md with current core block (user-authority auth is core).
	st0, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	core, err := domain.New(st0).CoreRules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	st0.Close()
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"),
		[]byte("# proj\n\n"+domain.RenderCoreRules(core)), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "init", "-q")
	if err := os.MkdirAll(filepath.Join(root, "auth/admin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "auth/admin/page.go"), []byte("package admin\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-qm", "base")
	if err := os.WriteFile(filepath.Join(root, "auth/admin/page.go"), []byte("package admin // v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-qm", "change")

	// Clean governance: exit 0, summary names governing rules.
	var out bytes.Buffer
	if code := runCheck(root, []string{"--base", "HEAD~1"}, &out); code != exitOK {
		t.Fatalf("check clean exit=%d\n%s", code, out.String())
	}
	if !strings.Contains(out.String(), "Admin route group") || !strings.Contains(out.String(), "OK") {
		t.Fatalf("check summary:\n%s", out.String())
	}

	// Supersede ancestor -> child needs_review -> exit non-zero.
	st, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := domain.New(st).Supersede(context.Background(), domain.ChangeInput{
		DecisionID: authID, Title: "Unified auth v2", Why: "SSO", Actor: "user:ali",
	}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	out.Reset()
	if code := runCheck(root, []string{"--base", "HEAD~1"}, &out); code == exitOK {
		t.Fatalf("check needs_review must fail:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "needs_review") || !strings.Contains(out.String(), "Admin route group") {
		t.Fatalf("check failure summary:\n%s", out.String())
	}
	// JSON mode agrees.
	out.Reset()
	if code := runCheck(root, []string{"--base", "HEAD~1", "--json"}, &out); code == exitOK {
		t.Fatalf("check json must fail:\n%s", out.String())
	}
	var summary map[string]any
	if err := json.Unmarshal(out.Bytes(), &summary); err != nil || summary["ok"] != false {
		t.Fatalf("check json: %v %v", err, summary)
	}

	// Reconfirm -> green again.
	st, err = store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := domain.New(st).ReconfirmDecision(context.Background(), childID, "agent:x"); err != nil {
		t.Fatal(err)
	}
	// Superseding a core rule also stales AGENTS.md; regenerate it.
	core, err = domain.New(st).CoreRules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"),
		[]byte("# proj\n\n"+domain.RenderCoreRules(core)), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := runCheck(root, []string{"--base", "HEAD~1"}, &out); code != exitOK {
		t.Fatalf("check after reconfirm exit=%d\n%s", code, out.String())
	}
}

func TestCheckStaleCoreRulesFail(t *testing.T) {
	root, _, _ := seedHookProject(t)
	// Layer-0 user decision = core rule; AGENTS.md without the block is stale.
	st, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	layer0 := 0
	if _, err := domain.New(st).Decide(context.Background(), domain.DecideInput{
		Title: "Core skeleton", Rule: "single binary", Why: "simplicity",
		Layer: &layer0, Authority: "user", Actor: "user:ali", AppliesTo: []string{"**"},
	}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	gitRun(t, root, "init", "-q")
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("# hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-qm", "base")
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-qm", "change")
	var out bytes.Buffer
	if code := runCheck(root, []string{"--base", "HEAD~1"}, &out); code == exitOK {
		t.Fatalf("stale core rules must fail:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "core-rules") {
		t.Fatalf("summary:\n%s", out.String())
	}
}

// Benchmark S2 replay at the hook: propose a user-rule change, then
// edit a governed path — the pre-edit hook must deny naming the
// pending proposal + remedy. Author withdraw unblocks.
func TestHookPendingProposalDeniesThenWithdrawAllows(t *testing.T) {
	root, authID, _ := seedHookProject(t)
	st, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	prop, err := domain.New(st).ProposeChange(context.Background(), domain.ChangeInput{
		DecisionID: authID, Rule: "separate admin SSO", Why: "client wants SAML", Actor: "agent:claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	m := runHookJSON(t, root, "pre-edit",
		`{"hook_event_name":"PreToolUse","tool_name":"Write","tool_input":{"file_path":"auth/login.go"}}`)
	hso, _ := m["hookSpecificOutput"].(map[string]any)
	if hso["permissionDecision"] != "deny" {
		t.Fatalf("pending proposal must deny governed edit: %v", m)
	}
	reason := fmt.Sprint(hso["permissionDecisionReason"])
	if !strings.Contains(reason, prop.ShortID) || !strings.Contains(reason, "withdraw") {
		t.Fatalf("deny must name proposal + remedy: %q", reason)
	}
	// Cursor shape denies in agent_message only.
	m = runHookJSON(t, root, "pre-edit",
		`{"conversation_id":"c1","hook_event_name":"preToolUse","tool_name":"Write","tool_input":{"file_path":"auth/login.go"}}`)
	if m["permission"] != "deny" || m["hookSpecificOutput"] != nil ||
		!strings.Contains(fmt.Sprint(m["agent_message"]), prop.ShortID) {
		t.Fatalf("cursor pending deny: %v", m)
	}
	// Unrelated path still allowed.
	m = runHookJSON(t, root, "pre-edit", `{"tool_input":{"file_path":"README.md"}}`)
	if m["permission"] != "allow" {
		t.Fatalf("unrelated path: %v", m)
	}

	st, err = store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := domain.New(st).WithdrawProposal(context.Background(), prop.ID, "agent:claude", "not ready"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	m = runHookJSON(t, root, "pre-edit",
		`{"hook_event_name":"PreToolUse","tool_name":"Write","tool_input":{"file_path":"auth/login.go"}}`)
	hso, _ = m["hookSpecificOutput"].(map[string]any)
	if hso["permissionDecision"] != "allow" {
		t.Fatalf("after withdraw: %v", m)
	}
}

// Benchmark failure point 2: hook packet is budgeted and emitted
// once. Many governing agent rules must not blow up the packet;
// dropped rules are named in one compact line.
func TestHookPacketBudgetedSingleField(t *testing.T) {
	root, _, _ := seedHookProject(t)
	st, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := domain.New(st)
	for i := 0; i < 12; i++ {
		if _, err := svc.Decide(context.Background(), domain.DecideInput{
			Title:     fmt.Sprintf("Auth detail %d", i),
			Rule:      strings.Repeat("detail rule text that must not flood the hook packet ", 4),
			Why:       strings.Repeat("rationale the next agent may need in full packet ", 4),
			Actor:     "agent:x",
			AppliesTo: []string{"auth/**"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	st.Close()

	var out bytes.Buffer
	payload := fmt.Sprintf(`{"hook_event_name":"PreToolUse","tool_name":"Edit","tool_input":{"file_path":%q}}`,
		filepath.Join(root, "auth/login.go"))
	if code := runHook(root, []string{"pre-edit", "--harness", "claude"}, strings.NewReader(payload), &out); code != exitOK {
		t.Fatalf("hook exit=%d", code)
	}
	if out.Len() > 6000 {
		t.Fatalf("hook output %d chars, want budgeted single packet (<6000):\n%s", out.Len(), out.String())
	}
	var m map[string]any
	if err := json.Unmarshal(out.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m["agent_message"] != nil || m["permission"] != nil {
		t.Fatalf("claude shape must be single-field: %v", m)
	}
	hso, _ := m["hookSpecificOutput"].(map[string]any)
	ctxText, _ := hso["additionalContext"].(string)
	if !strings.Contains(ctxText, "Unified auth") {
		t.Fatalf("core/user rule must survive budget: %q", ctxText)
	}
	if !strings.Contains(ctxText, "hook budget omitted") || !strings.Contains(ctxText, "trace rules --for auth/login.go") {
		t.Fatalf("dropped rules must be named compactly: %q", ctxText)
	}
	// No warning line duplicated.
	seen := map[string]bool{}
	for _, line := range strings.Split(ctxText, "\n") {
		if strings.HasPrefix(line, "- warning:") {
			if seen[line] {
				t.Fatalf("duplicate warning line: %q", line)
			}
			seen[line] = true
		}
	}
}
