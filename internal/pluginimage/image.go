// Package pluginimage provides the Go host bridge (`host.image`) and canonical tool registration
// (`image_generate`, `image_edit`) for the built-in `image-studio` plugin, backed by the kernel's
// LLM image route (`llm.routes.image` / `llm.profiles`), `pathroots`, and `imagesession`.
package pluginimage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"
	"github.com/quailyquaily/mistermorph/internal/fsstore"
	"github.com/quailyquaily/mistermorph/internal/imagemime"
	"github.com/quailyquaily/mistermorph/internal/imagesession"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/pluginjs"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

const (
	PluginName = "image-studio"

	ToolGenerate = "image_generate"
	ToolEdit     = "image_edit"

	maxPromptBytes  = 8 * 1024
	maxInputBytes   = int64(20 * 1024 * 1024)
	maxOutputBytes  = int64(50 * 1024 * 1024)
	maxGalleryItems = 60
	galleryFileName = "gallery.json"
)

var galleryMu sync.Mutex

// StudioSettings holds the effective settings of the built-in image-studio plugin.
type StudioSettings struct {
	PluginEnabled   bool
	GenerateEnabled bool
	EditEnabled     bool
	Profile         string
}

// ResolveStudioSettings reads the enabled state and config of `image-studio` in stateDir.
// When stateDir is empty or holds no explicit record yet, the built-in defaults apply.
func ResolveStudioSettings(stateDir string) StudioSettings {
	out := StudioSettings{
		PluginEnabled:   true,
		GenerateEnabled: true,
		EditEnabled:     true,
	}
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return out
	}

	// Check raw plugins.json index directly as well so explicit disablement is respected even in
	// tests where plugins.BuiltinsForTest(t) was not turned on.
	indexFile := filepath.Join(stateDir, plugins.DirName, "plugins.json")
	if raw, err := os.ReadFile(indexFile); err == nil {
		var idx struct {
			Plugins []plugins.Record `json:"plugins"`
		}
		if json.Unmarshal(raw, &idx) == nil {
			for _, rec := range idx.Plugins {
				if strings.EqualFold(rec.Name, PluginName) {
					if !rec.Enabled {
						out.PluginEnabled = false
						return out
					}
					break
				}
			}
		}
	}

	store := plugins.NewStore(stateDir)
	p, err := loadStudioPlugin(stateDir)
	if err != nil || p == nil {
		return out
	}
	snap := store.ConfigSnapshotOf(p)
	if b, ok := snap.Values["generate_enabled"].(bool); ok {
		out.GenerateEnabled = b
	}
	if b, ok := snap.Values["edit_enabled"].(bool); ok {
		out.EditEnabled = b
	}
	if prof, ok := snap.Values["profile"].(string); ok {
		out.Profile = strings.TrimSpace(prof)
	}
	return out
}

// RouteStatus reports the active LLM image route/profile status to `host.image.status()`.
type RouteStatus struct {
	Configured bool   `json:"configured"`
	Profile    string `json:"profile,omitempty"`
	Provider   string `json:"provider,omitempty"`
	Model      string `json:"model,omitempty"`
	Error      string `json:"error,omitempty"`
}

// GalleryEntry is one generated or edited image tracked in the studio gallery.
type GalleryEntry struct {
	ID               string   `json:"id"`
	Path             string   `json:"path"`
	MIMEType         string   `json:"mime_type"`
	Bytes            int      `json:"bytes"`
	Width            int      `json:"width,omitempty"`
	Height           int      `json:"height,omitempty"`
	Missing          bool     `json:"missing,omitempty"`
	ThumbnailDataURL string   `json:"thumbnail_data_url,omitempty"`
	PreviewDataURL   string   `json:"preview_data_url,omitempty"`
	Source           string   `json:"source"`
	ParentIDs        []string `json:"parent_ids,omitempty"`
	Prompt           string   `json:"prompt,omitempty"`
	RevisedPrompt    string   `json:"revised_prompt,omitempty"`
	Provider         string   `json:"provider,omitempty"`
	Model            string   `json:"model,omitempty"`
	SessionID        string   `json:"session_id,omitempty"`
	CreatedAt        string   `json:"created_at"`
}

// CanvasConfig configures standalone and chat-docked Canvas `host.image` operations (`status`,
// `history`, `clear_history`, `generate`, `edit`).
type CanvasConfig struct {
	Status          RouteStatus
	GenerateEnabled bool
	EditEnabled     bool
	Options         llm.ImageProviderOptions
	Roots           pathroots.PathRoots
	Session         *imagesession.Store
	Scope           imagesession.Scope
	Client          llm.ImageClient
	NewClient       func() (llm.ImageClient, error)
}

// ToolConfig configures the canonical `image_generate` and `image_edit` tools for a run.
type ToolConfig struct {
	GenerateEnabled bool
	EditEnabled     bool
	Client          llm.ImageClient
	Profile         string
	Provider        string
	Model           string
	Options         llm.ImageProviderOptions
	Roots           pathroots.PathRoots
	Session         *imagesession.Store
	Scope           imagesession.Scope
}

type exportedToolMeta struct {
	Name        string
	Description string
	SchemaJSON  string
	Resolved    *jsonschema.Resolved
}

var (
	cachedMetaOnce sync.Once
	cachedMetas    map[string]exportedToolMeta
	cachedRootDir  string
)

func ensureUnpackedEmbeddedStudio() (string, error) {
	dir := filepath.Join(os.TempDir(), "morph-builtin-image-studio-"+os.Getenv("USER"))
	// Always sync from embedded FS so changes in development/tests take effect immediately.
	efs := plugins.EmbeddedBuiltinFS()
	root := path.Join("builtin", PluginName)
	err := fs.WalkDir(efs, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, readErr := fs.ReadFile(efs, p)
		if readErr != nil {
			return readErr
		}
		rel := strings.TrimPrefix(p, root+"/")
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if mkErr := os.MkdirAll(filepath.Dir(dst), 0o700); mkErr != nil {
			return mkErr
		}
		return os.WriteFile(dst, data, 0o600)
	})
	if err != nil {
		return "", err
	}
	return dir, nil
}

func loadStudioPlugin(stateDir string) (*plugins.Plugin, error) {
	stateDir = strings.TrimSpace(stateDir)
	if stateDir != "" {
		store := plugins.NewStore(stateDir)
		if p, err := store.LoadBuiltin(PluginName); err == nil {
			return p, nil
		}
	}
	root, err := ensureUnpackedEmbeddedStudio()
	if err != nil {
		return nil, err
	}
	dataDir := ""
	if stateDir != "" {
		dataDir = plugins.NewStore(stateDir).DataDir(PluginName)
	}
	p, err := plugins.Load(root, plugins.LoadOptions{
		Name:     PluginName,
		DataDir:  dataDir,
		StateDir: stateDir,
	})
	if err != nil {
		return nil, err
	}
	p.Builtin = true
	return p, nil
}

func loadExportedToolMetas() map[string]exportedToolMeta {
	cachedMetaOnce.Do(func() {
		cachedMetas = map[string]exportedToolMeta{}
		root, err := ensureUnpackedEmbeddedStudio()
		if err != nil {
			return
		}
		cachedRootDir = root
		p, err := plugins.Load(root, plugins.LoadOptions{Name: PluginName})
		if err != nil || p.Tools == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		host, err := pluginjs.Start(ctx, pluginjs.Options{
			Plugin:       p,
			Entry:        p.Tools.Entry,
			RequiredHook: "execute",
			InitContext:  ctx,
		})
		if err != nil {
			return
		}
		defer host.Close()
		var items []struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			Schema      map[string]any `json:"schema"`
		}
		if err := host.ReadExport(ctx, "tools", &items); err != nil {
			return
		}
		for _, item := range items {
			schemaMap := item.Schema
			if schemaMap == nil {
				schemaMap = map[string]any{"type": "object"}
			}
			if _, ok := schemaMap["type"]; !ok {
				schemaMap["type"] = "object"
			}
			rawSchema, err := json.MarshalIndent(schemaMap, "", "  ")
			if err != nil {
				continue
			}
			var parsed jsonschema.Schema
			var resolved *jsonschema.Resolved
			if json.Unmarshal(rawSchema, &parsed) == nil {
				resolved, _ = parsed.Resolve(nil)
			}
			cachedMetas[item.Name] = exportedToolMeta{
				Name:        item.Name,
				Description: strings.TrimSpace(item.Description),
				SchemaJSON:  string(rawSchema),
				Resolved:    resolved,
			}
		}
	})
	return cachedMetas
}

// RegisterTools registers canonical `image_generate` and/or `image_edit` tools backed by the
// built-in `image-studio` JS module and `host.image`.
func RegisterTools(reg *tools.Registry, cfg ToolConfig) {
	if reg == nil || cfg.Client == nil || strings.TrimSpace(cfg.Model) == "" || strings.TrimSpace(cfg.Roots.FileCacheDir) == "" {
		return
	}
	settings := ResolveStudioSettings(cfg.Roots.FileStateDir)
	if !settings.PluginEnabled {
		return
	}
	genOn := cfg.GenerateEnabled && settings.GenerateEnabled
	editOn := cfg.EditEnabled && settings.EditEnabled
	if !genOn && !editOn {
		return
	}
	metas := loadExportedToolMetas()
	if genOn {
		if meta, ok := metas[ToolGenerate]; ok {
			_ = reg.Replace(&studioTool{meta: meta, cfg: cfg})
		}
	}
	if editOn {
		if meta, ok := metas[ToolEdit]; ok {
			_ = reg.Replace(&studioTool{meta: meta, cfg: cfg})
		}
	}
}

type studioTool struct {
	meta exportedToolMeta
	cfg  ToolConfig
}

func (t *studioTool) Name() string            { return t.meta.Name }
func (t *studioTool) Description() string     { return t.meta.Description }
func (t *studioTool) ParameterSchema() string { return t.meta.SchemaJSON }

func (t *studioTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	normalized := map[string]any{}
	if len(params) > 0 {
		raw, err := json.Marshal(params)
		if err != nil {
			return "", err
		}
		if err := json.Unmarshal(raw, &normalized); err != nil {
			return "", err
		}
	}
	p, err := loadStudioPlugin(t.cfg.Roots.FileStateDir)
	if err != nil {
		return "", err
	}
	var values map[string]any
	var secrets []string
	if strings.TrimSpace(t.cfg.Roots.FileStateDir) != "" {
		store := plugins.NewStore(t.cfg.Roots.FileStateDir)
		values, secrets, _, _ = store.ResolveRuntimeConfig(ctx, p)
	}
	initCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	host, err := pluginjs.Start(ctx, pluginjs.Options{
		Plugin:        p,
		Entry:         p.Tools.Entry,
		RequiredHook:  "execute",
		StateFile:     "tools_state.json",
		Config:        values,
		RedactSecrets: secrets,
		InitContext:   initCtx,
		ImageOp:       t.imageOp(ctx, p),
	})
	if err != nil {
		return "", err
	}
	defer host.Close()

	raw, err := host.CallHookRaw(ctx, "execute", map[string]any{
		"name":       t.meta.Name,
		"args":       normalized,
		"session_id": t.cfg.Scope.ConversationID,
	})
	if err != nil {
		var jsThrow *pluginjs.JSThrowError
		if errors.As(err, &jsThrow) && strings.TrimSpace(jsThrow.Message) != "" {
			return "", errors.New(strings.TrimSpace(jsThrow.Message))
		}
		return "", err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(trimmed, &s) == nil {
			return s, nil
		}
	}
	return string(trimmed), nil
}

func (t *studioTool) imageOp(callCtx context.Context, p *plugins.Plugin) pluginjs.ImageOpFunc {
	return func(ctx context.Context, op string, raw json.RawMessage) (any, int, error) {
		// Preserve workspace_dir attached to the tool's callCtx.
		roots := pathroots.Resolve(callCtx, t.cfg.Roots)
		switch strings.TrimSpace(op) {
		case "status":
			return RouteStatus{
				Configured: t.cfg.Client != nil && strings.TrimSpace(t.cfg.Model) != "",
				Profile:    strings.TrimSpace(t.cfg.Profile),
				Provider:   strings.TrimSpace(t.cfg.Provider),
				Model:      strings.TrimSpace(t.cfg.Model),
			}, 0, nil
		case "generate":
			return execGenerate(ctx, t.cfg, roots, p, raw)
		case "edit":
			return execEdit(ctx, t.cfg, roots, p, raw)
		case "history":
			return readHistory(p, RouteStatus{
				Configured: t.cfg.Client != nil && strings.TrimSpace(t.cfg.Model) != "",
				Profile:    strings.TrimSpace(t.cfg.Profile),
				Provider:   strings.TrimSpace(t.cfg.Provider),
				Model:      strings.TrimSpace(t.cfg.Model),
			}, roots, raw), 0, nil
		case "clear_history":
			if err := clearHistory(p, RouteStatus{
				Configured: t.cfg.Client != nil && strings.TrimSpace(t.cfg.Model) != "",
				Profile:    strings.TrimSpace(t.cfg.Profile),
				Provider:   strings.TrimSpace(t.cfg.Provider),
				Model:      strings.TrimSpace(t.cfg.Model),
			}); err != nil {
				return nil, http.StatusInternalServerError, err
			}
			return map[string]any{"cleared": true}, 0, nil
		default:
			return nil, http.StatusBadRequest, fmt.Errorf("unknown image operation %q", op)
		}
	}
}

// CanvasImageOp builds the `HTTPHandlerOptions.ImageOp` callback for Canvas JS actions (`refresh`,
// `preview`, `generate`, `edit`, `clear_history`) of plugins declaring the `"image"` capability.
func CanvasImageOp(resolveFn func(p *plugins.Plugin) CanvasConfig) func(ctx context.Context, p *plugins.Plugin, op string, raw json.RawMessage) (any, int, error) {
	return func(ctx context.Context, p *plugins.Plugin, op string, raw json.RawMessage) (any, int, error) {
		var cfg CanvasConfig
		if resolveFn != nil {
			cfg = resolveFn(p)
		}
		roots := pathroots.Resolve(ctx, cfg.Roots)
		switch strings.TrimSpace(op) {
		case "status":
			return cfg.Status, 0, nil
		case "history":
			return readHistory(p, cfg.Status, roots, raw), 0, nil
		case "clear_history":
			if err := clearHistory(p, cfg.Status); err != nil {
				return nil, http.StatusInternalServerError, err
			}
			return map[string]any{"cleared": true}, 0, nil
		case "generate":
			toolCfg, statusCode, err := resolveCanvasToolConfig(cfg, true)
			if err != nil {
				return nil, statusCode, err
			}
			return execGenerate(ctx, toolCfg, roots, p, raw)
		case "edit":
			toolCfg, statusCode, err := resolveCanvasToolConfig(cfg, false)
			if err != nil {
				return nil, statusCode, err
			}
			return execEdit(ctx, toolCfg, roots, p, raw)
		default:
			return nil, http.StatusBadRequest, fmt.Errorf("unknown image operation %q", op)
		}
	}
}

func resolveCanvasToolConfig(cfg CanvasConfig, isGenerate bool) (ToolConfig, int, error) {
	studio := ResolveStudioSettings(cfg.Roots.FileStateDir)
	if !studio.PluginEnabled {
		return ToolConfig{}, http.StatusBadRequest, errors.New("image-studio plugin is disabled")
	}
	if isGenerate {
		if !studio.GenerateEnabled || !cfg.GenerateEnabled {
			return ToolConfig{}, http.StatusBadRequest, errors.New("image generation is disabled in Image Studio settings")
		}
	} else {
		if !studio.EditEnabled || !cfg.EditEnabled {
			return ToolConfig{}, http.StatusBadRequest, errors.New("image editing is disabled in Image Studio settings")
		}
	}
	if !cfg.Status.Configured || strings.TrimSpace(cfg.Status.Model) == "" {
		if msg := strings.TrimSpace(cfg.Status.Error); msg != "" {
			return ToolConfig{}, http.StatusBadRequest, errors.New(msg)
		}
		return ToolConfig{}, http.StatusBadRequest, errors.New("no image model configured — set the Image route in Settings › Models")
	}
	if strings.TrimSpace(cfg.Roots.FileCacheDir) == "" && strings.TrimSpace(cfg.Roots.WorkspaceDir) == "" {
		return ToolConfig{}, http.StatusBadRequest, errors.New("file_cache_dir is not configured")
	}
	client := cfg.Client
	if client == nil && cfg.NewClient != nil {
		var err error
		client, err = cfg.NewClient()
		if err != nil {
			return ToolConfig{}, http.StatusBadRequest, err
		}
	}
	if client == nil {
		return ToolConfig{}, http.StatusBadRequest, errors.New("no image model configured — set the Image route in Settings › Models")
	}
	return ToolConfig{
		GenerateEnabled: cfg.GenerateEnabled && studio.GenerateEnabled,
		EditEnabled:     cfg.EditEnabled && studio.EditEnabled,
		Client:          client,
		Profile:         strings.TrimSpace(cfg.Status.Profile),
		Provider:        strings.TrimSpace(cfg.Status.Provider),
		Model:           strings.TrimSpace(cfg.Status.Model),
		Options:         cloneImageProviderOptions(cfg.Options),
		Roots:           cfg.Roots,
		Session:         cfg.Session,
		Scope:           cfg.Scope,
	}, 0, nil
}

type toolResult struct {
	Image         toolResultImage `json:"image"`
	Model         string          `json:"model,omitempty"`
	Provider      string          `json:"provider,omitempty"`
	EntryID       string          `json:"entry_id,omitempty"`
	ActiveImageID string          `json:"active_image_id,omitempty"`
	Usage         llm.Usage       `json:"usage"`
}

type toolResultImage struct {
	Path          string `json:"path"`
	MIMEType      string `json:"mime_type"`
	Bytes         int    `json:"bytes"`
	RevisedPrompt string `json:"revised_prompt,omitempty"`
}

func execGenerate(ctx context.Context, cfg ToolConfig, roots pathroots.PathRoots, p *plugins.Plugin, raw json.RawMessage) (any, int, error) {
	var params map[string]any
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, http.StatusBadRequest, err
		}
	}
	prompt, err := imagePromptParam(params)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	resp, err := cfg.Client.GenerateImage(ctx, llm.ImageRequest{
		Provider: strings.TrimSpace(cfg.Provider),
		Model:    strings.TrimSpace(cfg.Model),
		Prompt:   prompt,
		Options:  cloneImageProviderOptions(cfg.Options),
	})
	if err != nil {
		return nil, 0, err
	}
	outputPath, displayPath, err := resolveImageOutputPath(roots, stringParam(params, "output_path"), resp.Image.MIMEType)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	if err := writeImageOutput(outputPath, resp.Image.Data); err != nil {
		return nil, 0, err
	}
	activeID, err := recordImageSessionOutput(cfg.Session, cfg.Scope, roots, displayPath, resp.Image.MIMEType, len(resp.Image.Data), ToolGenerate, "")
	if err != nil {
		return nil, 0, err
	}
	entryID := nonEmptyID(activeID)
	recordGalleryEntry(p, cfg, roots, GalleryEntry{
		ID:            entryID,
		Path:          displayPath,
		MIMEType:      resp.Image.MIMEType,
		Bytes:         len(resp.Image.Data),
		Source:        ToolGenerate,
		Prompt:        prompt,
		RevisedPrompt: resp.Image.RevisedPrompt,
		Provider:      strings.TrimSpace(cfg.Provider),
		Model:         strings.TrimSpace(cfg.Model),
		SessionID:     strings.TrimSpace(cfg.Scope.ConversationID),
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
	})
	return toolResult{
		Image: toolResultImage{
			Path:          displayPath,
			MIMEType:      resp.Image.MIMEType,
			Bytes:         len(resp.Image.Data),
			RevisedPrompt: resp.Image.RevisedPrompt,
		},
		Model:         strings.TrimSpace(cfg.Model),
		Provider:      strings.TrimSpace(cfg.Provider),
		Usage:         resp.Usage,
		EntryID:       entryID,
		ActiveImageID: activeID,
	}, 0, nil
}

func execEdit(ctx context.Context, cfg ToolConfig, roots pathroots.PathRoots, p *plugins.Plugin, raw json.RawMessage) (any, int, error) {
	var params map[string]any
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, http.StatusBadRequest, err
		}
	}
	prompt, err := imagePromptParam(params)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	inputPath, parentID, err := resolveEditInputPath(cfg, p, roots, params)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	input, err := readImageInput(roots, inputPath)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	resp, err := cfg.Client.EditImage(ctx, llm.ImageEditRequest{
		Provider: strings.TrimSpace(cfg.Provider),
		Model:    strings.TrimSpace(cfg.Model),
		Prompt:   prompt,
		Image:    input,
		Options:  cloneImageProviderOptions(cfg.Options),
	})
	if err != nil {
		return nil, 0, err
	}
	outputPath, displayPath, err := resolveImageOutputPath(roots, stringParam(params, "output_path"), resp.Image.MIMEType)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	if err := writeImageOutput(outputPath, resp.Image.Data); err != nil {
		return nil, 0, err
	}
	activeID, err := recordImageSessionOutput(cfg.Session, cfg.Scope, roots, displayPath, resp.Image.MIMEType, len(resp.Image.Data), ToolEdit, parentID)
	if err != nil {
		return nil, 0, err
	}
	var parents []string
	if strings.TrimSpace(parentID) != "" {
		parents = []string{strings.TrimSpace(parentID)}
	}
	entryID := nonEmptyID(activeID)
	recordGalleryEntry(p, cfg, roots, GalleryEntry{
		ID:            entryID,
		Path:          displayPath,
		MIMEType:      resp.Image.MIMEType,
		Bytes:         len(resp.Image.Data),
		Source:        ToolEdit,
		ParentIDs:     parents,
		Prompt:        prompt,
		RevisedPrompt: resp.Image.RevisedPrompt,
		Provider:      strings.TrimSpace(cfg.Provider),
		Model:         strings.TrimSpace(cfg.Model),
		SessionID:     strings.TrimSpace(cfg.Scope.ConversationID),
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
	})
	return toolResult{
		Image: toolResultImage{
			Path:          displayPath,
			MIMEType:      resp.Image.MIMEType,
			Bytes:         len(resp.Image.Data),
			RevisedPrompt: resp.Image.RevisedPrompt,
		},
		Model:         strings.TrimSpace(cfg.Model),
		Provider:      strings.TrimSpace(cfg.Provider),
		Usage:         resp.Usage,
		EntryID:       entryID,
		ActiveImageID: activeID,
	}, 0, nil
}

func nonEmptyID(id string) string {
	if strings.TrimSpace(id) != "" {
		return strings.TrimSpace(id)
	}
	return "img_" + shortImageID()
}

func recordGalleryEntry(p *plugins.Plugin, cfg ToolConfig, roots pathroots.PathRoots, entry GalleryEntry) {
	if p == nil || strings.TrimSpace(p.DataDir) == "" {
		return
	}
	entry = cleanGalleryEntryForDisk(entry)
	galleryMu.Lock()
	defer galleryMu.Unlock()
	galleryPath := filepath.Join(p.DataDir, galleryFileName)
	var items []GalleryEntry
	if data, err := os.ReadFile(galleryPath); err == nil {
		_ = json.Unmarshal(data, &items)
	}
	for i := range items {
		items[i] = cleanGalleryEntryForDisk(items[i])
	}
	items = append([]GalleryEntry{entry}, items...)
	if len(items) > maxGalleryItems {
		items = items[:maxGalleryItems]
	}
	if raw, err := json.MarshalIndent(items, "", "  "); err == nil {
		_ = fsstore.WriteTextAtomic(galleryPath, string(raw), fsstore.FileOptions{DirPerm: 0o700, FilePerm: 0o600})
	}
	syncCanvasStateLocked(p.DataDir, RouteStatus{
		Configured: cfg.Client != nil && strings.TrimSpace(cfg.Model) != "",
		Profile:    strings.TrimSpace(cfg.Profile),
		Provider:   strings.TrimSpace(cfg.Provider),
		Model:      strings.TrimSpace(cfg.Model),
	}, roots, items)
}

func readHistory(p *plugins.Plugin, status RouteStatus, roots pathroots.PathRoots, raw json.RawMessage) map[string]any {
	limit := maxGalleryItems
	previewID := ""
	if len(bytes.TrimSpace(raw)) > 0 {
		var req struct {
			Limit     int    `json:"limit"`
			PreviewID string `json:"preview_id"`
		}
		if json.Unmarshal(raw, &req) == nil {
			if req.Limit > 0 && req.Limit < limit {
				limit = req.Limit
			}
			previewID = strings.TrimSpace(req.PreviewID)
		}
	}
	items := []GalleryEntry{}
	if p != nil && strings.TrimSpace(p.DataDir) != "" {
		galleryMu.Lock()
		data, err := os.ReadFile(filepath.Join(p.DataDir, galleryFileName))
		galleryMu.Unlock()
		if err == nil {
			_ = json.Unmarshal(data, &items)
		}
	}
	if len(items) > limit {
		items = items[:limit]
	}
	projected := projectGalleryEntries(roots, items, previewID)
	return map[string]any{
		"status": status,
		"items":  projected,
	}
}

func clearHistory(p *plugins.Plugin, status RouteStatus) error {
	if p == nil || strings.TrimSpace(p.DataDir) == "" {
		return nil
	}
	galleryMu.Lock()
	defer galleryMu.Unlock()
	galleryPath := filepath.Join(p.DataDir, galleryFileName)
	if err := fsstore.WriteTextAtomic(galleryPath, "[]", fsstore.FileOptions{DirPerm: 0o700, FilePerm: 0o600}); err != nil {
		return err
	}
	syncCanvasStateLocked(p.DataDir, status, pathroots.PathRoots{}, []GalleryEntry{})
	return nil
}

func syncCanvasStateLocked(dataDir string, status RouteStatus, roots pathroots.PathRoots, items []GalleryEntry) {
	previewID := ""
	if len(items) > 0 {
		previewID = "first"
	}
	projected := projectGalleryEntries(roots, items, previewID)
	payload := map[string]any{
		"status":       status,
		"items":        projected,
		"refreshed_at": time.Now().UTC().Format(time.RFC3339),
	}
	if raw, err := marshalBoundedCanvasState(payload); err == nil {
		_ = fsstore.WriteTextAtomic(filepath.Join(dataDir, plugins.CanvasStateFile), string(raw), fsstore.FileOptions{DirPerm: 0o700, FilePerm: 0o600})
	}
}

func resolveEditInputPath(cfg ToolConfig, p *plugins.Plugin, roots pathroots.PathRoots, params map[string]any) (string, string, error) {
	inputPath := stringParam(params, "input_path")
	if inputPath != "" {
		return inputPath, lookupGalleryParentID(p, roots, inputPath), nil
	}
	if !boolParam(params, "use_active_image") {
		return "", "", fmt.Errorf("missing required param: input_path")
	}
	if cfg.Session == nil || cfg.Scope.Empty() {
		return "", "", fmt.Errorf("active image is not available for this session")
	}
	active, err := cfg.Session.Active(cfg.Scope, roots)
	if err != nil {
		if errors.Is(err, imagesession.ErrActiveImageMissing) {
			return "", "", fmt.Errorf("active image file is missing")
		}
		return "", "", err
	}
	if active == nil || strings.TrimSpace(active.Path) == "" {
		return "", "", fmt.Errorf("active image is not available for this session")
	}
	return active.Path, strings.TrimSpace(active.ID), nil
}

func lookupGalleryParentID(p *plugins.Plugin, roots pathroots.PathRoots, inputPath string) string {
	if p == nil || strings.TrimSpace(p.DataDir) == "" {
		return ""
	}
	normInput := filepath.ToSlash(strings.TrimSpace(inputPath))
	inputAbs, inputErr := resolveImageInputPath(roots, inputPath)
	galleryMu.Lock()
	data, err := os.ReadFile(filepath.Join(p.DataDir, galleryFileName))
	galleryMu.Unlock()
	if err != nil {
		return ""
	}
	var items []GalleryEntry
	if json.Unmarshal(data, &items) != nil {
		return ""
	}
	for _, item := range items {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		if filepath.ToSlash(strings.TrimSpace(item.Path)) == normInput {
			return id
		}
		if inputErr == nil && inputAbs != "" {
			if itemAbs, err := resolveImageInputPath(roots, item.Path); err == nil && filepath.Clean(itemAbs) == filepath.Clean(inputAbs) {
				return id
			}
		}
	}
	return ""
}

func recordImageSessionOutput(store *imagesession.Store, scope imagesession.Scope, roots pathroots.PathRoots, displayPath string, mimeType string, bytesLen int, source string, parentID string) (string, error) {
	if store == nil || scope.Empty() {
		return "", nil
	}
	var parentIDs []string
	if strings.TrimSpace(parentID) != "" {
		parentIDs = []string{strings.TrimSpace(parentID)}
	}
	rec, err := store.Record(scope, roots, imagesession.ImageRecord{
		Path:      filepath.ToSlash(strings.TrimSpace(displayPath)),
		MIMEType:  strings.TrimSpace(mimeType),
		Bytes:     bytesLen,
		Source:    strings.TrimSpace(source),
		ParentIDs: parentIDs,
	})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(rec.ID), nil
}

func imagePromptParam(params map[string]any) (string, error) {
	prompt := stringParam(params, "prompt")
	if prompt == "" {
		return "", fmt.Errorf("missing required param: prompt")
	}
	if len(prompt) > maxPromptBytes {
		return "", fmt.Errorf("prompt too large (%d bytes > %d max)", len(prompt), maxPromptBytes)
	}
	return prompt, nil
}

func stringParam(params map[string]any, name string) string {
	if params == nil {
		return ""
	}
	raw, _ := params[name].(string)
	return strings.TrimSpace(raw)
}

func boolParam(params map[string]any, name string) bool {
	if params == nil {
		return false
	}
	raw, ok := params[name]
	if !ok {
		return false
	}
	switch v := raw.(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "true")
	default:
		return false
	}
}

func detectPathAlias(userPath string) (string, string) {
	trimmed := strings.TrimLeft(userPath, "/\\")
	lower := strings.ToLower(trimmed)
	prefixes := []struct {
		Alias  string
		Prefix string
	}{
		{Alias: "workspace_dir", Prefix: "workspace_dir/"},
		{Alias: "workspace_dir", Prefix: "workspace_dir\\"},
		{Alias: "file_cache_dir", Prefix: "file_cache_dir/"},
		{Alias: "file_cache_dir", Prefix: "file_cache_dir\\"},
		{Alias: "file_state_dir", Prefix: "file_state_dir/"},
		{Alias: "file_state_dir", Prefix: "file_state_dir\\"},
	}
	switch lower {
	case "workspace_dir":
		return "workspace_dir", ""
	case "file_cache_dir":
		return "file_cache_dir", ""
	case "file_state_dir":
		return "file_state_dir", ""
	}
	for _, item := range prefixes {
		if !strings.HasPrefix(lower, item.Prefix) {
			continue
		}
		return item.Alias, strings.TrimLeft(trimmed[len(item.Prefix):], "/\\")
	}
	return "", userPath
}

func resolveAliasedPath(roots pathroots.PathRoots, alias string, rest string, requireLeaf bool) (string, error) {
	base := strings.TrimSpace(roots.BaseDir(alias))
	if base == "" {
		return "", fmt.Errorf("base dir %s is not configured", alias)
	}
	baseAbs, err := filepath.Abs(pathutil.ExpandHomePath(base))
	if err != nil {
		return "", err
	}
	rest = strings.TrimLeft(strings.TrimSpace(rest), "/\\")
	if rest == "" {
		if requireLeaf {
			return "", fmt.Errorf("invalid path: alias requires a relative file path (for example: %s/images/out.png)", alias)
		}
		return baseAbs, nil
	}
	candidate := filepath.Join(baseAbs, rest)
	candAbs, err := filepath.Abs(candidate)
	if err != nil {
		return "", err
	}
	if !pathutil.IsWithinDir(baseAbs, candAbs) {
		return "", fmt.Errorf("refusing to access outside allowed base dir %s", alias)
	}
	return candAbs, nil
}

func readImageInput(roots pathroots.PathRoots, rawPath string) (llm.ImageInput, error) {
	if strings.TrimSpace(rawPath) == "" {
		return llm.ImageInput{}, fmt.Errorf("missing required param: input_path")
	}
	p, err := resolveImageInputPath(roots, rawPath)
	if err != nil {
		return llm.ImageInput{}, err
	}
	p, err = resolveImageRealPath(roots, p)
	if err != nil {
		return llm.ImageInput{}, err
	}
	info, err := os.Stat(p)
	if err != nil {
		return llm.ImageInput{}, err
	}
	if info.IsDir() {
		return llm.ImageInput{}, fmt.Errorf("input path is a directory: %s", p)
	}
	if info.Size() <= 0 {
		return llm.ImageInput{}, fmt.Errorf("input image is empty: %s", p)
	}
	if info.Size() > maxInputBytes {
		return llm.ImageInput{}, fmt.Errorf("input image too large (%d bytes > %d max)", info.Size(), maxInputBytes)
	}
	mimeType := imagemime.FromPath(p)
	if imageExtensionForMIMEType(mimeType) == "" {
		return llm.ImageInput{}, fmt.Errorf("input image format is not supported: %s", filepath.Ext(p))
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return llm.ImageInput{}, err
	}
	return llm.ImageInput{
		Filename: filepath.Base(p),
		MIMEType: mimeType,
		Data:     data,
	}, nil
}

func resolveImageInputPath(roots pathroots.PathRoots, rawPath string) (string, error) {
	roots = pathroots.New(roots.WorkspaceDir, roots.FileCacheDir, roots.FileStateDir)
	rawPath = pathutil.ExpandHomePath(strings.TrimSpace(rawPath))
	if alias, rest := detectPathAlias(rawPath); alias != "" {
		if alias == "file_state_dir" {
			return "", fmt.Errorf("image input path cannot use file_state_dir")
		}
		return resolveAliasedPath(roots, alias, rest, true)
	}
	if filepath.IsAbs(rawPath) {
		return resolveImageAbsPath(roots, rawPath, false)
	}
	alias := "file_cache_dir"
	if strings.TrimSpace(roots.WorkspaceDir) != "" {
		alias = "workspace_dir"
	}
	return resolveAliasedPath(roots, alias, rawPath, true)
}

func resolveImageRealPath(roots pathroots.PathRoots, p string) (string, error) {
	roots = pathroots.New(roots.WorkspaceDir, roots.FileCacheDir, roots.FileStateDir)
	pathAbs, err := filepath.Abs(filepath.Clean(p))
	if err != nil {
		return "", err
	}
	realPath, err := filepath.EvalSymlinks(pathAbs)
	if err != nil {
		return "", err
	}
	realPath, err = filepath.Abs(realPath)
	if err != nil {
		return "", err
	}
	for _, base := range []string{roots.WorkspaceDir, roots.FileCacheDir} {
		base = strings.TrimSpace(base)
		if base == "" {
			continue
		}
		baseAbs, err := filepath.Abs(base)
		if err != nil {
			continue
		}
		baseReal, err := filepath.EvalSymlinks(baseAbs)
		if err != nil {
			baseReal = baseAbs
		}
		baseReal = filepath.Clean(baseReal)
		if pathutil.IsWithinDir(baseReal, realPath) || baseReal == filepath.Clean(realPath) {
			return realPath, nil
		}
	}
	return "", fmt.Errorf("refusing image path outside workspace_dir or file_cache_dir: %s", pathAbs)
}

func resolveImageOutputPath(roots pathroots.PathRoots, rawPath string, mimeType string) (string, string, error) {
	roots = pathroots.New(roots.WorkspaceDir, roots.FileCacheDir, roots.FileStateDir)
	ext := imageExtensionForMIMEType(mimeType)
	if ext == "" {
		return "", "", fmt.Errorf("output image MIME type is not supported: %s", mimeType)
	}
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		base := strings.TrimSpace(roots.FileCacheDir)
		if base == "" {
			return "", "", fmt.Errorf("file_cache_dir is not configured")
		}
		name := time.Now().UTC().Format("20060102-150405") + "-" + shortImageID() + ext
		out := filepath.Join(base, "images", name)
		return out, filepath.ToSlash(filepath.Join("file_cache_dir", "images", name)), nil
	}
	rawPath = pathutil.ExpandHomePath(rawPath)
	if alias, rest := detectPathAlias(rawPath); alias != "" {
		if alias == "file_state_dir" {
			return "", "", fmt.Errorf("image output path cannot use file_state_dir")
		}
		normRest, err := normalizeOutputLeaf(rest, ext)
		if err != nil {
			return "", "", err
		}
		out, err := resolveAliasedPath(roots, alias, normRest, true)
		if err != nil {
			return "", "", err
		}
		return out, filepath.ToSlash(filepath.Join(alias, normRest)), nil
	}
	normPath, err := normalizeOutputLeaf(rawPath, ext)
	if err != nil {
		return "", "", err
	}
	if filepath.IsAbs(normPath) {
		out, err := resolveImageAbsPath(roots, normPath, true)
		if err != nil {
			return "", "", err
		}
		return out, displayImagePath(roots, out), nil
	}
	base := strings.TrimSpace(roots.FileCacheDir)
	if base == "" {
		return "", "", fmt.Errorf("file_cache_dir is not configured")
	}
	rel := filepath.Join("images", strings.TrimLeft(normPath, "/\\"))
	out, err := resolveAliasedPath(roots, "file_cache_dir", rel, true)
	if err != nil {
		return "", "", err
	}
	return out, filepath.ToSlash(filepath.Join("file_cache_dir", rel)), nil
}

func normalizeOutputLeaf(p string, expectedExt string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", fmt.Errorf("missing output path")
	}
	currentExt := strings.ToLower(filepath.Ext(p))
	if currentExt == "" {
		return p + expectedExt, nil
	}
	if expectedExt == ".jpg" && (currentExt == ".jpg" || currentExt == ".jpeg") {
		return p, nil
	}
	if currentExt != expectedExt {
		return strings.TrimSuffix(p, currentExt) + expectedExt, nil
	}
	return p, nil
}

func imageExtensionForMIMEType(mimeType string) string {
	switch imagemime.Normalize(mimeType) {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	default:
		return ""
	}
}

func resolveImageAbsPath(roots pathroots.PathRoots, rawPath string, forWrite bool) (string, error) {
	pathAbs, err := filepath.Abs(filepath.Clean(rawPath))
	if err != nil {
		return "", err
	}
	for _, base := range []string{roots.WorkspaceDir, roots.FileCacheDir} {
		base = strings.TrimSpace(base)
		if base == "" {
			continue
		}
		baseAbs, err := filepath.Abs(base)
		if err != nil {
			continue
		}
		if pathutil.IsWithinDir(baseAbs, pathAbs) || filepath.Clean(baseAbs) == filepath.Clean(pathAbs) {
			if forWrite && filepath.Clean(baseAbs) == filepath.Clean(pathAbs) {
				return "", fmt.Errorf("invalid output path: base directory is not a file path")
			}
			return pathAbs, nil
		}
	}
	return "", fmt.Errorf("refusing image path outside workspace_dir or file_cache_dir: %s", pathAbs)
}

func writeImageOutput(p string, data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("output image is empty")
	}
	if int64(len(data)) > maxOutputBytes {
		return fmt.Errorf("output image too large (%d bytes > %d max)", len(data), maxOutputBytes)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	if st, err := os.Lstat(p); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to write image to symlink: %s", p)
		}
		if st.IsDir() {
			return fmt.Errorf("image output path is a directory: %s", p)
		}
	}
	return os.WriteFile(p, data, 0o600)
}

func displayImagePath(roots pathroots.PathRoots, p string) string {
	pathAbs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	for _, item := range []struct {
		alias string
		base  string
	}{
		{alias: "workspace_dir", base: roots.WorkspaceDir},
		{alias: "file_cache_dir", base: roots.FileCacheDir},
	} {
		base := strings.TrimSpace(item.base)
		if base == "" {
			continue
		}
		baseAbs, err := filepath.Abs(base)
		if err != nil || !pathutil.IsWithinDir(baseAbs, pathAbs) {
			continue
		}
		rel, err := filepath.Rel(baseAbs, pathAbs)
		if err != nil {
			continue
		}
		return filepath.ToSlash(filepath.Join(item.alias, rel))
	}
	return p
}

func shortImageID() string {
	id := strings.ReplaceAll(uuid.NewString(), "-", "")
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func cloneImageProviderOptions(in llm.ImageProviderOptions) llm.ImageProviderOptions {
	cloneMap := func(m map[string]any) map[string]any {
		if len(m) == 0 {
			return nil
		}
		out := make(map[string]any, len(m))
		for k, v := range m {
			if k = strings.TrimSpace(k); k != "" {
				out[k] = v
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	return llm.ImageProviderOptions{
		OpenAI:     cloneMap(in.OpenAI),
		Gemini:     cloneMap(in.Gemini),
		Cloudflare: cloneMap(in.Cloudflare),
	}
}
