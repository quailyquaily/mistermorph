package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/internal/pluginjs/jsvm"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
)

const (
	// EnvSession names the conversation a command runs for, in hooks and in the shell tools.
	EnvSession = "MISTERMORPH_SESSION_ID"
	// EnvStateDir names the agent's state folder, so a `mistermorph` command started from a hook or
	// a shell tool reaches the agent that started it.
	EnvStateDir = "MISTERMORPH_STATE_DIR"
	// EnvBin is this program's own path, for a plugin's program that calls `mistermorph` back
	// (plugins notify) where it is not on PATH.
	EnvBin = "MISTERMORPH_BIN"
	// EnvRunSource names the kind of run executing a hook or shell command ("chat", "cron", "poke",
	// or "heartbeat").
	EnvRunSource = "MISTERMORPH_RUN_SOURCE"
	// EnvPluginName names the plugin whose hook or canvas action command is running, used as the
	// default --plugin for `morph plugins topic`.
	EnvPluginName = "MORPH_PLUGIN_NAME"

	RunSourceChat      = "chat"
	RunSourceCron      = "cron"
	RunSourcePoke      = "poke"
	RunSourceHeartbeat = "heartbeat"

	defaultHookTimeout = 60 * time.Second
	promptHookTimeout  = 30 * time.Second
	asyncHookTimeout   = 60 * time.Second
	maxHookOutput      = 256 * 1024
	// maxPreToolHookOutput is the baseline stdout limit for PreToolUse hooks, which may return a
	// full rewritten tool_input (for example, a large write_file call).
	maxPreToolHookOutput = 4 * 1024 * 1024
	// maxPreToolHookOutputHard caps dynamic scaling when stdin itself exceeds the baseline.
	maxPreToolHookOutputHard = 16 * 1024 * 1024
	// maxHookContext is the most text one hook adds to the context.
	maxHookContext = 32000
)

var (
	preToolHookOutputLimit     = maxPreToolHookOutput
	preToolHookOutputHardLimit = maxPreToolHookOutputHard
)

func hookStdoutLimit(event string, stdinLen int) int {
	if event != EventPreToolUse {
		return maxHookOutput
	}
	limit := preToolHookOutputLimit
	if limit <= 0 {
		limit = maxPreToolHookOutput
	}
	hard := preToolHookOutputHardLimit
	if hard < limit {
		hard = limit
	}
	if stdinLen > 0 {
		if hard > maxHookOutput && stdinLen > (hard-maxHookOutput)/2 {
			return hard
		}
		scaled := stdinLen*2 + maxHookOutput
		if scaled > limit {
			limit = scaled
		}
	}
	if limit > hard {
		limit = hard
	}
	return limit
}

// Session is the conversation hooks run for.
type Session struct {
	// ID is the session_id hooks get: a UUID that stays the same for the conversation.
	ID string
	// Key is the conversation's own key here (EnvSession).
	Key string
	// ProjectDir is the conversation's workspace; empty without one.
	ProjectDir string
	// RunSource is the kind of run ("chat", "cron", "poke", ...); empty defaults to RunSourceChat.
	RunSource string
	// Audience is who the run answers; zero when the runtime resolved none (scheduled runs).
	Audience Audience
	// callMCP calls a tool of one of a plugin's own MCP servers for a `mcp_tool` hook; nil when
	// the hooks run outside a runtime, which then call none.
	callMCP func(ctx context.Context, log *slog.Logger, p *Plugin, server, tool string, input map[string]any) (string, error)
}

// Audience is who a run answers, as the runtime resolved it from where the message came. Hooks get
// it as the "audience" object of their input, so a plugin can keep what it stores or recalls
// apart per person and per group.
type Audience struct {
	// Kind is "owner", "contact" or "conversation" (a group, channel or thread).
	Kind string
	// ID is the contact's ID or the conversation's key; empty for the owner.
	ID string
	// Speaker is the contact ID of who sent the message in a conversation, when known.
	Speaker string
	// SpeakerIsOwner is true when that speaker is a contact marked as the owner.
	SpeakerIsOwner bool
}

// addAudience puts the session's audience in a hook's input; a run without one gets no field.
func addAudience(input map[string]any, session Session) {
	a := session.Audience
	if a.Kind == "" {
		return
	}
	out := map[string]any{"kind": a.Kind}
	if a.ID != "" {
		out["id"] = a.ID
	}
	if a.Speaker != "" {
		out["speaker"] = a.Speaker
		out["speaker_is_owner"] = a.SpeakerIsOwner
	}
	input["audience"] = out
}

func normalizeRunSource(source string) string {
	source = strings.ToLower(strings.TrimSpace(source))
	if source == "" {
		return RunSourceChat
	}
	return source
}

// Outcome is what an event's hooks asked for.
type Outcome struct {
	// Context is text to add to the model's context.
	Context []string
	// Block: the hooks refuse the action (a tool call) or ask for more work (after a tool call, at
	// the end of a turn); Reason says why, for the model.
	Block  bool
	Reason string
	// HasUpdatedInput is true when a non-blocking PreToolUse hook returned a valid
	// hookSpecificOutput.updatedInput JSON object.
	HasUpdatedInput bool
	UpdatedInput    map[string]any
	// InvalidInput is true when a non-blocking PreToolUse hook returned unprocessable/truncated
	// output or a non-object/invalid hookSpecificOutput.updatedInput; InvalidReason explains why.
	InvalidInput  bool
	InvalidReason string
	// DisabledTools are tool names (or Claude Code aliases) SessionStart hooks asked to hide from
	// the model's tool schemas for the session.
	DisabledTools []string
}

func (o *Outcome) merge(other Outcome) {
	o.Context = append(o.Context, other.Context...)
	o.DisabledTools = append(o.DisabledTools, other.DisabledTools...)
	if other.Block && !o.Block {
		o.Block = true
		o.Reason = other.Reason
	}
}

// hookOutput is the JSON a hook may print.
type hookOutput struct {
	Decision      string `json:"decision"`
	Reason        string `json:"reason"`
	SystemMessage string `json:"systemMessage"`
	// AdditionalContext is where hooks written for other hosts put their context.
	AdditionalContext string          `json:"additionalContext"`
	AdditionalSnake   string          `json:"additional_context"`
	DisabledTools     []string        `json:"disabledTools"`
	Specific          json.RawMessage `json:"hookSpecificOutput"`
}

type hookSpecificOutput struct {
	HookEventName            string          `json:"hookEventName"`
	AdditionalContext        string          `json:"additionalContext"`
	PermissionDecision       string          `json:"permissionDecision"`
	PermissionDecisionReason string          `json:"permissionDecisionReason"`
	UpdatedInput             json.RawMessage `json:"updatedInput"`
	DisabledTools            []string        `json:"disabledTools"`
}

// run starts the event's matching hooks one after another and gathers what they ask for. A hook
// that fails or times out is logged and asks for nothing.
func (p *Plugin) run(ctx context.Context, log *slog.Logger, event string, session Session, matchValues []string, payload map[string]any) Outcome {
	var out Outcome
	groups := p.Hooks[event]
	if len(groups) == 0 {
		return out
	}
	input := map[string]any{
		"session_id":      session.ID,
		"transcript_path": "",
		"cwd":             p.workDir(session),
		"permission_mode": "default",
		"hook_event_name": event,
	}
	addAudience(input, session)
	for k, v := range payload {
		input[k] = v
	}
	stdin, err := json.Marshal(input)
	if err != nil {
		return out
	}
	for _, group := range groups {
		if !group.matches(matchValues...) {
			continue
		}
		for _, handler := range group.Handlers {
			if ctx.Err() != nil {
				return out
			}
			out.merge(p.runHandler(ctx, log, event, session, handler, stdin))
		}
	}
	return out
}

// runPreTool runs matching PreToolUse handlers of one plugin sequentially so each handler sees
// canonicalized updates from earlier handlers. Any block wins; invalid updatedInput or alias
// canonicalization failure stops immediately and refuses the call naming this plugin.
func (p *Plugin) runPreTool(
	ctx context.Context,
	log *slog.Logger,
	session Session,
	toolName string,
	claudeName string,
	toolUseID string,
	matchValues []string,
	params map[string]any,
	toHookInput func(map[string]any) map[string]any,
	canonicalize func(map[string]any) (map[string]any, error),
) (nextParams map[string]any, updated bool, refusal string) {
	current := params
	groups := p.Hooks[EventPreToolUse]
	if len(groups) == 0 {
		return current, false, ""
	}
	for _, group := range groups {
		if !group.matches(matchValues...) {
			continue
		}
		for _, handler := range group.Handlers {
			if ctx.Err() != nil {
				return current, updated, ""
			}
			hookInput := toHookInput(current)
			input := map[string]any{
				"session_id":      session.ID,
				"transcript_path": "",
				"cwd":             p.workDir(session),
				"permission_mode": "default",
				"hook_event_name": EventPreToolUse,
				"tool_name":       claudeName,
				"tool_input":      hookInput,
			}
			if toolUseID != "" {
				input["tool_use_id"] = toolUseID
			}
			addAudience(input, session)
			addSubagent(ctx, input)
			stdin, err := json.Marshal(input)
			if err != nil {
				continue
			}
			out := p.runHandler(ctx, log, EventPreToolUse, session, handler, stdin)
			if out.Block {
				return nil, false, fmt.Sprintf("The plugin %s refused this %s call: %s", p.Name, toolName, out.Reason)
			}
			if out.InvalidInput {
				return nil, false, fmt.Sprintf("The plugin %s returned invalid PreToolUse output for %s: %s", p.Name, toolName, out.InvalidReason)
			}
			if out.HasUpdatedInput {
				canonical, err := canonicalize(out.UpdatedInput)
				if err != nil {
					return nil, false, fmt.Sprintf("The plugin %s returned invalid updatedInput for %s: %s", p.Name, toolName, err.Error())
				}
				current = canonical
				updated = true
			}
		}
	}
	return current, updated, ""
}

func (p *Plugin) workDir(session Session) string {
	if dir := strings.TrimSpace(session.ProjectDir); dir != "" {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	return p.Root
}

// env is what a hook command runs with: the shell tool's environment (not the runtime's own
// variables) and the plugin's.
func (p *Plugin) env(session Session) []string {
	env := shellenv.BashEnv(nil, nil)
	for name, value := range p.ownEnv() {
		env = append(env, name+"="+value)
	}
	for name, value := range p.configHookEnv {
		env = append(env, name+"="+value)
	}
	// The plugin's folder under this runtime's names and under Claude Code's: a plugin written for
	// Claude Code reads the second, and one that also knows this runtime tells them apart by the first.
	env = append(env,
		"MORPH_PLUGIN_ROOT="+p.Root,
		"MORPH_PLUGIN_DATA="+p.DataDir,
		"MORPH_PROJECT_DIR="+p.workDir(session),
		"CLAUDE_PLUGIN_ROOT="+p.Root,
		"CLAUDE_PLUGIN_DATA="+p.DataDir,
		"CLAUDE_PROJECT_DIR="+p.workDir(session),
		"MISTERMORPH_PLUGIN="+p.Name,
		EnvPluginName+"="+p.Name,
	)
	if bin := selfPath(); bin != "" {
		env = append(env, EnvBin+"="+bin)
	}
	if p.StateDir != "" {
		env = append(env, EnvStateDir+"="+p.StateDir)
	}
	if session.Key != "" {
		env = append(env, EnvSession+"="+session.Key)
	}
	env = append(env, EnvRunSource+"="+normalizeRunSource(session.RunSource))
	return env
}

// ownEnv is the manifest's env (with the plugin's folders filled in) plus any user-configured
// settings that explicitly declare an environment variable name.
func (p *Plugin) ownEnv() map[string]string {
	if len(p.Env) == 0 && len(p.configSharedEnv) == 0 {
		return nil
	}
	out := make(map[string]string, len(p.Env)+len(p.configSharedEnv))
	if len(p.Env) > 0 {
		fill := strings.NewReplacer("${MORPH_PLUGIN_ROOT}", p.Root, "${MORPH_PLUGIN_DATA}", p.DataDir)
		for name, value := range p.Env {
			out[name] = fill.Replace(value)
		}
	}
	for name, value := range p.configSharedEnv {
		out[name] = value
	}
	return out
}

// selfPath is this program's own file, for a plugin's program that has to call it back.
var selfPath = sync.OnceValue(func() string {
	path, err := os.Executable()
	if err != nil {
		return ""
	}
	return path
})

func (p *Plugin) command(session Session, handler Handler) *exec.Cmd {
	command := strings.NewReplacer(
		"${MORPH_PLUGIN_ROOT}", p.Root,
		"${MORPH_PLUGIN_DATA}", p.DataDir,
		"${MORPH_PROJECT_DIR}", p.workDir(session),
		"${CLAUDE_PLUGIN_ROOT}", p.Root,
		"${CLAUDE_PLUGIN_DATA}", p.DataDir,
		"${CLAUDE_PROJECT_DIR}", p.workDir(session),
	).Replace(handler.Command)
	cmd := exec.Command("bash", "-c", command)
	cmd.Dir = p.workDir(session)
	cmd.Env = p.env(session)
	return cmd
}

func (p *Plugin) runHandler(ctx context.Context, log *slog.Logger, event string, session Session, handler Handler, stdin []byte) Outcome {
	if p.DataDir != "" {
		_ = os.MkdirAll(p.DataDir, 0o700)
	}
	timeout := defaultHookTimeout
	if event == EventUserPromptSubmit {
		timeout = promptHookTimeout
	}
	if handler.TimeoutSeconds > 0 {
		timeout = time.Duration(handler.TimeoutSeconds * float64(time.Second))
	}
	if handler.Type == HookTypeJS {
		if handler.Async {
			if handler.TimeoutSeconds <= 0 {
				timeout = asyncHookTimeout
			}
			go func() {
				bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
				defer cancel()
				p.runJSHandler(bg, log, event, session, handler, stdin)
			}()
			return Outcome{}
		}
		runCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return p.runJSHandler(runCtx, log, event, session, handler, stdin)
	}
	if handler.MCPTool != "" {
		if handler.Async {
			if handler.TimeoutSeconds <= 0 {
				timeout = asyncHookTimeout
			}
			go func() {
				bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
				defer cancel()
				p.runMCPHandler(bg, log, event, session, handler, stdin)
			}()
			return Outcome{}
		}
		runCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return p.runMCPHandler(runCtx, log, event, session, handler, stdin)
	}
	cmd := p.command(session, handler)
	cmd.Stdin = bytes.NewReader(stdin)

	if handler.Async {
		if handler.TimeoutSeconds <= 0 {
			timeout = asyncHookTimeout
		}
		if err := cmd.Start(); err != nil {
			log.Warn("plugin_hook_start_failed", "plugin", p.Name, "event", event, "error", err.Error())
			return Outcome{}
		}
		go func() {
			timer := time.AfterFunc(timeout, func() { _ = cmd.Process.Kill() })
			_ = cmd.Wait()
			timer.Stop()
		}()
		return Outcome{}
	}

	stdout := limitedBuffer{limit: hookStdoutLimit(event, len(stdin))}
	stderr := limitedBuffer{limit: maxHookOutput}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// A command that left a child holding its output does not hold the run.
	cmd.WaitDelay = 2 * time.Second
	started := time.Now()
	if err := cmd.Start(); err != nil {
		log.Warn("plugin_hook_start_failed", "plugin", p.Name, "event", event, "error", err.Error())
		return Outcome{}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		<-done
		log.Warn("plugin_hook_timeout", "plugin", p.Name, "event", event, "timeout", timeout.String())
		return Outcome{}
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		<-done
		return Outcome{}
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	code := 0
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			log.Warn("plugin_hook_failed", "plugin", p.Name, "event", event, "error", err.Error())
			return Outcome{}
		}
		code = exit.ExitCode()
	}
	log.Debug("plugin_hook_done", "plugin", p.Name, "event", event, "exit_code", code, "duration_ms", time.Since(started).Milliseconds())
	return readHookOutcome(log, p.Name, event, code, stdout.String(), stdout.Truncated(), stdout.maxBytes(), stderr.String())
}

// runMCPHandler calls the tool a `mcp_tool` handler names and reads what it answers as a command's
// output is read: JSON that asks for something, or text that is added as context. A call that
// fails is logged and asks for nothing.
func (p *Plugin) runMCPHandler(ctx context.Context, log *slog.Logger, event string, session Session, handler Handler, stdin []byte) Outcome {
	if session.callMCP == nil {
		log.Warn("plugin_hook_mcp_unavailable", "plugin", p.Name, "event", event, "server", handler.MCPServer, "tool", handler.MCPTool)
		return Outcome{}
	}
	var input map[string]any
	_ = json.Unmarshal(stdin, &input)
	args, _ := fillHookInput(handler.MCPInput, input).(map[string]any)
	if args == nil {
		args = map[string]any{}
	}
	started := time.Now()
	text, err := session.callMCP(ctx, log, p, handler.MCPServer, handler.MCPTool, args)
	if err != nil {
		log.Warn("plugin_hook_mcp_failed", "plugin", p.Name, "event", event, "server", handler.MCPServer, "tool", handler.MCPTool, "error", err.Error())
		return Outcome{}
	}
	log.Debug("plugin_hook_done", "plugin", p.Name, "event", event, "server", handler.MCPServer, "tool", handler.MCPTool, "duration_ms", time.Since(started).Milliseconds())
	limit := hookStdoutLimit(event, len(stdin))
	truncated := len(text) > limit
	if truncated {
		text = text[:limit]
	}
	return readHookOutcome(log, p.Name, event, 0, text, truncated, limit, "")
}

func (p *Plugin) effectiveStore() *Store {
	if p != nil && p.store != nil {
		return p.store
	}
	if p != nil && strings.TrimSpace(p.StateDir) != "" {
		return NewStore(p.StateDir)
	}
	return nil
}

// runJSHandler executes an in-process moejs hook handler fn(host, input) in a short-lived VM.
// Top-level module variables do not persist across hook invocations; persistent state uses
// host.storage (js_hooks_state.json) or host.canvas.
func (p *Plugin) runJSHandler(ctx context.Context, log *slog.Logger, event string, _ Session, handler Handler, stdin []byte) Outcome {
	if log == nil {
		log = slog.Default()
	}
	var input map[string]any
	if err := json.Unmarshal(stdin, &input); err != nil {
		log.Warn("plugin_hook_js_invalid_input", "plugin", p.Name, "event", event, "entry", handler.Entry, "error", err.Error())
		return Outcome{}
	}
	values, secrets, _, cfgErr := p.effectiveStore().ResolveRuntimeConfig(ctx, p)
	if cfgErr != nil {
		log.Warn("plugin_hook_js_config_failed", "plugin", p.Name, "event", event, "entry", handler.Entry, "error", cfgErr.Error())
		return Outcome{}
	}
	exportName := handler.Export
	if exportName == "" {
		exportName = DefaultJSHookExport
	}
	var canvasStatePath, canvasSeedPath string
	if p.DataDir != "" {
		canvasStatePath = p.canvasStatePath()
	}
	if p.Canvas != nil {
		canvasSeedPath = p.canvasSeedPath()
	}
	started := time.Now()
	var store *Store
	if strings.TrimSpace(p.StateDir) != "" {
		store = NewStore(p.StateDir)
	}
	host, err := jsvm.Start(ctx, jsvm.Options{
		PluginName:        p.Name,
		PluginRoot:        p.Root,
		DataDir:           p.DataDir,
		Entry:             handler.Entry,
		RequiredHook:      exportName,
		StateFile:         "js_hooks_state.json",
		CanvasStatePath:   canvasStatePath,
		CanvasSeedPath:    canvasSeedPath,
		Config:            values,
		RedactSecrets:     secrets,
		Logger:            log.With("plugin", p.Name, "event", event, "module", handler.Entry),
		ModelsCatalogFunc: store.modelsCatalogFor(p),
		ImageOpFunc:       store.imageOpFor(p),
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			log.Warn("plugin_hook_timeout", "plugin", p.Name, "event", event, "entry", handler.Entry)
		} else if ctx.Err() == nil {
			log.Warn("plugin_hook_start_failed", "plugin", p.Name, "event", event, "entry", handler.Entry, "error", jsvm.RedactSecrets(secrets, err.Error()))
		}
		return Outcome{}
	}
	defer host.Close()

	raw, err := host.CallHookRaw(ctx, exportName, input)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			log.Warn("plugin_hook_timeout", "plugin", p.Name, "event", event, "entry", handler.Entry)
			return Outcome{}
		}
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return Outcome{}
		}
		var jsThrow *jsvm.JSThrowError
		if errors.As(err, &jsThrow) && (event == EventPreToolUse || event == EventStop) {
			reason := strings.TrimSpace(jsThrow.Message)
			if reason == "" {
				reason = strings.TrimSpace(host.Redact(err.Error()))
			}
			if reason == "" {
				reason = "a hook of the plugin " + p.Name + " blocked this"
			}
			return Outcome{Block: true, Reason: reason}
		}
		log.Warn("plugin_hook_failed", "plugin", p.Name, "event", event, "entry", handler.Entry, "error", host.Redact(err.Error()))
		return Outcome{}
	}
	log.Debug("plugin_hook_done", "plugin", p.Name, "event", event, "entry", handler.Entry, "export", exportName, "duration_ms", time.Since(started).Milliseconds())
	return interpretJSHookOutcome(log, p.Name, event, stdin, raw, host.Redact)
}

func interpretJSHookOutcome(log *slog.Logger, plugin, event string, stdin, raw []byte, redact func(string) string) Outcome {
	if redact == nil {
		redact = func(s string) string { return s }
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return Outcome{}
	}
	limit := hookStdoutLimit(event, len(stdin))
	if trimmed[0] == '{' {
		text := string(trimmed)
		truncated := len(text) > limit
		if truncated {
			text = text[:limit]
		}
		return readHookOutcomeWithRedact(log, plugin, event, 0, text, truncated, limit, "", redact)
	}
	if trimmed[0] == '"' {
		var str string
		if err := json.Unmarshal(trimmed, &str); err == nil {
			str = strings.TrimSpace(str)
			if str == "" {
				return Outcome{}
			}
			if strings.HasPrefix(str, "{") && json.Valid([]byte(str)) {
				truncated := len(str) > limit
				text := str
				if truncated {
					text = text[:limit]
				}
				return readHookOutcomeWithRedact(log, plugin, event, 0, text, truncated, limit, "", redact)
			}
			return Outcome{Context: []string{clip(redact(str), maxHookContext)}}
		}
	}
	if event == EventPreToolUse {
		return Outcome{
			InvalidInput:  true,
			InvalidReason: "JS hook must return an object, string, or null/undefined",
		}
	}
	log.Warn("plugin_hook_js_unexpected_return", "plugin", plugin, "event", event)
	return Outcome{}
}

var hookInputRefRE = regexp.MustCompile(`\$\{([A-Za-z0-9_.]+)\}`)

// fillHookInput fills ${path} in the text values of a `mcp_tool` handler's arguments from the
// hook's input: ${prompt}, ${tool_input.file_path}, ${audience.kind}. A value that is one
// reference and nothing else takes the input's own type; a path the input does not have is "".
func fillHookInput(value any, input map[string]any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = fillHookInput(item, input)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = fillHookInput(item, input)
		}
		return out
	case string:
		if m := hookInputRefRE.FindStringSubmatch(v); m != nil && m[0] == v {
			if found, ok := hookInputAt(input, m[1]); ok {
				return found
			}
			return ""
		}
		return hookInputRefRE.ReplaceAllStringFunc(v, func(ref string) string {
			found, ok := hookInputAt(input, ref[2:len(ref)-1])
			if !ok || found == nil {
				return ""
			}
			if text, ok := found.(string); ok {
				return text
			}
			data, _ := json.Marshal(found)
			return string(data)
		})
	}
	return value
}

func hookInputAt(input map[string]any, path string) (any, bool) {
	var at any = input
	for _, part := range strings.Split(path, ".") {
		fields, ok := at.(map[string]any)
		if !ok {
			return nil, false
		}
		if at, ok = fields[part]; !ok {
			return nil, false
		}
	}
	return at, true
}

// readOutcome reads a finished hook as Claude Code does: exit 2 blocks with stderr as the reason,
// another failure asks for nothing, and exit 0 prints JSON or, for the events that add context,
// plain text.
func readOutcome(log *slog.Logger, plugin, event string, code int, stdout, stderr string) Outcome {
	return readHookOutcome(log, plugin, event, code, stdout, false, 0, stderr)
}

func readHookOutcome(log *slog.Logger, plugin, event string, code int, stdout string, stdoutTruncated bool, stdoutLimit int, stderr string) Outcome {
	return readHookOutcomeWithRedact(log, plugin, event, code, stdout, stdoutTruncated, stdoutLimit, stderr, nil)
}

func readHookOutcomeWithRedact(log *slog.Logger, plugin, event string, code int, stdout string, stdoutTruncated bool, stdoutLimit int, stderr string, redact func(string) string) Outcome {
	if redact == nil {
		redact = func(s string) string { return s }
	}
	stdout, stderr = strings.TrimSpace(stdout), strings.TrimSpace(stderr)
	switch {
	case code == 2:
		if event == EventSessionStart {
			return Outcome{}
		}
		reason := redact(stderr)
		if reason == "" {
			reason = "a hook of the plugin " + plugin + " blocked this"
		}
		return Outcome{Block: true, Reason: reason}
	case code != 0:
		log.Warn("plugin_hook_failed", "plugin", plugin, "event", event, "exit_code", code, "stderr", clip(redact(stderr), 500))
		return Outcome{}
	case stdoutTruncated && event == EventPreToolUse:
		log.Warn("plugin_hook_output_truncated", "plugin", plugin, "event", event, "limit", stdoutLimit)
		if stdoutLimit > 0 {
			return Outcome{
				InvalidInput:  true,
				InvalidReason: fmt.Sprintf("hook output exceeded the %d-byte limit and was truncated", stdoutLimit),
			}
		}
		return Outcome{
			InvalidInput:  true,
			InvalidReason: "hook output exceeded the output limit and was truncated",
		}
	case stdout == "":
		return Outcome{}
	}
	var parsed hookOutput
	if !strings.HasPrefix(stdout, "{") {
		if event == EventSessionStart || event == EventUserPromptSubmit {
			return Outcome{Context: []string{clip(redact(stdout), maxHookContext)}}
		}
		return Outcome{}
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		if event == EventSessionStart || event == EventUserPromptSubmit {
			return Outcome{Context: []string{clip(redact(stdout), maxHookContext)}}
		}
		if event == EventPreToolUse {
			redactedErr := redact(err.Error())
			log.Warn("plugin_hook_invalid_json", "plugin", plugin, "event", event, "error", redactedErr)
			return Outcome{
				InvalidInput:  true,
				InvalidReason: fmt.Sprintf("malformed JSON hook output: %s", redactedErr),
			}
		}
		return Outcome{}
	}
	var spec hookSpecificOutput
	specRaw := bytes.TrimSpace(parsed.Specific)
	specPresent := len(specRaw) > 0 && !bytes.Equal(specRaw, []byte("null"))
	specValid := false
	var specErr error
	if specPresent {
		if specRaw[0] != '{' {
			specErr = errors.New("hookSpecificOutput must be a JSON object")
		} else if err := json.Unmarshal(specRaw, &spec); err != nil {
			specErr = fmt.Errorf("invalid hookSpecificOutput: %s", redact(err.Error()))
		} else {
			specValid = true
		}
	}
	var out Outcome
	for _, text := range []string{spec.AdditionalContext, parsed.AdditionalContext, parsed.AdditionalSnake} {
		if text = strings.TrimSpace(text); text != "" {
			out.Context = append(out.Context, clip(redact(text), maxHookContext))
			break
		}
	}
	if event == EventSessionStart {
		out.DisabledTools = append(out.DisabledTools, parsed.DisabledTools...)
		if specValid {
			eventName := strings.TrimSpace(spec.HookEventName)
			if eventName == "" || strings.EqualFold(eventName, EventSessionStart) {
				out.DisabledTools = append(out.DisabledTools, spec.DisabledTools...)
			}
		}
	}
	if event != EventSessionStart {
		if msg := strings.TrimSpace(parsed.SystemMessage); msg != "" && event == EventStop {
			// A stop hook's note for the user has no place to show here; the log keeps it.
			log.Info("plugin_hook_message", "plugin", plugin, "event", event, "message", clip(redact(msg), 500))
		}
		if strings.EqualFold(parsed.Decision, "block") {
			out.Block, out.Reason = true, redact(strings.TrimSpace(parsed.Reason))
		}
		if event == EventPreToolUse && specValid && strings.EqualFold(spec.PermissionDecision, "deny") {
			out.Block, out.Reason = true, redact(strings.TrimSpace(spec.PermissionDecisionReason))
		}
		if out.Block && out.Reason == "" {
			out.Reason = "a hook of the plugin " + plugin + " blocked this"
		}
		if event == EventPreToolUse && !out.Block {
			if specPresent && !specValid {
				out.InvalidInput = true
				out.InvalidReason = redact(specErr.Error())
			} else if specValid {
				eventName := strings.TrimSpace(spec.HookEventName)
				if eventName == "" || strings.EqualFold(eventName, EventPreToolUse) {
					if rawUpdated := bytes.TrimSpace(spec.UpdatedInput); len(rawUpdated) > 0 {
						var updated map[string]any
						if rawUpdated[0] != '{' || json.Unmarshal(rawUpdated, &updated) != nil || updated == nil {
							out.InvalidInput = true
							out.InvalidReason = "hookSpecificOutput.updatedInput must be a JSON object"
						} else {
							out.HasUpdatedInput = true
							out.UpdatedInput = updated
						}
					}
				}
			}
		}
	}
	return out
}

func clip(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

// limitedBuffer keeps the first limit bytes written to it (defaulting to maxHookOutput)
// and records whether any additional bytes were discarded.
type limitedBuffer struct {
	limit     int
	buf       bytes.Buffer
	truncated bool
}

func (b *limitedBuffer) maxBytes() int {
	if b.limit > 0 {
		return b.limit
	}
	return maxHookOutput
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	limit := b.maxBytes()
	room := limit - b.buf.Len()
	if room <= 0 {
		if len(p) > 0 {
			b.truncated = true
		}
		return len(p), nil
	}
	if len(p) > room {
		b.buf.Write(p[:room])
		b.truncated = true
	} else {
		b.buf.Write(p)
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string  { return b.buf.String() }
func (b *limitedBuffer) Truncated() bool { return b.truncated }
