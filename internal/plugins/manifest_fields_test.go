package plugins

import (
	"context"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// A native manifest gives the plugin an id and a title, and spells its MCP servers mcp_servers;
// Claude Code's spelling is read when that one is absent.
func TestManifestIDTitleAndMCPSpellings(t *testing.T) {
	load := func(t *testing.T, manifestFile, manifest string) (*Plugin, error) {
		t.Helper()
		root := filepath.Join(t.TempDir(), "notes")
		writeFile(t, filepath.Join(root, filepath.FromSlash(manifestFile)), manifest)
		return Load(root, LoadOptions{})
	}
	servers := func(p *Plugin) []string {
		var out []string
		for _, server := range p.MCPServers {
			out = append(out, server.Name)
		}
		return out
	}

	p, err := load(t, NativeManifest, `{"name":"notes","id":"com.example.notes","title":" Notes ","mcp_servers":{"mine":{"command":"mine"}},"mcpServers":{"theirs":{"command":"theirs"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "com.example.notes" || p.Title != "Notes" || p.DisplayTitle() != "Notes" || !reflect.DeepEqual(servers(p), []string{"mine"}) || len(p.Skipped) != 0 {
		t.Errorf("id = %q, title = %q, servers = %v, skipped = %v", p.ID, p.Title, servers(p), p.Skipped)
	}

	p, err = load(t, NativeManifest, `{"name":"notes","mcpServers":{"theirs":{"command":"theirs"}}}`)
	if err != nil || p.ID != "" || p.DisplayTitle() != "notes" || !reflect.DeepEqual(servers(p), []string{"theirs"}) {
		t.Errorf("with Claude Code's spelling: %+v, %v", p, err)
	}

	for _, id := range []string{"notes", "Com.Example.Notes", "com.example.", "com..notes", "com.example.-notes", "com.example.no tes", strings.Repeat("a.", 64) + "b"} {
		if _, err := load(t, NativeManifest, `{"name":"notes","id":"`+id+`"}`); err == nil || !strings.Contains(err.Error(), "reversed domain name") {
			t.Errorf("id %q: err = %v", id, err)
		}
	}

	// Another runtime's manifest gives neither.
	p, err = load(t, claudeManifest, `{"name":"notes","id":"com.example.notes","title":"Notes","mcp_servers":{"mine":{"command":"mine"}}}`)
	if err != nil || p.ID != "" || p.Title != "" || len(p.MCPServers) != 0 {
		t.Errorf("Claude Code's manifest: %+v, %v", p, err)
	}
}

// The fields a native manifest had once are not read, and the plugin says which they are and what
// to write now. Claude Code's manifest keeps its skills and agents paths.
func TestManifestFieldsThatAreNotReadAnyMore(t *testing.T) {
	files := map[string]string{
		"extra/tidy/SKILL.md":  "---\nname: tidy\ndescription: Tidies.\n---\nTidy.\n",
		"team/lead.md":         "---\nname: lead\ndescription: Leads.\n---\nLead.\n",
		"canvas/index.html":    "<p>page</p>",
		"channel.js":           "export async function run(host) {}\nexport async function sendText(host, req) {}\n",
		"skills/own/SKILL.md":  "---\nname: own\ndescription: Its own.\n---\nOwn.\n",
		"agents/researcher.md": "---\nname: researcher\ndescription: Looks things up.\n---\nLook.\n",
	}
	const body = `{"name":"old","skills":"./extra/","agents":["./team/lead.md"],
  "canvas":{"entry":"canvas/index.html","title":"Wall","capabilities":["voice"]},
  "channel":{"id":"oldchat","title":"Old Chat","entry":"channel.js","contact_protocols":["oldproto"]},
  "config":[{"key":"token","type":"string","help":"From the dashboard."}]}`

	root := filepath.Join(t.TempDir(), "old")
	writeFile(t, filepath.Join(root, NativeManifest), body)
	for path, text := range files {
		writeFile(t, filepath.Join(root, filepath.FromSlash(path)), text)
	}
	p, err := Load(root, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"manifest field agents (agent files are read from agents/)",
		"manifest field canvas.capabilities (use capabilities)",
		"manifest field canvas.title (use title)",
		"manifest field channel.contact_protocols (use channel.contact_prefixes)",
		"manifest field channel.title (use title)",
		"manifest field config[].help (use description)",
		"manifest field skills (skills are read from skills/)",
	}
	if !reflect.DeepEqual(p.Skipped, want) {
		t.Errorf("skipped = %q", p.Skipped)
	}
	if len(p.Skills) != 1 || p.Skills[0].Name != "old:own" || len(p.Agents) != 1 || p.Agents[0].Name != "researcher" {
		t.Errorf("skills = %+v, agents = %+v", p.Skills, p.Agents)
	}
	if p.Canvas == nil || p.Canvas.Title != "old" || p.HasCapability(CapabilityVoice) {
		t.Errorf("canvas = %+v, capabilities = %v", p.Canvas, p.Capabilities)
	}
	if p.Channel == nil || p.Channel.Title != "oldchat" || !reflect.DeepEqual(p.Channel.ContactProtocols, []string{"oldchat"}) {
		t.Errorf("channel = %+v (%s)", p.Channel, p.ChannelProblem)
	}
	if len(p.Config) != 1 || p.Config[0].Description != "" {
		t.Errorf("config = %+v", p.Config)
	}

	claude := filepath.Join(t.TempDir(), "theirs")
	writeFile(t, filepath.Join(claude, claudeManifest), `{"name":"theirs","skills":"./extra/","agents":["./team/lead.md"]}`)
	for path, text := range files {
		writeFile(t, filepath.Join(claude, filepath.FromSlash(path)), text)
	}
	p, err = Load(claude, LoadOptions{})
	if err != nil || len(p.Skills) != 2 || len(p.Agents) != 2 || len(p.Skipped) != 0 {
		t.Errorf("Claude Code's manifest: skills = %+v, agents = %+v, skipped = %v, %v", p.Skills, p.Agents, p.Skipped, err)
	}
}

// Two installed plugins cannot have one id: the second is refused under any name, and is taken
// in place of the first under the same name.
func TestInstallRefusesAnIDThatIsTaken(t *testing.T) {
	source := func(name, id, version string) string {
		root := filepath.Join(t.TempDir(), name)
		manifest := `{"name":"` + name + `","version":"` + version + `"`
		if id != "" {
			manifest += `,"id":"` + id + `"`
		}
		writeFile(t, filepath.Join(root, NativeManifest), manifest+`}`)
		return root
	}
	ctx := context.Background()
	store := NewStore(t.TempDir())
	install := func(src string, replace bool) error {
		_, err := store.Install(ctx, InstallOptions{Source: src, FromPerson: true, Replace: replace})
		return err
	}
	if err := install(source("notes", "com.example.notes", "1"), false); err != nil {
		t.Fatal(err)
	}
	if err := install(source("plain", "", "1"), false); err != nil {
		t.Fatal(err)
	}
	if err := install(source("plainer", "", "1"), false); err != nil {
		t.Fatalf("a second plugin without an id: %v", err)
	}
	err := install(source("notes-copy", "com.example.notes", "1"), false)
	if err == nil || !strings.Contains(err.Error(), `the installed plugin "notes" has too`) {
		t.Fatalf("the same id under another name: %v", err)
	}
	if records, _ := store.List(); len(records) != 3 {
		t.Errorf("records = %+v", records)
	}
	if _, ok := insideRoot(store.dir, "notes-copy"); ok {
		if p, err := Load(filepath.Join(store.dir, "notes-copy"), LoadOptions{}); err == nil {
			t.Errorf("the refused plugin was left behind: %+v", p)
		}
	}
	if err := install(source("notes", "com.example.notes", "2"), true); err != nil {
		t.Fatalf("a new version of the same plugin: %v", err)
	}
	// A plugin may not take another's id by an update either.
	if err := install(source("plain", "com.example.notes", "2"), true); err == nil {
		t.Fatal("a plugin took an installed plugin's id by being replaced")
	}
	records, _ := store.List()
	for _, record := range records {
		if record.Name != "plain" {
			continue
		}
		if p, err := store.Load(record); err != nil || p.Version != "1" || p.ID != "" {
			t.Errorf("plain after the refused replacement = %+v, %v", p, err)
		}
	}
}

// A hook of type mcp_tool calls a tool of the plugin's own MCP server, with the event filled into
// its arguments, and what the tool answers is read as a command's output is.
func TestHookCallsAToolOfThePluginsMCPServer(t *testing.T) {
	mem := newMemServer(t)
	src := filepath.Join(t.TempDir(), "mem")
	writeFile(t, filepath.Join(src, NativeManifest), `{
  "name": "mem",
  "mcp_servers": {"mem": {"type": "http", "url": "`+mem.url+`", "on_demand": true}},
  "hooks": {"hooks": {
    "UserPromptSubmit": [{"hooks": [
      {"type": "mcp_tool", "server": "plugin:mem:mem", "tool": "add", "input": {"user_id": "${audience.kind}-${audience.id}", "text": "${prompt}${nothing.here}"}},
      {"type": "mcp_tool", "server": "mem", "tool": "missing"},
      {"type": "mcp_tool", "server": "other", "tool": "add"},
      {"type": "prompt", "prompt": "Is it done?"}
    ]}]
  }}
}`)
	state := t.TempDir()
	if _, err := NewStore(state).Install(context.Background(), InstallOptions{Source: src, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	rt := For(state)
	defer rt.CloseMCP()
	plugins := rt.Enabled(slog.Default())
	if len(plugins) != 1 {
		t.Fatalf("plugins = %v", plugins)
	}
	wantSkipped := []string{"hook mcp_tool other/add (needs a tool of one of the plugin's own MCP servers)", "hook type prompt"}
	if p := plugins[0]; !reflect.DeepEqual(p.Skipped, wantSkipped) || len(p.Hooks[EventUserPromptSubmit][0].Handlers) != 2 {
		t.Fatalf("skipped = %q, hooks = %+v", p.Skipped, p.Hooks)
	}

	run := rt.Begin(slog.Default(), "tg:42", t.TempDir())
	run.SetAudience(Audience{Kind: "contact", ID: "tg:42"})
	got := run.PromptContext(context.Background(), "tea at four")
	if !reflect.DeepEqual(got, []string{"[[ Plugin mem ]]\nsaved for contact-tg:42: tea at four"}) {
		t.Fatalf("context = %q", got)
	}

	preview := PreviewOf(plugins[0])
	if len(preview.Hooks) != 2 || preview.Hooks[0].Command != "MCP tool add of the server mem" {
		t.Errorf("preview hooks = %+v", preview.Hooks)
	}
}

func TestFillHookInput(t *testing.T) {
	input := map[string]any{"prompt": "hi", "tool_input": map[string]any{"path": "a.md", "lines": []any{1.0, 2.0}, "deep": map[string]any{"n": 3.0}}}
	got := fillHookInput(map[string]any{
		"text":  "say ${prompt} about ${tool_input.path}",
		"lines": "${tool_input.lines}",
		"n":     "n=${tool_input.deep.n}",
		"gone":  "${tool_input.none}",
		"list":  []any{"${prompt}", 7.0},
		"plain": true,
	}, input)
	want := map[string]any{"text": "say hi about a.md", "lines": []any{1.0, 2.0}, "n": "n=3", "gone": "", "list": []any{"hi", 7.0}, "plain": true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("filled = %#v", got)
	}
}
