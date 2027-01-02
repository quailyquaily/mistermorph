// Package plugintools runs embedded moejs JavaScript tool modules declared under a plugin
// manifest's top-level "tools" block and exposes their exported tools as tools.Tool implementations
// named plugin_<plugin>__<tool>.
package plugintools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/quailyquaily/mistermorph/internal/caprefs"
	"github.com/quailyquaily/mistermorph/internal/pluginjs"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/tools"
)

const (
	// ReferencePrefix starts a $-reference to a plugin's JS tools: $plugin_<plugin> or
	// $plugin_<plugin>__<tool>.
	ReferencePrefix = "plugin_"

	// MaxTools caps the number of tools a single plugin's tools module may export.
	MaxTools = 32

	// DefaultToolTimeout bounds a single execute(host, req) call unless ctx expires sooner.
	DefaultToolTimeout = 60 * time.Second
)

// RetryAfter is how long a broken or unconfigured tools module is left alone before retrying.
var RetryAfter = time.Minute

var toolNameRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// NormalizePluginName normalizes a plugin name for tool registration so the resulting tool name
// contains only ASCII letters, digits, underscores, and hyphens (matching MCP server names).
func NormalizePluginName(pluginName string) string {
	pluginName = strings.TrimSpace(pluginName)
	var b strings.Builder
	b.Grow(len(pluginName))
	for _, r := range pluginName {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// NamespacedToolName returns "plugin_<normalized_plugin>__<tool>".
func NamespacedToolName(pluginName, toolName string) string {
	return ReferencePrefix + NormalizePluginName(pluginName) + "__" + toolName
}

// CallContext carries the per-run metadata passed to execute(host, req).
type CallContext struct {
	SessionID string
	CWD       string
	Audience  plugins.Audience
}

type toolDef struct {
	name        string
	regName     string
	description string
	schemaJSON  string
	resolved    *jsonschema.Resolved
}

// Provider holds a running moejs Host for one plugin's tools module.
type Provider struct {
	Plugin     string
	NormPlugin string
	deferred   bool
	host       *pluginjs.Host
	defs       []*toolDef
}

func (p *Provider) close() {
	if p != nil && p.host != nil {
		p.host.Close()
	}
}

func (p *Provider) execute(ctx context.Context, regName string, req map[string]any) (string, error) {
	if p == nil || p.host == nil {
		return "", fmt.Errorf("tool %q: plugin tools host is not running", regName)
	}
	runCtx, cancel := context.WithTimeout(ctx, DefaultToolTimeout)
	defer cancel()

	raw, err := p.host.CallHookRaw(runCtx, "execute", req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return "", fmt.Errorf("tool %q: %w", regName, err)
		}
		msg := strings.TrimSpace(p.host.Redact(err.Error()))
		var jsThrow *pluginjs.JSThrowError
		if errors.As(err, &jsThrow) && strings.TrimSpace(jsThrow.Message) != "" {
			msg = strings.TrimSpace(jsThrow.Message)
		}
		return "", fmt.Errorf("tool %q failed: %s", regName, msg)
	}

	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return p.host.Redact(s), nil
		}
	}
	return p.host.Redact(string(trimmed)), nil
}

type managedProvider struct {
	fastSig    string
	fullSig    string
	files      []string
	filesStamp string
	provider   *Provider
}

func (e *managedProvider) filesMatch() bool {
	return e != nil && pluginjs.FilesStamp(e.files) == e.filesStamp
}

type failedEntry struct {
	signature  string
	files      []string
	filesStamp string
	at         time.Time
}

func (f failedEntry) filesMatch() bool {
	return len(f.files) == 0 || pluginjs.FilesStamp(f.files) == f.filesStamp
}

// Manager maintains per-plugin moejs Hosts for all enabled plugins declaring "tools" in stateDir.
type Manager struct {
	stateDir string

	mu      sync.Mutex
	entries map[string]*managedProvider
	failed  map[string]failedEntry
}

var (
	managersMu sync.Mutex
	managers   = map[string]*Manager{}
)

// For returns the singleton Manager for stateDir.
func For(stateDir string) *Manager {
	managersMu.Lock()
	defer managersMu.Unlock()
	m := managers[stateDir]
	if m == nil {
		m = &Manager{
			stateDir: stateDir,
			entries:  map[string]*managedProvider{},
			failed:   map[string]failedEntry{},
		}
		managers[stateDir] = m
	}
	return m
}

// Active reconciles and returns the running tool Providers for all enabled plugins in stateDir that
// declare a "tools" block, ordered by plugin name.
func (m *Manager) Active(ctx context.Context, log *slog.Logger) []*Provider {
	if m == nil {
		return nil
	}
	if log == nil {
		log = slog.Default()
	}
	var wanted []*plugins.Plugin
	wantSet := map[string]bool{}
	for _, p := range plugins.For(m.stateDir).Enabled(log) {
		if p.Tools == nil {
			continue
		}
		// Built-in image-studio tools (image_generate, image_edit) are registered with canonical
		// unprefixed names on image intent/retention by internal/pluginimage.
		if p.Builtin && p.Name == "image-studio" {
			continue
		}
		wanted = append(wanted, p)
		wantSet[p.Name] = true
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	for name, entry := range m.entries {
		if !wantSet[name] {
			go entry.provider.close()
			delete(m.entries, name)
			delete(m.failed, name)
		}
	}
	if len(wanted) == 0 {
		return nil
	}

	store := plugins.NewStore(m.stateDir)
	stamp := store.Stamp()
	out := make([]*Provider, 0, len(wanted))
	for _, plugin := range wanted {
		entryPath := filepath.Join(plugin.Root, filepath.FromSlash(plugin.Tools.Entry))
		ownSig := plugin.Name + "|" + plugin.Root + "|" + specStamp(plugin.Tools) + "|" + fileStamp(entryPath)
		fastSig := stamp + "|" + ownSig + "|" + envStamp(plugin.Config)
		if existing := m.entries[plugin.Name]; existing != nil && existing.fastSig == fastSig && existing.filesMatch() {
			out = append(out, existing.provider)
			continue
		}
		if f, ok := m.failed[plugin.Name]; ok && f.signature == fastSig && f.filesMatch() && time.Since(f.at) < RetryAfter {
			continue
		}
		config, secrets, err := resolveToolsConfig(ctx, store, plugin)
		if err != nil {
			if old := m.entries[plugin.Name]; old != nil {
				go old.provider.close()
				delete(m.entries, plugin.Name)
			}
			watched := []string{entryPath}
			m.failed[plugin.Name] = failedEntry{signature: fastSig, files: watched, filesStamp: pluginjs.FilesStamp(watched), at: time.Now()}
			log.Warn("plugin_tools_not_started", "plugin", plugin.Name, "error", err.Error())
			continue
		}
		fullSig := ownSig + "|" + toolsConfigHash(config, secrets)
		if existing := m.entries[plugin.Name]; existing != nil && existing.fullSig == fullSig && existing.filesMatch() {
			existing.fastSig = fastSig
			out = append(out, existing.provider)
			continue
		}
		if old := m.entries[plugin.Name]; old != nil {
			go old.provider.close()
			delete(m.entries, plugin.Name)
		}
		provider, watched, err := startProvider(ctx, log, plugin, config, secrets)
		if err != nil {
			m.failed[plugin.Name] = failedEntry{signature: fastSig, files: watched, filesStamp: pluginjs.FilesStamp(watched), at: time.Now()}
			log.Warn("plugin_tools_not_started", "plugin", plugin.Name, "error", err.Error())
			continue
		}
		delete(m.failed, plugin.Name)
		m.entries[plugin.Name] = &managedProvider{
			fastSig:    fastSig,
			fullSig:    fullSig,
			files:      watched,
			filesStamp: pluginjs.FilesStamp(watched),
			provider:   provider,
		}
		log.Info("plugin_tools_started", "plugin", plugin.Name, "tools", len(provider.defs), "deferred", provider.deferred)
		out = append(out, provider)
	}
	return out
}

// Close tears down all running plugin tools hosts managed for stateDir.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	toClose := make([]*Provider, 0, len(m.entries))
	for name, entry := range m.entries {
		if entry != nil && entry.provider != nil {
			toClose = append(toClose, entry.provider)
		}
		delete(m.entries, name)
	}
	m.failed = map[string]failedEntry{}
	m.mu.Unlock()
	for _, p := range toClose {
		p.close()
	}
}

func specStamp(spec *plugins.ToolsSpec) string {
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

type exportedToolItem struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Schema      map[string]any `json:"schema"`
}

func resolveToolsConfig(ctx context.Context, store *plugins.Store, plugin *plugins.Plugin) (map[string]any, []string, error) {
	if plugin.ConfigProblem != "" {
		return nil, nil, fmt.Errorf("its settings do not read: %s", plugin.ConfigProblem)
	}
	config, secrets, missing, err := store.ResolveRuntimeConfig(ctx, plugin)
	if err != nil {
		return nil, nil, err
	}
	if len(missing) > 0 {
		return nil, nil, fmt.Errorf("settings not set: %s", strings.Join(missing, ", "))
	}
	return config, secrets, nil
}

func toolsConfigHash(config map[string]any, secrets []string) string {
	data, _ := json.Marshal(struct {
		Config  map[string]any
		Secrets []string
	}{config, secrets})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

func startProvider(ctx context.Context, log *slog.Logger, plugin *plugins.Plugin, config map[string]any, secrets []string) (*Provider, []string, error) {
	entryPath := filepath.Join(plugin.Root, filepath.FromSlash(plugin.Tools.Entry))
	host, err := pluginjs.Start(context.WithoutCancel(ctx), pluginjs.Options{
		Plugin:        plugin,
		Entry:         plugin.Tools.Entry,
		RequiredHook:  "execute",
		StateFile:     "tools_state.json",
		Config:        config,
		RedactSecrets: secrets,
		HTTPClient:    &http.Client{Timeout: DefaultToolTimeout},
		Logger:        log.With("plugin", plugin.Name, "module", "tools"),
		InitContext:   ctx,
	})
	watched := pluginjs.WatchedFiles(host, err, entryPath)
	if err != nil {
		return nil, watched, err
	}

	var rawItems []json.RawMessage
	if err := host.ReadExport(ctx, "tools", &rawItems); err != nil {
		host.Close()
		return nil, watched, fmt.Errorf("%s: tools export must be an array: %w", plugin.Tools.Entry, err)
	}
	if len(rawItems) > MaxTools {
		host.Close()
		return nil, watched, fmt.Errorf("%s exports %d tools; at most %d are allowed", plugin.Tools.Entry, len(rawItems), MaxTools)
	}

	normPlugin := NormalizePluginName(plugin.Name)
	seen := map[string]bool{}
	defs := make([]*toolDef, 0, len(rawItems))
	for i, rawItem := range rawItems {
		var item exportedToolItem
		if err := json.Unmarshal(rawItem, &item); err != nil {
			log.Warn("plugin_tool_skipped", "plugin", plugin.Name, "index", i, "reason", "invalid tool object", "error", err.Error())
			continue
		}
		name := strings.TrimSpace(item.Name)
		if !toolNameRE.MatchString(name) {
			log.Warn("plugin_tool_skipped", "plugin", plugin.Name, "tool", name, "reason", "tool name must match ^[a-z][a-z0-9_]{0,63}$")
			continue
		}
		regName := NamespacedToolName(plugin.Name, name)
		if seen[regName] {
			log.Warn("plugin_tool_skipped", "plugin", plugin.Name, "tool", name, "reason", "duplicate tool name")
			continue
		}
		schemaJSON := `{"type":"object","properties":{}}`
		var resolved *jsonschema.Resolved
		if item.Schema != nil {
			compiled, compiledJSON, sErr := compileToolSchema(item.Schema)
			if sErr != nil {
				log.Warn("plugin_tool_skipped", "plugin", plugin.Name, "tool", name, "reason", "invalid JSON schema", "error", sErr.Error())
				continue
			}
			resolved = compiled
			schemaJSON = compiledJSON
		}
		desc := strings.TrimSpace(item.Description)
		if desc == "" {
			desc = strings.TrimSpace(plugin.Tools.Description)
		}
		if desc == "" {
			desc = fmt.Sprintf("Tool %s provided by plugin %s.", name, plugin.Name)
		}
		seen[regName] = true
		defs = append(defs, &toolDef{
			name:        name,
			regName:     regName,
			description: desc,
			schemaJSON:  schemaJSON,
			resolved:    resolved,
		})
	}

	return &Provider{
		Plugin:     plugin.Name,
		NormPlugin: normPlugin,
		deferred:   plugin.Tools.Deferred(),
		host:       host,
		defs:       defs,
	}, watched, nil
}

func compileToolSchema(schema map[string]any) (*jsonschema.Resolved, string, error) {
	encoded := make(map[string]any, len(schema)+1)
	for k, v := range schema {
		encoded[k] = v
	}
	if _, hasType := encoded["type"]; !hasType {
		encoded["type"] = "object"
	}
	data, err := json.Marshal(encoded)
	if err != nil {
		return nil, "", err
	}
	var parsed jsonschema.Schema
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, "", err
	}
	resolved, err := parsed.Resolve(nil)
	if err != nil {
		return nil, "", err
	}
	return resolved, string(data), nil
}

// ReferencedToolNames returns the registered JS plugin tool names referenced in text via
// $plugin_<plugin> or $plugin_<plugin>__<tool>.
func ReferencedToolNames(text string, reg *tools.Registry) []string {
	if reg == nil {
		return nil
	}
	refs := caprefs.Refs(text)
	if len(refs) == 0 {
		return nil
	}
	var pluginTools []*pluginTool
	for _, t := range reg.All() {
		if pt, ok := t.(*pluginTool); ok {
			pluginTools = append(pluginTools, pt)
		}
	}
	if len(pluginTools) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, ref := range refs {
		for _, candidate := range []string{ref.Raw, ref.Name} {
			key := strings.ToLower(strings.TrimSpace(candidate))
			if !strings.HasPrefix(key, ReferencePrefix) {
				continue
			}
			matched := false
			for _, pt := range pluginTools {
				if strings.EqualFold(pt.Name(), candidate) ||
					strings.EqualFold(ReferencePrefix+pt.provider.Plugin, candidate) ||
					strings.EqualFold(ReferencePrefix+pt.provider.NormPlugin, candidate) {
					matched = true
					if !seen[pt.Name()] {
						seen[pt.Name()] = true
						out = append(out, pt.Name())
					}
				}
			}
			if matched {
				break
			}
		}
	}
	sort.Strings(out)
	return out
}
