package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Runtime gives runs the plugins of one state folder. It reads them again when the index changes,
// or a linked plugin's folder does, and remembers, per conversation, what the SessionStart hooks
// added.
type Runtime struct {
	store *Store

	mu     sync.Mutex
	stamp  string
	loaded bool
	// linked are the sources of the enabled linked plugins, which are read in place and can change
	// without the index changing; linkedStamp is their state when they were read.
	linked      []string
	linkedStamp string
	plugins     []*Plugin
	sessions    map[string]*sessionState

	// mcp are the plugins' MCP servers the runtime holds, by lower-cased name (mcp.go).
	mcpMu       sync.Mutex
	mcp         map[string]*mcpLive
	mcpSweeping bool
	// mcpSweepEvery is how often the sweep looks, mcpSweepEvery when zero; tests shorten it.
	mcpSweepEvery time.Duration
}

type sessionState struct {
	mu      sync.Mutex
	started bool
	context []string
}

var (
	runtimesMu sync.Mutex
	runtimes   = map[string]*Runtime{}
)

// For is the runtime of the plugins under stateDir, one per process.
func For(stateDir string) *Runtime {
	runtimesMu.Lock()
	defer runtimesMu.Unlock()
	rt := runtimes[stateDir]
	if rt == nil {
		rt = &Runtime{store: NewStore(stateDir), sessions: map[string]*sessionState{}}
		runtimes[stateDir] = rt
	}
	return rt
}

// SessionID is the session_id hooks get for a conversation key: a UUID, as plugins expect.
func SessionID(key string) string {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("mistermorph:"+key)).String()
}

// sourcesStamp changes when one of paths is changed, made or removed.
func sourcesStamp(paths []string) string {
	var b strings.Builder
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			b.WriteString("-;")
			continue
		}
		fmt.Fprintf(&b, "%d/%d;", info.ModTime().UnixNano(), info.Size())
	}
	return b.String()
}

// current returns the enabled plugins, read again after the index changed or a linked plugin's
// folder did. Nothing is read again while both are as they were: the check is a stat per source.
func (rt *Runtime) current(log *slog.Logger) ([]*Plugin, string) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	stamp := rt.store.Stamp()
	if rt.loaded && stamp == rt.stamp && sourcesStamp(rt.linked) == rt.linkedStamp {
		return rt.plugins, stamp
	}
	rt.stamp, rt.loaded, rt.plugins, rt.linked = stamp, true, nil, nil
	defer func() { rt.linkedStamp = sourcesStamp(rt.linked) }()
	// A changed set of plugins starts every conversation's session again.
	rt.sessions = map[string]*sessionState{}
	records, err := rt.store.List()
	if err != nil {
		log.Warn("plugins_index_unreadable", "error", err.Error())
		return nil, stamp
	}
	for _, record := range records {
		if !record.Enabled {
			continue
		}
		plugin, err := rt.store.Load(record)
		if err != nil {
			log.Warn("plugin_load_failed", "plugin", record.Name, "error", err.Error())
			if record.Linked {
				// Mending the folder is a change too.
				rt.linked = append(rt.linked, baseSources(rt.store.Root(record))...)
			}
			continue
		}
		if record.Linked {
			rt.linked = append(rt.linked, plugin.sources...)
		}
		rt.plugins = append(rt.plugins, plugin)
	}
	return rt.plugins, stamp
}

func (rt *Runtime) session(key string) *sessionState {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	state := rt.sessions[key]
	if state == nil {
		if len(rt.sessions) >= 1024 {
			rt.sessions = map[string]*sessionState{}
		}
		state = &sessionState{}
		rt.sessions[key] = state
	}
	return state
}

// Run is the plugins as one run of a conversation uses them.
type Run struct {
	rt      *Runtime
	log     *slog.Logger
	session Session
	plugins []*Plugin
}

// Begin returns the plugins for an interactive chat run of the conversation key (with its
// workspace, if any), or nil when none is installed and enabled.
func (rt *Runtime) Begin(log *slog.Logger, key, projectDir string) *Run {
	return rt.BeginWithSource(log, key, projectDir, RunSourceChat)
}

// BeginWithSource returns the plugins for a run of the conversation key with the given run source
// ("chat", "cron", "poke", ...), or nil when none is installed and enabled. An empty runSource
// defaults to RunSourceChat.
func (rt *Runtime) BeginWithSource(log *slog.Logger, key, projectDir, runSource string) *Run {
	if rt == nil {
		return nil
	}
	if log == nil {
		log = slog.Default()
	}
	plugins, _ := rt.current(log)
	if len(plugins) == 0 {
		return nil
	}
	key = strings.TrimSpace(key)
	if key == "" {
		key = "run:" + uuid.NewString()
	}
	return &Run{
		rt:      rt,
		log:     log,
		plugins: plugins,
		session: Session{
			ID:         SessionID(key),
			Key:        key,
			ProjectDir: strings.TrimSpace(projectDir),
			RunSource:  normalizeRunSource(runSource),
			callMCP:    rt.callPluginMCP,
		},
	}
}

// SetAudience says who the run answers; its hooks get it as the "audience" object of their input.
// Call it before the run's first hook.
func (r *Run) SetAudience(a Audience) {
	if r == nil {
		return
	}
	a.Kind = strings.TrimSpace(a.Kind)
	a.ID = strings.TrimSpace(a.ID)
	a.Speaker = strings.TrimSpace(a.Speaker)
	r.session.Audience = a
}

// Enabled are the installed plugins that are switched on, as they read now. The plugins are the
// runtime's own: read them, do not change them.
func (rt *Runtime) Enabled(log *slog.Logger) []*Plugin {
	if rt == nil {
		return nil
	}
	if log == nil {
		log = slog.Default()
	}
	plugins, _ := rt.current(log)
	return plugins
}

// Skills are the plugins' skills, for the prompt's skill list.
func (r *Run) Skills() []Skill {
	var out []Skill
	for _, p := range r.plugins {
		out = append(out, p.Skills...)
	}
	return out
}

func toolEnv(plugins []*Plugin, stateDir, key, runSource string) map[string]string {
	env := map[string]string{}
	for _, p := range plugins {
		for name, value := range p.ownEnv() {
			env[name] = value
		}
	}
	if key != "" {
		env[EnvSession] = key
	}
	if stateDir != "" {
		env[EnvStateDir] = stateDir
	}
	if bin := selfPath(); bin != "" {
		env[EnvBin] = bin
	}
	env[EnvRunSource] = normalizeRunSource(runSource)
	return env
}

// ToolEnv is what the shell tools add to a command's environment for a run recorded under key
// that does not run plugin hooks: the conversation's key, the state folder, the default run source
// ("chat"), and the enabled plugins' own env.
func (rt *Runtime) ToolEnv(log *slog.Logger, key string) map[string]string {
	return rt.ToolEnvWithSource(log, key, RunSourceChat)
}

// ToolEnvWithSource is like ToolEnv with an explicit run source (such as "heartbeat"). An empty
// runSource defaults to RunSourceChat.
func (rt *Runtime) ToolEnvWithSource(log *slog.Logger, key, runSource string) map[string]string {
	if rt == nil {
		return nil
	}
	if log == nil {
		log = slog.Default()
	}
	key = strings.TrimSpace(key)
	plugins, _ := rt.current(log)
	if len(plugins) == 0 && key == "" {
		return nil
	}
	return toolEnv(plugins, rt.store.stateDir, key, runSource)
}

// Env is what the shell tools add to a command's environment in this run.
func (r *Run) Env() map[string]string {
	return toolEnv(r.plugins, r.rt.store.stateDir, r.session.Key, r.session.RunSource)
}

func sessionStartSource(runSource string) string {
	src := normalizeRunSource(runSource)
	if src == RunSourceChat {
		return "startup"
	}
	return src
}

// PromptBlock is the system prompt's part about plugins: how to read them here, and what their
// SessionStart hooks added. The hooks run once per conversation in this process; later runs get
// the same text.
func (r *Run) PromptBlock(ctx context.Context) string {
	state := r.rt.session(r.session.Key)
	state.mu.Lock()
	if !state.started {
		source := sessionStartSource(r.session.RunSource)
		var added []string
		for _, p := range r.plugins {
			out := p.run(ctx, r.log, EventSessionStart, r.session, []string{source}, map[string]any{"source": source})
			added = append(added, out.Context...)
		}
		// A run canceled meanwhile leaves the session to be started by the next one.
		if ctx.Err() == nil {
			state.started, state.context = true, added
		}
	}
	notes := append([]string(nil), state.context...)
	state.mu.Unlock()
	return renderPluginsPromptBlock(r.plugins, notes, true)
}

// SkillsPrompt returns the skills of all enabled plugins and the prompt block that explains how
// to read `<plugin>:<skill>` entries and where each plugin's folder lives, without running any
// session or turn hooks (used by background awareness and scheduled runs).
func (rt *Runtime) SkillsPrompt(log *slog.Logger) ([]Skill, string) {
	if rt == nil {
		return nil, ""
	}
	if log == nil {
		log = slog.Default()
	}
	enabled, _ := rt.current(log)
	var skills []Skill
	var withSkills []*Plugin
	for _, p := range enabled {
		if len(p.Skills) == 0 {
			continue
		}
		skills = append(skills, p.Skills...)
		withSkills = append(withSkills, p)
	}
	if len(skills) == 0 {
		return nil, ""
	}
	return skills, renderPluginsPromptBlock(withSkills, nil, false)
}

func renderPluginsPromptBlock(plugins []*Plugin, notes []string, includeHookNotesIntro bool) string {
	var b strings.Builder
	b.WriteString("## Plugins\n")
	if includeHookNotesIntro {
		b.WriteString("Installed plugins add the skills named `<plugin>:<skill>` under Available Skills, and the notes below.\n")
	} else {
		b.WriteString("Installed plugins add the skills named `<plugin>:<skill>` under Available Skills.\n")
	}
	b.WriteString("- To load or invoke a plugin's skill (including when referenced as `$<plugin>:<skill>`), read that skill's `file_path` with `read_file` and follow it. Files a skill mentions are relative to its own folder.\n")
	// A plugin with a manifest for this runtime brings its own tool names.
	for _, p := range plugins {
		if !p.Native {
			b.WriteString("- Plugins written for Claude Code name its tools: `Skill` is the step above, `Bash` is `bash`, `Read` is `read_file`, `Write` and `Edit` are `write_file`, `WebFetch` is `url_fetch`, `WebSearch` is `web_search`, `Task`/`Agent` (a subagent) is `spawn`. A tool you do not have: do that step yourself, do not invent a call.\n")
			break
		}
	}
	b.WriteString("- A command whose program must stay up after your reply (a plugin's local server, a watcher, a page it opens) needs `keep_running: true` on the `bash` call; without it the program is stopped when the task ends.\n")
	for _, p := range plugins {
		fmt.Fprintf(&b, "- Plugin `%s`: its folder is `%s`.\n", p.Name, p.Root)
	}
	for _, text := range notes {
		b.WriteString("\n")
		b.WriteString(text)
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// PromptContext runs the UserPromptSubmit hooks for the task a run starts with and returns the
// notes they add. A hook that blocks the prompt cannot stop the run here: its reason is a note.
func (r *Run) PromptContext(ctx context.Context, prompt string) []string {
	return r.promptContext(ctx, map[string]any{"prompt": prompt})
}

// SteerPromptContext is PromptContext for a message sent while the run works: the hooks' input
// says so with "steer": true, and the notes go to the short run that replies to that message.
func (r *Run) SteerPromptContext(ctx context.Context, prompt string) []string {
	return r.promptContext(ctx, map[string]any{"prompt": prompt, "steer": true})
}

func (r *Run) promptContext(ctx context.Context, payload map[string]any) []string {
	var notes []string
	for _, p := range r.plugins {
		out := p.run(ctx, r.log, EventUserPromptSubmit, r.session, nil, payload)
		for _, text := range out.Context {
			notes = append(notes, fmt.Sprintf("[[ Plugin %s ]]\n%s", p.Name, text))
		}
		if out.Block {
			notes = append(notes, fmt.Sprintf("[[ Plugin %s ]]\nA hook objected to this message: %s", p.Name, out.Reason))
		}
	}
	return notes
}

// claudeToolNames are the names plugins know the tools here by.
var claudeToolNames = map[string]string{
	"bash":       "Bash",
	"powershell": "PowerShell",
	"read_file":  "Read",
	"write_file": "Write",
	"url_fetch":  "WebFetch",
	"web_search": "WebSearch",
	"spawn":      "Task",
}

// Subagent names the subagent a tool call is made by, for the tool hooks: a run's hooks also run
// around the calls of the subagents it starts.
type Subagent struct {
	// ID tells the subagent's run from every other (agent_id in the hook's input).
	ID string
	// Type is the role the subagent took, "" without one (agent_type).
	Type string
}

type subagentKey struct{}

// WithSubagent marks ctx as a subagent's: the tool hooks run under it say so in their input.
func WithSubagent(ctx context.Context, sub Subagent) context.Context {
	return context.WithValue(ctx, subagentKey{}, sub)
}

// addSubagent says in a tool hook's input which subagent makes the call, when one does.
func addSubagent(ctx context.Context, input map[string]any) {
	if sub, ok := ctx.Value(subagentKey{}).(Subagent); ok {
		input["agent_id"] = sub.ID
		if sub.Type != "" {
			input["agent_type"] = sub.Type
		}
	}
}

// ToolInputMapper projects canonical tool parameters to hook-facing aliases and canonicalizes
// PreToolUse updatedInput objects back to the tool's own parameter names.
type ToolInputMapper struct {
	ToHookInput  func(canonical map[string]any) map[string]any
	Canonicalize func(updated map[string]any) (map[string]any, error)
}

// PreToolResult is the outcome of running all plugins' PreToolUse hooks for one tool call.
type PreToolResult struct {
	Refusal   string
	Updated   bool
	Params    map[string]any
	UpdatedBy []string
}

func clonePluginMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	if len(in) == 0 {
		return map[string]any{}
	}
	if raw, err := json.Marshal(in); err == nil {
		var out map[string]any
		if json.Unmarshal(raw, &out) == nil && out != nil {
			return out
		}
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func pluginValuesEqual(a, b any) bool {
	ra, errA := json.Marshal(a)
	rb, errB := json.Marshal(b)
	if errA == nil && errB == nil {
		return bytes.Equal(ra, rb)
	}
	return reflect.DeepEqual(a, b)
}

func defaultToHookInput(name string, params map[string]any) map[string]any {
	input := make(map[string]any, len(params)+2)
	for k, v := range params {
		input[k] = v
	}
	// Plugins look for the file a tool touches under file_path.
	if path, ok := input["path"].(string); ok && input["file_path"] == nil {
		input["file_path"] = path
	}
	// Plugins look for a shell tool's command under command.
	if name == "bash" || name == "powershell" {
		if _, exists := input["command"]; !exists {
			if cmd, ok := input["cmd"].(string); ok {
				input["command"] = cmd
			}
		}
	}
	return input
}

func defaultCanonicalize(name string, updated map[string]any) (map[string]any, error) {
	if updated == nil {
		return nil, fmt.Errorf("updatedInput must be a JSON object")
	}
	out := clonePluginMap(updated)
	applyPair := func(alias, canonical string) error {
		aliasVal, hasAlias := out[alias]
		if !hasAlias {
			return nil
		}
		if canonicalVal, hasCanonical := out[canonical]; hasCanonical {
			if !pluginValuesEqual(canonicalVal, aliasVal) {
				return fmt.Errorf("conflicting alias parameters %q and %q", alias, canonical)
			}
			delete(out, alias)
			return nil
		}
		out[canonical] = aliasVal
		delete(out, alias)
		return nil
	}
	switch name {
	case "read_file", "write_file":
		if err := applyPair("file_path", "path"); err != nil {
			return nil, err
		}
	case "bash", "powershell":
		if err := applyPair("command", "cmd"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func toolNames(name string) (string, []string) {
	claude := claudeToolNames[name]
	if claude == "" {
		claude = name
	}
	return claude, []string{claude, name}
}

func toolPayload(name, id string, params map[string]any, mappers ...func(map[string]any) map[string]any) (map[string]any, []string) {
	claude, match := toolNames(name)
	var input map[string]any
	if len(mappers) > 0 && mappers[0] != nil {
		input = mappers[0](params)
	} else {
		input = defaultToHookInput(name, params)
	}
	payload := map[string]any{"tool_name": claude, "tool_input": input}
	if id != "" {
		payload["tool_use_id"] = id
	}
	return payload, match
}

// BeforeTool runs the PreToolUse hooks and returns any refusal text. Under a context WithSubagent
// marked, the call is a subagent's.
func (r *Run) BeforeTool(ctx context.Context, name, id string, params map[string]any) string {
	return r.BeforeToolInput(ctx, name, id, params, ToolInputMapper{}).Refusal
}

// BeforeToolInput runs the PreToolUse hooks sequentially across plugins and handlers. Each hook
// receives the current canonical input projected through mapper.ToHookInput. Any block wins; an
// invalid updatedInput or alias conflict stops and refuses the call naming the responsible plugin.
func (r *Run) BeforeToolInput(ctx context.Context, name, id string, params map[string]any, mapper ToolInputMapper) PreToolResult {
	claude, match := toolNames(name)
	toHookInput := mapper.ToHookInput
	if toHookInput == nil {
		toHookInput = func(p map[string]any) map[string]any { return defaultToHookInput(name, p) }
	}
	canonicalize := mapper.Canonicalize
	if canonicalize == nil {
		canonicalize = func(p map[string]any) (map[string]any, error) { return defaultCanonicalize(name, p) }
	}

	current := clonePluginMap(params)
	updated := false
	var updatedBy []string

	for _, p := range r.plugins {
		next, pluginUpdated, refusal := p.runPreTool(ctx, r.log, r.session, name, claude, id, match, current, toHookInput, canonicalize)
		if refusal != "" {
			return PreToolResult{Refusal: refusal}
		}
		if pluginUpdated {
			current = next
			updated = true
			if len(updatedBy) == 0 || updatedBy[len(updatedBy)-1] != p.Name {
				updatedBy = append(updatedBy, p.Name)
			}
		}
	}
	if !updated {
		return PreToolResult{}
	}
	return PreToolResult{
		Updated:   true,
		Params:    current,
		UpdatedBy: updatedBy,
	}
}

// AfterTool runs the PostToolUse hooks (PostToolUseFailure for a failed call) and returns what
// they add to the tool's output for the model; "" for nothing.
func (r *Run) AfterTool(ctx context.Context, name, id string, params map[string]any, observation string, toolErr error) string {
	return r.AfterToolInput(ctx, name, id, params, ToolInputMapper{}, observation, toolErr)
}

// AfterToolInput runs the PostToolUse / PostToolUseFailure hooks with the final canonical tool
// parameters projected through mapper.ToHookInput.
func (r *Run) AfterToolInput(ctx context.Context, name, id string, params map[string]any, mapper ToolInputMapper, observation string, toolErr error) string {
	payload, match := toolPayload(name, id, params, mapper.ToHookInput)
	addSubagent(ctx, payload)
	event := EventPostToolUse
	if toolErr != nil {
		event = EventPostToolUseFailure
		payload["error"] = toolErr.Error()
	} else {
		payload["tool_response"] = clip(observation, 20000)
	}
	var notes []string
	for _, p := range r.plugins {
		out := p.run(ctx, r.log, event, r.session, match, payload)
		for _, text := range out.Context {
			notes = append(notes, fmt.Sprintf("[[ Plugin %s ]]\n%s", p.Name, text))
		}
		if out.Block {
			notes = append(notes, fmt.Sprintf("[[ Plugin %s ]]\n%s", p.Name, out.Reason))
		}
	}
	return strings.Join(notes, "\n\n")
}

// maxTurnEndText bounds each text of a TurnEnd hook's input: enough for any reply a person reads,
// and a bound on what a hook is handed on standard input.
const maxTurnEndText = 200000

// Steer is a message sent while a run worked, and the reply it got.
type Steer struct {
	Prompt string
	Reply  string
}

// TurnEnd runs the TurnEnd hooks after a run's reply is final: every Stop round is over, so
// lastMessage is what the person got. prompt is the message the run answered and steers the
// messages sent while it worked. Nothing the hooks print is read. Call it in the background, under
// a context that outlives the run.
func (r *Run) TurnEnd(ctx context.Context, prompt string, steers []Steer, lastMessage string) {
	if r == nil {
		return
	}
	sent := make([]map[string]any, 0, len(steers))
	for _, steer := range steers {
		sent = append(sent, map[string]any{"prompt": clip(steer.Prompt, maxTurnEndText), "reply": clip(steer.Reply, maxTurnEndText)})
	}
	payload := map[string]any{
		"prompt":                 clip(prompt, maxTurnEndText),
		"steers":                 sent,
		"last_assistant_message": clip(lastMessage, maxTurnEndText),
	}
	for _, p := range r.plugins {
		if len(p.Hooks[EventTurnEnd]) > 0 {
			p.run(ctx, r.log, EventTurnEnd, r.session, nil, payload)
		}
	}
}

// HasTurnEnd reports whether any plugin of the run listens to TurnEnd.
func (r *Run) HasTurnEnd() bool {
	if r == nil {
		return false
	}
	for _, p := range r.plugins {
		if len(p.Hooks[EventTurnEnd]) > 0 {
			return true
		}
	}
	return false
}

// Stop runs the Stop hooks as a run is about to end with lastMessage. A non-empty result asks
// the run to go on: it is given to the model as the reason. active says a stop hook already kept
// this run going.
func (r *Run) Stop(ctx context.Context, lastMessage string, active bool) string {
	payload := map[string]any{"stop_hook_active": active, "last_assistant_message": clip(lastMessage, 20000)}
	var reasons []string
	for _, p := range r.plugins {
		if out := p.run(ctx, r.log, EventStop, r.session, nil, payload); out.Block {
			reasons = append(reasons, fmt.Sprintf("[[ Plugin %s ]]\n%s", p.Name, out.Reason))
		}
	}
	return strings.Join(reasons, "\n\n")
}
