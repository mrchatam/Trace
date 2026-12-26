package mcp

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Stdio EOF drain (T35).
//
// The go-sdk stdio transport hands the jsonrpc2 layer a connection
// whose Read returns io.EOF as soon as stdin closes. jsonrpc2
// treats that as connection teardown and drops requests that were
// read but whose handlers have not written responses yet — so a
// piped session (`printf '…initialize…tools/list…' | trace-mcp`)
// produced zero responses and exit 0. Interactive clients never
// noticed: they keep stdin open until responses arrive.
//
// drainTransport wraps the SDK IOTransport connection and delays
// delivering the read error (EOF) until every request read so far
// has had its response written, bounded by a timeout so a hung
// handler cannot wedge shutdown forever. While stdin stays open
// nothing changes: messages pass through untouched and responses
// flush per request as before. Notifications (no id) expect no
// response and are not tracked; server-initiated requests are not
// tracked either (after EOF no client response can arrive, and
// Trace sends none).

// stdioDrainTimeout bounds how long EOF delivery waits for
// in-flight responses. Tool calls are local store work; 30s is far
// beyond any of them, and the bound only matters for a hung handler.
const stdioDrainTimeout = 30 * time.Second

type drainTransport struct {
	inner   sdkmcp.Transport
	timeout time.Duration
}

func (t *drainTransport) Connect(ctx context.Context) (sdkmcp.Connection, error) {
	conn, err := t.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	timeout := t.timeout
	if timeout <= 0 {
		timeout = stdioDrainTimeout
	}
	return &drainConn{
		inner:   conn,
		timeout: timeout,
		pending: map[string]int{},
		changed: make(chan struct{}),
	}, nil
}

type drainConn struct {
	inner   sdkmcp.Connection
	timeout time.Duration

	mu      sync.Mutex
	pending map[string]int // request id -> awaiting response count
	changed chan struct{}  // broadcast: closed+recreated on change
	closed  bool
}

func drainIDKey(id jsonrpc.ID) string {
	// Raw is nil | float64 | string; %T keeps "1" and 1 distinct.
	return fmt.Sprintf("%T:%v", id.Raw(), id.Raw())
}

func (c *drainConn) broadcastLocked() {
	close(c.changed)
	c.changed = make(chan struct{})
}

func (c *drainConn) Read(ctx context.Context) (jsonrpc.Message, error) {
	msg, err := c.inner.Read(ctx)
	if msg != nil {
		if req, ok := msg.(*jsonrpc.Request); ok && req.ID.IsValid() {
			c.mu.Lock()
			c.pending[drainIDKey(req.ID)]++
			c.mu.Unlock()
		}
		return msg, nil
	}
	if err != nil {
		// EOF (or a read failure): hold teardown until queued
		// requests have their responses on the wire.
		c.waitDrain(ctx)
		return nil, err
	}
	return msg, err
}

func (c *drainConn) Write(ctx context.Context, msg jsonrpc.Message) error {
	err := c.inner.Write(ctx, msg)
	if resp, ok := msg.(*jsonrpc.Response); ok && resp.ID.IsValid() {
		c.mu.Lock()
		key := drainIDKey(resp.ID)
		if c.pending[key] <= 1 {
			delete(c.pending, key)
		} else {
			c.pending[key]--
		}
		c.broadcastLocked()
		c.mu.Unlock()
	}
	return err
}

func (c *drainConn) Close() error {
	c.mu.Lock()
	c.closed = true
	c.broadcastLocked()
	c.mu.Unlock()
	return c.inner.Close()
}

func (c *drainConn) SessionID() string { return c.inner.SessionID() }

// waitDrain blocks until no read request awaits a response, the
// connection is closed from the other side, ctx ends, or the drain
// timeout expires — whichever comes first.
func (c *drainConn) waitDrain(ctx context.Context) {
	timer := time.NewTimer(c.timeout)
	defer timer.Stop()
	for {
		c.mu.Lock()
		if len(c.pending) == 0 || c.closed {
			c.mu.Unlock()
			return
		}
		changed := c.changed
		c.mu.Unlock()
		select {
		case <-changed:
		case <-timer.C:
			return
		case <-ctx.Done():
			return
		}
	}
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }
