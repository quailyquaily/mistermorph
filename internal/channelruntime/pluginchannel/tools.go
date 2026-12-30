package pluginchannel

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/filecache"
)

// ReactTool lets the agent add an emoji reaction in channels that declare "reactions" and export addReaction.
type ReactTool struct {
	platform         string
	chatID           string
	defaultMessageID string
	react            func(ctx context.Context, req ReactionRequest) error
}

// NewReactToolForSchema returns an inert message_react tool for parameter schema inspection.
func NewReactToolForSchema(platform string) *ReactTool {
	return newReactTool(platform, "", "", nil)
}

func newReactTool(platform, chatID, defaultMessageID string, react func(context.Context, ReactionRequest) error) *ReactTool {
	return &ReactTool{
		platform:         strings.TrimSpace(platform),
		chatID:           strings.TrimSpace(chatID),
		defaultMessageID: strings.TrimSpace(defaultMessageID),
		react:            react,
	}
}

func (t *ReactTool) Name() string { return "message_react" }

func (t *ReactTool) Description() string {
	return fmt.Sprintf("Adds an emoji reaction to a message in this %s conversation. Prefer this for lightweight acknowledgements.", t.platform)
}

func (t *ReactTool) ParameterSchema() string {
	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"message_id": map[string]any{"type": "string", "description": "Message to react to. Optional; defaults to the triggering message."},
			"emoji":      map[string]any{"type": "string", "description": "Emoji reaction to add (for example 👍 or <:name:id>)."},
		},
		"required": []string{"emoji"},
	}
	raw, _ := json.MarshalIndent(schema, "", "  ")
	return string(raw)
}

func (t *ReactTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	if t == nil || t.react == nil || t.chatID == "" {
		return "", fmt.Errorf("message_react is disabled")
	}
	messageID := t.defaultMessageID
	if v, ok := params["message_id"].(string); ok && strings.TrimSpace(v) != "" {
		messageID = strings.TrimSpace(v)
	}
	if messageID == "" {
		return "", fmt.Errorf("missing required param: message_id")
	}
	emoji, _ := params["emoji"].(string)
	emoji = strings.TrimSpace(emoji)
	if emoji == "" {
		return "", fmt.Errorf("missing required param: emoji")
	}
	if err := t.react(ctx, ReactionRequest{
		ChatID:    t.chatID,
		MessageID: messageID,
		Emoji:     emoji,
	}); err != nil {
		return "", err
	}
	return "reacted with " + emoji, nil
}

// sendMediaTool sends a file under file_cache_dir to the conversation's chat as a photo or as a
// voice message, through the channel's sendFile with SendFileRequest.As.
type sendMediaTool struct {
	name        string
	description string
	pathHint    string
	sentAs      string
	send        func(ctx context.Context, path, filename, caption string) error
	cacheDir    string
	maxBytes    int64
}

// NewSendPhotoToolForSchema and NewSendVoiceToolForSchema return inert send_photo and send_voice
// tools for parameter schema inspection.
func NewSendPhotoToolForSchema(platform string, maxBytes int64) *sendMediaTool {
	return newSendPhotoTool(platform, nil, "", maxBytes)
}

func NewSendVoiceToolForSchema(platform string, maxBytes int64) *sendMediaTool {
	return newSendVoiceTool(platform, nil, "", maxBytes)
}

func newSendPhotoTool(platform string, send func(context.Context, string, string, string) error, cacheDir string, maxBytes int64) *sendMediaTool {
	return &sendMediaTool{
		name:        "send_photo",
		description: fmt.Sprintf("Sends a local image under file_cache_dir to this %s chat as an inline photo. Use send_file instead, where there is one, to deliver it as a document.", strings.TrimSpace(platform)),
		pathHint:    "Path to a local image file under file_cache_dir, absolute or relative to that directory.",
		sentAs:      "photo",
		send:        send,
		cacheDir:    strings.TrimSpace(cacheDir),
		maxBytes:    maxBytes,
	}
}

func newSendVoiceTool(platform string, send func(context.Context, string, string, string) error, cacheDir string, maxBytes int64) *sendMediaTool {
	return &sendMediaTool{
		name:        "send_voice",
		description: fmt.Sprintf("Sends a local audio file under file_cache_dir to this %s chat as a voice message. It only sends an existing file; generate one first when there is none.", strings.TrimSpace(platform)),
		pathHint:    "Path to a local audio file under file_cache_dir, absolute or relative to that directory. Recommended: an .ogg (Opus) or .mp3 file.",
		sentAs:      "voice message",
		send:        send,
		cacheDir:    strings.TrimSpace(cacheDir),
		maxBytes:    maxBytes,
	}
}

func (t *sendMediaTool) Name() string { return t.name }

// Deferred reports whether tool search hides the tool until the model finds it.
func (t *sendMediaTool) Deferred() bool { return true }

func (t *sendMediaTool) Description() string {
	return fmt.Sprintf("%s Files over %d MB are refused.", t.description, t.maxBytes>>20)
}

func (t *sendMediaTool) ParameterSchema() string {
	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"path":     map[string]any{"type": "string", "description": t.pathHint},
			"filename": map[string]any{"type": "string", "description": "Optional file name. Defaults to the file basename."},
			"caption":  map[string]any{"type": "string", "description": "Optional text sent with it."},
		},
		"required": []string{"path"},
	}
	raw, _ := json.MarshalIndent(schema, "", "  ")
	return string(raw)
}

func (t *sendMediaTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	if t == nil || t.send == nil {
		return "", fmt.Errorf("%s is disabled", t.name)
	}
	rawPath, _ := params["path"].(string)
	if rawPath = strings.TrimSpace(rawPath); rawPath == "" {
		return "", fmt.Errorf("missing required param: path")
	}
	path, err := filecache.ResolveFile(t.cacheDir, rawPath, t.maxBytes)
	if err != nil {
		return "", err
	}
	filename, _ := params["filename"].(string)
	if filename = strings.TrimSpace(filename); filename == "" {
		filename = filepath.Base(path)
	}
	filename = filecache.SanitizeFilename(filename)
	caption, _ := params["caption"].(string)
	if err := t.send(ctx, path, filename, strings.TrimSpace(caption)); err != nil {
		return "", err
	}
	return fmt.Sprintf("sent %s: %s", t.sentAs, filename), nil
}
