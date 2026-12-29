package pluginchannel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/contacts"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// richChannelModule is a channel module the test drives: it asks the test's server what came in
// (a message, or a press of a question's button) and tells it everything the runtime has it send.
const richChannelModule = `
async function post(host, path, body) {
  const res = await host.fetch(host.config.url + path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body || {}),
  });
  return res.text ? res.json() : null;
}
let seq = 1;
export default {
  async run(host) {
    for (;;) {
      const next = await post(host, "/next");
      if (next && next.click) {
        const result = await host.deliverQuestion(next.click);
        await post(host, "/clickResult", { click: next.click, result });
      } else if (next && next.message) {
        // Not awaited: a message that steers a run is answered only when the run takes it.
        host.deliver(next.message).catch((e) => post(host, "/deliverError", { error: String(e && e.message || e) }));
      } else {
        await host.sleep(15);
      }
    }
  },
  async sendText(host, req) {
    await post(host, "/sendText", req);
    return { messageId: "t-" + (seq++) };
  },
  async editText(host, req) { await post(host, "/editText", req); },
  async sendFile(host, req) { await post(host, "/sendFile", req); },
  async fetchMedia(host, item) {
    return host.downloadToCache(item.url, { fileName: item.name });
  },
  async sendQuestion(host, req) {
    await post(host, "/sendQuestion", req);
    return { messageId: "q-" + (seq++) };
  },
  UPDATE_QUESTION
};
`

type transcriberFunc func(context.Context, llm.TranscriptionRequest) (llm.TranscriptionResult, error)

func (f transcriberFunc) Transcribe(ctx context.Context, req llm.TranscriptionRequest) (llm.TranscriptionResult, error) {
	return f(ctx, req)
}

type richChannel struct {
	t        *testing.T
	server   *httptest.Server
	cacheDir string
	stateDir string
	logs     *syncBuffer
	release  chan struct{}

	mu       sync.Mutex
	pending  []map[string]any
	calls    []map[string]any
	prompts  []string
	fetched  map[string]int
	heard    []llm.TranscriptionRequest
	mediaSrc string
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type richChannelOptions struct {
	capabilities   []string
	updateQuestion bool
	// transcript is what the transcription route hears in every voice message; without it there is
	// no such route.
	transcript string
}

// startRichChannel runs the module as channel "rich" with a model that does what the message
// says: "send media" sends a file each way, "ask me" asks a question, "slow task" waits for
// c.release, and anything else is answered at once.
func startRichChannel(t *testing.T, opts richChannelOptions) *richChannel {
	t.Helper()
	c := &richChannel{t: t, cacheDir: t.TempDir(), stateDir: t.TempDir(), logs: &syncBuffer{}, release: make(chan struct{}), fetched: map[string]int{}}
	c.mediaSrc = filepath.Join(c.cacheDir, "made.bin")
	if err := os.WriteFile(c.mediaSrc, []byte("MADE_BY_THE_AGENT"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/media/") {
			c.mu.Lock()
			c.fetched[r.URL.Path]++
			c.mu.Unlock()
			// As the services do for a voice note: no type worth the name.
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = io.WriteString(w, "BYTES_OF"+r.URL.Path)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		c.mu.Lock()
		defer c.mu.Unlock()
		if r.URL.Path == "/next" {
			if len(c.pending) == 0 {
				_, _ = io.WriteString(w, "null")
				return
			}
			_ = json.NewEncoder(w).Encode(c.pending[0])
			c.pending = c.pending[1:]
			return
		}
		body := map[string]any{}
		_ = json.Unmarshal(raw, &body)
		body["_path"] = r.URL.Path
		c.calls = append(c.calls, body)
		_, _ = io.WriteString(w, "{}")
	}))
	t.Cleanup(c.server.Close)

	module := strings.Replace(richChannelModule, "UPDATE_QUESTION", "", 1)
	if opts.updateQuestion {
		module = strings.Replace(richChannelModule, "UPDATE_QUESTION", `async updateQuestion(host, req) { await post(host, "/updateQuestion", req); },`, 1)
	}
	caps, _ := json.Marshal(opts.capabilities)
	plugin, _ := writeTestPlugin(t, `{"name":"rich-chan","description":"A channel with voice, photos and questions",
  "channel":{"id":"rich","entry":"channel.js","contact_prefixes":["rich:","rich_user:"],"max_text_length":2000,"max_file_bytes":1048576,
  "group_trigger_default":"strict","capabilities":`+string(caps)+`}}`, map[string]string{"channel.js": module})

	model := llmClientFunc(func(ctx context.Context, req llm.Request) (llm.Result, error) {
		var all strings.Builder
		userText, toolResult := "", ""
		for _, m := range req.Messages {
			all.WriteString(m.Content + "\n")
			switch m.Role {
			case "user":
				userText, toolResult = m.Content, ""
			case "tool":
				toolResult += m.Content + "\n"
			}
		}
		c.mu.Lock()
		c.prompts = append(c.prompts, all.String())
		c.mu.Unlock()
		final := func(text string) (llm.Result, error) {
			out, _ := json.Marshal(map[string]any{"type": "final", "output": text})
			return llm.Result{Text: string(out)}, nil
		}
		switch {
		case toolResult != "":
			return final("done: " + toolResult)
		case strings.Contains(userText, "send media"):
			var calls []llm.ToolCall
			for _, name := range []string{"send_file", "send_photo", "send_voice"} {
				calls = append(calls, llm.ToolCall{ID: "tc-" + name, Name: name, Arguments: map[string]any{"path": c.mediaSrc}})
			}
			return llm.Result{ToolCalls: calls}, nil
		case strings.Contains(userText, "ask me"):
			return llm.Result{ToolCalls: []llm.ToolCall{{ID: "tc-ask", Name: "ask_user", Arguments: map[string]any{
				"question": "Tea or coffee?",
				"options":  []any{map[string]any{"label": "Tea"}, map[string]any{"label": "Coffee", "description": "Strong"}},
			}}}}, nil
		case strings.Contains(userText, "slow task"):
			select {
			case <-c.release:
			case <-ctx.Done():
				return llm.Result{}, ctx.Err()
			}
			return final("slow task finished")
		}
		return final("plain answer")
	})

	logger := slog.New(slog.NewTextHandler(c.logs, nil))
	deps := Dependencies{CommonDependencies: depsutil.CommonDependencies{
		Logger:          func() (*slog.Logger, error) { return logger, nil },
		LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
		CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return model, nil },
		CreateTranscriptionClient: func() (llm.TranscriptionClient, error) {
			if opts.transcript == "" {
				return nil, nil
			}
			return transcriberFunc(func(_ context.Context, req llm.TranscriptionRequest) (llm.TranscriptionResult, error) {
				c.mu.Lock()
				c.heard = append(c.heard, req)
				c.mu.Unlock()
				return llm.TranscriptionResult{Text: opts.transcript}, nil
			}), nil
		},
		Registry: func() *tools.Registry { return tools.NewRegistry() },
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
		RuntimePaths: runtimepaths.FromReader(mapReader{"file_state_dir": c.stateDir, "file_cache_dir": c.cacheDir}),
	}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, deps, RunOptions{Plugin: plugin, Config: map[string]any{"url": c.server.URL}, FileCacheDir: c.cacheDir})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run returned %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Error("the channel did not stop")
		}
	})
	return c
}

// message has the module hand over a message.
func (c *richChannel) message(fields map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pending = append(c.pending, map[string]any{"message": fields})
}

// press has the module hand over a press of a question's button, and returns whether the runtime
// said it answered the question.
func (c *richChannel) press(questionID string, option int, chatID string) bool {
	c.t.Helper()
	c.mu.Lock()
	before := len(c.calls)
	c.pending = append(c.pending, map[string]any{"click": map[string]any{"questionId": questionID, "optionIndex": option, "userId": "u-1", "chatId": chatID}})
	c.mu.Unlock()
	var result map[string]any
	c.wait("the press's result", func(calls []map[string]any) bool {
		for _, call := range calls[before:] {
			if call["_path"] == "/clickResult" {
				result, _ = call["result"].(map[string]any)
				return true
			}
		}
		return false
	})
	answered, isBool := result["answered"].(bool)
	if !isBool {
		c.t.Fatalf("deliverQuestion resolved to %v", result)
	}
	return answered
}

func (c *richChannel) wait(what string, ok func(calls []map[string]any) bool) {
	c.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		c.mu.Lock()
		calls := append([]map[string]any(nil), c.calls...)
		c.mu.Unlock()
		if ok(calls) {
			return
		}
		if time.Now().After(deadline) {
			c.t.Fatalf("timed out waiting for %s\ncalls: %v\nlogs: %s", what, calls, c.logs.String())
		}
		time.Sleep(15 * time.Millisecond)
	}
}

// find waits for a call the runtime made on the module, by its function and chat, and returns it.
func (c *richChannel) find(path, chatID string, match func(map[string]any) bool) map[string]any {
	c.t.Helper()
	var found map[string]any
	c.wait(fmt.Sprintf("%s in %s", path, chatID), func(calls []map[string]any) bool {
		for _, call := range calls {
			if call["_path"] == path && call["chatId"] == chatID && (match == nil || match(call)) {
				found = call
				return true
			}
		}
		return false
	})
	return found
}

func (c *richChannel) reply(chatID, containing string) map[string]any {
	c.t.Helper()
	return c.find("/sendText", chatID, func(call map[string]any) bool { return strings.Contains(asStr(call["text"]), containing) })
}

func (c *richChannel) count(path, chatID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, call := range c.calls {
		if call["_path"] == path && call["chatId"] == chatID {
			n++
		}
	}
	return n
}

func (c *richChannel) prompt(containing string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range c.prompts {
		if strings.Contains(p, containing) {
			return p
		}
	}
	return ""
}

func dm(chatID, messageID, text string, more map[string]any) map[string]any {
	out := map[string]any{"chatId": chatID, "chatType": "dm", "messageId": messageID, "senderId": "u-1", "senderName": "Ada", "text": text}
	for k, v := range more {
		out[k] = v
	}
	return out
}

// A voice message with no text is downloaded, transcribed, and answered as what was said. A
// sticker is still a picture, and a message with an attachment that comes while a run works is a
// turn of its own.
func TestPluginChannelVoiceMessages(t *testing.T) {
	c := startRichChannel(t, richChannelOptions{capabilities: []string{"dm", "files"}, transcript: "buy two bottles of milk"})
	media := func(kind, name, mimeType string) []any {
		item := map[string]any{"id": "m-" + name, "url": c.server.URL + "/media/" + name, "kind": kind, "size": 20}
		if mimeType != "" {
			item["mimeType"] = mimeType
		}
		if !strings.HasPrefix(name, "note") {
			item["name"] = name
		}
		return []any{item}
	}

	// The transcript as the model reads it: in the message's JSON.
	const heardNote = `Voice message transcript:\nbuy two bottles of milk`

	// A voice note as a service sends it: no text, no name, no type.
	c.message(dm("dm-voice", "v1", "", map[string]any{"media": media("voice", "note1", "")}))
	c.reply("dm-voice", "plain answer")
	prompt := c.prompt(heardNote)
	if prompt == "" || !strings.Contains(prompt, "[attached file: ") || !strings.Contains(prompt, filepath.Join(c.cacheDir, "rich")) {
		t.Fatalf("the voice message reached the model as %q", c.prompts)
	}
	// An audio file with words beside it keeps the words.
	c.message(dm("dm-audio", "a1", "what does this say?", map[string]any{"media": media("audio", "memo.mp3", "audio/mpeg")}))
	c.reply("dm-audio", "plain answer")
	if p := c.prompt("what does this say?"); !strings.Contains(p, "[attached file: memo.mp3 (") || !strings.Contains(p, heardNote) {
		t.Fatalf("the audio file reached the model as %q", p)
	}
	c.mu.Lock()
	heard := append([]llm.TranscriptionRequest(nil), c.heard...)
	c.mu.Unlock()
	if len(heard) != 2 || heard[0].Audio.MIMEType != "audio/ogg" || string(heard[0].Audio.Data) != "BYTES_OF/media/note1" || heard[0].Scene != "channel.voice" || heard[1].Audio.MIMEType != "audio/mpeg" {
		t.Fatalf("transcribed = %+v", heard)
	}

	// A sticker is a picture, not a file: nothing is transcribed and no file is named.
	c.message(dm("dm-sticker", "s1", "", map[string]any{"media": media("image", "sticker.webp", "image/webp")}))
	c.reply("dm-sticker", "plain answer")
	if p := c.prompt("Describe or respond to the attached image."); p == "" || strings.Contains(p, "[attached file: sticker.webp") {
		t.Fatalf("the sticker reached the model as %q", c.prompts)
	}
	c.mu.Lock()
	if len(c.heard) != 2 {
		t.Errorf("the sticker was transcribed: %+v", c.heard)
	}
	c.mu.Unlock()

	// While a run works, a message with an attachment is not folded into it: it is downloaded and
	// waits for its own turn.
	c.message(dm("dm-busy", "b1", "slow task", nil))
	c.wait("the slow run to reach the model", func([]map[string]any) bool { return c.prompt("slow task") != "" })
	c.message(dm("dm-busy", "b2", "and read this", map[string]any{"media": media("file", "follow.txt", "text/plain")}))
	c.wait("the attachment to be downloaded", func([]map[string]any) bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.fetched["/media/follow.txt"] == 1
	})
	close(c.release)
	c.reply("dm-busy", "slow task finished")
	second := c.find("/sendText", "dm-busy", func(call map[string]any) bool { return call["replyTo"] == "b2" })
	if second["text"] != "plain answer" || !strings.Contains(c.prompt("and read this"), "[attached file: follow.txt (") {
		t.Fatalf("the message with the attachment was answered %v; prompts %q", second, c.prompts)
	}
}

// Without a transcription route a voice message is passed on as the file it is, the lack is
// logged once, and only the ways of sending a file the channel declares are tools.
func TestPluginChannelVoiceWithoutTranscriptionAndFilesOnly(t *testing.T) {
	c := startRichChannel(t, richChannelOptions{capabilities: []string{"dm", "files", "edit"}})
	voice := func(name string) map[string]any {
		return map[string]any{"media": []any{map[string]any{"id": name, "url": c.server.URL + "/media/" + name, "kind": "voice", "name": name}}}
	}
	c.message(dm("dm-v1", "v1", "", voice("one.ogg")))
	c.reply("dm-v1", "plain answer")
	c.message(dm("dm-v2", "v2", "", voice("two.ogg")))
	c.reply("dm-v2", "plain answer")
	for _, name := range []string{"one.ogg", "two.ogg"} {
		if p := c.prompt("[attached file: " + name + " ("); p == "" || strings.Contains(p, "Voice message transcript") {
			t.Fatalf("%s reached the model as %q", name, c.prompts)
		}
	}
	if n := strings.Count(c.logs.String(), "plugin_channel_transcription_unconfigured"); n != 1 {
		t.Errorf("the missing route was logged %d times\n%s", n, c.logs.String())
	}

	c.message(dm("dm-send", "s1", "send media", nil))
	done := c.reply("dm-send", "done: ")
	if text := asStr(done["text"]); !strings.Contains(text, "sent file: made.bin") || strings.Contains(text, "sent photo") || strings.Contains(text, "sent voice") {
		t.Errorf("with files alone, the tools answered %q", text)
	}
	if file := c.find("/sendFile", "dm-send", nil); file["as"] != "file" || file["name"] != "made.bin" || c.count("/sendFile", "dm-send") != 1 {
		t.Errorf("sent = %v (%d sends)", file, c.count("/sendFile", "dm-send"))
	}

	// The channel does not declare questions: the agent has no ask_user, though the module could ask.
	c.message(dm("dm-noask", "n1", "ask me", nil))
	c.reply("dm-noask", "done: ")
	if n := c.count("/sendQuestion", "dm-noask"); n != 0 {
		t.Errorf("a question was asked on a channel without the capability")
	}
}

// With photos and voice declared the agent has send_photo and send_voice beside send_file, and
// each reaches sendFile saying how to send.
func TestPluginChannelSendPhotoAndVoice(t *testing.T) {
	c := startRichChannel(t, richChannelOptions{capabilities: []string{"dm", "group", "files", "photos", "voice"}})
	c.message(dm("dm-send", "s1", "send media", nil))
	done := asStr(c.reply("dm-send", "done: ")["text"])
	for _, want := range []string{"sent file: made.bin", "sent photo: made.bin", "sent voice message: made.bin"} {
		if !strings.Contains(done, want) {
			t.Errorf("the tools answered %q, without %q", done, want)
		}
	}
	var sentAs []string
	c.mu.Lock()
	for _, call := range c.calls {
		if call["_path"] == "/sendFile" {
			if call["chatId"] != "dm-send" || call["path"] != c.mediaSrc || call["name"] != "made.bin" {
				t.Errorf("sendFile got %v", call)
			}
			sentAs = append(sentAs, asStr(call["as"]))
		}
	}
	c.mu.Unlock()
	if strings.Join(sentAs, ",") != "file,photo,voice" {
		t.Errorf("sent as %v", sentAs)
	}

	// A file outside file_cache_dir is refused by every one of them.
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("no"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []*sendMediaTool{
		newSendPhotoTool("Rich", func(context.Context, string, string, string) error { t.Error("sent"); return nil }, c.cacheDir, 4),
		newSendVoiceTool("Rich", func(context.Context, string, string, string) error { t.Error("sent"); return nil }, c.cacheDir, 4),
	} {
		if _, err := tool.Execute(context.Background(), map[string]any{"path": outside}); err == nil {
			t.Errorf("%s sent a file outside file_cache_dir", tool.Name())
		}
		// made.bin is larger than the 4 bytes this tool allows.
		if _, err := tool.Execute(context.Background(), map[string]any{"path": c.mediaSrc}); err == nil {
			t.Errorf("%s sent a file over the limit", tool.Name())
		}
		if !tool.Deferred() || !strings.Contains(tool.ParameterSchema(), `"path"`) {
			t.Errorf("%s: deferred %v, schema %s", tool.Name(), tool.Deferred(), tool.ParameterSchema())
		}
	}
}

// ask_user over a channel module: the question goes out with its choices, a button answers it
// once, a typed message answers it too, and the message that asked is settled either way.
func TestPluginChannelQuestions(t *testing.T) {
	c := startRichChannel(t, richChannelOptions{capabilities: []string{"dm", "group", "questions"}, updateQuestion: true})

	// By button.
	c.message(dm("dm-ask", "a1", "ask me", nil))
	asked := c.find("/sendQuestion", "dm-ask", nil)
	questionID := asStr(asked["questionId"])
	options, _ := asked["options"].([]any)
	if questionID == "" || asked["text"] != "Tea or coffee?" || asked["replyTo"] != "a1" || len(options) != 2 {
		t.Fatalf("asked = %v", asked)
	}
	if second, _ := options[1].(map[string]any); second["index"] != float64(1) || second["label"] != "Coffee" || second["description"] != "Strong" {
		t.Fatalf("second choice = %v", options[1])
	}
	if c.press(questionID, 1, "dm-elsewhere") {
		t.Fatal("a press in another chat answered the question")
	}
	if c.press(questionID, 7, "dm-ask") {
		t.Fatal("a press of a choice the question does not have answered it")
	}
	if !c.press(questionID, 1, "dm-ask") {
		t.Fatalf("the press did not answer the question\n%s", c.logs.String())
	}
	if c.press(questionID, 0, "dm-ask") {
		t.Fatal("a second press answered the question again")
	}
	settled := c.find("/updateQuestion", "dm-ask", nil)
	if settled["messageId"] != asked2ID(c, "dm-ask") || settled["questionId"] != questionID || settled["answered"] != true ||
		settled["selectedIndex"] != float64(1) || settled["answerText"] != "Coffee" || settled["outcome"] != "Answer: Coffee" {
		t.Fatalf("settled = %v", settled)
	}
	c.reply("dm-ask", "The user chose: Coffee")
	if c.press("no-such-question", 0, "dm-ask") {
		t.Fatal("a press on a question that never was answered something")
	}

	// By typing.
	c.message(dm("dm-type", "t1", "ask me", nil))
	typedID := asStr(c.find("/sendQuestion", "dm-type", nil)["questionId"])
	c.message(dm("dm-type", "t2", "green tea, please", nil))
	typed := c.find("/updateQuestion", "dm-type", nil)
	if _, hasIndex := typed["selectedIndex"]; hasIndex || typed["questionId"] != typedID || typed["answered"] != true || typed["answerText"] != "green tea, please" || typed["outcome"] != "Answer: green tea, please" {
		t.Fatalf("settled by typing = %v", typed)
	}
	c.reply("dm-type", "The user answered: green tea, please")
	if c.press(typedID, 0, "dm-type") {
		t.Fatal("a button answered a question that was answered by typing")
	}

	// Not in a group, and not for a bot: there several could answer, or nobody.
	c.message(map[string]any{"chatId": "g-ask", "chatType": "group", "messageId": "g1", "senderId": "u-1", "text": "ask me", "mentionedSelf": true})
	c.reply("g-ask", "done: ")
	c.message(dm("dm-bot", "b1", "ask me", map[string]any{"senderId": "bot-9", "senderIsBot": true}))
	c.reply("dm-bot", "done: ")
	if c.count("/sendQuestion", "g-ask") != 0 || c.count("/sendQuestion", "dm-bot") != 0 {
		t.Error("a question was asked in a group or of a bot")
	}
}

// asked2ID is the message id the module returned for the question it sent to chatID: "q-<n>",
// where n counts the module's sends.
func asked2ID(c *richChannel, chatID string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, call := range c.calls {
		if call["_path"] == "/sendText" || call["_path"] == "/sendQuestion" {
			n++
			if call["_path"] == "/sendQuestion" && call["chatId"] == chatID {
				return fmt.Sprintf("q-%d", n)
			}
		}
	}
	return ""
}

// A module without updateQuestion has the question's message edited to say how it ended.
func TestPluginChannelQuestionSettledByEdit(t *testing.T) {
	c := startRichChannel(t, richChannelOptions{capabilities: []string{"dm", "edit", "questions"}})
	c.message(dm("dm-ask", "a1", "ask me", nil))
	questionID := asStr(c.find("/sendQuestion", "dm-ask", nil)["questionId"])
	if !c.press(questionID, 0, "") {
		t.Fatal("a press that names no chat did not answer the question")
	}
	edited := c.find("/editText", "dm-ask", func(call map[string]any) bool { return strings.HasPrefix(asStr(call["text"]), "Tea or coffee?") })
	if edited["text"] != "Tea or coffee?\n\nAnswer: Tea" || edited["messageId"] != asked2ID(c, "dm-ask") {
		t.Fatalf("edited = %v", edited)
	}
	c.reply("dm-ask", "The user chose: Tea")
}

// The sender's username finds a contact written beforehand, the sender's ID any other time, and a
// bot is recorded as one.
func TestPluginChannelSenderUsernameContacts(t *testing.T) {
	c := startRichChannel(t, richChannelOptions{capabilities: []string{"dm"}})
	ctx := context.Background()
	store := contacts.NewStoreInStateDir(c.stateDir, runtimepaths.FromReader(mapReader{"file_state_dir": c.stateDir, "file_cache_dir": c.cacheDir}).ContactsDir)
	service := contacts.NewService(store)
	// Wait until the channel runs, so that "rich" is a channel contacts can be written for.
	c.message(dm("dm-warm", "w1", "hello", map[string]any{"senderId": "u-warm"}))
	c.reply("dm-warm", "plain answer")
	if _, err := service.UpsertContact(ctx, contacts.Contact{ContactID: "rich_user:@ada", Kind: contacts.KindHuman, Channel: "rich", ContactNickname: "Ada (me)"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.SetOwner(ctx, "rich_user:@ada", true); err != nil || !ok {
		t.Fatalf("SetOwner = %v, %v", ok, err)
	}

	c.message(dm("dm-ada", "m1", "hello", map[string]any{"senderId": "42", "senderName": "ada on rich", "senderUsername": "@Ada"}))
	c.reply("dm-ada", "plain answer")
	c.message(dm("dm-taker", "m2", "hello", map[string]any{"senderId": "99", "senderName": "Not Ada", "senderUsername": "ada"}))
	c.reply("dm-taker", "plain answer")
	c.message(dm("dm-bot", "m3", "hello", map[string]any{"senderId": "bot-9", "senderName": "Helper", "senderIsBot": true}))
	c.reply("dm-bot", "plain answer")

	get := func(id string) (contacts.Contact, bool) {
		t.Helper()
		contact, ok, err := service.GetContact(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return contact, ok
	}
	if ada, ok := get("rich_user:@ada"); !ok || ada.PluginUserID != "42" || !ada.Owner || ada.ContactNickname != "Ada (me)" || ada.Kind != contacts.KindHuman {
		t.Errorf("the written contact = %+v, %v", ada, ok)
	}
	if byID, ok := get("rich_user:42"); ok {
		t.Errorf("a second contact was made for the written one's sender: %+v", byID)
	}
	if taker, ok := get("rich_user:99"); !ok || taker.Owner || taker.ContactNickname != "Not Ada" || taker.Kind != contacts.KindHuman {
		t.Errorf("the username's new holder = %+v, %v", taker, ok)
	}
	if bot, ok := get("rich_user:bot-9"); !ok || bot.Kind != contacts.KindAgent {
		t.Errorf("the bot = %+v, %v", bot, ok)
	}
	if warm, ok := get("rich_user:u-warm"); !ok || warm.Kind != contacts.KindHuman || warm.ContactNickname != "Ada" {
		t.Errorf("a sender without a username = %+v, %v", warm, ok)
	}
}
