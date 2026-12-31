package daemonruntime

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/agentdb"
	"github.com/quailyquaily/mistermorph/internal/chattrace"
	"github.com/quailyquaily/mistermorph/internal/dbmetrics"
	"github.com/quailyquaily/mistermorph/internal/personastore"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/internal/topicstate"

	"github.com/quailyquaily/mistermorph/contacts"
	"github.com/quailyquaily/mistermorph/internal/agentlink"
	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	awarenessdomain "github.com/quailyquaily/mistermorph/internal/awareness"
	"github.com/quailyquaily/mistermorph/internal/chatinfo"
	"github.com/quailyquaily/mistermorph/internal/coderusage"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	cronstore "github.com/quailyquaily/mistermorph/internal/cron"
	"github.com/quailyquaily/mistermorph/internal/filecache"
	"github.com/quailyquaily/mistermorph/internal/fsstore"
	serverpolicy "github.com/quailyquaily/mistermorph/internal/httpserver"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/pagination"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/relaytunnel"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/statepaths"
)

type SubmitFunc func(ctx context.Context, req SubmitTaskRequest) (SubmitTaskResponse, error)
type StopFunc func(ctx context.Context, req StopTaskRequest) (StopTaskResponse, error)
type ReplaceFunc func(ctx context.Context, req ReplaceTaskRequest) (ReplaceTaskResponse, error)
type AnswerQuestionFunc func(ctx context.Context, req AnswerQuestionRequest) (AnswerQuestionResponse, error)
type AnswerElevationFunc func(ctx context.Context, req AnswerElevationRequest) (AnswerElevationResponse, error)
type OverviewFunc func(ctx context.Context) (map[string]any, error)
type PokeFunc func(ctx context.Context, input awarenessdomain.PokeInput) error

// CronRunFunc asks the runtime's cron loop to run a job now, and returns the queued run's ID. It
// returns ErrCronBusy when the job is already queued or running.
type CronRunFunc func(ctx context.Context, run cronstore.RunRequest) (string, error)
type WorkspaceResolution struct {
	WorkspaceDir string `json:"workspace_dir"`
	Source       string `json:"source"`
}

type WorkspaceGetFunc func(ctx context.Context, topicID string) (WorkspaceResolution, error)
type WorkspacePutFunc func(ctx context.Context, topicID string, workspaceDir string) (WorkspaceResolution, error)
type WorkspaceDeleteFunc func(ctx context.Context, topicID string) (WorkspaceResolution, error)
type WorkspaceOpenFunc func(ctx context.Context, topicID string, targetPath string) error

type WorkspaceTreeEntry struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	IsDir       bool   `json:"is_dir"`
	HasChildren bool   `json:"has_children"`
	SizeBytes   int64  `json:"size_bytes"`
}

type WorkspaceTreeListing struct {
	RootPath string               `json:"root_path,omitempty"`
	Path     string               `json:"path"`
	Items    []WorkspaceTreeEntry `json:"items"`
	StateDir string               `json:"state_dir,omitempty"`
	CacheDir string               `json:"cache_dir,omitempty"`
}

type WorkspaceTreeFunc func(ctx context.Context, topicID string, treePath string) (WorkspaceTreeListing, error)
type WorkspaceBrowseFunc func(ctx context.Context, treePath string, showHidden bool) (WorkspaceTreeListing, error)
type WorkspaceCreateDirFunc func(ctx context.Context, parentPath string, name string) (string, error)

// The kinds of a known workspace: where the runtime knows it from.
const (
	KnownWorkspaceAttached = "attached"
	KnownWorkspaceRecent   = "recent"
	KnownWorkspaceDefault  = "default"
)

// KnownWorkspaceTopic is a topic a known workspace is attached to.
type KnownWorkspaceTopic struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
}

// KnownWorkspace is a workspace the runtime knows, whatever any one task works in: one attached to
// its topics, the configured default, or one used recently (or added to the list by the owner).
type KnownWorkspace struct {
	Path string `json:"path"`
	// Display is the path with the host's home as ~.
	Display string `json:"display"`
	// Exists is whether the path is a folder there now.
	Exists   bool   `json:"exists"`
	LastUsed string `json:"last_used,omitempty"`
	// Kinds says where it is known from (KnownWorkspaceAttached, ...).
	Kinds []string `json:"kinds"`
	// Topics are the first topics it is attached to; TopicsMore counts the others.
	Topics     []KnownWorkspaceTopic `json:"topics,omitempty"`
	TopicsMore int                   `json:"topics_more,omitempty"`
}

// KnownWorkspaceChange is what adding to or forgetting from the known workspaces left.
type KnownWorkspaceChange struct {
	// Path is the workspace meant, as the runtime writes it.
	Path string `json:"path"`
	// Changed is whether the list has an entry more (added), or a recent record less (forgotten).
	Changed    bool             `json:"changed"`
	Workspaces []KnownWorkspace `json:"workspaces"`
}

// WorkspaceKnownFunc lists every workspace the runtime knows, most recently used first.
type WorkspaceKnownFunc func(ctx context.Context) ([]KnownWorkspace, error)

// WorkspaceKnownChangeFunc adds a folder to the known workspaces, or forgets one's recent record.
type WorkspaceKnownChangeFunc func(ctx context.Context, dir string) (KnownWorkspaceChange, error)

// CreateWorktreeRequest is the JSON body of POST /workspace/worktrees.
type CreateWorktreeRequest struct {
	WorkspaceDir    string `json:"workspace_dir"`
	Title           string `json:"title,omitempty"`
	BaseRef         string `json:"base_ref,omitempty"`
	Untrusted       bool   `json:"untrusted,omitempty"`
	UntrustedSource string `json:"untrusted_source,omitempty"`
}

// WorktreeInspection mirrors workspace.WorktreeInspection for /workspace/worktrees responses.
type WorktreeInspection struct {
	ID              string   `json:"id"`
	RepoRoot        string   `json:"repo_root,omitempty"`
	WorktreeDir     string   `json:"worktree_dir"`
	WorkspaceDir    string   `json:"workspace_dir"`
	RelSubdir       string   `json:"rel_subdir,omitempty"`
	Branch          string   `json:"branch"`
	BaseRef         string   `json:"base_ref"`
	BaseSHA         string   `json:"base_sha"`
	OriginScope     string   `json:"origin_scope,omitempty"`
	Untrusted       bool     `json:"untrusted,omitempty"`
	UntrustedSource string   `json:"untrusted_source,omitempty"`
	DirtyFiles      []string `json:"dirty_files"`
	DirtyCount      int      `json:"dirty_count"`
	UnpushedCount   int      `json:"unpushed_count"`
	UnpushedCommits []string `json:"unpushed_commits"`
	BehindBaseCount int      `json:"behind_base_count"`
	BaseSubjects    []string `json:"base_subjects"`
	GitLocked       bool     `json:"git_locked"`
	Blockers        []string `json:"blockers"`
	Warnings        []string `json:"warnings,omitempty"`
}

// ManagedWorktree describes a managed git worktree over the runtime HTTP API.
type ManagedWorktree struct {
	ID              string              `json:"id"`
	RepoRoot        string              `json:"repo_root"`
	WorktreeDir     string              `json:"worktree_dir"`
	WorkspaceDir    string              `json:"workspace_dir"`
	RelSubdir       string              `json:"rel_subdir,omitempty"`
	Branch          string              `json:"branch"`
	BaseRef         string              `json:"base_ref"`
	BaseSHA         string              `json:"base_sha"`
	OriginScope     string              `json:"origin_scope,omitempty"`
	Untrusted       bool                `json:"untrusted,omitempty"`
	UntrustedSource string              `json:"untrusted_source,omitempty"`
	CreatedAt       string              `json:"created_at"`
	LastUsedAt      string              `json:"last_used_at"`
	Blockers        []string            `json:"blockers,omitempty"`
	Warnings        []string            `json:"warnings,omitempty"`
	Inspection      *WorktreeInspection `json:"inspection,omitempty"`
}

type WorktreesListFunc func(ctx context.Context) ([]ManagedWorktree, error)
type WorktreesCreateFunc func(ctx context.Context, req CreateWorktreeRequest) (ManagedWorktree, error)
type WorktreesRemoveFunc func(ctx context.Context, id string, force bool) error
type WorktreesTrustFunc func(ctx context.Context, id string) (ManagedWorktree, error)

type uploadedFile struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	DirName   string `json:"dir_name"`
	SizeBytes int64  `json:"size_bytes"`
}

type TopicMetadataFunc func(ctx context.Context, topicID string) (TopicMetadata, error)

// TopicContext is the context window inspector's view of a topic: its last main request, split into
// parts. Available is false until the topic has had a run.
type TopicContext struct {
	Available bool `json:"available"`
	*topiccontext.Snapshot
	CompactionTriggerTokens int64 `json:"compaction_trigger_tokens,omitempty"`
	// CountNote says why parts are still estimated when the provider could count them:
	// model_changed (the main model is no longer the one that ran) or count_failed.
	CountNote string `json:"count_note,omitempty"`
}

type TopicContextFunc func(ctx context.Context, topicID string) (TopicContext, error)

type TopicMetadata struct {
	TopicID         string                 `json:"topic_id"`
	ConversationKey string                 `json:"conversation_key,omitempty"`
	Workspace       TopicMetadataWorkspace `json:"workspace"`
	Context         TopicMetadataContext   `json:"context"`
}

type TopicMetadataWorkspace struct {
	WorkspaceDir string `json:"workspace_dir"`
	Source       string `json:"source"`
	// HomeDir is the home directory on the host that resolves the workspace (the runtime's
	// user), so clients can show paths under it with `~`; empty when the host cannot tell.
	HomeDir string `json:"home_dir,omitempty"`
}

type TopicMetadataContext struct {
	Available                bool    `json:"available"`
	Model                    string  `json:"model,omitempty"`
	NormalizedModel          string  `json:"normalized_model,omitempty"`
	ContextWindowTokens      int64   `json:"context_window_tokens,omitempty"`
	ContextWindowSource      string  `json:"context_window_source,omitempty"`
	UsedInputTokens          int64   `json:"used_input_tokens,omitempty"`
	CachedInputTokens        int64   `json:"cached_input_tokens,omitempty"`
	CacheCreationInputTokens int64   `json:"cache_creation_input_tokens,omitempty"`
	UsageRatio               float64 `json:"usage_ratio,omitempty"`
	// CompactionTriggerTokens is the input size at which a run compacts the topic's context; 0 when
	// compaction is off or the window is unknown.
	CompactionTriggerTokens int64  `json:"compaction_trigger_tokens,omitempty"`
	LastRunID               string `json:"last_run_id,omitempty"`
	LastOriginEventID       string `json:"last_origin_event_id,omitempty"`
	UpdatedAt               string `json:"updated_at,omitempty"`
}

type TaskTopicRoutes struct {
	TaskReader   TaskReader
	TopicReader  TopicReader
	TopicDeleter TopicDeleter
	// CreateTopic creates an empty topic, so a client can hold its ID before the first task;
	// nil when the runtime creates topics only through task submission.
	CreateTopic func(title string) (TopicInfo, error)
	// CreateTopicWithRequest creates an empty topic with optional role/coder/model_profile/workspace;
	// when set, POST /topics calls it instead of CreateTopic.
	CreateTopicWithRequest func(ctx context.Context, req CreateTopicRequest) (TopicInfo, error)
	Submit                 SubmitFunc
	Stop                   StopFunc
	// Replace edits a person's earlier message (POST /tasks/{id}/replace): the message and every
	// task after it in its topic go, and the edited text runs in their place. Nil when the runtime
	// does not edit messages; the route then answers 404, so an older client never mistakes an
	// edit for a new message.
	Replace ReplaceFunc
	// AnswerQuestion answers the question a running task waits on; nil when the runtime's tasks
	// ask no questions.
	AnswerQuestion AnswerQuestionFunc
	// AwaitingAnswer reports whether a running task waits on the answer to a question it asked now,
	// for the tasks' awaiting_answer and the topics' waiting status; nil when the runtime's tasks
	// ask no questions.
	AwaitingAnswer func(taskID string) bool
	// LiveResult gives what a running task shows that its record holds only once the task ends:
	// the questions and approval cards on its stream (result "questions", "elevations"). GET
	// /tasks/{id} adds them to the running task's result, so a client that polls rather than
	// streams can still answer them. nil when the runtime has none.
	LiveResult func(taskID string) map[string]any
	// LiveTrace is read only for agent inspection, never for a task listing.
	LiveTrace func(taskID string) *chattrace.Snapshot
	// AnswerElevation answers an approval card of a running task; nil when the runtime asks no
	// client to approve.
	AnswerElevation AnswerElevationFunc
	TopicMetadata   TopicMetadataFunc
	TopicContext    TopicContextFunc
	// RegenerateTopicTitle generates a topic's title and icon and saves them (a TODO item's topic
	// takes the icon alone).
	RegenerateTopicTitle func(context.Context, string) (TopicInfo, error)
	// SetTopicTitle saves the title a person typed for one of their topics; nil when the runtime's
	// topics take no manual titles.
	SetTopicTitle func(topicID, title string) (TopicInfo, error)
	// SuggestTopicTitle generates a title for one of a person's topics the way RegenerateTopicTitle
	// does, but saves nothing: the rename dialog offers it as a draft. Nil when the runtime does not
	// name topics.
	SuggestTopicTitle func(context.Context, string) (TopicTitleSuggestion, error)
	// ServeTopicRecaps handles GET and POST /topics/{topic_id}/recaps; nil when the runtime keeps no
	// away recaps.
	ServeTopicRecaps func(http.ResponseWriter, *http.Request, string)
	// SetTopicTags replaces a topic's tags; nil when the runtime has no taggable topics.
	SetTopicTags func(topicID string, tags []string) (TopicInfo, error)
	// SetTopicPlugins replaces the plugins loaded in a topic; nil when the runtime keeps none.
	SetTopicPlugins func(topicID string, plugins []string) (TopicInfo, error)
	// UpdateTopicCoder updates direct-coder session options (approval policy or session reset) on a coder topic.
	UpdateTopicCoder func(topicID string, req UpdateTopicCoderRequest) (TopicInfo, error)
	// TopicLayout and SetTopicLayout read and replace how the tag view is arranged; nil when the
	// runtime keeps no layout.
	TopicLayout    func() (topicstate.Layout, error)
	SetTopicLayout func(topicstate.Layout) (topicstate.Layout, error)
}

type ApprovalRoutes struct {
	List    ApprovalListFunc
	Get     ApprovalGetFunc
	Approve ApprovalDecisionFunc
	Deny    ApprovalDecisionFunc
}

type WorkspaceRoutes struct {
	Get        WorkspaceGetFunc
	Put        WorkspacePutFunc
	Delete     WorkspaceDeleteFunc
	DefaultDir string
	// HomeDir is the runtime's home directory, reported with each workspace (`home_dir`).
	HomeDir   string
	Open      WorkspaceOpenFunc
	Tree      WorkspaceTreeFunc
	Browse    WorkspaceBrowseFunc
	CreateDir WorkspaceCreateDirFunc
	// Known lists the known workspaces; Remember adds one, without attaching it to a topic; Forget
	// drops a recent record, and neither the folder, an attachment nor the default.
	Known           WorkspaceKnownFunc
	Remember        WorkspaceKnownChangeFunc
	Forget          WorkspaceKnownChangeFunc
	WorktreesList   WorktreesListFunc
	WorktreesCreate WorktreesCreateFunc
	WorktreesRemove WorktreesRemoveFunc
	WorktreesTrust  WorktreesTrustFunc
}

var (
	ErrPokeBusy        = errors.New("poke already running")
	ErrCronBusy        = errors.New("cron task already running")
	ErrWorktreeBlocked = errors.New("worktree removal blocked")
)

const runtimeAPIPath = "/runtime"

type badRequestError struct {
	msg string
}

func (e badRequestError) Error() string {
	return strings.TrimSpace(e.msg)
}

func BadRequest(msg string) error {
	return badRequestError{msg: msg}
}

func badRequestMessage(err error) (string, bool) {
	var reqErr badRequestError
	if errors.As(err, &reqErr) {
		return strings.TrimSpace(reqErr.msg), true
	}
	return "", false
}

type notFoundError struct {
	msg string
}

func (e notFoundError) Error() string {
	return strings.TrimSpace(e.msg)
}

func NotFound(msg string) error {
	return notFoundError{msg: msg}
}

func notFoundMessage(err error) (string, bool) {
	var nfErr notFoundError
	if errors.As(err, &nfErr) {
		return strings.TrimSpace(nfErr.msg), true
	}
	return "", false
}

func serveFileDownload(w http.ResponseWriter, r *http.Request, filePath string) {
	filePath = strings.TrimSpace(filePath)
	if filePath == "" {
		http.Error(w, "path is required", http.StatusBadRequest)
		return
	}
	file, err := os.Open(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			http.Error(w, "file does not exist", http.StatusNotFound)
			return
		}
		http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
		return
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
		return
	}
	if info.IsDir() {
		http.Error(w, "file is a directory", http.StatusBadRequest)
		return
	}
	if !info.Mode().IsRegular() {
		http.Error(w, "file is not a regular file", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Disposition", attachmentContentDisposition(info.Name()))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

func serveFilePreview(w http.ResponseWriter, r *http.Request, filePath string) {
	filePath = strings.TrimSpace(filePath)
	if filePath == "" {
		http.Error(w, "path is required", http.StatusBadRequest)
		return
	}
	if !previewExtensionAllowed(filePath) {
		http.Error(w, "file type is not previewable", http.StatusBadRequest)
		return
	}
	file, err := os.Open(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			http.Error(w, "file does not exist", http.StatusNotFound)
			return
		}
		http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
		return
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
		return
	}
	if info.IsDir() {
		http.Error(w, "file is a directory", http.StatusBadRequest)
		return
	}
	if !info.Mode().IsRegular() {
		http.Error(w, "file is not a regular file", http.StatusBadRequest)
		return
	}
	ctype := previewContentType(filePath)
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Security-Policy", PreviewContentSecurityPolicy())
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

func previewExtensionAllowed(filePath string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(filePath))) {
	case ".html", ".htm", ".css", ".js", ".mjs", ".json", ".svg",
		".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".ico",
		".woff", ".woff2", ".ttf", ".otf":
		return true
	default:
		return false
	}
}

func previewContentType(filePath string) string {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(filePath))) {
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	}
	return strings.TrimSpace(mime.TypeByExtension(filepath.Ext(filePath)))
}

// PreviewContentSecurityPolicy is the CSP for sandboxed artifact previews, shared by the runtime
// and the console proxy. Generated pages may load resources from and call out to the public web
// over https (CDNs, web fonts, CORS-enabled APIs), but not over plain http, which keeps them off
// localhost and most LAN services. Isolation from the console itself comes from the iframe
// sandbox (no allow-same-origin), not from this policy.
func PreviewContentSecurityPolicy() string {
	return strings.Join([]string{
		"default-src 'none'",
		"script-src 'self' 'unsafe-inline' blob: data: https:",
		"style-src 'self' 'unsafe-inline' https:",
		"img-src 'self' data: blob: https:",
		"font-src 'self' data: https:",
		"media-src 'self' data: blob: https:",
		"connect-src https: wss:",
		"frame-src 'none'",
		"form-action 'none'",
		"base-uri 'none'",
	}, "; ")
}

func resolveFilesDownloadPath(ctx context.Context, workspaceGet WorkspaceGetFunc, paths runtimepaths.Paths, dirName string, topicID string, itemPath string) (string, error) {
	dirName = strings.TrimSpace(dirName)
	itemPath = strings.TrimSpace(itemPath)
	if dirName == "" {
		return "", BadRequest("dir_name is required")
	}
	if itemPath == "" {
		return "", BadRequest("path is required")
	}

	switch dirName {
	case "workspace_dir":
		if workspaceGet == nil {
			return "", fmt.Errorf("workspace is unavailable")
		}
		topicID = strings.TrimSpace(topicID)
		if topicID == "" {
			return "", BadRequest("topic_id is required")
		}
		resolution, err := workspaceGet(ctx, topicID)
		if err != nil {
			return "", err
		}
		workspaceDir := resolution.WorkspaceDir
		if strings.TrimSpace(workspaceDir) == "" {
			return "", BadRequest("workspace is not attached")
		}
		return ResolveFileReferencePath(workspaceDir, itemPath)

	case "file_state_dir":
		return ResolveFileReferencePath(paths.StateDir, itemPath)

	case "file_cache_dir":
		return ResolveFileReferencePath(paths.CacheDir, itemPath)

	default:
		return "", BadRequest("invalid dir_name")
	}
}

func resolveFilesUploadRoot(ctx context.Context, workspaceGet WorkspaceGetFunc, paths runtimepaths.Paths, topicID string, defaultWorkspaceDir string, pendingWorkspaceDir string) (string, string, error) {
	pendingWorkspaceDir = strings.TrimSpace(pendingWorkspaceDir)
	if pendingWorkspaceDir != "" {
		dir, err := validateFileUploadDir(pendingWorkspaceDir)
		if err != nil {
			return "", "", BadRequest(strings.TrimSpace(err.Error()))
		}
		return dir, "workspace_dir", nil
	}

	topicID = strings.TrimSpace(topicID)
	if topicID != "" && workspaceGet != nil {
		resolution, err := workspaceGet(ctx, topicID)
		if err != nil {
			return "", "", err
		}
		dir := resolution.WorkspaceDir
		if strings.TrimSpace(dir) != "" {
			dir, err = validateFileUploadDir(dir)
			if err != nil {
				return "", "", BadRequest(strings.TrimSpace(err.Error()))
			}
			return dir, "workspace_dir", nil
		}
	}

	defaultWorkspaceDir = strings.TrimSpace(defaultWorkspaceDir)
	if defaultWorkspaceDir != "" {
		dir, err := validateFileUploadDir(defaultWorkspaceDir)
		if err != nil {
			return "", "", BadRequest(strings.TrimSpace(err.Error()))
		}
		return dir, "workspace_dir", nil
	}

	cacheRoot := strings.TrimSpace(paths.CacheDir)
	if cacheRoot == "" {
		return "", "", fmt.Errorf("file cache directory is not configured")
	}
	cacheDir, err := filepath.Abs(filepath.Join(cacheRoot, "console"))
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return "", "", fmt.Errorf("create file cache directory: %w", err)
	}
	return cacheDir, "file_cache_dir", nil
}

func validateFileUploadDir(rawDir string) (string, error) {
	dir, err := filepath.Abs(pathutil.ExpandHomePath(strings.TrimSpace(rawDir)))
	if err != nil {
		return "", err
	}
	info, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("workspace dir does not exist: %s", dir)
		}
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("workspace dir is not a directory: %s", dir)
	}
	return dir, nil
}

func saveUploadedFile(rootDir string, rawName string, src io.Reader) (uploadedFile, error) {
	name := strings.TrimSpace(rawName)
	if name == "" || name == "." || name == ".." || filepath.IsAbs(name) || filepath.VolumeName(name) != "" || strings.ContainsAny(name, `/\\`) {
		return uploadedFile{}, BadRequest("file name must be a single path segment")
	}

	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if stem == "" {
		stem = name
		ext = ""
	}
	for index := 0; index < 10_000; index += 1 {
		candidate := name
		if index > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", stem, index, ext)
		}
		targetPath := filepath.Join(rootDir, candidate)
		dst, err := os.OpenFile(targetPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return uploadedFile{}, err
		}

		sizeBytes, copyErr := io.Copy(dst, src)
		closeErr := dst.Close()
		if copyErr != nil || closeErr != nil {
			_ = os.Remove(targetPath)
			if copyErr != nil {
				return uploadedFile{}, copyErr
			}
			return uploadedFile{}, closeErr
		}
		return uploadedFile{
			Name:      candidate,
			Path:      candidate,
			SizeBytes: sizeBytes,
		}, nil
	}
	return uploadedFile{}, fmt.Errorf("could not allocate a unique file name for %s", name)
}

func ResolveFileReferencePath(rootDir string, itemPath string) (string, error) {
	rootDir = strings.TrimSpace(rootDir)
	if rootDir == "" {
		return "", fmt.Errorf("file root is not configured")
	}
	rootAbs, err := filepath.Abs(pathutil.ExpandHomePath(rootDir))
	if err != nil {
		return "", err
	}
	info, err := os.Stat(rootAbs)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("file root does not exist")
		}
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("file root is not a directory")
	}
	rootEval, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		return "", err
	}
	rootEval, err = filepath.Abs(rootEval)
	if err != nil {
		return "", err
	}

	itemPath = strings.TrimSpace(itemPath)
	if itemPath == "" || itemPath == "." {
		return "", BadRequest("path is required")
	}
	if filepath.IsAbs(itemPath) {
		return "", BadRequest("path must be relative")
	}
	cleanPath := filepath.Clean(itemPath)
	if cleanPath == "." || cleanPath == ".." || strings.HasPrefix(cleanPath, ".."+string(filepath.Separator)) {
		return "", BadRequest("path is outside the requested directory")
	}
	targetPath, err := filepath.Abs(filepath.Join(rootAbs, cleanPath))
	if err != nil {
		return "", err
	}
	if filepath.Clean(targetPath) != filepath.Clean(rootAbs) && !pathutil.IsWithinDir(rootAbs, targetPath) {
		return "", BadRequest("path is outside the requested directory")
	}
	targetEval, err := filepath.EvalSymlinks(targetPath)
	if err != nil {
		if os.IsNotExist(err) {
			return targetPath, nil
		}
		return "", err
	}
	targetEval, err = filepath.Abs(targetEval)
	if err != nil {
		return "", err
	}
	if filepath.Clean(targetEval) != filepath.Clean(rootEval) && !pathutil.IsWithinDir(rootEval, targetEval) {
		return "", BadRequest("path is outside the requested directory")
	}
	return targetEval, nil
}

func attachmentContentDisposition(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "download"
	}
	return fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s", asciiHeaderFilename(name), url.PathEscape(name))
}

func asciiHeaderFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "download"
	}
	var b strings.Builder
	for _, r := range name {
		if r < 0x20 || r >= 0x7f || r == '"' || r == '\\' {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "download"
	}
	return out
}

func parseTopicMetadataPath(rawPath string) (string, bool) {
	suffix := strings.TrimPrefix(strings.TrimSpace(rawPath), "/topic/")
	if suffix == rawPath || !strings.HasSuffix(suffix, "/metadata") {
		return "", false
	}
	topicPart := strings.TrimSuffix(suffix, "/metadata")
	if strings.TrimSpace(topicPart) == "" || strings.Contains(topicPart, "/") {
		return "", false
	}
	topicID, err := url.PathUnescape(topicPart)
	if err != nil || strings.TrimSpace(topicID) == "" {
		return "", false
	}
	return strings.TrimSpace(topicID), true
}

func parseApprovalDecisionPath(rawPath string) (approvalID string, action string, ok bool) {
	suffix := strings.TrimPrefix(strings.TrimSpace(rawPath), "/approvals/")
	if suffix == rawPath || suffix == "" {
		return "", "", false
	}
	parts := strings.Split(suffix, "/")
	if len(parts) != 2 {
		return "", "", false
	}
	id, err := url.PathUnescape(parts[0])
	if err != nil {
		return "", "", false
	}
	id = strings.TrimSpace(id)
	action = strings.TrimSpace(strings.ToLower(parts[1]))
	if id == "" {
		return "", "", false
	}
	switch action {
	case "approve", "deny":
		return id, action, true
	default:
		return "", "", false
	}
}

func parseApprovalPath(rawPath string) (string, bool) {
	suffix := strings.TrimPrefix(strings.TrimSpace(rawPath), "/approvals/")
	if suffix == rawPath || suffix == "" || strings.Contains(suffix, "/") {
		return "", false
	}
	approvalID, err := url.PathUnescape(suffix)
	if err != nil || strings.TrimSpace(approvalID) == "" {
		return "", false
	}
	return strings.TrimSpace(approvalID), true
}

type RoutesOptions struct {
	Mode                     string
	AgentName                string
	AgentNameFunc            func() string
	AgentProfileImageURL     string
	AgentProfileImageURLFunc func() string
	AuthToken                string
	TaskTopic                TaskTopicRoutes
	Approvals                ApprovalRoutes
	Workspace                WorkspaceRoutes
	Orchestration            plugins.Orchestrator
	Overview                 OverviewFunc
	Poke                     PokeFunc
	CronRun                  CronRunFunc
	AgentSettingsEnabled     bool
	AgentSettingsOwner       agentsettings.Owner
	AgentSettingsReader      agentsettings.Reader
	RuntimePaths             runtimepaths.Paths
	FileCacheLimits          filecache.Limits
	HealthEnabled            bool
}

const (
	auditDefaultLineLimit int64 = 50
	auditMinLineLimit     int64 = 1
	auditMaxLineLimit     int64 = 500
	logDefaultLineLimit   int64 = 300
	logMinLineLimit       int64 = 1
	logMaxLineLimit       int64 = 1000
)

var (
	logFilenamePattern = regexp.MustCompile(`^mistermorph-\d{4}-\d{2}-\d{2}\.jsonl$`)
)

type auditFileItem struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
	ModTime   string `json:"mod_time"`
	Current   bool   `json:"current"`
}

type auditLogChunk struct {
	pagination.Page[string]
	File      string `json:"file"`
	Path      string `json:"path"`
	Exists    bool   `json:"exists"`
	SizeBytes int64  `json:"size_bytes"`
}

type logChunk struct {
	pagination.Page[string]
	File      string `json:"file,omitempty"`
	Exists    bool   `json:"exists"`
	SizeBytes int64  `json:"size_bytes"`
	ModTime   string `json:"mod_time,omitempty"`
}

func RegisterRoutes(mux *http.ServeMux, opts RoutesOptions) {
	if mux == nil {
		return
	}
	mode := strings.TrimSpace(opts.Mode)
	settingsReader := agentsettings.NewReaderSnapshot(opts.AgentSettingsReader)
	capturedPaths := opts.RuntimePaths
	if capturedPaths == (runtimepaths.Paths{}) {
		capturedPaths = runtimepaths.FromReader(settingsReader)
	}
	fileCacheLimits := opts.FileCacheLimits
	if settingsReader != nil {
		if fileCacheLimits.MaxAge <= 0 {
			fileCacheLimits.MaxAge = settingsReader.GetDuration("file_cache.max_age")
		}
		if fileCacheLimits.MaxFiles <= 0 {
			fileCacheLimits.MaxFiles = settingsReader.GetInt("file_cache.max_files")
		}
		if fileCacheLimits.MaxTotalBytes <= 0 {
			fileCacheLimits.MaxTotalBytes = settingsReader.GetInt64("file_cache.max_total_bytes")
		}
	}
	if fileCacheLimits.MaxAge <= 0 {
		fileCacheLimits.MaxAge = configdefaults.DefaultFileCacheMaxAge
	}
	if fileCacheLimits.MaxFiles <= 0 {
		fileCacheLimits.MaxFiles = configdefaults.DefaultFileCacheMaxFiles
	}
	if fileCacheLimits.MaxTotalBytes <= 0 {
		fileCacheLimits.MaxTotalBytes = configdefaults.DefaultFileCacheMaxTotalBytes
	}
	statePaths := runtimeStatePathsFrom(capturedPaths)
	if strings.TrimSpace(statePaths.personaDir) != "" {
		legacy := filepath.Join(statePaths.personaDir, statepaths.LegacyProfileImageFilename)
		if err := fsstore.MoveLegacyPath(legacy, statePaths.profileImagePath); err != nil {
			slog.Default().Warn("persona_profile_image_rename_failed", "error", err)
		}
	}
	startedAt := time.Now().UTC()
	authToken := strings.TrimSpace(opts.AuthToken)
	instanceID := buildRuntimeInstanceID(capturedPaths.StateDir)
	(&routeRegistration{
		mux:             mux,
		options:         opts,
		mode:            mode,
		paths:           capturedPaths,
		statePaths:      statePaths,
		fileCacheLimits: fileCacheLimits,
		startedAt:       startedAt,
		authToken:       authToken,
		instanceID:      instanceID,
		settingsReader:  settingsReader,
	}).register()
}

type RelayOptions struct {
	Enabled    bool
	URL        string
	Token      string
	EndpointID string
}

type ServerOptions struct {
	Listen string
	Relay  RelayOptions
	Routes RoutesOptions
}

func NewHandler(opts RoutesOptions) http.Handler {
	mux := http.NewServeMux()
	RegisterRoutes(mux, opts)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write([]byte("ok\n"))
	})
	return mux
}

func daemonBodyReadTimeout(r *http.Request) time.Duration {
	if r == nil {
		return 0
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return 0
	}
	if r.URL != nil && isUploadPath(r.URL.Path) {
		return serverpolicy.UploadBodyReadTimeout
	}
	return serverpolicy.BodyReadTimeout
}

// isUploadPath reports whether a request uploads a file and so gets the longer body read timeout.
func isUploadPath(path string) bool {
	path = strings.TrimPrefix(path, runtimeAPIPath)
	return path == "/files/upload" || path == "/voice/transcribe" || path == "/settings/plugins/preview-archive"
}

func newDaemonHTTPServer(opts ServerOptions) *http.Server {
	runtimeHandler := NewHandler(opts.Routes)
	mux := http.NewServeMux()
	mux.Handle(runtimeAPIPath+"/", http.StripPrefix(runtimeAPIPath, runtimeHandler))
	mux.Handle("/", runtimeHandler)
	return &http.Server{
		Addr: opts.Listen,
		Handler: serverpolicy.WithBodyReadDeadline(
			mux,
			daemonBodyReadTimeout,
		),
		ReadHeaderTimeout: serverpolicy.ReadHeaderTimeout,
		IdleTimeout:       serverpolicy.IdleTimeout,
	}
}

func StartServer(ctx context.Context, logger *slog.Logger, opts ServerOptions) (*http.Server, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if logger == nil {
		logger = slog.Default()
	}
	listen := strings.TrimSpace(opts.Listen)
	if listen == "" && !opts.Relay.Enabled {
		return nil, errors.New("empty daemon listen address")
	}

	var ln net.Listener
	var err error
	if listen != "" {
		ln, err = net.Listen("tcp", listen)
		if err != nil {
			return nil, err
		}
	}

	opts.Listen = listen
	runtimeHandler := NewHandler(opts.Routes)
	mux := http.NewServeMux()
	mux.Handle(runtimeAPIPath+"/", http.StripPrefix(runtimeAPIPath, runtimeHandler))
	mux.Handle("/", runtimeHandler)
	srv := &http.Server{
		Addr: opts.Listen,
		Handler: serverpolicy.WithBodyReadDeadline(
			mux,
			daemonBodyReadTimeout,
		),
		ReadHeaderTimeout: serverpolicy.ReadHeaderTimeout,
		IdleTimeout:       serverpolicy.IdleTimeout,
	}

	releasePlugins := acquireRuntimePluginServices(ctx, logger, opts.Routes)
	srv.RegisterOnShutdown(releasePlugins)

	if opts.Relay.Enabled {
		sup := relaytunnel.NewSupervisor(runtimeHandler, logger)
		sup.Update(relaytunnel.Config{
			Enabled:               true,
			RelayURL:              opts.Relay.URL,
			RelayToken:            opts.Relay.Token,
			EndpointID:            opts.Relay.EndpointID,
			DefaultEndpointID:     buildRuntimeInstanceID(resolveRuntimePluginPaths(opts.Routes).StateDir),
			RuntimeAuthConfigured: strings.TrimSpace(opts.Routes.AuthToken) != "",
		})
		srv.RegisterOnShutdown(sup.Close)
		go func() {
			<-ctx.Done()
			sup.Close()
			if ln == nil {
				releasePlugins()
			}
		}()
	} else if ln == nil {
		go func() {
			<-ctx.Done()
			releasePlugins()
		}()
	}

	if ln != nil {
		go func() {
			<-ctx.Done()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = srv.Shutdown(shutdownCtx)
			cancel()
			releasePlugins()
		}()

		go func() {
			if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("daemon_server_error", "addr", listen, "error", err.Error())
			}
		}()

		logger.Info("daemon_server_start",
			"addr", listen,
			"mode", strings.TrimSpace(opts.Routes.Mode),
			"health_enabled", opts.Routes.HealthEnabled,
			"tasks_path", runtimeAPIPath+"/tasks",
		)
	}
	return srv, nil
}

func checkAuth(r *http.Request, token string) bool {
	token = strings.TrimSpace(token)
	if token == "" {
		return false
	}
	got := strings.TrimSpace(r.Header.Get("Authorization"))
	want := "Bearer " + token
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func buildDefaultOverviewPayload(mode string, startedAt time.Time) map[string]any {
	mode = strings.ToLower(strings.TrimSpace(mode))
	return map[string]any{
		"version":    buildVersion(),
		"mode":       mode,
		"started_at": startedAt.Format(time.RFC3339),
		"uptime_sec": int(time.Since(startedAt).Seconds()),
		"health":     "ok",
		"channel":    channelOverviewFromMode(mode),
		"runtime":    buildRuntimeMetrics(),
	}
}

func ensureRuntimeMetrics(payload map[string]any) {
	if payload == nil {
		return
	}
	defaults := buildRuntimeMetrics()
	current, ok := payload["runtime"].(map[string]any)
	if !ok || current == nil {
		payload["runtime"] = defaults
		return
	}
	for key, value := range defaults {
		if _, exists := current[key]; !exists {
			current[key] = value
		}
	}
	payload["runtime"] = current
}

// ensureDatabaseMetrics adds the state folder's database metrics to the payload's runtime metrics
// as "databases": each database's file name, size and row counts of named tables (dbmetrics). A
// payload that brings its own is left as it is. Without a state folder the key stays absent,
// which a client reads as "not reported", not as empty databases.
func ensureDatabaseMetrics(ctx context.Context, payload map[string]any, collector *dbmetrics.Collector) {
	if payload == nil || collector == nil {
		return
	}
	current, ok := payload["runtime"].(map[string]any)
	if !ok || current == nil {
		return
	}
	if _, exists := current["databases"]; exists {
		return
	}
	current["databases"] = collector.Collect(ctx)
}

func buildRuntimeMetrics() map[string]any {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	return map[string]any{
		"go_version":       runtime.Version(),
		"goroutines":       runtime.NumGoroutine(),
		"heap_alloc_bytes": mem.HeapAlloc,
		"heap_sys_bytes":   mem.HeapSys,
		"heap_objects":     mem.HeapObjects,
		"gc_cycles":        mem.NumGC,
	}
}

// buildRuntimeInstanceID returns the instance ID saved in the state dir, or "" when it cannot be
// read or created.
func buildRuntimeInstanceID(stateDir string) string {
	id, err := agentlink.LoadOrCreateInstanceID(stateDir)
	if err != nil {
		return ""
	}
	return id
}

func channelOverviewFromMode(mode string) map[string]any {
	telegramRunning := mode == "telegram"
	slackRunning := mode == "slack"
	mixinRunning := mode == "mixin"
	discordRunning := mode == "discord"
	return map[string]any{
		"configured":          telegramRunning || slackRunning || mixinRunning || discordRunning,
		"telegram_configured": telegramRunning,
		"slack_configured":    slackRunning,
		"mixin_configured":    mixinRunning,
		"discord_configured":  discordRunning,
		"running":             mode,
		"telegram_running":    telegramRunning,
		"slack_running":       slackRunning,
		"mixin_running":       mixinRunning,
		"discord_running":     discordRunning,
	}
}

func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info == nil {
		return "dev"
	}
	if strings.TrimSpace(info.Main.Version) == "" || strings.TrimSpace(info.Main.Version) == "(devel)" {
		return "dev"
	}
	return strings.TrimSpace(info.Main.Version)
}

type runtimeStatePaths struct {
	stateDir         string
	cacheDir         string
	contactsDir      string
	contactsActive   string
	contactsInactive string
	personaDir       string
	identityPath     string
	soulPath         string
	profileImagePath string
	heartbeatPath    string
	cronPath         string
	auditPath        string
	agentDBPath      string
}

func runtimeStatePathsFrom(paths runtimepaths.Paths) runtimeStatePaths {
	stateDir := paths.StateDir
	contactsDir := paths.ContactsDir
	// No state folder, no agent.db: joining "" would name agent.db in the working directory.
	agentDBPath := ""
	if strings.TrimSpace(stateDir) != "" {
		agentDBPath = filepath.Join(stateDir, statepaths.AgentDBFilename)
	}
	return runtimeStatePaths{
		stateDir:         stateDir,
		cacheDir:         paths.CacheDir,
		contactsDir:      contactsDir,
		contactsActive:   filepath.Join(contactsDir, "ACTIVE.md"),
		contactsInactive: filepath.Join(contactsDir, "INACTIVE.md"),
		personaDir:       paths.PersonaDir,
		identityPath:     filepath.Join(paths.PersonaDir, statepaths.IdentityFilename),
		soulPath:         filepath.Join(paths.PersonaDir, statepaths.SoulFilename),
		profileImagePath: filepath.Join(paths.PersonaDir, statepaths.ProfileImageFilename),
		heartbeatPath:    paths.HeartbeatPath,
		cronPath:         paths.CronPath,
		auditPath:        paths.AuditPath,
		agentDBPath:      agentDBPath,
	}
}

func describeFile(name, p string) map[string]any {
	_, err := os.Stat(p)
	return map[string]any{
		"name":   name,
		"path":   p,
		"exists": err == nil,
	}
}

// Kinds of state "files": a file on disk, or rows of agent.db the routes render as the file
// they were and parse back on save.
const (
	stateFileOnDisk    = ""
	stateFileIdentity  = "identity"
	stateFileSoul      = "soul"
	stateFileHeartbeat = "heartbeat"
	stateFileCron      = "cron"
)

type stateFileSpec struct {
	Name  string
	Group string
	Path  string
	// Kind is stateFileOnDisk or the rows the file stands for.
	Kind string
	// StateDir is where agent.db is, for the kinds that are rows.
	StateDir string
}

type consoleContact struct {
	contacts.Contact
	Status          contacts.Status `json:"status"`
	ProfileImageURL string          `json:"profile_image_url,omitempty"`
}

func runtimeStateFileSpecs(paths runtimeStatePaths) []stateFileSpec {
	return []stateFileSpec{
		{Name: "cron.yaml", Group: "cron", Path: paths.cronPath, Kind: stateFileCron, StateDir: paths.stateDir},
		{Name: statepaths.IdentityFilename, Group: "persona", Path: paths.agentDBPath, Kind: stateFileIdentity, StateDir: paths.stateDir},
		{Name: statepaths.SoulFilename, Group: "persona", Path: paths.agentDBPath, Kind: stateFileSoul, StateDir: paths.stateDir},
		{Name: "HEARTBEAT.md", Group: "heartbeat", Path: paths.agentDBPath, Kind: stateFileHeartbeat, StateDir: paths.stateDir},
	}
}

// describeStateFile reports whether a state file, or the rows it stands for, is there.
func describeStateFile(spec stateFileSpec) map[string]any {
	if spec.Kind == stateFileOnDisk {
		return describeFile(spec.Name, spec.Path)
	}
	exists := false
	ctx := context.Background()
	if spec.Kind == stateFileCron {
		// The TODO list is always there, empty or not.
		exists = true
	} else if store, err := personastore.ForStateDir(ctx, spec.StateDir); err == nil {
		switch spec.Kind {
		case stateFileIdentity, stateFileSoul:
			id, ok, err := store.Identity(ctx)
			exists = err == nil && ok && (spec.Kind == stateFileIdentity || strings.TrimSpace(id.Soul) != "")
		case stateFileHeartbeat:
			// The workflow list is always there, empty or not.
			exists = true
		}
	}
	return map[string]any{
		"name":   spec.Name,
		"path":   spec.Path,
		"exists": exists,
	}
}

// stateFileGroup is the group a route names; the TODO routes name the cron group "todo".
func stateFileGroup(group string) string {
	group = strings.ToLower(strings.TrimSpace(group))
	if group == "todo" {
		return "cron"
	}
	return group
}

func describeStateFiles(paths runtimeStatePaths, group string) []map[string]any {
	group = stateFileGroup(group)
	specs := runtimeStateFileSpecs(paths)
	items := make([]map[string]any, 0, len(specs))
	for _, spec := range specs {
		if group != "" && spec.Group != group {
			continue
		}
		item := describeStateFile(spec)
		item["group"] = spec.Group
		items = append(items, item)
	}
	return items
}

func resolveStateFileSpec(paths runtimeStatePaths, group string, name string) (stateFileSpec, bool) {
	group = stateFileGroup(group)
	name = strings.TrimSpace(name)
	if name == "" {
		return stateFileSpec{}, false
	}
	specs := runtimeStateFileSpecs(paths)
	for _, spec := range specs {
		if group != "" && spec.Group != group {
			continue
		}
		if strings.EqualFold(spec.Name, name) {
			return spec, true
		}
	}
	return stateFileSpec{}, false
}

func listContactsForConsole(ctx context.Context, svc *contacts.Service) ([]consoleContact, error) {
	if svc == nil {
		return nil, errors.New("contacts service unavailable")
	}
	active, err := svc.ListContacts(ctx, contacts.StatusActive)
	if err != nil {
		return nil, err
	}
	inactive, err := svc.ListContacts(ctx, contacts.StatusInactive)
	if err != nil {
		return nil, err
	}
	out := make([]consoleContact, 0, len(active)+len(inactive))
	out = append(out, attachContactStatus(active, contacts.StatusActive)...)
	out = append(out, attachContactStatus(inactive, contacts.StatusInactive)...)
	sort.SliceStable(out, func(i, j int) bool {
		left := consoleContactInteractionTimestamp(out[i])
		right := consoleContactInteractionTimestamp(out[j])
		if !left.Equal(right) {
			return left.After(right)
		}
		if out[i].Status != out[j].Status {
			return out[i].Status < out[j].Status
		}
		leftName := strings.ToLower(strings.TrimSpace(out[i].ContactNickname))
		rightName := strings.ToLower(strings.TrimSpace(out[j].ContactNickname))
		if leftName != rightName {
			return leftName < rightName
		}
		return strings.ToLower(strings.TrimSpace(out[i].ContactID)) < strings.ToLower(strings.TrimSpace(out[j].ContactID))
	})
	return out, nil
}

func attachContactProfileImageURLs(ctx context.Context, store *contacts.DBStore, items []consoleContact) error {
	if store == nil {
		return errors.New("contacts store unavailable")
	}
	contactIDs := make([]string, 0, len(items))
	for _, item := range items {
		contactIDs = append(contactIDs, item.ContactID)
	}
	revisions, err := store.ContactProfileImageRevisions(ctx, contactIDs)
	if err != nil {
		return err
	}
	for i := range items {
		if revision, ok := revisions[items[i].ContactID]; ok {
			items[i].ProfileImageURL = contactProfileImageURL(items[i].ContactID, revision)
		}
	}
	return nil
}

func contactProfileImageURL(contactID string, revision time.Time) string {
	query := url.Values{}
	query.Set("contact_id", strings.TrimSpace(contactID))
	query.Set("v", strconv.FormatInt(revision.UTC().Unix(), 10))
	return "/contacts/profile_image?" + query.Encode()
}

func attachContactStatus(items []contacts.Contact, status contacts.Status) []consoleContact {
	out := make([]consoleContact, 0, len(items))
	for _, item := range items {
		out = append(out, consoleContact{
			Contact: item,
			Status:  status,
		})
	}
	return out
}

func getConsoleContactByID(ctx context.Context, svc *contacts.Service, contactID string) (consoleContact, bool, error) {
	contactID = strings.TrimSpace(contactID)
	if contactID == "" {
		return consoleContact{}, false, nil
	}
	items, err := listContactsForConsole(ctx, svc)
	if err != nil {
		return consoleContact{}, false, err
	}
	for _, item := range items {
		if strings.TrimSpace(item.ContactID) == contactID {
			return item, true, nil
		}
	}
	return consoleContact{}, false, nil
}

func consoleContactInteractionTimestamp(item consoleContact) time.Time {
	if item.LastInteractionAt == nil || item.LastInteractionAt.IsZero() {
		return time.Time{}
	}
	return item.LastInteractionAt.UTC()
}

// handleStateFileDetail reads and saves a state file, or the rows it stands for.
func handleStateFileDetail(w http.ResponseWriter, r *http.Request, spec stateFileSpec) {
	switch spec.Kind {
	case stateFileIdentity, stateFileSoul, stateFileHeartbeat:
		handlePersonaFileDetail(w, r, spec)
	case stateFileCron:
		handleCronFileDetail(w, r, spec)
	default:
		handleTextFileDetail(w, r, spec.Name, spec.Path)
	}
}

// handleCronFileDetail serves the TODO list as the cron.yaml text it was; a save parses the text
// and replaces the list, validated as the file was.
func handleCronFileDetail(w http.ResponseWriter, r *http.Request, spec stateFileSpec) {
	store := cronstore.NewStore(spec.Path)
	switch r.Method {
	case http.MethodGet:
		file, _, err := store.Read()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		content, err := cronstore.RenderFile(file)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"name": spec.Name, "content": content})
	case http.MethodPut:
		var req struct {
			Content string `json:"content"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		file, err := cronstore.ParseFile(req.Content)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := store.Write(file); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "name": spec.Name})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func handleTextFileDetail(w http.ResponseWriter, r *http.Request, name, filePath string) {
	switch r.Method {
	case http.MethodGet:
		content, exists, err := fsstore.ReadText(filePath)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if !exists {
			http.Error(w, "file not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name":    name,
			"content": content,
		})
		return

	case http.MethodPut:
		var req struct {
			Content string `json:"content"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if err := fsstore.EnsureDir(filepath.Dir(filePath), 0o700); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := fsstore.WriteTextAtomic(filePath, req.Content, fsstore.FileOptions{}); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":   true,
			"name": name,
		})
		return

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
}

const personaProfileImageMaxBytes = 2 << 20

func handlePersonaProfileImage(w http.ResponseWriter, r *http.Request, profileImagePath string) {
	switch r.Method {
	case http.MethodGet:
		raw, err := os.ReadFile(profileImagePath)
		if err != nil {
			if os.IsNotExist(err) {
				http.Error(w, "profile image not found", http.StatusNotFound)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "image/webp")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
		return

	case http.MethodPut:
		contentType := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
		if contentType != "" {
			mediaType, _, err := mime.ParseMediaType(contentType)
			if err != nil || !strings.EqualFold(mediaType, "image/webp") {
				http.Error(w, "profile image must be image/webp", http.StatusBadRequest)
				return
			}
		}
		limited := io.LimitReader(r.Body, personaProfileImageMaxBytes+1)
		raw, err := io.ReadAll(limited)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if len(raw) == 0 {
			http.Error(w, "profile image body is required", http.StatusBadRequest)
			return
		}
		if len(raw) > personaProfileImageMaxBytes {
			http.Error(w, "profile image body is too large", http.StatusRequestEntityTooLarge)
			return
		}
		if err := fsstore.WriteBytesAtomic(profileImagePath, raw, fsstore.FileOptions{}); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
		})
		return

	case http.MethodDelete:
		if err := os.Remove(profileImagePath); err != nil && !os.IsNotExist(err) {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
		})
		return

	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
}

type todoRuntimeSettingsReader interface {
	GetBool(string) bool
	GetDuration(string) time.Duration
}

func todoRuntimeSettings(reader agentsettings.Reader) todoRuntimeSettingsReader {
	if reader == nil {
		reader = agentsettings.NewReaderSnapshot(nil)
	}
	return reader
}

func todoSystemTasks(reader agentsettings.Reader) []cronstore.Task {
	settings := todoRuntimeSettings(reader)
	if !settings.GetBool("cron.enabled") || !settings.GetBool("heartbeat.enabled") {
		return nil
	}
	schedule, _, _, ok := cronstore.HeartbeatIntervalScheduleWithFallback(
		settings.GetDuration("heartbeat.interval"),
		configdefaults.DefaultHeartbeatInterval,
	)
	if !ok {
		return nil
	}
	return []cronstore.Task{cronstore.HeartbeatTask(schedule)}
}

type runtimeLLMProfileOption struct {
	Name              string `json:"name"`
	InferenceProvider string `json:"inference_provider,omitempty"`
	Model             string `json:"model,omitempty"`
	// EvaluateOnly profiles serve only the decision route, so chats cannot pick them.
	EvaluateOnly bool `json:"evaluate_only,omitempty"`
}

type runtimeLLMProfileCatalog struct {
	Default runtimeLLMProfileOption `json:"default"`
	// BuiltinDefault is the built-in default profile (top-level `llm.*`, name "default"),
	// without applying `llm.routes.main_loop`. Exposed as `llm_default_route` on `/todo/tasks`.
	BuiltinDefault runtimeLLMProfileOption   `json:"-"`
	Items          []runtimeLLMProfileOption `json:"items"`
	// Privacy is the model of the `privacy` route, which an incognito topic runs on unless a
	// profile is picked there; absent while the route is not set (then it is Default's).
	Privacy *runtimeLLMProfileOption `json:"privacy,omitempty"`
	// JobsDefaultRoute is the model of the `awareness` route (falling back to `heartbeat`),
	// which a scheduled job with no profile runs on; absent while neither route is configured
	// (jobs then run on BuiltinDefault).
	JobsDefaultRoute *runtimeLLMProfileOption `json:"jobs_default_route,omitempty"`
}

func runtimeLLMRouteOption(values llmutil.RuntimeValues, purpose string) *runtimeLLMProfileOption {
	if !llmutil.RouteConfigured(values, purpose) {
		return nil
	}
	route, err := llmutil.ResolveRoute(values, purpose)
	if err != nil {
		return nil
	}
	option := runtimeLLMProfileOption{
		Name:  strings.TrimSpace(route.Profile),
		Model: strings.TrimSpace(route.ClientConfig.Model),
	}
	option.InferenceProvider = strings.TrimSpace(route.Values.InferenceProvider)
	if option.InferenceProvider == "" {
		option.InferenceProvider = strings.TrimSpace(route.ClientConfig.Provider)
	}
	return &option
}

func runtimeLLMProfiles(reader agentsettings.Reader) (runtimeLLMProfileCatalog, error) {
	defaultOption := runtimeLLMProfileOption{Name: llmutil.RouteProfileDefault}
	catalog := runtimeLLMProfileCatalog{
		Default:        defaultOption,
		BuiltinDefault: defaultOption,
		Items:          []runtimeLLMProfileOption{},
	}
	if reader == nil {
		return catalog, nil
	}
	values, err := llmutil.RuntimeValuesFromReader(reader)
	if err != nil {
		return runtimeLLMProfileCatalog{}, err
	}
	catalog.BuiltinDefault.InferenceProvider = strings.TrimSpace(values.InferenceProvider)
	catalog.BuiltinDefault.Model = strings.TrimSpace(values.Model)
	if profile, resolveErr := llmutil.ResolveProfile(values, llmutil.RouteProfileDefault); resolveErr == nil {
		catalog.BuiltinDefault.InferenceProvider = strings.TrimSpace(profile.Values.InferenceProvider)
		if catalog.BuiltinDefault.InferenceProvider == "" {
			catalog.BuiltinDefault.InferenceProvider = strings.TrimSpace(profile.ClientConfig.Provider)
		}
		catalog.BuiltinDefault.Model = strings.TrimSpace(profile.ClientConfig.Model)
	}
	catalog.Default = catalog.BuiltinDefault
	if route, resolveErr := llmutil.ResolveRoute(values, llmutil.RoutePurposeMainLoop); resolveErr == nil {
		catalog.Default.InferenceProvider = strings.TrimSpace(route.Values.InferenceProvider)
		if catalog.Default.InferenceProvider == "" {
			catalog.Default.InferenceProvider = strings.TrimSpace(route.ClientConfig.Provider)
		}
		catalog.Default.Model = strings.TrimSpace(route.ClientConfig.Model)
	}
	catalog.Privacy = runtimeLLMRouteOption(values, llmutil.RoutePurposePrivacy)
	catalog.JobsDefaultRoute = runtimeLLMRouteOption(values, llmutil.RoutePurposeAwareness)
	names := make([]string, 0, len(values.Profiles))
	profileConfigs := make(map[string]llmutil.ProfileConfig, len(values.Profiles))
	for name, config := range values.Profiles {
		if name = strings.TrimSpace(name); name != "" && name != llmutil.RouteProfileDefault {
			names = append(names, name)
			profileConfigs[name] = config
		}
	}
	sort.Strings(names)
	profiles := make([]runtimeLLMProfileOption, 0, len(names))
	for _, name := range names {
		option := runtimeLLMProfileOption{Name: name}
		profile, err := llmutil.ResolveProfile(values, name)
		if err == nil {
			option.InferenceProvider = strings.TrimSpace(profile.Values.InferenceProvider)
			if option.InferenceProvider == "" {
				option.InferenceProvider = strings.TrimSpace(profile.ClientConfig.Provider)
			}
			option.Model = strings.TrimSpace(profile.ClientConfig.Model)
			option.EvaluateOnly = profile.ClientConfig.EvaluateOnly
		} else {
			config := profileConfigs[name]
			option.InferenceProvider = strings.TrimSpace(config.InferenceProvider)
			option.Model = strings.TrimSpace(config.Model)
		}
		profiles = append(profiles, option)
	}
	catalog.Items = profiles
	return catalog, nil
}

type todoChatOption struct {
	ChatID    string    `json:"chat_id"`
	Platform  string    `json:"platform,omitempty"`
	Type      string    `json:"type,omitempty"`
	Name      string    `json:"name"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
}

// cronTopicTitler is a topic store that keeps a topic per TODO item, such as the Console's.
type cronTopicTitler interface {
	SetCronTopicTitle(taskID, title string) error
}

// todoTaskView is a job as the TODO API answers it: the stored job, and the warnings worked out
// for it as the list is read (see cronstore.Store.Warnings). Warnings are never stored, and a
// write that carries them has them ignored.
type todoTaskView struct {
	cronstore.Task
	Warnings []string `json:"warnings,omitempty"`
}

func todoTaskViews(ctx context.Context, store *cronstore.Store, tasks []cronstore.Task) []todoTaskView {
	warnings := store.Warnings(ctx, tasks)
	views := make([]todoTaskView, 0, len(tasks))
	for _, task := range tasks {
		views = append(views, todoTaskView{Task: task, Warnings: warnings[strings.TrimSpace(task.ID)]})
	}
	return views
}

// topics, when it keeps a topic per TODO item, has the saved items' topics renamed after them.
func handleTodoTasks(w http.ResponseWriter, r *http.Request, cronPath string, stateDir string, contactsDir string, mode string, settingsReader agentsettings.Reader, topics TopicReader) {
	store := cronstore.NewStore(cronPath)
	var defaultRoute runtimeLLMProfileOption
	var jobsDefaultRoute *runtimeLLMProfileOption
	var profiles []runtimeLLMProfileOption
	if r.Method == http.MethodGet || r.Method == http.MethodPut {
		catalog, err := runtimeLLMProfiles(settingsReader)
		if err != nil {
			http.Error(w, strings.TrimSpace(err.Error()), http.StatusInternalServerError)
			return
		}
		defaultRoute = catalog.BuiltinDefault
		jobsDefaultRoute = catalog.JobsDefaultRoute
		profiles = catalog.Items
	}
	switch r.Method {
	case http.MethodGet:
		tasks, revision, err := store.Snapshot(r.Context())
		if err != nil {
			http.Error(w, strings.TrimSpace(err.Error()), todoStoreErrorStatus(err, http.StatusInternalServerError))
			return
		}
		payload := map[string]any{
			"version":           cronstore.Version,
			"exists":            true,
			"revision":          revision,
			"task_count":        len(tasks),
			"tasks":             todoTaskViews(r.Context(), store, tasks),
			"system_tasks":      todoSystemTasks(settingsReader),
			"heartbeat_enabled": todoRuntimeSettings(settingsReader).GetBool("heartbeat.enabled"),
			"llm_default_route": defaultRoute,
			"llm_profiles":      profiles,
			"available_coders":  todoAvailableCoders(settingsReader),
			"chat_options":      todoChatOptions(r.Context(), stateDir, contactsDir, mode),
			"runs":              cronstore.Runs(cronPath),
		}
		if jobsDefaultRoute != nil {
			payload["jobs_default_route"] = jobsDefaultRoute
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payload)
		return

	case http.MethodPut:
		var req struct {
			Tasks []cronstore.Task `json:"tasks"`
			// Revision, when sent, is the revision the list was read at (GET's "revision"): the
			// save is refused with 409 when the list has changed since, so a job a tool or another
			// window added or changed meanwhile is not overwritten.
			Revision *int64 `json:"revision,omitempty"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		tasks := req.Tasks
		if tasks == nil {
			tasks = []cronstore.Task{}
		}
		for i := range tasks {
			// A new job without an ID gets one; the ones it has are kept.
			if strings.TrimSpace(tasks[i].ID) == "" {
				tasks[i].ID = cronstore.NewJobID()
			}
		}
		file := cronstore.File{Version: cronstore.Version, Tasks: tasks}
		var revision int64
		var err error
		if req.Revision != nil {
			revision, err = store.WriteAtRevision(r.Context(), file, *req.Revision)
		} else if err = store.Write(file); err == nil {
			revision, err = store.Revision(r.Context())
		}
		if err != nil {
			http.Error(w, strings.TrimSpace(err.Error()), todoStoreErrorStatus(err, http.StatusBadRequest))
			return
		}
		if titler, ok := topics.(cronTopicTitler); ok {
			for _, task := range file.Tasks {
				title := strings.TrimSpace(task.Title)
				if title == "" {
					title = cronstore.DefaultTaskTitle
				}
				// The items are saved; a topic that could not be renamed is renamed by the
				// item's next run.
				_ = titler.SetCronTopicTitle(task.ID, title)
			}
		}
		payload := map[string]any{
			"ok":                true,
			"version":           file.Version,
			"revision":          revision,
			"task_count":        len(file.Tasks),
			"tasks":             todoTaskViews(r.Context(), store, file.Tasks),
			"system_tasks":      todoSystemTasks(settingsReader),
			"heartbeat_enabled": todoRuntimeSettings(settingsReader).GetBool("heartbeat.enabled"),
			"llm_default_route": defaultRoute,
			"llm_profiles":      profiles,
			"available_coders":  todoAvailableCoders(settingsReader),
			"chat_options":      todoChatOptions(r.Context(), stateDir, contactsDir, mode),
			"runs":              cronstore.Runs(cronPath),
		}
		if jobsDefaultRoute != nil {
			payload["jobs_default_route"] = jobsDefaultRoute
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payload)
		return

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
}

// todoStoreErrorStatus is the status of a failed read or save of the job list: 409 for a save of
// a stale list and for a legacy import that needs fixing first (see cronstore.ImportError),
// otherwise fallback.
func todoStoreErrorStatus(err error, fallback int) int {
	var importErr *cronstore.ImportError
	if errors.Is(err, cronstore.ErrRevisionConflict) || errors.As(err, &importErr) {
		return http.StatusConflict
	}
	return fallback
}

func todoAvailableCoders(settingsReader agentsettings.Reader) map[string]bool {
	coderEnv := coderEnvFromSettings(settingsReader)
	out := make(map[string]bool, len(coderusage.Backends))
	for _, backend := range coderusage.Backends {
		_, _, err := findCoderCommand(backend, coderEnv)
		out[backend] = err == nil
	}
	return out
}

func todoChatOptions(ctx context.Context, stateDir string, contactsDir string, mode string) []todoChatOption {
	store := chatinfo.NewStore(contactsDir)
	items, _, err := store.Read(ctx)
	if err != nil {
		items = nil
	}
	capacity := len(items)
	if strings.EqualFold(strings.TrimSpace(mode), "console") {
		capacity++
	}
	out := make([]todoChatOption, 0, capacity)
	if strings.EqualFold(strings.TrimSpace(mode), "console") {
		out = append(out, todoChatOption{
			ChatID:   cronstore.ConsoleNotificationChatID,
			Platform: "console",
			Type:     "user",
			Name:     "Console User",
		})
	}
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		chatID := strings.TrimSpace(item.ChatID)
		key := strings.ToLower(chatID)
		if chatID == "" || seen[key] {
			continue
		}
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = chatID
		}
		seen[key] = true
		out = append(out, todoChatOption{
			ChatID:    chatID,
			Platform:  strings.TrimSpace(item.Platform),
			Type:      strings.TrimSpace(item.Type),
			Name:      name,
			ExpiresAt: item.ExpiresAt,
		})
	}
	// Newly observed conversations are selectable before their remote profiles
	// have been fetched. Reading local contacts keeps this endpoint network-free.
	candidates, err := chatinfo.ActiveContactCandidateIDs(ctx, stateDir, contactsDir)
	if err == nil {
		for _, chatID := range candidates {
			key := strings.ToLower(chatID)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, todoChatOption{
				ChatID:   chatID,
				Platform: chatinfo.PlatformFromChatID(chatID),
				Name:     chatID,
			})
		}
	}
	return out
}

func handleContactsChatProfile(w http.ResponseWriter, r *http.Request, contactsDir string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	store := chatinfo.NewStore(contactsDir)
	items, exists, err := store.Read(r.Context())
	if err != nil {
		http.Error(w, strings.TrimSpace(err.Error()), http.StatusInternalServerError)
		return
	}
	if !exists {
		items = []chatinfo.Info{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"exists":     exists,
		"item_count": len(items),
		"items":      items,
	})
}

// handleTodoRuns lists the TODO items this runtime has queued or running now, and how its
// recent runs ended ("finished"), so a client that stopped one can confirm how it ended.
func handleTodoRuns(w http.ResponseWriter, r *http.Request, cronPath string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"runs":     cronstore.Runs(cronPath),
		"finished": cronstore.FinishedRuns(cronPath),
	})
}

// handleTodoRunHistory serves GET /todo/runs/history: the runs the job store has recorded, newest
// first. job_id keeps one job's runs; from and to (RFC 3339) keep the runs queued at or after from
// and before to; limit bounds the answer (50 by default, 500 at most).
func handleTodoRunHistory(w http.ResponseWriter, r *http.Request, cronPath string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	values := r.URL.Query()
	query := cronstore.RunHistoryQuery{JobID: strings.TrimSpace(values.Get("job_id"))}
	for name, target := range map[string]*time.Time{"from": &query.From, "to": &query.To} {
		raw := strings.TrimSpace(values.Get(name))
		if raw == "" {
			continue
		}
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			http.Error(w, "invalid "+name+": want an RFC 3339 time, such as 2026-11-22T09:00:00Z", http.StatusBadRequest)
			return
		}
		*target = parsed
	}
	if !query.From.IsZero() && !query.To.IsZero() && !query.From.Before(query.To) {
		http.Error(w, "invalid range: from must be before to", http.StatusBadRequest)
		return
	}
	limit, err := parseInt64QueryParamInRange(values.Get("limit"), cronstore.RunHistoryDefaultLimit, 1, cronstore.RunHistoryMaxLimit)
	if err != nil {
		http.Error(w, fmt.Sprintf("invalid limit: want 1 to %d", cronstore.RunHistoryMaxLimit), http.StatusBadRequest)
		return
	}
	query.Limit = int(limit)
	runs, err := cronstore.NewStore(cronPath).RunHistory(r.Context(), query)
	if err != nil {
		http.Error(w, strings.TrimSpace(err.Error()), todoStoreErrorStatus(err, http.StatusInternalServerError))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"items": runs,
		"limit": query.Limit,
	})
}

// handleTodoTaskAction serves POST /todo/tasks/{id}/run and POST /todo/tasks/{id}/stop.
func handleTodoTaskAction(w http.ResponseWriter, r *http.Request, cronPath string, cronRun CronRunFunc) {
	id, action, ok := parseTodoTaskAction(r.URL)
	if !ok {
		http.Error(w, "invalid cron task path", http.StatusBadRequest)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if action == "stop" {
		handleTodoTaskStop(w, r, cronPath, id)
		return
	}
	handleTodoTaskRun(w, r, cronPath, cronRun, id)
}

// handleTodoTaskStop stops one execution of a TODO item: the body names it by its run_id (from
// GET /todo/runs), so a request meant for a run that has ended never stops a later one. The item,
// its schedule and its later runs stay as they are. The answer is the execution's state, not a
// promise: 202 "stopping" while it winds down (its end then shows in GET /todo/runs "finished"),
// 200 with how it ended ("done", "failed", "canceled") when it already had, 404 "not_found".
func handleTodoTaskStop(w http.ResponseWriter, r *http.Request, cronPath string, id string) {
	var req struct {
		RunID string `json:"run_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		writeTodoStopJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	runID := strings.TrimSpace(req.RunID)
	if runID == "" {
		writeTodoStopJSON(w, http.StatusBadRequest, map[string]any{"error": "run_id is required"})
		return
	}
	result := cronstore.StopRun(cronPath, id, runID)
	switch result.Status {
	case cronstore.StopStopping:
		writeTodoStopJSON(w, http.StatusAccepted, result)
	case cronstore.StopNotFound:
		writeTodoStopJSON(w, http.StatusNotFound, map[string]any{
			"error":  "this run is not running",
			"status": result.Status,
			"id":     result.ID,
			"run_id": result.RunID,
		})
	default:
		writeTodoStopJSON(w, http.StatusOK, result)
	}
}

func writeTodoStopJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func handleTodoTaskRun(w http.ResponseWriter, r *http.Request, cronPath string, cronRun CronRunFunc, id string) {
	if cronRun == nil {
		http.Error(w, "cron runner is unavailable", http.StatusServiceUnavailable)
		return
	}
	store := cronstore.NewStore(cronPath)
	task, found, err := store.FindByID(id)
	if err != nil {
		http.Error(w, strings.TrimSpace(err.Error()), http.StatusInternalServerError)
		return
	}
	if !found {
		http.Error(w, "cron task not found", http.StatusNotFound)
		return
	}
	if err := cronstore.ValidateTask(task); err != nil {
		http.Error(w, strings.TrimSpace(err.Error()), http.StatusBadRequest)
		return
	}
	runID, err := cronRun(r.Context(), cronstore.RunRequest{Task: task, Cause: cronstore.RunCause{Kind: cronstore.CauseManual}})
	if err != nil {
		if errors.Is(err, ErrCronBusy) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
		return
	}
	payload := map[string]any{
		"ok":           true,
		"id":           strings.TrimSpace(task.ID),
		"triggered_at": time.Now().UTC().Format(time.RFC3339),
	}
	if runID != "" {
		payload["run_id"] = runID
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(payload)
}

// handleJobPoke serves POST /poke/{job_id}: it queues one run of the job, started by its poke
// trigger. The request body, read under /poke's limits, goes to the run as source data in a block
// of its own (see promptprofile.AppendWakeSignalBlock), never as part of the job's instructions;
// a poke without a body starts the run all the same.
//
// 202 with the queued run; 404 for a job that is not in the list; 409 when the job has no poke
// trigger, is switched off, or is already queued or running; 413 for a body over the limit; 503
// when this runtime has no cron loop.
func handleJobPoke(w http.ResponseWriter, r *http.Request, cronPath string, cronRun CronRunFunc, jobID string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	input, err := readPokeInput(r)
	if err != nil {
		if errors.Is(err, ErrPokeBodyTooLarge) {
			http.Error(w, strings.TrimSpace(err.Error()), http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, strings.TrimSpace(err.Error()), http.StatusBadRequest)
		return
	}
	task, found, err := cronstore.NewStore(cronPath).FindByID(jobID)
	if err != nil {
		http.Error(w, strings.TrimSpace(err.Error()), todoStoreErrorStatus(err, http.StatusInternalServerError))
		return
	}
	if !found {
		http.Error(w, "job not found: "+jobID, http.StatusNotFound)
		return
	}
	trigger, ok := cronstore.TriggerOfKind(task, cronstore.TriggerPoke)
	if !ok {
		http.Error(w, "job "+jobID+" has no poke trigger; add one to start it with POST /poke/{job_id}", http.StatusConflict)
		return
	}
	if !cronstore.TaskEnabled(task) {
		http.Error(w, "job "+jobID+" is switched off", http.StatusConflict)
		return
	}
	if cronRun == nil {
		http.Error(w, "cron runner is unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := cronstore.ValidateTask(task); err != nil {
		http.Error(w, strings.TrimSpace(err.Error()), http.StatusConflict)
		return
	}
	runID, err := cronRun(r.Context(), cronstore.RunRequest{
		Task:  task,
		Cause: cronstore.RunCause{Kind: cronstore.CausePoke, TriggerID: trigger.ID},
		Input: input,
	})
	if err != nil {
		if errors.Is(err, ErrCronBusy) {
			http.Error(w, "job "+jobID+" is already queued or running", http.StatusConflict)
			return
		}
		http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":         true,
		"job_id":     strings.TrimSpace(task.ID),
		"run_id":     runID,
		"trigger_id": trigger.ID,
		"status":     cronstore.RunStatusQueued,
		"poked_at":   time.Now().UTC().Format(time.RFC3339Nano),
	})
}

// parseJobPokePath reads the job ID of /poke/{job_id}.
func parseJobPokePath(u *url.URL) (string, bool) {
	if u == nil {
		return "", false
	}
	rawPath := u.EscapedPath()
	if rawPath == "" {
		rawPath = u.Path
	}
	rest := strings.TrimPrefix(rawPath, "/poke/")
	if rest == rawPath || rest == "" || strings.Contains(rest, "/") {
		return "", false
	}
	id, err := url.PathUnescape(rest)
	if err != nil || strings.TrimSpace(id) == "" {
		return "", false
	}
	return strings.TrimSpace(id), true
}

// parseTodoTaskAction reads /todo/tasks/{id}/{action}.
func parseTodoTaskAction(u *url.URL) (string, string, bool) {
	if u == nil {
		return "", "", false
	}
	rawPath := u.EscapedPath()
	if rawPath == "" {
		rawPath = u.Path
	}
	rest := strings.TrimPrefix(rawPath, "/todo/tasks/")
	if rest == rawPath {
		return "", "", false
	}
	cut := strings.LastIndex(rest, "/")
	if cut < 0 {
		return "", "", false
	}
	idRaw, action := rest[:cut], rest[cut+1:]
	if strings.TrimSpace(idRaw) == "" || strings.Contains(idRaw, "/") || (action != "run" && action != "stop") {
		return "", "", false
	}
	id, err := url.PathUnescape(idRaw)
	if err != nil {
		return "", "", false
	}
	id = strings.TrimSpace(id)
	return id, action, id != ""
}

func diagnoseDirWritable(id, p string) map[string]any {
	fi, err := os.Stat(p)
	if err != nil {
		return map[string]any{"id": id, "ok": false, "detail": err.Error()}
	}
	if !fi.IsDir() {
		return map[string]any{"id": id, "ok": false, "detail": "not a directory"}
	}
	fd, err := os.CreateTemp(p, ".diag_write_*")
	if err != nil {
		return map[string]any{"id": id, "ok": false, "detail": err.Error()}
	}
	name := fd.Name()
	_ = fd.Close()
	_ = os.Remove(name)
	return map[string]any{"id": id, "ok": true}
}

// diagnoseAgentDB checks that agent.db opens and passes a quick integrity check.
func diagnoseAgentDB(id, p string) map[string]any {
	ctx := context.Background()
	db, err := agentdb.Open(ctx, p)
	if err != nil {
		return map[string]any{"id": id, "ok": false, "detail": err.Error()}
	}
	defer func() { _ = db.Close() }()
	var result string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&result); err != nil {
		return map[string]any{"id": id, "ok": false, "detail": err.Error()}
	}
	if result != "ok" {
		return map[string]any{"id": id, "ok": false, "detail": result}
	}
	return map[string]any{"id": id, "ok": true}
}

func diagnoseFileReadable(id, p string) map[string]any {
	fi, err := os.Stat(p)
	if err != nil {
		return map[string]any{"id": id, "ok": false, "detail": err.Error()}
	}
	if fi.IsDir() {
		return map[string]any{"id": id, "ok": false, "detail": "is a directory"}
	}
	fd, err := os.Open(p)
	if err != nil {
		return map[string]any{"id": id, "ok": false, "detail": err.Error()}
	}
	_ = fd.Close()
	return map[string]any{"id": id, "ok": true}
}

func isAuditFamilyFileName(baseName, name string) bool {
	baseName = strings.TrimSpace(baseName)
	name = strings.TrimSpace(name)
	if baseName == "" || name == "" {
		return false
	}
	if name == baseName || strings.HasPrefix(name, baseName+".") {
		return true
	}
	ext := filepath.Ext(baseName)
	if ext == "" {
		return false
	}
	stem := strings.TrimSuffix(baseName, ext)
	if stem == "" || !strings.HasPrefix(name, stem+".") {
		return false
	}
	suffix := strings.TrimPrefix(name, stem+".")
	if suffix == "" {
		return false
	}
	return strings.HasSuffix(suffix, ext) || strings.Contains(suffix, ext+".")
}

func listAuditFiles(basePath string) ([]auditFileItem, error) {
	basePath = strings.TrimSpace(basePath)
	if basePath == "" {
		return []auditFileItem{}, nil
	}

	dirPath := filepath.Dir(basePath)
	baseName := filepath.Base(basePath)

	entries, err := os.ReadDir(dirPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []auditFileItem{}, nil
		}
		return nil, err
	}

	type sortableAuditFileItem struct {
		item  auditFileItem
		unixN int64
	}
	items := make([]sortableAuditFileItem, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := strings.TrimSpace(entry.Name())
		if name == "" {
			continue
		}
		if !isAuditFamilyFileName(baseName, name) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		modTime := info.ModTime().UTC()
		items = append(items, sortableAuditFileItem{
			item: auditFileItem{
				Name:      name,
				Path:      filepath.Join(dirPath, name),
				SizeBytes: info.Size(),
				ModTime:   modTime.Format(time.RFC3339),
				Current:   name == baseName,
			},
			unixN: modTime.UnixNano(),
		})
	}

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].item.Current != items[j].item.Current {
			return items[i].item.Current
		}
		if items[i].unixN != items[j].unixN {
			return items[i].unixN > items[j].unixN
		}
		return items[i].item.Name > items[j].item.Name
	})

	out := make([]auditFileItem, 0, len(items))
	for _, it := range items {
		out = append(out, it.item)
	}
	return out, nil
}

func resolveAuditFilePath(basePath, name string) (string, error) {
	basePath = strings.TrimSpace(basePath)
	if basePath == "" {
		return "", fmt.Errorf("guard audit path is not configured")
	}
	baseName := filepath.Base(basePath)
	name = strings.TrimSpace(name)
	if name == "" {
		return basePath, nil
	}
	if strings.Contains(name, "/") || strings.Contains(name, "\\") {
		return "", fmt.Errorf("invalid file name")
	}
	if !isAuditFamilyFileName(baseName, name) {
		return "", fmt.Errorf("invalid file name")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(basePath), name)), nil
}

func parseInt64QueryParamInRange(raw string, fallback, min, max int64) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, err
	}
	if v < min || v > max {
		return 0, fmt.Errorf("out of range")
	}
	return v, nil
}

func readAuditLogChunk(filePath string, cursor string, limit int64) (auditLogChunk, error) {
	if limit <= 0 {
		limit = auditDefaultLineLimit
	}
	chunk := auditLogChunk{
		Page: pagination.PageWithCursor([]string{}, int(limit), ""),
		Path: strings.TrimSpace(filePath),
	}
	if chunk.Path == "" {
		return chunk, fmt.Errorf("missing audit file path")
	}
	fileID := filepath.Base(chunk.Path)
	page, err := fsstore.ReadLineFilesPage([]fsstore.LineFile{{ID: fileID, Path: chunk.Path}}, cursor, int(limit))
	if err != nil {
		if errors.Is(err, pagination.ErrInvalidCursor) {
			return chunk, BadRequest("invalid cursor")
		}
		return chunk, err
	}
	chunk.Page = page.Page
	chunk.Exists = page.Exists
	chunk.SizeBytes = page.SizeBytes
	return chunk, nil
}

type logFileRef struct {
	Name string
	Path string
	Date time.Time
}

func readLatestLogChunk(dirPath string, cursorRaw string, limit int64) (logChunk, error) {
	if limit <= 0 {
		limit = logDefaultLineLimit
	}
	chunk := logChunk{
		Page: pagination.PageWithCursor([]string{}, int(limit), ""),
	}
	dirPath = strings.TrimSpace(dirPath)
	if dirPath == "" {
		return chunk, fmt.Errorf("log directory is not configured")
	}

	files, err := listLogFiles(dirPath)
	if err != nil {
		return chunk, err
	}
	if len(files) == 0 {
		return chunk, nil
	}

	if strings.TrimSpace(cursorRaw) == "" {
		today := "mistermorph-" + time.Now().Local().Format("2006-01-02") + ".jsonl"
		for i, item := range files {
			if item.Name == today {
				files = files[i:]
				break
			}
		}
	}
	lineFiles := make([]fsstore.LineFile, 0, len(files))
	for _, file := range files {
		lineFiles = append(lineFiles, fsstore.LineFile{ID: file.Name, Path: file.Path})
	}
	page, err := fsstore.ReadLineFilesPage(lineFiles, cursorRaw, int(limit))
	if err != nil {
		if errors.Is(err, pagination.ErrInvalidCursor) {
			return chunk, BadRequest("invalid cursor")
		}
		return chunk, err
	}
	chunk.Page = page.Page
	chunk.File = page.FileID
	chunk.Exists = page.Exists
	chunk.SizeBytes = page.SizeBytes
	if !page.ModTime.IsZero() {
		chunk.ModTime = page.ModTime.Format(time.RFC3339)
	}
	return chunk, nil
}

func listLogFiles(dirPath string) ([]logFileRef, error) {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []logFileRef{}, nil
		}
		return nil, err
	}
	files := make([]logFileRef, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := strings.TrimSpace(entry.Name())
		if !logFilenamePattern.MatchString(name) {
			continue
		}
		date, err := time.ParseInLocation("2006-01-02", strings.TrimSuffix(strings.TrimPrefix(name, "mistermorph-"), ".jsonl"), time.Local)
		if err != nil {
			continue
		}
		files = append(files, logFileRef{
			Name: name,
			Path: filepath.Join(dirPath, name),
			Date: date,
		})
	}
	sort.SliceStable(files, func(i, j int) bool {
		if !files[i].Date.Equal(files[j].Date) {
			return files[i].Date.After(files[j].Date)
		}
		return files[i].Name > files[j].Name
	})
	return files, nil
}

func BuildTaskID(prefix string, parts ...any) string {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		prefix = "task"
	}
	buf := make([]string, 0, len(parts)+1)
	buf = append(buf, prefix)
	for _, part := range parts {
		buf = append(buf, sanitizeTaskIDPart(fmt.Sprint(part)))
	}
	return strings.Join(buf, "_")
}

func sanitizeTaskIDPart(part string) string {
	part = strings.TrimSpace(part)
	if part == "" {
		return "x"
	}
	replacer := strings.NewReplacer("/", "_", "\\", "_", " ", "_", ":", "_", "?", "_", "#", "_", "&", "_", "=", "_", ".", "_")
	part = replacer.Replace(part)
	part = strings.Trim(part, "_")
	if part == "" {
		return "x"
	}
	return part
}
