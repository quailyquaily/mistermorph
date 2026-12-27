// Package pluginjs runs a plugin's ES module in the embedded moejs (QuickJS) runtime and gives it
// the host object its exported functions are called with: a channel plugin's channel.js, or a
// memory plugin's module.
package pluginjs

import (
	"bytes"
	"context"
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

	"github.com/MoeForge/moejs"
	"github.com/gorilla/websocket"
	"github.com/quailyquaily/mistermorph/internal/filecache"
	"github.com/quailyquaily/mistermorph/internal/plugins"
)

const (
	maxFetchResponseBytes = 8 << 20
	defaultHTTPTimeout    = 45 * time.Second
)

const channelPreludeSource = `
(function() {
  const N = globalThis.__morphNative;
  delete globalThis.__morphNative;

  function formatItem(v) {
    if (typeof v === "string") return v;
    try { return JSON.stringify(v); } catch (_) { return String(v); }
  }
  globalThis.console = Object.freeze({
    log: (...a) => N.log("info", a.map(formatItem).join(" ")),
    info: (...a) => N.log("info", a.map(formatItem).join(" ")),
    warn: (...a) => N.log("warn", a.map(formatItem).join(" ")),
    error: (...a) => N.log("error", a.map(formatItem).join(" ")),
  });

  let nextTimerId = 1;
  const activeTimers = new Map();
  globalThis.setTimeout = (fn, ms = 0, ...args) => {
    const id = nextTimerId++;
    const state = { cancelled: false };
    activeTimers.set(id, state);
    N.sleep(id, Math.max(0, Number(ms) || 0)).then(() => {
      activeTimers.delete(id);
      if (!state.cancelled && typeof fn === "function") fn(...args);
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
    const id = nextTimerId++;
    const state = { cancelled: false, sleepId: 0 };
    activeTimers.set(id, state);
    const delay = Math.max(10, Number(ms) || 10);
    const tick = () => {
      if (state.cancelled) return;
      const sid = nextTimerId++;
      state.sleepId = sid;
      N.sleep(sid, delay).then(() => {
        if (state.cancelled) return;
        try { if (typeof fn === "function") fn(...args); } catch (e) { console.error("interval error:", e && e.stack ? e.stack : e); }
        tick();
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

  const host = Object.freeze({
    config: configObj,
    channel: channelMeta,
    sleep: (ms) => {
      const id = nextTimerId++;
      return N.sleep(id, Math.max(0, Number(ms) || 0));
    },
    fetch: async (url, init = {}) => {
      const res = await unwrap(N.fetch(JSON.stringify({ url: String(url), ...init })));
      res.json = () => JSON.parse(res.text);
      return res;
    },
    downloadToCache: (url, init = {}) => unwrap(N.downloadToCache(JSON.stringify({ url: String(url), ...init }))),
    uploadMultipart: async (url, init = {}) => {
      const res = await unwrap(N.uploadMultipart(JSON.stringify({ url: String(url), ...init })));
      res.json = () => JSON.parse(res.text);
      return res;
    },
    openWebSocket: async (url, init = {}) => {
      const { id } = await unwrap(N.wsConnect(JSON.stringify({ url: String(url), ...init })));
      return Object.freeze({
        send: (data) => unwrap(N.wsSend(id, typeof data === "string" ? data : JSON.stringify(data))),
        close: (code = 1000, reason = "") => unwrap(N.wsClose(id, Number(code) || 1000, String(reason || ""))),
        nextFrame: () => unwrap(N.wsNext(id)),
        [Symbol.asyncIterator]() {
          return {
            async next() {
              const frame = await unwrap(N.wsNext(id));
              if (frame.done) return { value: undefined, done: true };
              return { value: frame.data, done: false };
            },
            async return() {
              await unwrap(N.wsClose(id, 1000, ""));
              return { value: undefined, done: true };
            },
          };
        },
      });
    },
    storage: Object.freeze({
      get: (key) => unwrap(N.storageOp("get", String(key), "null")),
      set: (key, value) => unwrap(N.storageOp("set", String(key), JSON.stringify(value === undefined ? null : value))),
      delete: (key) => unwrap(N.storageOp("delete", String(key), "null")),
      all: () => unwrap(N.storageOp("all", "", "null")),
    }),
    crypto: Object.freeze({
      sha256Base64URL: (text) => N.sha256Base64URL(String(text)),
      randomHex: (bytes = 16) => N.randomHex(Number(bytes) || 16),
    }),
    topics: Object.freeze({
      create: (req) => unwrap(N.topicsOp("create", JSON.stringify(req || {}))),
      send: (req) => unwrap(N.topicsOp("send", JSON.stringify(req || {}))),
      status: (arg) => unwrap(N.topicsOp("status", JSON.stringify(Array.isArray(arg) ? { sessions: arg } : (arg || {})))),
      read: (arg, limit) => unwrap(N.topicsOp("read", JSON.stringify(typeof arg === "string" ? (limit === undefined ? { session_id: arg } : { session_id: arg, limit: Number(limit) }) : (arg || {})))),
      stop: (arg) => unwrap(N.topicsOp("stop", JSON.stringify(typeof arg === "string" ? { session_id: arg } : (arg || {})))),
    }),
    setStatus: (status) => { N.setStatus(JSON.stringify(status || {})); },
    deliver: (event) => unwrap(N.deliver(JSON.stringify(event || {}))),
    deliverApproval: (event) => unwrap(N.deliverApproval(JSON.stringify(event || {}))),
  });

  globalThis.__morphChannelHost = host;
})();
`

type callOutcome struct {
	raw []byte
	err error
}

type pendingHookCall struct {
	name    string
	promise moejs.Value
	reply   chan callOutcome
}

type wsSession struct {
	conn      *websocket.Conn
	writeMu   sync.Mutex
	frames    chan wsFrame
	closeOnce sync.Once
}

type wsFrame struct {
	data   string
	closed bool
	err    error
}

func (w *wsSession) close(code int, reason string) {
	w.closeOnce.Do(func() {
		w.writeMu.Lock()
		_ = w.conn.SetWriteDeadline(time.Now().Add(time.Second))
		_ = w.conn.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(code, reason),
			time.Now().Add(time.Second),
		)
		w.writeMu.Unlock()
		_ = w.conn.Close()
	})
}

// Options start a Host. With the plugin's channel declaration alone, the module is its channel
// entry and must export run(host). Entry names another module of the plugin to run in its place.
type Options struct {
	Plugin *plugins.Plugin
	// Entry is the module to run, relative to the plugin's folder; empty: the channel's entry.
	Entry string
	// RequiredHook is a function the module must export; empty: "run" for a channel, none otherwise.
	RequiredHook string
	// StateFile is the file in the plugin's data folder that host.storage keeps; empty:
	// "channel_state.json".
	StateFile       string
	Config          map[string]any
	RedactSecrets   []string
	FileCacheDir    string
	HTTPClient      *http.Client
	WSDialer        *websocket.Dialer
	Logger          *slog.Logger
	OnDeliver       func(context.Context, InboundEvent) error
	OnApprovalClick func(context.Context, ApprovalClickEvent) error
	OnStatus        func(StatusReport)
	// Orchestration provides in-process access to the host topic orchestration API for plugins
	// declaring "capabilities": ["orchestration"]. OrchestrationFunc is an alternative raw callback.
	Orchestration     plugins.Orchestrator
	OrchestrationFunc OrchestrationFunc
}

// OrchestrationFunc handles a host.topics operation ("create", "send", "status", "read", "stop")
// given the JSON-encoded request payload and returns the response value, optional HTTP status, and error.
type OrchestrationFunc func(ctx context.Context, op string, payload json.RawMessage) (any, int, error)

// Host runs a single-threaded moejs Runtime actor for one module of a plugin.
type Host struct {
	opts Options
	// spec is the plugin's channel declaration, nil for a module that is not a channel's: the
	// channel's own host functions (media, delivery) then fail when called.
	spec       *plugins.ChannelSpec
	entry      string
	required   string
	logger     *slog.Logger
	httpClient *http.Client
	wsDialer   *websocket.Dialer
	statePath  string
	redactor   *strings.Replacer

	storageMu sync.Mutex
	storage   map[string]any

	timersMu sync.Mutex
	timers   map[int]*time.Timer

	wsMu   sync.Mutex
	nextWS atomic.Int64
	conns  map[int64]*wsSession

	ctx     context.Context
	cancel  context.CancelFunc
	jobs    chan func()
	done    chan struct{}
	readyCh chan error

	// Owned exclusively by the VM loop goroutine:
	rt           *moejs.Runtime
	mod          *moejs.Module
	hostVal      moejs.Value
	nextCallID   uint64
	pendingCalls map[uint64]*pendingHookCall
	hookCache    map[string]*resolvedHook
}

type resolvedHook struct {
	found bool
	hook  moejs.Hook
}

func Start(parent context.Context, opts Options) (*Host, error) {
	if opts.Plugin == nil {
		return nil, errors.New("no plugin")
	}
	entry, required, spec := strings.TrimSpace(opts.Entry), strings.TrimSpace(opts.RequiredHook), opts.Plugin.Channel
	if entry == "" {
		if spec == nil {
			return nil, errors.New("plugin has no channel specification")
		}
		entry = spec.Entry
		if required == "" {
			required = "run"
		}
	} else {
		spec = nil
	}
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
	dataDir := strings.TrimSpace(opts.Plugin.DataDir)
	if dataDir == "" {
		dataDir = filepath.Join(os.TempDir(), "morph-plugin-data-"+opts.Plugin.Name)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create plugin data dir: %w", err)
	}
	statePath := filepath.Join(dataDir, stateFile)
	initialStorage, err := loadStorageFile(statePath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", statePath, err)
	}

	ctx, cancel := context.WithCancel(parent)
	h := &Host{
		opts:         opts,
		spec:         spec,
		entry:        entry,
		required:     required,
		logger:       logger,
		httpClient:   httpClient,
		wsDialer:     wsDialer,
		statePath:    statePath,
		redactor:     buildSecretRedactor(opts.RedactSecrets),
		storage:      initialStorage,
		timers:       map[int]*time.Timer{},
		conns:        map[int64]*wsSession{},
		ctx:          ctx,
		cancel:       cancel,
		jobs:         make(chan func(), 256),
		done:         make(chan struct{}),
		readyCh:      make(chan error, 1),
		pendingCalls: map[uint64]*pendingHookCall{},
		hookCache:    map[string]*resolvedHook{},
	}
	go h.loop()
	if err := <-h.readyCh; err != nil {
		h.Close()
		return nil, err
	}
	return h, nil
}

func (h *Host) Close() {
	h.cancel()
	if h.rt != nil {
		h.rt.Interrupt(context.Canceled)
	}
	h.closeAllTimersAndSockets()
	<-h.done
}

func (h *Host) closeAllTimersAndSockets() {
	h.timersMu.Lock()
	for id, t := range h.timers {
		t.Stop()
		delete(h.timers, id)
	}
	h.timersMu.Unlock()

	h.wsMu.Lock()
	sessions := make([]*wsSession, 0, len(h.conns))
	for id, ws := range h.conns {
		sessions = append(sessions, ws)
		delete(h.conns, id)
	}
	h.wsMu.Unlock()
	for _, ws := range sessions {
		ws.close(websocket.CloseGoingAway, "shutdown")
	}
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
	mod, err := compileAndLinkChannelModule(h.opts.Plugin.Root, h.entry)
	if err != nil {
		return err
	}
	preludeScript, err := moejs.CompileScript("channel_prelude.js", channelPreludeSource)
	if err != nil {
		return fmt.Errorf("compile channel prelude: %w", err)
	}

	rt := moejs.NewRuntime(moejs.Options{DisableDynamicCode: true})
	h.rt = rt
	h.mod = mod

	configBytes, err := json.Marshal(nonNilMap(h.opts.Config))
	if err != nil {
		return err
	}
	channelMeta := map[string]any{}
	if h.spec != nil {
		channelMeta = map[string]any{
			"id":            h.spec.ID,
			"title":         h.spec.Title,
			"maxTextLength": h.spec.MaxTextLength,
			"maxFileBytes":  h.spec.MaxFileBytes,
			"capabilities":  h.spec.Capabilities,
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
		"log":             rt.Function("log", 2, h.nativeLog),
		"sleep":           rt.Function("sleep", 2, h.nativeSleep),
		"cancelSleep":     rt.Function("cancelSleep", 1, h.nativeCancelSleep),
		"fetch":           rt.Function("fetch", 1, h.nativeFetch),
		"downloadToCache": rt.Function("downloadToCache", 1, h.nativeDownloadToCache),
		"uploadMultipart": rt.Function("uploadMultipart", 1, h.nativeUploadMultipart),
		"wsConnect":       rt.Function("wsConnect", 1, h.nativeWSConnect),
		"wsSend":          rt.Function("wsSend", 2, h.nativeWSSend),
		"wsClose":         rt.Function("wsClose", 3, h.nativeWSClose),
		"wsNext":          rt.Function("wsNext", 1, h.nativeWSNext),
		"storageOp":       rt.Function("storageOp", 3, h.nativeStorageOp),
		"sha256Base64URL": rt.Function("sha256Base64URL", 1, h.nativeSHA256Base64URL),
		"randomHex":       rt.Function("randomHex", 1, h.nativeRandomHex),
		"topicsOp":        rt.Function("topicsOp", 2, h.nativeTopicsOp),
		"setStatus":       rt.Function("setStatus", 1, h.nativeSetStatus),
		"deliver":         rt.Function("deliver", 1, h.nativeDeliver),
		"deliverApproval": rt.Function("deliverApproval", 1, h.nativeDeliverApproval),
	}
	if err := rt.SetGlobal("__morphNative", native); err != nil {
		return err
	}
	if _, err := rt.RunScript(preludeScript); err != nil {
		return fmt.Errorf("init prelude: %w", h.formatJSError(err))
	}
	globalObj, err := rt.FromGo(nil)
	_ = globalObj
	hostScript, err := moejs.CompileScript("get_host.js", "const __h = globalThis.__morphChannelHost; delete globalThis.__morphChannelHost; __h;")
	if err != nil {
		return err
	}
	hostVal, err := rt.RunScript(hostScript)
	if err != nil {
		return err
	}
	h.hostVal = hostVal

	if err := rt.Load(mod); err != nil {
		return fmt.Errorf("load %s: %w", h.entry, h.formatJSError(err))
	}
	if h.required != "" && !h.hasHookOnVM(h.required) {
		return fmt.Errorf("%s must export a %s(host) function", h.entry, h.required)
	}
	return nil
}

func compileAndLinkChannelModule(root, entryRel string) (*moejs.Module, error) {
	compiled := map[string]*moejs.Module{}
	compileRel := func(rel string) (*moejs.Module, error) {
		clean := path.Clean(strings.TrimPrefix(rel, "/"))
		if m, ok := compiled[clean]; ok {
			return m, nil
		}
		abs := filepath.Join(root, filepath.FromSlash(clean))
		cleanRoot := filepath.Clean(root)
		if abs != cleanRoot && !strings.HasPrefix(abs, cleanRoot+string(filepath.Separator)) {
			return nil, fmt.Errorf("module %q escapes plugin root", rel)
		}
		src, err := os.ReadFile(abs)
		if err != nil {
			return nil, err
		}
		if len(src) > 1<<20 {
			return nil, fmt.Errorf("module %q exceeds 1 MiB", clean)
		}
		m, err := moejs.Compile(clean, string(src))
		if err != nil {
			return nil, err
		}
		compiled[clean] = m
		return m, nil
	}
	entry, err := compileRel(entryRel)
	if err != nil {
		return nil, err
	}
	if len(entry.Requests()) == 0 {
		return entry, nil
	}
	return moejs.Link(entry, func(referrer moejs.Referrer, specifier string) (*moejs.Module, error) {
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

// CallHook invokes an exported hook(host, arg) on the JS VM and unmarshals its JSON result into out.
func (h *Host) CallHook(ctx context.Context, name string, arg any, out any) error {
	var argJSON []byte
	if arg != nil {
		var err error
		argJSON, err = json.Marshal(arg)
		if err != nil {
			return err
		}
	}
	reply := make(chan callOutcome, 1)
	ok := h.enqueue(func() {
		hook, found := h.lookupHookOnVM(name)
		if !found {
			reply <- callOutcome{err: fmt.Errorf("%s does not implement %s", h.entry, name)}
			return
		}
		args := []moejs.Value{h.hostVal}
		if len(argJSON) > 0 {
			parsed, err := h.rt.ParseJSON(argJSON)
			if err != nil {
				reply <- callOutcome{err: err}
				return
			}
			args = append(args, parsed)
		}
		res, err := h.rt.Call(hook, args...)
		if err != nil {
			reply <- callOutcome{err: h.formatJSError(err)}
			return
		}
		state, val, isPromise := moejs.PromiseResult(res)
		if !isPromise {
			raw, mErr := h.rt.AppendJSON(nil, res)
			reply <- callOutcome{raw: raw, err: mErr}
			return
		}
		switch state {
		case moejs.PromiseFulfilled:
			raw, mErr := h.rt.AppendJSON(nil, val)
			reply <- callOutcome{raw: raw, err: mErr}
		case moejs.PromiseRejected:
			reply <- callOutcome{err: errors.New(h.describeValueOnVM(val))}
		default:
			h.nextCallID++
			h.pendingCalls[h.nextCallID] = &pendingHookCall{
				name:    name,
				promise: res,
				reply:   reply,
			}
		}
	})
	if !ok {
		return h.ctx.Err()
	}

	select {
	case outcome := <-reply:
		if outcome.err != nil {
			return outcome.err
		}
		if out != nil && len(outcome.raw) > 0 && string(outcome.raw) != "null" {
			return json.Unmarshal(outcome.raw, out)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-h.done:
		return h.ctx.Err()
	}
}

func (h *Host) drainPendingCalls() {
	for id, call := range h.pendingCalls {
		state, val, _ := moejs.PromiseResult(call.promise)
		switch state {
		case moejs.PromiseFulfilled:
			delete(h.pendingCalls, id)
			raw, err := h.rt.AppendJSON(nil, val)
			call.reply <- callOutcome{raw: raw, err: err}
		case moejs.PromiseRejected:
			delete(h.pendingCalls, id)
			call.reply <- callOutcome{err: errors.New(h.describeValueOnVM(val))}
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

func (h *Host) redact(s string) string {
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
		if trace := strings.TrimSpace(h.rt.StackTrace(exc)); trace != "" {
			return errors.New(h.redact(trace))
		}
	}
	return errors.New(h.redact(err.Error()))
}

func (h *Host) describeValueOnVM(v moejs.Value) string {
	if msgVal, err := h.rt.Get(v, "stack"); err == nil {
		if s, ok := h.valueToStringOnVM(msgVal); ok && strings.TrimSpace(s) != "" {
			return h.redact(strings.TrimSpace(s))
		}
	}
	if msgVal, err := h.rt.Get(v, "message"); err == nil {
		if s, ok := h.valueToStringOnVM(msgVal); ok && strings.TrimSpace(s) != "" {
			return h.redact(strings.TrimSpace(s))
		}
	}
	if s, ok := h.valueToStringOnVM(v); ok && strings.TrimSpace(s) != "" {
		return h.redact(strings.TrimSpace(s))
	}
	raw, _ := h.rt.AppendJSON(nil, v)
	return h.redact(string(raw))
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

type httpStatusErr interface {
	HTTPStatus() int
}

type codedHostErr interface {
	ErrorCode() string
}

func (h *Host) asyncJSONPromise(work func(ctx context.Context) (any, int, error)) moejs.Value {
	p, resolve, _ := h.rt.NewPromise()
	go func() {
		val, status, err := work(h.ctx)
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
			envelope = map[string]any{"ok": false, "error": h.redact(errText)}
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
			strVal, convErr := h.rt.FromGo(string(raw))
			if convErr == nil {
				_ = resolve(strVal)
			}
		})
	}()
	return p
}

func (h *Host) nativeTopicsOp(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	op, err := h.stringArg(args, 0)
	if err != nil {
		return moejs.Value{}, err
	}
	raw, err := h.stringArg(args, 1)
	if err != nil {
		return moejs.Value{}, err
	}
	return h.asyncJSONPromise(func(ctx context.Context) (any, int, error) {
		if h.opts.Plugin == nil || !h.opts.Plugin.HasCapability(plugins.CapabilityOrchestration) {
			name := ""
			if h.opts.Plugin != nil {
				name = h.opts.Plugin.Name
			}
			msg := fmt.Sprintf("plugin %q does not declare the %q capability", name, plugins.CapabilityOrchestration)
			capErr := plugins.NewCapabilityNotDeclaredError(msg)
			return nil, capErr.HTTPStatus(), capErr
		}
		if stateDir := strings.TrimSpace(h.opts.Plugin.StateDir); stateDir != "" {
			if _, checkErr := plugins.CheckOrchestrationCapability(stateDir, "", h.opts.Plugin.Name); checkErr != nil {
				return nil, http.StatusForbidden, checkErr
			}
		}
		if h.opts.Orchestration != nil {
			return invokePluginOrchestrator(ctx, h.opts.Orchestration, h.opts.Plugin.Name, op, []byte(raw))
		}
		if h.opts.OrchestrationFunc != nil {
			patched, patchErr := injectOrchestrationPluginName([]byte(raw), h.opts.Plugin.Name)
			if patchErr != nil {
				return nil, http.StatusBadRequest, patchErr
			}
			return h.opts.OrchestrationFunc(ctx, op, patched)
		}
		return nil, http.StatusServiceUnavailable, errors.New("topic orchestration is unavailable in this runtime")
	}), nil
}

func injectOrchestrationPluginName(raw []byte, pluginName string) (json.RawMessage, error) {
	var m map[string]any
	if len(bytes.TrimSpace(raw)) == 0 {
		m = map[string]any{}
	} else if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("invalid request object: %w", err)
	}
	if m == nil {
		m = map[string]any{}
	}
	m["plugin"] = pluginName
	out, err := json.Marshal(m)
	return json.RawMessage(out), err
}

func invokePluginOrchestrator(ctx context.Context, orch plugins.Orchestrator, pluginName, op string, raw []byte) (any, int, error) {
	switch strings.TrimSpace(op) {
	case "create":
		var req plugins.OrchestrationCreateRequest
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, http.StatusBadRequest, err
			}
		}
		req.Plugin = pluginName
		res, err := orch.CreateTopic(ctx, req)
		return res, 0, err
	case "send":
		var req plugins.OrchestrationSendRequest
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, http.StatusBadRequest, err
			}
		}
		req.Plugin = pluginName
		res, err := orch.SendMessage(ctx, req)
		return res, 0, err
	case "status":
		var req plugins.OrchestrationStatusRequest
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, http.StatusBadRequest, err
			}
		}
		req.Plugin = pluginName
		res, err := orch.Status(ctx, req)
		return res, 0, err
	case "read":
		var req plugins.OrchestrationReadRequest
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, http.StatusBadRequest, err
			}
		}
		req.Plugin = pluginName
		res, err := orch.ReadMessages(ctx, req)
		return res, 0, err
	case "stop":
		var req plugins.OrchestrationStopRequest
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, http.StatusBadRequest, err
			}
		}
		req.Plugin = pluginName
		res, err := orch.StopTopic(ctx, req)
		return res, 0, err
	default:
		return nil, http.StatusBadRequest, fmt.Errorf("unknown topics operation %q", op)
	}
}

func (h *Host) nativeLog(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	level, _ := h.stringArg(args, 0)
	msg, _ := h.stringArg(args, 1)
	msg = h.redact(msg)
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
	id, _ := h.intArg(args, 0)
	ms, _ := h.intArg(args, 1)
	if ms < 0 {
		ms = 0
	}
	p, resolve, _ := h.rt.NewPromise()
	h.timersMu.Lock()
	t := time.AfterFunc(time.Duration(ms)*time.Millisecond, func() {
		h.timersMu.Lock()
		delete(h.timers, id)
		h.timersMu.Unlock()
		h.enqueue(func() {
			_ = resolve(moejs.Undefined())
		})
	})
	if id > 0 {
		h.timers[id] = t
	}
	h.timersMu.Unlock()
	return p, nil
}

func (h *Host) nativeCancelSleep(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	id, _ := h.intArg(args, 0)
	if id > 0 {
		h.timersMu.Lock()
		if t := h.timers[id]; t != nil {
			t.Stop()
			delete(h.timers, id)
		}
		h.timersMu.Unlock()
	}
	return moejs.Undefined(), nil
}

func (h *Host) nativeFetch(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	raw, err := h.stringArg(args, 0)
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
	return h.asyncJSONPromise(func(ctx context.Context) (any, int, error) {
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
	raw, err := h.stringArg(args, 0)
	if err != nil {
		return moejs.Value{}, err
	}
	var spec struct {
		URL      string            `json:"url"`
		Headers  map[string]string `json:"headers"`
		FileName string            `json:"fileName"`
		MaxBytes int64             `json:"maxBytes"`
	}
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return moejs.Value{}, err
	}
	return h.asyncJSONPromise(func(ctx context.Context) (any, int, error) {
		cacheRoot := strings.TrimSpace(h.opts.FileCacheDir)
		if cacheRoot == "" {
			return nil, 0, errors.New("file_cache_dir is not configured")
		}
		dir := filepath.Join(cacheRoot, h.spec.ID)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, 0, err
		}
		maxBytes := spec.MaxBytes
		if maxBytes <= 0 || maxBytes > h.spec.MaxFileBytes {
			maxBytes = h.spec.MaxFileBytes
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
		written, copyErr := io.Copy(f, io.LimitReader(resp.Body, maxBytes+1))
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
		mimeType := strings.TrimSpace(resp.Header.Get("Content-Type"))
		if mediaType, _, parseErr := mime.ParseMediaType(mimeType); parseErr == nil {
			mimeType = mediaType
		}
		return DownloadedMedia{
			Path:     targetPath,
			FileName: fileName,
			MIMEType: mimeType,
			Size:     written,
		}, resp.StatusCode, nil
	}), nil
}

func (h *Host) nativeUploadMultipart(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	raw, err := h.stringArg(args, 0)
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
	return h.asyncJSONPromise(func(ctx context.Context) (any, int, error) {
		cacheRoot := strings.TrimSpace(h.opts.FileCacheDir)
		if cacheRoot == "" {
			return nil, 0, errors.New("file_cache_dir is not configured")
		}
		resolvedPath, err := filecache.ResolveFile(cacheRoot, strings.TrimSpace(spec.FilePath), h.spec.MaxFileBytes)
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

func (h *Host) nativeWSConnect(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	raw, err := h.stringArg(args, 0)
	if err != nil {
		return moejs.Value{}, err
	}
	var spec struct {
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
	}
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return moejs.Value{}, err
	}
	return h.asyncJSONPromise(func(ctx context.Context) (any, int, error) {
		hdr := http.Header{}
		for k, v := range spec.Headers {
			hdr.Set(k, v)
		}
		dialCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		conn, resp, err := h.wsDialer.DialContext(dialCtx, spec.URL, hdr)
		cancel()
		if err != nil {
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
		}
		h.wsMu.Lock()
		h.conns[id] = sess
		h.wsMu.Unlock()

		go func() {
			defer func() {
				h.wsMu.Lock()
				delete(h.conns, id)
				h.wsMu.Unlock()
				close(sess.frames)
			}()
			for {
				_, msg, readErr := conn.ReadMessage()
				if readErr != nil {
					if websocket.IsCloseError(readErr, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
						sess.frames <- wsFrame{closed: true}
					} else {
						sess.frames <- wsFrame{closed: true, err: readErr}
					}
					return
				}
				select {
				case sess.frames <- wsFrame{data: string(msg)}:
				case <-h.ctx.Done():
					return
				}
			}
		}()
		return map[string]any{"id": id}, http.StatusSwitchingProtocols, nil
	}), nil
}

func (h *Host) nativeWSSend(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	idInt, err := h.intArg(args, 0)
	if err != nil {
		return moejs.Value{}, err
	}
	payload, err := h.stringArg(args, 1)
	if err != nil {
		return moejs.Value{}, err
	}
	id := int64(idInt)
	return h.asyncJSONPromise(func(_ context.Context) (any, int, error) {
		h.wsMu.Lock()
		sess := h.conns[id]
		h.wsMu.Unlock()
		if sess == nil {
			return nil, 0, errors.New("websocket is closed")
		}
		sess.writeMu.Lock()
		_ = sess.conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
		wErr := sess.conn.WriteMessage(websocket.TextMessage, []byte(payload))
		sess.writeMu.Unlock()
		return true, 0, wErr
	}), nil
}

func (h *Host) nativeWSClose(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	idInt, _ := h.intArg(args, 0)
	code, _ := h.intArg(args, 1)
	reason, _ := h.stringArg(args, 2)
	id := int64(idInt)
	return h.asyncJSONPromise(func(_ context.Context) (any, int, error) {
		h.wsMu.Lock()
		sess := h.conns[id]
		delete(h.conns, id)
		h.wsMu.Unlock()
		if sess != nil {
			sess.close(code, reason)
		}
		return true, 0, nil
	}), nil
}

func (h *Host) nativeWSNext(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	idInt, err := h.intArg(args, 0)
	if err != nil {
		return moejs.Value{}, err
	}
	id := int64(idInt)
	return h.asyncJSONPromise(func(ctx context.Context) (any, int, error) {
		h.wsMu.Lock()
		sess := h.conns[id]
		h.wsMu.Unlock()
		if sess == nil {
			return map[string]any{"done": true}, 0, nil
		}
		select {
		case frame, ok := <-sess.frames:
			if !ok || frame.closed {
				if frame.err != nil && ctx.Err() == nil {
					return nil, 0, frame.err
				}
				return map[string]any{"done": true}, 0, nil
			}
			return map[string]any{"done": false, "data": frame.data}, 0, nil
		case <-ctx.Done():
			return map[string]any{"done": true}, 0, nil
		}
	}), nil
}

func (h *Host) nativeStorageOp(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	op, _ := h.stringArg(args, 0)
	key, _ := h.stringArg(args, 1)
	valJSON, _ := h.stringArg(args, 2)
	return h.asyncJSONPromise(func(_ context.Context) (any, int, error) {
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
	raw, err := h.stringArg(args, 0)
	if err != nil {
		return moejs.Value{}, err
	}
	var ev InboundEvent
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		return moejs.Value{}, err
	}
	return h.asyncJSONPromise(func(ctx context.Context) (any, int, error) {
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
	raw, err := h.stringArg(args, 0)
	if err != nil {
		return moejs.Value{}, err
	}
	var ev ApprovalClickEvent
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		return moejs.Value{}, err
	}
	return h.asyncJSONPromise(func(ctx context.Context) (any, int, error) {
		if h.opts.OnApprovalClick == nil {
			return true, 0, nil
		}
		if err := h.opts.OnApprovalClick(ctx, ev); err != nil {
			return nil, 0, err
		}
		return true, 0, nil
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
