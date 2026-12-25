package pluginjs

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

// DownloadedMedia is what a JS fetchMedia hook (via host.downloadToCache) returns.
type DownloadedMedia struct {
	Path     string `json:"path"`
	FileName string `json:"fileName,omitempty"`
	MIMEType string `json:"mimeType,omitempty"`
	Size     int64  `json:"size,omitempty"`
}
