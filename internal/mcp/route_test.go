package mcp_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tracemcp "github.com/mrchatam/Trace/internal/mcp"
	"github.com/mrchatam/Trace/internal/store"
)

// trace_decide action=route mirrors `trace route`, incl. custom
// config routes and record.
func TestMCPRouteAction(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	cfg := `{"actor":"agent:a","routes":[{"name":"payments-skill","kind":"skill","when":["checkout"],"reason":"payments are regulated"}]}`
	if err := os.MkdirAll(filepath.Join(dir, ".trace"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".trace", "config.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := tracemcp.NewServer(tracemcp.Options{ProjectRoot: dir})
	ctx := context.Background()
	res, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "route", Text: "fix failing checkout auth test",
		Paths: []string{"billing/cart.go", "auth/login.go"},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := mustText(t, res)
	for _, want := range []string{`"route"`, "payments-skill", "security-review", "test-and-build", "trace_rules", "reasons"} {
		if !strings.Contains(text, want) {
			t.Fatalf("route action missing %q: %s", want, text)
		}
	}
	// Record with a session scope.
	res, _, err = tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "route", Text: "fix bug", Record: true, SessionID: "sess-mcp-route",
	})
	if err != nil {
		t.Fatal(err)
	}
	if text = mustText(t, res); !strings.Contains(text, "recorded_event_id") {
		t.Fatalf("record route: %s", text)
	}
	if _, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{Action: "route"}); err == nil {
		t.Fatal("empty route must error")
	}
}
