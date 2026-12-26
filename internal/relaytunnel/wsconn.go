package relaytunnel

import (
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"
)

const (
	wsMaxFrameBytes   = 4 << 20
	wsWriteChunkBytes = 256 << 10
	wsWriteTimeout    = 30 * time.Second

	yamuxKeepAliveInterval = 20 * time.Second
	yamuxStreamWindowBytes = 2 << 20

	// CloseCodeReplaced is sent by the relay when another host registers the same rid or endpoint_id.
	CloseCodeReplaced   = 4000
	CloseReasonReplaced = "replaced"
)

func newYamuxConfig() *yamux.Config {
	cfg := yamux.DefaultConfig()
	cfg.EnableKeepAlive = true
	cfg.KeepAliveInterval = yamuxKeepAliveInterval
	cfg.ConnectionWriteTimeout = wsWriteTimeout
	cfg.MaxStreamWindowSize = yamuxStreamWindowBytes
	cfg.LogOutput = io.Discard
	return cfg
}

// wsNetConn adapts a gorilla/websocket connection to net.Conn for yamux multiplexing.
type wsNetConn struct {
	ws *websocket.Conn

	readMu sync.Mutex
	reader io.Reader

	writeMu       sync.Mutex
	writeDeadline time.Time

	peerCloseCode atomic.Int32

	closeOnce sync.Once
	closeErr  error
}

func newWSNetConn(ws *websocket.Conn) *wsNetConn {
	ws.SetReadLimit(wsMaxFrameBytes)
	c := &wsNetConn{ws: ws}
	prevClose := ws.CloseHandler()
	ws.SetCloseHandler(func(code int, text string) error {
		c.peerCloseCode.CompareAndSwap(0, int32(code))
		if prevClose != nil {
			return prevClose(code, text)
		}
		return nil
	})
	return c
}

func (c *wsNetConn) PeerCloseCode() int {
	return int(c.peerCloseCode.Load())
}

func (c *wsNetConn) Read(p []byte) (int, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()

	for {
		if c.reader == nil {
			msgType, r, err := c.ws.NextReader()
			if err != nil {
				var closeErr *websocket.CloseError
				if errors.As(err, &closeErr) {
					c.peerCloseCode.CompareAndSwap(0, int32(closeErr.Code))
				}
				return 0, normalizeWSError(err)
			}
			if msgType != websocket.BinaryMessage {
				continue
			}
			c.reader = r
		}
		n, err := c.reader.Read(p)
		if errors.Is(err, io.EOF) {
			c.reader = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		if err != nil {
			var closeErr *websocket.CloseError
			if errors.As(err, &closeErr) {
				c.peerCloseCode.CompareAndSwap(0, int32(closeErr.Code))
			}
			c.reader = nil
			return n, normalizeWSError(err)
		}
		return n, nil
	}
}

func (c *wsNetConn) Write(p []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	total := 0
	for len(p) > 0 {
		chunk := p
		if len(chunk) > wsWriteChunkBytes {
			chunk = p[:wsWriteChunkBytes]
		}
		deadline := c.writeDeadline
		if deadline.IsZero() {
			deadline = time.Now().Add(wsWriteTimeout)
		}
		if err := c.ws.SetWriteDeadline(deadline); err != nil {
			return total, err
		}
		if err := c.ws.WriteMessage(websocket.BinaryMessage, chunk); err != nil {
			return total, normalizeWSError(err)
		}
		total += len(chunk)
		p = p[len(chunk):]
	}
	return total, nil
}

func (c *wsNetConn) Close() error {
	return c.CloseWithCode(websocket.CloseNormalClosure, "")
}

func (c *wsNetConn) CloseWithCode(code int, reason string) error {
	c.closeOnce.Do(func() {
		c.writeMu.Lock()
		_ = c.ws.SetWriteDeadline(time.Now().Add(time.Second))
		_ = c.ws.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(code, reason),
			time.Now().Add(time.Second),
		)
		c.writeMu.Unlock()
		c.closeErr = c.ws.Close()
	})
	return c.closeErr
}

func (c *wsNetConn) LocalAddr() net.Addr  { return c.ws.LocalAddr() }
func (c *wsNetConn) RemoteAddr() net.Addr { return c.ws.RemoteAddr() }

func (c *wsNetConn) SetDeadline(t time.Time) error {
	if err := c.SetReadDeadline(t); err != nil {
		return err
	}
	return c.SetWriteDeadline(t)
}

func (c *wsNetConn) SetReadDeadline(t time.Time) error {
	return c.ws.SetReadDeadline(t)
}

func (c *wsNetConn) SetWriteDeadline(t time.Time) error {
	c.writeMu.Lock()
	c.writeDeadline = t
	c.writeMu.Unlock()
	return nil
}

func normalizeWSError(err error) error {
	if err == nil {
		return nil
	}
	if websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
		return io.EOF
	}
	return err
}
