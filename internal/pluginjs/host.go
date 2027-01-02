// Package pluginjs runs a plugin's ES module in the embedded moejs (QuickJS) runtime and gives it
// the host object its exported functions are called with: a channel plugin's channel.js, a memory
// plugin's module, or a plugin's JS hooks, tools, background service, or Canvas actions.
package pluginjs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/pluginjs/jsvm"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/websocket"
	"github.com/quailyquaily/mistermorph/llm"
	uniaiapi "github.com/quailyquaily/uniai"
)

// MaxCanvasStateBytes caps the size of a plugin's Canvas state.json (1 MB).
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
// entry and must export run(host), unless the channel declares the "webhook" capability. Entry names another module of the plugin to run in its place.
type Options struct {
	Plugin *plugins.Plugin
	// Entry is the module to run, relative to the plugin's folder; empty: the channel's entry.
	Entry string
	// RequiredHook is a function the module must export; empty: "run" for a channel that does not
	// declare the "webhook" capability, none otherwise.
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
	OnQuestionClick func(context.Context, QuestionClickEvent) (QuestionClickResult, error)
	OnStatus        func(StatusReport)
	InitContext     context.Context
	InitTimeout     time.Duration
	// Orchestration provides in-process access to the host topic orchestration API for plugins
	// declaring "capabilities": ["orchestration"]. OrchestrationFunc is an alternative raw callback.
	Orchestration     plugins.Orchestrator
	OrchestrationFunc OrchestrationFunc
	// ModelsCatalog provides the active priced model catalog for plugins declaring
	// "capabilities": ["models"]; defaults to uniai.DefaultPricingCatalog() when nil.
	ModelsCatalog func(context.Context) (any, error)
	// ImageOp handles host.image operations ("status", "generate", "edit", "history",
	// "clear_history") for plugins declaring "capabilities": ["image"].
	ImageOp ImageOpFunc
}

// ImageOpFunc handles a host.image operation given the JSON-encoded request payload.
type ImageOpFunc func(ctx context.Context, op string, payload json.RawMessage) (any, int, error)

// OrchestrationFunc handles a host.topics operation ("create", "send", "status", "read", "stop")
// given the JSON-encoded request payload and returns the response value, optional HTTP status, and error.
type OrchestrationFunc func(ctx context.Context, op string, payload json.RawMessage) (any, int, error)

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
		// A channel that takes webhook requests may have nothing to stay connected to: its runtime
		// decides whether what the module exports is enough.
		if required == "" && !opts.Plugin.Channel.HasCapability(plugins.ChannelCapWebhook) {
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
		PluginName:        opts.Plugin.Name,
		PluginRoot:        opts.Plugin.Root,
		DataDir:           dataDir,
		Channel:           channelMeta,
		Entry:             entry,
		RequiredHook:      required,
		StateFile:         opts.StateFile,
		CanvasStatePath:   canvasStatePath,
		CanvasSeedPath:    canvasSeedPath,
		Config:            opts.Config,
		RedactSecrets:     opts.RedactSecrets,
		FileCacheDir:      opts.FileCacheDir,
		HTTPClient:        opts.HTTPClient,
		WSDialer:          opts.WSDialer,
		Logger:            opts.Logger,
		OnDeliver:         opts.OnDeliver,
		OnApprovalClick:   opts.OnApprovalClick,
		OnQuestionClick:   opts.OnQuestionClick,
		OnStatus:          opts.OnStatus,
		InitContext:       opts.InitContext,
		InitTimeout:       opts.InitTimeout,
		OrchestrationFunc: opts.topicsOp,
		ModelsCatalogFunc: opts.modelsCatalogOp,
		ImageOpFunc:       opts.imageOp,
	})
}

func (opts Options) imageOp(ctx context.Context, op string, raw json.RawMessage) (any, int, error) {
	if !opts.Plugin.HasCapability(plugins.CapabilityImage) {
		msg := fmt.Sprintf("plugin %q does not declare the %q capability", opts.Plugin.Name, plugins.CapabilityImage)
		capErr := plugins.NewCapabilityNotDeclaredError(msg)
		return nil, capErr.HTTPStatus(), capErr
	}
	if opts.ImageOp != nil {
		return opts.ImageOp(ctx, op, raw)
	}
	return nil, http.StatusServiceUnavailable, errors.New("image host capability is unavailable in this context")
}

func (opts Options) modelsCatalogOp(ctx context.Context) (any, int, error) {
	if !opts.Plugin.HasCapability(plugins.CapabilityModels) {
		msg := fmt.Sprintf("plugin %q does not declare the %q capability", opts.Plugin.Name, plugins.CapabilityModels)
		capErr := plugins.NewCapabilityNotDeclaredError(msg)
		return nil, capErr.HTTPStatus(), capErr
	}
	if opts.ModelsCatalog != nil {
		res, err := opts.ModelsCatalog(ctx)
		return res, 0, err
	}
	return llm.BuildPricedCatalog(uniaiapi.DefaultPricingCatalog()), 0, nil
}

func (opts Options) topicsOp(ctx context.Context, op string, raw json.RawMessage) (any, int, error) {
	if !opts.Plugin.HasCapability(plugins.CapabilityOrchestration) {
		msg := fmt.Sprintf("plugin %q does not declare the %q capability", opts.Plugin.Name, plugins.CapabilityOrchestration)
		capErr := plugins.NewCapabilityNotDeclaredError(msg)
		return nil, capErr.HTTPStatus(), capErr
	}
	if stateDir := strings.TrimSpace(opts.Plugin.StateDir); stateDir != "" {
		if _, checkErr := plugins.CheckOrchestrationCapability(stateDir, "", opts.Plugin.Name); checkErr != nil {
			return nil, http.StatusForbidden, checkErr
		}
	}
	if opts.Orchestration != nil {
		return invokePluginOrchestrator(ctx, opts.Orchestration, opts.Plugin.Name, op, raw)
	}
	if opts.OrchestrationFunc != nil {
		patched, patchErr := injectOrchestrationPluginName(raw, opts.Plugin.Name)
		if patchErr != nil {
			return nil, http.StatusBadRequest, patchErr
		}
		return opts.OrchestrationFunc(ctx, op, patched)
	}
	return nil, http.StatusServiceUnavailable, errors.New("topic orchestration is unavailable in this runtime")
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
