package pluginchannel

import (
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/plugins"
)

type HandleModelCommandFunc func(text string) (string, bool, error)
type HandleSkillCommandFunc func(currentLoaded []string) (string, error)

// Dependencies provides the shared runtime services needed to run a JS channel plugin.
type Dependencies struct {
	depsutil.CommonDependencies
	HandleModelCommand HandleModelCommandFunc
	HandleSkillCommand HandleSkillCommandFunc
}

// RunOptions configures a running JS channel plugin instance.
type RunOptions struct {
	Plugin                        *plugins.Plugin
	Config                        map[string]any
	RedactSecrets                 []string
	GroupTriggerMode              string
	RecordUntriggered             bool
	AddressingConfidenceThreshold float64
	AddressingInterjectThreshold  float64
	AddressingTimeout             time.Duration
	TaskTimeout                   time.Duration
	MaxConcurrency                int
	FileCacheDir                  string
	ServerListen                  string
	ServerAuthToken               string
	ServerMaxQueue                int
	BusMaxInFlight                int
	AgentLimits                   agent.Limits
	EngineToolsConfig             agent.EngineToolsConfig
	InspectPrompt                 bool
	InspectRequest                bool
	TaskStore                     daemonruntime.TaskView
	Poke                          daemonruntime.PokeFunc
	CronRun                       daemonruntime.CronRunFunc
	OnStatusChange                func(StatusReport)
}

// MediaItem describes an attachment on an inbound message before it is downloaded on demand.
type MediaItem struct {
	ID       string         `json:"id,omitempty"`
	URL      string         `json:"url,omitempty"`
	Kind     string         `json:"kind,omitempty"` // "image" | "file"
	Name     string         `json:"name,omitempty"`
	MIMEType string         `json:"mimeType,omitempty"`
	Size     int64          `json:"size,omitempty"`
	Meta     map[string]any `json:"meta,omitempty"`
}

// DownloadedMedia is what a JS fetchMedia hook (via host.downloadToCache) returns.
type DownloadedMedia struct {
	Path     string `json:"path"`
	FileName string `json:"fileName,omitempty"`
	MIMEType string `json:"mimeType,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

// InboundEvent is one inbound event pushed from channel.js via host.deliver(event).
type InboundEvent struct {
	// Mode is "chat" (default: private DM or group conversation) or "mention" (public social post
	// reply chain where intermediate progress, commands, errors, and approvals are never posted).
	Mode             string      `json:"mode,omitempty"`
	ChatID           string      `json:"chatId"`
	ChatType         string      `json:"chatType,omitempty"` // "dm" (default) | "group"
	GuildID          string      `json:"guildId,omitempty"`
	MessageID        string      `json:"messageId"`
	ReplyTo          string      `json:"replyTo,omitempty"`
	SenderID         string      `json:"senderId"`
	SenderName       string      `json:"senderName,omitempty"`
	SenderIsBot      bool        `json:"senderIsBot,omitempty"`
	Text             string      `json:"text"`
	ThreadContext    []string    `json:"threadContext,omitempty"`
	MentionedSelf    bool        `json:"mentionedSelf,omitempty"`
	RepliedToSelf    bool        `json:"repliedToSelf,omitempty"`
	InteractionToken string      `json:"interactionToken,omitempty"`
	SentAt           string      `json:"sentAt,omitempty"`
	Unsupported      bool        `json:"unsupported,omitempty"`
	Media            []MediaItem `json:"media,omitempty"`
}

// ApprovalClickEvent is an interactive approval button press reported via host.deliverApproval(ev).
type ApprovalClickEvent struct {
	ApprovalID string `json:"approvalId"`
	UserID     string `json:"userId"`
	ChatID     string `json:"chatId,omitempty"`
	Approved   bool   `json:"approved"`
}

// StatusReport is the live channel status reported via host.setStatus(st).
type StatusReport struct {
	State   string         `json:"state"`
	Account string         `json:"account,omitempty"`
	Detail  string         `json:"detail,omitempty"`
	Extra   map[string]any `json:"extra,omitempty"`
}

type SendTextRequest struct {
	ChatID           string `json:"chatId"`
	Text             string `json:"text"`
	ReplyTo          string `json:"replyTo,omitempty"`
	InteractionToken string `json:"interactionToken,omitempty"`
}

type SendTextResult struct {
	MessageID string `json:"messageId,omitempty"`
}

type EditTextRequest struct {
	ChatID    string `json:"chatId"`
	MessageID string `json:"messageId"`
	Text      string `json:"text"`
}

type DeleteMessageRequest struct {
	ChatID    string `json:"chatId"`
	MessageID string `json:"messageId"`
}

type SendFileRequest struct {
	ChatID   string `json:"chatId"`
	Target   string `json:"target,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	PeerID   string `json:"peerId,omitempty"`
	Path     string `json:"path"`
	Name     string `json:"name"`
	MIMEType string `json:"mimeType,omitempty"`
	Caption  string `json:"caption,omitempty"`
	ReplyTo  string `json:"replyTo,omitempty"`
}

type TypingRequest struct {
	ChatID string `json:"chatId"`
}

type ReactionRequest struct {
	ChatID    string `json:"chatId"`
	MessageID string `json:"messageId"`
	Emoji     string `json:"emoji"`
}

type ApprovalPromptRequest struct {
	ChatID     string `json:"chatId"`
	ReplyTo    string `json:"replyTo,omitempty"`
	ApprovalID string `json:"approvalId"`
	ToolName   string `json:"toolName,omitempty"`
	Text       string `json:"text"`
	ExpiresAt  string `json:"expiresAt,omitempty"`
}

type ApprovalUpdateRequest struct {
	ChatID     string `json:"chatId"`
	MessageID  string `json:"messageId"`
	ApprovalID string `json:"approvalId"`
	Approved   bool   `json:"approved"`
	Actor      string `json:"actor,omitempty"`
	Outcome    string `json:"outcome"`
}

type MentionReplyRequest struct {
	ChatID  string `json:"chatId"`
	ReplyTo string `json:"replyTo"`
	Text    string `json:"text"`
}

type ProactiveSendRequest struct {
	Target   string `json:"target"`
	Protocol string `json:"protocol"`
	PeerID   string `json:"peerId"`
	Text     string `json:"text,omitempty"`
	FilePath string `json:"filePath,omitempty"`
	FileName string `json:"fileName,omitempty"`
	Caption  string `json:"caption,omitempty"`
}

type RunHookResult struct {
	RetryAfterMS int `json:"retryAfterMs,omitempty"`
}
