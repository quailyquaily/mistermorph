package pluginchannel

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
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
