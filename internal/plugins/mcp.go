package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/mcphost"
	"github.com/quailyquaily/mistermorph/tools"
)

const (
	// mcpFile is where a Claude Code plugin keeps its MCP servers.
	mcpFile = ".mcp.json"

	maxMCPServers = 16

	// mcpRetryAfter is how long a server that did not connect is left alone before a run tries it
	// again: a broken server must not cost every run a connect timeout.
	mcpRetryAfter = time.Minute
	// mcpPingTimeout bounds the check, at the start of a run, that a connected server still answers.
	mcpPingTimeout = 3 * time.Second
	// mcpSweepEvery is how often the servers of plugins that were switched off, removed or
	// reconfigured are looked for while no run is asking.
	mcpSweepEvery = 5 * time.Second
)

// MCPServer is one MCP server a plugin brings, as its manifest writes it: nothing is filled in.
// Its tools reach the model as mcp_<name>__<tool>, like those of a server the owner configured.
type MCPServer struct {
	Name string `json:"name"`
	// Type is "stdio" or "http".
	Type    string            `json:"type"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	// Description helps tool_search find the server before it is connected.
	Description string `json:"description,omitempty"`
	// OnDemand servers are connected only for a task that references $mcp_<name> or finds them
	// with tool_search.
	OnDemand bool `json:"on_demand,omitempty"`
	// AllowedTools, when set, are the only tools of the server that are used.
	AllowedTools []string `json:"allowed_tools,omitempty"`
}

type mcpServerEntry struct {
	Type         string            `json:"type"`
	Command      string            `json:"command"`
	Args         []string          `json:"args"`
	Env          map[string]string `json:"env"`
	URL          string            `json:"url"`
	Headers      map[string]string `json:"headers"`
	Description  string            `json:"description"`
	OnDemand     bool              `json:"on_demand"`
	AllowedTools []string          `json:"allowed_tools"`
}

// readMCP reads the plugin's MCP servers: the manifest's mcpServers (an object, or the path of a
// file) and, for a plugin whose native manifest names none, Claude Code's .mcp.json. A server that
// cannot be used is left out and named in MCPProblems; the rest of the plugin works.
func (p *Plugin) readMCP(m manifest, root string) {
	type source struct {
		where string
		data  []byte
	}
	var sources []source
	file := filepath.Join(root, mcpFile)
	p.sources = append(p.sources, file)
	declared := len(m.MCPServers) > 0 && strings.TrimSpace(string(m.MCPServers)) != "null"
	// As with hooks: a native manifest that names its servers replaces Claude Code's file.
	if !(m.native && declared) {
		if data, err := os.ReadFile(file); err == nil {
			sources = append(sources, source{where: mcpFile, data: data})
		}
	}
	if declared {
		var rel string
		if json.Unmarshal(m.MCPServers, &rel) == nil {
			path, ok := insideRoot(root, rel)
			if !ok {
				p.MCPProblems = append(p.MCPProblems, fmt.Sprintf("%s: mcpServers names %q, which is not a file of the plugin", m.file, rel))
			} else {
				p.sources = append(p.sources, path)
				data, err := os.ReadFile(path)
				if err != nil {
					p.MCPProblems = append(p.MCPProblems, fmt.Sprintf("%s: mcpServers names %q, which cannot be read", m.file, rel))
				} else {
					sources = append(sources, source{where: rel, data: data})
				}
			}
		} else {
			sources = append(sources, source{where: m.file + " mcpServers", data: m.MCPServers})
		}
	}
	seen := map[string]bool{}
	for _, src := range sources {
		entries, err := parseMCPServers(src.data)
		if err != nil {
			p.MCPProblems = append(p.MCPProblems, fmt.Sprintf("%s: %v", src.where, err))
			continue
		}
		names := make([]string, 0, len(entries))
		for name := range entries {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			server, err := readMCPServer(name, entries[name])
			if err != nil {
				p.MCPProblems = append(p.MCPProblems, fmt.Sprintf("MCP server %q: %v", name, err))
				continue
			}
			key := strings.ToLower(server.Name)
			if seen[key] {
				p.MCPProblems = append(p.MCPProblems, fmt.Sprintf("MCP server %q: the name is used twice (names are compared ignoring case)", name))
				continue
			}
			if len(p.MCPServers) >= maxMCPServers {
				p.MCPProblems = append(p.MCPProblems, fmt.Sprintf("MCP server %q: a plugin brings at most %d servers", name, maxMCPServers))
				continue
			}
			seen[key] = true
			p.MCPServers = append(p.MCPServers, server)
		}
	}
	sort.Slice(p.MCPServers, func(i, j int) bool { return p.MCPServers[i].Name < p.MCPServers[j].Name })
}

// parseMCPServers reads {"mcpServers": {"<name>": {...}}}, or the servers with no wrapper.
func parseMCPServers(data []byte) (map[string]json.RawMessage, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, fmt.Errorf("the MCP servers are not a JSON object: %w", err)
	}
	if wrapped, ok := top["mcpServers"]; ok {
		var inner map[string]json.RawMessage
		if err := json.Unmarshal(wrapped, &inner); err != nil {
			return nil, fmt.Errorf("mcpServers is not a JSON object: %w", err)
		}
		return inner, nil
	}
	return top, nil
}

func readMCPServer(name string, raw json.RawMessage) (MCPServer, error) {
	var entry mcpServerEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		return MCPServer{}, fmt.Errorf("not a server: %w", err)
	}
	server := MCPServer{
		Name:         strings.TrimSpace(name),
		Command:      strings.TrimSpace(entry.Command),
		Args:         entry.Args,
		Env:          entry.Env,
		URL:          strings.TrimSpace(entry.URL),
		Headers:      entry.Headers,
		Description:  strings.TrimSpace(entry.Description),
		OnDemand:     entry.OnDemand,
		AllowedTools: entry.AllowedTools,
	}
	switch kind := strings.ToLower(strings.TrimSpace(entry.Type)); kind {
	case "":
		server.Type = "stdio"
		if server.Command == "" && server.URL != "" {
			server.Type = "http"
		}
	case "stdio":
		server.Type = "stdio"
	case "http", "streamable-http", "streamable_http", "streamablehttp":
		server.Type = "http"
	default:
		return MCPServer{}, fmt.Errorf("the %s transport is not supported (stdio and http are)", kind)
	}
	if server.Type == "stdio" {
		server.URL, server.Headers = "", nil
	} else {
		server.Command, server.Args, server.Env = "", nil, nil
	}
	for name := range server.Env {
		if !envNameRE.MatchString(name) {
			return MCPServer{}, fmt.Errorf("env names the variable %q, which is not a variable name", name)
		}
	}
	cfg := mcphost.ServerConfig{Name: server.Name, Type: server.Type, Command: server.Command, URL: server.URL}
	if err := cfg.Validate(); err != nil {
		return MCPServer{}, err
	}
	return server, nil
}

var mcpConfigRefRE = regexp.MustCompile(`\$\{config:([^}]*)\}`)

// mcpConfig is the server as the MCP host connects it: the plugin's folders and the owner's
// settings filled in (${MORPH_PLUGIN_ROOT}, ${MORPH_PLUGIN_DATA}, Claude Code's names for them,
// and ${config:<key>}). A stdio server starts with the environment a hook of the plugin gets, not
// the runtime's own. A server that needs a setting the owner has not given is an error: it is not
// started with an empty key.
func (p *Plugin) mcpConfig(server MCPServer) (mcphost.ServerConfig, error) {
	folders := strings.NewReplacer(
		"${MORPH_PLUGIN_ROOT}", p.Root,
		"${MORPH_PLUGIN_DATA}", p.DataDir,
		"${CLAUDE_PLUGIN_ROOT}", p.Root,
		"${CLAUDE_PLUGIN_DATA}", p.DataDir,
	)
	fields := make(map[string]ConfigField, len(p.Config))
	for _, field := range p.Config {
		fields[field.Key] = field
	}
	var problem error
	fill := func(value string) string {
		value = mcpConfigRefRE.ReplaceAllStringFunc(value, func(ref string) string {
			key := strings.TrimSpace(mcpConfigRefRE.FindStringSubmatch(ref)[1])
			field, declared := fields[key]
			if !declared {
				if problem == nil {
					problem = fmt.Errorf("it names the setting %q, which the plugin's config does not declare", key)
				}
				return ""
			}
			resolved, ok := p.configHookEnv[configEnvName(key)]
			if !ok && field.Required && problem == nil {
				problem = fmt.Errorf("the setting %q is not set", key)
			}
			return resolved
		})
		return folders.Replace(value)
	}
	fillAll := func(values map[string]string) map[string]string {
		if len(values) == 0 {
			return nil
		}
		out := make(map[string]string, len(values))
		for name, value := range values {
			out[name] = fill(value)
		}
		return out
	}
	cfg := mcphost.ServerConfig{
		Name:         server.Name,
		Enable:       true,
		OnDemand:     server.OnDemand,
		Description:  server.Description,
		Type:         server.Type,
		Command:      fill(server.Command),
		URL:          fill(server.URL),
		Env:          fillAll(server.Env),
		Headers:      fillAll(server.Headers),
		AllowedTools: append([]string(nil), server.AllowedTools...),
	}
	for _, arg := range server.Args {
		cfg.Args = append(cfg.Args, fill(arg))
	}
	if problem != nil {
		return mcphost.ServerConfig{}, problem
	}
	if server.Type == "stdio" {
		cfg.BaseEnv = p.env(Session{})
		// Not the plugin's folder: a server that writes where it starts would change a linked
		// plugin's folder, and so start the plugin again.
		cfg.Dir = p.workDir(Session{})
	}
	if err := cfg.Validate(); err != nil {
		return mcphost.ServerConfig{}, err
	}
	return cfg, nil
}

// mcpUndeclaredSettings are the ${config:<key>} keys the server names that the plugin's config
// does not declare: with one, the server is never started.
func (p *Plugin) mcpUndeclaredSettings(server MCPServer) []string {
	declared := make(map[string]bool, len(p.Config))
	for _, field := range p.Config {
		declared[field.Key] = true
	}
	values := append([]string{server.Command, server.URL}, server.Args...)
	for _, value := range server.Env {
		values = append(values, value)
	}
	for _, value := range server.Headers {
		values = append(values, value)
	}
	seen := map[string]bool{}
	var out []string
	for _, value := range values {
		for _, match := range mcpConfigRefRE.FindAllStringSubmatch(value, -1) {
			if key := strings.TrimSpace(match[1]); !declared[key] && !seen[key] {
				seen[key] = true
				out = append(out, key)
			}
		}
	}
	sort.Strings(out)
	return out
}

// mcpLive is one plugin server as the runtime holds it: connected, or tried and failed.
type mcpLive struct {
	// signature changes when the server's filled-in configuration does.
	signature string
	host      *mcphost.Host
	err       error
	failedAt  time.Time
}

func mcpSignature(plugin string, cfg mcphost.ServerConfig) string {
	baseEnv := append([]string(nil), cfg.BaseEnv...)
	// The environment is built from maps, in no order.
	sort.Strings(baseEnv)
	data, _ := json.Marshal(struct {
		Plugin  string
		Config  mcphost.ServerConfig
		BaseEnv []string
		Dir     string
	}{plugin, cfg, baseEnv, cfg.Dir})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type mcpWanted struct {
	plugin    string
	cfg       mcphost.ServerConfig
	signature string
	err       error
	// shadowed is set when the owner's configuration has a server of this name: the name, and
	// $mcp_<name>, are the owner's server's alone.
	shadowed bool
}

// mcpWantedOf lists the enabled plugins' servers in order. taken holds the lower-cased names
// of the servers the owner configured: the owner's server keeps a name a plugin's also has, and
// of two plugins the first by name keeps it.
func mcpWantedOf(plugins []*Plugin, taken map[string]bool) []mcpWanted {
	var out []mcpWanted
	owner := map[string]string{}
	for _, p := range plugins {
		for _, server := range p.MCPServers {
			key := strings.ToLower(server.Name)
			want := mcpWanted{plugin: p.Name, cfg: mcphost.ServerConfig{Name: server.Name, Enable: true, Type: server.Type, Description: server.Description}}
			switch {
			case taken[key]:
				want.shadowed = true
				want.err = fmt.Errorf("the name is used by a server of the mcp.servers configuration")
			case owner[key] != "":
				want.err = fmt.Errorf("the name is used by a server of the plugin %s", owner[key])
			default:
				owner[key] = p.Name
				cfg, err := p.mcpConfig(server)
				if err != nil {
					want.err = err
				} else {
					want.cfg, want.signature = cfg, mcpSignature(p.Name, cfg)
				}
			}
			out = append(out, want)
		}
	}
	return out
}

// MCP gives a run the enabled plugins' MCP servers: the tools of the ones that are connected, to
// put in the run's registry, and every server's status, for tool search and $mcp_<name>. A server
// is connected by the first run after its plugin was switched on and then kept, for all runs,
// until the plugin is switched off, removed or set up differently. One that does not connect
// costs its plugin's tools, never the run. taken holds the lower-cased names of the servers the
// owner configured: a plugin's server of such a name is not used and has no status, so that the
// name and $mcp_<name> stay the owner's server's. A steer run may call none of these tools.
func (rt *Runtime) MCP(ctx context.Context, log *slog.Logger, taken map[string]bool) ([]tools.Tool, []mcphost.ServerStatus) {
	if rt == nil {
		return nil, nil
	}
	if log == nil {
		log = slog.Default()
	}
	plugins, _ := rt.current(log)
	rt.mcpMu.Lock()
	defer rt.mcpMu.Unlock()
	wanted := mcpWantedOf(plugins, taken)
	rt.mcpDropStaleLocked(wanted)
	var outTools []tools.Tool
	var statuses []mcphost.ServerStatus
	for _, want := range wanted {
		if want.shadowed {
			log.Warn("plugin_mcp_server_unusable", "plugin", want.plugin, "server", want.cfg.Name, "error", want.err.Error())
			continue
		}
		status := mcphost.ServerStatus{Config: want.cfg}
		key := strings.ToLower(want.cfg.Name)
		switch {
		case want.err != nil:
			status.State, status.Err = mcphost.ServerInvalid, want.err
			log.Warn("plugin_mcp_server_unusable", "plugin", want.plugin, "server", want.cfg.Name, "error", want.err.Error())
		case want.cfg.OnDemand:
			status.State = mcphost.ServerOnDemand
		default:
			live := rt.mcpConnectLocked(ctx, log, key, want)
			if live.err != nil {
				status.State, status.Err = mcphost.ServerFailed, live.err
			} else {
				status.State = mcphost.ServerConnected
				outTools = append(outTools, live.host.Tools()...)
			}
		}
		statuses = append(statuses, status)
	}
	rt.mcpEnsureSweepLocked(log)
	return outTools, statuses
}

// mcpEnsureSweepLocked starts the sweep when a server is held and none runs. Whatever puts a
// server in rt.mcp calls it, so that every held server is stopped when its plugin is switched
// off, removed or set up differently, whether or not a later run asks.
func (rt *Runtime) mcpEnsureSweepLocked(log *slog.Logger) {
	if len(rt.mcp) == 0 || rt.mcpSweeping {
		return
	}
	every := rt.mcpSweepEvery
	if every <= 0 {
		every = mcpSweepEvery
	}
	rt.mcpSweeping = true
	go rt.mcpSweep(log, every)
}

// mcpConnectLocked returns the server's live entry, connecting it when it is not connected,
// reconnecting in place when its session stopped answering, or retrying when a previous connect
// failure is older than mcpRetryAfter.
func (rt *Runtime) mcpConnectLocked(ctx context.Context, log *slog.Logger, key string, want mcpWanted) *mcpLive {
	if live := rt.mcp[key]; live != nil {
		if live.err != nil {
			if time.Since(live.failedAt) < mcpRetryAfter {
				return live
			}
		} else {
			err := live.host.EnsureConnected(ctx, mcpPingTimeout)
			if err == nil {
				return live
			}
			if ctx.Err() != nil {
				// The run was canceled, which says nothing about the server.
				return live
			}
			log.Warn("plugin_mcp_server_gone", "plugin", want.plugin, "server", want.cfg.Name, "error", err.Error())
			_ = live.host.Close()
			live.host = nil
			live.err, live.failedAt = err, time.Now()
			return live
		}
	}
	live := &mcpLive{signature: want.signature}
	host, err := mcphost.ConnectServers(ctx, []mcphost.ServerConfig{want.cfg}, 0, log)
	if err != nil {
		live.err, live.failedAt = err, time.Now()
		log.Warn("plugin_mcp_server_failed", "plugin", want.plugin, "server", want.cfg.Name, "error", err.Error())
	} else {
		live.host = host
		log.Info("plugin_mcp_server_connected", "plugin", want.plugin, "server", want.cfg.Name, "tools", len(host.Tools()))
	}
	if rt.mcp == nil {
		rt.mcp = map[string]*mcpLive{}
	}
	rt.mcp[key] = live
	return live
}

// callPluginMCP calls a tool of one of p's own MCP servers for a `mcp_tool` hook, connecting the
// server when it is not connected (an on-demand one too). The tools a server's allowed_tools
// leaves out cannot be called.
func (rt *Runtime) callPluginMCP(ctx context.Context, log *slog.Logger, p *Plugin, server, tool string, input map[string]any) (string, error) {
	if log == nil {
		log = slog.Default()
	}
	plugins, _ := rt.current(log)
	var found tools.Tool
	err := func() error {
		rt.mcpMu.Lock()
		defer rt.mcpMu.Unlock()
		// The connection made here is held like one a run made: without the sweep, a server only
		// hooks call would outlive its plugin until some later run.
		defer rt.mcpEnsureSweepLocked(log)
		for _, want := range mcpWantedOf(plugins, nil) {
			if want.plugin != p.Name || !strings.EqualFold(want.cfg.Name, server) {
				continue
			}
			if want.err != nil {
				return want.err
			}
			want.cfg.OnDemand = false
			live := rt.mcpConnectLocked(ctx, log, strings.ToLower(want.cfg.Name), want)
			if live.err != nil {
				return live.err
			}
			name := mcphost.NamespacedToolName(want.cfg.Name, tool)
			for _, t := range live.host.Tools() {
				if t.Name() == name {
					found = t
					return nil
				}
			}
			return fmt.Errorf("the server %s has no tool %s it may call", want.cfg.Name, tool)
		}
		return fmt.Errorf("the plugin has no MCP server %s that is switched on", server)
	}()
	if err != nil {
		return "", err
	}
	return found.Execute(ctx, input)
}

// mcpDropStaleLocked closes the servers that are no longer wanted as they are: their plugin was
// switched off or removed, or the server's configuration changed.
func (rt *Runtime) mcpDropStaleLocked(wanted []mcpWanted) {
	keep := make(map[string]string, len(wanted))
	for _, want := range wanted {
		// An on-demand server is held only once a hook called it (callPluginMCP).
		if want.err == nil {
			keep[strings.ToLower(want.cfg.Name)] = want.signature
		}
	}
	for key, live := range rt.mcp {
		if keep[key] == live.signature {
			continue
		}
		if live.host != nil {
			_ = live.host.Close()
		}
		delete(rt.mcp, key)
	}
}

// mcpSweep stops the servers of plugins that were switched off, removed or reconfigured while no
// run asks for them. It ends when no server is held.
func (rt *Runtime) mcpSweep(log *slog.Logger, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for range ticker.C {
		plugins, _ := rt.current(log)
		rt.mcpMu.Lock()
		// A name the owner's configuration took was never connected, so it is not held either.
		rt.mcpDropStaleLocked(mcpWantedOf(plugins, nil))
		if len(rt.mcp) == 0 {
			rt.mcpSweeping = false
			rt.mcpMu.Unlock()
			return
		}
		rt.mcpMu.Unlock()
	}
}

// CloseMCP stops every plugin server the runtime holds.
func (rt *Runtime) CloseMCP() {
	if rt == nil {
		return
	}
	rt.mcpMu.Lock()
	defer rt.mcpMu.Unlock()
	rt.mcpDropStaleLocked(nil)
}
