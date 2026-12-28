package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/store"
)

const mcpInitialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"probe","version":"0"}}}` + "\n"
const mcpInitialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n"

func seedRulesProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := domain.New(st).Decide(context.Background(), domain.DecideInput{
		Title: "Unified auth", Rule: "one signup/login",
		Why: "one identity", Authority: "user", Actor: "user:ali",
		AppliesTo: []string{"auth/**"},
	}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func responseIDs(t *testing.T, out string) map[float64]map[string]any {
	t.Helper()
	byID := map[float64]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatalf("bad response line %q: %v", line, err)
		}
		if id, ok := msg["id"].(float64); ok {
			byID[id] = msg
		}
	}
	return byID
}

// T35: piped requests followed by immediate EOF must all be
// answered. Before the drain wrapper this produced zero responses
// and exit 0 (jsonrpc2 teardown dropped queued handlers).
func TestStdioEOFDrainsQueuedRequests(t *testing.T) {
	dir := seedRulesProject(t)
	input := mcpInitialize + mcpInitialized +
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n" +
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"trace_rules","arguments":{"core":true}}}` + "\n" +
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"trace_rules","arguments":{"path":"auth/login.tsx"}}}` + "\n"
	var out bytes.Buffer
	srv := NewServer(Options{ProjectRoot: dir})
	if err := srv.runStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("runStdio: %v", err)
	}
	byID := responseIDs(t, out.String())
	for _, id := range []float64{1, 2, 3, 4} {
		msg, ok := byID[id]
		if !ok {
			t.Fatalf("missing response id %v; got %d responses:\n%s", id, len(byID), out.String())
		}
		if _, isErr := msg["error"]; isErr {
			t.Fatalf("response id %v is an error: %v", id, msg)
		}
	}
	if !strings.Contains(out.String(), "trace_rules") {
		t.Fatalf("tools/list response missing trace_rules:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "one signup/login") {
		t.Fatalf("trace_rules response missing governing rule:\n%s", out.String())
	}
}

// Interactive stdio is unchanged: responses flush per request while
// stdin stays open, and the server exits cleanly at EOF.
func TestStdioInteractiveFlushBeforeEOF(t *testing.T) {
	dir := seedRulesProject(t)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	srv := NewServer(Options{ProjectRoot: dir})
	done := make(chan error, 1)
	go func() { done <- srv.runStdio(context.Background(), inR, outW) }()
	reader := bufio.NewReader(outR)
	readLine := func() string {
		t.Helper()
		type result struct {
			line string
			err  error
		}
		ch := make(chan result, 1)
		go func() {
			line, err := reader.ReadString('\n')
			ch <- result{line, err}
		}()
		select {
		case r := <-ch:
			if r.err != nil {
				t.Fatalf("read response: %v", r.err)
			}
			return r.line
		case <-time.After(10 * time.Second):
			t.Fatal("no response while stdin still open (flush broken)")
			return ""
		}
	}
	if _, err := io.WriteString(inW, mcpInitialize); err != nil {
		t.Fatal(err)
	}
	if line := readLine(); !strings.Contains(line, `"id":1`) {
		t.Fatalf("first response = %s, want id 1", line)
	}
	if _, err := io.WriteString(inW, mcpInitialized+
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	if line := readLine(); !strings.Contains(line, `"id":2`) {
		t.Fatalf("second response = %s, want id 2", line)
	}
	if err := inW.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runStdio after EOF: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("server did not exit after EOF")
	}
}

// A request whose response never comes must not wedge EOF forever:
// the drain timeout bounds the wait.
type fakeConn struct {
	reads []struct {
		msg jsonrpc.Message
		err error
	}
}

func (f *fakeConn) Read(context.Context) (jsonrpc.Message, error) {
	next := f.reads[0]
	f.reads = f.reads[1:]
	return next.msg, next.err
}
func (f *fakeConn) Write(context.Context, jsonrpc.Message) error { return nil }
func (f *fakeConn) Close() error                                 { return nil }
func (f *fakeConn) SessionID() string                            { return "" }

type fakeTransport struct{ conn sdkmcp.Connection }

func (f fakeTransport) Connect(context.Context) (sdkmcp.Connection, error) {
	return f.conn, nil
}

func TestDrainTimeoutBoundsEOFWait(t *testing.T) {
	id, err := jsonrpc.MakeID(float64(1))
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeConn{reads: []struct {
		msg jsonrpc.Message
		err error
	}{
		{msg: &jsonrpc.Request{ID: id, Method: "tools/list"}},
		{err: io.EOF},
	}}
	conn, err := (&drainTransport{
		inner: fakeTransport{fake}, timeout: 50 * time.Millisecond,
	}).Connect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Read(context.Background()); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := conn.Read(context.Background()); err != io.EOF {
		t.Fatalf("second Read err = %v, want EOF", err)
	}
	if elapsed := time.Since(start); elapsed < 40*time.Millisecond || elapsed > 5*time.Second {
		t.Fatalf("EOF delivered after %v, want ~50ms drain timeout", elapsed)
	}
}
