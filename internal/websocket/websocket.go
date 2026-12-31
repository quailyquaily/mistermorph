// Package websocket connects Morph's deadline-based streams to coder/websocket.
package websocket

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	ws "github.com/coder/websocket"
	"golang.org/x/net/http/httpguts"
)

const (
	TextMessage          = int(ws.MessageText)
	BinaryMessage        = int(ws.MessageBinary)
	CloseNormalClosure   = int(ws.StatusNormalClosure)
	CloseGoingAway       = int(ws.StatusGoingAway)
	ClosePolicyViolation = int(ws.StatusPolicyViolation)
)

type CloseError = ws.CloseError
type StatusCode = ws.StatusCode

func IsCloseError(err error, codes ...int) bool {
	var e ws.CloseError
	return errors.As(err, &e) && slices.Contains(codes, int(e.Code))
}

func IsWebSocketUpgrade(r *http.Request) bool {
	return httpguts.HeaderValuesContainsToken(r.Header.Values("Connection"), "upgrade") && httpguts.HeaderValuesContainsToken(r.Header.Values("Upgrade"), "websocket")
}

type Dialer struct {
	HandshakeTimeout time.Duration
	Subprotocols     []string
	NetDialContext   func(context.Context, string, string) (net.Conn, error)
	PingWait         time.Duration
}

var DefaultDialer = &Dialer{HandshakeTimeout: 45 * time.Second}

func (d Dialer) DialContext(ctx context.Context, url string, header http.Header) (*Conn, *http.Response, error) {
	if d.HandshakeTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d.HandshakeTimeout)
		defer cancel()
	}
	// Never forward authorization headers on a redirect.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if d.NetDialContext != nil {
		client.Transport = &http.Transport{DialContext: d.NetDialContext}
	}
	c := &Conn{}
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		c.LocalAddr, c.RemoteAddr = info.Conn.LocalAddr(), info.Conn.RemoteAddr()
	}})
	opts := &ws.DialOptions{HTTPClient: client, HTTPHeader: header, Subprotocols: d.Subprotocols, OnPongReceived: c.pong}
	if d.PingWait > 0 {
		c.SetReadDeadline(time.Now().Add(d.PingWait))
		opts.OnPingReceived = func(context.Context, []byte) bool { c.SetReadDeadline(time.Now().Add(d.PingWait)); return true }
	}
	conn, resp, err := ws.Dial(ctx, url, opts)
	if resp != nil && resp.Body == nil {
		resp.Body = http.NoBody
	}
	if err != nil {
		return nil, resp, err
	}
	c.Conn = conn
	return c, resp, nil
}

type Upgrader struct {
	CheckOrigin  func(*http.Request) bool
	Subprotocols []string
	OnPing       func()
}

func (u Upgrader) Upgrade(w http.ResponseWriter, r *http.Request) (*Conn, error) {
	if u.CheckOrigin != nil && !u.CheckOrigin(r) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return nil, errors.New("websocket origin not allowed")
	}
	c := &Conn{}
	c.LocalAddr, _ = r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	c.RemoteAddr, _ = net.ResolveTCPAddr("tcp", r.RemoteAddr)
	opts := &ws.AcceptOptions{Subprotocols: u.Subprotocols, InsecureSkipVerify: u.CheckOrigin != nil, OnPongReceived: c.pong}
	if u.OnPing != nil {
		opts.OnPingReceived = func(context.Context, []byte) bool { u.OnPing(); return true }
	}
	conn, err := ws.Accept(w, r, opts)
	if err != nil {
		return nil, err
	}
	c.Conn = conn
	return c, nil
}

type Conn struct {
	*ws.Conn
	LocalAddr, RemoteAddr       net.Addr
	mu                          sync.Mutex
	readDeadline, writeDeadline time.Time
	readTimer                   *time.Timer
	cancelRead                  context.CancelFunc
	pongWait                    time.Duration
}

// SetPongWait extends the active read deadline each time a pong arrives.
func (c *Conn) SetPongWait(d time.Duration) {
	c.mu.Lock()
	c.pongWait = d
	c.mu.Unlock()
	c.SetReadDeadline(time.Now().Add(d))
}

func (c *Conn) pong(context.Context, []byte) {
	c.mu.Lock()
	d := c.pongWait
	c.mu.Unlock()
	if d > 0 {
		c.SetReadDeadline(time.Now().Add(d))
	}
}

func (c *Conn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readDeadline = t
	c.updateReadTimer()
	return nil
}

// A heartbeat can extend the deadline while Read is blocked.
func (c *Conn) updateReadTimer() {
	if c.cancelRead == nil {
		return
	}
	if c.readDeadline.IsZero() {
		if c.readTimer != nil {
			c.readTimer.Stop()
		}
	} else if c.readTimer == nil {
		c.readTimer = time.AfterFunc(time.Until(c.readDeadline), c.cancelRead)
	} else {
		c.readTimer.Reset(time.Until(c.readDeadline))
	}
}

func (c *Conn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	c.writeDeadline = t
	c.mu.Unlock()
	return nil
}

func (c *Conn) ReadMessage() (int, []byte, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.mu.Lock()
	c.cancelRead = cancel
	c.updateReadTimer()
	c.mu.Unlock()
	kind, data, err := c.Read(ctx)
	c.mu.Lock()
	if c.readTimer != nil {
		c.readTimer.Stop()
	}
	c.readTimer = nil
	c.cancelRead = nil
	c.mu.Unlock()
	if err != nil && ctx.Err() != nil {
		return 0, nil, os.ErrDeadlineExceeded
	}
	return int(kind), data, err
}

func (c *Conn) ReadJSON(v any) error {
	_, data, err := c.ReadMessage()
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func (c *Conn) WriteMessage(kind int, data []byte) error {
	c.mu.Lock()
	deadline := c.writeDeadline
	c.mu.Unlock()
	ctx := context.Background()
	if !deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	return c.Write(ctx, ws.MessageType(kind), data)
}

func (c *Conn) WriteJSON(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.WriteMessage(TextMessage, data)
}

func (c *Conn) PingWithin(timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return c.Ping(ctx)
}

func (c *Conn) CloseWithCode(code int, reason string) error {
	if len(reason) > 123 {
		reason = reason[:123]
		for !utf8.ValidString(reason) {
			reason = reason[:len(reason)-1]
		}
	}
	return c.Conn.Close(ws.StatusCode(code), reason)
}

func (c *Conn) Close() error {
	err := c.CloseNow()
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}
