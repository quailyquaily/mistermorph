package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/internal/secref"
)

// installTimeout bounds an install or update asked for over HTTP (a git clone or fetch).
const installTimeout = 2 * time.Minute

// MaxArchiveUploadRequestBytes is the HTTP request body limit for POST /settings/plugins/preview-archive
// (32 MiB ZIP archive plus multipart framing overhead).
const MaxArchiveUploadRequestBytes = 34 << 20

// HTTPHandlerOptions set up the routes the Console's Plugins page calls.
type HTTPHandlerOptions struct {
	StateDir string
	// Active reports whether runs use plugins (the plugins.enabled setting); nil means they do.
	Active func() bool
	// StartTask starts the task of a canvas action that has no command; nil where no task can be started.
	StartTask    CanvasTaskFunc
	OSStore      secref.OSStore
	SecretSource secref.Source
	// Workspace finds a chat's workspace, for the plugins that declare the "workspace" capability;
	// nil where chats have none.
	Workspace CanvasWorkspaceFunc
	// LegacyConfigKeys names the settings of a plugin that are set outside its own config: an older
	// config key or environment variable the runtime still reads for it. Each is listed as set and
	// is not missing; nil where there is none.
	LegacyConfigKeys func(p *Plugin) []string
	// OnChange runs after a plugin is installed, updated, removed, enabled/disabled, or reconfigured.
	OnChange func()
	// ConfigFallback gives the values a plugin's settings take from outside its own configuration
	// (settings from before it was a plugin), for the settings its owner has not saved. Such a
	// setting is listed as set: a secret as configured, without its value. Nil where there are none.
	ConfigFallback func(ctx context.Context, store *Store, p *Plugin) map[string]any
	// AfterLogout runs when a channel plugin's sign-out has cleared its settings, before OnChange:
	// for a channel whose older config keys would otherwise stand in for the cleared ones
	// (ConfigFallback). Its error fails the request. Nil where there is nothing more to clear.
	AfterLogout func(ctx context.Context, p *Plugin) error
	// ModelsCatalog supplies the active priced model catalog for plugins declaring the "models"
	// capability (`host.models.catalog()`); nil falls back to uniai's default pricing catalog.
	ModelsCatalog func(ctx context.Context) (any, error)
	// ImageOp handles `host.image.*` calls for Canvas actions of plugins declaring the "image" capability.
	ImageOp func(ctx context.Context, p *Plugin, op string, raw json.RawMessage) (any, int, error)
}

// HTTPHandler serves the installed plugins of one state folder.
type HTTPHandler struct {
	store     *Store
	active    func() bool
	start     CanvasTaskFunc
	workspace CanvasWorkspaceFunc
	onChange  func()
	fallback  func(ctx context.Context, store *Store, p *Plugin) map[string]any
	// legacyConfigKeys names a plugin's settings that are set outside its own config.
	legacyConfigKeys func(p *Plugin) []string
	afterLogout      func(ctx context.Context, p *Plugin) error
	// logins are the channel sign-ins that were started and have not ended (channel_login.go).
	logins *loginSessions
	// One change at a time: each rewrites the index.
	mu sync.Mutex
}

// NewHTTPHandler is the handler for opts.StateDir.
func NewHTTPHandler(opts HTTPHandlerOptions) *HTTPHandler {
	store := NewStore(strings.TrimSpace(opts.StateDir))
	if opts.OSStore != nil || opts.SecretSource != nil {
		store.WithSecretStore(opts.OSStore, opts.SecretSource)
	}
	if opts.ModelsCatalog != nil {
		store.WithModelsCatalog(opts.ModelsCatalog)
	}
	if opts.ImageOp != nil {
		store.WithImageOp(opts.ImageOp)
	}
	return &HTTPHandler{
		store:            store,
		active:           opts.Active,
		start:            opts.StartTask,
		workspace:        opts.Workspace,
		onChange:         opts.OnChange,
		fallback:         opts.ConfigFallback,
		legacyConfigKeys: opts.LegacyConfigKeys,
		afterLogout:      opts.AfterLogout,
		logins:           newLoginSessions(),
	}
}

// Routes are the paths under a settings prefix, for the servers that register them.
func (h *HTTPHandler) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"/plugins/logo":                     h.Logo,
		"/settings/plugins":                 h.List,
		"/settings/plugins/preview":         h.Preview,
		"/settings/plugins/preview-archive": h.PreviewArchive,
		"/settings/plugins/install":         h.Install,
		"/settings/plugins/update":          h.Update,
		"/settings/plugins/remove":          h.Remove,
		"/settings/plugins/enable":          h.Enable,
		"/settings/plugins/config":          h.Config,
		"/settings/plugins/login/start":     h.LoginStart,
		"/settings/plugins/login/poll":      h.LoginPoll,
		"/settings/plugins/login/logout":    h.LoginLogout,
		"/settings/plugins/canvas":          h.Canvas,
		"/settings/plugins/canvas/state":    h.CanvasState,
		"/settings/plugins/canvas/context":  h.CanvasContext,
		"/settings/plugins/canvas/action":   h.CanvasAction,
	}
}

// SkillView is a skill as the page lists it.
type SkillView struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// View is an installed plugin as the page shows it.
type View struct {
	Record
	// ID is the identifier the plugin's developer gave it, and Title the name it is shown under.
	ID           string      `json:"id,omitempty"`
	Title        string      `json:"title,omitempty"`
	Version      string      `json:"version,omitempty"`
	Description  string      `json:"description,omitempty"`
	Logo         string      `json:"logo,omitempty"`
	LogoHash     string      `json:"logo_hash,omitempty"`
	LogoProblem  string      `json:"logo_problem,omitempty"`
	Capabilities []string    `json:"capabilities,omitempty"`
	Skills       []SkillView `json:"skills"`
	// Hooks are the events the plugin has commands for, by name.
	Hooks        []string `json:"hooks"`
	HookProblems []string `json:"hook_problems,omitempty"`
	// Skipped names what the plugin has that is not read.
	Skipped []string `json:"skipped,omitempty"`
	// MCPServers are the plugin's MCP servers, by name; MCPProblems names the ones left out.
	MCPServers  []string `json:"mcp_servers,omitempty"`
	MCPProblems []string `json:"mcp_problems,omitempty"`
	// Roles are the names of the roles the plugin's agent files make, and RoleSet the id of the
	// role set they are; Jobs are the titles of the scheduled jobs it offers (none is added by
	// installing).
	Roles   []string `json:"roles,omitempty"`
	RoleSet string   `json:"role_set,omitempty"`
	Jobs    []string `json:"jobs,omitempty"`
	// Canvas is the page the plugin's manifest claims; CanvasProblem says why a claim does not read.
	Canvas         *Canvas      `json:"canvas,omitempty"`
	CanvasProblem  string       `json:"canvas_problem,omitempty"`
	Channel        *ChannelSpec `json:"channel,omitempty"`
	ChannelProblem string       `json:"channel_problem,omitempty"`
	// Memory is the memory the plugin keeps; MemoryProblem says why a declaration was left out.
	Memory         *MemorySpec                  `json:"memory,omitempty"`
	MemoryProblem  string                       `json:"memory_problem,omitempty"`
	Tools          *ToolsSpec                   `json:"tools,omitempty"`
	ToolsProblem   string                       `json:"tools_problem,omitempty"`
	Service        *ServiceSpec                 `json:"service,omitempty"`
	ServiceProblem string                       `json:"service_problem,omitempty"`
	Reader         *ReaderSpec                  `json:"reader,omitempty"`
	ReaderProblem  string                       `json:"reader_problem,omitempty"`
	ConfigFields   []ConfigField                `json:"config_fields,omitempty"`
	Config         map[string]any               `json:"config,omitempty"`
	ConfigSecrets  map[string]SecretFieldStatus `json:"config_secrets,omitempty"`
	ConfigMissing  []string                     `json:"config_missing,omitempty"`
	ConfigProblem  string                       `json:"config_problem,omitempty"`
	// Error says why the plugin's folder could not be read; such a plugin does nothing.
	Error string `json:"error,omitempty"`
}

func (h *HTTPHandler) view(r Record) View {
	v := View{Record: r, Skills: []SkillView{}, Hooks: []string{}}
	// The skill folders a record names are its own business, not the page's.
	v.Record.Skills = nil
	p, err := h.store.Load(r)
	if err != nil {
		v.Error = err.Error()
		return v
	}
	v.ID, v.Title = p.ID, p.Title
	v.Version, v.Description, v.Skipped = p.Version, p.Description, p.Skipped
	v.Logo, v.LogoHash, v.LogoProblem = p.Logo, p.LogoHash, p.LogoProblem
	for _, server := range p.MCPServers {
		v.MCPServers = append(v.MCPServers, server.Name)
	}
	v.MCPProblems = p.MCPProblems
	for _, agent := range p.Agents {
		v.Roles = append(v.Roles, agent.Name)
	}
	if len(p.Agents) > 0 {
		v.RoleSet = RoleSetID(p.Name)
	}
	for _, job := range p.Jobs {
		v.Jobs = append(v.Jobs, job.Title)
	}
	v.Capabilities = append([]string(nil), p.Capabilities...)
	v.HookProblems = append([]string(nil), p.HookProblems...)
	v.Canvas, v.CanvasProblem = p.Canvas, p.CanvasProblem
	v.Channel, v.ChannelProblem = p.Channel, p.ChannelProblem
	v.Memory, v.MemoryProblem = p.Memory, p.MemoryProblem
	v.Tools, v.ToolsProblem = p.Tools, p.ToolsProblem
	v.Service, v.ServiceProblem = p.Service, p.ServiceProblem
	v.Reader, v.ReaderProblem = p.Reader, p.ReaderProblem
	v.ConfigFields, v.ConfigProblem = p.Config, p.ConfigProblem
	if len(p.Config) > 0 {
		snap := h.store.ConfigSnapshotOf(p)
		v.Config = snap.Values
		v.ConfigSecrets = snap.Secrets
		v.ConfigMissing = snap.Missing
		h.applyConfigFallback(&v, p)
		if h.legacyConfigKeys != nil {
			for _, key := range h.legacyConfigKeys(p) {
				if status, isSecret := v.ConfigSecrets[key]; isSecret && !status.Configured {
					v.ConfigSecrets[key] = SecretFieldStatus{Configured: true, Source: "legacy"}
				}
				v.ConfigMissing = slices.DeleteFunc(v.ConfigMissing, func(missing string) bool { return missing == key })
			}
			if len(v.ConfigMissing) == 0 {
				v.ConfigMissing = nil
			}
		}
	}
	for _, s := range p.Skills {
		v.Skills = append(v.Skills, SkillView{Name: s.Name, Description: s.Description})
	}
	for event, groups := range p.Hooks {
		if len(groups) > 0 {
			v.Hooks = append(v.Hooks, event)
		}
	}
	sort.Strings(v.Hooks)
	return v
}

// applyConfigFallback lists the settings that ConfigFallback fills as set.
func (h *HTTPHandler) applyConfigFallback(v *View, p *Plugin) {
	if h.fallback == nil {
		return
	}
	values := h.fallback(context.Background(), h.store, p)
	if len(values) == 0 {
		return
	}
	for _, field := range p.Config {
		value, ok := values[field.Key]
		if !ok {
			continue
		}
		if field.Type == ConfigTypeSecret {
			if status := v.ConfigSecrets[field.Key]; status.Configured {
				continue
			}
			if v.ConfigSecrets == nil {
				v.ConfigSecrets = map[string]SecretFieldStatus{}
			}
			v.ConfigSecrets[field.Key] = SecretFieldStatus{Configured: true, Source: "config"}
		} else {
			if v.Config == nil {
				v.Config = map[string]any{}
			}
			v.Config[field.Key] = value
		}
		v.ConfigMissing = slices.DeleteFunc(v.ConfigMissing, func(key string) bool { return key == field.Key })
	}
	if len(v.ConfigMissing) == 0 {
		v.ConfigMissing = nil
	}
}

func (h *HTTPHandler) writeList(w http.ResponseWriter, status int) {
	records, err := h.store.List()
	if err != nil {
		writeHTTPError(w, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]View, 0, len(records))
	for _, r := range records {
		items = append(items, h.view(r))
	}
	writeHTTPJSON(w, status, map[string]any{"ok": true, "active": h.active == nil || h.active(), "items": items})
}

// List serves GET /settings/plugins.
func (h *HTTPHandler) List(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	h.writeList(w, http.StatusOK)
}

// Logo serves GET /plugins/logo?name=<plugin>[&v=<hash>] or ?preview_id=<id>[&v=<hash>].
func (h *HTTPHandler) Logo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	query := r.URL.Query()
	name := strings.TrimSpace(query.Get("name"))
	previewID := strings.TrimSpace(query.Get("preview_id"))
	version := strings.TrimSpace(query.Get("v"))
	if (name == "" && previewID == "") || (name != "" && previewID != "") {
		writeHTTPError(w, http.StatusBadRequest, "specify exactly one of name or preview_id")
		return
	}

	var asset LogoAsset
	if name != "" {
		records, err := h.store.List()
		if err != nil {
			writeHTTPError(w, http.StatusInternalServerError, err.Error())
			return
		}
		idx, err := find(records, name)
		if err != nil {
			writeHTTPError(w, http.StatusNotFound, "plugin logo not found")
			return
		}
		p, err := h.store.Load(records[idx])
		if err != nil || p.Logo == "" {
			writeHTTPError(w, http.StatusNotFound, "plugin logo not found")
			return
		}
		validated, err := readLogoData(p.Root, p.Logo)
		if err != nil {
			writeHTTPError(w, http.StatusNotFound, "plugin logo not found")
			return
		}
		asset = LogoAsset{MIME: validated.MIME, Hash: validated.Hash, Data: validated.Data}
	} else {
		var ok bool
		asset, ok = h.store.LookupPreviewLogo(previewID)
		if !ok {
			writeHTTPError(w, http.StatusNotFound, "plugin logo not found")
			return
		}
	}

	etag := `"` + asset.Hash + `"`
	w.Header().Set("Content-Type", asset.MIME)
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("ETag", etag)
	if version != "" && version == asset.Hash {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	if ifNoneMatchMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(asset.Data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(asset.Data)
}

func ifNoneMatchMatches(headerVal, etag string) bool {
	if strings.TrimSpace(headerVal) == "" {
		return false
	}
	for _, part := range strings.Split(headerVal, ",") {
		candidate := strings.TrimSpace(part)
		if candidate == "*" {
			return true
		}
		candidate = strings.TrimPrefix(candidate, "W/")
		if candidate == etag {
			return true
		}
	}
	return false
}

// change runs one POST route: it decodes the body, applies fn and answers with the new list.
func (h *HTTPHandler) change(w http.ResponseWriter, r *http.Request, req any, fn func(ctx context.Context) error) {
	if r.Method != http.MethodPost {
		writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(req); err != nil {
		writeHTTPError(w, http.StatusBadRequest, "invalid json")
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), installTimeout)
	defer cancel()
	if err := fn(ctx); err != nil {
		writeHTTPError(w, http.StatusBadRequest, err.Error())
		return
	}
	if h.onChange != nil {
		h.onChange()
	}
	h.writeList(w, http.StatusOK)
}

// Preview serves POST /settings/plugins/preview with {"source": "..."} (or {"name": "..."} to
// preview an update of an installed git plugin): the plugin fetched and read, for the person to
// look at. It installs nothing.
func (h *HTTPHandler) Preview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Source string `json:"source"`
		Name   string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeHTTPError(w, http.StatusBadRequest, "invalid json")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), installTimeout)
	defer cancel()
	preview, err := h.store.Preview(ctx, InstallOptions{Source: req.Source, UpdateName: req.Name, FromPerson: true})
	if err != nil {
		writeHTTPError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeHTTPJSON(w, http.StatusOK, map[string]any{"ok": true, "preview": preview})
}

// PreviewArchive serves POST /settings/plugins/preview-archive: accepts a multipart/form-data
// upload (file field "file") or a raw application/zip body up to 32 MiB, stages it, and answers
// with {"ok": true, "preview": preview}.
func (h *HTTPHandler) PreviewArchive(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	data, filename, status, err := readArchiveUpload(w, r)
	if err != nil {
		writeHTTPError(w, status, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), installTimeout)
	defer cancel()
	preview, err := h.store.PreviewArchive(ctx, data, filename)
	if err != nil {
		writeHTTPError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeHTTPJSON(w, http.StatusOK, map[string]any{"ok": true, "preview": preview})
}

func readArchiveUpload(w http.ResponseWriter, r *http.Request) ([]byte, string, int, error) {
	mediaType, _, _ := mime.ParseMediaType(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.EqualFold(mediaType, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, MaxArchiveUploadRequestBytes)
		mr, err := r.MultipartReader()
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return nil, "", http.StatusRequestEntityTooLarge, errors.New("request body is too large")
			}
			return nil, "", http.StatusBadRequest, errors.New("invalid multipart form data")
		}
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				var maxErr *http.MaxBytesError
				if errors.As(err, &maxErr) {
					return nil, "", http.StatusRequestEntityTooLarge, errors.New("request body is too large")
				}
				return nil, "", http.StatusBadRequest, errors.New("invalid multipart upload")
			}
			if part.FormName() != "file" {
				_ = part.Close()
				continue
			}
			data, readErr := io.ReadAll(io.LimitReader(part, maxArchiveBytes+1))
			_ = part.Close()
			if readErr != nil {
				var maxErr *http.MaxBytesError
				if errors.As(readErr, &maxErr) {
					return nil, "", http.StatusRequestEntityTooLarge, errors.New("request body is too large")
				}
				return nil, "", http.StatusBadRequest, errors.New("failed to read uploaded file")
			}
			if len(data) > maxArchiveBytes {
				return nil, "", http.StatusRequestEntityTooLarge, errors.New("zip archive exceeds maximum size of 32 MiB")
			}
			return data, part.FileName(), http.StatusOK, nil
		}
		return nil, "", http.StatusBadRequest, errors.New("missing file field")
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxArchiveBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, "", http.StatusRequestEntityTooLarge, errors.New("zip archive exceeds maximum size of 32 MiB")
		}
		return nil, "", http.StatusBadRequest, errors.New("failed to read archive body")
	}
	filename := ""
	if disp := strings.TrimSpace(r.Header.Get("Content-Disposition")); disp != "" {
		if _, params, err := mime.ParseMediaType(disp); err == nil {
			filename = params["filename"]
		}
	}
	if filename == "" {
		filename = strings.TrimSpace(r.Header.Get("X-Filename"))
	}
	if filename == "" {
		filename = strings.TrimSpace(r.URL.Query().Get("filename"))
	}
	return data, filename, http.StatusOK, nil
}

// Install serves POST /settings/plugins/install with a preview the person said yes to:
// {"preview_id", "name", "source", "commit", "replace"?, "keep_enabled"?}, as
// /settings/plugins/preview gave them. Nothing is installed from a source alone.
func (h *HTTPHandler) Install(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PreviewID   string `json:"preview_id"`
		Name        string `json:"name"`
		Source      string `json:"source"`
		Commit      string `json:"commit"`
		Replace     bool   `json:"replace"`
		KeepEnabled bool   `json:"keep_enabled"`
	}
	h.change(w, r, &req, func(context.Context) error {
		_, err := h.store.InstallPreviewed(PreviewedInstall{
			PreviewID:   req.PreviewID,
			Name:        req.Name,
			Source:      req.Source,
			Commit:      req.Commit,
			Replace:     req.Replace,
			KeepEnabled: req.KeepEnabled,
		})
		return err
	})
}

// Update serves POST /settings/plugins/update with {"name": "..."}.
func (h *HTTPHandler) Update(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	h.change(w, r, &req, func(ctx context.Context) error { return h.store.Update(ctx, req.Name) })
}

// Remove serves POST /settings/plugins/remove with {"name": "..."}.
func (h *HTTPHandler) Remove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	h.change(w, r, &req, func(context.Context) error { return h.store.Remove(req.Name) })
}

// Enable serves POST /settings/plugins/enable with {"name": "...", "enabled": true}.
func (h *HTTPHandler) Enable(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string `json:"name"`
		Enabled bool   `json:"enabled"`
	}
	h.change(w, r, &req, func(context.Context) error { return h.store.SetEnabled(req.Name, req.Enabled) })
}

// Config serves POST /settings/plugins/config with {"name", "values"?, "secrets"?, "unset"?}.
func (h *HTTPHandler) Config(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Name    string            `json:"name"`
		Values  map[string]any    `json:"values"`
		Secrets map[string]string `json:"secrets"`
		Unset   []string          `json:"unset"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	dec.UseNumber()
	if err := dec.Decode(&req); err != nil {
		writeHTTPError(w, http.StatusBadRequest, "invalid json")
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), installTimeout)
	defer cancel()
	if err := h.store.SetConfig(ctx, req.Name, ConfigUpdate{
		Values:  req.Values,
		Secrets: req.Secrets,
		Unset:   req.Unset,
	}); err != nil {
		writeHTTPError(w, http.StatusBadRequest, err.Error())
		return
	}
	if h.onChange != nil {
		h.onChange()
	}
	h.writeList(w, http.StatusOK)
}

// loginRequest reads the body of one POST route of a channel plugin's sign-in.
func (h *HTTPHandler) loginRequest(w http.ResponseWriter, r *http.Request, req any) bool {
	if r.Method != http.MethodPost {
		writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(req); err != nil {
		writeHTTPError(w, http.StatusBadRequest, "invalid json")
		return false
	}
	return true
}

// lockedChange runs a change of a plugin's settings as the other routes do: one at a time.
func (h *HTTPHandler) lockedChange(fn func() error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return fn()
}

func writeLoginError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	var withStatus interface{ HTTPStatus() int }
	if errors.As(err, &withStatus) {
		status = withStatus.HTTPStatus()
	}
	writeHTTPError(w, status, err.Error())
}

// LoginStart serves POST /settings/plugins/login/start with {"name": "..."}: the channel module's
// loginStart runs, and the answer is what the person is shown:
// {"ok", "session_id", "mode", "qr_text"?, "auth_url"?, "user_code"?, "message"?, "expires_in_sec"}.
// The state loginStart returned is kept here under the session and never sent.
func (h *HTTPHandler) LoginStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !h.loginRequest(w, r, &req) {
		return
	}
	if h.active != nil && !h.active() {
		writeHTTPError(w, http.StatusNotFound, "plugins are switched off")
		return
	}
	start, err := h.store.LoginStart(r.Context(), req.Name)
	if err != nil {
		writeLoginError(w, err)
		return
	}
	id, err := h.logins.add(strings.TrimSpace(req.Name), start.State, time.Duration(start.ExpiresInSec)*time.Second)
	if err != nil {
		writeHTTPError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeHTTPJSON(w, http.StatusOK, struct {
		OK        bool   `json:"ok"`
		SessionID string `json:"session_id"`
		LoginStart
	}{true, id, start})
}

// LoginPoll serves POST /settings/plugins/login/poll with {"name", "session_id", "verify_code"?}:
// the channel module's loginPoll runs with the session's state, and the answer is where the
// sign-in is: {"ok", "status", "done", "connected", "account"?, "message"?}. A confirmed sign-in's
// values and secrets are saved here as the plugin's settings and are not in the answer. A session
// that is not there (never started, ended, or past its time) is a 410.
func (h *HTTPHandler) LoginPoll(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string `json:"name"`
		SessionID  string `json:"session_id"`
		VerifyCode string `json:"verify_code"`
	}
	if !h.loginRequest(w, r, &req) {
		return
	}
	if h.active != nil && !h.active() {
		writeHTTPError(w, http.StatusNotFound, "plugins are switched off")
		return
	}
	const gone = "this sign-in is no longer there: start again"
	session := h.logins.get(req.SessionID, req.Name)
	if session == nil {
		writeHTTPError(w, http.StatusGone, gone)
		return
	}
	session.run.Lock()
	defer session.run.Unlock()
	// It may have ended while this poll waited for another one.
	if h.logins.get(session.id, session.plugin) != session {
		writeHTTPError(w, http.StatusGone, gone)
		return
	}
	result, err := h.store.loginPoll(r.Context(), session.plugin, session.state, req.VerifyCode, h.lockedChange)
	if err != nil {
		var refusal *loginError
		if errors.As(err, &refusal) && refusal.final {
			h.logins.drop(session.id)
		}
		writeLoginError(w, err)
		return
	}
	if result.State != nil {
		session.state = result.State
	}
	if result.Done {
		h.logins.drop(session.id)
	}
	if result.Connected && h.onChange != nil {
		h.onChange()
	}
	writeHTTPJSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
		LoginPoll
	}{true, result})
}

// LoginLogout serves POST /settings/plugins/login/logout with {"name": "..."}: the channel
// module's loginLogout runs when it has one, then the login's secret and account settings are
// cleared, and the answer is {"ok": true}.
func (h *HTTPHandler) LoginLogout(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !h.loginRequest(w, r, &req) {
		return
	}
	h.logins.dropPlugin(req.Name)
	if err := h.store.loginLogout(r.Context(), req.Name, h.lockedChange); err != nil {
		var withStatus interface{ HTTPStatus() int }
		if errors.As(err, &withStatus) {
			writeLoginError(w, err)
		} else {
			writeHTTPError(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	var afterErr error
	if h.afterLogout != nil {
		if p, err := h.store.loginPlugin(req.Name); err == nil {
			afterErr = h.afterLogout(r.Context(), p)
		}
	}
	// The plugin's own settings are cleared whatever came of AfterLogout.
	if h.onChange != nil {
		h.onChange()
	}
	if afterErr != nil {
		writeHTTPError(w, http.StatusInternalServerError, afterErr.Error())
		return
	}
	writeHTTPJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// canvas runs one GET route of a plugin's canvas (?name=<plugin>).
func (h *HTTPHandler) canvas(w http.ResponseWriter, r *http.Request, read func(name string) (any, error)) {
	if r.Method != http.MethodGet {
		writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	body, err := read(r.URL.Query().Get("name"))
	if err != nil {
		writeCanvasError(w, err)
		return
	}
	writeHTTPJSON(w, http.StatusOK, body)
}

func writeCanvasError(w http.ResponseWriter, err error) {
	status, code := http.StatusInternalServerError, ""
	var refusal *canvasError
	var withStatus interface{ HTTPStatus() int }
	switch {
	case errors.As(err, &refusal):
		status, code = refusal.status, refusal.code
	case errors.As(err, &withStatus):
		status = withStatus.HTTPStatus()
	}
	body := map[string]any{"ok": false, "error": strings.TrimSpace(err.Error())}
	if code != "" {
		body["code"] = code
	}
	writeHTTPJSON(w, status, body)
}

// CanvasAction serves POST /settings/plugins/canvas/action: the one way a plugin's page reaches
// the plugin. The action is checked against the manifest's declared actions and their schemas;
// then its command runs (200, with the state it left), or its task is started in the chat the
// page is open beside (202).
func (h *HTTPHandler) CanvasAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if h.active != nil && !h.active() {
		writeHTTPError(w, http.StatusNotFound, "plugins are switched off")
		return
	}
	var req CanvasActionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxCanvasActionBytes)).Decode(&req); err != nil {
		writeHTTPError(w, http.StatusBadRequest, "invalid json")
		return
	}
	result, err := h.store.CanvasActionIn(r.Context(), req, h.start, h.workspace)
	if err != nil {
		writeCanvasError(w, err)
		return
	}
	status := http.StatusAccepted
	if result.Ran {
		status = http.StatusOK
	}
	writeHTTPJSON(w, status, struct {
		OK bool `json:"ok"`
		CanvasActionResult
	}{true, result})
}

// Canvas serves GET /settings/plugins/canvas?name=<plugin>: the page and its state.
func (h *HTTPHandler) Canvas(w http.ResponseWriter, r *http.Request) {
	h.canvas(w, r, func(name string) (any, error) {
		return h.store.canvasView(r.Context(), name, r.URL.Query().Get("native"))
	})
}

// CanvasContext serves GET /settings/plugins/canvas/context?name=<plugin>[&topic_id=<chat>], for a
// plugin with the "workspace" capability: {"ok": true, "context": {"workspace": ...}}, the
// workspace null when the chat has none. A workspace that could not be read is a 503 with the code
// "workspace_unavailable", never a null.
func (h *HTTPHandler) CanvasContext(w http.ResponseWriter, r *http.Request) {
	h.canvas(w, r, func(name string) (any, error) {
		read, err := h.store.CanvasContext(r.Context(), name, r.URL.Query().Get("topic_id"), h.workspace)
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "context": read}, nil
	})
}

// CanvasState serves GET /settings/plugins/canvas/state?name=<plugin>.
func (h *HTTPHandler) CanvasState(w http.ResponseWriter, r *http.Request) {
	h.canvas(w, r, func(name string) (any, error) { return h.store.CanvasState(name) })
}

func writeHTTPJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeHTTPError(w http.ResponseWriter, status int, message string) {
	writeHTTPJSON(w, status, map[string]any{"ok": false, "error": strings.TrimSpace(message)})
}
