// Package pluginservice supervises background JavaScript service modules declared under a plugin
// manifest's top-level "service" block ("service": {"entry": "service.js"}).
//
// Each enabled plugin declaring a service runs in its own embedded moejs Host with bounded
// exponential backoff (or the module's returned {retryAfterMs}) and is torn down automatically
// when disabled, updated, reconfigured, removed, or when the Manager closes.
package pluginservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/internal/pluginjs"
	"github.com/quailyquaily/mistermorph/internal/plugins"
)

// Backoff and lifecycle parameters (package-level variables so hermetic tests can shorten delays).
var (
	InitialBackoff     = time.Second
	MaxBackoff         = 60 * time.Second
	BackoffResetAfter  = 5 * time.Minute
	MinRetryAfter      = 100 * time.Millisecond
	MaxRetryAfter      = time.Hour
	RetryAfter         = time.Minute
	ShutdownGrace      = 200 * time.Millisecond
	ServiceInitTimeout = 5 * time.Second
)

type failedService struct {
	sig        string
	files      []string
	filesStamp string
	at         time.Time
}

func (f failedService) filesMatch() bool {
	return len(f.files) == 0 || pluginjs.FilesStamp(f.files) == f.filesStamp
}

type serviceWorker struct {
	pluginName string
	entry      string
	entryPath  string
	fastSig    string
	fullSig    string
	log        *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	filesMu    sync.RWMutex
	files      []string
	filesStamp string

	hostMu sync.Mutex
	host   *pluginjs.Host
}

func (w *serviceWorker) setWatchedFiles(files []string) {
	cp := append([]string(nil), files...)
	stamp := pluginjs.FilesStamp(cp)
	w.filesMu.Lock()
	w.files = cp
	w.filesStamp = stamp
	w.filesMu.Unlock()
}

func (w *serviceWorker) filesMatch() bool {
	if w == nil {
		return false
	}
	w.filesMu.RLock()
	files := append([]string(nil), w.files...)
	stamp := w.filesStamp
	w.filesMu.RUnlock()
	return len(files) > 0 && pluginjs.FilesStamp(files) == stamp
}

func (w *serviceWorker) setHost(h *pluginjs.Host) {
	w.hostMu.Lock()
	w.host = h
	w.hostMu.Unlock()
}

func (w *serviceWorker) currentHost() *pluginjs.Host {
	w.hostMu.Lock()
	defer w.hostMu.Unlock()
	return w.host
}

func (w *serviceWorker) stop() {
	if w == nil {
		return
	}
	w.cancel()
	if h := w.currentHost(); h != nil {
		h.AbortService()
	}
	grace := ShutdownGrace
	if grace <= 0 {
		grace = 50 * time.Millisecond
	}
	select {
	case <-w.done:
		return
	case <-time.After(grace):
		if h := w.currentHost(); h != nil {
			h.Close()
		}
		<-w.done
	}
}

type serviceResult struct {
	RetryAfterMs *float64 `json:"retryAfterMs"`
}

func clampDuration(d, lo, hi time.Duration) time.Duration {
	if d < lo {
		return lo
	}
	if d > hi {
		return hi
	}
	return d
}

func (w *serviceWorker) supervise(mgr *Manager, startNewHost func(context.Context) (*pluginjs.Host, []string, error)) {
	defer close(w.done)
	backoff := InitialBackoff
	if backoff <= 0 {
		backoff = 10 * time.Millisecond
	}
	var host *pluginjs.Host
	firstAttempt := true

	for {
		if w.ctx.Err() != nil {
			if host != nil {
				host.Close()
				w.setHost(nil)
			}
			return
		}
		if host == nil {
			var watched []string
			var startErr error
			host, watched, startErr = startNewHost(w.ctx)
			if len(watched) > 0 {
				w.setWatchedFiles(watched)
			}
			if startErr != nil {
				if w.ctx.Err() != nil {
					return
				}
				if firstAttempt {
					mgr.recordInitialStartFailure(w, watched)
					w.log.Warn("plugin_service_not_started", "plugin", w.pluginName, "entry", w.entry, "error", startErr.Error())
					return
				}
				w.log.Warn("plugin_service_restart_failed", "plugin", w.pluginName, "entry", w.entry, "error", startErr.Error())
				delay := backoff
				backoff = minDuration(backoff*2, MaxBackoff)
				if !sleepContext(w.ctx, delay) {
					return
				}
				continue
			}
			firstAttempt = false
			w.setHost(host)
		}

		startedAt := time.Now()
		var res serviceResult
		runErr := host.RunService(w.ctx, &res)
		host.Close()
		w.setHost(nil)
		host = nil

		if w.ctx.Err() != nil {
			return
		}

		uptime := time.Since(startedAt)
		if uptime >= BackoffResetAfter {
			backoff = InitialBackoff
			if backoff <= 0 {
				backoff = 10 * time.Millisecond
			}
		}

		var delay time.Duration
		if runErr != nil {
			if !errors.Is(runErr, context.Canceled) {
				w.log.Warn("plugin_service_crashed", "plugin", w.pluginName, "entry", w.entry, "error", runErr.Error())
			}
			delay = backoff
			backoff = minDuration(backoff*2, MaxBackoff)
		} else if res.RetryAfterMs != nil {
			rawDelay := time.Duration(*res.RetryAfterMs * float64(time.Millisecond))
			delay = clampDuration(rawDelay, MinRetryAfter, MaxRetryAfter)
		} else {
			delay = backoff
			backoff = minDuration(backoff*2, MaxBackoff)
		}

		if !sleepContext(w.ctx, delay) {
			return
		}
	}
}

func minDuration(a, b time.Duration) time.Duration {
	if b > 0 && a > b {
		return b
	}
	return a
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		select {
		case <-ctx.Done():
			return false
		default:
			return true
		}
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// Manager supervises the background JS services of all enabled plugins in one state folder.
type Manager struct {
	stateDir string

	mu      sync.Mutex
	holders int
	workers map[string]*serviceWorker
	failed  map[string]failedService

	orchMu        sync.RWMutex
	orchestration plugins.Orchestrator
}

// SetOrchestration binds (or, with nil, unbinds) the in-process topic orchestrator behind
// host.topics for the service modules of this state folder. Running services see the change at
// their next host.topics call and are not restarted; a call made while none is bound fails.
func (m *Manager) SetOrchestration(orch plugins.Orchestrator) {
	if m == nil {
		return
	}
	m.orchMu.Lock()
	m.orchestration = orch
	m.orchMu.Unlock()
}

// ReleaseOrchestration unbinds orch when it is still the bound orchestrator, so a runtime that
// closes after its successor started does not take the successor's binding away.
func (m *Manager) ReleaseOrchestration(orch plugins.Orchestrator) {
	if m == nil || orch == nil {
		return
	}
	m.orchMu.Lock()
	if m.orchestration == orch {
		m.orchestration = nil
	}
	m.orchMu.Unlock()
}

// managerOrchestrator is the plugins.Orchestrator a service's host is started with: it hands each
// call to whatever orchestrator the Manager has at that moment.
type managerOrchestrator struct{ m *Manager }

var errNoOrchestration = errors.New("topic orchestration is unavailable in this runtime")

func (o managerOrchestrator) current() (plugins.Orchestrator, error) {
	o.m.orchMu.RLock()
	defer o.m.orchMu.RUnlock()
	if o.m.orchestration == nil {
		return nil, errNoOrchestration
	}
	return o.m.orchestration, nil
}

func (o managerOrchestrator) CreateTopic(ctx context.Context, req plugins.OrchestrationCreateRequest) (plugins.OrchestrationCreateResponse, error) {
	orch, err := o.current()
	if err != nil {
		return plugins.OrchestrationCreateResponse{}, err
	}
	return orch.CreateTopic(ctx, req)
}

func (o managerOrchestrator) SendMessage(ctx context.Context, req plugins.OrchestrationSendRequest) (plugins.OrchestrationSendResponse, error) {
	orch, err := o.current()
	if err != nil {
		return plugins.OrchestrationSendResponse{}, err
	}
	return orch.SendMessage(ctx, req)
}

func (o managerOrchestrator) Status(ctx context.Context, req plugins.OrchestrationStatusRequest) (plugins.OrchestrationStatusResponse, error) {
	orch, err := o.current()
	if err != nil {
		return plugins.OrchestrationStatusResponse{}, err
	}
	return orch.Status(ctx, req)
}

func (o managerOrchestrator) ReadMessages(ctx context.Context, req plugins.OrchestrationReadRequest) (plugins.OrchestrationReadResponse, error) {
	orch, err := o.current()
	if err != nil {
		return plugins.OrchestrationReadResponse{}, err
	}
	return orch.ReadMessages(ctx, req)
}

func (o managerOrchestrator) StopTopic(ctx context.Context, req plugins.OrchestrationStopRequest) (plugins.OrchestrationStopResponse, error) {
	orch, err := o.current()
	if err != nil {
		return plugins.OrchestrationStopResponse{}, err
	}
	return orch.StopTopic(ctx, req)
}

var (
	managersMu sync.Mutex
	managers   = map[string]*Manager{}
)

// For returns the singleton service Manager for stateDir.
func For(stateDir string) *Manager {
	managersMu.Lock()
	defer managersMu.Unlock()
	m := managers[stateDir]
	if m == nil {
		m = &Manager{
			stateDir: stateDir,
			workers:  map[string]*serviceWorker{},
			failed:   map[string]failedService{},
		}
		managers[stateDir] = m
	}
	return m
}

func (m *Manager) recordInitialStartFailure(w *serviceWorker, watched []string) {
	if m == nil || w == nil {
		return
	}
	if len(watched) == 0 && w.entryPath != "" {
		watched = []string{w.entryPath}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.workers[w.pluginName] == w {
		delete(m.workers, w.pluginName)
		m.failed[w.pluginName] = failedService{
			sig:        w.fastSig,
			files:      watched,
			filesStamp: pluginjs.FilesStamp(watched),
			at:         time.Now(),
		}
	}
}

// Acquire registers a live runtime owner for stateDir, reconciling enabled background services
// immediately when pluginsActive is true (or closing them when false). Calling the returned release
// function decrements the active owner count and closes all background services (plus onEmpty, if
// provided) once the last owner exits.
func (m *Manager) Acquire(ctx context.Context, pluginsActive bool, log *slog.Logger, onEmpty func()) func() {
	if m == nil || strings.TrimSpace(m.stateDir) == "" {
		return func() {}
	}
	m.mu.Lock()
	m.holders++
	m.mu.Unlock()

	if pluginsActive {
		m.Reconcile(ctx, log)
	} else {
		m.Close()
		if onEmpty != nil {
			onEmpty()
		}
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			if m.holders > 0 {
				m.holders--
			}
			empty := m.holders == 0
			m.mu.Unlock()
			if empty {
				m.Close()
				if onEmpty != nil {
					onEmpty()
				}
			}
		})
	}
}

// Reconcile starts, restarts, or stops managed JS background services to match the currently
// enabled plugins and their configurations under stateDir. Idempotent and cheap when unchanged.
func (m *Manager) Reconcile(ctx context.Context, log *slog.Logger) {
	if m == nil || strings.TrimSpace(m.stateDir) == "" {
		return
	}
	if log == nil {
		log = slog.Default()
	}
	var wanted []*plugins.Plugin
	wantSet := map[string]bool{}
	for _, p := range plugins.For(m.stateDir).Enabled(log) {
		if p.Service == nil {
			continue
		}
		wanted = append(wanted, p)
		wantSet[p.Name] = true
	}

	m.mu.Lock()
	var toStop []*serviceWorker
	for name, worker := range m.workers {
		if !wantSet[name] {
			toStop = append(toStop, worker)
			delete(m.workers, name)
			delete(m.failed, name)
		}
	}
	m.mu.Unlock()
	for _, worker := range toStop {
		worker.stop()
	}
	if len(wanted) == 0 {
		return
	}

	store := plugins.NewStore(m.stateDir)
	stamp := store.Stamp()

	m.mu.Lock()
	defer m.mu.Unlock()

	for _, plugin := range wanted {
		entryPath := filepath.Join(plugin.Root, filepath.FromSlash(plugin.Service.Entry))
		ownSig := plugin.Name + "|" + plugin.Root + "|" + specStamp(plugin.Service) + "|" + fileStamp(entryPath)
		fastSig := stamp + "|" + ownSig + "|" + envStamp(plugin.Config)
		if existing := m.workers[plugin.Name]; existing != nil && existing.fastSig == fastSig && existing.filesMatch() {
			continue
		}
		if f, ok := m.failed[plugin.Name]; ok && f.sig == fastSig && f.filesMatch() && time.Since(f.at) < RetryAfter {
			continue
		}
		if plugin.ConfigProblem != "" {
			if old := m.workers[plugin.Name]; old != nil {
				delete(m.workers, plugin.Name)
				old.stop()
			}
			watched := []string{entryPath}
			m.failed[plugin.Name] = failedService{sig: fastSig, files: watched, filesStamp: pluginjs.FilesStamp(watched), at: time.Now()}
			log.Warn("plugin_service_not_started", "plugin", plugin.Name, "error", "its settings do not read: "+plugin.ConfigProblem)
			continue
		}
		config, secrets, missing, cfgErr := store.ResolveRuntimeConfig(ctx, plugin)
		if cfgErr != nil || len(missing) > 0 {
			if old := m.workers[plugin.Name]; old != nil {
				delete(m.workers, plugin.Name)
				old.stop()
			}
			watched := []string{entryPath}
			m.failed[plugin.Name] = failedService{sig: fastSig, files: watched, filesStamp: pluginjs.FilesStamp(watched), at: time.Now()}
			if cfgErr != nil {
				log.Warn("plugin_service_not_started", "plugin", plugin.Name, "error", cfgErr.Error())
			} else {
				log.Warn("plugin_service_not_started", "plugin", plugin.Name, "error", "settings not set: "+strings.Join(missing, ", "))
			}
			continue
		}

		fullSig := ownSig + "|" + configHash(config, secrets)
		if existing := m.workers[plugin.Name]; existing != nil && existing.fullSig == fullSig && existing.filesMatch() {
			existing.fastSig = fastSig
			continue
		}
		if old := m.workers[plugin.Name]; old != nil {
			delete(m.workers, plugin.Name)
			old.stop()
		}

		pCopy := plugin
		entryPathCopy := entryPath
		cfgCopy := config
		secCopy := secrets
		svcLogger := log.With("plugin", pCopy.Name, "module", "service")
		startHost := func(wCtx context.Context) (*pluginjs.Host, []string, error) {
			h, err := pluginjs.Start(context.Background(), pluginjs.Options{
				Plugin:        pCopy,
				Entry:         pCopy.Service.Entry,
				RequiredHook:  "run",
				StateFile:     "service_state.json",
				Config:        cfgCopy,
				RedactSecrets: secCopy,
				Logger:        svcLogger,
				InitContext:   wCtx,
				InitTimeout:   ServiceInitTimeout,
				Orchestration: managerOrchestrator{m},
			})
			return h, pluginjs.WatchedFiles(h, err, entryPathCopy), err
		}

		workerCtx, workerCancel := context.WithCancel(context.Background())
		delete(m.failed, plugin.Name)
		worker := &serviceWorker{
			pluginName: plugin.Name,
			entry:      plugin.Service.Entry,
			entryPath:  entryPath,
			fastSig:    fastSig,
			fullSig:    fullSig,
			log:        log,
			ctx:        workerCtx,
			cancel:     workerCancel,
			done:       make(chan struct{}),
		}
		worker.setWatchedFiles([]string{entryPath})
		m.workers[plugin.Name] = worker
		go worker.supervise(m, startHost)
		log.Info("plugin_service_started", "plugin", plugin.Name, "entry", plugin.Service.Entry)
	}
}

// Running reports the names of plugins whose background service worker is currently active.
func (m *Manager) Running() []string {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.workers))
	for name := range m.workers {
		out = append(out, name)
	}
	return out
}

// Close stops all running background service workers for stateDir and waits for teardown.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	toStop := make([]*serviceWorker, 0, len(m.workers))
	for name, worker := range m.workers {
		toStop = append(toStop, worker)
		delete(m.workers, name)
	}
	m.failed = map[string]failedService{}
	m.mu.Unlock()
	for _, worker := range toStop {
		worker.stop()
	}
}

func specStamp(spec *plugins.ServiceSpec) string {
	data, _ := json.Marshal(spec)
	return string(data)
}

func fileStamp(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "-"
	}
	return fmt.Sprintf("%d/%d", info.ModTime().UnixNano(), info.Size())
}

func envStamp(fields []plugins.ConfigField) string {
	if len(fields) == 0 {
		return ""
	}
	var b strings.Builder
	for _, f := range fields {
		if f.Env != "" {
			b.WriteString(f.Env)
			b.WriteByte('=')
			b.WriteString(os.Getenv(f.Env))
			b.WriteByte(';')
		}
	}
	return b.String()
}

func configHash(config map[string]any, secrets []string) string {
	data, _ := json.Marshal(struct {
		Config  map[string]any
		Secrets []string
	}{config, secrets})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}
