package relaye2e

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	MaxWSFrameBytes      = 4 << 20
	DefaultHandshakeWait = 10 * time.Second
	DefaultWSWriteWait   = 20 * time.Second

	CloseCodeDeviceRevoked = 4001
	CloseCodeCodeRotated   = 4002
)

var (
	ErrAuthFailed            = errors.New("relaye2e: authentication failed")
	ErrProtocol              = errors.New("relaye2e: protocol error")
	ErrPairingRetiredHandled = errors.New("relaye2e: retired pairing code stand-down sent")
)

// PairingReplacedError is returned by ClientHandshake when the responder proves possession of
// a retired connectCode via HMAC-SHA256("morph-pairing-replaced" || clientNonce).
type PairingReplacedError struct {
	Verified bool
}

func (e *PairingReplacedError) Error() string {
	return "relaye2e: pairing-replaced"
}

// FrameConn abstracts a message-oriented WebSocket transport (text frames for handshake, binary for AEAD).
type FrameConn interface {
	ReadFrame() (isBinary bool, data []byte, err error)
	WriteText(data []byte) error
	WriteBinary(data []byte) error
	SetReadDeadline(t time.Time) error
	Close() error
	CloseWithCode(code int, reason string) error
	RemoteAddr() string
}

// WSOptions configures a gorilla/websocket FrameConn wrapper.
type WSOptions struct {
	PingInterval time.Duration
	PongWait     time.Duration
	WriteTimeout time.Duration
}

// WSFrameConn wraps a *websocket.Conn as a thread-safe FrameConn with optional ping/pong keepalive.
type WSFrameConn struct {
	ws           *websocket.Conn
	writeMu      sync.Mutex
	writeTimeout time.Duration
	pongWait     time.Duration

	closeOnce sync.Once
	stopPing  chan struct{}
	closeErr  error
}

// NewWSFrameConn wraps ws and starts an optional ping loop when opts.PingInterval > 0.
func NewWSFrameConn(ws *websocket.Conn, opts WSOptions) *WSFrameConn {
	ws.SetReadLimit(MaxWSFrameBytes)
	writeTimeout := opts.WriteTimeout
	if writeTimeout <= 0 {
		writeTimeout = DefaultWSWriteWait
	}
	pongWait := opts.PongWait
	if opts.PingInterval > 0 && pongWait <= 0 {
		pongWait = opts.PingInterval * 3
	}
	fc := &WSFrameConn{
		ws:           ws,
		writeTimeout: writeTimeout,
		pongWait:     pongWait,
		stopPing:     make(chan struct{}),
	}
	if pongWait > 0 {
		_ = ws.SetReadDeadline(time.Now().Add(pongWait))
		ws.SetPongHandler(func(string) error {
			return ws.SetReadDeadline(time.Now().Add(pongWait))
		})
	}
	if opts.PingInterval > 0 {
		go fc.pingLoop(opts.PingInterval)
	}
	return fc
}

func (c *WSFrameConn) pingLoop(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-c.stopPing:
			return
		case <-ticker.C:
			c.writeMu.Lock()
			err := c.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(c.writeTimeout))
			c.writeMu.Unlock()
			if err != nil {
				_ = c.Close()
				return
			}
		}
	}
}

func (c *WSFrameConn) ReadFrame() (bool, []byte, error) {
	msgType, data, err := c.ws.ReadMessage()
	if err != nil {
		if websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
			return false, nil, io.EOF
		}
		return false, nil, err
	}
	if c.pongWait > 0 {
		_ = c.ws.SetReadDeadline(time.Now().Add(c.pongWait))
	}
	return msgType == websocket.BinaryMessage, data, nil
}

func (c *WSFrameConn) WriteText(data []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(c.writeTimeout))
	return c.ws.WriteMessage(websocket.TextMessage, data)
}

func (c *WSFrameConn) WriteBinary(data []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(c.writeTimeout))
	return c.ws.WriteMessage(websocket.BinaryMessage, data)
}

func (c *WSFrameConn) SetReadDeadline(t time.Time) error {
	return c.ws.SetReadDeadline(t)
}

func (c *WSFrameConn) Close() error {
	return c.CloseWithCode(websocket.CloseNormalClosure, "")
}

func (c *WSFrameConn) CloseWithCode(code int, reason string) error {
	c.closeOnce.Do(func() {
		close(c.stopPing)
		c.writeMu.Lock()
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

func (c *WSFrameConn) RemoteAddr() string {
	if c.ws == nil || c.ws.RemoteAddr() == nil {
		return ""
	}
	return c.ws.RemoteAddr().String()
}

type handshakeClientHi struct {
	T   string `json:"t"`
	EPK string `json:"epk"`
	N   string `json:"n"`
	Bin int    `json:"bin"`
	RID string `json:"rid,omitempty"`
}

type handshakeHostHi struct {
	T       string `json:"t"`
	EPK     string `json:"epk,omitempty"`
	N       string `json:"n,omitempty"`
	CR      string `json:"cr,omitempty"`
	Bin     int    `json:"bin,omitempty"`
	Message string `json:"message,omitempty"`
	Proof   string `json:"proof,omitempty"`
}

type handshakeClientOk struct {
	T  string `json:"t"`
	CI string `json:"ci"`
}

// LookupResult describes the pairing code matched for an incoming responder handshake.
type LookupResult struct {
	ConnectCode string
	RoutingID   string
	Retired     bool
	Found       bool
}

// CodeLookup resolves a routingID hint (from relay registration or LAN query) to an active or retired code.
type CodeLookup func(hintRID string) LookupResult

// Conn is an authenticated morph-relay-e2e/v1 session ready for AEAD binary frames.
type Conn struct {
	fc        FrameConn
	cipher    *CipherPair
	routingID string

	mu       sync.RWMutex
	deviceID string
}

func newConn(fc FrameConn, cipher *CipherPair, routingID string) *Conn {
	return &Conn{
		fc:        fc,
		cipher:    cipher,
		routingID: routingID,
	}
}

func (c *Conn) RoutingID() string  { return c.routingID }
func (c *Conn) RemoteAddr() string { return c.fc.RemoteAddr() }

func (c *Conn) BindDeviceID(deviceID string) {
	c.mu.Lock()
	c.deviceID = deviceID
	c.mu.Unlock()
}

func (c *Conn) DeviceID() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.deviceID
}

// Send encrypts plaintext and transmits a binary WebSocket frame.
func (c *Conn) Send(plaintext []byte) error {
	frame, err := c.cipher.Seal(plaintext)
	if err != nil {
		return err
	}
	return c.fc.WriteBinary(frame)
}

// Recv reads the next valid, un-replayed decrypted frame. Forged, replayed, out-of-window,
// or unexpected non-binary frames are silently dropped without tearing down the session.
func (c *Conn) Recv() ([]byte, error) {
	for {
		isBin, raw, err := c.fc.ReadFrame()
		if err != nil {
			return nil, err
		}
		if !isBin {
			continue
		}
		pt, ok := c.cipher.Open(raw)
		if !ok {
			continue
		}
		return pt, nil
	}
}

func (c *Conn) Close() error {
	return c.fc.Close()
}

func (c *Conn) CloseWithCode(code int, reason string) error {
	return c.fc.CloseWithCode(code, reason)
}

// ClientHandshake executes the 3-message mutual-authenticated ECDH handshake as initiator.
func ClientHandshake(ctx context.Context, fc FrameConn, connectCode string) (*Conn, error) {
	if !ValidConnectCode(connectCode) {
		_ = fc.Close()
		return nil, ErrInvalidConnectCode
	}
	rid, err := DeriveRoutingID(connectCode)
	if err != nil {
		_ = fc.Close()
		return nil, err
	}

	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		_ = fc.Close()
		return nil, err
	}
	epkClient := priv.PublicKey().Bytes()

	nonceClient := make([]byte, HandshakeNonceBytes)
	if _, err := rand.Read(nonceClient); err != nil {
		_ = fc.Close()
		return nil, err
	}

	stopDeadline := applyHandshakeContext(ctx, fc)
	defer stopDeadline()

	hiBytes, err := json.Marshal(struct {
		T   string `json:"t"`
		EPK string `json:"epk"`
		N   string `json:"n"`
		Bin int    `json:"bin"`
	}{
		T:   "hi",
		EPK: base64.RawURLEncoding.EncodeToString(epkClient),
		N:   base64.RawURLEncoding.EncodeToString(nonceClient),
		Bin: 1,
	})
	if err != nil {
		_ = fc.Close()
		return nil, err
	}
	if err := fc.WriteText(hiBytes); err != nil {
		_ = fc.Close()
		return nil, err
	}

	isBin, respRaw, err := fc.ReadFrame()
	if err != nil {
		_ = fc.Close()
		return nil, err
	}
	if isBin {
		_ = fc.Close()
		return nil, ErrProtocol
	}

	var hostMsg handshakeHostHi
	if err := json.Unmarshal(respRaw, &hostMsg); err != nil {
		_ = fc.Close()
		return nil, ErrProtocol
	}

	if hostMsg.T == "err" {
		_ = fc.Close()
		if hostMsg.Message == "pairing-replaced" && VerifyReplacedProof(connectCode, nonceClient, hostMsg.Proof) {
			return nil, &PairingReplacedError{Verified: true}
		}
		return nil, ErrAuthFailed
	}

	if hostMsg.T != "hi" || hostMsg.Bin != 1 {
		_ = fc.Close()
		return nil, ErrProtocol
	}
	epkHost, ok := decodeExactB64U(hostMsg.EPK, P256UncompressedPubBytes)
	if !ok {
		_ = fc.Close()
		return nil, ErrInvalidPublicKey
	}
	nonceHost, ok := decodeExactB64U(hostMsg.N, HandshakeNonceBytes)
	if !ok {
		_ = fc.Close()
		return nil, ErrInvalidNonce
	}
	gotCR, ok := decodeExactB64U(hostMsg.CR, AEADKeyBytes)
	if !ok {
		_ = fc.Close()
		return nil, ErrAuthFailed
	}

	dh, err := ComputeECDH(priv, epkHost)
	if err != nil {
		_ = fc.Close()
		return nil, err
	}
	transcript, err := TranscriptHash(epkClient, epkHost, nonceClient, nonceHost)
	if err != nil {
		_ = fc.Close()
		return nil, err
	}
	keys, err := DeriveSessionKeys(dh, connectCode, transcript)
	if err != nil {
		_ = fc.Close()
		return nil, err
	}
	if subtle.ConstantTimeCompare(gotCR, keys.ConfirmR[:]) != 1 {
		_ = fc.Close()
		return nil, ErrAuthFailed
	}

	okBytes, err := json.Marshal(handshakeClientOk{
		T:  "ok",
		CI: base64.RawURLEncoding.EncodeToString(keys.ConfirmI[:]),
	})
	if err != nil {
		_ = fc.Close()
		return nil, err
	}
	if err := fc.WriteText(okBytes); err != nil {
		_ = fc.Close()
		return nil, err
	}

	cipherPair, err := NewCipherPair(keys.C2S, keys.S2C)
	if err != nil {
		_ = fc.Close()
		return nil, err
	}
	return newConn(fc, cipherPair, rid), nil
}

// ServerHandshake executes the 3-message mutual-authenticated ECDH handshake as responder.
func ServerHandshake(ctx context.Context, fc FrameConn, hintRID string, lookup CodeLookup) (*Conn, error) {
	if lookup == nil {
		_ = fc.Close()
		return nil, errors.New("relaye2e: nil code lookup")
	}

	stopDeadline := applyHandshakeContext(ctx, fc)
	defer stopDeadline()

	isBin, hiRaw, err := fc.ReadFrame()
	if err != nil {
		_ = fc.Close()
		return nil, err
	}
	if isBin {
		_ = fc.Close()
		return nil, ErrProtocol
	}

	var clientHi handshakeClientHi
	if err := json.Unmarshal(hiRaw, &clientHi); err != nil {
		_ = fc.Close()
		return nil, ErrProtocol
	}
	if clientHi.T != "hi" || clientHi.Bin != 1 {
		_ = fc.Close()
		return nil, ErrProtocol
	}
	epkClient, ok := decodeExactB64U(clientHi.EPK, P256UncompressedPubBytes)
	if !ok {
		_ = fc.Close()
		return nil, ErrInvalidPublicKey
	}
	// Validate epkClient is on P-256 before proceeding.
	if _, err := ecdh.P256().NewPublicKey(epkClient); err != nil {
		_ = fc.Close()
		return nil, ErrInvalidPublicKey
	}
	nonceClient, ok := decodeExactB64U(clientHi.N, HandshakeNonceBytes)
	if !ok {
		_ = fc.Close()
		return nil, ErrInvalidNonce
	}

	effectiveRID := hintRID
	if effectiveRID == "" && ValidRoutingID(clientHi.RID) {
		effectiveRID = clientHi.RID
	}
	matched := lookup(effectiveRID)
	if !matched.Found || !ValidConnectCode(matched.ConnectCode) {
		_ = fc.Close()
		return nil, ErrAuthFailed
	}

	if matched.Retired {
		proof := ComputeReplacedProof(matched.ConnectCode, nonceClient)
		errBytes, _ := json.Marshal(struct {
			T       string `json:"t"`
			Message string `json:"message"`
			Proof   string `json:"proof"`
		}{
			T:       "err",
			Message: "pairing-replaced",
			Proof:   proof,
		})
		_ = fc.WriteText(errBytes)
		_ = fc.Close()
		return nil, ErrPairingRetiredHandled
	}

	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		_ = fc.Close()
		return nil, err
	}
	epkHost := priv.PublicKey().Bytes()

	nonceHost := make([]byte, HandshakeNonceBytes)
	if _, err := rand.Read(nonceHost); err != nil {
		_ = fc.Close()
		return nil, err
	}

	dh, err := ComputeECDH(priv, epkClient)
	if err != nil {
		_ = fc.Close()
		return nil, err
	}
	transcript, err := TranscriptHash(epkClient, epkHost, nonceClient, nonceHost)
	if err != nil {
		_ = fc.Close()
		return nil, err
	}
	keys, err := DeriveSessionKeys(dh, matched.ConnectCode, transcript)
	if err != nil {
		_ = fc.Close()
		return nil, err
	}

	hostHiBytes, err := json.Marshal(struct {
		T   string `json:"t"`
		EPK string `json:"epk"`
		N   string `json:"n"`
		CR  string `json:"cr"`
		Bin int    `json:"bin"`
	}{
		T:   "hi",
		EPK: base64.RawURLEncoding.EncodeToString(epkHost),
		N:   base64.RawURLEncoding.EncodeToString(nonceHost),
		CR:  base64.RawURLEncoding.EncodeToString(keys.ConfirmR[:]),
		Bin: 1,
	})
	if err != nil {
		_ = fc.Close()
		return nil, err
	}
	if err := fc.WriteText(hostHiBytes); err != nil {
		_ = fc.Close()
		return nil, err
	}

	isBin, okRaw, err := fc.ReadFrame()
	if err != nil {
		_ = fc.Close()
		return nil, err
	}
	if isBin {
		_ = fc.Close()
		return nil, ErrProtocol
	}
	var clientOk handshakeClientOk
	if err := json.Unmarshal(okRaw, &clientOk); err != nil || clientOk.T != "ok" {
		_ = fc.Close()
		return nil, ErrProtocol
	}
	gotCI, ok := decodeExactB64U(clientOk.CI, AEADKeyBytes)
	if !ok || subtle.ConstantTimeCompare(gotCI, keys.ConfirmI[:]) != 1 {
		_ = fc.Close()
		return nil, ErrAuthFailed
	}

	cipherPair, err := NewCipherPair(keys.S2C, keys.C2S)
	if err != nil {
		_ = fc.Close()
		return nil, err
	}
	rid := matched.RoutingID
	if rid == "" {
		rid, _ = DeriveRoutingID(matched.ConnectCode)
	}
	return newConn(fc, cipherPair, rid), nil
}

func decodeExactB64U(encoded string, wantLen int) ([]byte, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(raw) != wantLen {
		return nil, false
	}
	if base64.RawURLEncoding.EncodeToString(raw) != encoded {
		return nil, false
	}
	return raw, true
}

func applyHandshakeContext(ctx context.Context, fc FrameConn) func() {
	if ctx == nil {
		_ = fc.SetReadDeadline(time.Now().Add(DefaultHandshakeWait))
		return func() { _ = fc.SetReadDeadline(time.Time{}) }
	}
	deadline, hasDeadline := ctx.Deadline()
	if !hasDeadline {
		deadline = time.Now().Add(DefaultHandshakeWait)
	}
	_ = fc.SetReadDeadline(deadline)
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = fc.Close()
		case <-done:
		}
	}()
	return func() {
		close(done)
		_ = fc.SetReadDeadline(time.Time{})
	}
}

// FormatHandshakeError formats an error without ever including sensitive code material.
func FormatHandshakeError(err error) string {
	if err == nil {
		return ""
	}
	return fmt.Sprintf("%v", err)
}
