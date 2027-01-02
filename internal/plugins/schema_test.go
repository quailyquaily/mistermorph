package plugins

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
)

const manifestSchemaFile = "assets/schema/morph-plugin.schema.json"

func readManifestSchema(t *testing.T) (map[string]any, *jsonschema.Resolved) {
	t.Helper()
	return readSchema(t, manifestSchemaFile)
}

// readSchema reads a JSON Schema of this repository, as it is written and ready to check with.
func readSchema(t *testing.T, file string) (map[string]any, *jsonschema.Resolved) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(file)))
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	return raw, resolved
}

func sortedKeysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// jsonFields are the JSON names of the fields of a struct type.
func jsonFields(t reflect.Type) []string {
	var out []string
	for i := 0; i < t.NumField(); i++ {
		if name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ","); name != "" && name != "-" {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func schemaAt(t *testing.T, schema map[string]any, path ...string) map[string]any {
	t.Helper()
	at := schema
	for _, key := range path {
		next, ok := at[key].(map[string]any)
		if !ok {
			t.Fatalf("the schema has no %s", strings.Join(path, "."))
		}
		at = next
	}
	return at
}

func schemaEnum(t *testing.T, schema map[string]any, path ...string) []string {
	t.Helper()
	list, _ := schemaAt(t, schema, path...)["enum"].([]any)
	var out []string
	for _, v := range list {
		out = append(out, v.(string))
	}
	sort.Strings(out)
	return out
}

// The manifest's schema names the fields the loader reads and the values it takes, no more and no
// fewer, and every field says what it is for. A field added to the loader is added here too.
func TestManifestSchemaMatchesTheLoader(t *testing.T) {
	schema, _ := readManifestSchema(t)

	props := schemaAt(t, schema, "properties")
	// skills, agents and mcpServers are read for Claude Code's manifests; a native one has
	// neither of the first two, and spells the third mcp_servers.
	want := []string{"$schema"}
	for _, field := range jsonFields(reflect.TypeOf(manifest{})) {
		if field != "skills" && field != "agents" && field != "mcpServers" {
			want = append(want, field)
		}
	}
	sort.Strings(want)
	if got := sortedKeysOf(props); !reflect.DeepEqual(got, want) {
		t.Errorf("manifest fields = %v\nthe loader reads %v", got, want)
	}

	for _, tc := range []struct {
		name string
		got  []string
		want []string
	}{
		{"config field", sortedKeysOf(schemaAt(t, schema, "$defs", "configField", "properties")), jsonFields(reflect.TypeOf(ConfigField{}))},
		{"hook handler", sortedKeysOf(schemaAt(t, schema, "$defs", "hookGroups", "items", "properties", "hooks", "items", "properties")), []string{"async", "command", "entry", "export", "input", "server", "timeout", "tool", "type"}},
		{"hook handler type", schemaEnum(t, schema, "$defs", "hookGroups", "items", "properties", "hooks", "items", "properties", "type"), []string{"command", HookTypeJS, HookTypeMCPTool}},
		{"config type", schemaEnum(t, schema, "$defs", "configField", "properties", "type"), []string{ConfigTypeString, ConfigTypeText, ConfigTypeNumber, ConfigTypeBoolean, ConfigTypeSelect, ConfigTypePath, ConfigTypeSecret}},
		{"capability", schemaEnum(t, schema, "properties", "capabilities", "items"), []string{CapabilityImage, CapabilityModels, CapabilityOrchestration, CapabilityVoice, CapabilityWorkspace}},
		{"mcp server", sortedKeysOf(schemaAt(t, schema, "$defs", "mcpServer", "properties")), []string{"type", "command", "args", "env", "url", "headers", "description", "on_demand", "allowed_tools"}},
		{"memory", sortedKeysOf(schemaAt(t, schema, "$defs", "memory", "properties")), jsonFields(reflect.TypeOf(MemorySpec{}))},
		{"memory audience", schemaEnum(t, schema, "$defs", "memory", "properties", "audiences", "items"), sortedKeysOf(boolsAsAny(memoryAudienceKinds))},
		{"tools", sortedKeysOf(schemaAt(t, schema, "$defs", "tools", "properties")), jsonFields(reflect.TypeOf(ToolsSpec{}))},
		{"service", sortedKeysOf(schemaAt(t, schema, "$defs", "service", "properties")), jsonFields(reflect.TypeOf(ServiceSpec{}))},
		{"reader", sortedKeysOf(schemaAt(t, schema, "$defs", "reader", "properties")), jsonFields(reflect.TypeOf(ReaderSpec{}))},
		{"channel capability", schemaEnum(t, schema, "$defs", "channel", "properties", "capabilities", "items"), sortedKeysOf(boolsAsAny(validChannelCapabilities))},
		{"channel login", sortedKeysOf(schemaAt(t, schema, "$defs", "channel", "properties", "login", "properties")), jsonFields(reflect.TypeOf(ChannelLoginSpec{}))},
		{"channel login mode", schemaEnum(t, schema, "$defs", "channel", "properties", "login", "properties", "mode"), []string{ChannelLoginModeQR, ChannelLoginModeCode}},
		{"canvas type", schemaEnum(t, schema, "$defs", "canvas", "properties", "type"), []string{CanvasTypeHTML, CanvasTypeNative}},
		{"canvas surface", schemaEnum(t, schema, "$defs", "canvas", "properties", "surface"), []string{CanvasSurfaceTopic, CanvasSurfaceNav, CanvasSurfaceBoth}},
		{"job", sortedKeysOf(schemaAt(t, schema, "$defs", "job", "properties")), []string{"name", "title", "description", "cron", "tz", "content", "file", "enabled"}},
	} {
		sort.Strings(tc.want)
		if !reflect.DeepEqual(tc.got, tc.want) {
			t.Errorf("%s: the schema has %v\nthe loader takes %v", tc.name, tc.got, tc.want)
		}
	}
	// The hook events with a description are the ones the runtime runs.
	events := sortedKeysOf(schemaAt(t, schema, "$defs", "hooksFile", "properties", "hooks", "properties"))
	if want := sortedKeysOf(boolsAsAny(supportedEvents)); !reflect.DeepEqual(events, want) {
		t.Errorf("hook events = %v, the runtime runs %v", events, want)
	}

	requireDescriptions(t, "manifest", schema)
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func boolsAsAny(m map[string]bool) map[string]any {
	out := make(map[string]any, len(m))
	for k := range m {
		out[k] = true
	}
	return out
}

// Every manifest kept in the repository fits the schema and names it, and the schema refuses
// what the loader refuses.
func TestManifestSchemaTakesTheRepositorysPlugins(t *testing.T) {
	raw, schema := readManifestSchema(t)
	root := filepath.Join("..", "..")
	var manifests []string
	for _, pattern := range []string{"plugins/*/" + NativeManifest, "internal/plugins/builtin/*/" + NativeManifest} {
		found, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(pattern)))
		if err != nil {
			t.Fatal(err)
		}
		manifests = append(manifests, found...)
	}
	if len(manifests) < 8 {
		t.Fatalf("found %d manifests: %v", len(manifests), manifests)
	}
	for _, path := range manifests {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if err := schema.Validate(doc); err != nil {
			t.Errorf("%s does not fit the schema: %v", path, err)
		}
		if doc["$schema"] != raw["$id"] {
			t.Errorf("%s: $schema = %v, want %v", path, doc["$schema"], raw["$id"])
		}
	}

	for name, manifest := range map[string]string{
		"a name with a space":                `{"name":"my plugin"}`,
		"an unknown config type":             `{"config":[{"key":"a","type":"password"}]}`,
		"a config key in capitals":           `{"config":[{"key":"API_KEY","type":"secret"}]}`,
		"a select without options":           `{"config":[{"key":"a","type":"select"}]}`,
		"a secret with a default":            `{"config":[{"key":"a","type":"secret","default":"x"}]}`,
		"an unknown capability":              `{"capabilities":["network"]}`,
		"an MCP server with nothing":         `{"mcp_servers":{"notes":{"description":"Notes."}}}`,
		"an sse MCP server":                  `{"mcp_servers":{"notes":{"type":"sse","url":"https://example.com/sse"}}}`,
		"an id that is not a domain":         `{"id":"Notes"}`,
		"a title of two lines' length":       `{"title":"` + strings.Repeat("n", 65) + `"}`,
		"a tool hook without a tool":         `{"hooks":{"hooks":{"Stop":[{"hooks":[{"type":"mcp_tool","server":"notes"}]}]}}}`,
		"a hook of an unknown type":          `{"hooks":{"hooks":{"Stop":[{"hooks":[{"type":"prompt","command":"x"}]}]}}}`,
		"a memory without a module":          `{"memory":{"audiences":["owner"]}}`,
		"a memory that is not a module":      `{"memory":{"entry":"memory.sh"}}`,
		"an unknown audience":                `{"memory":{"entry":"memory.js","audiences":["everyone"]}}`,
		"a job with two prompts":             `{"jobs":[{"name":"sweep","cron":"0 * * * *","content":"x","file":"sweep.md"}]}`,
		"a job without a prompt":             `{"jobs":[{"name":"sweep","cron":"0 * * * *"}]}`,
		"a channel without an entry":         `{"channel":{"id":"chat"}}`,
		"a page without an entry":            `{"canvas":{"start_expanded":true}}`,
		"native without v2":                  `{"canvas":{"entry":"Page.tsx","type":"native"}}`,
		"native HTML entry":                  `{"schema_version":2,"canvas":{"entry":"index.html","type":"native"}}`,
		"unknown schema version":             `{"schema_version":3}`,
		"a media origin as an object":        `{"canvas":{"entry":"index.html","media":[{"origin":"https://cdn.example.com"}]}}`,
		"a hook without a command":           `{"hooks":{"hooks":{"Stop":[{"hooks":[{"type":"command"}]}]}}}`,
		"a js hook without an entry":         `{"hooks":{"hooks":{"Stop":[{"hooks":[{"type":"js"}]}]}}}`,
		"a js hook that is not a module":     `{"hooks":{"hooks":{"Stop":[{"hooks":[{"type":"js","entry":"hook.sh"}]}]}}}`,
		"a tools block without an entry":     `{"tools":{"on_demand":true}}`,
		"a tools block that is not a module": `{"tools":{"entry":"tools.py"}}`,
		"a service without an entry":         `{"service":{}}`,
		"a service that is not a module":     `{"service":{"entry":"service.sh"}}`,
		"a reader without an entry":          `{"reader":{}}`,
		"a reader that is not a module":      `{"reader":{"entry":"reader.py"}}`,
		"a canvas action with command+entry": `{"canvas":{"entry":"index.html","actions":[{"name":"pin","command":"echo 1","entry":"pin.js"}]}}`,
		"a canvas action export sans entry":  `{"canvas":{"entry":"index.html","actions":[{"name":"pin","export":"onPin"}]}}`,
		"an svg logo":                        `{"logo":"logo.svg"}`,
		"an absolute logo path":              `{"logo":"/logo.png"}`,
		"a URL logo":                         `{"logo":"https://example.com/logo.png"}`,
		"an unknown canvas surface":          `{"canvas":{"entry":"index.html","surface":"modal"}}`,
		"a null canvas surface":              `{"canvas":{"entry":"index.html","surface":null}}`,
	} {
		var doc map[string]any
		if err := json.Unmarshal([]byte(manifest), &doc); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := schema.Validate(doc); err == nil {
			t.Errorf("the schema takes %s", name)
		}
	}
}

// The full example beside the schema uses every field of the manifest and every type of setting,
// fits the schema, and loads without a problem once the files it names are there.
func TestManifestExampleLoads(t *testing.T) {
	raw, schema := readManifestSchema(t)
	data, err := os.ReadFile(filepath.Join("..", "..", "assets", "schema", "morph-plugin.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(doc); err != nil {
		t.Errorf("the example does not fit the schema: %v", err)
	}
	if got, want := sortedKeysOf(doc), sortedKeysOf(schemaAt(t, raw, "properties")); !reflect.DeepEqual(got, want) {
		t.Errorf("the example has %v\nthe manifest's fields are %v", got, want)
	}

	root := t.TempDir()
	writeFile(t, filepath.Join(root, NativeManifest), string(data))
	files := map[string]string{
		"skills/take-notes/SKILL.md": "---\nname: take-notes\ndescription: Takes notes.\n---\nTake notes.\n",
		"agents/researcher.md":       "---\nname: researcher\ndescription: Looks things up.\n---\nLook things up.\n",
		"hooks/on-message.sh":        "exit 0\n",
		"hooks/on-hook.js":           "export function onHook(host, input) { return null; }\n",
		"canvas/index.html":          "<!doctype html><title>Notes</title>",
		"canvas/pin.sh":              "exit 0\n",
		"canvas/unpin.js":            "export function onAction(host, input) { return null; }\n",
		"jobs/weekly-review.md":      "Sum up the week's notes.\n",
		"channel.js":                 "export async function run(host) {}\nexport async function sendText(host, req) {}\n",
		"icon.svg":                   `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"/>`,
		"memory.js":                  "export function search(host, req) { return []; }\n",
		"tools.js":                   "export const tools = [{ name: \"find_note\", description: \"Finds a note.\" }];\nexport function execute(host, req) { return []; }\n",
		"service.js":                 "export async function run(host, signal) {}\n",
		"reader.js":                  "export function extractHTML(host, req) { return null; }\n",
	}
	for path, body := range files {
		writeFile(t, filepath.Join(root, filepath.FromSlash(path)), body)
	}
	var logoBuf bytes.Buffer
	if err := png.Encode(&logoBuf, image.NewNRGBA(image.Rect(0, 0, 256, 256))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "logo.png"), logoBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	report := Validate(root)
	if len(report.Problems) != 0 || len(report.Notes) != 0 {
		t.Fatalf("problems = %v, notes = %v", report.Problems, report.Notes)
	}
	p, err := Load(root, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "com.example.notes" || p.Title != "Notes" || p.Logo != "logo.png" || p.LogoMIME != "image/png" || len(p.LogoHash) != 16 || p.Canvas.Title != "Notes" || p.Channel.Title != "Notes" || len(p.Skipped) != 0 {
		t.Errorf("id = %q, title = %q, logo = %q (%s, %s), page = %q, channel = %q, skipped = %v", p.ID, p.Title, p.Logo, p.LogoMIME, p.LogoHash, p.Canvas.Title, p.Channel.Title, p.Skipped)
	}
	if tool := p.Hooks[EventPostToolUse][0].Handlers[0]; tool.MCPServer != "notes" || tool.MCPTool != "index_file" || !tool.Async {
		t.Errorf("tool hook = %+v", tool)
	}
	if len(p.Skills) != 1 || len(p.Hooks) != 2 || len(p.Agents) != 1 || len(p.MCPServers) != 1 || len(p.Jobs) != 1 ||
		p.Canvas == nil || p.Channel == nil || p.Memory == nil || p.Tools == nil || p.Service == nil || p.Reader == nil || len(p.Capabilities) != 2 || len(p.Env) != 1 {
		t.Errorf("the example loaded as %+v", p)
	}
	if login := p.Channel.Login; login == nil || login.Mode != ChannelLoginModeCode || login.AccountKey != "account" || login.SecretKey != "api_key" || login.Title == "" || login.Description == "" {
		t.Errorf("the example's channel login = %+v", login)
	}
	types := map[string]any{}
	for _, field := range p.Config {
		types[field.Type] = true
	}
	if got, want := sortedKeysOf(types), schemaEnum(t, raw, "$defs", "configField", "properties", "type"); !reflect.DeepEqual(got, want) {
		t.Errorf("the example's setting types = %v, want one of each of %v", got, want)
	}
}

// requireDescriptions fails for every field of a schema that does not say what it is for.
func requireDescriptions(t *testing.T, name string, schema map[string]any) {
	t.Helper()
	var undescribed func(path string, node any)
	undescribed = func(path string, node any) {
		obj, ok := node.(map[string]any)
		if !ok {
			return
		}
		if fields, ok := obj["properties"].(map[string]any); ok {
			for name, field := range fields {
				sub, _ := field.(map[string]any)
				if _, isRef := sub["$ref"]; !isRef && sub != nil && strings.TrimSpace(asString(sub["description"])) == "" {
					t.Errorf("%s.%s has no description", path, name)
				}
			}
		}
		for key, child := range obj {
			// Conditions repeat fields that are explained where they are declared.
			if key == "if" || key == "then" || key == "allOf" {
				continue
			}
			switch v := child.(type) {
			case map[string]any:
				if key == "properties" || key == "$defs" {
					for name, sub := range v {
						undescribed(path+"."+name, sub)
					}
				} else {
					undescribed(path+"."+key, v)
				}
			case []any:
				for _, sub := range v {
					undescribed(path+"."+key, sub)
				}
			}
		}
	}
	undescribed(name, schema)
}
