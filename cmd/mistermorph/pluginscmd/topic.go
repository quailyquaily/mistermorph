package pluginscmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/localconsole"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/spf13/cobra"
)

const topicOrchestrationCallTimeout = 20 * time.Second

func newTopicCmd() *cobra.Command {
	var pluginFlag string
	cmd := &cobra.Command{
		Use:   "topic",
		Short: "Create, message, inspect, read, and stop Console conversations from an orchestration plugin",
		Long: "Multi-topic orchestration interface for plugins declaring `\"capabilities\": [\"orchestration\"]`.\n" +
			"Connects to the running local Console runtime and outputs clean JSON on stdout.\n" +
			"The calling plugin defaults to $" + plugins.EnvPluginName + ", which plugin hooks and canvas action commands receive automatically.",
		SilenceUsage: true,
	}
	cmd.PersistentFlags().StringVar(&pluginFlag, "plugin", "", "Calling plugin name (default: $"+plugins.EnvPluginName+").")

	resolvePlugin := func() (string, error) {
		name := strings.TrimSpace(pluginFlag)
		if name == "" {
			name = strings.TrimSpace(os.Getenv(plugins.EnvPluginName))
		}
		if name == "" {
			name = strings.TrimSpace(os.Getenv("MISTERMORPH_PLUGIN"))
		}
		if name == "" {
			return "", errors.New("missing plugin identity: pass --plugin <name> or set $" + plugins.EnvPluginName)
		}
		return name, nil
	}

	cmd.AddCommand(
		newTopicCreateCmd(resolvePlugin),
		newTopicSendCmd(resolvePlugin),
		newTopicStatusCmd(resolvePlugin),
		newTopicReadCmd(resolvePlugin),
		newTopicStopCmd(resolvePlugin),
	)
	for _, sub := range cmd.Commands() {
		sub.SilenceUsage = true
	}
	return cmd
}

func callTopicOrchestration(ctx context.Context, out io.Writer, method, route string, payload any) error {
	conn, found, err := localconsole.Load(stateDir())
	if err != nil {
		return err
	}
	if !found {
		return errors.New("no local Console is running")
	}
	callCtx, cancel := context.WithTimeout(ctx, topicOrchestrationCallTimeout)
	defer cancel()
	status, body, err := conn.Call(callCtx, method, route, payload)
	if err != nil {
		return err
	}
	trimmed := bytes.TrimSpace(body)
	if status < 200 || status > 299 {
		var errBody struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		if json.Unmarshal(trimmed, &errBody) == nil && (errBody.Error != "" || errBody.Code != "") {
			if errBody.Code != "" && errBody.Error != "" {
				return fmt.Errorf("%s: %s (HTTP %d)", errBody.Code, errBody.Error, status)
			}
			if errBody.Code != "" {
				return fmt.Errorf("%s (HTTP %d)", errBody.Code, status)
			}
			return fmt.Errorf("%s (HTTP %d)", errBody.Error, status)
		}
		return fmt.Errorf("Console orchestration request failed (HTTP %d): %s", status, string(trimmed))
	}
	if len(trimmed) == 0 {
		return errors.New("Console orchestration request returned an empty JSON response")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, trimmed); err != nil {
		return fmt.Errorf("Console orchestration request returned invalid JSON: %w", err)
	}
	_, err = fmt.Fprintln(out, compact.String())
	return err
}

func newTopicCreateCmd(resolvePlugin func() (string, error)) *cobra.Command {
	var (
		title         string
		task          string
		workspaceDir  string
		worktree      string
		coder         string
		role          string
		modelProfile  string
		originSession string
		attachPlugins []string
		attachAlias   []string
	)
	cmd := &cobra.Command{
		Use:   "create [task]",
		Short: "Create a Console conversation (optionally in an isolated worktree and/or submitting an initial task)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pluginName, err := resolvePlugin()
			if err != nil {
				return err
			}
			if strings.TrimSpace(title) == "" {
				return errors.New("--title is required")
			}
			taskText := strings.TrimSpace(task)
			if taskText == "" && len(args) == 1 {
				taskText = strings.TrimSpace(args[0])
			}
			mergedAttach := append([]string(nil), attachPlugins...)
			mergedAttach = append(mergedAttach, attachAlias...)
			req := plugins.OrchestrationCreateRequest{
				Plugin:        pluginName,
				Title:         strings.TrimSpace(title),
				Task:          taskText,
				Workspace:     strings.TrimSpace(workspaceDir),
				Worktree:      strings.TrimSpace(worktree),
				Coder:         strings.TrimSpace(coder),
				Role:          strings.TrimSpace(role),
				ModelProfile:  strings.TrimSpace(modelProfile),
				OriginSession: strings.TrimSpace(originSession),
				AttachPlugins: mergedAttach,
			}
			return callTopicOrchestration(cmd.Context(), cmd.OutOrStdout(), http.MethodPost, "/plugins/orchestration/topics", req)
		},
	}
	cmd.Flags().StringVar(&title, "title", "", "Conversation title (required).")
	cmd.Flags().StringVar(&task, "task", "", "Optional initial task to submit immediately.")
	cmd.Flags().StringVar(&workspaceDir, "workspace", "", "Optional workspace directory to attach.")
	cmd.Flags().StringVar(&worktree, "worktree", "", "Workspace worktree mode: 'inherit' (default) or 'new'.")
	cmd.Flags().StringVar(&coder, "coder", "", "Optional direct coding CLI backend ('codex', 'claude', 'agy', 'grok', 'copilot', 'muse').")
	cmd.Flags().StringVar(&role, "role", "", "Optional role reference (e.g. 'plugin:<plugin>/<role>').")
	cmd.Flags().StringVar(&modelProfile, "model-profile", "", "Optional LLM model profile name.")
	cmd.Flags().StringVar(&originSession, "origin-session", "", "Optional origin session key (e.g. 'console:_solo').")
	cmd.Flags().StringSliceVar(&attachPlugins, "attach-plugin", nil, "Plugin name(s) to attach to the created topic.")
	cmd.Flags().StringSliceVar(&attachAlias, "attach-plugins", nil, "Comma-separated plugin name(s) to attach to the created topic.")
	return cmd
}

func newTopicSendCmd(resolvePlugin func() (string, error)) *cobra.Command {
	var (
		session      string
		sessionID    string
		textFlag     string
		onlyIfIdleMS int
	)
	cmd := &cobra.Command{
		Use:   "send [text]",
		Short: "Send a message to a Console conversation (optionally gated by an atomic idle doorbell window)",
		RunE: func(cmd *cobra.Command, args []string) error {
			pluginName, err := resolvePlugin()
			if err != nil {
				return err
			}
			sess := strings.TrimSpace(session)
			if sess == "" {
				sess = strings.TrimSpace(sessionID)
			}
			if sess == "" {
				return errors.New("--session is required")
			}
			text := strings.TrimSpace(textFlag)
			if text == "" && len(args) > 0 {
				text = strings.TrimSpace(strings.Join(args, " "))
			}
			if text == "" {
				data, readErr := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 1<<20))
				if readErr != nil {
					return readErr
				}
				text = strings.TrimSpace(string(data))
			}
			if text == "" {
				return errors.New("nothing to send")
			}
			req := plugins.OrchestrationSendRequest{
				Plugin:       pluginName,
				SessionID:    sess,
				Text:         text,
				OnlyIfIdleMS: onlyIfIdleMS,
			}
			return callTopicOrchestration(cmd.Context(), cmd.OutOrStdout(), http.MethodPost, "/plugins/orchestration/send", req)
		},
	}
	cmd.Flags().StringVar(&session, "session", "", "Target conversation session key ('console:<topic_id>').")
	cmd.Flags().StringVar(&sessionID, "session-id", "", "Alias for --session.")
	cmd.Flags().StringVar(&textFlag, "text", "", "Message text to send (defaults to positional args or stdin).")
	cmd.Flags().IntVar(&onlyIfIdleMS, "only-if-idle-ms", 0, "Only deliver if idle with no active/waiting task and settled for at least this many milliseconds.")
	return cmd
}

func newTopicStatusCmd(resolvePlugin func() (string, error)) *cobra.Command {
	var (
		sessionsFlag []string
		sessionFlag  []string
	)
	cmd := &cobra.Command{
		Use:   "status [session_id...]",
		Short: "Inspect execution state, waiting summaries, workspace, and token spend for up to 128 conversations",
		RunE: func(cmd *cobra.Command, args []string) error {
			pluginName, err := resolvePlugin()
			if err != nil {
				return err
			}
			var sessions []string
			for _, list := range [][]string{sessionFlag, sessionsFlag, args} {
				for _, item := range list {
					if trimmed := strings.TrimSpace(item); trimmed != "" {
						sessions = append(sessions, trimmed)
					}
				}
			}
			if len(sessions) == 0 {
				return errors.New("at least one session is required (pass positional session IDs or --session)")
			}
			req := plugins.OrchestrationStatusRequest{
				Plugin:   pluginName,
				Sessions: sessions,
			}
			return callTopicOrchestration(cmd.Context(), cmd.OutOrStdout(), http.MethodPost, "/plugins/orchestration/status", req)
		},
	}
	cmd.Flags().StringSliceVar(&sessionFlag, "session", nil, "Conversation session key(s) to inspect.")
	cmd.Flags().StringSliceVar(&sessionsFlag, "sessions", nil, "Comma-separated conversation session key(s) to inspect.")
	return cmd
}

func newTopicReadCmd(resolvePlugin func() (string, error)) *cobra.Command {
	var (
		session   string
		sessionID string
		limit     int
	)
	cmd := &cobra.Command{
		Use:   "read [session_id]",
		Short: "Read recent secret-redacted user/assistant messages from a Console conversation",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pluginName, err := resolvePlugin()
			if err != nil {
				return err
			}
			sess := strings.TrimSpace(session)
			if sess == "" {
				sess = strings.TrimSpace(sessionID)
			}
			if sess == "" && len(args) == 1 {
				sess = strings.TrimSpace(args[0])
			}
			if sess == "" {
				return errors.New("--session is required")
			}
			if limit <= 0 {
				return errors.New("--limit must be positive")
			}
			q := url.Values{}
			q.Set("plugin", pluginName)
			q.Set("session_id", sess)
			q.Set("limit", strconv.Itoa(limit))
			return callTopicOrchestration(cmd.Context(), cmd.OutOrStdout(), http.MethodGet, "/plugins/orchestration/messages?"+q.Encode(), nil)
		},
	}
	cmd.Flags().StringVar(&session, "session", "", "Target conversation session key ('console:<topic_id>').")
	cmd.Flags().StringVar(&sessionID, "session-id", "", "Alias for --session.")
	cmd.Flags().IntVar(&limit, "limit", plugins.OrchestrationDefaultReadLim, "Maximum number of recent messages to return (max 100).")
	return cmd
}

func newTopicStopCmd(resolvePlugin func() (string, error)) *cobra.Command {
	var (
		session   string
		sessionID string
	)
	cmd := &cobra.Command{
		Use:   "stop [session_id]",
		Short: "Stop any active run or direct-coder turn in a Console conversation",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pluginName, err := resolvePlugin()
			if err != nil {
				return err
			}
			sess := strings.TrimSpace(session)
			if sess == "" {
				sess = strings.TrimSpace(sessionID)
			}
			if sess == "" && len(args) == 1 {
				sess = strings.TrimSpace(args[0])
			}
			if sess == "" {
				return errors.New("--session is required")
			}
			req := plugins.OrchestrationStopRequest{
				Plugin:    pluginName,
				SessionID: sess,
			}
			return callTopicOrchestration(cmd.Context(), cmd.OutOrStdout(), http.MethodPost, "/plugins/orchestration/stop", req)
		},
	}
	cmd.Flags().StringVar(&session, "session", "", "Target conversation session key ('console:<topic_id>').")
	cmd.Flags().StringVar(&sessionID, "session-id", "", "Alias for --session.")
	return cmd
}
