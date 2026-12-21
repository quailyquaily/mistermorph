package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/livesend"
)

// ChannelPostTool publishes a public timeline post or multi-post thread on a post-capable running
// channel (such as the X JS channel plugin). Execution is restricted to owner sessions and
// scheduled cron/heartbeat runs.
type ChannelPostTool struct{}

func NewChannelPostTool() *ChannelPostTool {
	return &ChannelPostTool{}
}

func (t *ChannelPostTool) Name() string { return "channel_post" }

func (t *ChannelPostTool) Description() string {
	return "Publishes a public post or multi-post thread to a connected social channel timeline (such as X). " +
		"Long text is split automatically into a reply thread when it exceeds a single post's character limit, " +
		"or you can pass an explicit `thread` array for exact per-post boundaries. " +
		"Optionally set `reply_to_post_id` to reply to a specific post or `quote_post_id` to quote a post."
}

func (t *ChannelPostTool) ParameterSchema() string {
	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"text": map[string]any{
				"type":        "string",
				"description": "Post content. Automatically split into a thread if longer than the platform's single-post limit.",
			},
			"thread": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Optional explicit list of posts to publish sequentially as a thread instead of automatic splitting.",
			},
			"reply_to_post_id": map[string]any{
				"type":        "string",
				"description": "Optional post/tweet ID to reply to.",
			},
			"quote_post_id": map[string]any{
				"type":        "string",
				"description": "Optional post/tweet ID to quote.",
			},
			"channel": map[string]any{
				"type":        "string",
				"description": "Optional channel ID (for example x_js). Defaults to the active post-capable channel when only one is running.",
			},
		},
	}
	raw, _ := json.MarshalIndent(schema, "", "  ")
	return string(raw)
}

func (t *ChannelPostTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	if !livesend.CanPublishPost(ctx) {
		return "", livesend.ErrPostUnauthorized
	}
	text, _ := params["text"].(string)
	text = strings.TrimSpace(text)

	var thread []string
	if rawList, ok := params["thread"].([]any); ok {
		for _, item := range rawList {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				thread = append(thread, strings.TrimSpace(s))
			}
		}
	} else if strList, ok := params["thread"].([]string); ok {
		for _, s := range strList {
			if strings.TrimSpace(s) != "" {
				thread = append(thread, strings.TrimSpace(s))
			}
		}
	}

	if text == "" && len(thread) == 0 {
		return "", fmt.Errorf("channel_post requires non-empty text or thread")
	}

	replyToID, _ := params["reply_to_post_id"].(string)
	quotePostID, _ := params["quote_post_id"].(string)
	channel, _ := params["channel"].(string)

	res, err := livesend.PublishPost(ctx, channel, livesend.PostRequest{
		Text:        text,
		Thread:      thread,
		ReplyToID:   strings.TrimSpace(replyToID),
		QuotePostID: strings.TrimSpace(quotePostID),
	})
	if err != nil {
		return "", err
	}
	out, _ := json.Marshal(map[string]any{
		"channel":  res.Channel,
		"post_ids": res.PostIDs,
		"url":      res.URL,
	})
	return string(out), nil
}
