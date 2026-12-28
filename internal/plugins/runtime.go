package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/quailyquaily/mistermorph/guard"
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
	mu            sync.Mutex
	started       bool
	context       []string
	disabledTools []string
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

// SetSessionID overrides the session_id hooks receive in their JSON input while keeping the
// conversation key used for MISTERMORPH_SESSION_ID. Call it before the run's first hook.
func (r *Run) SetSessionID(id string) {
	if r == nil {
		return
	}
	if id = strings.TrimSpace(id); id != "" {
		r.session.ID = id
	}
}

// RunSource returns the run's normalized source ("chat", "cron", "poke", ...).
func (r *Run) RunSource() string {
	if r == nil {
		return RunSourceChat
	}
	return normalizeRunSource(r.session.RunSource)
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
// the same text and disabledTools set.
func (r *Run) PromptBlock(ctx context.Context) string {
	state := r.rt.session(r.session.Key)
	state.mu.Lock()
	var disabled []string
	if !state.started {
		source := sessionStartSource(r.session.RunSource)
		var added []string
		var rawDisabled []string
		for _, p := range r.plugins {
			out := p.run(ctx, r.log, EventSessionStart, r.session, []string{source}, map[string]any{"source": source})
			added = append(added, out.Context...)
			rawDisabled = append(rawDisabled, out.DisabledTools...)
		}
		disabled = NormalizeDisabledTools(rawDisabled)
		// A run canceled meanwhile leaves the session to be started by the next one.
		if ctx.Err() == nil {
			state.started = true
			state.context = added
			state.disabledTools = disabled
		}
	} else {
		disabled = append([]string(nil), state.disabledTools...)
	}
	notes := append([]string(nil), state.context...)
	state.mu.Unlock()
	return renderPluginsPromptBlock(r.plugins, notes, true, disabled)
}

// DisabledTools returns the union of canonicalized tool names disabled by SessionStart hooks for
// this conversation (populated once PromptBlock has run).
func (r *Run) DisabledTools() []string {
	if r == nil || r.rt == nil {
		return nil
	}
	state := r.rt.session(r.session.Key)
	state.mu.Lock()
	defer state.mu.Unlock()
	return append([]string(nil), state.disabledTools...)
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
	return skills, renderPluginsPromptBlock(withSkills, nil, false, nil)
}

func renderPluginsPromptBlock(plugins []*Plugin, notes []string, includeHookNotesIntro bool, disabledTools []string) string {
	disabled := make(map[string]bool, len(disabledTools))
	for _, name := range disabledTools {
		if name = strings.TrimSpace(name); name != "" {
			disabled[name] = true
		}
	}
	var b strings.Builder
	b.WriteString("## Plugins\n")
	if includeHookNotesIntro {
		b.WriteString("Installed plugins add the skills named `<plugin>:<skill>` under Available Skills, and the notes below.\n")
	} else {
		b.WriteString("Installed plugins add the skills named `<plugin>:<skill>` under Available Skills.\n")
	}
	if !disabled["read_file"] {
		b.WriteString("- To load or invoke a plugin's skill (including when referenced as `$<plugin>:<skill>`), read that skill's `file_path` with `read_file` and follow it. Files a skill mentions are relative to its own folder.\n")
	} else {
		b.WriteString("- Files a plugin's skill mentions are relative to its own folder.\n")
	}
	// A plugin with a manifest for this runtime brings its own tool names.
	for _, p := range plugins {
		if !p.Native {
			if len(disabled) == 0 {
				b.WriteString("- Plugins written for Claude Code name its tools: `Skill` is the step above, `Bash` is `bash`, `Read` is `read_file`, `Write` and `Edit` are `write_file`, `WebFetch` is `url_fetch`, `WebSearch` is `web_search`, `Task`/`Agent` (a subagent) is `spawn`. A tool you do not have: do that step yourself, do not invent a call.\n")
			} else {
				var mappings []string
				if !disabled["read_file"] {
					mappings = append(mappings, "`Skill` is the step above")
				}
				if !disabled["bash"] {
					mappings = append(mappings, "`Bash` is `bash`")
				}
				if !disabled["read_file"] {
					mappings = append(mappings, "`Read` is `read_file`")
				}
				if !disabled["write_file"] {
					mappings = append(mappings, "`Write` and `Edit` are `write_file`")
				}
				if !disabled["url_fetch"] {
					mappings = append(mappings, "`WebFetch` is `url_fetch`")
				}
				if !disabled["web_search"] {
					mappings = append(mappings, "`WebSearch` is `web_search`")
				}
				if !disabled["spawn"] {
					mappings = append(mappings, "`Task`/`Agent` (a subagent) is `spawn`")
				}
				if len(mappings) > 0 {
					fmt.Fprintf(&b, "- Plugins written for Claude Code name its tools: %s. A tool you do not have: do that step yourself, do not invent a call.\n", strings.Join(mappings, ", "))
				} else {
					b.WriteString("- Plugins written for Claude Code may name tools you do not have: do that step yourself, do not invent a call.\n")
				}
			}
			break
		}
	}
	if !disabled["bash"] {
		b.WriteString("- A command whose program must stay up after your reply (a plugin's local server, a watcher, a page it opens) needs `keep_running: true` on the `bash` call; without it the program is stopped when the task ends.\n")
	}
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
const (
	maxTurnEndText            = 200000
	maxTurnEndAskSummaryRunes = 600
	maxTurnEndErrorRunes      = 2000
	maxSubagentTaskRunes      = 20000

	TurnOutcomeDone      = "done"
	TurnOutcomeWaiting   = "waiting"
	TurnOutcomeError     = "error"
	TurnOutcomeCancelled = "cancelled"

	TurnEngineMorph = "morph"
	TurnEngineCoder = "coder"

	TurnWaitingApproval = "approval"
	TurnWaitingQuestion = "question"
)

var defaultHookPayloadRedactor = guard.NewRedactor(guard.RedactionConfig{})

// Steer is a message sent while a run worked, and the reply it got.
type Steer struct {
	Prompt string
	Reply  string
}

// Usage reports token counts and USD cost for TurnEnd and SubagentEnd hook payloads.
type Usage struct {
	InputTokens  int64
	OutputTokens int64
	TotalTokens  int64
	CostUSD      float64
}

func (u *Usage) payload() map[string]any {
	if u == nil {
		return nil
	}
	in := max(int64(0), u.InputTokens)
	out := max(int64(0), u.OutputTokens)
	tot := max(int64(0), u.TotalTokens)
	if tot == 0 {
		tot = in + out
	}
	cost := u.CostUSD
	if cost < 0 {
		cost = 0
	}
	return map[string]any{
		"input_tokens":  in,
		"output_tokens": out,
		"total_tokens":  tot,
		"cost_usd":      cost,
	}
}

// TurnEndEvent describes how a turn ended or paused for TurnEnd hooks.
type TurnEndEvent struct {
	Outcome     string
	RunSource   string
	Engine      string
	Coder       string
	WaitingKind string
	AskSummary  string
	Error       string
	Usage       *Usage
}

func turnEndRunSource(raw, fallback string) string {
	src := strings.ToLower(strings.TrimSpace(raw))
	if src == "" {
		src = strings.ToLower(strings.TrimSpace(fallback))
	}
	switch src {
	case RunSourceCron:
		return RunSourceCron
	case RunSourcePoke:
		return RunSourcePoke
	default:
		return RunSourceChat
	}
}

func normalizeTurnOutcome(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case TurnOutcomeWaiting:
		return TurnOutcomeWaiting
	case TurnOutcomeError:
		return TurnOutcomeError
	case TurnOutcomeCancelled, "canceled":
		return TurnOutcomeCancelled
	default:
		return TurnOutcomeDone
	}
}

func normalizeSubagentOutcome(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case TurnOutcomeError, "failed":
		return TurnOutcomeError
	case TurnOutcomeCancelled, "canceled":
		return TurnOutcomeCancelled
	default:
		return TurnOutcomeDone
	}
}

func clipAtMostRunes(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	if limit == 1 {
		return "…"
	}
	return strings.TrimSpace(string(runes[:limit-1])) + "…"
}

const (
	maxHookRedactDepth        = 4
	maxHookJSONContainerDepth = 16
)

var (
	hookQuerySensitiveKVRe = regexp.MustCompile(`([?&])([A-Za-z0-9_.-]{1,48})=([^&#\s"'\\,;)\]}]+)`)
	hookBearerRe           = regexp.MustCompile(`(?i)\b(bearer)(\s+)(\[redacted\][^\s"'\\,;)\]}\x60<>]+|[^\s"'\\,;)\[\]{}\x60<>]{8,})`)
	hookAuthHeaderSchemeRe = regexp.MustCompile(`(?i)\b(authorization)(\s*:\s*)(bearer|basic|token|api-key|apikey|digest)(\s+)(\[redacted\][^\s"'\\,;)\]}\x60<>]+|[^\s"'\\,;)\[\]{}\x60<>]{4,})`)
)

func isHookKeyChar(c byte) bool {
	return (c >= 'A' && c <= 'Z') ||
		(c >= 'a' && c <= 'z') ||
		(c >= '0' && c <= '9') ||
		c == '_' || c == '.' || c == '-'
}

func isHookSensitiveKey(key string) bool {
	if guard.IsSensitiveKey(key) {
		return true
	}
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return false
	}
	if strings.HasPrefix(k, "mister_morph_") {
		return true
	}
	n := strings.ReplaceAll(strings.ReplaceAll(k, "-", ""), "_", "")
	return strings.Contains(n, "cookie") ||
		strings.Contains(n, "passwd") ||
		strings.Contains(n, "privatekey") ||
		strings.Contains(n, "accesskey") ||
		strings.Contains(n, "credential")
}

func isHookPlaceholderOrSafeValue(key, val string) bool {
	v := strings.TrimSpace(val)
	if v == "" || v == "..." || strings.HasPrefix(v, "${") {
		return true
	}
	if strings.HasPrefix(v, "<") && strings.HasSuffix(v, ">") {
		return true
	}
	lower := strings.ToLower(v)
	switch lower {
	case "[redacted]", "[redacted_jwt]", "[redacted_env]",
		"bearer [redacted]", "basic [redacted]", "token [redacted]",
		"api-key [redacted]", "apikey [redacted]", "digest [redacted]",
		"redacted", "null", "none", "true", "false", "changeme":
		return true
	}
	upper := strings.ToUpper(v)
	if strings.HasPrefix(upper, "YOUR_") || strings.HasPrefix(upper, "REPLACE_") {
		return true
	}
	lowerKey := strings.ToLower(strings.TrimSpace(key))
	if strings.HasSuffix(lowerKey, "_tokens") || lowerKey == "tokens" {
		allDigits := true
		for _, r := range v {
			if r < '0' || r > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			return true
		}
	}
	return false
}

func marshalJSONStringNoHTML(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		b, _ := json.Marshal(s)
		return string(b)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

type hookSpanEdit struct {
	start int
	end   int
	repl  string
}

func backslashRunBefore(s string, pos int) int {
	n := 0
	for pos > 0 && s[pos-1] == '\\' {
		n++
		pos--
	}
	return n
}

func skipHookJSONWS(s string, p int) int {
	for p < len(s) {
		switch s[p] {
		case ' ', '\t', '\r', '\n':
			p++
		default:
			return p
		}
	}
	return p
}

func scanHookJSONStringLiteral(s string, pos int) (int, string, bool) {
	if pos >= len(s) || s[pos] != '"' {
		return 0, "", false
	}
	p := pos + 1
	for p < len(s) {
		c := s[p]
		if c < 0x20 {
			return 0, "", false
		}
		if c == '"' {
			var val string
			if err := json.Unmarshal([]byte(s[pos:p+1]), &val); err != nil {
				return 0, "", false
			}
			return p + 1, val, true
		}
		if c == '\\' {
			if p+1 >= len(s) {
				return 0, "", false
			}
			p += 2
			continue
		}
		p++
	}
	return 0, "", false
}

func scanHookJSONNumber(s string, p int) int {
	start := p
	if p < len(s) && s[p] == '-' {
		p++
	}
	if p >= len(s) {
		return start
	}
	if s[p] == '0' {
		p++
	} else if s[p] >= '1' && s[p] <= '9' {
		for p < len(s) && s[p] >= '0' && s[p] <= '9' {
			p++
		}
	} else {
		return start
	}
	if p < len(s) && s[p] == '.' {
		p++
		if p >= len(s) || s[p] < '0' || s[p] > '9' {
			return start
		}
		for p < len(s) && s[p] >= '0' && s[p] <= '9' {
			p++
		}
	}
	if p < len(s) && (s[p] == 'e' || s[p] == 'E') {
		p++
		if p < len(s) && (s[p] == '+' || s[p] == '-') {
			p++
		}
		if p >= len(s) || s[p] < '0' || s[p] > '9' {
			return start
		}
		for p < len(s) && s[p] >= '0' && s[p] <= '9' {
			p++
		}
	}
	return p
}

func parseHookJSONContainer(s string, pos int, inheritedKey string, redactDepth int, nest int) (int, []hookSpanEdit, bool) {
	if nest > maxHookJSONContainerDepth || pos >= len(s) {
		return 0, nil, false
	}
	var edits []hookSpanEdit
	switch s[pos] {
	case '{':
		p := skipHookJSONWS(s, pos+1)
		if p < len(s) && s[p] == '}' {
			return p + 1, nil, true
		}
		for {
			if p >= len(s) || s[p] != '"' {
				return 0, nil, false
			}
			keyEnd, keyName, ok := scanHookJSONStringLiteral(s, p)
			if !ok {
				return 0, nil, false
			}
			p = skipHookJSONWS(s, keyEnd)
			if p >= len(s) || s[p] != ':' {
				return 0, nil, false
			}
			p = skipHookJSONWS(s, p+1)
			valEnd, valEdits, ok := parseHookJSONValue(s, p, keyName, redactDepth, nest)
			if !ok {
				return 0, nil, false
			}
			edits = append(edits, valEdits...)
			p = skipHookJSONWS(s, valEnd)
			if p < len(s) && s[p] == ',' {
				p = skipHookJSONWS(s, p+1)
				continue
			}
			if p < len(s) && s[p] == '}' {
				return p + 1, edits, true
			}
			return 0, nil, false
		}
	case '[':
		elemKey := ""
		if inheritedKey != "" && isHookSensitiveKey(inheritedKey) {
			elemKey = inheritedKey
		}
		p := skipHookJSONWS(s, pos+1)
		if p < len(s) && s[p] == ']' {
			return p + 1, nil, true
		}
		for {
			valEnd, valEdits, ok := parseHookJSONValue(s, p, elemKey, redactDepth, nest)
			if !ok {
				return 0, nil, false
			}
			edits = append(edits, valEdits...)
			p = skipHookJSONWS(s, valEnd)
			if p < len(s) && s[p] == ',' {
				p = skipHookJSONWS(s, p+1)
				continue
			}
			if p < len(s) && s[p] == ']' {
				return p + 1, edits, true
			}
			return 0, nil, false
		}
	default:
		return 0, nil, false
	}
}

func parseHookJSONValue(s string, p int, keyName string, redactDepth int, nest int) (int, []hookSpanEdit, bool) {
	if p >= len(s) {
		return 0, nil, false
	}
	switch s[p] {
	case '"':
		valEnd, strVal, ok := scanHookJSONStringLiteral(s, p)
		if !ok {
			return 0, nil, false
		}
		inner := redactHookSensitiveKVDepth(strVal, redactDepth+1)
		if keyName != "" && isHookSensitiveKey(keyName) {
			if !isHookPlaceholderOrSafeValue(keyName, inner) {
				return valEnd, []hookSpanEdit{{start: p, end: valEnd, repl: `"[redacted]"`}}, true
			}
			if inner != strVal {
				return valEnd, []hookSpanEdit{{start: p, end: valEnd, repl: marshalJSONStringNoHTML(inner)}}, true
			}
			return valEnd, nil, true
		}
		if inner != strVal {
			return valEnd, []hookSpanEdit{{start: p, end: valEnd, repl: marshalJSONStringNoHTML(inner)}}, true
		}
		return valEnd, nil, true
	case '{', '[':
		return parseHookJSONContainer(s, p, keyName, redactDepth, nest+1)
	case 't':
		if strings.HasPrefix(s[p:], "true") {
			return p + 4, nil, true
		}
		return 0, nil, false
	case 'f':
		if strings.HasPrefix(s[p:], "false") {
			return p + 5, nil, true
		}
		return 0, nil, false
	case 'n':
		if strings.HasPrefix(s[p:], "null") {
			return p + 4, nil, true
		}
		return 0, nil, false
	default:
		numEnd := scanHookJSONNumber(s, p)
		if numEnd == p {
			return 0, nil, false
		}
		return numEnd, nil, true
	}
}

func redactHookJSONContainers(s string, depth int) string {
	if depth >= maxHookRedactDepth {
		return s
	}
	var allEdits []hookSpanEdit
	for i := 0; i < len(s); {
		if (s[i] == '{' || s[i] == '[') && backslashRunBefore(s, i) == 0 {
			if end, edits, ok := parseHookJSONContainer(s, i, "", depth, 0); ok {
				allEdits = append(allEdits, edits...)
				i = end
				continue
			}
		}
		i++
	}
	if len(allEdits) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	prev := 0
	for _, ed := range allEdits {
		b.WriteString(s[prev:ed.start])
		b.WriteString(ed.repl)
		prev = ed.end
	}
	b.WriteString(s[prev:])
	return b.String()
}

// scanHookQuotedValue scans a quoted or backslash-escaped-quoted string starting at openPos
// (e.g. "...", '...', \"...\", \'...\', \\\"...\\\"). Quotes of the opposite kind (' inside ", or
// " inside ') and more-deeply-escaped inner quotes (e.g. \\\" inside \"...\") are consumed as part
// of the value rather than terminating it.
func scanHookQuotedValue(s string, openPos int) (innerVal string, closeEnd int, openDelim string, closeDelim string, vEsc int, ok bool) {
	qPos := openPos
	for qPos < len(s) && s[qPos] == '\\' {
		qPos++
	}
	vEsc = qPos - openPos
	if qPos >= len(s) || (s[qPos] != '"' && s[qPos] != '\'') {
		return "", 0, "", "", 0, false
	}
	vQuote := s[qPos]
	openDelim = s[openPos : qPos+1]
	contentStart := qPos + 1
	p := contentStart
	for p < len(s) {
		c := s[p]
		if c == '\r' || c == '\n' {
			return "", 0, "", "", 0, false
		}
		if vEsc == 0 {
			if c == '\\' {
				if p+1 >= len(s) || s[p+1] == '\r' || s[p+1] == '\n' {
					return "", 0, "", "", 0, false
				}
				p += 2
				continue
			}
			if c == vQuote {
				return s[contentStart:p], p + 1, openDelim, string(vQuote), 0, true
			}
			p++
			continue
		}
		// vEsc > 0: opening quote was escaped by vEsc backslashes (e.g. \" or \\\").
		if c == '\\' {
			runStart := p
			for p < len(s) && s[p] == '\\' {
				p++
			}
			bCount := p - runStart
			if p >= len(s) {
				return "", 0, "", "", 0, false
			}
			ch := s[p]
			if ch == vQuote {
				if bCount < vEsc {
					// Outer, less-escaped quote boundary reached first.
					return "", 0, "", "", 0, false
				}
				if bCount == vEsc {
					return s[contentStart:runStart], p + 1, openDelim, s[runStart : p+1], vEsc, true
				}
				rem := bCount - vEsc
				unit := vEsc + 1
				if rem%(2*unit) == 0 {
					// Even number of escaped backslashes inside the value, followed by the closing delimiter.
					closeStart := p - vEsc
					return s[contentStart:closeStart], p + 1, openDelim, s[closeStart : p+1], vEsc, true
				}
				if rem%unit == 0 {
					// Escaped vQuote belonging to the inner string content (e.g. \\\" inside \"...\").
					p++
					continue
				}
				// Escaped backslashes followed by an outer quote boundary.
				return "", 0, "", "", 0, false
			}
			p++
			continue
		}
		if c == vQuote {
			// Unescaped vQuote (0 < vEsc) is an outer quote boundary.
			return "", 0, "", "", 0, false
		}
		p++
	}
	return "", 0, "", "", 0, false
}

func skipHookSepWS(s string, p int, allowEscapedWS bool) int {
	for p < len(s) {
		if s[p] == ' ' || s[p] == '\t' {
			p++
			continue
		}
		if allowEscapedWS && s[p] == '\\' {
			q := p
			for q < len(s) && s[q] == '\\' {
				q++
			}
			if q < len(s) && (s[q] == 'n' || s[q] == 'r' || s[q] == 't') {
				p = q + 1
				continue
			}
		}
		break
	}
	return p
}

func isHookUnquotedKeyBoundary(s string, i int) bool {
	if i == 0 {
		return true
	}
	if i >= 2 && s[i-2] == '\\' && (s[i-1] == 'n' || s[i-1] == 'r' || s[i-1] == 't') {
		return true
	}
	return !isHookKeyChar(s[i-1])
}

func redactHookQuotedAndEscapedKV(s string, depth int) string {
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		if i > 0 && s[i-1] == '\\' && (s[i] == 'n' || s[i] == 'r' || s[i] == 't') {
			b.WriteByte(s[i])
			i++
			continue
		}

		var (
			key         string
			afterKey    int
			isQuotedKey bool
			kEsc        int
			matchedKey  bool
		)

		// 1. Try quoted or escaped-quoted key: (\*)(["'])KEY(\*)(["'])
		if i == 0 || s[i-1] != '\\' {
			q := i
			for q < len(s) && s[q] == '\\' {
				q++
			}
			esc := q - i
			if q < len(s) && (s[q] == '"' || s[q] == '\'') {
				kQuote := s[q]
				kStart := q + 1
				kEnd := kStart
				for kEnd < len(s) && isHookKeyChar(s[kEnd]) && kEnd-kStart <= 64 {
					kEnd++
				}
				if kEnd > kStart && kEnd-kStart <= 64 && kEnd+esc < len(s) {
					closeMatch := true
					for e := 0; e < esc; e++ {
						if s[kEnd+e] != '\\' {
							closeMatch = false
							break
						}
					}
					if closeMatch && s[kEnd+esc] == kQuote {
						key = s[kStart:kEnd]
						afterKey = kEnd + esc + 1
						isQuotedKey = true
						kEsc = esc
						matchedKey = true
					}
				}
			}
		}

		// 2. Try unquoted key: KEY
		if !matchedKey && isHookKeyChar(s[i]) && isHookUnquotedKeyBoundary(s, i) {
			kEnd := i
			for kEnd < len(s) && isHookKeyChar(s[kEnd]) && kEnd-i <= 64 {
				kEnd++
			}
			if kEnd > i && kEnd-i <= 64 && (kEnd == len(s) || !isHookKeyChar(s[kEnd])) {
				// Do not misread a quoted key ("key") if quoted-key match above rejected it.
				if !(i > 0 && (s[i-1] == '"' || s[i-1] == '\'') && kEnd < len(s) && s[kEnd] == s[i-1]) {
					key = s[i:kEnd]
					afterKey = kEnd
					isQuotedKey = false
					matchedKey = true
				}
			}
		}

		if !matchedKey {
			b.WriteByte(s[i])
			i++
			continue
		}

		allowEscWS := isQuotedKey && kEsc > 0
		sepPos := skipHookSepWS(s, afterKey, allowEscWS)
		if sepPos >= len(s) || (s[sepPos] != ':' && s[sepPos] != '=') {
			b.WriteString(s[i:afterKey])
			i = afterKey
			continue
		}
		sepChar := s[sepPos]
		valStart := skipHookSepWS(s, sepPos+1, allowEscWS)
		if valStart >= len(s) {
			b.WriteString(s[i:afterKey])
			i = afterKey
			continue
		}

		// If this is a non-sensitive quoted key whose value is a matching quoted string (e.g.
		// "command":"..." or \"command\":\"...\"), scope redaction strictly inside that value so
		// inner quotes can never cross into sibling fields.
		if !isHookSensitiveKey(key) {
			if isQuotedKey && depth < maxHookRedactDepth {
				if innerVal, closeEnd, openDelim, closeDelim, vEsc, ok := scanHookQuotedValue(s, valStart); ok && vEsc == kEsc {
					b.WriteString(s[i:valStart])
					b.WriteString(openDelim)
					b.WriteString(redactHookSensitiveKVDepth(innerVal, depth+1))
					b.WriteString(closeDelim)
					i = closeEnd
					continue
				}
			}
			b.WriteString(s[i:afterKey])
			i = afterKey
			continue
		}

		// Sensitive key: check for quoted / escaped-quoted value.
		if innerVal, closeEnd, openDelim, closeDelim, vEsc, ok := scanHookQuotedValue(s, valStart); ok && (!isQuotedKey || vEsc == kEsc) {
			combinedInner := innerVal
			finalEnd := closeEnd
			// Handle adjacent shell-concatenated segments in unquoted KEY=<val> assignments,
			// such as PASSWORD='correct'"'"'horse+battery', PASSWORD='correct'\''horse+battery',
			// or PASSWORD='correct'#horse+battery.
			if !isQuotedKey && sepChar == '=' && sepPos == afterKey && valStart == sepPos+1 {
				encQuote, encEsc := enclosingHookQuoteBefore(s, i)
				for finalEnd < len(s) {
					if encQuote != 0 {
						if encEsc == 0 && s[finalEnd] == encQuote {
							break
						}
						if encEsc > 0 && s[finalEnd] == '\\' {
							q := finalEnd
							for q < len(s) && s[q] == '\\' {
								q++
							}
							if q < len(s) && s[q] == encQuote && (q-finalEnd) == encEsc {
								break
							}
						}
					}
					if segInner, segEnd, _, _, _, segOK := scanHookQuotedValue(s, finalEnd); segOK {
						combinedInner += segInner
						finalEnd = segEnd
						continue
					}
					bs := finalEnd
					for bs < len(s) && s[bs] == '\\' {
						bs++
					}
					if bs > finalEnd && bs < len(s) && s[bs] == '\'' && (encQuote != '\'' || (bs-finalEnd) != encEsc) {
						combinedInner += "'"
						finalEnd = bs + 1
						continue
					}
					if segEnd, segRaw, segOK := scanHookUnquotedValue(s, finalEnd, true, encQuote, encEsc); segOK && segEnd > finalEnd {
						combinedInner += segRaw
						finalEnd = segEnd
						continue
					}
					break
				}
			}

			redactedInner := combinedInner
			if depth < maxHookRedactDepth {
				redactedInner = redactHookSensitiveKVDepth(combinedInner, depth+1)
			}
			b.WriteString(s[i:valStart])
			if !isHookPlaceholderOrSafeValue(key, redactedInner) {
				b.WriteString(openDelim)
				b.WriteString("[redacted]")
				b.WriteString(closeDelim)
			} else if finalEnd == closeEnd {
				b.WriteString(openDelim)
				b.WriteString(redactedInner)
				b.WriteString(closeDelim)
			} else {
				b.WriteString(s[valStart:finalEnd])
			}
			i = finalEnd
			continue
		}

		// Sensitive quoted key with unquoted token value, e.g. "api_key": sk_live_123456 or "api_key": sk#123.
		if isQuotedKey {
			if end, rawVal, ok := scanHookUnquotedValue(s, valStart, false, 0, 0); ok && !isHookPlaceholderOrSafeValue(key, rawVal) {
				b.WriteString(s[i:valStart])
				b.WriteString("[redacted]")
				i = end
				continue
			}
		}

		b.WriteString(s[i:afterKey])
		i = afterKey
	}
	return b.String()
}

func enclosingHookQuoteBefore(s string, keyStart int) (byte, int) {
	if keyStart > 0 && (s[keyStart-1] == '"' || s[keyStart-1] == '\'') {
		return s[keyStart-1], backslashRunBefore(s, keyStart-1)
	}
	return 0, 0
}

func hookValueHasNonAlpha(val string) bool {
	for i := 0; i < len(val); i++ {
		c := val[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')) {
			return true
		}
	}
	return false
}

func shouldRedactHookUnquotedValue(key, rawVal string, sep byte, tightEq bool) bool {
	if rawVal == "" || isHookPlaceholderOrSafeValue(key, rawVal) {
		return false
	}
	if tightEq || sep == '=' {
		return true
	}
	// Colon-separated unquoted value in prose/logs (e.g. "password: ..."): redact any value with
	// digits/symbols (such as "p@ss!" or "a#1") or length >= 8, while leaving short plain-English
	// scheme/status words like "Authorization: Bearer [redacted]" or "token: valid" intact.
	return len(rawVal) >= 8 || hookValueHasNonAlpha(rawVal)
}

// scanHookUnquotedValue scans an unquoted credential value up to whitespace or structural
// delimiters rather than restricting characters to an allowlist, so special characters inside
// unquoted shell or log assignments (such as '#', '$', '?', '%', non-ASCII bytes, or shell-escaped
// characters) never truncate or skip redaction.
func scanHookUnquotedValue(s string, valStart int, tightEq bool, enclosingQuote byte, enclosingEsc int) (int, string, bool) {
	if valStart >= len(s) {
		return 0, "", false
	}
	// Values that open with a quote or escaped quote belong to redactHookQuotedAndEscapedKV.
	if s[valStart] == '"' || s[valStart] == '\'' {
		return 0, "", false
	}
	if s[valStart] == '\\' {
		q := valStart
		for q < len(s) && s[q] == '\\' {
			q++
		}
		if q < len(s) && (s[q] == '"' || s[q] == '\'') {
			return 0, "", false
		}
	}
	if s[valStart] == '<' {
		q := valStart + 1
		for q < len(s) && (isHookKeyChar(s[q]) || s[q] == ':') {
			q++
		}
		if q > valStart+1 && q < len(s) && s[q] == '>' {
			return q + 1, s[valStart : q+1], true
		}
		return 0, "", false
	}

	p := valStart
	braceDepth := 0
	bracketDepth := 0
	for p < len(s) {
		if p == valStart && len(s)-valStart >= 10 && strings.EqualFold(s[valStart:valStart+10], "[redacted]") {
			p += 10
			continue
		}
		c := s[p]
		if c <= ' ' {
			break
		}
		if enclosingQuote != 0 {
			if enclosingEsc == 0 && c == enclosingQuote {
				break
			}
			if enclosingEsc > 0 && c == '\\' {
				q := p
				for q < len(s) && s[q] == '\\' {
					q++
				}
				if q < len(s) && s[q] == enclosingQuote && (q-p) == enclosingEsc {
					break
				}
			}
		}
		if c == '\\' {
			q := p
			for q < len(s) && s[q] == '\\' {
				q++
			}
			if q >= len(s) {
				break
			}
			next := s[q]
			if next == 'n' || next == 'r' || next == 't' {
				break
			}
			if next == '"' || next == '\'' {
				if tightEq && enclosingQuote == 0 {
					if (q-p) == 1 && next == '\'' {
						p = q + 1
						continue
					}
					if _, segEnd, _, _, _, segOK := scanHookQuotedValue(s, p); segOK {
						p = segEnd
						continue
					}
				}
				break
			}
			if tightEq {
				p = q + 1
				continue
			}
			break
		}
		if c == '"' || c == '\'' {
			if tightEq {
				if _, segEnd, _, _, vEsc, segOK := scanHookQuotedValue(s, p); segOK && vEsc == 0 {
					p = segEnd
					continue
				}
				if c == '\'' {
					p++
					continue
				}
			}
			break
		}
		switch c {
		case ';', '`', '<', '>', '&', '(', ')':
			return p, s[valStart:p], p > valStart
		case '|':
			if !tightEq || (p+1 < len(s) && s[p+1] == '|') {
				return p, s[valStart:p], p > valStart
			}
			p++
			continue
		case '{':
			if !tightEq {
				return p, s[valStart:p], p > valStart
			}
			braceDepth++
			p++
			continue
		case '}':
			if braceDepth > 0 {
				braceDepth--
				p++
				continue
			}
			return p, s[valStart:p], p > valStart
		case '[':
			if !tightEq {
				return p, s[valStart:p], p > valStart
			}
			bracketDepth++
			p++
			continue
		case ']':
			if bracketDepth > 0 {
				bracketDepth--
				p++
				continue
			}
			return p, s[valStart:p], p > valStart
		case ',':
			if !tightEq || p+1 >= len(s) || s[p+1] <= ' ' || s[p+1] == '"' || s[p+1] == '\'' || s[p+1] == '\\' {
				return p, s[valStart:p], p > valStart
			}
			p++
			continue
		default:
			p++
		}
	}
	return p, s[valStart:p], p > valStart
}

func redactHookUnquotedSensitiveKV(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		if i > 0 && s[i-1] == '\\' && (s[i] == 'n' || s[i] == 'r' || s[i] == 't') {
			b.WriteByte(s[i])
			i++
			continue
		}
		if !isHookKeyChar(s[i]) || !isHookUnquotedKeyBoundary(s, i) {
			b.WriteByte(s[i])
			i++
			continue
		}
		kEnd := i
		for kEnd < len(s) && isHookKeyChar(s[kEnd]) && kEnd-i <= 64 {
			kEnd++
		}
		if kEnd == i || kEnd-i > 64 || (kEnd < len(s) && isHookKeyChar(s[kEnd])) {
			b.WriteByte(s[i])
			i++
			continue
		}
		if i > 0 && (s[i-1] == '"' || s[i-1] == '\'') && kEnd < len(s) && s[kEnd] == s[i-1] {
			b.WriteString(s[i:kEnd])
			i = kEnd
			continue
		}
		key := s[i:kEnd]
		if !isHookSensitiveKey(key) {
			b.WriteString(s[i:kEnd])
			i = kEnd
			continue
		}
		sepPos := skipHookSepWS(s, kEnd, false)
		if sepPos >= len(s) || (s[sepPos] != ':' && s[sepPos] != '=') {
			b.WriteString(s[i:kEnd])
			i = kEnd
			continue
		}
		valStart := skipHookSepWS(s, sepPos+1, false)
		tightEq := sepPos == kEnd && s[sepPos] == '=' && valStart == sepPos+1
		encQuote, encEsc := enclosingHookQuoteBefore(s, i)
		if valEnd, rawVal, ok := scanHookUnquotedValue(s, valStart, tightEq, encQuote, encEsc); ok && shouldRedactHookUnquotedValue(key, rawVal, s[sepPos], tightEq) {
			b.WriteString(s[i:valStart])
			b.WriteString("[redacted]")
			i = valEnd
			continue
		}
		b.WriteString(s[i:kEnd])
		i = kEnd
	}
	return b.String()
}

func redactHookSensitiveKV(s string) string {
	return redactHookSensitiveKVDepth(s, 0)
}

func redactHookSensitiveKVDepth(s string, depth int) string {
	if s == "" {
		return ""
	}
	s = redactHookJSONContainers(s, depth)
	s = hookAuthHeaderSchemeRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := hookAuthHeaderSchemeRe.FindStringSubmatch(m)
		if len(sub) != 6 || isHookPlaceholderOrSafeValue(sub[1], sub[5]) {
			return m
		}
		return sub[1] + sub[2] + sub[3] + sub[4] + "[redacted]"
	})
	s = hookBearerRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := hookBearerRe.FindStringSubmatch(m)
		if len(sub) != 4 || isHookPlaceholderOrSafeValue("authorization", sub[3]) {
			return m
		}
		return "Bearer [redacted]"
	})
	s = redactHookQuotedAndEscapedKV(s, depth)
	s = hookQuerySensitiveKVRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := hookQuerySensitiveKVRe.FindStringSubmatch(m)
		if len(sub) != 4 || !isHookSensitiveKey(sub[2]) || isHookPlaceholderOrSafeValue(sub[2], sub[3]) {
			return m
		}
		return sub[1] + sub[2] + "=[redacted]"
	})
	s = redactHookUnquotedSensitiveKV(s)
	return s
}

func (r *Run) redactPluginConfigSecrets(s string) string {
	if r == nil || s == "" {
		return s
	}
	replaceSecret := func(text, secret string) string {
		secret = strings.TrimSpace(secret)
		if secret == "" {
			return text
		}
		text = strings.ReplaceAll(text, secret, "[redacted]")
		escaped := strings.TrimSuffix(strings.TrimPrefix(marshalJSONStringNoHTML(secret), `"`), `"`)
		if escaped != "" && escaped != secret {
			text = strings.ReplaceAll(text, escaped, "[redacted]")
		}
		return text
	}
	for _, p := range r.plugins {
		for _, field := range p.Config {
			if field.Type != ConfigTypeSecret {
				continue
			}
			upper := "MORPH_PLUGIN_CONFIG_" + strings.ToUpper(field.Key)
			s = replaceSecret(s, p.configHookEnv[upper])
			if field.Env != "" {
				s = replaceSecret(s, p.configSharedEnv[field.Env])
			}
		}
	}
	return s
}

func (r *Run) redactHookText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	redacted := r.redactPluginConfigSecrets(s)
	redacted = redactHookSensitiveKV(redacted)
	redacted, _ = defaultHookPayloadRedactor.RedactString(redacted)
	redacted = redactHookSensitiveKV(redacted)
	return redacted
}

// TurnEnd runs the TurnEnd hooks for a completed native morph turn (outcome="done"). Nothing the
// hooks print is read. Call it in the background, under a context that outlives the run.
func (r *Run) TurnEnd(ctx context.Context, prompt string, steers []Steer, lastMessage string) {
	r.TurnEndWith(ctx, prompt, steers, lastMessage, TurnEndEvent{
		Outcome: TurnOutcomeDone,
		Engine:  TurnEngineMorph,
	})
}

// TurnEndWith runs the TurnEnd hooks with explicit outcome, engine, waiting/error details, and
// usage. Hooks run under context.WithoutCancel(ctx) so cancelled turns still deliver TurnEnd.
func (r *Run) TurnEndWith(ctx context.Context, prompt string, steers []Steer, lastMessage string, ev TurnEndEvent) {
	if r == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	} else {
		ctx = context.WithoutCancel(ctx)
	}
	sent := make([]map[string]any, 0, len(steers))
	for _, steer := range steers {
		sent = append(sent, map[string]any{"prompt": clip(steer.Prompt, maxTurnEndText), "reply": clip(steer.Reply, maxTurnEndText)})
	}
	outcome := normalizeTurnOutcome(ev.Outcome)
	engine := strings.ToLower(strings.TrimSpace(ev.Engine))
	if engine != TurnEngineCoder {
		engine = TurnEngineMorph
	}
	payload := map[string]any{
		"prompt":                 clip(prompt, maxTurnEndText),
		"steers":                 sent,
		"last_assistant_message": clip(lastMessage, maxTurnEndText),
		"outcome":                outcome,
		"run_source":             turnEndRunSource(ev.RunSource, r.session.RunSource),
		"engine":                 engine,
	}
	if engine == TurnEngineCoder {
		if coder := strings.ToLower(strings.TrimSpace(ev.Coder)); coder != "" {
			payload["coder"] = coder
		}
	}
	if outcome == TurnOutcomeWaiting {
		switch strings.ToLower(strings.TrimSpace(ev.WaitingKind)) {
		case TurnWaitingApproval:
			payload["waiting_kind"] = TurnWaitingApproval
		case TurnWaitingQuestion:
			payload["waiting_kind"] = TurnWaitingQuestion
		}
		if summary := strings.Join(strings.Fields(r.redactHookText(ev.AskSummary)), " "); summary != "" {
			payload["ask_summary"] = clipAtMostRunes(summary, maxTurnEndAskSummaryRunes)
		}
	}
	if outcome == TurnOutcomeError {
		if errText := r.redactHookText(ev.Error); errText != "" {
			payload["error"] = clipAtMostRunes(errText, maxTurnEndErrorRunes)
		}
	}
	if usage := ev.Usage.payload(); usage != nil {
		payload["usage"] = usage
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

// SubagentStartEvent is the payload input for SubagentStart hooks.
type SubagentStartEvent struct {
	AgentID   string
	AgentType string
	Task      string
}

// SubagentEndEvent is the payload input for SubagentEnd hooks.
type SubagentEndEvent struct {
	AgentID     string
	AgentType   string
	Outcome     string
	LastMessage string
	Error       string
	Usage       *Usage
}

// HasSubagentHooks reports whether any plugin of the run listens to SubagentStart or SubagentEnd.
func (r *Run) HasSubagentHooks() bool {
	if r == nil {
		return false
	}
	for _, p := range r.plugins {
		if len(p.Hooks[EventSubagentStart]) > 0 || len(p.Hooks[EventSubagentEnd]) > 0 {
			return true
		}
	}
	return false
}

// SubagentStart runs the SubagentStart hooks when an in-process sub-agent begins. Hook output is
// ignored.
func (r *Run) SubagentStart(ctx context.Context, ev SubagentStartEvent) {
	if r == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	agentID := strings.TrimSpace(ev.AgentID)
	if agentID == "" {
		return
	}
	agentType := strings.TrimSpace(ev.AgentType)
	payload := map[string]any{
		"agent_id": agentID,
		"task":     clipAtMostRunes(ev.Task, maxSubagentTaskRunes),
	}
	var match []string
	if agentType != "" {
		payload["agent_type"] = agentType
		match = []string{agentType}
	}
	for _, p := range r.plugins {
		if len(p.Hooks[EventSubagentStart]) > 0 {
			p.run(ctx, r.log, EventSubagentStart, r.session, match, payload)
		}
	}
}

// SubagentEnd runs the SubagentEnd hooks when an in-process sub-agent finishes. Hooks run under
// context.WithoutCancel(ctx) so cancelled sub-agents still emit their end boundary, and hook
// output is ignored.
func (r *Run) SubagentEnd(ctx context.Context, ev SubagentEndEvent) {
	if r == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	} else {
		ctx = context.WithoutCancel(ctx)
	}
	agentID := strings.TrimSpace(ev.AgentID)
	if agentID == "" {
		return
	}
	agentType := strings.TrimSpace(ev.AgentType)
	outcome := normalizeSubagentOutcome(ev.Outcome)
	payload := map[string]any{
		"agent_id": agentID,
		"outcome":  outcome,
	}
	var match []string
	if agentType != "" {
		payload["agent_type"] = agentType
		match = []string{agentType}
	}
	if last := strings.TrimSpace(ev.LastMessage); last != "" {
		payload["last_assistant_message"] = clip(last, maxTurnEndText)
	}
	if outcome == TurnOutcomeError {
		if errText := r.redactHookText(ev.Error); errText != "" {
			payload["error"] = clipAtMostRunes(errText, maxTurnEndErrorRunes)
		}
	}
	if usage := ev.Usage.payload(); usage != nil {
		payload["usage"] = usage
	}
	for _, p := range r.plugins {
		if len(p.Hooks[EventSubagentEnd]) > 0 {
			p.run(ctx, r.log, EventSubagentEnd, r.session, match, payload)
		}
	}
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
