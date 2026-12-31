package pluginchannel

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/jobtriggers"
	"github.com/quailyquaily/mistermorph/internal/pluginjs"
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
	AddressingThresholdsSet       bool
	AddressingTimeout             time.Duration
	TaskTimeout                   time.Duration
	MaxConcurrency                int
	FileCacheDir                  string
	ServerListen                  string
	ServerAuthToken               string
	ServerMaxQueue                int
	ServerRelay                   daemonruntime.RelayOptions
	BusMaxInFlight                int
	AgentLimits                   agent.Limits
	EngineToolsConfig             agent.EngineToolsConfig
	InspectPrompt                 bool
	InspectRequest                bool
	TaskStore                     daemonruntime.TaskView
	Poke                          daemonruntime.PokeFunc
	CronRun                       daemonruntime.CronRunFunc
	Orchestration                 plugins.Orchestrator
	// JobTriggers, when set, starts the jobs whose message triggers watch a chat of this channel.
	JobTriggers *jobtriggers.Dispatcher
	// FailFastOffline returns the run(host) error immediately instead of retrying when the plugin
	// transitions to the "offline" state (for example on a refused auth token). Standalone CLI runs
	// enable this; managed runtimes leave it false so the channel stays supervised.
	FailFastOffline bool
	OnStatusChange  func(StatusReport)
	// Observer, when set, is told of the messages that pass through the channel: what a program
	// that embeds the runtime watches a bot with.
	Observer Observer
}

// Observer is told of the messages that pass through a running channel. Each function may be nil,
// is called on the goroutine that handles the message, and must not block; a panic in one is
// logged and goes no further.
type Observer struct {
	// OnInbound is called for each message the plugin hands over, before anything decides whether
	// it is answered.
	OnInbound func(context.Context, InboundEvent)
	// OnReply is called when the answer to a message has been sent.
	OnReply func(context.Context, ReplyEvent)
	// OnError is called when a message's task fails, when its answer cannot be sent, and when the
	// plugin's run function stops with an error (ChatID is "" then).
	OnError func(context.Context, ErrorEvent)
}

// ReplyEvent is an answer the channel sent.
type ReplyEvent struct {
	ChatID string
	// MessageID is the message that was answered.
	MessageID string
	TaskID    string
	Text      string
}

// The stages an ErrorEvent names.
const (
	ErrorStageRunTask   = "run_task"
	ErrorStageSendReply = "send_reply"
	ErrorStageConnect   = "connect"
)

// ErrorEvent is a failure of the channel.
type ErrorEvent struct {
	Stage     string
	ChatID    string
	MessageID string
	TaskID    string
	Err       error
}

func (o Observer) inbound(ctx context.Context, logger *slog.Logger, ev InboundEvent) {
	if o.OnInbound != nil {
		observe(logger, "on_inbound", func() { o.OnInbound(ctx, ev) })
	}
}

func (o Observer) reply(ctx context.Context, logger *slog.Logger, ev ReplyEvent) {
	if o.OnReply != nil {
		observe(logger, "on_reply", func() { o.OnReply(ctx, ev) })
	}
}

func (o Observer) failure(ctx context.Context, logger *slog.Logger, ev ErrorEvent) {
	if o.OnError != nil && ev.Err != nil {
		observe(logger, "on_error", func() { o.OnError(ctx, ev) })
	}
}

func observe(logger *slog.Logger, name string, fn func()) {
	defer func() {
		if r := recover(); r != nil && logger != nil {
			logger.Warn("plugin_channel_observer_panic", "observer", name, "panic", fmt.Sprint(r))
		}
	}()
	fn()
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
	// Size is the file's size in bytes; 0 when it could not be read.
	Size     int64  `json:"size,omitempty"`
	MIMEType string `json:"mimeType,omitempty"`
	Caption  string `json:"caption,omitempty"`
	ReplyTo  string `json:"replyTo,omitempty"`
	// As is how to send the file: "file" (also when empty), "photo" or "voice".
	As string `json:"as,omitempty"`
	// Width and Height are a picture's size in pixels, given with As "photo" when the file is a
	// PNG, JPEG or GIF the runtime could read the size of; 0 otherwise.
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
}

// The ways a file is sent (SendFileRequest.As).
const (
	SendAsFile  = "file"
	SendAsPhoto = "photo"
	SendAsVoice = "voice"
)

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

// QuestionOption is one choice of a question; Index is what host.deliverQuestion gives back.
type QuestionOption struct {
	Index       int    `json:"index"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type QuestionPromptRequest struct {
	ChatID      string           `json:"chatId"`
	ReplyTo     string           `json:"replyTo,omitempty"`
	QuestionID  string           `json:"questionId"`
	Text        string           `json:"text"`
	ChoicesOnly bool             `json:"choicesOnly,omitempty"`
	Options     []QuestionOption `json:"options,omitempty"`
}

type QuestionUpdateRequest struct {
	ChatID        string `json:"chatId"`
	MessageID     string `json:"messageId"`
	QuestionID    string `json:"questionId"`
	Answered      bool   `json:"answered"`
	SelectedIndex *int   `json:"selectedIndex,omitempty"`
	AnswerText    string `json:"answerText,omitempty"`
	Outcome       string `json:"outcome"`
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

// The events a channel module sends to its host are the host's own types (internal/pluginjs).
type (
	DownloadedMedia     = pluginjs.DownloadedMedia
	MediaItem           = pluginjs.MediaItem
	InboundEvent        = pluginjs.InboundEvent
	ApprovalClickEvent  = pluginjs.ApprovalClickEvent
	QuestionClickEvent  = pluginjs.QuestionClickEvent
	QuestionClickResult = pluginjs.QuestionClickResult
	StatusReport        = pluginjs.StatusReport

	jsHost        = pluginjs.Host
	jsHostOptions = pluginjs.Options
)

var startJSHost = pluginjs.Start
