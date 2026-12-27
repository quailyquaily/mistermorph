package relaye2e

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

type connContextKey struct{}

// WithConnContext attaches the authenticated E2EE *Conn to an HTTP request context.
func WithConnContext(ctx context.Context, conn *Conn) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, connContextKey{}, conn)
}

// ConnFromContext retrieves the authenticated E2EE *Conn from ctx, or nil if the request did not
// arrive over a morph-relay-e2e/v1 session.
func ConnFromContext(ctx context.Context) *Conn {
	if ctx == nil {
		return nil
	}
	c, _ := ctx.Value(connContextKey{}).(*Conn)
	return c
}

// InnerWS represents a multiplexed inner WebSocket stream over an E2EE Session.
type InnerWS struct {
	id       uint32
	protocol string
	sess     *Session

	incoming  chan innerWSFrame
	closeOnce sync.Once
	closed    chan struct{}
}

type innerWSFrame struct {
	isBin   bool
	data    []byte
	closed  bool
	code    int
	reason  string
	openErr error
}

func (w *InnerWS) Protocol() string { return w.protocol }

// ReadMessage reads the next inner WebSocket message (binary=true or text=false).
func (w *InnerWS) ReadMessage(ctx context.Context) (bool, []byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case f, ok := <-w.incoming:
		if !ok {
			return false, nil, io.EOF
		}
		if f.openErr != nil {
			return false, nil, f.openErr
		}
		if f.closed {
			if f.code != 0 && f.code != websocket.CloseNormalClosure {
				return false, nil, &websocket.CloseError{Code: f.code, Text: f.reason}
			}
			return false, nil, io.EOF
		}
		return f.isBin, f.data, nil
	case <-w.sess.done:
		return false, nil, io.EOF
	case <-ctx.Done():
		return false, nil, ctx.Err()
	}
}

// WriteMessage sends a text or binary message over the inner WebSocket.
func (w *InnerWS) WriteMessage(isBinary bool, payload []byte) error {
	select {
	case <-w.closed:
		return net.ErrClosed
	case <-w.sess.done:
		return net.ErrClosed
	default:
	}
	return w.sess.sendFrame(MuxHeader{
		T:   "wmsg",
		ID:  w.id,
		Bin: isBinary,
	}, payload)
}

// Close closes the inner WebSocket stream.
func (w *InnerWS) Close() error {
	return w.CloseWithCode(websocket.CloseNormalClosure, "")
}

func (w *InnerWS) CloseWithCode(code int, reason string) error {
	w.closeOnce.Do(func() {
		close(w.closed)
		w.sess.removeClientWS(w.id)
		_ = w.sess.sendFrame(MuxHeader{
			T:      "wclose",
			ID:     w.id,
			Code:   code,
			Reason: reason,
		}, nil)
	})
	return nil
}

// Session multiplexes concurrent HTTP requests (with 256 KiB flow control credits) and inner
// WebSockets over a single authenticated E2EE *Conn.
type Session struct {
	conn    *Conn
	handler http.Handler

	nextID    atomic.Uint32
	done      chan struct{}
	closeOnce sync.Once

	mu         sync.Mutex
	serverHTTP map[uint32]*serverHTTPStream
	clientHTTP map[uint32]*clientHTTPStream
	serverWS   map[uint32]*serverWSStream
	clientWS   map[uint32]*clientWSStream
	closedErr  error
}

type serverHTTPStream struct {
	id         uint32
	cancel     context.CancelFunc
	bodyWriter *io.PipeWriter

	creditMu sync.Mutex
	credits  int
	closed   bool
}

type clientHTTPStream struct {
	id       uint32
	resCh    chan MuxHeader
	resOnce  sync.Once
	pipeW    *io.PipeWriter
	endErrMu sync.Mutex
	endErr   error

	sendMu     sync.Mutex
	sendCond   *sync.Cond
	sendWindow int
	canceled   bool
}

type serverWSStream struct {
	id        uint32
	ws        *websocket.Conn
	writeMu   sync.Mutex
	closeOnce sync.Once
	closed    chan struct{}
}

type clientWSStream struct {
	id     uint32
	openCh chan innerWSOpenResult
	inner  *InnerWS
}

type innerWSOpenResult struct {
	protocol string
	err      error
}

// NewServerSession starts an E2EE multiplexer serving HTTP and WebSocket streams directly against handler.
func NewServerSession(conn *Conn, handler http.Handler) *Session {
	s := &Session{
		conn:       conn,
		handler:    handler,
		done:       make(chan struct{}),
		serverHTTP: make(map[uint32]*serverHTTPStream),
		clientHTTP: make(map[uint32]*clientHTTPStream),
		serverWS:   make(map[uint32]*serverWSStream),
		clientWS:   make(map[uint32]*clientWSStream),
	}
	go s.readLoop()
	return s
}

// NewClientSession starts an E2EE multiplexer for initiating HTTP and WebSocket streams.
func NewClientSession(conn *Conn) *Session {
	s := &Session{
		conn:       conn,
		done:       make(chan struct{}),
		serverHTTP: make(map[uint32]*serverHTTPStream),
		clientHTTP: make(map[uint32]*clientHTTPStream),
		serverWS:   make(map[uint32]*serverWSStream),
		clientWS:   make(map[uint32]*clientWSStream),
	}
	go s.readLoop()
	return s
}

func (s *Session) Conn() *Conn { return s.conn }

func (s *Session) Done() <-chan struct{} { return s.done }

func (s *Session) Close() error {
	return s.closeWithError(io.EOF, 0, "")
}

func (s *Session) CloseWithCode(code int, reason string) error {
	return s.closeWithError(io.EOF, code, reason)
}

func (s *Session) closeWithError(err error, code int, reason string) error {
	var closeErr error
	s.closeOnce.Do(func() {
		s.mu.Lock()
		if err == nil {
			err = io.EOF
		}
		s.closedErr = err
		srvHTTP := make([]*serverHTTPStream, 0, len(s.serverHTTP))
		for _, st := range s.serverHTTP {
			srvHTTP = append(srvHTTP, st)
		}
		s.serverHTTP = map[uint32]*serverHTTPStream{}

		cliHTTP := make([]*clientHTTPStream, 0, len(s.clientHTTP))
		for _, st := range s.clientHTTP {
			cliHTTP = append(cliHTTP, st)
		}
		s.clientHTTP = map[uint32]*clientHTTPStream{}

		srvWS := make([]*serverWSStream, 0, len(s.serverWS))
		for _, st := range s.serverWS {
			srvWS = append(srvWS, st)
		}
		s.serverWS = map[uint32]*serverWSStream{}

		cliWS := make([]*clientWSStream, 0, len(s.clientWS))
		for _, st := range s.clientWS {
			cliWS = append(cliWS, st)
		}
		s.clientWS = map[uint32]*clientWSStream{}
		s.mu.Unlock()

		close(s.done)

		for _, st := range srvHTTP {
			st.cancel()
			_ = st.bodyWriter.CloseWithError(err)
			st.wakeCredits()
		}
		for _, st := range cliHTTP {
			st.fail(err)
		}
		for _, st := range srvWS {
			st.shutdown()
		}
		for _, st := range cliWS {
			select {
			case st.openCh <- innerWSOpenResult{err: err}:
			default:
			}
			close(st.inner.incoming)
		}

		if code != 0 {
			closeErr = s.conn.CloseWithCode(code, reason)
		} else {
			closeErr = s.conn.Close()
		}
	})
	return closeErr
}

func (s *Session) sendFrame(hdr MuxHeader, payload []byte) error {
	raw, err := EncodeInnerFrame(hdr, payload)
	if err != nil {
		return err
	}
	return s.conn.Send(raw)
}

func (s *Session) readLoop() {
	for {
		pt, err := s.conn.Recv()
		if err != nil {
			_ = s.closeWithError(err, 0, "")
			return
		}
		hdr, payload, err := DecodeInnerFrame(pt)
		if err != nil {
			// Malformed inner frame is ignored so stray bytes cannot crash the loop.
			continue
		}
		s.dispatch(hdr, payload)
	}
}

func (s *Session) dispatch(hdr MuxHeader, payload []byte) {
	switch hdr.T {
	case "hreq":
		if s.handler != nil {
			s.handleHReq(hdr)
		}
	case "hbody":
		s.handleHBody(hdr.ID, payload)
	case "hreqend":
		s.handleHReqEnd(hdr.ID)
	case "hcancel":
		s.handleHCancel(hdr.ID)
	case "hrack":
		s.handleHRAck(hdr.ID, hdr.N)

	case "hack":
		s.handleHAck(hdr.ID, hdr.N)
	case "hres":
		s.handleHRes(hdr)
	case "hchunk":
		s.handleHChunk(hdr.ID, payload)
	case "hend":
		s.handleHEnd(hdr)

	case "wopen":
		if s.handler != nil {
			s.handleWOpen(hdr)
		}
	case "wopened":
		s.handleWOpened(hdr)
	case "wmsg":
		s.handleWMsg(hdr, payload)
	case "wclose":
		s.handleWClose(hdr)
	}
}

// ---------- Client HTTP ----------

// DoHTTP executes an HTTP request over the multiplexed E2EE tunnel with streaming 256 KiB flow control.
func (s *Session) DoHTTP(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, errors.New("relaye2e: nil http request")
	}
	select {
	case <-s.done:
		return nil, io.EOF
	default:
	}

	id := s.nextID.Add(1)
	pipeR, pipeW := io.Pipe()
	st := &clientHTTPStream{
		id:         id,
		resCh:      make(chan MuxHeader, 1),
		pipeW:      pipeW,
		sendWindow: MuxInitialWindow,
	}
	st.sendCond = sync.NewCond(&st.sendMu)

	s.mu.Lock()
	if s.closedErr != nil {
		err := s.closedErr
		s.mu.Unlock()
		return nil, err
	}
	s.clientHTTP[id] = st
	s.mu.Unlock()

	path := req.URL.RequestURI()
	if path == "" {
		path = "/"
	}
	hdrMap := make(map[string][]string, len(req.Header)+1)
	for k, vals := range req.Header {
		copied := make([]string, len(vals))
		copy(copied, vals)
		hdrMap[k] = copied
	}
	if req.Host != "" && hdrMap["Host"] == nil {
		hdrMap["Host"] = []string{req.Host}
	}

	if err := s.sendFrame(MuxHeader{
		T:       "hreq",
		ID:      id,
		Method:  req.Method,
		Path:    path,
		Headers: hdrMap,
	}, nil); err != nil {
		s.removeClientHTTP(id)
		return nil, err
	}

	ctx := req.Context()
	bodyDone := make(chan error, 1)
	go func() {
		bodyDone <- s.streamRequestBody(ctx, st, req.Body)
	}()

	// Cancel watcher.
	stopCancelWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			st.markCanceled()
			_ = s.sendFrame(MuxHeader{T: "hcancel", ID: id}, nil)
			st.fail(ctx.Err())
			s.removeClientHTTP(id)
		case <-stopCancelWatch:
		case <-s.done:
		}
	}()

	select {
	case resHdr, ok := <-st.resCh:
		if !ok {
			close(stopCancelWatch)
			return nil, st.getErr(io.ErrUnexpectedEOF)
		}
		respHeaders := make(http.Header, len(resHdr.Headers))
		for k, vals := range resHdr.Headers {
			for _, v := range vals {
				respHeaders.Add(k, v)
			}
		}
		status := resHdr.Status
		if status <= 0 {
			status = http.StatusBadGateway
		}
		trackedBody := &hrackReadCloser{
			rc: pipeR,
			onRead: func(n int) {
				if n > 0 {
					_ = s.sendFrame(MuxHeader{T: "hrack", ID: id, N: n}, nil)
				}
			},
			onClose: func() {
				close(stopCancelWatch)
				s.removeClientHTTP(id)
			},
		}
		return &http.Response{
			Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
			StatusCode: status,
			Proto:      "HTTP/1.1",
			ProtoMajor: 1,
			ProtoMinor: 1,
			Header:     respHeaders,
			Body:       trackedBody,
			Request:    req,
		}, nil
	case <-ctx.Done():
		close(stopCancelWatch)
		s.removeClientHTTP(id)
		return nil, ctx.Err()
	case <-s.done:
		close(stopCancelWatch)
		s.removeClientHTTP(id)
		return nil, st.getErr(io.EOF)
	}
}

func (s *Session) streamRequestBody(ctx context.Context, st *clientHTTPStream, body io.ReadCloser) error {
	if body != nil {
		defer body.Close()
		buf := make([]byte, MuxChunkSize)
		for {
			n, err := body.Read(buf)
			if n > 0 {
				chunk := buf[:n]
				for len(chunk) > 0 {
					take, ok := st.takeSendWindow(len(chunk))
					if !ok {
						return ctx.Err()
					}
					if sendErr := s.sendFrame(MuxHeader{T: "hbody", ID: st.id}, chunk[:take]); sendErr != nil {
						return sendErr
					}
					chunk = chunk[take:]
				}
			}
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				st.markCanceled()
				_ = s.sendFrame(MuxHeader{T: "hcancel", ID: st.id}, nil)
				return err
			}
		}
	}
	return s.sendFrame(MuxHeader{T: "hreqend", ID: st.id}, nil)
}

func (st *clientHTTPStream) takeSendWindow(want int) (int, bool) {
	st.sendMu.Lock()
	defer st.sendMu.Unlock()
	for st.sendWindow <= 0 && !st.canceled {
		st.sendCond.Wait()
	}
	if st.canceled {
		return 0, false
	}
	take := want
	if take > st.sendWindow {
		take = st.sendWindow
	}
	if take > MuxChunkSize {
		take = MuxChunkSize
	}
	st.sendWindow -= take
	return take, true
}

func (st *clientHTTPStream) addSendWindow(n int) {
	if n <= 0 {
		return
	}
	st.sendMu.Lock()
	st.sendWindow += n
	st.sendCond.Broadcast()
	st.sendMu.Unlock()
}

func (st *clientHTTPStream) markCanceled() {
	st.sendMu.Lock()
	st.canceled = true
	st.sendCond.Broadcast()
	st.sendMu.Unlock()
}

func (st *clientHTTPStream) fail(err error) {
	if err == nil {
		err = io.ErrUnexpectedEOF
	}
	st.endErrMu.Lock()
	if st.endErr == nil {
		st.endErr = err
	}
	st.endErrMu.Unlock()
	st.markCanceled()
	_ = st.pipeW.CloseWithError(err)
	st.resOnce.Do(func() {
		close(st.resCh)
	})
}

func (st *clientHTTPStream) getErr(fallback error) error {
	st.endErrMu.Lock()
	defer st.endErrMu.Unlock()
	if st.endErr != nil {
		return st.endErr
	}
	return fallback
}

func (s *Session) removeClientHTTP(id uint32) {
	s.mu.Lock()
	delete(s.clientHTTP, id)
	s.mu.Unlock()
}

func (s *Session) handleHAck(id uint32, n int) {
	s.mu.Lock()
	st := s.clientHTTP[id]
	s.mu.Unlock()
	if st != nil {
		st.addSendWindow(n)
	}
}

func (s *Session) handleHRes(hdr MuxHeader) {
	s.mu.Lock()
	st := s.clientHTTP[hdr.ID]
	s.mu.Unlock()
	if st == nil {
		return
	}
	st.resOnce.Do(func() {
		st.resCh <- hdr
	})
}

func (s *Session) handleHChunk(id uint32, payload []byte) {
	s.mu.Lock()
	st := s.clientHTTP[id]
	s.mu.Unlock()
	if st == nil || len(payload) == 0 {
		return
	}
	copied := append([]byte(nil), payload...)
	_, _ = st.pipeW.Write(copied)
}

func (s *Session) handleHEnd(hdr MuxHeader) {
	s.mu.Lock()
	st := s.clientHTTP[hdr.ID]
	delete(s.clientHTTP, hdr.ID)
	s.mu.Unlock()
	if st == nil {
		return
	}
	if hdr.Err != "" {
		st.fail(errors.New(hdr.Err))
		return
	}
	_ = st.pipeW.Close()
	st.resOnce.Do(func() {
		close(st.resCh)
	})
}

type hrackReadCloser struct {
	rc        io.ReadCloser
	onRead    func(n int)
	onClose   func()
	closeOnce sync.Once
}

func (r *hrackReadCloser) Read(p []byte) (int, error) {
	n, err := r.rc.Read(p)
	if n > 0 && r.onRead != nil {
		r.onRead(n)
	}
	return n, err
}

func (r *hrackReadCloser) Close() error {
	err := r.rc.Close()
	r.closeOnce.Do(func() {
		if r.onClose != nil {
			r.onClose()
		}
	})
	return err
}

// ---------- Server HTTP ----------

func (st *serverHTTPStream) takeResponseCredit(want int) (int, bool) {
	st.creditMu.Lock()
	defer st.creditMu.Unlock()
	// Wait using a simple condition poll or cond? Let's use sync.Cond pattern via channel/cond!
	return 0, false
}

func (st *serverHTTPStream) wakeCredits() {
	st.creditMu.Lock()
	st.closed = true
	st.creditMu.Unlock()
}

type serverStreamResponseWriter struct {
	sess    *Session
	id      uint32
	headers http.Header

	mu          sync.Mutex
	wroteHeader bool
	status      int

	winMu   sync.Mutex
	winCond *sync.Cond
	window  int
	closed  bool
}

func newServerStreamResponseWriter(sess *Session, id uint32) *serverStreamResponseWriter {
	rw := &serverStreamResponseWriter{
		sess:    sess,
		id:      id,
		headers: make(http.Header),
		window:  MuxInitialWindow,
	}
	rw.winCond = sync.NewCond(&rw.winMu)
	return rw
}

func (w *serverStreamResponseWriter) addWindow(n int) {
	if n <= 0 {
		return
	}
	w.winMu.Lock()
	w.window += n
	w.winCond.Broadcast()
	w.winMu.Unlock()
}

func (w *serverStreamResponseWriter) markClosed() {
	w.winMu.Lock()
	w.closed = true
	w.winCond.Broadcast()
	w.winMu.Unlock()
}

func (w *serverStreamResponseWriter) Header() http.Header {
	return w.headers
}

func (w *serverStreamResponseWriter) WriteHeader(statusCode int) {
	w.mu.Lock()
	if w.wroteHeader {
		w.mu.Unlock()
		return
	}
	w.wroteHeader = true
	if statusCode <= 0 {
		statusCode = http.StatusOK
	}
	w.status = statusCode
	hdrCopy := make(map[string][]string, len(w.headers))
	for k, vals := range w.headers {
		copied := make([]string, len(vals))
		copy(copied, vals)
		hdrCopy[k] = copied
	}
	w.mu.Unlock()

	_ = w.sess.sendFrame(MuxHeader{
		T:       "hres",
		ID:      w.id,
		Status:  statusCode,
		Headers: hdrCopy,
	}, nil)
}

func (w *serverStreamResponseWriter) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	total := 0
	for len(p) > 0 {
		w.winMu.Lock()
		for w.window <= 0 && !w.closed {
			w.winCond.Wait()
		}
		if w.closed {
			w.winMu.Unlock()
			return total, io.ErrClosedPipe
		}
		take := len(p)
		if take > MuxChunkSize {
			take = MuxChunkSize
		}
		if take > w.window {
			take = w.window
		}
		w.window -= take
		w.winMu.Unlock()

		if err := w.sess.sendFrame(MuxHeader{T: "hchunk", ID: w.id}, p[:take]); err != nil {
			return total, err
		}
		total += take
		p = p[take:]
	}
	return total, nil
}

func (w *serverStreamResponseWriter) Flush() {
	w.WriteHeader(http.StatusOK)
}

func (s *Session) handleHReq(hdr MuxHeader) {
	method := strings.TrimSpace(hdr.Method)
	if method == "" {
		method = http.MethodGet
	}
	rawPath := hdr.Path
	if rawPath == "" {
		rawPath = "/"
	}
	if !strings.HasPrefix(rawPath, "/") {
		rawPath = "/" + rawPath
	}
	parsedURL, err := url.ParseRequestURI(rawPath)
	if err != nil {
		_ = s.sendFrame(MuxHeader{T: "hres", ID: hdr.ID, Status: http.StatusBadRequest}, nil)
		_ = s.sendFrame(MuxHeader{T: "hend", ID: hdr.ID}, nil)
		return
	}

	pipeR, pipeW := io.Pipe()
	reqCtx, cancel := context.WithCancel(WithConnContext(context.Background(), s.conn))
	rw := newServerStreamResponseWriter(s, hdr.ID)

	st := &serverHTTPStream{
		id:         hdr.ID,
		cancel:     func() { cancel(); rw.markClosed() },
		bodyWriter: pipeW,
	}

	s.mu.Lock()
	if s.closedErr != nil {
		s.mu.Unlock()
		cancel()
		return
	}
	s.serverHTTP[hdr.ID] = st
	// Store rw pointer for hrack updates via closure or field.
	s.mu.Unlock()

	// Link hrack to rw via a map entry wrapper: store rw on serverHTTPStream.
	st.creditMu.Lock()
	stRWRegistry.Store(st, rw)
	st.creditMu.Unlock()

	hackBody := &hrackReadCloser{
		rc: pipeR,
		onRead: func(n int) {
			if n > 0 {
				_ = s.sendFrame(MuxHeader{T: "hack", ID: hdr.ID, N: n}, nil)
			}
		},
	}

	reqHeaders := make(http.Header, len(hdr.Headers))
	hostHeader := "morph.e2e"
	for k, vals := range hdr.Headers {
		if strings.EqualFold(k, "Host") && len(vals) > 0 && strings.TrimSpace(vals[0]) != "" {
			hostHeader = strings.TrimSpace(vals[0])
		}
		for _, v := range vals {
			reqHeaders.Add(k, v)
		}
	}

	remoteAddr := s.conn.RemoteAddr()
	if remoteAddr == "" {
		remoteAddr = "127.0.0.1:0"
	}

	req := &http.Request{
		Method:     method,
		URL:        parsedURL,
		RequestURI: rawPath,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     reqHeaders,
		Body:       hackBody,
		Host:       hostHeader,
		RemoteAddr: remoteAddr,
	}
	req = req.WithContext(reqCtx)

	go func() {
		defer func() {
			stRWRegistry.Delete(st)
			cancel()
			_ = pipeR.Close()
			s.mu.Lock()
			delete(s.serverHTTP, hdr.ID)
			s.mu.Unlock()
		}()
		s.handler.ServeHTTP(rw, req)
		rw.WriteHeader(http.StatusOK)
		_ = s.sendFrame(MuxHeader{T: "hend", ID: hdr.ID}, nil)
	}()
}

var stRWRegistry sync.Map

func (s *Session) handleHBody(id uint32, payload []byte) {
	s.mu.Lock()
	st := s.serverHTTP[id]
	s.mu.Unlock()
	if st == nil || len(payload) == 0 {
		return
	}
	copied := append([]byte(nil), payload...)
	_, _ = st.bodyWriter.Write(copied)
}

func (s *Session) handleHReqEnd(id uint32) {
	s.mu.Lock()
	st := s.serverHTTP[id]
	s.mu.Unlock()
	if st != nil {
		_ = st.bodyWriter.Close()
	}
}

func (s *Session) handleHCancel(id uint32) {
	s.mu.Lock()
	st := s.serverHTTP[id]
	delete(s.serverHTTP, id)
	s.mu.Unlock()
	if st != nil {
		st.cancel()
		_ = st.bodyWriter.CloseWithError(context.Canceled)
	}
}

func (s *Session) handleHRAck(id uint32, n int) {
	s.mu.Lock()
	st := s.serverHTTP[id]
	s.mu.Unlock()
	if st == nil {
		return
	}
	if v, ok := stRWRegistry.Load(st); ok {
		v.(*serverStreamResponseWriter).addWindow(n)
	}
}

// ---------- Inner WebSockets ----------

// OpenWebSocket opens an inner WebSocket stream to path over the E2EE multiplexer.
func (s *Session) OpenWebSocket(ctx context.Context, path string, protocols []string) (*InnerWS, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	id := s.nextID.Add(1)
	inner := &InnerWS{
		id:       id,
		sess:     s,
		incoming: make(chan innerWSFrame, 64),
		closed:   make(chan struct{}),
	}
	entry := &clientWSStream{
		id:     id,
		openCh: make(chan innerWSOpenResult, 1),
		inner:  inner,
	}

	s.mu.Lock()
	if s.closedErr != nil {
		err := s.closedErr
		s.mu.Unlock()
		return nil, err
	}
	s.clientWS[id] = entry
	s.mu.Unlock()

	if err := s.sendFrame(MuxHeader{
		T:         "wopen",
		ID:        id,
		Path:      path,
		Protocols: protocols,
	}, nil); err != nil {
		s.removeClientWS(id)
		return nil, err
	}

	select {
	case res := <-entry.openCh:
		if res.err != nil {
			s.removeClientWS(id)
			return nil, res.err
		}
		inner.protocol = res.protocol
		return inner, nil
	case <-ctx.Done():
		s.removeClientWS(id)
		_ = s.sendFrame(MuxHeader{T: "wclose", ID: id, Code: websocket.CloseGoingAway}, nil)
		return nil, ctx.Err()
	case <-s.done:
		s.removeClientWS(id)
		return nil, io.EOF
	}
}

func (s *Session) removeClientWS(id uint32) {
	s.mu.Lock()
	delete(s.clientWS, id)
	s.mu.Unlock()
}

func (s *Session) handleWOpened(hdr MuxHeader) {
	s.mu.Lock()
	entry := s.clientWS[hdr.ID]
	s.mu.Unlock()
	if entry == nil {
		return
	}
	select {
	case entry.openCh <- innerWSOpenResult{protocol: hdr.Protocol}:
	default:
	}
}

func (s *Session) handleWOpen(hdr MuxHeader) {
	rawPath := hdr.Path
	if rawPath == "" {
		rawPath = "/"
	}
	if !strings.HasPrefix(rawPath, "/") {
		rawPath = "/" + rawPath
	}

	go func() {
		clientPipe, serverPipe := net.Pipe()
		ln := newSingleConnListener(serverPipe)
		httpSrv := &http.Server{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if addr := s.conn.RemoteAddr(); addr != "" {
					r.RemoteAddr = addr
				}
				s.handler.ServeHTTP(w, r.WithContext(WithConnContext(r.Context(), s.conn)))
			}),
			BaseContext: func(net.Listener) context.Context {
				return WithConnContext(context.Background(), s.conn)
			},
		}
		go func() {
			_ = httpSrv.Serve(ln)
		}()

		dialer := websocket.Dialer{
			NetDialContext: func(context.Context, string, string) (net.Conn, error) {
				return clientPipe, nil
			},
			Subprotocols:     hdr.Protocols,
			HandshakeTimeout: 10 * time.Second,
		}
		dialCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		ws, resp, err := dialer.DialContext(dialCtx, "ws://morph.e2e"+rawPath, http.Header{
			"Origin": []string{"http://morph.e2e"},
		})
		cancel()
		if err != nil {
			status := http.StatusBadGateway
			reason := err.Error()
			if resp != nil {
				status = resp.StatusCode
				if resp.Body != nil {
					b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
					_ = resp.Body.Close()
					if len(bytes.TrimSpace(b)) > 0 {
						reason = strings.TrimSpace(string(b))
					}
				}
			}
			_ = clientPipe.Close()
			_ = serverPipe.Close()
			_ = ln.Close()
			_ = s.sendFrame(MuxHeader{
				T:      "wclose",
				ID:     hdr.ID,
				Code:   websocket.ClosePolicyViolation,
				Status: status,
				Reason: reason,
			}, nil)
			return
		}

		ws.SetReadLimit(MaxWSFrameBytes)
		st := &serverWSStream{
			id:     hdr.ID,
			ws:     ws,
			closed: make(chan struct{}),
		}

		s.mu.Lock()
		if s.closedErr != nil {
			s.mu.Unlock()
			_ = ws.Close()
			_ = ln.Close()
			return
		}
		s.serverWS[hdr.ID] = st
		s.mu.Unlock()

		if err := s.sendFrame(MuxHeader{
			T:        "wopened",
			ID:       hdr.ID,
			Protocol: ws.Subprotocol(),
		}, nil); err != nil {
			st.shutdown()
			s.mu.Lock()
			delete(s.serverWS, hdr.ID)
			s.mu.Unlock()
			_ = ln.Close()
			return
		}

		defer func() {
			st.shutdown()
			_ = ln.Close()
			s.mu.Lock()
			delete(s.serverWS, hdr.ID)
			s.mu.Unlock()
		}()

		for {
			mt, data, readErr := ws.ReadMessage()
			if readErr != nil {
				code := websocket.CloseNormalClosure
				reason := ""
				var closeErr *websocket.CloseError
				if errors.As(readErr, &closeErr) {
					code = closeErr.Code
					reason = closeErr.Text
				}
				_ = s.sendFrame(MuxHeader{
					T:      "wclose",
					ID:     hdr.ID,
					Code:   code,
					Reason: reason,
				}, nil)
				return
			}
			if mt != websocket.TextMessage && mt != websocket.BinaryMessage {
				continue
			}
			if sendErr := s.sendFrame(MuxHeader{
				T:   "wmsg",
				ID:  hdr.ID,
				Bin: mt == websocket.BinaryMessage,
			}, data); sendErr != nil {
				return
			}
		}
	}()
}

func (st *serverWSStream) shutdown() {
	st.closeOnce.Do(func() {
		close(st.closed)
		if st.ws != nil {
			_ = st.ws.Close()
		}
	})
}

func (s *Session) handleWMsg(hdr MuxHeader, payload []byte) {
	s.mu.Lock()
	srvSt := s.serverWS[hdr.ID]
	cliSt := s.clientWS[hdr.ID]
	s.mu.Unlock()

	if srvSt != nil {
		mt := websocket.TextMessage
		if hdr.Bin {
			mt = websocket.BinaryMessage
		}
		copied := append([]byte(nil), payload...)
		srvSt.writeMu.Lock()
		_ = srvSt.ws.SetWriteDeadline(time.Now().Add(DefaultWSWriteWait))
		err := srvSt.ws.WriteMessage(mt, copied)
		srvSt.writeMu.Unlock()
		if err != nil {
			srvSt.shutdown()
		}
		return
	}

	if cliSt != nil {
		copied := append([]byte(nil), payload...)
		select {
		case cliSt.inner.incoming <- innerWSFrame{isBin: hdr.Bin, data: copied}:
		case <-cliSt.inner.closed:
		case <-s.done:
		}
	}
}

func (s *Session) handleWClose(hdr MuxHeader) {
	s.mu.Lock()
	srvSt := s.serverWS[hdr.ID]
	delete(s.serverWS, hdr.ID)
	cliSt := s.clientWS[hdr.ID]
	delete(s.clientWS, hdr.ID)
	s.mu.Unlock()

	if srvSt != nil {
		code := hdr.Code
		if code == 0 {
			code = websocket.CloseNormalClosure
		}
		srvSt.writeMu.Lock()
		_ = srvSt.ws.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(code, hdr.Reason),
			time.Now().Add(time.Second),
		)
		srvSt.writeMu.Unlock()
		srvSt.shutdown()
	}

	if cliSt != nil {
		// If wopen failed before wopened arrived, unblock OpenWebSocket with an error.
		openErr := fmt.Errorf("relaye2e: inner websocket rejected (status %d): %s", hdr.Status, hdr.Reason)
		if hdr.Status == 0 {
			openErr = fmt.Errorf("relaye2e: inner websocket closed (%d): %s", hdr.Code, hdr.Reason)
		}
		select {
		case cliSt.openCh <- innerWSOpenResult{err: openErr}:
		default:
		}
		select {
		case cliSt.inner.incoming <- innerWSFrame{closed: true, code: hdr.Code, reason: hdr.Reason}:
		default:
		}
	}
}

type singleConnListener struct {
	ch        chan net.Conn
	closed    chan struct{}
	closeOnce sync.Once
}

func newSingleConnListener(conn net.Conn) *singleConnListener {
	ch := make(chan net.Conn, 1)
	ch <- conn
	return &singleConnListener{
		ch:     ch,
		closed: make(chan struct{}),
	}
}

func (l *singleConnListener) Accept() (net.Conn, error) {
	select {
	case c, ok := <-l.ch:
		if !ok {
			return nil, net.ErrClosed
		}
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *singleConnListener) Close() error {
	l.closeOnce.Do(func() {
		close(l.closed)
	})
	return nil
}

func (l *singleConnListener) Addr() net.Addr {
	return pipeAddr{}
}

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "morph.e2e" }
