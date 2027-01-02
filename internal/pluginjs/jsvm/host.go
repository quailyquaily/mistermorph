// Package jsvm runs a plugin's ES module in an embedded moejs (QuickJS) runtime actor without
// depending on internal/plugins, so both internal/plugins and higher-level managers can run JS
// modules without import cycles.
package jsvm

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/MoeForge/moejs"
	"github.com/quailyquaily/mistermorph/internal/filecache"
	"github.com/quailyquaily/mistermorph/internal/websocket"
)

const (
	maxFetchResponseBytes = 8 << 20
	defaultHTTPTimeout    = 45 * time.Second

	// CanvasStateFile is the JSON file in a plugin's data folder that its Console Canvas reads.
	CanvasStateFile = "state.json"
	// MaxCanvasStateBytes caps the size of a plugin's Canvas state.json (1 MB).
	MaxCanvasStateBytes = 1024 * 1024

	maxCanceledCallTombstones = 8192
)

// DefaultInitTimeout bounds compilation and top-level evaluation of a JS module unless Options.InitTimeout
// or an earlier caller deadline overrides it.
var DefaultInitTimeout = 5 * time.Second

// CanvasRevision returns the SHA-256 hex digest of a Canvas state's trimmed JSON bytes.
func CanvasRevision(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

var canvasWriteMu sync.Mutex

const channelPreludeSource = `
(function() {
  const N = globalThis.__morphNative;
  delete globalThis.__morphNative;

  function formatItem(v) {
    if (typeof v === "string") return v;
    try { return JSON.stringify(v); } catch (_) { return String(v); }
  }
  function emitLog(level, args) {
    const cid = N.activeCallId();
    if (cid > 0 && N.callCanceled(cid)) return;
    N.log(level, args.map(formatItem).join(" "));
  }
  globalThis.console = Object.freeze({
    log: (...a) => emitLog("info", a),
    info: (...a) => emitLog("info", a),
    warn: (...a) => emitLog("warn", a),
    error: (...a) => emitLog("error", a),
  });

  let nextTimerId = 1;
  const activeTimers = new Map();
  globalThis.setTimeout = (fn, ms = 0, ...args) => {
    const callId = N.activeCallId();
    if (callId > 0 && N.callCanceled(callId)) return 0;
    const id = nextTimerId++;
    const state = { cancelled: false };
    activeTimers.set(id, state);
    N.sleep(callId, id, Math.max(0, Number(ms) || 0), false).then(() => {
      activeTimers.delete(id);
      if (!state.cancelled && !(callId > 0 && N.callCanceled(callId)) && typeof fn === "function") fn(...args);
    }, () => {
      activeTimers.delete(id);
    });
    return id;
  };
  globalThis.clearTimeout = (id) => {
    const state = activeTimers.get(id);
    if (state) {
      state.cancelled = true;
      activeTimers.delete(id);
      N.cancelSleep(Number(id) || 0);
    }
  };
  globalThis.setInterval = (fn, ms = 0, ...args) => {
    const callId = N.activeCallId();
    if (callId > 0 && N.callCanceled(callId)) return 0;
    const id = nextTimerId++;
    const state = { cancelled: false, sleepId: 0 };
    activeTimers.set(id, state);
    const delay = Math.max(10, Number(ms) || 10);
    const tick = () => {
      if (state.cancelled || (callId > 0 && N.callCanceled(callId))) {
        activeTimers.delete(id);
        return;
      }
      const sid = nextTimerId++;
      state.sleepId = sid;
      N.sleep(callId, sid, delay, false).then(() => {
        if (state.cancelled || (callId > 0 && N.callCanceled(callId))) {
          activeTimers.delete(id);
          return;
        }
        try { if (typeof fn === "function") fn(...args); } catch (e) { console.error("interval error:", e && e.stack ? e.stack : e); }
        tick();
      }, () => {
        activeTimers.delete(id);
      });
    };
    tick();
    return id;
  };
  globalThis.clearInterval = (id) => {
    const state = activeTimers.get(id);
    if (state) {
      state.cancelled = true;
      activeTimers.delete(id);
      if (state.sleepId) N.cancelSleep(state.sleepId);
    }
  };

  async function unwrap(promise) {
    const raw = await promise;
    const parsed = JSON.parse(raw);
    if (!parsed.ok) {
      const err = new Error(parsed.error || "host operation failed");
      if (parsed.status) err.status = parsed.status;
      if (parsed.code) err.code = parsed.code;
      throw err;
    }
    return parsed.value;
  }

  function deepFreeze(obj) {
    if (!obj || typeof obj !== "object") return obj;
    for (const k of Object.keys(obj)) deepFreeze(obj[k]);
    return Object.freeze(obj);
  }

  const configObj = deepFreeze(JSON.parse(N.configJSON()));
  const channelMeta = deepFreeze(JSON.parse(N.channelJSON()));
  // A CryptoInput goes to the host as one string: "s" and the text, or "b" and the base64.
  function cryptoInput(v, name) {
    if (typeof v === "string") return "s" + v;
    if (v && typeof v === "object" && typeof v.base64 === "string") return "b" + v.base64;
    throw new TypeError(name + " must be a string or { base64 }");
  }
  function cryptoRequest(req, name) {
    if (!req || typeof req !== "object") throw new TypeError(name + " takes a request object");
    return req;
  }
  function cryptoDataRequest(req, name) {
    return JSON.stringify({ ...cryptoRequest(req, name), data: cryptoInput(req.data, "data") });
  }
  const cryptoSync = {
    sha256Base64URL: (text) => N.sha256Base64URL(String(text)),
    randomHex: (bytes = 16) => N.randomHex(Number(bytes) || 16),
    sha256Hex: (data) => N.sha256Hex(cryptoInput(data, "data")),
    md5Hex: (data) => N.md5Hex(cryptoInput(data, "data")),
    hmacSha256Hex: (key, data) => N.hmacSha256Hex(cryptoInput(key, "key"), cryptoInput(data, "data")),
    hmacSha256Base64: (key, data) => N.hmacSha256Base64(cryptoInput(key, "key"), cryptoInput(data, "data")),
    gzipBase64: (data) => N.gzipBase64(cryptoInput(data, "data")),
    gunzipBase64: (base64, maxBytes) => N.gunzipBase64(String(base64), Number(maxBytes) || 0),
    gunzipText: (base64, maxBytes) => N.gunzipText(String(base64), Number(maxBytes) || 0),
    aesEncryptBase64: (req) => N.aesEncryptBase64(cryptoDataRequest(req, "aesEncryptBase64")),
    aesDecryptBase64: (req) => N.aesDecryptBase64(cryptoDataRequest(req, "aesDecryptBase64")),
    ed25519SignBase64: (req) => N.ed25519Sign(cryptoDataRequest(req, "ed25519SignBase64")),
    ed25519PrivateToX25519Base64: (privateKeyBase64) => N.ed25519PrivateToX25519(String(privateKeyBase64)),
    ed25519PublicToX25519Base64: (publicKeyBase64) => N.ed25519PublicToX25519(String(publicKeyBase64)),
    x25519SharedKeyBase64: (req) => N.x25519SharedKey(JSON.stringify(cryptoRequest(req, "x25519SharedKeyBase64"))),
  };
  // The cache-file ciphers run off the VM and belong to the call that started them.
  function makeCrypto(callId) {
    const cacheFile = (op, name) => async (req) =>
      unwrap(N.aesCacheFile(callId, op, JSON.stringify(cryptoRequest(req, name))));
    return Object.freeze({
      ...cryptoSync,
      aesEncryptCacheFile: cacheFile("encrypt", "aesEncryptCacheFile"),
      aesDecryptCacheFile: cacheFile("decrypt", "aesDecryptCacheFile"),
    });
  }

  function makeHost(callId) {
    return Object.freeze({
      config: configObj,
      channel: channelMeta,
      sleep: (ms) => {
        const id = nextTimerId++;
        return N.sleep(callId, id, Math.max(0, Number(ms) || 0), callId === 0);
      },
      fetch: async (url, init = {}) => {
        const res = await unwrap(N.fetch(callId, JSON.stringify({ url: String(url), ...init })));
        res.json = () => JSON.parse(res.text);
        return res;
      },
      downloadToCache: (url, init = {}) => unwrap(N.downloadToCache(callId, JSON.stringify({ url: String(url), ...init }))),
      uploadMultipart: async (url, init = {}) => {
        const res = await unwrap(N.uploadMultipart(callId, JSON.stringify({ url: String(url), ...init })));
        res.json = () => JSON.parse(res.text);
        return res;
      },
      uploadFile: async (url, init = {}) => {
        const res = await unwrap(N.uploadFile(callId, JSON.stringify({ url: String(url), ...init })));
        res.json = () => JSON.parse(res.text);
        return res;
      },
      openWebSocket: async (url, init = {}) => {
        const { id, protocol } = await unwrap(N.wsConnect(callId, JSON.stringify({ url: String(url), ...init })));
        return Object.freeze({
          protocol: typeof protocol === "string" ? protocol : "",
          send: (data) => unwrap(N.wsSend(callId, id, typeof data === "string" ? data : JSON.stringify(data))),
          sendBinary: async (dataBase64) => {
            if (typeof dataBase64 !== "string") throw new TypeError("sendBinary takes the bytes as a base64 string");
            await unwrap(N.wsSendBinary(callId, id, dataBase64));
          },
          close: (code = 1000, reason = "") => unwrap(N.wsClose(callId, id, Number(code) || 1000, String(reason || ""))),
          nextFrame: () => unwrap(N.wsNext(callId, id)),
          [Symbol.asyncIterator]() {
            return {
              async next() {
                const frame = await unwrap(N.wsNext(callId, id));
                if (frame.done) return { value: undefined, done: true };
                if (frame.binary) return { value: { binary: true, dataBase64: frame.dataBase64 }, done: false };
                return { value: frame.data, done: false };
              },
              async return() {
                await unwrap(N.wsClose(callId, id, 1000, ""));
                return { value: undefined, done: true };
              },
            };
          },
        });
      },
      storage: Object.freeze({
        get: (key) => unwrap(N.storageOp(callId, "get", String(key), "null")),
        set: (key, value) => unwrap(N.storageOp(callId, "set", String(key), JSON.stringify(value === undefined ? null : value))),
        delete: (key) => unwrap(N.storageOp(callId, "delete", String(key), "null")),
        all: () => unwrap(N.storageOp(callId, "all", "", "null")),
      }),
      canvas: Object.freeze({
        readState: () => unwrap(N.canvasReadState(callId)),
        writeState: async (value) => {
          const encoded = value === undefined ? "null" : JSON.stringify(value);
          if (encoded === undefined) {
            throw new Error("canvas state must be JSON-serializable");
          }
          return unwrap(N.canvasWriteState(callId, encoded));
        },
      }),
      topics: Object.freeze({
        create: (req) => unwrap(N.topicsOp(callId, "create", JSON.stringify(req || {}))),
        send: (req) => unwrap(N.topicsOp(callId, "send", JSON.stringify(req || {}))),
        status: (arg) => unwrap(N.topicsOp(callId, "status", JSON.stringify(Array.isArray(arg) ? { sessions: arg } : (arg || {})))),
        read: (arg, limit) => unwrap(N.topicsOp(callId, "read", JSON.stringify(typeof arg === "string" ? (limit === undefined ? { session_id: arg } : { session_id: arg, limit: Number(limit) }) : (arg || {})))),
        stop: (arg) => unwrap(N.topicsOp(callId, "stop", JSON.stringify(typeof arg === "string" ? { session_id: arg } : (arg || {})))),
      }),
      models: Object.freeze({
        catalog: () => unwrap(N.modelsCatalog(callId)),
      }),
      image: Object.freeze({
        status: () => unwrap(N.imageOp(callId, "status", "{}")),
        generate: (req) => unwrap(N.imageOp(callId, "generate", JSON.stringify(req || {}))),
        edit: (req) => unwrap(N.imageOp(callId, "edit", JSON.stringify(req || {}))),
        history: (req) => unwrap(N.imageOp(callId, "history", JSON.stringify(req || {}))),
        clearHistory: () => unwrap(N.imageOp(callId, "clear_history", "{}")),
      }),
      crypto: makeCrypto(callId),
      setStatus: (status) => {
        if (callId > 0 && N.callCanceled(callId)) return;
        N.setStatus(JSON.stringify(status || {}));
      },
      deliver: (event) => unwrap(N.deliver(callId, JSON.stringify(event || {}))),
      deliverApproval: (event) => unwrap(N.deliverApproval(callId, JSON.stringify(event || {}))),
      deliverQuestion: (event) => unwrap(N.deliverQuestion(callId, JSON.stringify(event || {}))),
    });
  }

  const serviceSignal = Object.freeze({
    get aborted() {
      return Boolean(N.serviceAborted());
    },
  });

  globalThis.__morphChannelHost = makeHost(0);
  globalThis.__morphMakeCallHost = makeHost;
  globalThis.__morphServiceSignal = serviceSignal;
})();
`

type callOutcome struct {
	raw []byte
	err error
}

type pendingHookCall struct {
	callID  uint64
	scope   *callScope
	name    string
	promise moejs.Value
	reply   chan callOutcome
}

type sleepEntry struct {
	timer     *time.Timer
	callID    uint64
	abortable bool
	wake      func()
}

type callScope struct {
	id     uint64
	ctx    context.Context
	cancel context.CancelCauseFunc
	stop   func() bool

	mu       sync.Mutex
	canceled bool
	done     bool
	cause    error
	conns    map[int64]struct{}
}

func (s *callScope) isCanceled() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.canceled
}

func (s *callScope) errOr(fallback error) error {
	if s != nil {
		s.mu.Lock()
		cause := s.cause
		s.mu.Unlock()
		if cause != nil {
			return cause
		}
	}
	if fallback != nil {
		return fallback
	}
	return context.Canceled
}

// StartError wraps a module initialization error alongside the module files visited before failure.
type StartError struct {
	Err   error
	Files []string
}

func (e *StartError) Error() string {
	if e == nil || e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

func (e *StartError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// FilesStamp returns a deterministic modtime/size signature across sorted file paths.
func FilesStamp(paths []string) string {
	if len(paths) == 0 {
		return "-"
	}
	var b strings.Builder
	for _, p := range paths {
		b.WriteString(p)
		b.WriteByte(':')
		if info, err := os.Stat(p); err == nil {
			fmt.Fprintf(&b, "%d/%d", info.ModTime().UnixNano(), info.Size())
		} else {
			b.WriteByte('-')
		}
		b.WriteByte(';')
	}
	return b.String()
}

// WatchedFiles returns the loaded module files for host (or those visited by a failed Start),
// falling back to defaultPath when none were recorded.
func WatchedFiles(host *Host, startErr error, defaultPath string) []string {
	if host != nil {
		if files := host.LoadedFiles(); len(files) > 0 {
			return files
		}
	}
	var se *StartError
	if errors.As(startErr, &se) && len(se.Files) > 0 {
		out := make([]string, len(se.Files))
		copy(out, se.Files)
		return out
	}
	if strings.TrimSpace(defaultPath) != "" {
		return []string{defaultPath}
	}
	return nil
}

// wsSession is one WebSocket of a module. It is in Host.conns from the moment it is connected
// until the connection is gone: until its close is over, whoever closes it, or until the module
// has read the end of a connection that broke. No record is taken out before that, so closing
// the host finds every connection there is and returns when the last is gone. What came before
// the peer left stays the module's to read meanwhile.
type wsSession struct {
	conn      *websocket.Conn
	writeMu   sync.Mutex
	frames    chan wsFrame
	closeOnce sync.Once
	closing   atomic.Bool   // Set when close begins: nothing more is written.
	closed    chan struct{} // Closed once close is over.
}

// wsFrame is one message read from a WebSocket. A text message is kept in data; a binary one in
// payload, as the bytes that came: making a string of them would spoil every byte that is not
// UTF-8 on the way to JavaScript.
type wsFrame struct {
	data    string
	payload []byte
	binary  bool
	closed  bool
	err     error
}

// close closes the connection with a close handshake and returns when it is over, whoever
// started it: the connection is gone then, also when the peer never answered.
func (w *wsSession) close(code int, reason string) {
	w.closing.Store(true)
	w.closeOnce.Do(func() {
		w.writeMu.Lock()
		_ = w.conn.CloseWithCode(code, reason)
		w.writeMu.Unlock()
		close(w.closed)
	})
}

// forgetWS takes a session whose connection is gone out of the host's table.
func (h *Host) forgetWS(id int64, sess *wsSession) {
	h.wsMu.Lock()
	if h.conns[id] == sess {
		delete(h.conns, id)
	}
	h.wsSettled.Broadcast()
	h.wsMu.Unlock()
}

// closeSockets closes every WebSocket of the host and returns when none is left: also those
// another goroutine is closing, and those whose dial has not ended yet. The dials end soon, as
// the contexts they run under are done when a host is closed.
func (h *Host) closeSockets() {
	h.wsMu.Lock()
	defer h.wsMu.Unlock()
	for {
		if len(h.conns) == 0 {
			if h.wsDialing == 0 {
				return
			}
			h.wsSettled.Wait()
			continue
		}
		sessions := make(map[int64]*wsSession, len(h.conns))
		for id, ws := range h.conns {
			sessions[id] = ws
		}
		h.wsMu.Unlock()
		for _, ws := range sessions {
			// A close that is under way elsewhere is waited for here.
			ws.close(websocket.CloseGoingAway, "shutdown")
		}
		h.wsMu.Lock()
		for id, ws := range sessions {
			if h.conns[id] == ws {
				delete(h.conns, id)
			}
		}
	}
}

// Options configure a single-module moejs Host actor.
type Options struct {
	PluginName        string
	PluginRoot        string
	DataDir           string
	Channel           *ChannelMeta
	Entry             string
	RequiredHook      string
	StateFile         string
	CanvasStatePath   string
	CanvasSeedPath    string
	Config            map[string]any
	RedactSecrets     []string
	FileCacheDir      string
	HTTPClient        *http.Client
	WSDialer          *websocket.Dialer
	Logger            *slog.Logger
	OnDeliver         func(context.Context, InboundEvent) error
	OnApprovalClick   func(context.Context, ApprovalClickEvent) error
	OnQuestionClick   func(context.Context, QuestionClickEvent) (QuestionClickResult, error)
	OnStatus          func(StatusReport)
	OrchestrationFunc func(context.Context, string, json.RawMessage) (any, int, error)
	ModelsCatalogFunc func(context.Context) (any, int, error)
	ImageOpFunc       func(context.Context, string, json.RawMessage) (any, int, error)
	// InitContext bounds module compilation and loading without tying the Host's lifetime to a
	// short-lived caller context; defaults to Start's parent context when nil.
	InitContext context.Context
	// InitTimeout caps module compilation and top-level evaluation; defaults to DefaultInitTimeout.
	InitTimeout time.Duration
}

// Host runs a single-threaded moejs Runtime actor for one module of a plugin.
type Host struct {
	opts            Options
	channel         *ChannelMeta
	entry           string
	required        string
	dataDir         string
	canvasStatePath string
	canvasSeedPath  string
	logger          *slog.Logger
	httpClient      *http.Client
	wsDialer        *websocket.Dialer
	statePath       string
	redactor        *strings.Replacer

	storageMu sync.Mutex
	storage   map[string]any

	timersMu sync.Mutex
	timers   map[int]*sleepEntry

	wsMu      sync.Mutex
	wsSettled *sync.Cond // On wsMu: a dial ended, or a session left conns.
	nextWS    atomic.Int64
	conns     map[int64]*wsSession
	wsDialing int // The dials that have not ended: each may still add a session.

	callsMu       sync.Mutex
	nextScopeID   atomic.Uint64
	currentCallID atomic.Uint64
	activeCalls   map[uint64]*callScope
	canceledCalls map[uint64]error
	canceledOrder []uint64

	filesMu     sync.RWMutex
	loadedFiles []string

	serviceAborted atomic.Bool
	serviceCtx     context.Context
	serviceCancel  context.CancelFunc

	initCtx context.Context
	ctx     context.Context
	cancel  context.CancelFunc
	jobs    chan func()
	done    chan struct{}
	readyCh chan error

	rtMu sync.Mutex
	rt   *moejs.Runtime

	// Owned exclusively by the VM loop goroutine:
	mod          *moejs.Module
	hostVal      moejs.Value
	makeHostFn   moejs.Value
	signalVal    moejs.Value
	pendingCalls map[uint64]*pendingHookCall
	hookCache    map[string]*resolvedHook
}

type resolvedHook struct {
	found bool
	hook  moejs.Hook
}

// Start compiles and loads the module in a dedicated VM goroutine and returns its Host handle.
func Start(parent context.Context, opts Options) (*Host, error) {
	root := strings.TrimSpace(opts.PluginRoot)
	if root == "" {
		return nil, errors.New("no plugin root")
	}
	entry := strings.TrimSpace(opts.Entry)
	if entry == "" {
		return nil, errors.New("no module entry")
	}
	required := strings.TrimSpace(opts.RequiredHook)
	stateFile := strings.TrimSpace(opts.StateFile)
	if stateFile == "" {
		stateFile = "channel_state.json"
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultHTTPTimeout}
	}
	wsDialer := opts.WSDialer
	if wsDialer == nil {
		wsDialer = websocket.DefaultDialer
	}
	name := strings.TrimSpace(opts.PluginName)
	if name == "" {
		name = filepath.Base(root)
	}
	dataDir := strings.TrimSpace(opts.DataDir)
	if dataDir == "" {
		dataDir = filepath.Join(os.TempDir(), "morph-plugin-data-"+name)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create plugin data dir: %w", err)
	}
	statePath := filepath.Join(dataDir, stateFile)
	initialStorage, err := loadStorageFile(statePath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", statePath, err)
	}
	canvasStatePath := strings.TrimSpace(opts.CanvasStatePath)
	if canvasStatePath == "" {
		canvasStatePath = filepath.Join(dataDir, CanvasStateFile)
	}
	canvasSeedPath := strings.TrimSpace(opts.CanvasSeedPath)

	if parent == nil {
		parent = context.Background()
	}
	initBase := opts.InitContext
	if initBase == nil {
		initBase = parent
	}
	initTimeout := opts.InitTimeout
	if initTimeout <= 0 {
		initTimeout = DefaultInitTimeout
	}
	initCtx, initCancel := context.WithTimeout(initBase, initTimeout)
	defer initCancel()

	ctx, cancel := context.WithCancel(parent)
	serviceCtx, serviceCancel := context.WithCancel(ctx)
	h := &Host{
		opts:            opts,
		channel:         opts.Channel,
		entry:           entry,
		required:        required,
		dataDir:         dataDir,
		canvasStatePath: canvasStatePath,
		canvasSeedPath:  canvasSeedPath,
		logger:          logger,
		httpClient:      httpClient,
		wsDialer:        wsDialer,
		statePath:       statePath,
		redactor:        buildSecretRedactor(opts.RedactSecrets),
		storage:         initialStorage,
		timers:          map[int]*sleepEntry{},
		conns:           map[int64]*wsSession{},
		activeCalls:     map[uint64]*callScope{},
		canceledCalls:   map[uint64]error{},
		serviceCtx:      serviceCtx,
		serviceCancel:   serviceCancel,
		initCtx:         initCtx,
		ctx:             ctx,
		cancel:          cancel,
		jobs:            make(chan func(), 256),
		done:            make(chan struct{}),
		readyCh:         make(chan error, 1),
		pendingCalls:    map[uint64]*pendingHookCall{},
		hookCache:       map[string]*resolvedHook{},
	}
	h.wsSettled = sync.NewCond(&h.wsMu)
	go h.loop()
	select {
	case err := <-h.readyCh:
		if err != nil {
			files := h.LoadedFiles()
			h.Close()
			if len(files) > 0 {
				return nil, &StartError{Err: err, Files: files}
			}
			return nil, err
		}
		return h, nil
	case <-initCtx.Done():
		err := initCtx.Err()
		files := h.LoadedFiles()
		h.Close()
		if len(files) > 0 {
			return nil, &StartError{Err: err, Files: files}
		}
		return nil, err
	}
}

// LoadedFiles returns the sorted absolute file paths compiled into this Host's module graph.
func (h *Host) LoadedFiles() []string {
	if h == nil {
		return nil
	}
	h.filesMu.RLock()
	defer h.filesMu.RUnlock()
	if len(h.loadedFiles) == 0 {
		return nil
	}
	out := make([]string, len(h.loadedFiles))
	copy(out, h.loadedFiles)
	return out
}

func (h *Host) setLoadedFiles(files []string) {
	h.filesMu.Lock()
	h.loadedFiles = files
	h.filesMu.Unlock()
}

func (h *Host) setRuntime(rt *moejs.Runtime) {
	h.rtMu.Lock()
	h.rt = rt
	h.rtMu.Unlock()
	if h.ctx.Err() != nil && rt != nil {
		rt.Interrupt(context.Canceled)
	}
}

func (h *Host) interruptRuntime(cause any) {
	h.rtMu.Lock()
	rt := h.rt
	h.rtMu.Unlock()
	if rt != nil {
		rt.Interrupt(cause)
	}
}

// AbortService flips signal.aborted to true for a running service module, cancels in-flight
// network waits, and wakes active host.sleep calls so the module can exit cleanly before Close.
func (h *Host) AbortService() {
	if h == nil {
		return
	}
	h.serviceAborted.Store(true)
	h.serviceCancel()
	h.timersMu.Lock()
	var wakes []func()
	for id, entry := range h.timers {
		if entry != nil && entry.abortable {
			entry.timer.Stop()
			delete(h.timers, id)
			if entry.wake != nil {
				wakes = append(wakes, entry.wake)
			}
		}
	}
	h.timersMu.Unlock()
	for _, wake := range wakes {
		wake()
	}
}

// Close tears down the VM loop, interrupting any running script and closing all timers and sockets.
func (h *Host) Close() {
	if h == nil {
		return
	}
	h.serviceAborted.Store(true)
	h.serviceCancel()
	h.cancel()
	h.cancelAllCallScopes(context.Canceled)
	h.interruptRuntime(context.Canceled)
	h.closeAllTimersAndSockets()
	<-h.done
}

func (h *Host) closeAllTimersAndSockets() {
	h.timersMu.Lock()
	for id, entry := range h.timers {
		if entry != nil && entry.timer != nil {
			entry.timer.Stop()
		}
		delete(h.timers, id)
	}
	h.timersMu.Unlock()

	h.closeSockets()
}

func (h *Host) enqueue(fn func()) bool {
	select {
	case <-h.ctx.Done():
		return false
	default:
	}
	select {
	case h.jobs <- fn:
		return true
	case <-h.ctx.Done():
		return false
	}
}

func (h *Host) loop() {
	defer close(h.done)
	defer h.closeAllTimersAndSockets()

	if err := h.initVM(); err != nil {
		h.readyCh <- err
		return
	}
	h.readyCh <- nil

	for {
		select {
		case <-h.ctx.Done():
			for id, call := range h.pendingCalls {
				delete(h.pendingCalls, id)
				call.reply <- callOutcome{err: h.ctx.Err()}
			}
			return
		case fn := <-h.jobs:
			fn()
			h.drainPendingCalls()
		}
	}
}

func (h *Host) initVM() error {
	initCtx := h.initCtx
	if initCtx == nil {
		initCtx = h.ctx
	}
	if err := initCtx.Err(); err != nil {
		return err
	}
	mod, files, err := compileAndLinkChannelModule(initCtx, h.opts.PluginRoot, h.entry)
	h.setLoadedFiles(files)
	if err != nil {
		if initCtx.Err() != nil {
			return initCtx.Err()
		}
		return err
	}
	preludeScript, err := moejs.CompileScriptWith("channel_prelude.js", channelPreludeSource, moejs.CompileOptions{Context: initCtx})
	if err != nil {
		if initCtx.Err() != nil {
			return initCtx.Err()
		}
		return fmt.Errorf("compile channel prelude: %w", err)
	}

	rt := moejs.NewRuntime(moejs.Options{DisableDynamicCode: true})
	h.setRuntime(rt)
	h.mod = mod

	configBytes, err := json.Marshal(nonNilMap(h.opts.Config))
	if err != nil {
		return err
	}
	channelMeta := map[string]any{}
	if h.channel != nil {
		channelMeta = map[string]any{
			"id":            h.channel.ID,
			"title":         h.channel.Title,
			"maxTextLength": h.channel.MaxTextLength,
			"maxFileBytes":  h.channel.MaxFileBytes,
			"capabilities":  h.channel.Capabilities,
		}
	}
	channelBytes, err := json.Marshal(channelMeta)
	if err != nil {
		return err
	}

	native := map[string]any{
		"configJSON": rt.Function("configJSON", 0, func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
			return rt.FromGo(string(configBytes))
		}),
		"channelJSON": rt.Function("channelJSON", 0, func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
			return rt.FromGo(string(channelBytes))
		}),
		"activeCallId":     rt.Function("activeCallId", 0, h.nativeActiveCallID),
		"callCanceled":     rt.Function("callCanceled", 1, h.nativeCallCanceled),
		"log":              rt.Function("log", 2, h.nativeLog),
		"sleep":            rt.Function("sleep", 4, h.nativeSleep),
		"cancelSleep":      rt.Function("cancelSleep", 1, h.nativeCancelSleep),
		"fetch":            rt.Function("fetch", 2, h.nativeFetch),
		"downloadToCache":  rt.Function("downloadToCache", 2, h.nativeDownloadToCache),
		"uploadMultipart":  rt.Function("uploadMultipart", 2, h.nativeUploadMultipart),
		"wsConnect":        rt.Function("wsConnect", 2, h.nativeWSConnect),
		"uploadFile":       rt.Function("uploadFile", 2, h.nativeUploadFile),
		"wsSend":           rt.Function("wsSend", 3, h.nativeWSSend),
		"wsSendBinary":     rt.Function("wsSendBinary", 3, h.nativeWSSendBinary),
		"wsClose":          rt.Function("wsClose", 4, h.nativeWSClose),
		"wsNext":           rt.Function("wsNext", 2, h.nativeWSNext),
		"storageOp":        rt.Function("storageOp", 4, h.nativeStorageOp),
		"topicsOp":         rt.Function("topicsOp", 3, h.nativeTopicsOp),
		"modelsCatalog":    rt.Function("modelsCatalog", 1, h.nativeModelsCatalog),
		"imageOp":          rt.Function("imageOp", 3, h.nativeImageOp),
		"canvasReadState":  rt.Function("canvasReadState", 1, h.nativeCanvasReadState),
		"canvasWriteState": rt.Function("canvasWriteState", 2, h.nativeCanvasWriteState),
		"serviceAborted":   rt.Function("serviceAborted", 0, h.nativeServiceAborted),
		"sha256Base64URL":  rt.Function("sha256Base64URL", 1, h.nativeSHA256Base64URL),
		"randomHex":        rt.Function("randomHex", 1, h.nativeRandomHex),
		"setStatus":        rt.Function("setStatus", 1, h.nativeSetStatus),
		"deliver":          rt.Function("deliver", 2, h.nativeDeliver),
		"deliverApproval":  rt.Function("deliverApproval", 2, h.nativeDeliverApproval),
		"deliverQuestion":  rt.Function("deliverQuestion", 2, h.nativeDeliverQuestion),
	}
	for name, fn := range h.cryptoNatives(rt) {
		native[name] = fn
	}

	hostScript, err := moejs.CompileScriptWith("get_host.js", "const __h = globalThis.__morphChannelHost; delete globalThis.__morphChannelHost; __h;", moejs.CompileOptions{Context: initCtx})
	if err != nil {
		if initCtx.Err() != nil {
			return initCtx.Err()
		}
		return err
	}
	makeHostScript, err := moejs.CompileScriptWith("get_make_host.js", "const __mh = globalThis.__morphMakeCallHost; delete globalThis.__morphMakeCallHost; __mh;", moejs.CompileOptions{Context: initCtx})
	if err != nil {
		if initCtx.Err() != nil {
			return initCtx.Err()
		}
		return err
	}
	signalScript, err := moejs.CompileScriptWith("get_signal.js", "const __s = globalThis.__morphServiceSignal; delete globalThis.__morphServiceSignal; __s;", moejs.CompileOptions{Context: initCtx})
	if err != nil {
		if initCtx.Err() != nil {
			return initCtx.Err()
		}
		return err
	}

	runErr := rt.RunContext(initCtx, func(rt *moejs.Runtime) error {
		if err := rt.SetGlobal("__morphNative", native); err != nil {
			return err
		}
		if _, err := rt.RunScript(preludeScript); err != nil {
			return fmt.Errorf("init prelude: %w", h.formatJSError(err))
		}
		hostVal, err := rt.RunScript(hostScript)
		if err != nil {
			return err
		}
		h.hostVal = hostVal
		makeHostVal, err := rt.RunScript(makeHostScript)
		if err != nil {
			return err
		}
		h.makeHostFn = makeHostVal
		sigVal, err := rt.RunScript(signalScript)
		if err != nil {
			return err
		}
		h.signalVal = sigVal
		if err := rt.Load(mod); err != nil {
			if initCtx.Err() != nil {
				return initCtx.Err()
			}
			return fmt.Errorf("load %s: %w", h.entry, h.formatJSError(err))
		}
		if h.required != "" && !h.hasHookOnVM(h.required) {
			return fmt.Errorf("%s must export a %s(host) function", h.entry, h.required)
		}
		return nil
	})
	if runErr != nil {
		if initCtx.Err() != nil {
			return initCtx.Err()
		}
		return runErr
	}
	return nil
}

func compileAndLinkChannelModule(ctx context.Context, root, entryRel string) (*moejs.Module, []string, error) {
	compiled := map[string]*moejs.Module{}
	visited := map[string]struct{}{}
	collectVisited := func() []string {
		if len(visited) == 0 {
			return nil
		}
		files := make([]string, 0, len(visited))
		for p := range visited {
			files = append(files, p)
		}
		sort.Strings(files)
		return files
	}
	compileRel := func(rel string) (*moejs.Module, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		clean := path.Clean(strings.TrimPrefix(rel, "/"))
		if m, ok := compiled[clean]; ok {
			return m, nil
		}
		abs := filepath.Join(root, filepath.FromSlash(clean))
		cleanRoot := filepath.Clean(root)
		if abs != cleanRoot && !strings.HasPrefix(abs, cleanRoot+string(filepath.Separator)) {
			return nil, fmt.Errorf("module %q escapes plugin root", rel)
		}
		visited[abs] = struct{}{}
		src, err := os.ReadFile(abs)
		if err != nil {
			return nil, err
		}
		if len(src) > 1<<20 {
			return nil, fmt.Errorf("module %q exceeds 1 MiB", clean)
		}
		m, err := moejs.CompileWith(clean, string(src), moejs.CompileOptions{Context: ctx})
		if err != nil {
			return nil, err
		}
		compiled[clean] = m
		return m, nil
	}
	entry, err := compileRel(entryRel)
	if err != nil {
		return nil, collectVisited(), err
	}
	if len(entry.Requests()) == 0 {
		return entry, collectVisited(), nil
	}
	linked, err := moejs.Link(entry, func(referrer moejs.Referrer, specifier string) (*moejs.Module, error) {
		if !strings.HasPrefix(specifier, "./") && !strings.HasPrefix(specifier, "../") {
			return nil, fmt.Errorf("bare module import %q is not supported; bundle dependencies or use relative ./ paths", specifier)
		}
		baseDir := path.Dir(referrer.Name())
		resolved := path.Join(baseDir, specifier)
		if path.Ext(resolved) == "" {
			resolved += ".js"
		}
		return compileRel(resolved)
	})
	return linked, collectVisited(), err
}

func (h *Host) lookupHookOnVM(name string) (moejs.Hook, bool) {
	if cached, ok := h.hookCache[name]; ok {
		return cached.hook, cached.found
	}
	for _, candidate := range [][]string{{"default", name}, {name}} {
		var hook moejs.Hook
		var err error
		if len(candidate) == 2 {
			hook, err = h.mod.Hook(candidate[0], candidate[1])
		} else {
			hook, err = h.mod.Hook(candidate[0])
		}
		if err == nil {
			if ok, hasErr := h.rt.Has(hook); hasErr == nil && ok {
				h.hookCache[name] = &resolvedHook{found: true, hook: hook}
				return hook, true
			}
		}
	}
	h.hookCache[name] = &resolvedHook{found: false}
	return moejs.Hook{}, false
}

func (h *Host) hasHookOnVM(name string) bool {
	_, ok := h.lookupHookOnVM(name)
	return ok
}

func (h *Host) HasHook(ctx context.Context, name string) bool {
	ch := make(chan bool, 1)
	if !h.enqueue(func() { ch <- h.hasHookOnVM(name) }) {
		return false
	}
	select {
	case ok := <-ch:
		return ok
	case <-ctx.Done():
		return false
	case <-h.done:
		return false
	}
}

// ReadExport reads a non-function exported value (or default.<name>) from the loaded module and
// unmarshals its JSON representation into out.
func (h *Host) ReadExport(ctx context.Context, name string, out any) error {
	reply := make(chan callOutcome, 1)
	if !h.enqueue(func() {
		val, ok := h.rt.Export(name)
		if !ok || val.IsUndefined() {
			if defVal, defOK := h.rt.Export("default"); defOK && !defVal.IsUndefined() && !defVal.IsNull() {
				if member, err := h.rt.Get(defVal, name); err == nil && !member.IsUndefined() {
					val, ok = member, true
				}
			}
		}
		if !ok || val.IsUndefined() {
			reply <- callOutcome{err: fmt.Errorf("%s must export %s", h.entry, name)}
			return
		}
		raw, err := h.rt.AppendJSON(nil, val)
		if err != nil {
			reply <- callOutcome{err: h.formatJSError(err)}
			return
		}
		reply <- callOutcome{raw: raw}
	}) {
		return h.ctx.Err()
	}
	select {
	case outcome := <-reply:
		if outcome.err != nil {
			return outcome.err
		}
		if out != nil {
			return json.Unmarshal(outcome.raw, out)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-h.done:
		return h.ctx.Err()
	}
}

// CallHookRaw invokes an exported hook(host, arg) on the JS VM and returns its raw JSON bytes.
// When ctx is canceled or times out before the call completes, synchronous execution is interrupted
// and any subsequent asynchronous operations on that call's host handle or timers are stopped.
func (h *Host) CallHookRaw(ctx context.Context, name string, arg any) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var argJSON []byte
	if arg != nil {
		var err error
		argJSON, err = json.Marshal(arg)
		if err != nil {
			return nil, err
		}
	}
	scope := h.beginCallScope(ctx)
	return h.callOnVM(ctx, scope, name, func() ([]moejs.Value, error) {
		callIDVal, err := h.rt.FromGo(float64(scope.id))
		if err != nil {
			return nil, err
		}
		callHostVal, err := h.rt.CallFunction(h.makeHostFn, moejs.Undefined(), callIDVal)
		if err != nil {
			return nil, err
		}
		args := []moejs.Value{callHostVal}
		if len(argJSON) > 0 {
			parsed, err := h.rt.ParseJSON(argJSON)
			if err != nil {
				return nil, err
			}
			args = append(args, parsed)
		}
		return args, nil
	})
}

// CallHook invokes an exported hook(host, arg) on the JS VM and unmarshals its JSON result into out.
func (h *Host) CallHook(ctx context.Context, name string, arg any, out any) error {
	raw, err := h.CallHookRaw(ctx, name, arg)
	if err != nil {
		return err
	}
	if out != nil && len(raw) > 0 && string(raw) != "null" {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// RunService invokes the module's service entrypoint run(host, signal) and unmarshals any returned
// object into out. When ctx is canceled, signal.aborted flips true and active sleeps/fetches wake.
func (h *Host) RunService(ctx context.Context, out any) error {
	hookName := h.required
	if hookName == "" {
		hookName = "run"
	}
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	go func() {
		select {
		case <-ctx.Done():
			h.AbortService()
		case <-stopWatch:
		case <-h.done:
		}
	}()
	raw, err := h.callOnVM(h.ctx, nil, hookName, func() ([]moejs.Value, error) {
		return []moejs.Value{h.hostVal, h.signalVal}, nil
	})
	if err != nil {
		return err
	}
	if out != nil && len(raw) > 0 && string(raw) != "null" {
		_ = json.Unmarshal(raw, out)
	}
	return nil
}

func (h *Host) beginCallScope(callerCtx context.Context) *callScope {
	callID := h.nextScopeID.Add(1)
	callCtx, callCancel := context.WithCancelCause(h.ctx)
	scope := &callScope{
		id:     callID,
		ctx:    callCtx,
		cancel: callCancel,
		conns:  map[int64]struct{}{},
	}
	h.callsMu.Lock()
	h.activeCalls[callID] = scope
	h.callsMu.Unlock()
	scope.stop = context.AfterFunc(callerCtx, func() {
		cause := context.Cause(callerCtx)
		if cause == nil {
			cause = callerCtx.Err()
		}
		h.cancelCallScope(callID, cause)
	})
	return scope
}

func (h *Host) completeCallScope(callID uint64) {
	if callID == 0 {
		return
	}
	h.callsMu.Lock()
	scope := h.activeCalls[callID]
	delete(h.activeCalls, callID)
	h.callsMu.Unlock()
	if scope == nil {
		return
	}
	scope.mu.Lock()
	if scope.canceled || scope.done {
		scope.mu.Unlock()
		return
	}
	scope.done = true
	stop := scope.stop
	scope.mu.Unlock()
	if stop != nil {
		stop()
	}
}

func (h *Host) cancelCallScope(callID uint64, cause error) {
	if callID == 0 {
		return
	}
	if cause == nil {
		cause = context.Canceled
	}
	h.callsMu.Lock()
	scope := h.activeCalls[callID]
	delete(h.activeCalls, callID)
	if _, exists := h.canceledCalls[callID]; !exists {
		h.canceledCalls[callID] = cause
		h.canceledOrder = append(h.canceledOrder, callID)
		if len(h.canceledOrder) > maxCanceledCallTombstones {
			dropCount := len(h.canceledOrder) - maxCanceledCallTombstones
			for i := 0; i < dropCount; i++ {
				delete(h.canceledCalls, h.canceledOrder[i])
			}
			h.canceledOrder = append([]uint64(nil), h.canceledOrder[dropCount:]...)
		}
	}
	h.callsMu.Unlock()
	if scope == nil {
		return
	}

	scope.mu.Lock()
	if scope.canceled || scope.done {
		scope.mu.Unlock()
		return
	}
	scope.canceled = true
	scope.cause = cause
	stop := scope.stop
	connIDs := make([]int64, 0, len(scope.conns))
	for cid := range scope.conns {
		connIDs = append(connIDs, cid)
	}
	scope.conns = nil
	scope.mu.Unlock()
	if stop != nil {
		stop()
	}
	scope.cancel(cause)

	h.timersMu.Lock()
	for id, entry := range h.timers {
		if entry != nil && entry.callID == callID {
			if entry.timer != nil {
				entry.timer.Stop()
			}
			delete(h.timers, id)
		}
	}
	h.timersMu.Unlock()

	if len(connIDs) > 0 {
		sessions := make(map[int64]*wsSession, len(connIDs))
		h.wsMu.Lock()
		for _, cid := range connIDs {
			if ws := h.conns[cid]; ws != nil {
				sessions[cid] = ws
			}
		}
		h.wsMu.Unlock()
		// A session stays in the table while it is closed, so that a host closed meanwhile
		// waits for it as well.
		for cid, ws := range sessions {
			ws.close(websocket.CloseGoingAway, "call canceled")
			h.forgetWS(cid, ws)
		}
	}

	h.enqueue(func() {
		delete(h.pendingCalls, callID)
	})
}

func (h *Host) cancelAllCallScopes(cause error) {
	h.callsMu.Lock()
	ids := make([]uint64, 0, len(h.activeCalls))
	for id := range h.activeCalls {
		ids = append(ids, id)
	}
	h.callsMu.Unlock()
	for _, id := range ids {
		h.cancelCallScope(id, cause)
	}
}

func (h *Host) getActiveCallScope(callID uint64) *callScope {
	if callID == 0 {
		return nil
	}
	h.callsMu.Lock()
	scope := h.activeCalls[callID]
	h.callsMu.Unlock()
	return scope
}

func (h *Host) isCallCanceled(callID uint64) bool {
	if callID == 0 {
		return false
	}
	h.callsMu.Lock()
	_, canceled := h.canceledCalls[callID]
	scope := h.activeCalls[callID]
	h.callsMu.Unlock()
	if canceled {
		return true
	}
	return scope != nil && scope.isCanceled()
}

func (h *Host) callContext(callID uint64) (context.Context, error) {
	if callID == 0 {
		return h.serviceCtx, nil
	}
	h.callsMu.Lock()
	if cause, canceled := h.canceledCalls[callID]; canceled {
		h.callsMu.Unlock()
		if cause == nil {
			cause = context.Canceled
		}
		return nil, cause
	}
	scope := h.activeCalls[callID]
	h.callsMu.Unlock()
	if scope == nil {
		// Scope completed normally (e.g. post-return timer callback in channel modules).
		return h.serviceCtx, nil
	}
	if scope.isCanceled() {
		return nil, scope.errOr(context.Canceled)
	}
	return scope.ctx, nil
}

func (h *Host) trackCallConn(callID uint64, connID int64) bool {
	if callID == 0 {
		return true
	}
	if h.isCallCanceled(callID) {
		return false
	}
	scope := h.getActiveCallScope(callID)
	if scope == nil {
		return true
	}
	scope.mu.Lock()
	defer scope.mu.Unlock()
	if scope.canceled {
		return false
	}
	if scope.conns != nil {
		scope.conns[connID] = struct{}{}
	}
	return true
}

func (h *Host) callOnVM(ctx context.Context, scope *callScope, name string, buildArgs func() ([]moejs.Value, error)) ([]byte, error) {
	var callID uint64
	if scope != nil {
		callID = scope.id
	}
	reply := make(chan callOutcome, 1)
	ok := h.enqueue(func() {
		if scope != nil && (scope.isCanceled() || ctx.Err() != nil) {
			h.cancelCallScope(callID, ctx.Err())
			reply <- callOutcome{err: scope.errOr(ctx.Err())}
			return
		}
		hook, found := h.lookupHookOnVM(name)
		if !found {
			h.completeCallScope(callID)
			reply <- callOutcome{err: fmt.Errorf("%s does not implement %s", h.entry, name)}
			return
		}
		prevID := h.currentCallID.Swap(callID)
		defer h.currentCallID.Store(prevID)

		var res moejs.Value
		var callErr error
		if scope != nil {
			callErr = h.rt.RunContext(scope.ctx, func(rt *moejs.Runtime) error {
				args, err := buildArgs()
				if err != nil {
					return err
				}
				var errCall error
				res, errCall = rt.Call(hook, args...)
				return errCall
			})
			if h.ctx.Err() == nil {
				h.rt.ClearInterrupt()
			}
		} else {
			args, err := buildArgs()
			if err != nil {
				reply <- callOutcome{err: err}
				return
			}
			res, callErr = h.rt.Call(hook, args...)
		}
		if callErr != nil {
			if scope != nil && (scope.isCanceled() || ctx.Err() != nil) {
				h.cancelCallScope(callID, ctx.Err())
				reply <- callOutcome{err: scope.errOr(ctx.Err())}
				return
			}
			formatted := h.formatJSError(callErr)
			h.completeCallScope(callID)
			reply <- callOutcome{err: formatted}
			return
		}
		state, val, isPromise := moejs.PromiseResult(res)
		if !isPromise {
			raw, mErr := h.rt.AppendJSON(nil, res)
			formatted := h.formatJSError(mErr)
			h.completeCallScope(callID)
			reply <- callOutcome{raw: raw, err: formatted}
			return
		}
		switch state {
		case moejs.PromiseFulfilled:
			raw, mErr := h.rt.AppendJSON(nil, val)
			formatted := h.formatJSError(mErr)
			h.completeCallScope(callID)
			reply <- callOutcome{raw: raw, err: formatted}
		case moejs.PromiseRejected:
			formatted := h.formatThrownValueOnVM(val)
			h.completeCallScope(callID)
			reply <- callOutcome{err: formatted}
		default:
			if scope != nil && (scope.isCanceled() || ctx.Err() != nil) {
				h.cancelCallScope(callID, ctx.Err())
				reply <- callOutcome{err: scope.errOr(ctx.Err())}
				return
			}
			pendingID := callID
			if pendingID == 0 {
				pendingID = h.nextScopeID.Add(1)
			}
			h.pendingCalls[pendingID] = &pendingHookCall{
				callID:  callID,
				scope:   scope,
				name:    name,
				promise: res,
				reply:   reply,
			}
		}
	})
	if !ok {
		h.cancelCallScope(callID, h.ctx.Err())
		return nil, h.ctx.Err()
	}

	select {
	case outcome := <-reply:
		if outcome.err != nil {
			return nil, outcome.err
		}
		return outcome.raw, nil
	case <-ctx.Done():
		h.cancelCallScope(callID, ctx.Err())
		return nil, ctx.Err()
	case <-h.done:
		h.cancelCallScope(callID, h.ctx.Err())
		return nil, h.ctx.Err()
	}
}

func (h *Host) drainPendingCalls() {
	for id, call := range h.pendingCalls {
		if call.scope != nil && call.scope.isCanceled() {
			delete(h.pendingCalls, id)
			continue
		}
		state, val, _ := moejs.PromiseResult(call.promise)
		switch state {
		case moejs.PromiseFulfilled:
			delete(h.pendingCalls, id)
			raw, err := h.rt.AppendJSON(nil, val)
			formatted := h.formatJSError(err)
			h.completeCallScope(call.callID)
			call.reply <- callOutcome{raw: raw, err: formatted}
		case moejs.PromiseRejected:
			delete(h.pendingCalls, id)
			formatted := h.formatThrownValueOnVM(val)
			h.completeCallScope(call.callID)
			call.reply <- callOutcome{err: formatted}
		}
	}
}

func buildSecretRedactor(secrets []string) *strings.Replacer {
	seen := make(map[string]struct{}, len(secrets))
	unique := make([]string, 0, len(secrets))
	for _, sec := range secrets {
		if sec == "" {
			continue
		}
		if _, ok := seen[sec]; ok {
			continue
		}
		seen[sec] = struct{}{}
		unique = append(unique, sec)
	}
	if len(unique) == 0 {
		return nil
	}
	sort.Slice(unique, func(i, j int) bool {
		if len(unique[i]) != len(unique[j]) {
			return len(unique[i]) > len(unique[j])
		}
		return unique[i] < unique[j]
	})
	pairs := make([]string, 0, len(unique)*2)
	for _, sec := range unique {
		pairs = append(pairs, sec, "[REDACTED]")
	}
	return strings.NewReplacer(pairs...)
}

// RedactSecrets replaces any configured plugin secret values in s with "[REDACTED]".
func RedactSecrets(secrets []string, s string) string {
	r := buildSecretRedactor(secrets)
	if r == nil || s == "" {
		return s
	}
	return r.Replace(s)
}

// Redact replaces any configured plugin secret values in s with "[REDACTED]".
func (h *Host) Redact(s string) string {
	if h == nil || h.redactor == nil || s == "" {
		return s
	}
	return h.redactor.Replace(s)
}

func (h *Host) formatJSError(err error) error {
	if err == nil {
		return nil
	}
	var exc *moejs.Exception
	if errors.As(err, &exc) && h.rt != nil {
		msg := h.extractMessageOnVM(exc.Value)
		trace := strings.TrimSpace(h.rt.StackTrace(exc))
		if trace != "" {
			trace = h.Redact(trace)
		} else {
			trace = h.Redact(err.Error())
		}
		if msg == "" {
			msg = trace
		}
		return &JSThrowError{Message: msg, Detail: trace}
	}
	return errors.New(h.Redact(err.Error()))
}

func (h *Host) formatThrownValueOnVM(v moejs.Value) error {
	msg := h.extractMessageOnVM(v)
	detail := h.describeValueOnVM(v)
	if msg == "" {
		msg = detail
	}
	return &JSThrowError{Message: msg, Detail: detail}
}

func (h *Host) extractMessageOnVM(v moejs.Value) string {
	if msgVal, err := h.rt.Get(v, "message"); err == nil {
		if s, ok := h.valueToStringOnVM(msgVal); ok && strings.TrimSpace(s) != "" {
			return h.Redact(strings.TrimSpace(s))
		}
	}
	if s, ok := h.valueToStringOnVM(v); ok && strings.TrimSpace(s) != "" {
		return h.Redact(strings.TrimSpace(s))
	}
	return ""
}

func (h *Host) describeValueOnVM(v moejs.Value) string {
	if msgVal, err := h.rt.Get(v, "stack"); err == nil {
		if s, ok := h.valueToStringOnVM(msgVal); ok && strings.TrimSpace(s) != "" {
			return h.Redact(strings.TrimSpace(s))
		}
	}
	if msgVal, err := h.rt.Get(v, "message"); err == nil {
		if s, ok := h.valueToStringOnVM(msgVal); ok && strings.TrimSpace(s) != "" {
			return h.Redact(strings.TrimSpace(s))
		}
	}
	if s, ok := h.valueToStringOnVM(v); ok && strings.TrimSpace(s) != "" {
		return h.Redact(strings.TrimSpace(s))
	}
	raw, _ := h.rt.AppendJSON(nil, v)
	return h.Redact(string(raw))
}

func (h *Host) valueToStringOnVM(v moejs.Value) (string, bool) {
	var s string
	if err := h.rt.Unmarshal(v, &s); err == nil {
		return s, true
	}
	return "", false
}

func (h *Host) stringArg(args []moejs.Value, idx int) (string, error) {
	var s string
	if err := h.rt.Unmarshal(moejs.Arg(args, idx), &s); err != nil {
		return "", err
	}
	return s, nil
}

func (h *Host) intArg(args []moejs.Value, idx int) (int, error) {
	var n float64
	if err := h.rt.Unmarshal(moejs.Arg(args, idx), &n); err != nil {
		return 0, err
	}
	return int(n), nil
}

func (h *Host) boolArg(args []moejs.Value, idx int) bool {
	var b bool
	if err := h.rt.Unmarshal(moejs.Arg(args, idx), &b); err != nil {
		return false
	}
	return b
}

func (h *Host) uint64Arg(args []moejs.Value, idx int) uint64 {
	var n float64
	if err := h.rt.Unmarshal(moejs.Arg(args, idx), &n); err != nil || n <= 0 {
		return 0
	}
	return uint64(n)
}

func (h *Host) settleOnVM(callID uint64, fn func() error) {
	if callID > 0 && h.isCallCanceled(callID) {
		return
	}
	prevID := h.currentCallID.Swap(callID)
	defer h.currentCallID.Store(prevID)

	if scope := h.getActiveCallScope(callID); scope != nil {
		if scope.isCanceled() {
			return
		}
		err := h.rt.RunContext(scope.ctx, func(_ *moejs.Runtime) error {
			return fn()
		})
		if h.ctx.Err() == nil {
			h.rt.ClearInterrupt()
		}
		if err != nil && scope.isCanceled() {
			delete(h.pendingCalls, callID)
		}
		return
	}
	_ = fn()
}

type httpStatusErr interface {
	HTTPStatus() int
}

type codedHostErr interface {
	ErrorCode() string
}

func (h *Host) asyncJSONPromiseForCall(callID uint64, work func(ctx context.Context) (any, int, error)) moejs.Value {
	p, resolve, _ := h.rt.NewPromise()
	callCtx, canceledErr := h.callContext(callID)
	if canceledErr != nil {
		return p
	}
	go func() {
		val, status, err := work(callCtx)
		if callID > 0 && h.isCallCanceled(callID) {
			return
		}
		var envelope map[string]any
		if err != nil {
			errText := err.Error()
			var code string
			var cErr codedHostErr
			if errors.As(err, &cErr) {
				code = strings.TrimSpace(cErr.ErrorCode())
			}
			if status <= 0 {
				var sErr httpStatusErr
				if errors.As(err, &sErr) {
					status = sErr.HTTPStatus()
				}
			}
			if code != "" && !strings.Contains(errText, code) {
				errText = code + ": " + errText
			}
			envelope = map[string]any{"ok": false, "error": h.Redact(errText)}
			if status > 0 {
				envelope["status"] = status
			}
			if code != "" {
				envelope["code"] = code
			}
		} else {
			envelope = map[string]any{"ok": true, "value": val}
		}
		raw, _ := json.Marshal(envelope)
		h.enqueue(func() {
			if callID > 0 && h.isCallCanceled(callID) {
				return
			}
			strVal, convErr := h.rt.FromGo(string(raw))
			if convErr == nil {
				h.settleOnVM(callID, func() error {
					return resolve(strVal)
				})
			}
		})
	}()
	return p
}

func (h *Host) nativeTopicsOp(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	op, err := h.stringArg(args, 1)
	if err != nil {
		return moejs.Value{}, err
	}
	raw, err := h.stringArg(args, 2)
	if err != nil {
		return moejs.Value{}, err
	}
	return h.asyncJSONPromiseForCall(h.uint64Arg(args, 0), func(ctx context.Context) (any, int, error) {
		if h.opts.OrchestrationFunc == nil {
			return nil, http.StatusForbidden, topicsDenied{}
		}
		return h.opts.OrchestrationFunc(ctx, op, json.RawMessage(raw))
	}), nil
}

type topicsDenied struct{}

func (topicsDenied) Error() string     { return "topic orchestration is not enabled for this plugin" }
func (topicsDenied) ErrorCode() string { return "capability_not_declared" }

func (h *Host) nativeModelsCatalog(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	return h.asyncJSONPromiseForCall(h.uint64Arg(args, 0), func(ctx context.Context) (any, int, error) {
		if h.opts.ModelsCatalogFunc == nil {
			return nil, http.StatusForbidden, modelsDenied{}
		}
		return h.opts.ModelsCatalogFunc(ctx)
	}), nil
}

type modelsDenied struct{}

func (modelsDenied) Error() string     { return "models catalog capability is not declared by this plugin" }
func (modelsDenied) ErrorCode() string { return "capability_not_declared" }

func (h *Host) nativeImageOp(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	op, err := h.stringArg(args, 1)
	if err != nil {
		return moejs.Value{}, err
	}
	raw, err := h.stringArg(args, 2)
	if err != nil {
		return moejs.Value{}, err
	}
	return h.asyncJSONPromiseForCall(h.uint64Arg(args, 0), func(ctx context.Context) (any, int, error) {
		if h.opts.ImageOpFunc == nil {
			return nil, http.StatusForbidden, imageDenied{}
		}
		return h.opts.ImageOpFunc(ctx, op, json.RawMessage(raw))
	}), nil
}

type imageDenied struct{}

func (imageDenied) Error() string     { return "image capability is not declared by this plugin" }
func (imageDenied) ErrorCode() string { return "capability_not_declared" }

func (h *Host) nativeActiveCallID(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
	return h.rt.FromGo(float64(h.currentCallID.Load()))
}

func (h *Host) nativeCallCanceled(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	return moejs.Bool(h.isCallCanceled(callID)), nil
}

func (h *Host) nativeServiceAborted(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
	return moejs.Bool(h.serviceAborted.Load()), nil
}

func (h *Host) nativeLog(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	level, _ := h.stringArg(args, 0)
	msg, _ := h.stringArg(args, 1)
	msg = h.Redact(msg)
	switch level {
	case "error":
		h.logger.Error("plugin_channel_js", "msg", msg)
	case "warn":
		h.logger.Warn("plugin_channel_js", "msg", msg)
	default:
		h.logger.Info("plugin_channel_js", "msg", msg)
	}
	return moejs.Undefined(), nil
}

func (h *Host) nativeSleep(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	id, _ := h.intArg(args, 1)
	ms, _ := h.intArg(args, 2)
	abortable := h.boolArg(args, 3)
	if ms < 0 {
		ms = 0
	}
	p, resolve, _ := h.rt.NewPromise()
	if callID > 0 && h.isCallCanceled(callID) {
		return p, nil
	}
	if abortable && h.serviceAborted.Load() {
		_ = resolve(moejs.Undefined())
		return p, nil
	}
	var once sync.Once
	finish := func() {
		once.Do(func() {
			if callID > 0 && h.isCallCanceled(callID) {
				return
			}
			h.enqueue(func() {
				h.settleOnVM(callID, func() error {
					return resolve(moejs.Undefined())
				})
			})
		})
	}
	h.timersMu.Lock()
	if callID > 0 && h.isCallCanceled(callID) {
		h.timersMu.Unlock()
		return p, nil
	}
	t := time.AfterFunc(time.Duration(ms)*time.Millisecond, func() {
		h.timersMu.Lock()
		delete(h.timers, id)
		h.timersMu.Unlock()
		finish()
	})
	if id > 0 {
		h.timers[id] = &sleepEntry{timer: t, callID: callID, abortable: abortable, wake: finish}
	}
	h.timersMu.Unlock()
	return p, nil
}

func (h *Host) nativeCancelSleep(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	id, _ := h.intArg(args, 0)
	if id > 0 {
		h.timersMu.Lock()
		if entry := h.timers[id]; entry != nil {
			if entry.timer != nil {
				entry.timer.Stop()
			}
			delete(h.timers, id)
		}
		h.timersMu.Unlock()
	}
	return moejs.Undefined(), nil
}

func (h *Host) nativeCanvasReadState(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	return h.asyncJSONPromiseForCall(callID, func(_ context.Context) (any, int, error) {
		canvasWriteMu.Lock()
		defer canvasWriteMu.Unlock()
		return h.readCanvasStateLocked()
	}), nil
}

func (h *Host) readCanvasStateLocked() (any, int, error) {
	if h.canvasStatePath == "" {
		return nil, 0, errors.New("canvas state path is not configured")
	}
	data, exists, err := readBoundedCanvasJSON(filepath.Dir(h.canvasStatePath), h.canvasStatePath)
	if err != nil {
		return nil, 0, fmt.Errorf("state.json %w", err)
	}
	if exists {
		return json.RawMessage(data), 0, nil
	}
	if h.canvasSeedPath != "" {
		seed, seedExists, seedErr := readBoundedCanvasJSON(h.opts.PluginRoot, h.canvasSeedPath)
		if seedErr != nil {
			return nil, 0, fmt.Errorf("seed state.json %w", seedErr)
		}
		if seedExists {
			return json.RawMessage(seed), 0, nil
		}
	}
	return nil, 0, nil
}

func readBoundedCanvasJSON(baseDir, filePath string) ([]byte, bool, error) {
	if _, err := os.Lstat(filePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	realFile, err := filepath.EvalSymlinks(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	realBase, err := filepath.EvalSymlinks(baseDir)
	if err != nil {
		return nil, false, err
	}
	realBase = filepath.Clean(realBase)
	if realFile != realBase && !strings.HasPrefix(realFile, realBase+string(filepath.Separator)) {
		return nil, false, errors.New("leaves its folder")
	}
	info, err := os.Stat(realFile)
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxCanvasStateBytes {
		return nil, false, fmt.Errorf("must be a regular file of at most %d KB", MaxCanvasStateBytes/1024)
	}
	raw, err := os.ReadFile(realFile)
	if err != nil {
		return nil, false, err
	}
	if !utf8.Valid(raw) {
		return nil, false, errors.New("must be valid UTF-8 text")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || !json.Valid(trimmed) {
		return nil, false, errors.New("does not hold valid JSON")
	}
	return trimmed, true, nil
}

func (h *Host) nativeCanvasWriteState(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	raw, err := h.stringArg(args, 1)
	if err != nil {
		return moejs.Value{}, err
	}
	return h.asyncJSONPromiseForCall(callID, func(_ context.Context) (any, int, error) {
		if h.canvasStatePath == "" {
			return nil, 0, errors.New("canvas state path is not configured")
		}
		trimmed := bytes.TrimSpace([]byte(raw))
		if len(trimmed) == 0 {
			trimmed = []byte("null")
		}
		if !json.Valid(trimmed) {
			return nil, 0, errors.New("canvas state must be valid JSON")
		}
		if len(trimmed) > MaxCanvasStateBytes {
			return nil, 0, fmt.Errorf("canvas state exceeds maximum size of %d bytes (%d KB)", MaxCanvasStateBytes, MaxCanvasStateBytes/1024)
		}
		canvasWriteMu.Lock()
		defer canvasWriteMu.Unlock()
		dir := filepath.Dir(h.canvasStatePath)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, 0, err
		}
		tmp, err := os.CreateTemp(dir, ".canvas-state-*.tmp")
		if err != nil {
			return nil, 0, err
		}
		tmpName := tmp.Name()
		cleanupTmp := true
		defer func() {
			if cleanupTmp {
				_ = os.Remove(tmpName)
			}
		}()
		if _, err := tmp.Write(trimmed); err != nil {
			_ = tmp.Close()
			return nil, 0, err
		}
		if err := tmp.Chmod(0o644); err != nil {
			_ = tmp.Close()
			return nil, 0, err
		}
		if err := tmp.Close(); err != nil {
			return nil, 0, err
		}
		if err := os.Rename(tmpName, h.canvasStatePath); err != nil {
			return nil, 0, err
		}
		cleanupTmp = false
		return map[string]any{"revision": CanvasRevision(trimmed)}, 0, nil
	}), nil
}

func (h *Host) nativeFetch(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	raw, err := h.stringArg(args, 1)
	if err != nil {
		return moejs.Value{}, err
	}
	var reqSpec struct {
		URL       string            `json:"url"`
		Method    string            `json:"method"`
		Headers   map[string]string `json:"headers"`
		Body      string            `json:"body"`
		TimeoutMS int               `json:"timeoutMs"`
	}
	if err := json.Unmarshal([]byte(raw), &reqSpec); err != nil {
		return moejs.Value{}, err
	}
	return h.asyncJSONPromiseForCall(callID, func(ctx context.Context) (any, int, error) {
		method := strings.ToUpper(strings.TrimSpace(reqSpec.Method))
		if method == "" {
			method = http.MethodGet
		}
		reqCtx := ctx
		var cancel context.CancelFunc
		if reqSpec.TimeoutMS > 0 {
			reqCtx, cancel = context.WithTimeout(ctx, time.Duration(reqSpec.TimeoutMS)*time.Millisecond)
			defer cancel()
		}
		var bodyReader io.Reader
		if reqSpec.Body != "" {
			bodyReader = strings.NewReader(reqSpec.Body)
		}
		req, err := http.NewRequestWithContext(reqCtx, method, reqSpec.URL, bodyReader)
		if err != nil {
			return nil, 0, err
		}
		for k, v := range reqSpec.Headers {
			req.Header.Set(k, v)
		}
		client := h.httpClient
		if asked := time.Duration(reqSpec.TimeoutMS) * time.Millisecond; client.Timeout > 0 && asked > client.Timeout {
			// A request that asks for longer than the client's own limit (a long poll) is given
			// it: its context still ends it at timeoutMs.
			longer := *client
			longer.Timeout = 0
			client = &longer
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchResponseBytes+1))
		if err != nil {
			return nil, resp.StatusCode, err
		}
		if len(data) > maxFetchResponseBytes {
			return nil, resp.StatusCode, fmt.Errorf("response exceeds %d bytes; use downloadToCache for large media", maxFetchResponseBytes)
		}
		headers := make(map[string]string, len(resp.Header))
		for k, vals := range resp.Header {
			if len(vals) > 0 {
				headers[strings.ToLower(k)] = vals[0]
			}
		}
		return map[string]any{
			"ok":      resp.StatusCode >= 200 && resp.StatusCode < 300,
			"status":  resp.StatusCode,
			"headers": headers,
			"text":    string(data),
		}, resp.StatusCode, nil
	}), nil
}

func (h *Host) nativeDownloadToCache(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	raw, err := h.stringArg(args, 1)
	if err != nil {
		return moejs.Value{}, err
	}
	var spec struct {
		URL      string            `json:"url"`
		Headers  map[string]string `json:"headers"`
		FileName string            `json:"fileName"`
		MaxBytes int64             `json:"maxBytes"`
		// The digests the file must have, in hex of either case. They are kept as they were
		// written, so that one left out is told from one given as "" or null: only the first
		// asks for no check.
		ExpectedSHA256 json.RawMessage `json:"expectedSha256"`
		ExpectedMD5    json.RawMessage `json:"expectedMd5"`
	}
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return moejs.Value{}, err
	}
	return h.asyncJSONPromiseForCall(callID, func(ctx context.Context) (any, int, error) {
		if h.channel == nil {
			return nil, 0, errors.New("downloadToCache is available to channel modules only")
		}
		// A digest that cannot be one is refused before anything is fetched: it could never match.
		wantSHA256, err := expectedDigest("expectedSha256", spec.ExpectedSHA256, sha256.Size)
		if err != nil {
			return nil, 0, err
		}
		wantMD5, err := expectedDigest("expectedMd5", spec.ExpectedMD5, md5.Size)
		if err != nil {
			return nil, 0, err
		}
		cacheRoot := strings.TrimSpace(h.opts.FileCacheDir)
		if cacheRoot == "" {
			return nil, 0, errors.New("file_cache_dir is not configured")
		}
		dir := filepath.Join(cacheRoot, h.channel.ID)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, 0, err
		}
		maxBytes := spec.MaxBytes
		if maxBytes <= 0 || maxBytes > h.channel.MaxFileBytes {
			maxBytes = h.channel.MaxFileBytes
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, spec.URL, nil)
		if err != nil {
			return nil, 0, err
		}
		for k, v := range spec.Headers {
			req.Header.Set(k, v)
		}
		resp, err := h.httpClient.Do(req)
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, resp.StatusCode, fmt.Errorf("download failed with HTTP %d", resp.StatusCode)
		}

		fileName := filecache.SanitizeFilename(strings.TrimSpace(spec.FileName))
		if fileName == "" {
			fileName = "attachment.bin"
		}
		var randSuffix [6]byte
		_, _ = rand.Read(randSuffix[:])
		targetPath := filepath.Join(dir, hex.EncodeToString(randSuffix[:])+"_"+fileName)

		f, err := os.OpenFile(targetPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, 0, err
		}
		sha256Hash := sha256.New()
		md5Hash := md5.New()
		written, copyErr := io.Copy(io.MultiWriter(f, sha256Hash, md5Hash), io.LimitReader(resp.Body, maxBytes+1))
		closeErr := f.Close()
		if copyErr != nil || closeErr != nil {
			_ = os.Remove(targetPath)
			if copyErr != nil {
				return nil, 0, copyErr
			}
			return nil, 0, closeErr
		}
		if written > maxBytes {
			_ = os.Remove(targetPath)
			return nil, 0, fmt.Errorf("downloaded file exceeds %d bytes", maxBytes)
		}
		gotSHA256 := hex.EncodeToString(sha256Hash.Sum(nil))
		gotMD5 := hex.EncodeToString(md5Hash.Sum(nil))
		if wantSHA256 != "" && wantSHA256 != gotSHA256 {
			_ = os.Remove(targetPath)
			return nil, 0, fmt.Errorf("downloaded file failed its integrity check: sha256 mismatch (expected %s, got %s)", wantSHA256, gotSHA256)
		}
		if wantMD5 != "" && wantMD5 != gotMD5 {
			_ = os.Remove(targetPath)
			return nil, 0, fmt.Errorf("downloaded file failed its integrity check: md5 mismatch (expected %s, got %s)", wantMD5, gotMD5)
		}
		mimeType := strings.TrimSpace(resp.Header.Get("Content-Type"))
		if mediaType, _, parseErr := mime.ParseMediaType(mimeType); parseErr == nil {
			mimeType = mediaType
		}
		return DownloadedMedia{
			Path:     targetPath,
			FileName: fileName,
			MIMEType: mimeType,
			Size:     written,
			SHA256:   gotSHA256,
			MD5:      gotMD5,
		}, resp.StatusCode, nil
	}), nil
}

// expectedDigest reads a digest a module expects of a download, as the module's JSON has it: hex
// of either case, size bytes long. It returns it in lower case, or "" when the module left the
// field out. A field that is there has to be such a digest: an empty or blank string, null, or a
// value that is not a string is an error, never "nothing to check", or a module whose digest came
// out empty would keep a file nobody verified.
func expectedDigest(field string, given json.RawMessage, size int) (string, error) {
	if len(given) == 0 {
		return "", nil
	}
	var value string
	if err := json.Unmarshal(given, &value); err != nil || given[0] != '"' {
		return "", fmt.Errorf("%s must be %d hex characters", field, size*2)
	}
	value = strings.ToLower(strings.TrimSpace(value))
	if raw, err := hex.DecodeString(value); err != nil || len(raw) != size {
		return "", fmt.Errorf("%s must be %d hex characters", field, size*2)
	}
	return value, nil
}

func (h *Host) nativeUploadMultipart(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	raw, err := h.stringArg(args, 1)
	if err != nil {
		return moejs.Value{}, err
	}
	var spec struct {
		URL       string            `json:"url"`
		Method    string            `json:"method"`
		Headers   map[string]string `json:"headers"`
		FileField string            `json:"fileField"`
		FilePath  string            `json:"filePath"`
		FileName  string            `json:"fileName"`
		MIMEType  string            `json:"mimeType"`
		Fields    map[string]string `json:"fields"`
	}
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return moejs.Value{}, err
	}
	return h.asyncJSONPromiseForCall(callID, func(ctx context.Context) (any, int, error) {
		if h.channel == nil {
			return nil, 0, errors.New("uploadMultipart is available to channel modules only")
		}
		cacheRoot := strings.TrimSpace(h.opts.FileCacheDir)
		if cacheRoot == "" {
			return nil, 0, errors.New("file_cache_dir is not configured")
		}
		resolvedPath, err := filecache.ResolveFile(cacheRoot, strings.TrimSpace(spec.FilePath), h.channel.MaxFileBytes)
		if err != nil {
			return nil, 0, err
		}
		file, err := os.Open(resolvedPath)
		if err != nil {
			return nil, 0, err
		}
		defer file.Close()

		method := strings.ToUpper(strings.TrimSpace(spec.Method))
		if method == "" {
			method = http.MethodPost
		}
		fieldName := strings.TrimSpace(spec.FileField)
		if fieldName == "" {
			fieldName = "file"
		}
		fileName := strings.TrimSpace(spec.FileName)
		if fileName == "" {
			fileName = filepath.Base(resolvedPath)
		}
		contentType := strings.TrimSpace(spec.MIMEType)
		if contentType == "" {
			contentType = mime.TypeByExtension(filepath.Ext(fileName))
		}
		if contentType == "" {
			contentType = "application/octet-stream"
		}

		pr, pw := io.Pipe()
		mw := multipart.NewWriter(pw)
		go func() {
			for k, v := range spec.Fields {
				if wErr := mw.WriteField(k, v); wErr != nil {
					_ = pw.CloseWithError(wErr)
					return
				}
			}
			partHdr := make(textproto.MIMEHeader)
			partHdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, fieldName, fileName))
			partHdr.Set("Content-Type", contentType)
			part, wErr := mw.CreatePart(partHdr)
			if wErr != nil {
				_ = pw.CloseWithError(wErr)
				return
			}
			if _, cErr := io.Copy(part, file); cErr != nil {
				_ = pw.CloseWithError(cErr)
				return
			}
			_ = pw.CloseWithError(mw.Close())
		}()

		req, err := http.NewRequestWithContext(ctx, method, spec.URL, pr)
		if err != nil {
			_ = pr.Close()
			return nil, 0, err
		}
		for k, v := range spec.Headers {
			req.Header.Set(k, v)
		}
		req.Header.Set("Content-Type", mw.FormDataContentType())
		resp, err := h.httpClient.Do(req)
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchResponseBytes))
		if err != nil {
			return nil, resp.StatusCode, err
		}
		return map[string]any{
			"ok":     resp.StatusCode >= 200 && resp.StatusCode < 300,
			"status": resp.StatusCode,
			"text":   string(data),
		}, resp.StatusCode, nil
	}), nil
}

// nativeUploadFile sends a file of the file cache as a request's whole body, read from the disk
// as it goes out.
func (h *Host) nativeUploadFile(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	raw, err := h.stringArg(args, 1)
	if err != nil {
		return moejs.Value{}, err
	}
	var spec struct {
		URL         string            `json:"url"`
		Method      string            `json:"method"`
		Headers     map[string]string `json:"headers"`
		FilePath    string            `json:"filePath"`
		ContentType string            `json:"contentType"`
		TimeoutMS   int               `json:"timeoutMs"`
	}
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return moejs.Value{}, err
	}
	return h.asyncJSONPromiseForCall(callID, func(ctx context.Context) (any, int, error) {
		if h.channel == nil {
			return nil, 0, errors.New("uploadFile is available to channel modules only")
		}
		cacheRoot := strings.TrimSpace(h.opts.FileCacheDir)
		if cacheRoot == "" {
			return nil, 0, errors.New("file_cache_dir is not configured")
		}
		resolvedPath, err := filecache.ResolveFile(cacheRoot, strings.TrimSpace(spec.FilePath), h.channel.MaxFileBytes)
		if err != nil {
			return nil, 0, err
		}
		file, err := os.Open(resolvedPath)
		if err != nil {
			return nil, 0, err
		}
		defer file.Close()
		// The size is that of the file that was opened, so the length sent is the length read.
		stat, err := file.Stat()
		if err != nil {
			return nil, 0, err
		}
		if !stat.Mode().IsRegular() {
			return nil, 0, errors.New("filePath is not a regular file")
		}
		if h.channel.MaxFileBytes > 0 && stat.Size() > h.channel.MaxFileBytes {
			return nil, 0, fmt.Errorf("file exceeds %d bytes", h.channel.MaxFileBytes)
		}

		method := strings.ToUpper(strings.TrimSpace(spec.Method))
		if method == "" {
			method = http.MethodPost
		}
		reqCtx := ctx
		if spec.TimeoutMS > 0 {
			var cancel context.CancelFunc
			reqCtx, cancel = context.WithTimeout(ctx, time.Duration(spec.TimeoutMS)*time.Millisecond)
			defer cancel()
		}
		req, err := http.NewRequestWithContext(reqCtx, method, spec.URL, nil)
		if err != nil {
			return nil, 0, err
		}
		if size := stat.Size(); size > 0 {
			// Not a NopCloser: the transport may then hand the file to the socket itself.
			req.Body = file
			req.ContentLength = size
			// A redirect that keeps the method and body (307, 308) reads the file again.
			req.GetBody = func() (io.ReadCloser, error) {
				return os.Open(resolvedPath)
			}
		} else {
			req.Body = http.NoBody
			req.GetBody = func() (io.ReadCloser, error) { return http.NoBody, nil }
		}
		for k, v := range spec.Headers {
			req.Header.Set(k, v)
		}
		if contentType := strings.TrimSpace(spec.ContentType); contentType != "" {
			req.Header.Set("Content-Type", contentType)
		} else if req.Header.Get("Content-Type") == "" {
			req.Header.Set("Content-Type", "application/octet-stream")
		}
		resp, err := h.httpClient.Do(req)
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchResponseBytes+1))
		if err != nil {
			return nil, resp.StatusCode, err
		}
		if len(data) > maxFetchResponseBytes {
			return nil, resp.StatusCode, fmt.Errorf("response exceeds %d bytes", maxFetchResponseBytes)
		}
		headers := make(map[string]string, len(resp.Header))
		for k, vals := range resp.Header {
			if len(vals) > 0 {
				headers[strings.ToLower(k)] = vals[0]
			}
		}
		return map[string]any{
			"ok":      resp.StatusCode >= 200 && resp.StatusCode < 300,
			"status":  resp.StatusCode,
			"headers": headers,
			"text":    string(data),
		}, resp.StatusCode, nil
	}), nil
}

func (h *Host) nativeWSConnect(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	raw, err := h.stringArg(args, 1)
	if err != nil {
		return moejs.Value{}, err
	}
	var spec struct {
		URL       string            `json:"url"`
		Headers   map[string]string `json:"headers"`
		Protocols []string          `json:"protocols"`
		// BinaryFrames is read by the prelude's contract only ("object", the one way binary frames
		// are given); it changes nothing here.
		BinaryFrames string `json:"binaryFrames"`
	}
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return moejs.Value{}, err
	}
	return h.asyncJSONPromiseForCall(callID, func(ctx context.Context) (any, int, error) {
		hdr := http.Header{}
		for k, v := range spec.Headers {
			hdr.Set(k, v)
		}
		// The subprotocols go on a copy of the dialer made for this dial: the host's dialer is
		// shared by every connection, and may be the process-wide default.
		dialer := *h.wsDialer
		dialer.Subprotocols = nil
		for _, p := range spec.Protocols {
			p = strings.TrimSpace(p)
			if p == "" {
				return nil, 0, errors.New("openWebSocket: protocols must not hold an empty name")
			}
			dialer.Subprotocols = append(dialer.Subprotocols, p)
		}
		// The dial is counted until its outcome is known, and a connection it made is in the
		// table before anything else is done with it: a host that is closed meanwhile waits
		// for the one and closes the other.
		h.wsMu.Lock()
		h.wsDialing++
		h.wsMu.Unlock()
		dialCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		conn, resp, err := dialer.DialContext(dialCtx, spec.URL, hdr)
		cancel()
		if err != nil {
			h.wsMu.Lock()
			h.wsDialing--
			h.wsSettled.Broadcast()
			h.wsMu.Unlock()
			code := 0
			if resp != nil {
				code = resp.StatusCode
				_ = resp.Body.Close()
			}
			return nil, code, err
		}
		conn.SetReadLimit(maxFetchResponseBytes)
		id := h.nextWS.Add(1)
		sess := &wsSession{
			conn:   conn,
			frames: make(chan wsFrame, 64),
			closed: make(chan struct{}),
		}
		h.wsMu.Lock()
		h.wsDialing--
		h.conns[id] = sess
		h.wsSettled.Broadcast()
		h.wsMu.Unlock()
		if !h.trackCallConn(callID, id) {
			sess.close(websocket.CloseGoingAway, "call canceled")
			h.forgetWS(id, sess)
			return nil, 0, context.Canceled
		}

		go func() {
			// The session stays in the table when the connection ends: the frames that came
			// before the end are still to be read, and wsNext forgets it at the end it reads.
			defer close(sess.frames)
			for {
				msgType, msg, readErr := conn.ReadMessage()
				if readErr != nil {
					// A read that failed leaves nothing to read or write. The connection is
					// let go at once, so that it is gone by the time the module hears of it.
					_ = conn.Close()
					end := wsFrame{closed: true}
					if !websocket.IsCloseError(readErr, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
						end.err = readErr
					}
					select {
					case sess.frames <- end:
					case <-sess.closed:
					case <-h.ctx.Done():
					}
					return
				}
				frame := wsFrame{}
				if msgType == websocket.BinaryMessage {
					frame.binary = true
					frame.payload = msg
				} else {
					frame.data = string(msg)
				}
				select {
				case sess.frames <- frame:
				case <-sess.closed:
					return
				case <-h.ctx.Done():
					return
				}
			}
		}()
		return map[string]any{"id": id, "protocol": conn.Subprotocol()}, http.StatusSwitchingProtocols, nil
	}), nil
}

func (h *Host) nativeWSSend(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	idInt, err := h.intArg(args, 1)
	if err != nil {
		return moejs.Value{}, err
	}
	payload, err := h.stringArg(args, 2)
	if err != nil {
		return moejs.Value{}, err
	}
	id := int64(idInt)
	return h.asyncJSONPromiseForCall(callID, func(_ context.Context) (any, int, error) {
		h.wsMu.Lock()
		sess := h.conns[id]
		h.wsMu.Unlock()
		if sess == nil || sess.closing.Load() {
			return nil, 0, errors.New("websocket is closed")
		}
		sess.writeMu.Lock()
		_ = sess.conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
		wErr := sess.conn.WriteMessage(websocket.TextMessage, []byte(payload))
		sess.writeMu.Unlock()
		return true, 0, wErr
	}), nil
}

func (h *Host) nativeWSSendBinary(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	idInt, err := h.intArg(args, 1)
	if err != nil {
		return moejs.Value{}, err
	}
	encoded, err := h.stringArg(args, 2)
	if err != nil {
		return moejs.Value{}, err
	}
	id := int64(idInt)
	return h.asyncJSONPromiseForCall(callID, func(_ context.Context) (any, int, error) {
		payload, err := decodeAnyBase64(encoded)
		if err != nil {
			return nil, 0, fmt.Errorf("sendBinary: the data is not base64: %w", err)
		}
		h.wsMu.Lock()
		sess := h.conns[id]
		h.wsMu.Unlock()
		if sess == nil || sess.closing.Load() {
			return nil, 0, errors.New("websocket is closed")
		}
		sess.writeMu.Lock()
		_ = sess.conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
		wErr := sess.conn.WriteMessage(websocket.BinaryMessage, payload)
		sess.writeMu.Unlock()
		return true, 0, wErr
	}), nil
}

// decodeAnyBase64 reads base64 in the standard or the URL-safe alphabet, padded or not.
func decodeAnyBase64(encoded string) ([]byte, error) {
	encoded = strings.TrimRight(strings.TrimSpace(encoded), "=")
	if strings.ContainsAny(encoded, "-_") {
		if strings.ContainsAny(encoded, "+/") {
			return nil, errors.New("it mixes the standard and the URL-safe alphabet")
		}
		return base64.RawURLEncoding.DecodeString(encoded)
	}
	return base64.RawStdEncoding.DecodeString(encoded)
}

func (h *Host) nativeWSClose(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	idInt, _ := h.intArg(args, 1)
	code, _ := h.intArg(args, 2)
	reason, _ := h.stringArg(args, 3)
	id := int64(idInt)
	return h.asyncJSONPromiseForCall(callID, func(_ context.Context) (any, int, error) {
		h.wsMu.Lock()
		sess := h.conns[id]
		h.wsMu.Unlock()
		if sess != nil {
			// The promise settles when the close is over and the connection is gone. Until
			// then the session stays in the table, so that closing the host waits for it too.
			sess.close(code, reason)
			h.forgetWS(id, sess)
		}
		return true, 0, nil
	}), nil
}

func (h *Host) nativeWSNext(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	idInt, err := h.intArg(args, 1)
	if err != nil {
		return moejs.Value{}, err
	}
	id := int64(idInt)
	return h.asyncJSONPromiseForCall(callID, func(ctx context.Context) (any, int, error) {
		h.wsMu.Lock()
		sess := h.conns[id]
		h.wsMu.Unlock()
		if sess == nil {
			return map[string]any{"done": true}, 0, nil
		}
		select {
		case frame, ok := <-sess.frames:
			if !ok || frame.closed {
				// The end that was read says the connection is gone. Frames that merely stop
				// say so only when a close is over; when the host is shutting down instead,
				// the session is left for Close to close.
				gone := frame.closed
				if !gone {
					select {
					case <-sess.closed:
						gone = true
					default:
					}
				}
				if gone {
					h.forgetWS(id, sess)
				}
				if frame.err != nil && ctx.Err() == nil {
					return nil, 0, frame.err
				}
				return map[string]any{"done": true}, 0, nil
			}
			if frame.binary {
				return map[string]any{
					"done":       false,
					"binary":     true,
					"dataBase64": base64.StdEncoding.EncodeToString(frame.payload),
				}, 0, nil
			}
			return map[string]any{"done": false, "data": frame.data, "binary": false}, 0, nil
		case <-ctx.Done():
			return map[string]any{"done": true}, 0, nil
		}
	}), nil
}

func (h *Host) nativeStorageOp(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	op, _ := h.stringArg(args, 1)
	key, _ := h.stringArg(args, 2)
	valJSON, _ := h.stringArg(args, 3)
	return h.asyncJSONPromiseForCall(callID, func(_ context.Context) (any, int, error) {
		h.storageMu.Lock()
		defer h.storageMu.Unlock()
		switch op {
		case "get":
			v, ok := h.storage[key]
			if !ok {
				return nil, 0, nil
			}
			return v, 0, nil
		case "set":
			var parsed any
			if err := json.Unmarshal([]byte(valJSON), &parsed); err != nil {
				return nil, 0, err
			}
			prev, existed := h.storage[key]
			h.storage[key] = parsed
			if err := saveStorageFile(h.statePath, h.storage); err != nil {
				if existed {
					h.storage[key] = prev
				} else {
					delete(h.storage, key)
				}
				return nil, 0, err
			}
			return true, 0, nil
		case "delete":
			prev, existed := h.storage[key]
			if !existed {
				return true, 0, nil
			}
			delete(h.storage, key)
			if err := saveStorageFile(h.statePath, h.storage); err != nil {
				h.storage[key] = prev
				return nil, 0, err
			}
			return true, 0, nil
		case "all":
			cp := make(map[string]any, len(h.storage))
			for k, v := range h.storage {
				cp[k] = v
			}
			return cp, 0, nil
		default:
			return nil, 0, fmt.Errorf("unknown storage op %q", op)
		}
	}), nil
}

func (h *Host) nativeSHA256Base64URL(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	s, err := h.stringArg(args, 0)
	if err != nil {
		return moejs.Value{}, err
	}
	sum := sha256.Sum256([]byte(s))
	return h.rt.FromGo(base64.RawURLEncoding.EncodeToString(sum[:]))
}

func (h *Host) nativeRandomHex(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	n, _ := h.intArg(args, 0)
	if n <= 0 || n > 256 {
		n = 16
	}
	buf := make([]byte, n)
	_, _ = rand.Read(buf)
	return h.rt.FromGo(hex.EncodeToString(buf))
}

func (h *Host) nativeSetStatus(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	raw, err := h.stringArg(args, 0)
	if err != nil {
		return moejs.Value{}, err
	}
	var st StatusReport
	if json.Unmarshal([]byte(raw), &st) == nil && h.opts.OnStatus != nil {
		h.opts.OnStatus(st)
	}
	return moejs.Undefined(), nil
}

func (h *Host) nativeDeliver(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	raw, err := h.stringArg(args, 1)
	if err != nil {
		return moejs.Value{}, err
	}
	var ev InboundEvent
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		return moejs.Value{}, err
	}
	return h.asyncJSONPromiseForCall(callID, func(ctx context.Context) (any, int, error) {
		if h.opts.OnDeliver == nil {
			return true, 0, nil
		}
		if err := h.opts.OnDeliver(ctx, ev); err != nil {
			return nil, 0, err
		}
		return true, 0, nil
	}), nil
}

func (h *Host) nativeDeliverApproval(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	raw, err := h.stringArg(args, 1)
	if err != nil {
		return moejs.Value{}, err
	}
	var ev ApprovalClickEvent
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		return moejs.Value{}, err
	}
	return h.asyncJSONPromiseForCall(callID, func(ctx context.Context) (any, int, error) {
		if h.opts.OnApprovalClick == nil {
			return true, 0, nil
		}
		if err := h.opts.OnApprovalClick(ctx, ev); err != nil {
			return nil, 0, err
		}
		return true, 0, nil
	}), nil
}

func (h *Host) nativeDeliverQuestion(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	raw, err := h.stringArg(args, 1)
	if err != nil {
		return moejs.Value{}, err
	}
	var ev QuestionClickEvent
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		return moejs.Value{}, err
	}
	return h.asyncJSONPromiseForCall(callID, func(ctx context.Context) (any, int, error) {
		if h.opts.OnQuestionClick == nil {
			return QuestionClickResult{}, 0, nil
		}
		res, err := h.opts.OnQuestionClick(ctx, ev)
		if err != nil {
			return nil, 0, err
		}
		return res, 0, nil
	}), nil
}

func loadStorageFile(filePath string) (map[string]any, error) {
	data, err := os.ReadFile(filePath)
	if os.IsNotExist(err) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, nil
	}
	out := map[string]any{}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func saveStorageFile(filePath string, data map[string]any) error {
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	tmp := filePath + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, filePath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}
