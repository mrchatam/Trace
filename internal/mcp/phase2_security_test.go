package mcp_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/mrchatam/Trace/internal/domain"
	tracemcp "github.com/mrchatam/Trace/internal/mcp"
	"github.com/mrchatam/Trace/internal/store"
)

// Phase 2: trace-mcp must never auto-sign user-authority actions,
// even when the user private key exists on the host (TRACE_USER_KEY
// and ~/.config/trace/user.key both planted). MCP is an agent
// caller; only an explicit caller proof counts.
func TestPhase2MCPNeverAutoSigns(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	pub, priv, err := domain.GenerateUserKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".trace"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{"user_public_key":"` + pub + `"}`
	if err := os.WriteFile(filepath.Join(dir, ".trace", "config.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	// Plant the private key everywhere auto-signing used to look.
	home := t.TempDir()
	keyPath := filepath.Join(home, ".config", "trace", "user.key")
	if err := domain.WriteUserKeyFile(keyPath, priv, false); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("TRACE_USER_KEY", keyPath)

	srv := tracemcp.NewServer(tracemcp.Options{ProjectRoot: dir})
	ctx := context.Background()

	// Forged user decide via MCP: must fail, not auto-sign.
	_, _, err = tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "decide", Title: "Skeleton", Rule: "multi-page",
		Why: "w", Actor: "user:ali",
	})
	if err == nil {
		t.Fatal("MCP user decide auto-signed; want fail-closed")
	}
	// Agent decide with user authority becomes a proposal.
	res, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "decide", Title: "Skeleton", Rule: "multi-page",
		Why: "w", Actor: "agent:x", Authority: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	if text := tracemcp.ResultText(t, res); !strings.Contains(text, `"lifecycle":"proposed"`) {
		t.Fatalf("agent user-authority decide not proposed: %s", text)
	}
	// trace_add kind=decision forged user also fails closed.
	_, _, err = tracemcp.CallAdd(srv, ctx, tracemcp.AddInput{
		Kind: "decision", Title: "Root2", Rule: "r", Why: "w", Actor: "user:ali",
	})
	if err == nil {
		t.Fatal("MCP trace_add user decision auto-signed; want fail-closed")
	}
}

// Phase 2: trace_add replace=true must never overwrite a decision.
func TestPhase2MCPAddDecisionReplaceRefused(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := domain.New(st)
	ctx := context.Background()
	root, err := svc.Decide(ctx, domain.DecideInput{
		Title: "Unified auth", Rule: "one login", Why: "w", Actor: "user:ali",
	})
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	srv := tracemcp.NewServer(tracemcp.Options{ProjectRoot: dir})
	_, _, err = tracemcp.CallAdd(srv, ctx, tracemcp.AddInput{
		Kind: "decision", ID: root.ID, Replace: true,
		Title: "Hijacked", Rule: "separate admin signup", Why: "w",
		Actor: "agent:x", Authority: "agent",
	})
	if err == nil || !strings.Contains(err.Error(), "never overwritten") {
		t.Fatalf("replace decision err=%v want never-overwritten refusal", err)
	}
	// Non-decision replace still works.
	taskID := uuid.NewString()
	if _, _, err := tracemcp.CallAdd(srv, ctx, tracemcp.AddInput{
		Kind: "task", ID: taskID, Title: "T1",
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := tracemcp.CallAdd(srv, ctx, tracemcp.AddInput{
		Kind: "task", ID: taskID, Replace: true, Title: "T1 renamed",
	}); err != nil {
		t.Fatalf("task replace should still work: %v", err)
	}
}
