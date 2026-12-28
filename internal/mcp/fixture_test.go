package mcp_test

import (
	"context"
	"testing"

	tracemcp "github.com/mrchatam/Trace/internal/mcp"
	"github.com/mrchatam/Trace/internal/store"
)

// writeFixture creates an initialized project and returns its root
// and context.
func writeFixture(t *testing.T) (string, context.Context) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return dir, context.Background()
}

func addServer(t *testing.T, dir string) *tracemcp.Server {
	t.Helper()
	return tracemcp.NewServer(tracemcp.Options{ProjectRoot: dir})
}
