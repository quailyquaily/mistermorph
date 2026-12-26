package core

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/grouptrigger"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/personastore"
	"github.com/quailyquaily/mistermorph/llm"
)

type lightweightEvaluator struct {
	reply    string
	err      error
	requests []llm.EvaluateRequest
}

func (e *lightweightEvaluator) Chat(context.Context, llm.Request) (llm.Result, error) {
	panic("unexpected Chat")
}

func (e *lightweightEvaluator) Evaluate(_ context.Context, req llm.EvaluateRequest) (*llm.EvaluateResult, error) {
	e.requests = append(e.requests, req)
	if e.err != nil {
		return nil, e.err
	}
	return &llm.EvaluateResult{Emulated: true, Answers: map[string]llm.Answer{
		"reply": {Kind: llm.Choice, Selected: e.reply},
		"emoji": {Kind: llm.Choice, Selected: "emoji_0"},
	}}, nil
}

func TestLightweightPrecheckApplies(t *testing.T) {
	tests := []struct {
		text        string
		attachments bool
		want        bool
	}{
		{text: "thanks!", want: true},
		{text: "  ", want: false},
		{text: "thanks!", attachments: true, want: false},
		{text: "/think about it", want: false},
		{text: "$mcp_github-work thanks", want: false},
		{text: "thanks, please run $bash", want: false},
		{text: "that costs $5", want: true},
	}
	for _, tt := range tests {
		if got := LightweightPrecheckApplies(tt.text, tt.attachments); got != tt.want {
			t.Errorf("LightweightPrecheckApplies(%q, %v) = %v, want %v", tt.text, tt.attachments, got, tt.want)
		}
	}
}

func TestRunLightweightPrecheck(t *testing.T) {
	bundleFor := func(client llm.Client) *ChannelRuntimeBundle {
		return &ChannelRuntimeBundle{
			AddressingClient:    client,
			AddressingModel:     "fast",
			AddressingRoute:     llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{RequestTimeout: time.Second}},
			LightweightPrecheck: true,
		}
	}
	firstEmoji := grouptrigger.DefaultLightweightEmojis[0]
	tests := []struct {
		name       string
		shared     bool
		reply      string
		evalErr    error
		deliverErr error
		want       PrecheckResult
		wantEmoji  string
		wantSent   string
		wantCalls  int
	}{
		{name: "decision shares the main profile", shared: true, reply: "emoji", want: PrecheckSkipped},
		{name: "text", reply: "text", want: PrecheckText, wantCalls: 1},
		{name: "emoji delivered", reply: "emoji", want: PrecheckHandled, wantEmoji: firstEmoji, wantSent: firstEmoji, wantCalls: 1},
		{name: "deliver fails", reply: "emoji", deliverErr: errors.New("send failed"), want: PrecheckSkipped, wantSent: firstEmoji, wantCalls: 1},
		{name: "evaluate fails", evalErr: errors.New("timeout"), want: PrecheckSkipped, wantCalls: 1},
		{name: "evaluate unsupported", evalErr: llm.ErrEvaluateUnsupported, want: PrecheckSkipped, wantCalls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &lightweightEvaluator{reply: tt.reply, err: tt.evalErr}
			bundle := bundleFor(client)
			bundle.LightweightPrecheck = !tt.shared
			sent := ""
			got, emoji := RunLightweightPrecheck(context.Background(), bundle, LightweightPrecheckRequest{
				Scene:          "test.lightweight_decision",
				CurrentMessage: map[string]any{"text": "thanks!"},
				Deliver: func(_ context.Context, emoji string) error {
					sent = emoji
					return tt.deliverErr
				},
			})
			if got != tt.want || emoji != tt.wantEmoji || sent != tt.wantSent {
				t.Fatalf("result = (%v, %q), sent = %q; want (%v, %q), sent %q", got, emoji, sent, tt.want, tt.wantEmoji, tt.wantSent)
			}
			if len(client.requests) != tt.wantCalls {
				t.Fatalf("calls = %d, want %d", len(client.requests), tt.wantCalls)
			}
			if tt.wantCalls == 0 {
				return
			}
			req := client.requests[0]
			if req.Model != "fast" || req.Scene != "test.lightweight_decision" {
				t.Fatalf("request model/scene = %q/%q", req.Model, req.Scene)
			}
			if got, want := len(req.Questions["emoji"].Options), len(grouptrigger.DefaultLightweightEmojis); got != want {
				t.Fatalf("emoji options = %d, want the default emojis (%d)", got, want)
			}
		})
	}
}

func TestRunLightweightPrecheckOmitsSoulAndWrapper(t *testing.T) {
	ctx := context.Background()
	stateDir := t.TempDir()
	personaDir := filepath.Join(stateDir, "persona")

	store, err := personastore.Open(ctx, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	const soulMarker = "SOUL_MARKER_DO_NOT_LEAK_IN_LIGHTWEIGHT_PRECHECK"
	if _, err := store.SaveIdentity(ctx, personastore.Identity{
		Name:  "Momo",
		Vibe:  "warm and concise",
		Emoji: "🐱",
		Soul:  "## Core Truths\n\n" + soulMarker,
	}, personastore.ByCLI); err != nil {
		t.Fatal(err)
	}

	client := &lightweightEvaluator{reply: "text"}
	bundle := &ChannelRuntimeBundle{
		AddressingClient:    client,
		AddressingModel:     "fast",
		AddressingRoute:     llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{RequestTimeout: time.Second}},
		LightweightPrecheck: true,
	}

	got, emoji := RunLightweightPrecheck(ctx, bundle, LightweightPrecheckRequest{
		Scene:          "test.lightweight_decision",
		PersonaDir:     personaDir,
		CurrentMessage: map[string]any{"text": "thanks!"},
		Deliver:        func(context.Context, string) error { return nil },
	})
	if got != PrecheckText || emoji != "" {
		t.Fatalf("result = (%v, %q), want (%v, %q)", got, emoji, PrecheckText, "")
	}
	if len(client.requests) != 1 {
		t.Fatalf("calls = %d, want 1", len(client.requests))
	}

	req := client.requests[0]
	for _, qName := range []string{"reply", "emoji"} {
		instr := req.Questions[qName].Instructions
		for _, want := range []string{"[identity.yaml]", "name: Momo", "vibe: warm and concise", `emoji: "🐱"`} {
			if !strings.Contains(instr, want) {
				t.Fatalf("%s instructions missing %q:\n%s", qName, want, instr)
			}
		}
		for _, forbidden := range []string{soulMarker, "[soul.md]", "You wake up from a dream"} {
			if strings.Contains(instr, forbidden) {
				t.Fatalf("%s instructions should not contain %q:\n%s", qName, forbidden, instr)
			}
		}
	}
}
