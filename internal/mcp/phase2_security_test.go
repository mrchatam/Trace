package mcp_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	// Forged user accept of that proposal also fails closed.
	_, _, err = tracemcp.CallPropose(srv, ctx, tracemcp.ProposeInput{
		Action: "accept", DecisionID: "Skeleton", Actor: "user:ali",
	})
	if err == nil {
		t.Fatal("MCP forged user accept auto-signed; want fail-closed")
	}
}

// Phase 2/4: MCP has no decision-overwrite surface at all (trace_add
// removed in Phase 4); an agent superseding a user-authority
// decision must not alter the accepted rule.
func TestPhase2MCPNoDecisionOverwrite(t *testing.T) {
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
	res, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "supersede", DecisionID: root.ID,
		Title: "Hijacked", Rule: "separate admin signup", Why: "w",
		Actor: "agent:x", Authority: "agent",
	})
	if err == nil {
		// Proposal outcome is acceptable; accepted overwrite is not.
		if text := tracemcp.ResultText(t, res); strings.Contains(text, `"lifecycle":"accepted"`) &&
			strings.Contains(text, "Hijacked") {
			t.Fatalf("agent supersede overwrote user decision: %s", text)
		}
	}
	rules, _, err := tracemcp.CallRules(srv, ctx, tracemcp.RulesInput{Path: "auth/login.go"})
	if err != nil {
		t.Fatal(err)
	}
	if text := tracemcp.ResultText(t, rules); strings.Contains(text, "separate admin signup") &&
		!strings.Contains(text, "pending") {
		t.Fatalf("governing rules hijacked: %s", text)
	}
}
