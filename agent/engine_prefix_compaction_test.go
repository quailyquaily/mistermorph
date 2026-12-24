package agent

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/llm"
)

// The prefix a run hands out is the one its first request really sends: a conversation long
// enough to be compacted before that request (or because that request was refused as too long)
// hands out the checkpoint and the shortened history, not what the run was started with.
func TestRun_PrefixIsTheFirstRequestAsSentAfterCompaction(t *testing.T) {
	longHistory := func() []llm.Message {
		var history []llm.Message
		for i := 0; i < 12; i++ {
			history = append(history,
				llm.Message{Role: "user", Content: "old question " + strings.Repeat("lorem ipsum ", 60)},
				llm.Message{Role: "assistant", Content: "old answer " + strings.Repeat("dolor sit ", 60)},
			)
		}
		return history
	}
	metaIndex := func(t *testing.T, req llm.Request) int {
		t.Helper()
		for i, message := range req.Messages {
			if message.Role == "user" && strings.Contains(message.Content, "mister_morph_meta") {
				return i
			}
		}
		t.Fatalf("request has no mister_morph_meta: %+v", req.Messages)
		return -1
	}
	cases := []struct {
		name string
		// window is the run's context window; refuseFirst refuses the first main request as too long.
		window      int64
		refuseFirst bool
		wantHanded  int
	}{
		{name: "compacted before the first request", window: 3000, wantHanded: 1},
		// A window the estimate stays under the trigger of: only the refusal compacts.
		{name: "compacted because the first request was too long", window: 20000, refuseFirst: true, wantHanded: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mainReqs []llm.Request
			compactions := 0
			client := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
				if strings.HasSuffix(req.Scene, "context_compact") {
					compactions++
					return contextCompactionResult(), nil
				}
				mainReqs = append(mainReqs, req)
				if tc.refuseFirst && len(mainReqs) == 1 {
					return llm.Result{}, llm.MarkContextLengthError(errors.New("too long"))
				}
				return finalResponse("main done"), nil
			}}
			ctrl := &llm.CacheControl{TTL: "5m"}
			cfg := contextCompactionTestConfig()
			engine := newContextCompactionEngine(client, cfg)
			engine.systemPromptCacheControl = ctrl
			var handed []RunPrefix
			history := longHistory()
			_, _, err := engine.Run(context.Background(), "current task", RunOptions{
				SessionID:           "conv-1",
				Model:               "model-a",
				Scene:               "telegram.loop",
				History:             history,
				Meta:                map[string]any{"trigger": "telegram"},
				ContextWindowTokens: tc.window,
				OnPrefix:            func(p RunPrefix) { handed = append(handed, p) },
			})
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if compactions != 1 {
				t.Fatalf("compactions = %d, want 1", compactions)
			}
			if len(handed) != tc.wantHanded {
				t.Fatalf("OnPrefix calls = %d, want %d", len(handed), tc.wantHanded)
			}
			// The request the provider answered: the one sent after the compaction.
			sent := mainReqs[len(mainReqs)-1]
			sentMeta := metaIndex(t, sent)
			if sentMeta >= len(history)+1 {
				t.Fatalf("sent request has %d messages before meta: the history was not compacted", sentMeta)
			}
			if !strings.Contains(sent.Messages[1].Content, `"kind":"context_checkpoint"`) {
				t.Fatalf("sent messages[1] = %q, want the new checkpoint", sent.Messages[1].Content)
			}
			prefix := handed[len(handed)-1]
			if len(prefix.Messages) != sentMeta {
				t.Fatalf("prefix has %d messages, the sent request %d before meta", len(prefix.Messages), sentMeta)
			}
			if !strings.Contains(prefix.Messages[1].Content, `"kind":"context_checkpoint"`) || !prefix.hasCheckpoint {
				t.Fatalf("prefix messages[1] = %q (hasCheckpoint %v), want the new checkpoint", prefix.Messages[1].Content, prefix.hasCheckpoint)
			}
			if !reflect.DeepEqual(prefix.Messages, engineMessagesWithoutMarker(sent.Messages[:sentMeta])) {
				t.Fatalf("the prefix is not what the request sent before meta:\nprefix=%+v\nsent  =%+v", prefix.Messages, sent.Messages[:sentMeta])
			}

			// A run on the prefix sends what the task sent, up to the history cache marker.
			sideClient := newMockClient(finalResponse("side done"))
			side := New(sideClient, baseRegistry(), Config{MaxSteps: 2}, DefaultPromptSpec(), WithSystemPromptCacheControl(ctrl))
			if _, _, err := side.RunSidecar(context.Background(), "side question", RunOptions{
				Prefix:            &prefix,
				Meta:              map[string]any{"trigger": "telegram"},
				AfterHistoryNotes: []string{"side note"},
				CurrentMessage:    &llm.Message{Role: "user", Content: "side question"},
			}); err != nil {
				t.Fatalf("RunSidecar() error = %v", err)
			}
			sideReq := sideClient.allCalls()[0]
			if sideReq.Model != sent.Model || sideReq.Scene != sent.Scene || sideReq.SessionID != sent.SessionID {
				t.Fatalf("side request = %q/%q/%q, want %q/%q/%q", sideReq.Model, sideReq.Scene, sideReq.SessionID, sent.Model, sent.Scene, sent.SessionID)
			}
			if !reflect.DeepEqual(sideReq.Tools, sent.Tools) || len(sent.Tools) == 0 {
				t.Fatalf("side tools differ from the sent request's:\nside=%+v\nsent=%+v", sideReq.Tools, sent.Tools)
			}
			if sideMeta := metaIndex(t, sideReq); sideMeta != sentMeta {
				t.Fatalf("side meta index = %d, want %d", sideMeta, sentMeta)
			}
			if !reflect.DeepEqual(sideReq.Messages[:sentMeta], sent.Messages[:sentMeta]) {
				t.Fatalf("side prefix differs from the sent request:\nsent=%+v\nside=%+v", sent.Messages[:sentMeta], sideReq.Messages[:sentMeta])
			}
			marked := sideReq.Messages[sentMeta-1]
			if len(marked.Parts) == 0 || marked.Parts[len(marked.Parts)-1].CacheControl == nil {
				t.Fatalf("the history cache marker is not on the message before meta: %+v", marked)
			}
			if tc.refuseFirst {
				// The request that was refused handed out the prefix it carried, replaced since.
				if len(handed[0].Messages) != len(history)+1 {
					t.Fatalf("first prefix has %d messages, want the uncompacted %d", len(handed[0].Messages), len(history)+1)
				}
			}
		})
	}
}

// engineMessagesWithoutMarker are a request's messages as the run holds them: without the history
// cache marker the request puts on the last of them.
func engineMessagesWithoutMarker(messages []llm.Message) []llm.Message {
	out := append([]llm.Message(nil), messages...)
	if len(out) < 2 {
		return out
	}
	last := out[len(out)-1]
	if len(last.Parts) == 1 && last.Parts[0].CacheControl != nil && last.Parts[0].Text == last.Content {
		last.Parts = nil
	}
	out[len(out)-1] = last
	return out
}
