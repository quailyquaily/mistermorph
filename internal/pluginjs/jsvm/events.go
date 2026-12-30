package jsvm

// ChannelMeta describes a channel plugin's metadata exposed on host.channel.
type ChannelMeta struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	MaxTextLength int      `json:"maxTextLength"`
	MaxFileBytes  int64    `json:"maxFileBytes"`
	Capabilities  []string `json:"capabilities"`
}

// MediaItem describes an attachment on an inbound message before it is downloaded on demand.
type MediaItem struct {
	ID       string         `json:"id,omitempty"`
	URL      string         `json:"url,omitempty"`
	Kind     string         `json:"kind,omitempty"` // "image" | "voice" | "audio" | "file"
	Name     string         `json:"name,omitempty"`
	MIMEType string         `json:"mimeType,omitempty"`
	Size     int64          `json:"size,omitempty"`
	Meta     map[string]any `json:"meta,omitempty"`
}

// InboundEvent is one inbound event pushed from channel.js via host.deliver(event).
type InboundEvent struct {
	Mode             string      `json:"mode,omitempty"`
	ChatID           string      `json:"chatId"`
	ChatType         string      `json:"chatType,omitempty"` // "dm" (default) | "group"
	GuildID          string      `json:"guildId,omitempty"`
	MessageID        string      `json:"messageId"`
	ReplyTo          string      `json:"replyTo,omitempty"`
	SenderID         string      `json:"senderId"`
	SenderName       string      `json:"senderName,omitempty"`
	SenderUsername   string      `json:"senderUsername,omitempty"` // the service's handle, with or without "@"
	SenderIsBot      bool        `json:"senderIsBot,omitempty"`
	SenderIsOwner    bool        `json:"senderIsOwner,omitempty"` // the channel knows the sender for one of its configured owners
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

// QuestionClickEvent is a press of a question's choice button reported via host.deliverQuestion(ev).
type QuestionClickEvent struct {
	QuestionID  string `json:"questionId"`
	OptionIndex int    `json:"optionIndex"`
	UserID      string `json:"userId"`
	ChatID      string `json:"chatId,omitempty"`
}

// QuestionClickResult is what host.deliverQuestion resolves to. Answered is false for a button of
// a question that is closed, so the module can say so.
type QuestionClickResult struct {
	Answered bool `json:"answered"`
}

// StatusReport is the live channel status reported via host.setStatus(st).
type StatusReport struct {
	State   string         `json:"state"`
	Account string         `json:"account,omitempty"`
	Detail  string         `json:"detail,omitempty"`
	Extra   map[string]any `json:"extra,omitempty"`
}

// DownloadedMedia is what a JS fetchMedia hook (via host.downloadToCache) returns.
type DownloadedMedia struct {
	Path     string `json:"path"`
	FileName string `json:"fileName,omitempty"`
	MIMEType string `json:"mimeType,omitempty"`
	Size     int64  `json:"size,omitempty"`
	// SHA256 and MD5 are the digests of the bytes that were written, in lower-case hex.
	SHA256 string `json:"sha256,omitempty"`
	MD5    string `json:"md5,omitempty"`
}

// JSThrowError represents an exception thrown or promise rejected by JavaScript code,
// with secrets already redacted from both Message and Detail.
type JSThrowError struct {
	Message string
	Detail  string
}

func (e *JSThrowError) Error() string {
	if e == nil {
		return ""
	}
	if e.Detail != "" {
		return e.Detail
	}
	return e.Message
}
