// Package pluginreader runs enabled plugin web-reader modules (`"reader": { "entry": "reader.js" }`)
// for url_fetch and optional keyed web-search provider hooks (`webSearch(host, req)`) for web_search.
package pluginreader

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/internal/pluginjs"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/tools/builtin"
)

const callTimeout = 15 * time.Second

type cachedHost struct {
	stamp string
	host  *pluginjs.Host
}

// Manager caches moejs reader and search-extension hosts for one stateDir.
type Manager struct {
	stateDir string

	mu    sync.Mutex
	hosts map[string]*cachedHost
}

var (
	managersMu sync.Mutex
	managers   = map[string]*Manager{}
)

// For returns the process-wide Manager for stateDir, or nil when stateDir is empty.
func For(stateDir string) *Manager {
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return nil
	}
	if abs, err := filepath.Abs(stateDir); err == nil {
		stateDir = abs
	}
	managersMu.Lock()
	defer managersMu.Unlock()
	if m, ok := managers[stateDir]; ok {
		return m
	}
	m := &Manager{
		stateDir: stateDir,
		hosts:    map[string]*cachedHost{},
	}
	managers[stateDir] = m
	return m
}

// Close tears down all cached JS hosts for this stateDir so reconfigured or toggled plugins reload cleanly.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	old := m.hosts
	m.hosts = map[string]*cachedHost{}
	m.mu.Unlock()
	for _, entry := range old {
		if entry != nil && entry.host != nil {
			entry.host.Close()
		}
	}
}

func configStamp(entryPath string, values map[string]any, secrets []string) string {
	h := sha256.New()
	if info, err := os.Stat(entryPath); err == nil {
		fmt.Fprintf(h, "%d:%d\n", info.Size(), info.ModTime().UnixNano())
	}
	raw, _ := json.Marshal(values)
	h.Write(raw)
	sorted := append([]string(nil), secrets...)
	sort.Strings(sorted)
	for _, s := range sorted {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (m *Manager) hostFor(ctx context.Context, key string, p *plugins.Plugin, entry string, values map[string]any, secrets []string, httpClient *http.Client) (*pluginjs.Host, error) {
	entryAbs := filepath.Join(p.Root, filepath.FromSlash(entry))
	stamp := configStamp(entryAbs, values, secrets)
	if httpClient != nil {
		stamp += fmt.Sprintf(":%p", httpClient)
	}

	m.mu.Lock()
	if existing, ok := m.hosts[key]; ok && existing.stamp == stamp && existing.host != nil {
		h := existing.host
		m.mu.Unlock()
		return h, nil
	}
	var stale *pluginjs.Host
	if existing, ok := m.hosts[key]; ok {
		stale = existing.host
		delete(m.hosts, key)
	}
	m.mu.Unlock()
	if stale != nil {
		stale.Close()
	}

	initCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	h, err := pluginjs.Start(context.Background(), pluginjs.Options{
		Plugin:        p,
		Entry:         entry,
		StateFile:     "reader_state.json",
		Config:        values,
		RedactSecrets: secrets,
		HTTPClient:    httpClient,
		InitContext:   initCtx,
	})
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	if prev, ok := m.hosts[key]; ok && prev.host != nil {
		m.mu.Unlock()
		h.Close()
		return prev.host, nil
	}
	m.hosts[key] = &cachedHost{stamp: stamp, host: h}
	m.mu.Unlock()
	return h, nil
}

func (m *Manager) enabledReaderPlugins() (*plugins.Store, []*plugins.Plugin) {
	if m == nil || m.stateDir == "" {
		return nil, nil
	}
	store := plugins.NewStore(m.stateDir)
	records, err := store.List()
	if err != nil {
		return store, nil
	}
	var list []*plugins.Plugin
	for _, rec := range records {
		if !rec.Enabled {
			continue
		}
		p, loadErr := store.Load(rec)
		if loadErr != nil || p.Reader == nil || p.ReaderProblem != "" {
			continue
		}
		list = append(list, p)
	}
	return store, list
}

// PrepareFetch consults enabled reader plugins in order until one returns a User-Agent override or reader candidate URLs.
func (m *Manager) PrepareFetch(ctx context.Context, req builtin.URLFetchPrepRequest) (builtin.URLFetchPrep, error) {
	store, list := m.enabledReaderPlugins()
	if len(list) == 0 {
		return builtin.URLFetchPrep{}, nil
	}
	var merged builtin.URLFetchPrep
	for _, p := range list {
		values, secrets, missing, cfgErr := store.ResolveRuntimeConfig(ctx, p)
		if cfgErr != nil || len(missing) > 0 {
			continue
		}
		h, err := m.hostFor(ctx, "reader:"+p.Name, p, p.Reader.Entry, values, secrets, nil)
		if err != nil || !h.HasHook(ctx, "prepareFetch") {
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, callTimeout)
		raw, callErr := h.CallHookRaw(callCtx, "prepareFetch", req)
		cancel()
		if callErr != nil {
			continue
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			continue
		}
		var out builtin.URLFetchPrep
		if json.Unmarshal(trimmed, &out) != nil {
			continue
		}
		if merged.UserAgent == "" && strings.TrimSpace(out.UserAgent) != "" {
			merged.UserAgent = strings.TrimSpace(out.UserAgent)
		}
		if len(merged.ReaderCandidates) == 0 && len(out.ReaderCandidates) > 0 {
			merged.ReaderCandidates = out.ReaderCandidates
		}
		if merged.UserAgent != "" && len(merged.ReaderCandidates) > 0 {
			break
		}
	}
	return merged, nil
}

// ExtractHTML consults enabled reader plugins in order until one extracts structured Markdown from req.HTML.
func (m *Manager) ExtractHTML(ctx context.Context, req builtin.URLFetchExtractRequest) (builtin.URLFetchExtraction, bool, error) {
	store, list := m.enabledReaderPlugins()
	if len(list) == 0 {
		return builtin.URLFetchExtraction{}, false, nil
	}
	for _, p := range list {
		values, secrets, missing, cfgErr := store.ResolveRuntimeConfig(ctx, p)
		if cfgErr != nil || len(missing) > 0 {
			continue
		}
		h, err := m.hostFor(ctx, "reader:"+p.Name, p, p.Reader.Entry, values, secrets, nil)
		if err != nil || !h.HasHook(ctx, "extractHTML") {
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, callTimeout)
		raw, callErr := h.CallHookRaw(callCtx, "extractHTML", req)
		cancel()
		if callErr != nil {
			continue
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			continue
		}
		var out builtin.URLFetchExtraction
		if json.Unmarshal(trimmed, &out) != nil {
			continue
		}
		if out.Extracted && strings.TrimSpace(out.Markdown) != "" {
			return out, true, nil
		}
	}
	return builtin.URLFetchExtraction{}, false, nil
}

// Search consults enabled tools plugins exporting webSearch(host, { query, limit }) when they have
// at least one configured secret API key (such as web-search-ext).
func (m *Manager) Search(ctx context.Context, client *http.Client, query string, limit int) (string, []builtin.WebSearchHit, bool, bool, error) {
	if m == nil || m.stateDir == "" {
		return "", nil, false, true, nil
	}
	store := plugins.NewStore(m.stateDir)
	records, err := store.List()
	if err != nil {
		return "", nil, false, true, nil
	}
	for _, rec := range records {
		if !rec.Enabled {
			continue
		}
		p, loadErr := store.Load(rec)
		if loadErr != nil || p.Tools == nil || p.ToolsProblem != "" {
			continue
		}
		values, secrets, missing, cfgErr := store.ResolveRuntimeConfig(ctx, p)
		if cfgErr != nil || len(missing) > 0 || len(secrets) == 0 {
			// Fast path: skip starting any VM when no secret API keys are configured.
			continue
		}
		h, err := m.hostFor(ctx, "search:"+p.Name, p, p.Tools.Entry, values, secrets, client)
		if err != nil || !h.HasHook(ctx, "webSearch") {
			continue
		}
		raw, callErr := h.CallHookRaw(ctx, "webSearch", map[string]any{
			"query": query,
			"limit": limit,
		})
		fallback := true
		if fb, ok := values["fallback_to_public"].(bool); ok {
			fallback = fb
		}
		if callErr != nil {
			return p.Name, nil, true, fallback, callErr
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			continue
		}
		var resp struct {
			Handled          bool                   `json:"handled"`
			Engine           string                 `json:"engine"`
			FallbackToPublic *bool                  `json:"fallback_to_public,omitempty"`
			Error            string                 `json:"error,omitempty"`
			Results          []builtin.WebSearchHit `json:"results"`
		}
		if err := json.Unmarshal(trimmed, &resp); err != nil {
			return p.Name, nil, true, fallback, err
		}
		if !resp.Handled {
			continue
		}
		if resp.FallbackToPublic != nil {
			fallback = *resp.FallbackToPublic
		}
		engine := strings.TrimSpace(resp.Engine)
		if engine == "" {
			engine = p.Name
		}
		if strings.TrimSpace(resp.Error) != "" {
			return engine, nil, true, fallback, fmt.Errorf("%s", strings.TrimSpace(resp.Error))
		}
		if resp.Results == nil {
			resp.Results = []builtin.WebSearchHit{}
		}
		return engine, resp.Results, true, fallback, nil
	}
	return "", nil, false, true, nil
}
