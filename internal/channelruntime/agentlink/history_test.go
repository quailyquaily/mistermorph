package agentlink

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	link "github.com/quailyquaily/mistermorph/internal/agentlink"
	busruntime "github.com/quailyquaily/mistermorph/internal/bus"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/llm"
)

// recordingLLM answers every request and keeps it.
type recordingLLM struct {
	mu       sync.Mutex
	requests []llm.Request
}

func (c *recordingLLM) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.requests = append(c.requests, req)
	return llm.Result{Text: `{"type":"final","output":"pong"}`}, nil
}

// requestFor returns the request whose current message is text.
func (c *recordingLLM) requestFor(t *testing.T, text string) llm.Request {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, req := range c.requests {
		if len(req.Messages) > 0 && strings.Contains(req.Messages[len(req.Messages)-1].Content, text) {
			return req
		}
	}
	t.Fatalf("no request for %q", text)
	return llm.Request{}
}

func messageIndex(messages []llm.Message, text string) int {
	for index, msg := range messages {
		if strings.Contains(msg.Content, text) {
			return index
		}
	}
	return -1
}

// A conversation past the old eight-item window still starts, for the model, with its first
// message, at the same place and with the same bytes on every turn.
func TestRunnerKeepsTheWholeConversationInOrder(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	client := &recordingLLM{}
	deps := testDeps(t)
	deps.CreateLLMClient = func(llmutil.ResolvedRoute) (llm.Client, error) { return client, nil }
	stop := Start(ctx, deps, Options{MaxHops: 3})
	defer stop()
	runner, err := link.Shared(link.Options{StateDir: deps.RuntimePaths.StateDir})
	if err != nil {
		t.Fatal(err)
	}
	sender, err := link.NewNode(link.Options{StateDir: t.TempDir(), AgentName: func() string { return "Asker" }})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	var got replies
	sender.SetHandler(got.handle)

	relay := link.NewRelay(nil)
	connect(ctx, runner, relay, "runner")
	connect(ctx, sender, relay, "sender")
	waitFor(t, "roster", func() bool { return sender.Reachable(runner.InstanceID()) })
	waitFor(t, "handler", runner.HasHandler)

	question := func(turn int) string { return fmt.Sprintf("question %02d", turn) }
	// One conversation takes eight messages in ten minutes.
	const turns = 8
	var firstIndex int
	var firstHistory llm.Message
	for turn := 1; turn <= turns; turn++ {
		env := busruntime.MessageEnvelope{Text: question(turn), SessionID: "0194d8f0-0000-7000-8000-00000000000a"}
		res, err := sender.Send(ctx, runner.InstanceID(), env, 1, 5*time.Second)
		if err != nil || res.Status != link.StatusDelivered {
			t.Fatalf("turn %d: Send() = %+v, %v", turn, res, err)
		}
		waitFor(t, "reply", func() bool { return len(got.snapshot()) == turn })

		req := client.requestFor(t, question(turn))
		if turn == 1 {
			continue
		}
		index := messageIndex(req.Messages, question(1))
		if index < 0 {
			t.Fatalf("turn %d: the model lost the first message", turn)
		}
		if turn == 2 {
			firstIndex, firstHistory = index, req.Messages[index]
		} else if index != firstIndex || req.Messages[index].Content != firstHistory.Content {
			t.Fatalf("turn %d: first history message moved or changed: %d %q, want %d %q", turn, index, req.Messages[index].Content, firstIndex, firstHistory.Content)
		}
		for earlier := 1; earlier < turn; earlier++ {
			if messageIndex(req.Messages, question(earlier)) < 0 {
				t.Fatalf("turn %d: the model has no %q", turn, question(earlier))
			}
		}
	}
}
