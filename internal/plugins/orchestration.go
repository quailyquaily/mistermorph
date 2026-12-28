package plugins

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// ErrCodeCapabilityNotDeclared is returned (HTTP 403) when a plugin calling a capability-gated
// host API is missing, disabled, or does not declare the required capability in its manifest.
const ErrCodeCapabilityNotDeclared = "capability_not_declared"

// CapabilityError is a fail-closed refusal for a capability-gated plugin host API.
type CapabilityError struct {
	Status  int
	Code    string
	Message string
}

func (e *CapabilityError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func (e *CapabilityError) HTTPStatus() int {
	if e == nil || e.Status <= 0 {
		return http.StatusForbidden
	}
	return e.Status
}

func (e *CapabilityError) ErrorCode() string {
	if e == nil || strings.TrimSpace(e.Code) == "" {
		return ErrCodeCapabilityNotDeclared
	}
	return e.Code
}

// NewCapabilityNotDeclaredError returns a 403 capability_not_declared error.
func NewCapabilityNotDeclaredError(message string) *CapabilityError {
	msg := strings.TrimSpace(message)
	if msg == "" {
		msg = "plugin does not declare the required capability"
	}
	return &CapabilityError{
		Status:  http.StatusForbidden,
		Code:    ErrCodeCapabilityNotDeclared,
		Message: msg,
	}
}

// CheckInstalledAndEnabled verifies that plugins are not globally disabled and that pluginName
// names an installed, currently enabled, loadable plugin in s.
func (s *Store) CheckInstalledAndEnabled(pluginsEnabled, pluginName string) (*Plugin, error) {
	if s == nil || strings.TrimSpace(s.stateDir) == "" {
		return nil, fmt.Errorf("plugins store is unavailable")
	}
	if strings.EqualFold(strings.TrimSpace(pluginsEnabled), "false") {
		return nil, fmt.Errorf("plugins are disabled")
	}
	name := strings.TrimSpace(pluginName)
	if name == "" {
		return nil, fmt.Errorf("plugin name is required")
	}
	if !ValidName(name) {
		return nil, fmt.Errorf("plugin %q is not installed", name)
	}
	records, err := s.List()
	if err != nil {
		return nil, fmt.Errorf("plugins index could not be read: %v", err)
	}
	for _, r := range records {
		if r.Name != name {
			continue
		}
		if !r.Enabled {
			return nil, fmt.Errorf("plugin %q is disabled", name)
		}
		p, loadErr := s.Load(r)
		if loadErr != nil {
			return nil, fmt.Errorf("plugin %q could not be loaded: %v", name, loadErr)
		}
		return p, nil
	}
	return nil, fmt.Errorf("plugin %q is not installed", name)
}

// CheckCapability verifies that plugins are not globally disabled, that pluginName names an
// installed and currently enabled plugin in s, and that its manifest declares capability.
// Any missing, disabled, unreadable, or undeclared state fails closed with 403 capability_not_declared.
func (s *Store) CheckCapability(pluginsEnabled, pluginName, capability string) (*Plugin, error) {
	p, err := s.CheckInstalledAndEnabled(pluginsEnabled, pluginName)
	if err != nil {
		return nil, NewCapabilityNotDeclaredError(err.Error())
	}
	if !p.HasCapability(capability) {
		return nil, NewCapabilityNotDeclaredError(fmt.Sprintf("plugin %q does not declare the %q capability", strings.TrimSpace(pluginName), capability))
	}
	return p, nil
}

// CheckOrchestrationCapability verifies that pluginName is installed, enabled, and declares
// "capabilities": ["orchestration"].
func CheckOrchestrationCapability(stateDir, pluginsEnabled, pluginName string) (*Plugin, error) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, NewCapabilityNotDeclaredError("plugins state directory is unavailable")
	}
	return NewStore(stateDir).CheckCapability(pluginsEnabled, pluginName, CapabilityOrchestration)
}

// VerifyInstalledAndEnabledPlugins verifies that every plugin name in pluginNames is installed,
// enabled, and loadable in stateDir's plugin store, reusing the same lookup as CheckCapability.
func VerifyInstalledAndEnabledPlugins(stateDir, pluginsEnabled string, pluginNames []string) error {
	if len(pluginNames) == 0 {
		return nil
	}
	if strings.TrimSpace(stateDir) == "" {
		return fmt.Errorf("plugins state directory is unavailable")
	}
	store := NewStore(stateDir)
	for _, name := range pluginNames {
		if _, err := store.CheckInstalledAndEnabled(pluginsEnabled, name); err != nil {
			return err
		}
	}
	return nil
}

// OrchestrationWorktreeInherit and OrchestrationWorktreeNew are the valid worktree modes for
// OrchestrationCreateRequest.
const (
	OrchestrationWorktreeInherit = "inherit"
	OrchestrationWorktreeNew     = "new"
	OrchestrationMaxStatusBatch  = 128
	OrchestrationDefaultReadLim  = 20
	OrchestrationMaxReadLim      = 100
)

// OrchestrationCreateRequest is POST /plugins/orchestration/topics.
type OrchestrationCreateRequest struct {
	Plugin        string   `json:"plugin,omitempty"`
	Title         string   `json:"title"`
	Task          string   `json:"task,omitempty"`
	Workspace     string   `json:"workspace,omitempty"`
	Worktree      string   `json:"worktree,omitempty"`
	Coder         string   `json:"coder,omitempty"`
	Role          string   `json:"role,omitempty"`
	ModelProfile  string   `json:"model_profile,omitempty"`
	OriginSession string   `json:"origin_session,omitempty"`
	AttachPlugins []string `json:"attach_plugins,omitempty"`
}

// OrchestrationCreateResponse is the result of creating an orchestrated topic.
type OrchestrationCreateResponse struct {
	TopicID      string `json:"topic_id"`
	SessionID    string `json:"session_id"`
	TaskID       string `json:"task_id,omitempty"`
	WorkspaceDir string `json:"workspace_dir,omitempty"`
}

// OrchestrationSendRequest is POST /plugins/orchestration/send.
type OrchestrationSendRequest struct {
	Plugin       string `json:"plugin,omitempty"`
	SessionID    string `json:"session_id"`
	Text         string `json:"text"`
	OnlyIfIdleMS int    `json:"only_if_idle_ms,omitempty"`
}

// OrchestrationSendResponse is the result of a message or atomic idle-doorbell send.
type OrchestrationSendResponse struct {
	Delivered bool   `json:"delivered"`
	Reason    string `json:"reason,omitempty"`
	State     string `json:"state,omitempty"`
	TaskID    string `json:"task_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
}

// OrchestrationStatusRequest is POST /plugins/orchestration/status.
type OrchestrationStatusRequest struct {
	Plugin   string   `json:"plugin,omitempty"`
	Sessions []string `json:"sessions"`
}

// OrchestrationUsage reports token and USD spend recorded for a topic when usage records exist.
type OrchestrationUsage struct {
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	TotalTokens  int     `json:"total_tokens"`
	CostUSD      float64 `json:"cost_usd"`
}

// OrchestrationSessionStatus is one entry of OrchestrationStatusResponse.Sessions.
type OrchestrationSessionStatus struct {
	Exists       bool                `json:"exists"`
	State        string              `json:"state,omitempty"`
	UpdatedAt    string              `json:"updated_at,omitempty"`
	SettledAt    string              `json:"settled_at,omitempty"`
	WaitingKind  string              `json:"waiting_kind,omitempty"`
	AskSummary   string              `json:"ask_summary,omitempty"`
	LastReply    string              `json:"last_reply,omitempty"`
	WorkspaceDir string              `json:"workspace_dir,omitempty"`
	Coder        string              `json:"coder,omitempty"`
	Usage        *OrchestrationUsage `json:"usage,omitempty"`
}

// OrchestrationStatusResponse maps requested session IDs to their status.
type OrchestrationStatusResponse struct {
	Sessions map[string]OrchestrationSessionStatus `json:"sessions"`
}

// OrchestrationReadRequest is GET /plugins/orchestration/messages.
type OrchestrationReadRequest struct {
	Plugin    string `json:"plugin,omitempty"`
	SessionID string `json:"session_id"`
	Limit     int    `json:"limit,omitempty"`
}

// OrchestrationMessage is one bounded, secret-redacted transcript message.
type OrchestrationMessage struct {
	Role      string `json:"role"`
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
}

// OrchestrationReadResponse is the transcript excerpt returned by read.
type OrchestrationReadResponse struct {
	SessionID string                 `json:"session_id"`
	Messages  []OrchestrationMessage `json:"messages"`
}

// OrchestrationStopRequest is POST /plugins/orchestration/stop.
type OrchestrationStopRequest struct {
	Plugin    string `json:"plugin,omitempty"`
	SessionID string `json:"session_id"`
}

// OrchestrationStopResponse reports whether an active turn was stopped.
type OrchestrationStopResponse struct {
	Stopped bool `json:"stopped"`
}

// Orchestrator implements the sanctioned plugin multi-topic orchestration surface.
type Orchestrator interface {
	CreateTopic(ctx context.Context, req OrchestrationCreateRequest) (OrchestrationCreateResponse, error)
	SendMessage(ctx context.Context, req OrchestrationSendRequest) (OrchestrationSendResponse, error)
	Status(ctx context.Context, req OrchestrationStatusRequest) (OrchestrationStatusResponse, error)
	ReadMessages(ctx context.Context, req OrchestrationReadRequest) (OrchestrationReadResponse, error)
	StopTopic(ctx context.Context, req OrchestrationStopRequest) (OrchestrationStopResponse, error)
}
