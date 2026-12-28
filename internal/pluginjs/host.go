// Package pluginjs runs a plugin's ES module in the embedded moejs (QuickJS) runtime and gives it
// the host object its exported functions are called with: a channel plugin's channel.js, a memory
// plugin's module, or a plugin's JS hooks, tools, background service, or Canvas actions.
package pluginjs

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/quailyquaily/mistermorph/internal/pluginjs/jsvm"
	"github.com/quailyquaily/mistermorph/internal/plugins"
)

// MaxCanvasStateBytes caps the size of a plugin's Canvas state.json (256 KB).
const MaxCanvasStateBytes = jsvm.MaxCanvasStateBytes

// CanvasRevision returns the SHA-256 hex digest of a Canvas state's trimmed JSON bytes.
var CanvasRevision = jsvm.CanvasRevision

// FilesStamp returns a deterministic modtime/size signature across sorted file paths.
var FilesStamp = jsvm.FilesStamp

// WatchedFiles returns the loaded module files for host (or those visited by a failed Start),
// falling back to defaultPath when none were recorded.
var WatchedFiles = jsvm.WatchedFiles

// Host runs a single-threaded moejs Runtime actor for one module of a plugin.
type Host = jsvm.Host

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
	StateFile string
	// CanvasStatePath is the absolute path to <MORPH_PLUGIN_DATA>/state.json; auto-populated from
	// Plugin.DataDir when empty.
	CanvasStatePath string
	// CanvasSeedPath is the absolute path to the seed state.json beside canvas.entry; auto-populated
	// when Plugin.Canvas != nil and empty.
	CanvasSeedPath  string
	Config          map[string]any
	RedactSecrets   []string
	FileCacheDir    string
	HTTPClient      *http.Client
	WSDialer        *websocket.Dialer
	Logger          *slog.Logger
	OnDeliver       func(context.Context, InboundEvent) error
	OnApprovalClick func(context.Context, ApprovalClickEvent) error
	OnStatus        func(StatusReport)
	InitContext     context.Context
	InitTimeout     time.Duration
}

func Start(parent context.Context, opts Options) (*Host, error) {
	if opts.Plugin == nil {
		return nil, errors.New("no plugin")
	}
	entry := strings.TrimSpace(opts.Entry)
	required := strings.TrimSpace(opts.RequiredHook)
	var channelMeta *jsvm.ChannelMeta
	if entry == "" {
		if opts.Plugin.Channel == nil {
			return nil, errors.New("plugin has no channel specification")
		}
		entry = opts.Plugin.Channel.Entry
		if required == "" {
			required = "run"
		}
		channelMeta = &jsvm.ChannelMeta{
			ID:            opts.Plugin.Channel.ID,
			Title:         opts.Plugin.Channel.Title,
			MaxTextLength: opts.Plugin.Channel.MaxTextLength,
			MaxFileBytes:  opts.Plugin.Channel.MaxFileBytes,
			Capabilities:  opts.Plugin.Channel.Capabilities,
		}
	}
	dataDir := strings.TrimSpace(opts.Plugin.DataDir)
	if dataDir == "" {
		dataDir = filepath.Join(os.TempDir(), "morph-plugin-data-"+opts.Plugin.Name)
	}
	canvasStatePath := strings.TrimSpace(opts.CanvasStatePath)
	if canvasStatePath == "" {
		canvasStatePath = filepath.Join(dataDir, plugins.CanvasStateFile)
	}
	canvasSeedPath := strings.TrimSpace(opts.CanvasSeedPath)
	if canvasSeedPath == "" && opts.Plugin.Canvas != nil {
		canvasSeedPath = filepath.Join(opts.Plugin.Root, filepath.FromSlash(path.Dir(opts.Plugin.Canvas.Entry)), plugins.CanvasStateFile)
	}

	return jsvm.Start(parent, jsvm.Options{
		PluginName:      opts.Plugin.Name,
		PluginRoot:      opts.Plugin.Root,
		DataDir:         dataDir,
		Channel:         channelMeta,
		Entry:           entry,
		RequiredHook:    required,
		StateFile:       opts.StateFile,
		CanvasStatePath: canvasStatePath,
		CanvasSeedPath:  canvasSeedPath,
		Config:          opts.Config,
		RedactSecrets:   opts.RedactSecrets,
		FileCacheDir:    opts.FileCacheDir,
		HTTPClient:      opts.HTTPClient,
		WSDialer:        opts.WSDialer,
		Logger:          opts.Logger,
		OnDeliver:       opts.OnDeliver,
		OnApprovalClick: opts.OnApprovalClick,
		OnStatus:        opts.OnStatus,
		InitContext:     opts.InitContext,
		InitTimeout:     opts.InitTimeout,
	})
}
