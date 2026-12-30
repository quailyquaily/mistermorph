package daemonruntime

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/quailyquaily/mistermorph/internal/filecache"
)

func (routes *routeRegistration) registerWorkspaceRoutes() {
	mux := routes.mux
	opts := routes.options.Workspace
	authToken := routes.authToken
	capturedPaths := routes.paths
	fileCacheLimits := routes.fileCacheLimits
	workspaceGet := opts.Get
	workspacePut := opts.Put
	workspaceDelete := opts.Delete
	workspaceDefaultDir := strings.TrimSpace(opts.DefaultDir)
	workspaceHomeDir := strings.TrimSpace(opts.HomeDir)
	workspaceOpen := opts.Open
	workspaceTree := opts.Tree
	workspaceBrowse := opts.Browse
	workspaceCreateDir := opts.CreateDir
	var consoleCacheMu sync.Mutex

	mux.HandleFunc("/workspace", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		writeWorkspaceResponse := func(topicID string, resolution WorkspaceResolution) {
			payload := map[string]any{
				"topic_id":      strings.TrimSpace(topicID),
				"workspace_dir": strings.TrimSpace(resolution.WorkspaceDir),
				"source":        strings.TrimSpace(resolution.Source),
			}
			if workspaceHomeDir != "" {
				payload["home_dir"] = workspaceHomeDir
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(payload)
		}
		handleWorkspaceError := func(err error) {
			if err == nil {
				return
			}
			if msg, ok := badRequestMessage(err); ok {
				http.Error(w, msg, http.StatusBadRequest)
				return
			}
			http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
		}

		switch r.Method {
		case http.MethodGet:
			if workspaceGet == nil {
				http.Error(w, "workspace is unavailable", http.StatusServiceUnavailable)
				return
			}
			topicID := strings.TrimSpace(r.URL.Query().Get("topic_id"))
			if topicID == "" {
				http.Error(w, "topic_id is required", http.StatusBadRequest)
				return
			}
			resolution, err := workspaceGet(r.Context(), topicID)
			if err != nil {
				handleWorkspaceError(err)
				return
			}
			writeWorkspaceResponse(topicID, resolution)
			return

		case http.MethodPut:
			if workspacePut == nil {
				http.Error(w, "workspace is unavailable", http.StatusServiceUnavailable)
				return
			}
			var req struct {
				TopicID      string `json:"topic_id"`
				WorkspaceDir string `json:"workspace_dir"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			req.TopicID = strings.TrimSpace(req.TopicID)
			if req.TopicID == "" {
				http.Error(w, "topic_id is required", http.StatusBadRequest)
				return
			}
			if strings.TrimSpace(req.WorkspaceDir) == "" {
				http.Error(w, "workspace_dir is required", http.StatusBadRequest)
				return
			}
			resolution, err := workspacePut(r.Context(), req.TopicID, req.WorkspaceDir)
			if err != nil {
				handleWorkspaceError(err)
				return
			}
			writeWorkspaceResponse(req.TopicID, resolution)
			return

		case http.MethodDelete:
			if workspaceDelete == nil {
				http.Error(w, "workspace is unavailable", http.StatusServiceUnavailable)
				return
			}
			topicID := strings.TrimSpace(r.URL.Query().Get("topic_id"))
			if topicID == "" {
				http.Error(w, "topic_id is required", http.StatusBadRequest)
				return
			}
			resolution, err := workspaceDelete(r.Context(), topicID)
			if err != nil {
				handleWorkspaceError(err)
				return
			}
			writeWorkspaceResponse(topicID, resolution)
			return

		default:
			w.Header().Set("Allow", "GET, PUT, DELETE")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
	})

	// The workspaces the runtime knows, as a list: adding to it or forgetting a recent one changes no
	// topic's workspace and no folder.
	mux.HandleFunc("/workspace/known", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		fail := func(err error) {
			if msg, ok := badRequestMessage(err); ok {
				http.Error(w, msg, http.StatusBadRequest)
				return
			}
			http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
		}
		write := func(payload any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(payload)
		}
		change := func(apply WorkspaceKnownChangeFunc, path string) {
			if apply == nil {
				http.Error(w, "the workspace list is unavailable", http.StatusServiceUnavailable)
				return
			}
			path = strings.TrimSpace(path)
			if path == "" {
				http.Error(w, "path is required", http.StatusBadRequest)
				return
			}
			result, err := apply(r.Context(), path)
			if err != nil {
				fail(err)
				return
			}
			write(result)
		}

		switch r.Method {
		case http.MethodGet:
			if opts.Known == nil {
				http.Error(w, "the workspace list is unavailable", http.StatusServiceUnavailable)
				return
			}
			list, err := opts.Known(r.Context())
			if err != nil {
				fail(err)
				return
			}
			if list == nil {
				list = []KnownWorkspace{}
			}
			write(map[string]any{"workspaces": list})

		case http.MethodPost:
			var req struct {
				Path string `json:"path"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			change(opts.Remember, req.Path)

		case http.MethodDelete:
			change(opts.Forget, r.URL.Query().Get("path"))

		default:
			w.Header().Set("Allow", "GET, POST, DELETE")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	handleWorktreeRouteError := func(w http.ResponseWriter, err error) {
		if err == nil {
			return
		}
		if errors.Is(err, ErrWorktreeBlocked) {
			http.Error(w, strings.TrimSpace(err.Error()), http.StatusConflict)
			return
		}
		if msg, ok := notFoundMessage(err); ok {
			http.Error(w, msg, http.StatusNotFound)
			return
		}
		if msg, ok := badRequestMessage(err); ok {
			http.Error(w, msg, http.StatusBadRequest)
			return
		}
		http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
	}

	mux.HandleFunc("/workspace/worktrees", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.Method {
		case http.MethodGet:
			if opts.WorktreesList == nil {
				http.Error(w, "managed worktrees are unavailable", http.StatusServiceUnavailable)
				return
			}
			list, err := opts.WorktreesList(r.Context())
			if err != nil {
				handleWorktreeRouteError(w, err)
				return
			}
			if list == nil {
				list = []ManagedWorktree{}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"worktrees": list})

		case http.MethodPost:
			if opts.WorktreesCreate == nil {
				http.Error(w, "managed worktrees are unavailable", http.StatusServiceUnavailable)
				return
			}
			var req CreateWorktreeRequest
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			req.WorkspaceDir = strings.TrimSpace(req.WorkspaceDir)
			req.Title = strings.TrimSpace(req.Title)
			req.BaseRef = strings.TrimSpace(req.BaseRef)
			req.UntrustedSource = strings.TrimSpace(req.UntrustedSource)
			if req.WorkspaceDir == "" {
				http.Error(w, "workspace_dir is required", http.StatusBadRequest)
				return
			}
			created, err := opts.WorktreesCreate(r.Context(), req)
			if err != nil {
				handleWorktreeRouteError(w, err)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(created)

		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/workspace/worktrees/", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		tail := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/workspace/worktrees/"))
		if id, isTrust := strings.CutSuffix(tail, "/trust"); isTrust {
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", "POST")
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			if opts.WorktreesTrust == nil {
				http.Error(w, "managed worktrees are unavailable", http.StatusServiceUnavailable)
				return
			}
			id = strings.TrimSpace(id)
			if id == "" || strings.Contains(id, "/") {
				http.Error(w, "worktree id is required", http.StatusBadRequest)
				return
			}
			updated, err := opts.WorktreesTrust(r.Context(), id)
			if err != nil {
				handleWorktreeRouteError(w, err)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(updated)
			return
		}

		if r.Method != http.MethodDelete {
			w.Header().Set("Allow", "DELETE")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if opts.WorktreesRemove == nil {
			http.Error(w, "managed worktrees are unavailable", http.StatusServiceUnavailable)
			return
		}
		id := tail
		if id == "" || strings.Contains(id, "/") {
			http.Error(w, "worktree id is required", http.StatusBadRequest)
			return
		}
		forceValue := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("force")))
		force := forceValue == "1" || forceValue == "true" || forceValue == "yes" || forceValue == "on"
		if err := opts.WorktreesRemove(r.Context(), id, force); err != nil {
			handleWorktreeRouteError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "id": id})
	})

	mux.HandleFunc("/workspace/tree", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if workspaceTree == nil {
			http.Error(w, "workspace tree is unavailable", http.StatusServiceUnavailable)
			return
		}
		topicID := strings.TrimSpace(r.URL.Query().Get("topic_id"))
		if topicID == "" {
			http.Error(w, "topic_id is required", http.StatusBadRequest)
			return
		}
		treePath := strings.TrimSpace(r.URL.Query().Get("path"))
		payload, err := workspaceTree(r.Context(), topicID, treePath)
		if err != nil {
			if msg, ok := badRequestMessage(err); ok {
				http.Error(w, msg, http.StatusBadRequest)
				return
			}
			http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payload)
	})

	mux.HandleFunc("/workspace/open", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if workspaceOpen == nil {
			http.Error(w, "workspace open is unavailable", http.StatusServiceUnavailable)
			return
		}
		var req struct {
			TopicID string `json:"topic_id"`
			Path    string `json:"path"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		req.TopicID = strings.TrimSpace(req.TopicID)
		req.Path = strings.TrimSpace(req.Path)
		if req.TopicID == "" {
			http.Error(w, "topic_id is required", http.StatusBadRequest)
			return
		}
		if req.Path == "" {
			http.Error(w, "path is required", http.StatusBadRequest)
			return
		}
		if err := workspaceOpen(r.Context(), req.TopicID, req.Path); err != nil {
			if msg, ok := badRequestMessage(err); ok {
				http.Error(w, msg, http.StatusBadRequest)
				return
			}
			http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})

	mux.HandleFunc("/files/download", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		filePath, err := resolveFilesDownloadPath(
			r.Context(),
			workspaceGet,
			capturedPaths,
			r.URL.Query().Get("dir_name"),
			r.URL.Query().Get("topic_id"),
			r.URL.Query().Get("path"),
		)
		if err != nil {
			if msg, ok := badRequestMessage(err); ok {
				http.Error(w, msg, http.StatusBadRequest)
				return
			}
			http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
			return
		}
		serveFileDownload(w, r, filePath)
	})

	mux.HandleFunc("/files/upload", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		// A declared length over the budget is refused before any of the body is read.
		if r.ContentLength > FileUploadMaxRequestBytes {
			w.Header().Set("Connection", "close")
			WriteUploadRefusal(w, http.StatusRequestEntityTooLarge, UploadCodeRequestTooLarge, UploadRequestTooLargeMessage(), FileUploadMaxRequestBytes)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, FileUploadMaxRequestBytes)
		// ParseMultipartForm removes the temporary files it made when it fails.
		if err := r.ParseMultipartForm(fileUploadMemoryBytes); err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				WriteUploadRefusal(w, http.StatusRequestEntityTooLarge, UploadCodeRequestTooLarge, UploadRequestTooLargeMessage(), FileUploadMaxRequestBytes)
				return
			}
			http.Error(w, "invalid multipart form", http.StatusBadRequest)
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		fileHeaders := r.MultipartForm.File["files"]
		if len(fileHeaders) == 0 {
			http.Error(w, "files are required", http.StatusBadRequest)
			return
		}
		// Each file on its own: a request within its budget may still hold a file over its own.
		for _, header := range fileHeaders {
			if header.Size > FileUploadMaxFileBytes {
				WriteUploadRefusal(w, http.StatusRequestEntityTooLarge, UploadCodeFileTooLarge, UploadFileTooLargeMessage(header.Filename), FileUploadMaxFileBytes)
				return
			}
		}

		rootDir, dirName, err := resolveFilesUploadRoot(
			r.Context(),
			workspaceGet,
			capturedPaths,
			r.FormValue("topic_id"),
			workspaceDefaultDir,
			r.FormValue("workspace_dir"),
		)
		if err != nil {
			if msg, ok := badRequestMessage(err); ok {
				http.Error(w, msg, http.StatusBadRequest)
				return
			}
			http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
			return
		}
		if dirName == "file_cache_dir" {
			consoleCacheMu.Lock()
			defer consoleCacheMu.Unlock()
		}

		files := make([]uploadedFile, 0, len(fileHeaders))
		createdPaths := make([]string, 0, len(fileHeaders))
		committed := false
		defer func() {
			if committed {
				return
			}
			for _, createdPath := range createdPaths {
				_ = os.Remove(createdPath)
			}
		}()
		for _, header := range fileHeaders {
			src, err := header.Open()
			if err != nil {
				http.Error(w, strings.TrimSpace(err.Error()), http.StatusBadRequest)
				return
			}
			uploaded, saveErr := saveUploadedFile(rootDir, header.Filename, src)
			_ = src.Close()
			if saveErr != nil {
				if msg, ok := badRequestMessage(saveErr); ok {
					http.Error(w, msg, http.StatusBadRequest)
					return
				}
				http.Error(w, strings.TrimSpace(saveErr.Error()), http.StatusServiceUnavailable)
				return
			}
			uploaded.DirName = dirName
			createdPath := filepath.Join(rootDir, uploaded.Name)
			createdPaths = append(createdPaths, createdPath)
			if dirName == "file_cache_dir" {
				uploaded.Path = filepath.ToSlash(filepath.Join("console", uploaded.Path))
			}
			files = append(files, uploaded)
		}
		if dirName == "file_cache_dir" {
			protected := make(map[string]bool, len(createdPaths))
			for _, createdPath := range createdPaths {
				protected[createdPath] = true
			}
			if err := filecache.Cleanup(rootDir, fileCacheLimits, protected); err != nil {
				http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
				return
			}
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{"files": files}); err != nil {
			return
		}
		committed = true
	})

	mux.HandleFunc("/files/preview", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		filePath, err := resolveFilesDownloadPath(
			r.Context(),
			workspaceGet,
			capturedPaths,
			r.URL.Query().Get("dir_name"),
			r.URL.Query().Get("topic_id"),
			r.URL.Query().Get("path"),
		)
		if err != nil {
			if msg, ok := badRequestMessage(err); ok {
				http.Error(w, msg, http.StatusBadRequest)
				return
			}
			http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
			return
		}
		serveFilePreview(w, r, filePath)
	})

	mux.HandleFunc("/workspace/browse", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if workspaceBrowse == nil {
			http.Error(w, "workspace browser is unavailable", http.StatusServiceUnavailable)
			return
		}
		treePath := strings.TrimSpace(r.URL.Query().Get("path"))
		showHiddenValue := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("show_hidden")))
		showHidden := showHiddenValue == "1" || showHiddenValue == "true" || showHiddenValue == "yes" || showHiddenValue == "on"
		payload, err := workspaceBrowse(r.Context(), treePath, showHidden)
		if err != nil {
			if msg, ok := badRequestMessage(err); ok {
				http.Error(w, msg, http.StatusBadRequest)
				return
			}
			http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
			return
		}
		stateDir := strings.TrimSpace(capturedPaths.StateDir)
		if stateDir != "" {
			payload.StateDir = filepath.Clean(stateDir)
		}
		cacheDir := strings.TrimSpace(capturedPaths.CacheDir)
		if cacheDir != "" {
			payload.CacheDir = filepath.Clean(cacheDir)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payload)
	})

	mux.HandleFunc("/workspace/directory", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if workspaceCreateDir == nil {
			http.Error(w, "workspace directory creation is unavailable", http.StatusServiceUnavailable)
			return
		}
		var req struct {
			ParentPath string `json:"parent_path"`
			Name       string `json:"name"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		req.ParentPath = strings.TrimSpace(req.ParentPath)
		req.Name = strings.TrimSpace(req.Name)
		if req.ParentPath == "" {
			http.Error(w, "parent_path is required", http.StatusBadRequest)
			return
		}
		if req.Name == "" {
			http.Error(w, "name is required", http.StatusBadRequest)
			return
		}
		createdPath, err := workspaceCreateDir(r.Context(), req.ParentPath, req.Name)
		if err != nil {
			if msg, ok := badRequestMessage(err); ok {
				http.Error(w, msg, http.StatusBadRequest)
				return
			}
			http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"path": createdPath})
	})

}
