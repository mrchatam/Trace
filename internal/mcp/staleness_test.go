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

// trace_why action=stale mirrors `trace stale` (Phase 4).
func TestMCPStaleAction(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"),
		[]byte("module example.com/x\n\ngo 1.26.0\n\nrequire github.com/google/uuid v1.6.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	srv := tracemcp.NewServer(tracemcp.Options{ProjectRoot: dir})
	ctx := context.Background()
	layer1 := 1.0
	if _, _, err := tracemcp.CallDecide(srv, ctx, tracemcp.DecideInput{
		Action: "decide", Title: "github.com/google/uuid v1.5.0 ids", Rule: "use github.com/google/uuid v1.5.0", Why: "pinned",
		Actor: "agent:a", Authority: "agent", Layer: &layer1,
	}); err != nil {
		t.Fatal(err)
	}
	res, _, err := tracemcp.CallWhy(srv, ctx, tracemcp.WhyInput{Action: "stale"})
	if err != nil {
		t.Fatal(err)
	}
	text := mustText(t, res)
	for _, want := range []string{`"stale"`, `"dependency_version"`, "reconfirm", "v1.6.0"} {
		if !strings.Contains(text, want) {
			t.Fatalf("stale action missing %q: %s", want, text)
		}
	}
}
