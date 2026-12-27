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

var (
	hookEscapedDoubleQuotedKVRe     = regexp.MustCompile(`(\\+)"([A-Za-z0-9_.-]{1,48})(\\+)"((?:\s|\\[nrt])*[:=](?:\s|\\[nrt])*)(\\+)"([^"\\\r\n]+)(\\+)"`)
	hookEscapedSingleQuotedKVRe     = regexp.MustCompile(`(\\+)'([A-Za-z0-9_.-]{1,48})(\\+)'((?:\s|\\[nrt])*[:=](?:\s|\\[nrt])*)(\\+)'([^'\\\r\n]+)(\\+)'`)
	hookUnquotedKeyEscapedQuotedVRe = regexp.MustCompile(`\b([A-Za-z0-9_.-]{1,48})(\s*[:=]\s*)(\\+)(["'])([^"'\\\r\n]+)(\\+)(["'])`)
	hookDoubleQuotedKVRe            = regexp.MustCompile(`"([A-Za-z0-9_.-]{1,48})"(\s*[:=]\s*)"((?:\\.|[^"\\\r\n])+)"`)
	hookSingleQuotedKVRe            = regexp.MustCompile(`'([A-Za-z0-9_.-]{1,48})'(\s*[:=]\s*)'((?:\\.|[^'\\\r\n])+)'`)
	hookUnquotedKeyQuotedVRe        = regexp.MustCompile(`\b([A-Za-z0-9_.-]{1,48})(\s*[:=]\s*)("((?:\\.|[^"\\\r\n])+)"|'((?:\\.|[^'\\\r\n])+)')`)
	hookQuotedKeyUnquotedVRe        = regexp.MustCompile(`(?:"([A-Za-z0-9_.-]{1,48})"|'([A-Za-z0-9_.-]{1,48})')(\s*[:=]\s*)([A-Za-z0-9._+/=-]{6,})`)
	hookUnquotedSensitiveKVRe       = regexp.MustCompile(`\b([A-Za-z0-9_.-]{1,48})(\s*[:=]\s*)([A-Za-z0-9._+/=-]{8,})`)
	hookQuerySensitiveKVRe          = regexp.MustCompile(`([?&])([A-Za-z0-9_.-]{1,48})=([^&#\s"']+)`)
	hookBearerRe                    = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{8,}`)
	hookAuthHeaderSchemeRe          = regexp.MustCompile(`(?i)\b(authorization)(\s*:\s*)(basic|token|api-key|digest)(\s+)([A-Za-z0-9._~+/=-]{6,})`)
)

func isHookSensitiveKey(key string) bool {
	if guard.IsSensitiveKey(key) {
		return true
	}
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return false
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
	case "[redacted]", "[redacted_jwt]", "[redacted_env]", "bearer [redacted]", "redacted", "null", "none", "true", "false", "changeme":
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

func redactHookSensitiveKV(s string) string {
	s = hookBearerRe.ReplaceAllString(s, "Bearer [redacted]")
	s = hookAuthHeaderSchemeRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := hookAuthHeaderSchemeRe.FindStringSubmatch(m)
		if len(sub) != 6 || isHookPlaceholderOrSafeValue(sub[1], sub[5]) {
			return m
		}
		return sub[1] + sub[2] + sub[3] + sub[4] + "[redacted]"
	})
	s = hookEscapedDoubleQuotedKVRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := hookEscapedDoubleQuotedKVRe.FindStringSubmatch(m)
		if len(sub) != 8 || sub[1] != sub[3] || sub[1] != sub[5] || sub[1] != sub[7] {
			return m
		}
		if !isHookSensitiveKey(sub[2]) || isHookPlaceholderOrSafeValue(sub[2], sub[6]) {
			return m
		}
		return sub[1] + `"` + sub[2] + sub[3] + `"` + sub[4] + sub[5] + `"[redacted]` + sub[7] + `"`
	})
	s = hookEscapedSingleQuotedKVRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := hookEscapedSingleQuotedKVRe.FindStringSubmatch(m)
		if len(sub) != 8 || sub[1] != sub[3] || sub[1] != sub[5] || sub[1] != sub[7] {
			return m
		}
		if !isHookSensitiveKey(sub[2]) || isHookPlaceholderOrSafeValue(sub[2], sub[6]) {
			return m
		}
		return sub[1] + `'` + sub[2] + sub[3] + `'` + sub[4] + sub[5] + `'[redacted]` + sub[7] + `'`
	})
	s = hookUnquotedKeyEscapedQuotedVRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := hookUnquotedKeyEscapedQuotedVRe.FindStringSubmatch(m)
		if len(sub) != 8 || sub[3] != sub[6] || sub[4] != sub[7] {
			return m
		}
		if !isHookSensitiveKey(sub[1]) || isHookPlaceholderOrSafeValue(sub[1], sub[5]) {
			return m
		}
		return sub[1] + sub[2] + sub[3] + sub[4] + "[redacted]" + sub[6] + sub[7]
	})
	s = hookDoubleQuotedKVRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := hookDoubleQuotedKVRe.FindStringSubmatch(m)
		if len(sub) != 4 || !isHookSensitiveKey(sub[1]) || isHookPlaceholderOrSafeValue(sub[1], sub[3]) {
			return m
		}
		return `"` + sub[1] + `"` + sub[2] + `"[redacted]"`
	})
	s = hookSingleQuotedKVRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := hookSingleQuotedKVRe.FindStringSubmatch(m)
		if len(sub) != 4 || !isHookSensitiveKey(sub[1]) || isHookPlaceholderOrSafeValue(sub[1], sub[3]) {
			return m
		}
		return `'` + sub[1] + `'` + sub[2] + `'[redacted]'`
	})
	s = hookUnquotedKeyQuotedVRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := hookUnquotedKeyQuotedVRe.FindStringSubmatch(m)
		if len(sub) != 6 || !isHookSensitiveKey(sub[1]) {
			return m
		}
		val := sub[4]
		quote := `"`
		if sub[5] != "" {
			val = sub[5]
			quote = `'`
		}
		if isHookPlaceholderOrSafeValue(sub[1], val) {
			return m
		}
		return sub[1] + sub[2] + quote + "[redacted]" + quote
	})
	s = hookQuotedKeyUnquotedVRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := hookQuotedKeyUnquotedVRe.FindStringSubmatch(m)
		if len(sub) != 5 {
			return m
		}
		key := sub[1]
		quote := `"`
		if sub[2] != "" {
			key = sub[2]
			quote = `'`
		}
		if !isHookSensitiveKey(key) || isHookPlaceholderOrSafeValue(key, sub[4]) {
			return m
		}
		return quote + key + quote + sub[3] + "[redacted]"
	})
	s = hookQuerySensitiveKVRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := hookQuerySensitiveKVRe.FindStringSubmatch(m)
		if len(sub) != 4 || !isHookSensitiveKey(sub[2]) || isHookPlaceholderOrSafeValue(sub[2], sub[3]) {
			return m
		}
		return sub[1] + sub[2] + "=[redacted]"
	})
	s = hookUnquotedSensitiveKVRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := hookUnquotedSensitiveKVRe.FindStringSubmatch(m)
		if len(sub) != 4 || !isHookSensitiveKey(sub[1]) || isHookPlaceholderOrSafeValue(sub[1], sub[3]) {
			return m
		}
		return sub[1] + sub[2] + "[redacted]"
	})
	return s
}

func (r *Run) redactHookText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	redacted, _ := defaultHookPayloadRedactor.RedactString(s)
	redacted = redactHookSensitiveKV(redacted)
	if r != nil {
		for _, p := range r.plugins {
			for _, field := range p.Config {
				if field.Type != ConfigTypeSecret {
					continue
				}
				upper := "MORPH_PLUGIN_CONFIG_" + strings.ToUpper(field.Key)
				if secret := strings.TrimSpace(p.configHookEnv[upper]); secret != "" {
					redacted = strings.ReplaceAll(redacted, secret, "[redacted]")
				}
				if field.Env != "" {
					if secret := strings.TrimSpace(p.configSharedEnv[field.Env]); secret != "" {
						redacted = strings.ReplaceAll(redacted, secret, "[redacted]")
					}
				}
			}
		}
	}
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
