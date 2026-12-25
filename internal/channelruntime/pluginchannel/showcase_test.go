package pluginchannel

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/livesend"
	"github.com/quailyquaily/mistermorph/internal/plugins"
)

func TestShowcaseChannelPluginModule(t *testing.T) {
	showcaseRoot, err := filepath.Abs(filepath.Join("..", "..", "..", "plugins", "showcase"))
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	p, err := plugins.Load(showcaseRoot, plugins.LoadOptions{DataDir: dataDir})
	if err != nil {
		t.Fatalf("Load(plugins/showcase): %v", err)
	}
	if p.Channel == nil || p.Channel.ID != "showcase" {
		t.Fatalf("expected showcase channel spec, got %+v", p.Channel)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	host, err := startJSHost(ctx, jsHostOptions{
		Plugin: p,
		Config: map[string]any{
			"badge_label": "SHOWCASE",
			"api_secret":  "redacted-secret",
		},
		RedactSecrets: []string{"redacted-secret"},
		FileCacheDir:  t.TempDir(),
	})
	if err != nil {
		t.Fatalf("startJSHost(showcase): %v", err)
	}
	defer host.Close()

	var sent SendTextResult
	if err := host.CallHook(ctx, "sendText", SendTextRequest{
		ChatID: "showcase:demo",
		Text:   "Hello loopback channel!",
	}, &sent); err != nil {
		t.Fatalf("sendText: %v", err)
	}
	if sent.MessageID == "" {
		t.Fatalf("expected non-empty messageId, got %+v", sent)
	}

	var postRes livesend.PostResult
	if err := host.CallHook(ctx, "createPost", livesend.PostRequest{
		Text: "Timeline post from Showcase test",
	}, &postRes); err != nil {
		t.Fatalf("createPost: %v", err)
	}
	if postRes.Channel != "showcase" || len(postRes.PostIDs) != 1 || postRes.URL == "" {
		t.Fatalf("createPost result = %+v", postRes)
	}

	if err := host.CallHook(ctx, "sendProactive", ProactiveSendRequest{
		Target:   "showcase:demo",
		Protocol: "showcase",
		PeerID:   "demo",
		Text:     "Proactive ping",
	}, nil); err != nil {
		t.Fatalf("sendProactive: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dataDir, "channel_state.json"))
	if err != nil {
		t.Fatalf("read channel_state.json: %v", err)
	}
	var state struct {
		Outbox []struct {
			Kind   string `json:"kind"`
			Target string `json:"target"`
			Text   string `json:"text"`
		} `json:"outbox"`
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatalf("unmarshal channel_state.json: %v", err)
	}
	if len(state.Outbox) != 3 || state.Outbox[0].Kind != "sendProactive" || state.Outbox[1].Kind != "createPost" || state.Outbox[2].Kind != "sendText" {
		t.Fatalf("unexpected channel outbox = %+v", state.Outbox)
	}
}
