package consolecmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/wecomchannel"
	"github.com/quailyquaily/mistermorph/internal/configsettings"
	"github.com/quailyquaily/mistermorph/internal/cron"
	"github.com/quailyquaily/mistermorph/internal/llmselect"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/outputfmt"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/secref"
	"github.com/quailyquaily/mistermorph/internal/toolparams"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/quailyquaily/mistermorph/internal/wecom"
	"github.com/quailyquaily/mistermorph/internal/workspace"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/quailyquaily/mistermorph/tools/builtin"
	"github.com/spf13/viper"
)

var wecomLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

func wecomConfigFromReader(reader *viper.Viper, enabled bool) (runtimepaths.Paths, wecom.Config) {
	paths := runtimepaths.FromReader(reader)
	confirmedChat := reader.GetBool("wecom.confirmed_chat")
	proactiveLimit := wecom.DefaultProactiveLimit
	if confirmedChat {
		proactiveLimit = 0
	}
	config := wecom.Config{
		Bot:            strings.TrimSpace(reader.GetString("wecom.bot_id")),
		Secret:         strings.TrimSpace(reader.GetString("wecom.bot_secret")),
		Enabled:        enabled,
		ConfirmedChat:  confirmedChat,
		ProactiveLimit: proactiveLimit,
		CheckOutput: func(ctx context.Context, content string) (string, error) {
			policy, err := newWeComGuard(reader, nil)
			if err != nil {
				return "", err
			}
			defer func() { _ = policy.Close() }()
			return checkWeComOutput(ctx, policy, content)
		},
	}
	return paths, config
}

// wecomTransport makes the socket side of the channel: the built-in channel-wecom plugin, with
// the credentials of wecom.*. A plugin that is switched off, or one somebody installed under its
// name, makes none: the channel then stays down and says so.
func wecomTransport(reader *viper.Viper, config wecom.Config, logger *slog.Logger) func() (wecom.Transport, error) {
	stateDir := pathutil.ResolveStateDir(reader.GetString("file_state_dir"))
	if logger == nil {
		logger = wecomLogger
	}
	return func() (wecom.Transport, error) {
		plugin, err := wecomchannel.LoadPlugin(stateDir)
		if err != nil {
			logger.Warn("wecom_transport_unavailable", "plugin", wecomchannel.PluginName, "error", err.Error())
			return nil, err
		}
		return wecomchannel.New(wecomchannel.Options{Plugin: plugin, Bot: config.Bot, Secret: config.Secret, Logger: logger})
	}
}

func prepareWeCom(reader *viper.Viper, enabled bool, logger *slog.Logger) *wecom.Runtime {
	paths, config := wecomConfigFromReader(reader, enabled)
	if !enabled && !wecom.HasState(paths.StateDir) {
		return nil
	}
	config.NewTransport = wecomTransport(reader, config, logger)
	var runtime *wecom.Runtime
	runtime = wecom.NewRuntime(paths.StateDir, config, func(ctx context.Context, req wecom.Request) (string, error) {
		if runtime.ConfirmedChat() {
			return runConfirmedChat(ctx, reader, runtime, req)
		}
		return runWeComTask(ctx, reader, paths, runtime, req)
	})
	if runtime.ConfirmedChat() {
		return runtime // Never install scheduler or proactive integrations in chat-only mode.
	}
	runtime.SetJobOptions(wecom.JobOptions{
		Store: cron.NewStore(paths.CronPath),
		Answer: func(ctx context.Context, task cron.Task) (string, error) {
			policy, err := newWeComGuard(reader, nil)
			if err != nil {
				return "", err
			}
			defer func() { _ = policy.Close() }()
			// Reminder text is the owner's saved content. No model is needed
			// to author the message or choose a recipient.
			return checkWeComOutput(ctx, policy, task.Content)
		},
	})
	return runtime
}

func newWeComClient(reader *viper.Viper, key string) (llm.Client, llmutil.ResolvedRoute, error) {
	values, err := llmutil.RuntimeValuesFromReader(reader)
	if err != nil {
		return nil, llmutil.ResolvedRoute{}, err
	}
	route, err := llmselect.ResolveMainRoute(values, llmselect.ProcessStore().Get())
	if err != nil {
		return nil, llmutil.ResolvedRoute{}, err
	}
	route = llmutil.SelectRouteCandidate(route, key)
	// Keep this channel's ambiguous inference calls off automatic fallback.
	client, err := llmutil.ClientFromConfigWithValues(route.ClientConfig, route.Values)
	return client, route, err
}

func closeWeComClient(client llm.Client) {
	if closer, ok := client.(io.Closer); ok {
		_ = closer.Close()
	}
}

func newWeComGuard(reader *viper.Viper, approvals guard.ApprovalStore) (*guard.Guard, error) {
	snapshot, err := guard.SnapshotFromReader(reader)
	if err != nil {
		return nil, err
	}
	snapshot.Config.Enabled = snapshot.Enabled
	var sink guard.AuditSink
	if snapshot.Enabled {
		sink, err = guard.NewAuditSink(snapshot)
		if err != nil {
			return nil, err
		}
	}
	return guard.New(snapshot.Config, sink, approvals), nil
}

func checkWeComOutput(ctx context.Context, policy *guard.Guard, content string) (string, error) {
	decision, err := policy.Evaluate(ctx, guard.Meta{}, guard.Action{Type: guard.ActionOutputPublish, Content: content})
	if err != nil {
		return "", err
	}
	switch decision.Decision {
	case guard.DecisionAllow:
	case guard.DecisionAllowWithRedact:
		content = decision.RedactedContent
	default:
		return "", errors.New("WeCom output blocked")
	}
	if strings.TrimSpace(content) == "" {
		return "", errors.New("empty WeCom answer")
	}
	return content, nil
}

// No agent engine, workspace resolution, tool dispatch or approval resumption.
// Only the confirmed text and prior turns of this binding reach the model.
func runConfirmedChat(ctx context.Context, reader *viper.Viper, runtime *wecom.Runtime, req wecom.Request) (string, error) {
	if err := runtime.CheckChat(ctx, req); err != nil {
		return "", err
	}
	client, route, err := newWeComClient(reader, req.ID)
	if err != nil {
		return "", err
	}
	defer closeWeComClient(client)
	policy, err := newWeComGuard(reader, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = policy.Close() }()
	if err := runtime.CheckChat(ctx, req); err != nil {
		return "", err
	}
	return replyConfirmedChat(ctx, client, route.ClientConfig.Model, policy, req)
}

func replyConfirmedChat(ctx context.Context, client llm.Client, model string, policy *guard.Guard, req wecom.Request) (string, error) {
	messages := []llm.Message{{Role: "system", Content: "You are Morph in private, text-only chat. Answer briefly in the user's language. You have no tools, computer access or other channels. Never claim to perform actions or ask for pairing or confirmation codes."}}
	// Keep recent complete messages only; never split a UTF-8 message.
	const maxTranscript = 32 << 10
	remaining := maxTranscript - len(req.Text)
	if remaining < 0 {
		return "", errors.New("WeCom message too long")
	}
	start := len(req.History)
	for start > 0 && len(req.History[start-1].Text) <= remaining {
		start--
		remaining -= len(req.History[start].Text)
	}
	for _, turn := range req.History[start:] {
		if turn.Role == "user" || turn.Role == "assistant" {
			messages = append(messages, llm.Message{Role: turn.Role, Content: turn.Text})
		}
	}
	messages = append(messages, llm.Message{Role: "user", Content: req.Text})
	result, err := client.Chat(ctx, llm.Request{Model: model, Scene: "wecom.confirmed_chat", Messages: messages, MaxRetries: 1})
	if err != nil {
		return "", err
	}
	if len(result.ToolCalls) != 0 {
		return "", errors.New("unexpected tool call in WeCom chat")
	}
	return checkWeComOutput(ctx, policy, result.Text)
}

func runWeComTask(ctx context.Context, reader *viper.Viper, paths runtimepaths.Paths, runtime *wecom.Runtime, req wecom.Request) (string, error) {
	client, route, err := newWeComClient(reader, req.ID)
	if err != nil {
		return "", err
	}
	defer closeWeComClient(client)
	policy, err := newWeComGuard(reader, runtime.Approvals(req))
	if err != nil {
		return "", err
	}
	defer func() { _ = policy.Close() }()
	resolution, err := workspace.Resolve(workspace.NewStore(paths.WorkspaceAttachmentsPath), req.Conversation, reader.GetString("workspace_dir"))
	if err != nil {
		return "", err
	}
	registry, err := wecomTools(reader, paths, resolution.WorkspaceDir, runtime, req)
	if err != nil {
		return "", err
	}

	runCtx := pathroots.WithWorkspaceDir(ctx, resolution.WorkspaceDir)
	history := make([]llm.Message, 0, len(req.History))
	for _, turn := range req.History {
		history = append(history, llm.Message{Role: turn.Role, Content: turn.Text})
	}
	spec := agent.PromptSpec{Identity: "You are Morph, a private assistant. Reply in the user's language. Use only the listed tools. Separate checked findings from estimates and state which requested checks were unavailable."}
	engine := agent.New(client, registry, agent.Config{
		DefaultModel: route.ClientConfig.Model, MaxSteps: reader.GetInt("max_steps"), MaxTokenBudget: reader.GetInt("max_token_budget"),
		ParseRetries: reader.GetInt("parse_retries"), ToolRepeatLimit: reader.GetInt("tool_repeat_limit"),
	}, spec, agent.WithLogger(wecomLogger), agent.WithEngineToolsConfig(agent.EngineToolsConfig{}), agent.WithGuard(policy),
		agent.WithHook(func(ctx context.Context, _ int, _ *agent.Context, _ *[]llm.Message) error {
			return runtime.StartAction(ctx, req, func() error { return nil })
		}))
	opts := agent.RunOptions{Model: route.ClientConfig.Model, Scene: "wecom.loop", History: history}
	var final *agent.Final
	if req.Approval != "" {
		final, _, err = engine.ResumeWithOptions(runCtx, req.Approval, opts)
	} else {
		final, _, err = engine.Run(runCtx, req.Text, opts)
	}
	if err != nil || final == nil {
		return "", err
	}
	switch final.Output.(type) {
	case agent.PendingOutput, *agent.PendingOutput:
		return "", nil
	default:
		return checkWeComOutput(ctx, policy, outputfmt.FormatFinalOutput(final))
	}
}

type wecomTool struct {
	name, description, schema string
	execute                   func(context.Context, map[string]any) (string, error)
}

func (t wecomTool) Name() string            { return t.name }
func (t wecomTool) Description() string     { return t.description }
func (t wecomTool) ParameterSchema() string { return t.schema }
func (t wecomTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	return t.execute(ctx, params)
}

func wecomString(value any) string {
	s, _ := value.(string)
	return s
}

// IsWithinDir deliberately excludes equality. Compare filesystem identities
// along both ancestor chains to cover equality and case-insensitive aliases.
func wecomSeparateDirs(a, b string) bool {
	separate := func(parent, child string) bool {
		root, err := os.Stat(parent)
		if err != nil || !root.IsDir() {
			return false
		}
		for {
			info, err := os.Stat(child)
			if err != nil || !info.IsDir() || os.SameFile(root, info) {
				return false
			}
			up := filepath.Dir(child)
			if up == child {
				return true
			}
			child = up
		}
	}
	return filepath.IsAbs(a) && filepath.IsAbs(b) && separate(a, b) && separate(b, a)
}

func wecomTools(reader *viper.Viper, paths runtimepaths.Paths, workspaceDir string, runtime *wecom.Runtime, req wecom.Request) (*tools.Registry, error) {
	registry := tools.NewRegistry()
	if runtime.ConfirmedChat() || workspaceDir == "" {
		return registry, nil
	}
	cfg, err := toolsutil.StaticRegistryConfigFromReader(reader)
	if err != nil {
		return nil, err
	}
	stateDir, err := filepath.Abs(paths.StateDir)
	if err != nil {
		return nil, err
	}
	rootDir, err := filepath.EvalSymlinks(workspaceDir)
	if err != nil {
		return nil, err
	}
	realStateDir, err := filepath.EvalSymlinks(stateDir)
	if err != nil {
		return nil, err
	}
	if !wecomSeparateDirs(rootDir, realStateDir) {
		return registry, nil
	}
	err = registry.Register(wecomTool{
		name: "read_file", description: "Read a regular file within the configured workspace.",
		schema: `{"type":"object","properties":{"file_path":{"type":"string"}},"required":["file_path"]}`,
		execute: func(ctx context.Context, params map[string]any) (string, error) {

			params, paramErr := toolparams.Normalize("read_file", params, nil)
			if paramErr != nil {
				return "", paramErr
			}
			path := strings.TrimSpace(wecomString(params["file_path"]))
			if !filepath.IsLocal(path) || path == "." {
				return "", errors.New("use a workspace-relative file path")
			}
			full, err := filepath.EvalSymlinks(filepath.Join(rootDir, path))
			if err != nil || !pathutil.IsWithinDir(rootDir, full) {
				return "", errors.New("workspace file unavailable")
			}
			if _, denied := builtin.DeniedPath(full, cfg.ReadFile.DenyPaths); denied {
				return "", errors.New("workspace file blocked by policy")
			}
			relative, err := filepath.Rel(rootDir, full)
			if err != nil {
				return "", err
			}
			root, err := os.OpenRoot(rootDir)
			if err != nil {
				return "", errors.New("workspace unavailable")
			}
			defer root.Close()
			var file *os.File
			err = runtime.StartAction(ctx, req, func() error {
				info, err := root.Stat(relative)
				if err != nil || !info.Mode().IsRegular() {
					return errors.New("workspace file unavailable")
				}
				file, err = root.Open(relative)
				return err
			})
			if err != nil {
				return "", errors.New("workspace file unavailable")
			}
			defer file.Close()
			limit := cfg.ReadFile.MaxBytes
			if limit <= 0 {
				limit = 64 << 10
			}
			raw, err := io.ReadAll(io.LimitReader(file, limit))
			return strings.ToValidUTF8(string(raw), ""), err
		},
	})
	if err != nil {
		return nil, err
	}
	if reader.GetBool("guard.enabled") && reader.GetBool("guard.approvals.enabled") && runtime.DelayedDeliveryAvailable() {
		shells := tools.NewRegistry()
		toolsutil.RegisterStaticTools(shells, cfg, map[string]bool{toolsutil.BuiltinBash: true}, nil)
		if tool, exists := shells.Get(toolsutil.BuiltinBash); exists {
			bash := tool.(*builtin.BashTool)
			bash.InjectedEnvVars = nil
			bash.DenyPaths = append(bash.DenyPaths, paths.StateDir)
			err = registry.Register(scopedWeComBash{tool: bash, runtime: runtime, request: req, root: rootDir})
		}
	}
	return registry, err
}

type scopedWeComBash struct {
	tool    *builtin.BashTool
	runtime *wecom.Runtime
	request wecom.Request
	root    string
}

func (t scopedWeComBash) Name() string { return t.tool.Name() }
func (t scopedWeComBash) Description() string {
	return "Run an explicitly approved foreground command in the workspace."
}
func (t scopedWeComBash) ParameterSchema() string {
	return `{"type":"object","properties":{"command":{"type":"string"}},"required":["command"],"additionalProperties":false}`
}

func (t scopedWeComBash) ApprovalPreview(_ context.Context, params map[string]any) (tools.ApprovalPreview, error) {

	params, paramErr := toolparams.Normalize("bash", params, nil)
	if paramErr != nil {
		return tools.ApprovalPreview{}, paramErr
	}
	cmd := strings.TrimSpace(wecomString(params["command"]))
	_, containsSecret := guard.NewRedactor(guard.RedactionConfig{Enabled: true}).RedactString(cmd)
	if len(params) != 1 || cmd == "" || len(cmd) > 1000 || containsSecret {
		return tools.ApprovalPreview{}, errors.New("the workspace command cannot be safely displayed for approval")
	}
	return tools.ApprovalPreview{Summary: "Run in the configured workspace: " + cmd}, nil
}

func (t scopedWeComBash) Execute(ctx context.Context, params map[string]any) (string, error) {
	if !tools.UserApproved(ctx) {
		return "", errors.New("this action requires approval")
	}
	if _, err := t.ApprovalPreview(ctx, params); err != nil {
		return "", err
	}
	if err := t.runtime.StartAction(ctx, t.request, func() error { return nil }); err != nil {
		return "", err
	}
	return t.tool.Execute(ctx, params)
}

func (s *server) handleWeCom(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.authState().disabled() {
		writeError(w, http.StatusForbidden, "WeCom controls require Console authentication")
		return
	}
	s.settingsWriteMu.Lock()
	defer s.settingsWriteMu.Unlock()
	var runtime *wecom.Runtime
	if s.managed != nil {
		s.managed.transitionMu.Lock()
		defer s.managed.transitionMu.Unlock()
		runtime = s.managed.wecom
	}
	if r.Method == http.MethodGet {
		result := wecom.Status{Connection: "disabled"}
		if runtime != nil {
			view, err := runtime.View(r.Context())
			if err != nil {
				writeError(w, http.StatusServiceUnavailable, "WeCom state unavailable")
				return
			}
			result = view
		}
		writeJSON(w, http.StatusOK, result)
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if runtime == nil || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeError(w, http.StatusBadRequest, "WeCom control unavailable")
		return
	}
	var input struct {
		Action    string          `json:"action"`
		Task      string          `json:"task"`
		Approval  string          `json:"approval"`
		Final     string          `json:"final"`
		Part      int             `json:"part"`
		Job       string          `json:"job"`
		Target    string          `json:"target"`
		Text      string          `json:"text"`
		Operation string          `json:"operation"`
		Code      string          `json:"code"`
		Candidate wecom.Candidate `json:"candidate"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid WeCom control")
		return
	}
	var err error
	result := map[string]any{"ok": true}
	switch input.Action {
	case "pair_code":
		// The code was sent to the WeCom chat that asked for it. Entering it
		// here only names the candidate; "confirm" is what binds an owner.
		var candidate wecom.Candidate
		if candidate, err = runtime.ValidatePairing(r.Context(), input.Code); err == nil {
			result["candidate"] = candidate
		}
	case "pair_cancel":
		runtime.CancelPairing()
	case "resend":
		err = runtime.Resend(r.Context(), input.Task, input.Final, input.Part)
	case "reconnect":
		err = runtime.Reconnect(r.Context())
	case "send_text":
		err = runtime.Direct(r.Context(), input.Operation, input.Target, input.Text)
	case "target_job":
		err = runtime.SelectJob(r.Context(), input.Job, input.Target)
	case "approve", "deny":
		err = runtime.Decide(r.Context(), input.Approval, input.Action == "approve", "console:owner")
	case "confirm":
		err = runtime.Confirm(r.Context(), input.Candidate)
	default:
		err = runtime.Control(r.Context(), input.Action, input.Task)
	}
	if err != nil {
		writeError(w, http.StatusConflict, "WeCom control unavailable")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

type wecomContactsTool struct {
	tools.Tool
	contact, target string
	deliver         wecom.ScopedSend
}

func (t wecomContactsTool) SubtaskExcluded() bool  { return true }
func (t wecomContactsTool) CodeModeExcluded() bool { return true }

func (t wecomContactsTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	contact, target := wecomString(params["contact_id"]), wecomString(params["chat_id"])
	if !strings.Contains(strings.ToLower(contact), "wecom_user:") && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(target)), "wecom:") {
		return t.Tool.Execute(ctx, params)
	}

	params, paramErr := toolparams.Normalize("contacts_send", params, nil)
	if paramErr != nil {
		return "", paramErr
	}
	text := wecomString(params["text"])
	if contact != t.contact || target != t.target || t.deliver == nil || strings.TrimSpace(text) == "" ||
		wecomString(params["path"]) != "" || wecomString(params["filename"]) != "" ||
		wecomString(params["message_base64"]) != "" || wecomString(params["reply_to"]) != "" ||
		wecomString(params["session_id"]) != "" || wecomString(params["content_type"]) != "" {
		return "", errors.New("WeCom requires one explicit private contact and matching destination from this owner request, with text only")
	}
	if err := t.deliver(ctx, text); err != nil {
		return "", errors.New("WeCom delivery unavailable")
	}
	return "Queued for the selected WeCom destination. Provider acceptance is pending.", nil
}

func (r *consoleLocalRuntime) installWeComContactSend(ctx context.Context, reg *tools.Registry, job consoleLocalTaskJob) error {
	channel := r.wecomRuntime.Load()
	tool, found := reg.Get("contacts_send")
	if channel == nil || !found || job.ResumeApprovalID != "" {
		return nil
	}
	var sender wecomContactsTool
	sender.Tool = tool
	words := strings.Fields(job.Task)
	for _, target := range words {
		handle, ok := strings.CutPrefix(target, "wecom:")
		if !ok || handle == "" || !slices.Contains(words, "wecom_user:"+handle) {
			continue
		}
		contact := "wecom_user:" + handle
		if deliver, err := channel.CaptureContactSend(ctx, job.TaskID, contact, target); err == nil {
			sender.contact, sender.target, sender.deliver = contact, target, deliver
			break
		}
	}
	if sender.deliver == nil {
		return nil
	}
	return reg.Replace(sender)
}

func validateWeComConfigUpdate(update configsettings.Update) error {
	raw, ok := update.Changes["wecom.bot_id"]
	if !ok {
		return nil
	}
	var id string
	if err := json.Unmarshal(raw, &id); err != nil {
		return errors.New("invalid WeCom Bot ID")
	}
	if id == "" {
		return nil
	}
	if _, reference := secref.ParseSingleRef(id); reference {
		return nil
	}
	if !wecom.ValidBotID(id) {
		return errors.New("invalid WeCom Bot ID")
	}
	return nil
}

// Called under settingsWriteMu before committing the settings. A disabled
// runtime cannot be reactivated by a reconnect or a failed reload.
func (s *server) applyWeComRevocation(ctx context.Context, before, after []byte) error {
	if s.managed == nil {
		return nil
	}
	s.managed.transitionMu.Lock()
	defer s.managed.transitionMu.Unlock()
	channel := s.managed.wecom
	if channel == nil || !channel.Enabled() {
		return nil
	}
	beforeSettings, err := readConsoleSettingsBytes(before)
	if err != nil {
		return err
	}
	settings, err := readConsoleSettingsBytes(after)
	if err != nil {
		return err
	}
	replaced, err := wecomChatChanged(before, after)
	if err != nil {
		return err
	}
	for _, path := range []string{"wecom.bot_id", "wecom.bot_secret"} {
		old, _ := yamlScalarAtPath(before, path)
		newValue, _ := yamlScalarAtPath(after, path)
		replaced = replaced || old != newValue
	}
	if replaced || !slices.Contains(settings.ManagedRuntimes, "wecom") {
		s.wecomPolicyPending = true
		return channel.Disable(ctx, replaced)
	}
	password := func(raw []byte) bool {
		plain, _ := yamlScalarAtPath(raw, "console.password")
		hash, _ := yamlScalarAtPath(raw, "console.password_hash")
		return consolePasswordConfigured(plain, hash)
	}
	if (beforeSettings.Guard.Enabled && !settings.Guard.Enabled) ||
		(beforeSettings.Guard.Redaction.Enabled && !settings.Guard.Redaction.Enabled) ||
		(password(before) && !password(after)) {
		s.wecomPolicyPending = true
		return channel.Disable(ctx, false)
	}
	return nil
}

// Caller holds settingsWriteMu. Compare the effective reload configuration
// against the live WeCom runtime and stop/revoke any affected authority before
// preparing other runtimes, whose preparation can fail.
func (s *server) revokeWeComForReload(ctx context.Context, reader *viper.Viper) {
	if s.managed == nil || reader == nil {
		return
	}
	s.managed.transitionMu.Lock()
	defer s.managed.transitionMu.Unlock()
	s.managed.mu.Lock()
	channel := s.managed.wecom
	oldReader := s.managed.configReader
	s.managed.mu.Unlock()
	if channel == nil || !channel.Enabled() {
		return
	}
	enabled := false
	if kinds, err := managedRuntimeKindsFromReader(reader); err == nil {
		enabled = slices.Contains(kinds, "wecom")
	} else {
		for _, raw := range reader.GetStringSlice("console.managed_runtimes") {
			if strings.EqualFold(strings.TrimSpace(raw), "wecom") {
				enabled = true
				break
			}
		}
	}
	nextPaths, nextCfg := wecomConfigFromReader(reader, enabled)
	disable, unpair := channel.RevocationFor(nextCfg)
	if oldReader != nil {
		oldPaths := runtimepaths.FromReader(oldReader)
		if oldPaths.StateDir != nextPaths.StateDir {
			disable = true
		}
		if oldReader.GetBool("tools.bash.enabled") && !reader.GetBool("tools.bash.enabled") {
			disable = true
		}
		if oldReader.GetBool("guard.approvals.enabled") && !reader.GetBool("guard.approvals.enabled") {
			disable = true
		}
		if (oldReader.GetBool("guard.enabled") && !reader.GetBool("guard.enabled")) ||
			(oldReader.GetBool("guard.redaction.enabled") && !reader.GetBool("guard.redaction.enabled")) {
			disable = true
		}
		if !channel.ConfirmedChat() && resolvedWeComWorkspaceDir(oldReader) != resolvedWeComWorkspaceDir(reader) {
			disable = true
		}
		if !channel.ConfirmedChat() && wecomToolPolicyChanged(oldReader, reader) {
			disable = true
		}
	}
	if disable {
		s.wecomPolicyPending = true
		_ = channel.Disable(ctx, unpair)
	}
}

func resolvedWeComWorkspaceDir(reader *viper.Viper) string {
	if reader == nil {
		return ""
	}
	raw := strings.TrimSpace(reader.GetString("workspace_dir"))
	if raw == "" {
		return ""
	}
	expanded := pathutil.ExpandHomePath(raw)
	if abs, err := filepath.Abs(expanded); err == nil {
		expanded = abs
	}
	if real, err := filepath.EvalSymlinks(expanded); err == nil {
		return real
	}
	return filepath.Clean(expanded)
}

func wecomToolPolicyChanged(oldReader, nextReader *viper.Viper) bool {
	if oldReader.GetInt64("tools.read_file.max_bytes") != nextReader.GetInt64("tools.read_file.max_bytes") {
		return true
	}
	if !slices.Equal(oldReader.GetStringSlice("tools.read_file.deny_paths"), nextReader.GetStringSlice("tools.read_file.deny_paths")) {
		return true
	}
	if !slices.Equal(oldReader.GetStringSlice("tools.bash.deny_paths"), nextReader.GetStringSlice("tools.bash.deny_paths")) {
		return true
	}
	if oldReader.GetBool("tools.bash.elevation.enabled") && !nextReader.GetBool("tools.bash.elevation.enabled") {
		return true
	}
	if oldReader.GetDuration("tools.bash.timeout") != nextReader.GetDuration("tools.bash.timeout") {
		return true
	}
	if oldReader.GetInt("tools.bash.max_output_bytes") != nextReader.GetInt("tools.bash.max_output_bytes") {
		return true
	}
	if !slices.Equal(oldReader.GetStringSlice("tools.bash.path_extra"), nextReader.GetStringSlice("tools.bash.path_extra")) {
		return true
	}
	return false
}

// Caller holds settingsWriteMu. When the reload configuration cannot be loaded
// or validated, the new WeCom policy cannot be determined: disable the old
// runtime across every mode so stale authority cannot continue serving.
func (s *server) disableWeComForReloadFailure(ctx context.Context) {
	if s.managed == nil {
		return
	}
	s.managed.transitionMu.Lock()
	defer s.managed.transitionMu.Unlock()
	s.managed.mu.Lock()
	channel := s.managed.wecom
	s.managed.mu.Unlock()
	if channel == nil || !channel.Enabled() {
		return
	}
	s.wecomPolicyPending = true
	_ = channel.Disable(ctx, false)
}

// Compare parsed values (including the absent=false default), not YAML
// formatting. Runtime initialization separately fences effective mode changes.
func wecomChatChanged(before, after []byte) (bool, error) {
	mode := func(raw []byte) (bool, error) {
		v := viper.New()
		v.SetConfigType("yaml")
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := v.ReadConfig(bytes.NewReader(raw)); err != nil {
				return false, err
			}
		}
		return v.GetBool("wecom.confirmed_chat"), nil
	}
	previous, err := mode(before)
	if err != nil {
		return false, err
	}
	next, err := mode(after)
	return previous != next, err
}
