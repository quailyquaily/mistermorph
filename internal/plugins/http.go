package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// installTimeout bounds an install or update asked for over HTTP (a git clone or fetch).
const installTimeout = 2 * time.Minute

// HTTPHandlerOptions set up the routes the Console's Plugins page calls.
type HTTPHandlerOptions struct {
	StateDir string
	// Active reports whether runs use plugins (the plugins.enabled setting); nil means they do.
	Active func() bool
}

// HTTPHandler serves the installed plugins of one state folder.
type HTTPHandler struct {
	store  *Store
	active func() bool
	// One change at a time: each rewrites the index.
	mu sync.Mutex
}

// NewHTTPHandler is the handler for opts.StateDir.
func NewHTTPHandler(opts HTTPHandlerOptions) *HTTPHandler {
	return &HTTPHandler{store: NewStore(strings.TrimSpace(opts.StateDir)), active: opts.Active}
}

// Routes are the paths under a settings prefix, for the servers that register them.
func (h *HTTPHandler) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"/settings/plugins":         h.List,
		"/settings/plugins/install": h.Install,
		"/settings/plugins/update":  h.Update,
		"/settings/plugins/remove":  h.Remove,
		"/settings/plugins/enable":  h.Enable,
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
	Version     string      `json:"version,omitempty"`
	Description string      `json:"description,omitempty"`
	Skills      []SkillView `json:"skills"`
	// Hooks are the events the plugin has commands for, by name.
	Hooks []string `json:"hooks"`
	// Skipped names what the plugin has that is not read.
	Skipped []string `json:"skipped,omitempty"`
	// Error says why the plugin's folder could not be read; such a plugin does nothing.
	Error string `json:"error,omitempty"`
}

func (h *HTTPHandler) view(r Record) View {
	v := View{Record: r, Skills: []SkillView{}, Hooks: []string{}}
	// A marketplace entry's skill folders are the record's own business, not the page's.
	v.Record.Skills = nil
	p, err := h.store.Load(r)
	if err != nil {
		v.Error = err.Error()
		return v
	}
	v.Version, v.Description, v.Skipped = p.Version, p.Description, p.Skipped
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
	h.writeList(w, http.StatusOK)
}

// Install serves POST /settings/plugins/install with {"source": "...", "plugin": "<marketplace entry>"}.
func (h *HTTPHandler) Install(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source string `json:"source"`
		Plugin string `json:"plugin"`
	}
	h.change(w, r, &req, func(ctx context.Context) error {
		_, err := h.store.Install(ctx, InstallOptions{Source: NormalizeSource(req.Source), Entry: req.Plugin})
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

func writeHTTPJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeHTTPError(w http.ResponseWriter, status int, message string) {
	writeHTTPJSON(w, status, map[string]any{"ok": false, "error": strings.TrimSpace(message)})
}
