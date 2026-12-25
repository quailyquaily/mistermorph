package taskruntime

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/pluginmemory"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// A run whose audience a memory plugin serves has the plugin's memory tools, starts with what the
// plugin recalls for that audience, and sends the plugin the finished exchange. A run for an
// audience the plugin does not serve has none of it.
func TestRunUsesAMemoryPlugin(t *testing.T) {
	type call struct {
		Path string
		Body map[string]any
	}
	calls := make(chan call, 16)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &body)
		calls <- call{r.URL.Path, body}
		_, _ = io.WriteString(w, `[{"id":"m1","text":"likes green tea"}]`)
	}))
	t.Cleanup(service.Close)

	source := filepath.Join(t.TempDir(), "notes")
	if err := os.MkdirAll(filepath.Join(source, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"notes","memory":{"entry":"memory.js","audiences":["owner","conversation"]},"config":[{"key":"url","type":"string","label":"URL","default":"` + service.URL + `"}]}`
	module := `
async function post(host, path, req) {
  const res = await host.fetch(host.config.url + path, { method: "POST", body: JSON.stringify(req) });
  return res.json();
}
export const search = (host, req) => post(host, "/search", req);
export const add = (host, req) => post(host, "/add", req).then(() => ({ id: "m2" }));
export const ingest = (host, req) => post(host, "/ingest", req).then(() => null);
`
	if err := os.WriteFile(filepath.Join(source, ".morph-plugin", "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "memory.js"), []byte(module), 0o644); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	if _, err := plugins.NewStore(stateDir).Install(context.Background(), plugins.InstallOptions{Source: source, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pluginmemory.For(stateDir).Close)

	route := llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{Provider: "openai", Model: "gpt-5.2"}}
	run := func(who audience.Audience) string {
		t.Helper()
		client := &scriptedClient{}
		rt, err := Bootstrap(depsutil.CommonDependencies{
			Logger:          func() (*slog.Logger, error) { return slog.Default(), nil },
			LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return route, nil },
			CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return client, nil },
			Registry:        func() *tools.Registry { return tools.NewRegistry() },
			RuntimePaths:    runtimepaths.Paths{CheckpointRoot: stateDir, StateDir: stateDir, PluginsDir: filepath.Join(stateDir, "plugins")},
			PromptSpec: func(_ context.Context, _ *slog.Logger, _ agent.LogOptions, _ string, _ llm.Client, _ string, _ []string) (agent.PromptSpec, []string, error) {
				return agent.DefaultPromptSpec(), nil, nil
			},
		}, BootstrapOptions{AgentConfig: agent.Config{MaxSteps: 5}})
		if err != nil {
			t.Fatalf("Bootstrap() error = %v", err)
		}
		ctx := topiccontext.WithScope(context.Background(), topiccontext.Scope{Runtime: "console", ConversationKey: "console:t1"})
		ctx = audience.NewContext(ctx, who)
		if _, err := rt.Run(ctx, RunRequest{Task: "what do I drink?"}); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if len(client.requests) == 0 {
			t.Fatal("the model was not asked")
		}
		// What the model is given: its tools' names and the text of every message.
		var b strings.Builder
		for _, tool := range client.requests[0].Tools {
			b.WriteString(tool.Name + "\n")
		}
		for _, m := range client.requests[0].Messages {
			b.WriteString(messageText(m) + "\n")
		}
		return b.String()
	}
	next := func() call {
		t.Helper()
		select {
		case c := <-calls:
			return c
		case <-time.After(5 * time.Second):
			t.Fatal("the memory plugin was not called")
			return call{}
		}
	}

	request := run(audience.Conversation("tg:-100"))
	for _, want := range []string{"memory_search", "memory_save", "kept by the notes plugin", "[[ Recalled Memories ]]", "(m1) likes green tea"} {
		if !strings.Contains(request, want) {
			t.Errorf("the model's request lacks %q", want)
		}
	}
	// The module cannot forget, so the model has no tool for it.
	if strings.Contains(request, "memory_forget") {
		t.Error("the model was offered memory_forget")
	}
	recall := next()
	if recall.Path != "/search" || recall.Body["scope"] != "group-tg:-100" || recall.Body["query"] != "what do I drink?" {
		t.Errorf("recall = %+v", recall)
	}
	sent := next()
	messages, _ := sent.Body["messages"].([]any)
	if sent.Path != "/ingest" || sent.Body["scope"] != "group-tg:-100" || sent.Body["session"] != "console:t1" || len(messages) != 2 {
		t.Fatalf("ingest = %+v", sent)
	}
	if first, _ := messages[0].(map[string]any); first["role"] != "user" || first["content"] != "what do I drink?" {
		t.Errorf("ingest messages = %v", messages)
	}

	// The plugin keeps no contact's memories: such a run is as it was without the plugin.
	request = run(audience.Contact("tg:42"))
	if strings.Contains(request, "kept by the notes plugin") || strings.Contains(request, "Recalled Memories") {
		t.Error("a run the plugin does not serve got its memories")
	}
	select {
	case c := <-calls:
		t.Errorf("the plugin was called for an audience it does not serve: %+v", c)
	case <-time.After(300 * time.Millisecond):
	}
}
