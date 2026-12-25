package pluginmemory

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/quailyquaily/mistermorph/internal/plugins"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func install(t *testing.T, state, source string) *plugins.Store {
	t.Helper()
	store := plugins.NewStore(state)
	if _, err := store.Install(context.Background(), plugins.InstallOptions{Source: source, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	return store
}

// active installs plugins/<name> of this repository with the given settings and starts it.
func active(t *testing.T, name string, update plugins.ConfigUpdate) *Provider {
	t.Helper()
	source, err := filepath.Abs(filepath.Join("..", "..", "plugins", name))
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	store := install(t, state, source)
	if err := store.SetConfig(context.Background(), name, update); err != nil {
		t.Fatal(err)
	}
	manager := For(state)
	t.Cleanup(manager.Close)
	provider := manager.Active(context.Background(), slog.Default())
	if provider == nil || provider.Plugin != name {
		t.Fatalf("%s did not start: %+v", name, provider)
	}
	if !provider.CanAdd() || !provider.CanIngest() || !provider.CanForget() {
		t.Fatalf("%s: add=%v ingest=%v forget=%v", name, provider.CanAdd(), provider.CanIngest(), provider.CanForget())
	}
	return provider
}

// A module that keeps memories in host.storage, by scope.
const testModule = `
async function all(host, scope) { return (await host.storage.get(scope)) || []; }
export async function search(host, req) {
  if (req.query === "boom") throw new Error("the service is down, key " + host.config.api_key);
  return (await all(host, req.scope)).filter((m) => m.text.indexOf(req.query) >= 0).slice(0, req.limit);
}
export async function add(host, req) {
  const items = await all(host, req.scope);
  const id = "m" + (items.length + 1);
  items.push({ id, text: (host.config.prefix || "") + req.text });
  await host.storage.set(req.scope, items);
  return { id };
}
export async function ingest(host, req) {
  const items = await all(host, req.scope);
  items.push({ id: "x" + (items.length + 1), text: req.session + "|" + req.messages.map((m) => m.role + ": " + m.content).join("|") });
  await host.storage.set(req.scope, items);
}
export async function forget(host, req) {
  const items = await all(host, req.scope);
  if (!items.some((m) => m.id === req.id)) throw new Error("no memory with that id here");
  await host.storage.set(req.scope, items.filter((m) => m.id !== req.id));
}
`

const testManifest = `{"name":"notes","version":"1.0.0","memory":{"entry":"memory.js"},"config":[
  {"key":"api_key","type":"secret","label":"Key","required":true},
  {"key":"prefix","type":"string","label":"Prefix"},
  {"key":"recall","type":"boolean","label":"Recall","default":true},
  {"key":"top_k","type":"number","label":"Top","default":2}]}`

func TestScope(t *testing.T) {
	for _, tc := range []struct {
		who  plugins.Audience
		want string
	}{
		{plugins.Audience{Kind: "owner"}, "owner"},
		{plugins.Audience{Kind: "contact", ID: "tg:42"}, "contact-tg:42"},
		{plugins.Audience{Kind: "conversation", ID: "tg:-100", Speaker: "tg:42"}, "group-tg:-100"},
		{plugins.Audience{Kind: "contact"}, ""},
		{plugins.Audience{}, ""},
	} {
		if got := Scope(tc.who); got != tc.want {
			t.Errorf("Scope(%+v) = %q, want %q", tc.who, got, tc.want)
		}
	}
}

func TestProviderRunsAPluginsModule(t *testing.T) {
	ctx := context.Background()
	src := t.TempDir()
	writeFile(t, filepath.Join(src, plugins.NativeManifest), testManifest)
	writeFile(t, filepath.Join(src, "memory.js"), testModule)
	state := t.TempDir()
	store := install(t, state, src)
	manager := For(state)
	t.Cleanup(manager.Close)

	// Without its required setting the module is not started.
	if p := manager.Active(ctx, slog.Default()); p != nil {
		t.Fatalf("started without its key: %+v", p)
	}
	t.Setenv("NOTES_TEST_KEY", "sk-notes-123")
	if err := store.SetConfig(ctx, "notes", plugins.ConfigUpdate{Secrets: map[string]string{"api_key": "${NOTES_TEST_KEY}"}}); err != nil {
		t.Fatal(err)
	}
	p := manager.Active(ctx, slog.Default())
	if p == nil || !p.Recall || !p.Capture || p.TopK != 2 || !p.CanAdd() || !p.CanIngest() || !p.CanForget() {
		t.Fatalf("provider = %+v", p)
	}
	if again := manager.Active(ctx, slog.Default()); again != p {
		t.Error("the module was started again with nothing changed")
	}
	owner, group := plugins.Audience{Kind: "owner"}, plugins.Audience{Kind: "conversation", ID: "tg:-100"}
	if !p.Serves(owner) || !p.Serves(group) || p.Serves(plugins.Audience{}) {
		t.Error("serves the wrong audiences")
	}

	// Each scope has its own memories.
	id, err := p.Add(ctx, Scope(owner), "likes green tea")
	if err != nil || id != "m1" {
		t.Fatalf("add = %q, %v", id, err)
	}
	if _, err := p.Add(ctx, Scope(owner), "tea at four"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Add(ctx, Scope(owner), "tea with milk"); err != nil {
		t.Fatal(err)
	}
	if err := p.Ingest(ctx, Scope(group), "tg:-100", []Message{{Role: "user", Content: "tea?"}, {Role: "assistant", Content: " "}, {Role: "assistant", Content: "Yes."}}); err != nil {
		t.Fatal(err)
	}
	found, err := p.Search(ctx, Scope(group), "tea", 10)
	if err != nil || len(found) != 1 || found[0].Text != "tg:-100|user: tea?|assistant: Yes." {
		t.Fatalf("the group's memories = %+v, %v", found, err)
	}
	if err := p.Forget(ctx, Scope(group), "m1"); err == nil || !strings.Contains(err.Error(), "no memory with that id here") {
		t.Errorf("forgetting the owner's memory from the group = %v", err)
	}
	if _, err := p.Search(ctx, "", "tea", 1); err == nil {
		t.Error("a search without a scope was made")
	}

	// The note a run starts with holds the plugin's top_k memories.
	note := p.RecallNote(ctx, slog.Default(), Scope(owner), "tea")
	if !strings.Contains(note, "- (m1) likes green tea\n- (m2) tea at four\n") || strings.Contains(note, "milk") {
		t.Errorf("recall note = %q", note)
	}
	if note := p.RecallNote(ctx, slog.Default(), Scope(owner), "coffee"); note != "" {
		t.Errorf("recall note with nothing found = %q", note)
	}
	if note := p.RecallNote(ctx, slog.Default(), Scope(owner), "boom"); note != "" {
		t.Errorf("recall note of a failed search = %q", note)
	}
	// A failure reaches the model without the plugin's secrets.
	if _, err := p.Search(ctx, Scope(owner), "boom", 1); err == nil || !strings.Contains(err.Error(), "the service is down") || strings.Contains(err.Error(), "sk-notes-123") {
		t.Errorf("failed search = %v", err)
	}

	// The model's tools carry the built-in memory tools' names and never a scope.
	names := map[string]string{}
	for _, tool := range p.Tools(Scope(owner), false) {
		names[tool.Name()] = tool.ParameterSchema()
		if strings.Contains(tool.ParameterSchema(), "scope") {
			t.Errorf("%s lets the model name a scope", tool.Name())
		}
	}
	if len(names) != 3 || names["memory_search"] == "" || names["memory_save"] == "" || names["memory_forget"] == "" {
		t.Fatalf("tools = %v", names)
	}
	if ro := p.Tools(Scope(owner), true); len(ro) != 1 || ro[0].Name() != "memory_search" {
		t.Errorf("read-only tools = %v", ro)
	}
	if none := p.Tools("", false); none != nil {
		t.Errorf("tools without a scope = %v", none)
	}
	tools := p.Tools(Scope(owner), false)
	out, err := tools[0].Execute(ctx, map[string]any{"query": "four"})
	if err != nil || out != `{"memories":[{"id":"m2","text":"tea at four"}]}` {
		t.Errorf("memory_search = %s, %v", out, err)
	}
	if out, err := tools[1].Execute(ctx, map[string]any{"text": "walks at noon"}); err != nil || out != `{"id":"m4","saved":true}` {
		t.Errorf("memory_save = %s, %v", out, err)
	}
	if out, err := tools[2].Execute(ctx, map[string]any{"id": "m4"}); err != nil || out != `{"forgotten":true}` {
		t.Errorf("memory_forget = %s, %v", out, err)
	}

	// Changed settings start the module again, with them.
	if err := store.SetConfig(ctx, "notes", plugins.ConfigUpdate{Values: map[string]any{"prefix": "note:", "recall": false}}); err != nil {
		t.Fatal(err)
	}
	changed := manager.Active(ctx, slog.Default())
	if changed == nil || changed == p || changed.Recall {
		t.Fatalf("after a change of settings: %+v", changed)
	}
	if note := changed.RecallNote(ctx, slog.Default(), Scope(owner), "tea"); note != "" {
		t.Errorf("recall is off, note = %q", note)
	}
	if _, err := changed.Add(ctx, Scope(owner), "hats"); err != nil {
		t.Fatal(err)
	}
	if found, _ := changed.Search(ctx, Scope(owner), "hats", 5); len(found) != 1 || found[0].Text != "note:hats" {
		t.Errorf("after the change = %+v", found)
	}

	// Switched off, nothing keeps the memories.
	if err := store.SetEnabled("notes", false); err != nil {
		t.Fatal(err)
	}
	if off := manager.Active(ctx, slog.Default()); off != nil {
		t.Errorf("a disabled plugin keeps the memories: %+v", off)
	}
}

func TestProviderForSomeAudiencesAndFirstByName(t *testing.T) {
	ctx := context.Background()
	state := t.TempDir()
	for name, memory := range map[string]string{
		"b-notes": `{"entry":"memory.js"}`,
		"a-notes": `{"entry":"memory.js","audiences":["owner"]}`,
	} {
		src := t.TempDir()
		writeFile(t, filepath.Join(src, plugins.NativeManifest), `{"name":"`+name+`","memory":`+memory+`}`)
		// search alone: the module cannot add, ingest or forget.
		writeFile(t, filepath.Join(src, "memory.js"), `export function search(host, req) { return [{ text: "from `+name+`" }]; }`)
		install(t, state, src)
	}
	broken := t.TempDir()
	writeFile(t, filepath.Join(broken, plugins.NativeManifest), `{"name":"0-broken","memory":{"entry":"memory.js"}}`)
	writeFile(t, filepath.Join(broken, "memory.js"), `export function add() {}`)

	manager := For(state)
	t.Cleanup(manager.Close)
	p := manager.Active(ctx, slog.Default())
	if p == nil || p.Plugin != "a-notes" {
		t.Fatalf("provider = %+v, want the first by name", p)
	}
	if !p.Serves(plugins.Audience{Kind: "owner"}) || p.Serves(plugins.Audience{Kind: "contact", ID: "tg:42"}) {
		t.Error("an owner-only plugin serves the wrong audiences")
	}
	if p.CanAdd() || p.CanIngest() || p.CanForget() {
		t.Error("a module with search alone can do more")
	}
	if tools := p.Tools("owner", false); len(tools) != 1 {
		t.Errorf("tools = %d, want memory_search alone", len(tools))
	}
	if _, err := p.Add(ctx, "owner", "x"); err == nil {
		t.Error("add worked without the module's add")
	}

	// A module without search does not start, and no other plugin steps in for it.
	install(t, state, broken)
	if p := manager.Active(ctx, slog.Default()); p != nil {
		t.Errorf("provider = %+v, want none while the first by name does not start", p)
	}
}

type request struct {
	Method, Path, Auth string
	Body               map[string]any
}

// recorder is a stand-in service that notes each request and answers with reply.
func recorder(t *testing.T, reply func(w http.ResponseWriter, r request)) (*httptest.Server, func() []request) {
	t.Helper()
	var mu sync.Mutex
	var seen []request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := request{Method: r.Method, Path: r.URL.RequestURI(), Auth: r.Header.Get("Authorization")}
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &req.Body)
		mu.Lock()
		seen = append(seen, req)
		mu.Unlock()
		reply(w, req)
	}))
	t.Cleanup(server.Close)
	return server, func() []request {
		mu.Lock()
		defer mu.Unlock()
		out := append([]request(nil), seen...)
		seen = nil
		return out
	}
}

var exchange = []Message{{Role: "user", Content: "where do notes go?"}, {Role: "assistant", Content: "By DM."}}

func TestMem0Plugin(t *testing.T) {
	ctx := context.Background()
	server, taken := recorder(t, func(w http.ResponseWriter, r request) {
		switch {
		case r.Path == "/v3/memories/search/":
			_, _ = io.WriteString(w, `{"results":[{"id":"m1","memory":"Release notes go by DM"},{"id":"m2"}]}`)
		case r.Path == "/v3/memories/add/":
			_, _ = io.WriteString(w, `{"results":[{"id":"m9","memory":"x"}]}`)
		case r.Method == http.MethodGet && r.Path == "/v1/memories/m1/":
			_, _ = io.WriteString(w, `{"id":"m1","user_id":"emma-group-tg:-100"}`)
		case r.Method == http.MethodGet:
			http.Error(w, `{"detail":"not found"}`, http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})
	t.Setenv("MEM0_TEST_KEY", "m0-123")
	p := active(t, "mem0", plugins.ConfigUpdate{
		Values:  map[string]any{"base_url": server.URL, "namespace": "emma", "instructions": "Keep facts."},
		Secrets: map[string]string{"api_key": "${MEM0_TEST_KEY}"},
	})
	found, err := p.Search(ctx, "group-tg:-100", "notes", 3)
	if err != nil || !reflect.DeepEqual(found, []Item{{ID: "m1", Text: "Release notes go by DM"}}) {
		t.Fatalf("search = %+v, %v", found, err)
	}
	if id, err := p.Add(ctx, "group-tg:-100", "likes tea"); err != nil || id != "m9" {
		t.Fatalf("add = %q, %v", id, err)
	}
	if err := p.Ingest(ctx, "group-tg:-100", "tg:-100", exchange); err != nil {
		t.Fatal(err)
	}
	if err := p.Forget(ctx, "group-tg:-100", "m1"); err != nil {
		t.Fatal(err)
	}
	got := taken()
	if len(got) != 5 {
		t.Fatalf("requests = %+v", got)
	}
	for _, r := range got {
		if r.Auth != "Token m0-123" {
			t.Errorf("%s was called with Authorization %q", r.Path, r.Auth)
		}
	}
	if !reflect.DeepEqual(got[0].Body, map[string]any{"query": "notes", "filters": map[string]any{"user_id": "emma-group-tg:-100"}, "top_k": float64(3)}) {
		t.Errorf("search body = %v", got[0].Body)
	}
	if got[1].Body["user_id"] != "emma-group-tg:-100" || got[1].Body["infer"] != false || got[1].Body["custom_instructions"] != nil {
		t.Errorf("add body = %v", got[1].Body)
	}
	if got[2].Body["user_id"] != "emma-group-tg:-100" || got[2].Body["custom_instructions"] != "Keep facts." || len(got[2].Body["messages"].([]any)) != 2 || got[2].Body["infer"] != nil {
		t.Errorf("ingest body = %v", got[2].Body)
	}
	if got[4].Method != http.MethodDelete || got[4].Path != "/v1/memories/m1/" {
		t.Errorf("forget = %+v", got[4])
	}
	// Another audience's memory, or one that is not there, is not deleted.
	for _, id := range []string{"m1", "gone"} {
		if err := p.Forget(ctx, "owner", id); err == nil {
			t.Errorf("forget %s from another scope worked", id)
		}
	}
	for _, r := range taken() {
		if r.Method == http.MethodDelete {
			t.Errorf("a memory of another audience was deleted: %+v", r)
		}
	}
}

func TestZepPlugin(t *testing.T) {
	ctx := context.Background()
	users := map[string]string{}
	server, taken := recorder(t, func(w http.ResponseWriter, r request) {
		id, _ := r.Body["user_id"].(string)
		switch {
		case r.Path == "/api/v4/users/lookup":
			if users[id] == "" {
				http.Error(w, `{"error":{"message":"Not Found"}}`, http.StatusNotFound)
				return
			}
			_, _ = io.WriteString(w, `{"uuid":"`+users[id]+`"}`)
		case r.Path == "/api/v4/users":
			users[id] = "uuid-" + id
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"uuid":"`+users[id]+`"}`)
		case strings.Contains(r.Path, "/search/edges"):
			_, _ = io.WriteString(w, `{"items":[{"uuid":"e1","fact":"Release notes go by DM"},{"uuid":"e2","fact":"Notes went by email","invalid_at":"2026-01-01T00:00:00Z"}]}`)
		default:
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{}`)
		}
	})
	t.Setenv("ZEP_TEST_KEY", "z123")
	p := active(t, "zep", plugins.ConfigUpdate{
		Values:  map[string]any{"base_url": server.URL + "/api/v4"},
		Secrets: map[string]string{"api_key": "${ZEP_TEST_KEY}"},
	})
	// Nothing kept yet: Zep has no such user, none is made by asking, and nothing is found.
	if found, err := p.Search(ctx, "contact-tg:42", "notes", 3); err != nil || len(found) != 0 {
		t.Fatalf("search before anything was kept = %+v, %v", found, err)
	}
	if err := p.Forget(ctx, "contact-tg:42", "e1"); err == nil {
		t.Error("forget worked for an audience Zep does not know")
	}
	if err := p.Ingest(ctx, "contact-tg:42", "tg:42", exchange); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Add(ctx, "contact-tg:42", "likes tea"); err != nil {
		t.Fatal(err)
	}
	found, err := p.Search(ctx, "contact-tg:42", "notes", 3)
	if err != nil || !reflect.DeepEqual(found, []Item{{ID: "e1", Text: "Release notes go by DM"}}) {
		t.Fatalf("search = %+v, %v", found, err)
	}
	if err := p.Forget(ctx, "contact-tg:42", "e1"); err != nil {
		t.Fatal(err)
	}
	got := taken()
	var calls []string
	for _, r := range got {
		calls = append(calls, r.Method+" "+r.Path)
		if r.Auth != "Api-Key z123" {
			t.Errorf("%s was called with Authorization %q", r.Path, r.Auth)
		}
	}
	graph := "/api/v4/graphs/uuid-contact-tg_42"
	want := []string{
		"POST /api/v4/users/lookup",
		"POST /api/v4/users/lookup",
		"POST /api/v4/users/lookup", "POST /api/v4/users", "POST " + graph + "/episodes",
		"POST " + graph + "/episodes",
		"POST " + graph + "/search/edges?page_size=3",
		"DELETE " + graph + "/edges/e1",
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("requests:\n%s\nwant:\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
	}
	if got[4].Body["data"] != "user: where do notes go?\nassistant: By DM." || got[4].Body["type"] != "message" {
		t.Errorf("ingest episode = %v", got[4].Body)
	}
	if got[5].Body["data"] != "likes tea" || got[5].Body["type"] != "text" {
		t.Errorf("add episode = %v", got[5].Body)
	}
}

func TestGraphitiPlugin(t *testing.T) {
	ctx := context.Background()
	type call struct {
		Tool string
		Args map[string]any
	}
	var mu sync.Mutex
	var calls []call
	record := func(tool string, args map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, call{tool, args})
	}
	type factsOut struct {
		Message string           `json:"message"`
		Facts   []map[string]any `json:"facts"`
	}
	type okOut struct {
		Message string `json:"message,omitempty"`
		Error   string `json:"error,omitempty"`
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "graphiti", Version: "1.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "search_memory_facts"}, func(_ context.Context, _ *mcp.CallToolRequest, in map[string]any) (*mcp.CallToolResult, factsOut, error) {
		record("search_memory_facts", in)
		return nil, factsOut{Message: "Facts retrieved successfully", Facts: []map[string]any{
			{"uuid": "e1", "fact": "Release notes go by DM"},
			{"uuid": "e2", "fact": "Notes went by email", "expired_at": "2026-01-01T00:00:00Z"},
		}}, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "add_memory"}, func(_ context.Context, _ *mcp.CallToolRequest, in map[string]any) (*mcp.CallToolResult, okOut, error) {
		record("add_memory", in)
		return nil, okOut{Message: "queued"}, nil
	})
	// As the real server does, a failure comes back as a result that holds an error.
	mcp.AddTool(server, &mcp.Tool{Name: "delete_entity_edge"}, func(_ context.Context, _ *mcp.CallToolRequest, in map[string]any) (*mcp.CallToolResult, okOut, error) {
		record("delete_entity_edge", in)
		if in["uuid"] != "e1" {
			return nil, okOut{Error: "Error deleting entity edge: not found in group"}, nil
		}
		return nil, okOut{Message: "deleted"}, nil
	})
	httpServer := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	t.Cleanup(httpServer.Close)

	p := active(t, "graphiti", plugins.ConfigUpdate{Values: map[string]any{"url": httpServer.URL, "namespace": "emma"}})
	found, err := p.Search(ctx, "group-tg:-100", "notes", 4)
	if err != nil || !reflect.DeepEqual(found, []Item{{ID: "e1", Text: "Release notes go by DM"}}) {
		t.Fatalf("search = %+v, %v", found, err)
	}
	if _, err := p.Add(ctx, "group-tg:-100", "likes tea"); err != nil {
		t.Fatal(err)
	}
	if err := p.Ingest(ctx, "group-tg:-100", "tg:-100", exchange); err != nil {
		t.Fatal(err)
	}
	if err := p.Forget(ctx, "group-tg:-100", "e1"); err != nil {
		t.Fatal(err)
	}
	if err := p.Forget(ctx, "group-tg:-100", "e7"); err == nil || !strings.Contains(err.Error(), "not found in group") {
		t.Errorf("forgetting a fact that is not in the group = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 5 {
		t.Fatalf("calls = %+v", calls)
	}
	group := "emma-group-tg_-100"
	if !reflect.DeepEqual(calls[0].Args, map[string]any{"query": "notes", "group_ids": []any{group}, "max_facts": float64(4)}) {
		t.Errorf("search = %+v", calls[0])
	}
	if calls[1].Args["group_id"] != group || calls[1].Args["episode_body"] != "likes tea" || calls[1].Args["source"] != "text" {
		t.Errorf("add = %+v", calls[1])
	}
	if calls[2].Args["group_id"] != group || calls[2].Args["episode_body"] != "user: where do notes go?\nassistant: By DM." || calls[2].Args["source"] != "message" {
		t.Errorf("ingest = %+v", calls[2])
	}
	if !reflect.DeepEqual(calls[3].Args, map[string]any{"uuid": "e1", "group_id": group}) {
		t.Errorf("forget = %+v", calls[3])
	}
}

func TestNowledgeMemPlugin(t *testing.T) {
	ctx := context.Background()
	threads := map[string]bool{}
	server, taken := recorder(t, func(w http.ResponseWriter, r request) {
		switch {
		case strings.HasPrefix(r.Path, "/memories/search"):
			_, _ = io.WriteString(w, `{"memories":[{"id":"n1","title":"Release notes","content":"They go by DM"},{"id":"n2","title":"Tea","content":"Tea at four"}]}`)
		case r.Path == "/memories":
			_, _ = io.WriteString(w, `{"memory":{"id":"n9"}}`)
		case strings.HasSuffix(r.Path, "/append"):
			if !threads[r.Path] {
				http.Error(w, `{"detail":"Thread not found"}`, http.StatusNotFound)
				return
			}
			_, _ = io.WriteString(w, `{"success":true}`)
		case r.Path == "/threads":
			id, _ := r.Body["thread_id"].(string)
			threads["/threads/"+id+"/append"] = true
			_, _ = io.WriteString(w, `{"thread_id":"`+id+`"}`)
		default:
			_, _ = io.WriteString(w, `{}`)
		}
	})
	t.Setenv("NMEM_TEST_KEY", "nmem_123")
	p := active(t, "nowledge-mem", plugins.ConfigUpdate{
		Values:  map[string]any{"api_url": server.URL},
		Secrets: map[string]string{"api_key": "${NMEM_TEST_KEY}"},
	})
	// Mem is one person's memory: the plugin keeps the owner's and nobody else's.
	if !p.Serves(plugins.Audience{Kind: "owner"}) || p.Serves(plugins.Audience{Kind: "contact", ID: "tg:42"}) || p.Serves(plugins.Audience{Kind: "conversation", ID: "tg:-100"}) {
		t.Fatal("the plugin serves someone other than the owner")
	}
	found, err := p.Search(ctx, "owner", "release notes", 2)
	if err != nil || !reflect.DeepEqual(found, []Item{{ID: "n1", Text: "Release notes: They go by DM"}, {ID: "n2", Text: "Tea at four"}}) {
		t.Fatalf("search = %+v, %v", found, err)
	}
	if id, err := p.Add(ctx, "owner", "likes tea"); err != nil || id != "n9" {
		t.Fatalf("add = %q, %v", id, err)
	}
	for i := 0; i < 2; i++ {
		if err := p.Ingest(ctx, "owner", "console:t1", exchange); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Forget(ctx, "owner", "n1"); err != nil {
		t.Fatal(err)
	}
	var calls []string
	got := taken()
	for _, r := range got {
		calls = append(calls, r.Method+" "+r.Path)
		if r.Auth != "Bearer nmem_123" {
			t.Errorf("%s was called with Authorization %q", r.Path, r.Auth)
		}
	}
	want := []string{
		"GET /memories/search?mode=fast&limit=2&q=release%20notes",
		"POST /memories",
		"POST /threads/mistermorph-console_t1/append", "POST /threads",
		"POST /threads/mistermorph-console_t1/append",
		"DELETE /memories/n1",
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("requests:\n%s\nwant:\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
	}
	if got[3].Body["thread_id"] != "mistermorph-console_t1" || got[3].Body["title"] != "where do notes go?" || len(got[3].Body["messages"].([]any)) != 2 {
		t.Errorf("thread = %v", got[3].Body)
	}
}

// The module to start from (assets/schema/morph-plugin-memory.example.js) runs as it is written,
// and the declaration file beside it names the functions the runtime calls.
func TestMemoryExampleModule(t *testing.T) {
	ctx := context.Background()
	schemaDir := filepath.Join("..", "..", "assets", "schema")
	module, err := os.ReadFile(filepath.Join(schemaDir, "morph-plugin-memory.example.js"))
	if err != nil {
		t.Fatal(err)
	}
	declared, err := os.ReadFile(filepath.Join(schemaDir, "morph-plugin-memory.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{opSearch, opAdd, opIngest, opForget} {
		if !strings.Contains(string(declared), "export function "+op+"(host: Host, req: ") {
			t.Errorf("the declaration file does not declare %s", op)
		}
		if !strings.Contains(string(module), "export async function "+op+"(host, req)") {
			t.Errorf("the example does not export %s", op)
		}
	}

	server, taken := recorder(t, func(w http.ResponseWriter, r request) {
		switch {
		case r.Path == "/search":
			_, _ = io.WriteString(w, `{"results":[{"id":7,"text":"Tea at four"}]}`)
		case r.Path == "/memories":
			_, _ = io.WriteString(w, `{"id":"m9"}`)
		case r.Path == "/exchanges":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.Path == "/memories/m%2F9?scope=contact-tg%3A42":
			_, _ = io.WriteString(w, `{}`)
		default:
			http.Error(w, "no", http.StatusNotFound)
		}
	})
	source := filepath.Join(t.TempDir(), "notes")
	writeFile(t, filepath.Join(source, plugins.NativeManifest), `{"name":"notes","memory":{"entry":"memory.js"},
  "config":[{"key":"server_url","type":"string","required":true},{"key":"api_key","type":"secret","required":true}]}`)
	writeFile(t, filepath.Join(source, "memory.js"), string(module))
	state := t.TempDir()
	store := install(t, state, source)
	t.Setenv("NOTES_TEST_KEY", "nt_123")
	if err := store.SetConfig(ctx, "notes", plugins.ConfigUpdate{Values: map[string]any{"server_url": server.URL + "/"}, Secrets: map[string]string{"api_key": "${NOTES_TEST_KEY}"}}); err != nil {
		t.Fatal(err)
	}
	manager := For(state)
	t.Cleanup(manager.Close)
	p := manager.Active(ctx, slog.Default())
	if p == nil || !p.CanAdd() || !p.CanIngest() || !p.CanForget() {
		t.Fatalf("the example did not start: %+v", p)
	}
	const scope = "contact-tg:42"
	if found, err := p.Search(ctx, scope, "tea", 3); err != nil || !reflect.DeepEqual(found, []Item{{ID: "7", Text: "Tea at four"}}) {
		t.Fatalf("search = %+v, %v", found, err)
	}
	if id, err := p.Add(ctx, scope, "likes tea"); err != nil || id != "m9" {
		t.Fatalf("add = %q, %v", id, err)
	}
	if err := p.Ingest(ctx, scope, "tg:42", exchange); err != nil {
		t.Fatal(err)
	}
	if err := p.Forget(ctx, scope, "m/9"); err != nil {
		t.Fatal(err)
	}
	got := taken()
	if len(got) != 4 {
		t.Fatalf("requests = %+v", got)
	}
	for _, r := range got {
		if r.Auth != "Bearer nt_123" {
			t.Errorf("%s %s was sent with %q", r.Method, r.Path, r.Auth)
		}
	}
	if got[0].Body["scope"] != scope || got[0].Body["query"] != "tea" || got[0].Body["limit"] != float64(3) ||
		got[1].Body["text"] != "likes tea" || got[2].Body["session"] != "tg:42" || len(got[2].Body["messages"].([]any)) != 2 {
		t.Errorf("requests = %+v", got)
	}
	// A status that is no success fails the call with what the module says.
	if err := p.Forget(ctx, scope, "gone"); err == nil || !strings.Contains(err.Error(), "the memory service answered 404") {
		t.Errorf("forget of a memory that is not there: %v", err)
	}
}
