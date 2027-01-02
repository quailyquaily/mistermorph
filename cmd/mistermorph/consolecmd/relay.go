package consolecmd

import (
	"context"
	"crypto/subtle"
	"errors"
	"github.com/quailyquaily/mistermorph/internal/larklegacy"
	"github.com/quailyquaily/mistermorph/internal/mixinlegacy"
	"github.com/quailyquaily/mistermorph/internal/slacklegacy"
	"net/http"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/agentlink"
	"github.com/quailyquaily/mistermorph/internal/codexauth"
	"github.com/quailyquaily/mistermorph/internal/configrevision"
	"github.com/quailyquaily/mistermorph/internal/configsettings"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/linelegacy"
	"github.com/quailyquaily/mistermorph/internal/pluginimage"
	"github.com/quailyquaily/mistermorph/internal/pluginreader"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/pluginservice"
	"github.com/quailyquaily/mistermorph/internal/plugintools"
	"github.com/quailyquaily/mistermorph/internal/pricingutil"
	"github.com/quailyquaily/mistermorph/internal/relaytunnel"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/telegramlegacy"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/quailyquaily/mistermorph/internal/wechatlegacy"
	"github.com/quailyquaily/mistermorph/internal/whatsapplegacy"
	"github.com/quailyquaily/mistermorph/llm"
)

func (s *server) configuredRuntimeAuthToken() string {
	if s == nil || s.localRuntime == nil {
		return ""
	}
	reader := s.localRuntime.currentConfigReader()
	if reader == nil {
		return ""
	}
	return strings.TrimSpace(reader.GetString("server.auth_token"))
}

func (s *server) localInstanceID() string {
	if s == nil || strings.TrimSpace(s.cfg.stateDir) == "" {
		return ""
	}
	id, err := agentlink.LoadOrCreateInstanceID(s.cfg.stateDir)
	if err != nil {
		return ""
	}
	return id
}

func (s *server) registerConsoleOwnedSettingsRoutes(
	target *http.ServeMux,
	prefix string,
	authorize func(http.HandlerFunc) http.HandlerFunc,
) {
	codexAuthHandler := codexauth.NewHTTPHandler(codexauth.HTTPHandlerOptions{
		StateDir:   s.cfg.stateDir,
		SetDefault: s.setCodexAsDefaultLLM,
	})
	pluginsHandler := plugins.NewHTTPHandler(plugins.HTTPHandlerOptions{
		StateDir:  s.cfg.stateDir,
		Active:    func() bool { return runtimepaths.FromReader(s.currentRuntimeConfigReader()).PluginsDir != "" },
		StartTask: s.startPluginCanvasTask,
		ModelsCatalog: func(_ context.Context) (any, error) {
			reader := s.currentRuntimeConfigReader()
			pricingFile := ""
			configPath := ""
			if reader != nil {
				pricingFile = reader.GetString("llm.pricing_file")
				configPath = strings.TrimSpace(reader.GetString("config"))
				if configPath == "" {
					configPath = strings.TrimSpace(reader.ConfigFileUsed())
				}
			}
			catalog, _, err := pricingutil.LoadCatalog(pricingFile, configPath)
			if err != nil {
				return nil, err
			}
			return llm.BuildPricedCatalog(catalog), nil
		},
		ImageOp: pluginimage.CanvasImageOp(func(_ *plugins.Plugin) pluginimage.RouteStatus {
			reader := s.currentRuntimeConfigReader()
			if reader == nil {
				return pluginimage.RouteStatus{}
			}
			imgCfg := toolsutil.LoadImageToolsRegisterConfigFromReader(reader)
			return pluginimage.RouteStatus{
				Configured: imgCfg.Configured && strings.TrimSpace(imgCfg.Model) != "",
				Profile:    imgCfg.Profile,
				Provider:   imgCfg.Provider,
				Model:      imgCfg.Model,
			}
		}),
		LegacyConfigKeys: func(p *plugins.Plugin) []string {
			if slacklegacy.IsBuiltin(p) {
				return slacklegacy.FallbackKeys(s.currentRuntimeConfigReader(), plugins.NewStore(s.cfg.stateDir), p)
			}
			if larklegacy.IsBuiltin(p) {
				return larklegacy.FallbackKeys(s.currentRuntimeConfigReader(), plugins.NewStore(s.cfg.stateDir), p)
			}
			if linelegacy.IsBuiltin(p) {
				return linelegacy.FallbackKeys(s.currentRuntimeConfigReader(), plugins.NewStore(s.cfg.stateDir), p)
			}
			return whatsapplegacy.FallbackKeys(s.currentRuntimeConfigReader(), p)
		},
		Workspace: daemonruntime.PluginCanvasWorkspace(func(ctx context.Context, topicID string) (daemonruntime.WorkspaceResolution, error) {
			if s.localRuntime == nil {
				return daemonruntime.WorkspaceResolution{}, errors.New("the console runtime is not running")
			}
			return s.localRuntime.workspaceForTopic(ctx, topicID, s.currentRuntimeConfigReader().GetString("workspace_dir"))
		}),
		ConfigFallback: func(ctx context.Context, store *plugins.Store, p *plugins.Plugin) map[string]any {
			// Lark's allowlist, group mode and API address may still be where the Go runtime read
			// them: the page shows, and saves over, the values the channel runs with.
			if larklegacy.IsBuiltin(p) {
				return larklegacy.ConfigFallback(store, p, s.currentRuntimeConfigReader())
			}
			if wechatlegacy.IsBuiltin(p) {
				return wechatlegacy.ConfigFallback(s.currentRuntimeConfigReader(), store, p)
			}
			if mixinlegacy.IsBuiltin(p) {
				return mixinlegacy.ConfigFallback(store, p, s.currentRuntimeConfigReader())
			}
			return telegramlegacy.ConfigFallback(ctx, store, p, s.currentRuntimeConfigReader())
		},
		AfterLogout: s.clearLegacyChannelLogin,
		OnChange: func() {
			if stateDir := strings.TrimSpace(s.cfg.stateDir); stateDir != "" {
				if mgr := pluginreader.For(stateDir); mgr != nil {
					mgr.Close()
				}
				if runtimepaths.FromReader(s.currentRuntimeConfigReader()).PluginsDir != "" {
					pluginservice.For(stateDir).Reconcile(context.Background(), s.logger())
				} else {
					pluginservice.For(stateDir).Close()
					plugintools.For(stateDir).Close()
				}
			}
			go s.reloadManagedRuntimesForLogin()
		},
	})
	register := func(path string, handler http.HandlerFunc) {
		target.HandleFunc(prefix+path, authorize(handler))
	}
	register("/auth/codex/status", codexAuthHandler.Status)
	register("/auth/codex/refresh", codexAuthHandler.Refresh)
	register("/auth/codex/login/start", codexAuthHandler.LoginStart)
	register("/auth/codex/login/poll", codexAuthHandler.LoginPoll)
	register("/auth/codex/logout", codexAuthHandler.Logout)
	register("/auth/xai/status", s.handleXAIAuthStatus)
	register("/auth/xai/login/start", s.handleXAIAuthLoginStart)
	register("/auth/xai/login/poll", s.handleXAIAuthLoginPoll)
	register("/auth/xai/logout", s.handleXAIAuthLogout)
	register("/settings/agent", s.handleAgentSettings)
	register("/settings/agent/models", s.handleAgentSettingsModels)
	register("/settings/agent/test", s.handleAgentSettingsTest)
	register("/settings/agent/skills", s.handleAgentSkills)
	register("/settings/agent/skills/detail", s.handleAgentSkillDetail)
	register("/settings/agent/skills/dir", s.handleAgentSkillDir)
	register("/settings/agent/skills/file", s.handleAgentSkillFile)
	register("/settings/agent/skills/store", s.handleAgentSkillStore)
	register("/settings/agent/skills/remove", s.handleAgentSkillRemove)
	register("/settings/agent/skills/update", s.handleAgentSkillUpdate)
	register("/topics/{topic_id}/skill-suggestions", s.handleTopicSkillSuggestions)
	register("/skill-suggestions/{id}/accept", s.handleSkillSuggestionAccept)
	register("/skill-suggestions/{id}/dismiss", s.handleSkillSuggestionDismiss)
	for path, serve := range pluginsHandler.Routes() {
		register(path, serve)
	}
	register("/settings/console", s.handleConsoleSettings)
	register("/settings/console/relay-status", s.handleConsoleRelayStatus)
	register("/settings/system", s.handleSystemSettings)
	register("/settings/auto-update", s.handleAutoUpdateSettings)
	register("/settings/auto-update/check", s.handleAutoUpdateCheck)
	register("/setup/integrity", s.handleSetupIntegrity)
	register("/setup/file", s.handleSetupRepairFile)
	register("/setup/secret", s.handleSetupRepairSecret)
}

type legacyRuntimeContextKey struct{}

func withLegacyRuntimeRequest(r *http.Request) *http.Request {
	if r == nil {
		return nil
	}
	return r.WithContext(context.WithValue(r.Context(), legacyRuntimeContextKey{}, true))
}

func isLegacyRuntimeRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	v, _ := r.Context().Value(legacyRuntimeContextKey{}).(bool)
	return v
}

// incomingRuntimeHandler serves the Console's own /runtime API to external Consoles (both directly
// under /runtime/ and over an outbound relay tunnel). Requests are refused with 404 while
// server.auth_token is unset, and authenticated solely against the configured server.auth_token.
func (s *server) incomingRuntimeHandler() http.Handler {
	runtimeFallback := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := s.localRuntime.currentHandler()
		if current == nil {
			http.Error(w, "runtime is unavailable", http.StatusServiceUnavailable)
			return
		}
		current.ServeHTTP(w, r)
	})
	runtimeAuthorize := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			got, ok := bearerToken(r)
			want := s.configuredRuntimeAuthToken()
			if !ok || want == "" || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			next(w, r)
		}
	}
	runtimeHandler := http.NewServeMux()
	s.registerConsoleOwnedSettingsRoutes(runtimeHandler, "", runtimeAuthorize)
	runtimeHandler.HandleFunc("/stream/ws", runtimeAuthorize(s.handleRuntimeStreamWebSocket))
	if s.agentLink != nil {
		// Served here rather than by the generation handler, which a long-lived stream would hold.
		runtimeHandler.Handle(agentlink.WebSocketPath, s.agentLink.node.WebSocketHandler(func(r *http.Request) bool {
			got, ok := bearerToken(r)
			want := s.configuredRuntimeAuthToken()
			return ok && want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
		}))
	}
	runtimeHandler.Handle("/", runtimeFallback)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.configuredRuntimeAuthToken() == "" {
			http.NotFound(w, r)
			return
		}
		runtimeHandler.ServeHTTP(w, withLegacyRuntimeRequest(r))
	})
}

func (s *server) relayConfigFromReader(r interface {
	GetBool(string) bool
	GetString(string) string
}) relaytunnel.Config {
	if s == nil || r == nil {
		return relaytunnel.Config{}
	}
	return relaytunnel.Config{
		Enabled:               r.GetBool("server.relay.enabled"),
		RelayURL:              strings.TrimSpace(r.GetString("server.relay.url")),
		RelayToken:            strings.TrimSpace(r.GetString("server.relay.token")),
		EndpointID:            strings.TrimSpace(r.GetString("server.relay.endpoint_id")),
		DefaultEndpointID:     s.localInstanceID(),
		RuntimeAuthConfigured: strings.TrimSpace(r.GetString("server.auth_token")) != "",
	}
}

func (s *server) startRelayTunnel(ctx context.Context) {
	if s == nil || s.localRuntime == nil {
		return
	}
	if s.relayTunnel == nil {
		s.relayTunnel = relaytunnel.NewSupervisor(s.incomingRuntimeHandler(), s.logger())
	}
	s.syncRelayTunnel(s.currentRuntimeConfigReader())
	s.endpointWorkersWG.Add(1)
	go func() {
		defer s.endpointWorkersWG.Done()
		<-ctx.Done()
		s.relayTunnel.Close()
	}()
}

func (s *server) syncRelayTunnel(r interface {
	GetBool(string) bool
	GetString(string) string
}) {
	if s == nil || s.relayTunnel == nil || r == nil {
		return
	}
	s.relayTunnel.Update(s.relayConfigFromReader(r))
}

// syncRelayTunnelFromSavedConfig points the tunnel at the config just written, so that a status
// read right after a save is about the saved settings and not about the ones they replaced (a
// wrong token's error, say). The config poller's reload syncs again; an unchanged config is a
// no-op there. The caller holds settingsWriteMu.
func (s *server) syncRelayTunnelFromSavedConfig() {
	if s == nil || s.relayTunnel == nil || strings.TrimSpace(s.cfg.configPath) == "" {
		return
	}
	reader, err := loadConsoleRuntimeConfig(s.cfg.configPath, s.cfg.runtimeOverrides)
	if err != nil {
		// The reload fails the same way and leaves the tunnel as it is; its live status stays true.
		s.logger().Warn("console_relay_sync_after_save_failed", "error", err.Error())
		return
	}
	s.syncRelayTunnel(reader)
}

func (s *server) relayStatusFromConfigView(view configsettings.ViewPayload) relaytunnel.Status {
	instanceID := s.localInstanceID()
	enabled, _ := view.Values["server.relay.enabled"].(bool)
	rawURL, _ := view.Values["server.relay.url"].(string)
	rawEndpointID, _ := view.Values["server.relay.endpoint_id"].(string)
	authConfigured := view.FieldStates["server.auth_token"].Configured
	tokenConfigured := view.FieldStates["server.relay.token"].Configured

	resolvedID := strings.TrimSpace(rawEndpointID)
	if resolvedID == "" {
		resolvedID = instanceID
	}
	normalizedURL, urlErr := relaytunnel.NormalizeRelayURL(rawURL)
	var externalURL string
	if urlErr == nil && normalizedURL != "" && relaytunnel.ValidEndpointID(resolvedID) {
		externalURL, _ = relaytunnel.ExternalRuntimeURL(normalizedURL, resolvedID)
	}

	out := relaytunnel.Status{
		Enabled:     enabled,
		State:       relaytunnel.StateDisabled,
		EndpointID:  resolvedID,
		EndpointURL: externalURL,
		InstanceID:  instanceID,
	}
	if !enabled {
		return out
	}

	switch {
	case !authConfigured:
		out.State = relaytunnel.StateError
		out.Error = "Incoming access token (server.auth_token) is required before enabling the relay tunnel"
		return out
	case urlErr != nil:
		out.State = relaytunnel.StateError
		out.Error = urlErr.Error()
		return out
	case normalizedURL == "":
		out.State = relaytunnel.StateError
		out.Error = "Relay server URL is required"
		return out
	case !tokenConfigured:
		out.State = relaytunnel.StateError
		out.Error = "Relay token is required"
		return out
	case strings.TrimSpace(rawEndpointID) != "":
		if _, err := relaytunnel.NormalizeEndpointID(rawEndpointID); err != nil {
			out.State = relaytunnel.StateError
			out.Error = err.Error()
			return out
		}
	}
	if !relaytunnel.ValidEndpointID(resolvedID) {
		out.State = relaytunnel.StateError
		out.Error = "Endpoint ID is required"
		return out
	}

	if s != nil && s.relayTunnel != nil {
		live := s.relayTunnel.Status()
		if live.Enabled && live.EndpointURL == externalURL && (live.State == relaytunnel.StateConnected || live.State == relaytunnel.StateError || live.State == relaytunnel.StateConnecting) {
			if live.InstanceID == "" {
				live.InstanceID = instanceID
			}
			return live
		}
	}
	out.State = relaytunnel.StateConnecting
	return out
}

func (s *server) handleConsoleRelayStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s != nil && s.relayTunnel != nil {
		st := s.relayTunnel.Status()
		if st.InstanceID == "" {
			st.InstanceID = s.localInstanceID()
		}
		writeJSON(w, http.StatusOK, st)
		return
	}
	configPath, err := resolveConsoleConfigPath()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	snapshot, err := configrevision.Read(configPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	configView, err := configsettings.View(snapshot.Data, configsettings.ConsoleFields())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	configsettings.ApplyRuntimeOverrides(&configView, s.cfg.runtimeOverrides)
	writeJSON(w, http.StatusOK, s.relayStatusFromConfigView(configView))
}

// clearLegacyChannelLogin runs after a channel plugin's sign-out. WeChat's bot may be one an older
// version's QR login left in the config file (wechat.bot_token, wechat.bot_id, wechat.base_url),
// which would stand in for the plugin's cleared token: it is removed too, and the config read
// again at once, so that the page and the runtimes see the bot gone.
func (s *server) clearLegacyChannelLogin(ctx context.Context, p *plugins.Plugin) error {
	if !wechatlegacy.IsBuiltin(p) {
		return nil
	}
	configPath, err := resolveConsoleConfigPath()
	if err != nil {
		return err
	}
	s.settingsWriteMu.Lock()
	changed, err := wechatlegacy.SignOutOverHTTP(ctx, p, nil, configPath, s.secretStore)
	s.settingsWriteMu.Unlock()
	if changed {
		if reloadErr := s.reloadRuntimeConfig(); reloadErr != nil {
			// The config poller reads the file again on its next tick.
			s.logger().Warn("console_reload_after_wechat_logout_failed", "error", reloadErr.Error())
		}
	}
	// A bot token the environment still gives is said, not passed over as a sign-out done.
	return err
}

// reloadManagedRuntimesForLogin restarts the managed runtimes after a login or plugin configuration
// changed outside config, which the config poller would not notice.
func (s *server) reloadManagedRuntimesForLogin() {
	if s.managed == nil {
		return
	}
	s.settingsWriteMu.Lock()
	defer s.settingsWriteMu.Unlock()
	if err := s.managed.ReloadConfig(s.currentRuntimeConfigReader()); err != nil {
		s.logger().Warn("managed_runtime_reload_after_login_failed", "error", err.Error())
	}
}
