package relay

import (
	"context"
	"encoding/json"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"github.com/w4jnl/flok/internal/link/tunnel"
	"github.com/w4jnl/flok/internal/link/wire"
)

// frameConn is one connection's frames: WebSocket text messages on /link and /api/ws, lines of
// JSON inside the TLS tunnel on /link/tls.
type frameConn interface {
	Read(ctx context.Context) ([]byte, error)
	Write(ctx context.Context, frame []byte) error
	Close(code websocket.StatusCode, reason string) error
	CloseNow() error
}

type wsConn struct{ ws *websocket.Conn }

func (c wsConn) Read(ctx context.Context) ([]byte, error) {
	_, data, err := c.ws.Read(ctx)
	return data, err
}

func (c wsConn) Write(ctx context.Context, frame []byte) error {
	return c.ws.Write(ctx, websocket.MessageText, frame)
}

// Close sends the reason in the close frame. One that does not fit there (closing would fail and
// the other end hear nothing) goes ahead in full as an error frame, and the close carries its start.
func (c wsConn) Close(code websocket.StatusCode, reason string) error {
	if len(reason) > maxCloseReason {
		tell(c, wire.Frame{Type: wire.TypeError, Error: reason})
		reason = clip(reason, maxCloseReason)
	}
	return c.ws.Close(code, reason)
}

// maxCloseReason is what a WebSocket close frame holds beside its code (RFC 6455, 5.5).
const maxCloseReason = 123

// clip cuts a text to at most n bytes, whole characters, with an ellipsis.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	n -= len("…")
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// tell writes a last frame straight to a connection about to be closed.
func tell(c frameConn, f wire.Frame) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if data, err := json.Marshal(f); err == nil {
		_ = c.Write(ctx, data)
	}
}

func (c wsConn) CloseNow() error { return c.ws.CloseNow() }

type tunnelConn struct {
	ws *websocket.Conn
	t  *tunnel.Conn
}

func (c tunnelConn) Read(ctx context.Context) ([]byte, error) { return c.t.Read(ctx) }

func (c tunnelConn) Write(ctx context.Context, frame []byte) error { return c.t.Write(ctx, frame) }

// Close tells the reason inside the tunnel, as an error frame, and closes the WebSocket with the
// code alone: the outer close frame is what a proxy reads, and a reason can name the instance.
func (c tunnelConn) Close(code websocket.StatusCode, reason string) error {
	tell(c, wire.Frame{Type: wire.TypeError, Error: reason})
	return c.ws.Close(code, "")
}

func (c tunnelConn) CloseNow() error { return c.ws.CloseNow() }
