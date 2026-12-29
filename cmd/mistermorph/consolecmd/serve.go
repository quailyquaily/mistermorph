package consolecmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
	"github.com/quailyquaily/mistermorph/internal/configutil"
	"github.com/quailyquaily/mistermorph/internal/consoleuser"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/fsstore"
	serverpolicy "github.com/quailyquaily/mistermorph/internal/httpserver"
	"github.com/quailyquaily/mistermorph/internal/localconsole"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/relaye2e"
	"github.com/quailyquaily/mistermorph/internal/relaytunnel"
	"github.com/quailyquaily/mistermorph/internal/secref"
	"github.com/quailyquaily/mistermorph/internal/startupprofile"
	"github.com/quailyquaily/mistermorph/internal/xaiauth"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/sync/singleflight"
)

type serveConfig struct {
	listen         string
	basePath       string
	staticDir      string
	staticFS       fs.FS
	inspectPrompt  bool
	inspectRequest bool
	sessionTTL     time.Duration
	password       string
	passwordHash   string
	// authUnavailable says why the saved password cannot be read (see resolveConsoleAuthPolicy): the
	// console is locked, not open.
	authUnavailable  string
	version          string
	endpoints        []runtimeEndpointConfig
	endpointWarnings []string
	stateDir         string
	configPath       string
	runtimeOverrides consoleRuntimeOverrides
}

type runtimeEndpointConfig struct {
	Ref       string
	Name      string
	URL       string
	AuthToken string
}

type runtimeEndpointConfigRaw struct {
	Name string `mapstructure:"name"`
	URL  string `mapstructure:"url"`
	// AuthToken is the auth token for the runtime endpoint.
	// Use ${ENV_VAR} syntax to reference environment variables.
	// Example:
	//   auth_token: ${MISTER_MORPH_ENDPOINT_AUTH_TOKEN}
	AuthToken string `mapstructure:"auth_token"`
}

type runtimeEndpointClient interface {
	Health(ctx context.Context) (runtimeEndpointHealth, error)
	Proxy(ctx context.Context, method, endpointPath string, body []byte, contentType string) (int, []byte, error)
	Download(ctx context.Context, endpointPath string) (runtimeEndpointDownload, error)
}

type runtimeEndpointHeaderProxy interface {
	ProxyWithHeaders(ctx context.Context, method, endpointPath string, body []byte, header http.Header) (int, []byte, error)
}

type runtimeEndpointHealth struct {
	Mode            string
	AgentName       string
	ProfileImageURL string
	CanSubmit       bool
	InstanceID      string
}

type runtimeEndpointDownload struct {
	Status int
	Header http.Header
	Body   io.ReadCloser
}

type runtimeEndpoint struct {
	Ref    string
	Name   string
	URL    string
	Client runtimeEndpointClient
}

type endpointCachedState struct {
	Health            runtimeEndpointHealth
	Connected         bool
	HealthReady       bool
	ProfileImageURL   string
	ProfileImageReady bool
}

type server struct {
	cfg       serveConfig
	startedAt time.Time
	password  *passwordVerifier
	// liveAuth is the login policy a password saved in Settings put in place of the one the
	// console started with (cfg and password above); nil until then. Read it with authState.
	liveAuth                    atomic.Pointer[consoleAuthState]
	sessions                    *sessionStore
	streamTickets               *sessionStore
	trustChallenges             *trustChallenges
	artifactPreviews            *artifactPreviewStore
	limiter                     *loginLimiter
	xaiLogins                   *xaiLoginStore
	wechatLogins                *wechatLoginStore
	xaiOAuth                    xaiauth.OAuthConfig
	endpoints                   []runtimeEndpoint
	endpointByRef               map[string]runtimeEndpoint
	endpointStateMu             sync.RWMutex
	endpointStates              []endpointCachedState
	endpointGeneration          uint64
	grokQuotaFlights            singleflight.Group
	grokQuotaMu                 sync.Mutex
	recentGrokQuotas            map[string]recentGrokQuota
	endpointRefresh             chan struct{}
	endpointWorkersWG           sync.WaitGroup
	localRuntime                *consoleLocalRuntime
	managed                     *managedRuntimeSupervisor
	agentLink                   *agentLinkSupervisor
	relayTunnel                 *relaytunnel.Supervisor
	pairing                     *consolePairingManager
	agentSettingsConnectionTest func(context.Context, llmSettingsPayload, agentSettingsConnectionTestOptions) (agentSettingsTestResult, error)
	reloadRuntimeConfigFunc     func() error
	// runtimeConfigPollInterval and runtimeConfigRetryMaxBackoff replace the config poller's
	// consoleConfigPollInterval and consoleConfigReloadMaxBackoff when set; tests shorten them.
	runtimeConfigPollInterval    time.Duration
	runtimeConfigRetryMaxBackoff time.Duration
	runtimeConfigPollerWG        sync.WaitGroup
	// configSaved wakes the config poller now, after the agent saved a config change.
	configSaved chan struct{}
	// userName reads the saved name of the Console's human (console.user_name).
	userName        consoleUserNameSource
	webSockets      consoleWebSocketHandlers
	secretStore     secref.OSStore
	settingsWriteMu sync.Mutex
	// Protected by settingsWriteMu. A login restart must not reuse the last
	// good config between a policy change and a successful full reload.
	wecomPolicyPending bool
	// staticETags caches the ETags of embedded Console files (static_assets.go).
	staticETags sync.Map
	// stopServing ends serve as SIGTERM would; set while serve runs.
	stopMu      sync.Mutex
	stopServing context.CancelFunc

	startupProfileMu            sync.Mutex
	startupHTTPListening        bool
	startupInitialHealthChecked bool
}

const endpointHealthTimeout = 2 * time.Second
const endpointHealthRefreshInterval = 30 * time.Second
const endpointProfileImageTimeout = 20 * time.Second
const endpointProfileImageMaxBytes = 2 << 20
const proxyUpstreamResponseHeader = "X-MisterMorph-Proxy-Upstream"
const consoleRuntimeAPIPath = "/runtime"

func newServeCmd(version ...string) *cobra.Command {
	buildVersion := ""
	if len(version) > 0 {
		buildVersion = version[0]
	}
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run console API + SPA server",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfgSpan := startupprofile.StartContext(cmd.Context(), "console.load_serve_config")
			cfg, err := loadServeConfig(cmd, buildVersion)
			cfgSpan.End(startupprofile.KV("endpoints", len(cfg.endpoints)))
			if err != nil {
				return err
			}
			for _, warning := range cfg.endpointWarnings {
				_, _ = fmt.Fprintf(os.Stderr, "warn: %s\n", warning)
			}
			// Without a password the console needs no login; that is only worth a warning when others
			// can reach it.
			if cfg.authLocked() {
				_, _ = fmt.Fprintf(os.Stderr, "warn: console login is locked: %s. Existing sessions keep working; repair the config (morph config) and restart.\n", cfg.authUnavailable)
			}
			if cfg.authDisabled() && !listenIsLoopback(cfg.listen) {
				_, _ = fmt.Fprintf(os.Stderr, "warn: console listens on %s without a password; anyone who can reach it can use it. Set console.password.\n", cfg.listen)
			}
			return runConsole(cmd.Context(), cfg)
		},
	}

	cmd.Flags().String("console-listen", "127.0.0.1:9080", "Console server listen address.")
	cmd.Flags().String("console-base-path", "/", "Console base path.")
	cmd.Flags().String("console-static-dir", "", "Mistermorph Console SPA static directory.")
	cmd.Flags().Duration("console-session-ttl", 7*24*time.Hour, "Inactivity window for console bearer token sessions (renewed on active use).")
	// Kept so existing launch commands still start: without a password the console needs no login.
	cmd.Flags().Bool("allow-empty-password", false, "")
	_ = cmd.Flags().MarkDeprecated("allow-empty-password", "an empty console password now means no login is required")
	cmd.Flags().Bool("inspect-prompt", false, "Dump prompts (messages) to ./dump/prompt_console_YYYYMMDD_HHmmss.md.")
	cmd.Flags().Bool("inspect-request", false, "Dump LLM request/response payloads to ./dump/request_console_YYYYMMDD_HHmmss.md.")
	cmd.Flags().Bool("profile-startup", false, "Print startup phase timings and runtime performance metrics to stderr.")

	return cmd
}

func loadServeConfig(cmd *cobra.Command, version ...string) (serveConfig, error) {
	buildVersion := ""
	if len(version) > 0 {
		buildVersion = version[0]
	}
	listen := strings.TrimSpace(configutil.FlagOrViperString(cmd, "console-listen", "console.listen"))
	if listen == "" {
		listen = "127.0.0.1:9080"
	}

	basePath, err := normalizeBasePath(configutil.FlagOrViperString(cmd, "console-base-path", "console.base_path"))
	if err != nil {
		return serveConfig{}, err
	}

	staticDir, err := resolveStaticDir(configutil.FlagOrViperString(cmd, "console-static-dir", "console.static_dir"))
	if err != nil {
		return serveConfig{}, err
	}

	sessionTTL := configutil.FlagOrViperDuration(cmd, "console-session-ttl", "console.session_ttl")
	if sessionTTL <= 0 {
		sessionTTL = 7 * 24 * time.Hour
	}
	inspectPrompt, err := cmd.Flags().GetBool("inspect-prompt")
	if err != nil {
		return serveConfig{}, err
	}
	inspectRequest, err := cmd.Flags().GetBool("inspect-request")
	if err != nil {
		return serveConfig{}, err
	}

	stateDir := pathutil.ResolveStateDir(viper.GetString("file_state_dir"))
	configPath, err := resolveConsoleConfigPath()
	if err != nil {
		return serveConfig{}, err
	}
	authCtx := context.Background()
	if cmd != nil && cmd.Context() != nil {
		authCtx = cmd.Context()
	}
	auth := resolveConsoleAuthPolicy(authCtx, configPath, viper.GetString("console.password"), viper.GetString("console.password_hash"), nil)
	var rawEndpoints []runtimeEndpointConfigRaw
	if err := viper.UnmarshalKey("console.endpoints", &rawEndpoints); err != nil {
		return serveConfig{}, fmt.Errorf("invalid console.endpoints: %w", err)
	}
	endpoints, endpointWarnings := resolveRuntimeEndpointsForServe(rawEndpoints)
	return serveConfig{
		listen:           listen,
		basePath:         basePath,
		staticDir:        staticDir,
		staticFS:         consoleStaticFS,
		inspectPrompt:    inspectPrompt,
		inspectRequest:   inspectRequest,
		sessionTTL:       sessionTTL,
		password:         auth.password,
		passwordHash:     auth.passwordHash,
		authUnavailable:  auth.unavailable,
		version:          strings.TrimSpace(buildVersion),
		endpoints:        endpoints,
		endpointWarnings: endpointWarnings,
		stateDir:         stateDir,
		configPath:       configPath,
		runtimeOverrides: captureConsoleRuntimeOverrides(cmd),
	}, nil
}

// authDisabled reports whether the console runs without login: no password is set, or it is blank.
// A console whose saved password cannot be read is not one of these.
func (c serveConfig) authDisabled() bool {
	return !c.authLocked() && !consolePasswordConfigured(c.password, c.passwordHash)
}

// authLocked reports whether the saved password cannot be read: no password logs in until the
// config is repaired and the console restarted.
func (c serveConfig) authLocked() bool {
	return strings.TrimSpace(c.authUnavailable) != ""
}

func (c serveConfig) staticAssetsEnabled() bool {
	return strings.TrimSpace(c.staticDir) != "" || c.staticFS != nil
}

func normalizeBasePath(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "/", nil
	}
	if !strings.HasPrefix(v, "/") {
		v = "/" + v
	}
	v = path.Clean(v)
	if v == "." || v == "" {
		return "/", nil
	}
	if v == "/" {
		return "/", nil
	}
	v = strings.TrimRight(v, "/")
	if invalidBasePath(v) {
		return "", fmt.Errorf("invalid console base path: %q", raw)
	}
	return v, nil
}

func invalidBasePath(v string) bool {
	return strings.ContainsFunc(v, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune(`"'<>?#\`, r)
	})
}

func resolveStaticDir(raw string) (string, error) {
	staticDir := pathutil.ExpandHomePath(strings.TrimSpace(raw))
	if staticDir == "" {
		return "", nil
	}
	if fi, err := os.Stat(staticDir); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("console static dir is invalid: %s", staticDir)
	}
	indexPath := filepath.Join(staticDir, "index.html")
	if fi, err := os.Stat(indexPath); err != nil || fi.IsDir() {
		return "", fmt.Errorf("console static dir must contain index.html: %s", indexPath)
	}
	return staticDir, nil
}

func resolveRuntimeEndpointsForServe(raw []runtimeEndpointConfigRaw) ([]runtimeEndpointConfig, []string) {
	if len(raw) == 0 {
		return nil, nil
	}

	endpoints := make([]runtimeEndpointConfig, 0, len(raw))
	warnings := make([]string, 0, len(raw))
	refSet := make(map[string]struct{}, len(raw))
	for i, item := range raw {
		name := strings.TrimSpace(item.Name)
		url := strings.TrimRight(strings.TrimSpace(item.URL), "/")
		token := strings.TrimSpace(item.AuthToken)
		if name == "" || url == "" || token == "" {
			warnings = append(warnings, fmt.Sprintf("console.endpoints[%d] skipped: name, url, auth_token are required", i))
			continue
		}

		ref := buildRuntimeEndpointRef(name, url)
		if _, exists := refSet[ref]; exists {
			warnings = append(warnings, fmt.Sprintf("console.endpoints[%d] skipped: duplicate endpoint %q (%s)", i, name, url))
			continue
		}
		refSet[ref] = struct{}{}

		endpoints = append(endpoints, runtimeEndpointConfig{
			Ref:       ref,
			Name:      name,
			URL:       url,
			AuthToken: token,
		})
	}
	return endpoints, warnings
}

func buildRuntimeEndpointRef(name, url string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(name) + "\n" + strings.TrimSpace(url)))
	return "ep_" + hex.EncodeToString(sum[:8])
}

// consoleAuthState is the login policy of a running console, as one value that is never changed:
// what the password is (or why it cannot be read) and the verifier made of it. Handlers that serve
// at the same time as a password is saved see the old one or the new one, never a mix.
type consoleAuthState struct {
	password     string
	passwordHash string
	unavailable  string
	// verifier is nil for a console that is open or locked: it then takes no password.
	verifier *passwordVerifier
}

func (a consoleAuthState) config() serveConfig {
	return serveConfig{password: a.password, passwordHash: a.passwordHash, authUnavailable: a.unavailable}
}

// disabled and locked are serveConfig's authDisabled and authLocked, of the policy in force now.
func (a consoleAuthState) disabled() bool { return a.config().authDisabled() }
func (a consoleAuthState) locked() bool   { return a.config().authLocked() }

// authState is the login policy in force: the one the console started with, until a password is
// set or cleared in Settings (syncAuthFromSavedConfig).
func (s *server) authState() consoleAuthState {
	if s == nil {
		return consoleAuthState{}
	}
	if live := s.liveAuth.Load(); live != nil {
		return *live
	}
	return consoleAuthState{
		password:     s.cfg.password,
		passwordHash: s.cfg.passwordHash,
		unavailable:  s.cfg.authUnavailable,
		verifier:     s.password,
	}
}

// syncAuthFromSavedConfig puts the login policy of the config as it is saved now in force, without
// a restart: called once a password set or cleared in Settings is written, under settingsWriteMu.
// The policy is settled as at startup (the loaded config, then resolveConsoleAuthPolicy on the saved
// one), so the running console is what a restart would make it: a password the environment gives
// still stands after the saved one is cleared, and a saved password that cannot be read keeps the
// console locked. A nil source is the process's own. When no verifier can be made of the new
// password the policy in force stays, and the error is returned.
func (s *server) syncAuthFromSavedConfig(ctx context.Context, configPath string, source secref.Source) error {
	if s == nil {
		return nil
	}
	loadedPassword, loadedHash := "", ""
	// A config that does not load is settled from the saved password keys alone, as in repair mode.
	if reader, err := loadConsoleRuntimeConfigWithContext(ctx, configPath, s.cfg.runtimeOverrides); err == nil {
		loadedPassword, loadedHash = reader.GetString("console.password"), reader.GetString("console.password_hash")
	}
	policy := resolveConsoleAuthPolicy(ctx, configPath, loadedPassword, loadedHash, source)
	next := &consoleAuthState{password: policy.password, passwordHash: policy.passwordHash, unavailable: policy.unavailable}
	if !next.disabled() && !next.locked() {
		verifier, err := newPasswordVerifier(next.password, next.passwordHash)
		if err != nil {
			return err
		}
		next.verifier = verifier
	}
	s.liveAuth.Store(next)
	if next.locked() {
		s.logger().Warn("console_login_locked", "reason", next.unavailable)
	}
	return nil
}

func newServer(cfg serveConfig) (*server, error) {
	return newServerWithContext(context.Background(), cfg)
}

func newServerWithContext(ctx context.Context, cfg serveConfig) (*server, error) {
	pwdSpan := startupprofile.StartContext(ctx, "console.password_verifier")
	password, passwordErr := newPasswordVerifier(cfg.password, cfg.passwordHash)
	if cfg.authDisabled() || cfg.authLocked() {
		password = nil
		passwordErr = nil
	}
	pwdSpan.End(startupprofile.KV("auth_disabled", cfg.authDisabled()))
	if passwordErr != nil {
		return nil, passwordErr
	}

	rtCfgSpan := startupprofile.StartContext(ctx, "console.runtime_config")
	reader, err := loadConsoleRuntimeConfigWithContext(ctx, cfg.configPath, cfg.runtimeOverrides)
	if err != nil {
		fallbackReader, fallbackErr := loadConsoleRuntimeConfigWithContext(ctx, "", cfg.runtimeOverrides)
		if fallbackErr != nil {
			rtCfgSpan.End(startupprofile.KV("ok", false))
			return nil, fallbackErr
		}
		_, _ = fmt.Fprintf(os.Stderr, "warn: console runtime config invalid; starting with defaults-only snapshot: %v\n", err)
		reader = fallbackReader
	}
	rtCfgSpan.End(startupprofile.KV("ok", err == nil))

	localSpan := startupprofile.StartContext(ctx, "console.local_runtime")
	localRuntime, err := newConsoleLocalRuntimeWithContext(ctx, cfg, reader)
	localSpan.End(startupprofile.KV("ok", err == nil))
	if err != nil {
		return nil, err
	}
	managedSpan := startupprofile.StartContext(ctx, "console.managed_prepare")
	managed := newManagedRuntimeSupervisor(localRuntime, cfg.inspectPrompt, cfg.inspectRequest)
	err = managed.ReloadConfigWithMCP(ctx, reader, localRuntime.currentSharedMCP())
	managedSpan.End(startupprofile.KV("ok", err == nil))
	if err != nil {
		localRuntime.Close()
		return nil, err
	}

	endpoints := make([]runtimeEndpoint, 0, len(cfg.endpoints)+1)
	endpointByRef := make(map[string]runtimeEndpoint, len(cfg.endpoints)+1)
	localEndpoint := localRuntime.Endpoint()
	endpoints = append(endpoints, localEndpoint)
	endpointByRef[localEndpoint.Ref] = localEndpoint
	for _, item := range cfg.endpoints {
		ep := runtimeEndpoint{
			Ref:    item.Ref,
			Name:   item.Name,
			URL:    item.URL,
			Client: newDaemonTaskClient(item.URL, item.AuthToken),
		}
		endpoints = append(endpoints, ep)
		endpointByRef[ep.Ref] = ep
	}

	sessSpan := startupprofile.StartContext(ctx, "console.session_store")
	sessions := newSessionStore(cfg.stateDir)
	// Sessions made under another password than the console starts with end here, however the
	// password was changed. A console that cannot read its password keeps what it has.
	if !cfg.authLocked() {
		if ended, err := sessions.SyncPasswordMark(consolePasswordMark(cfg.password, cfg.passwordHash)); err != nil {
			slog.Default().Warn("console_password_mark_failed", "error", err)
		} else if ended > 0 {
			slog.Default().Info("console_sessions_ended_by_password_change", "devices", ended)
		}
	}
	sessSpan.End()

	srv := &server{
		cfg:              cfg,
		startedAt:        time.Now().UTC(),
		password:         password,
		sessions:         sessions,
		streamTickets:    newSessionStore(""),
		trustChallenges:  newTrustChallenges(),
		artifactPreviews: newArtifactPreviewStore(),
		limiter:          newLoginLimiter(),
		xaiLogins:        newXAILoginStore(),
		wechatLogins:     newWeChatLoginStore(),
		xaiOAuth:         xaiauth.OAuthConfig{},
		endpoints:        endpoints,
		endpointByRef:    endpointByRef,
		localRuntime:     localRuntime,
		managed:          managed,
		secretStore:      secref.NewOSStore(),
		configSaved:      make(chan struct{}, 1),
	}
	localRuntime.userDisplayName = srv.userName.displayName
	localRuntime.skillEnabler = srv.enableSkill
	localRuntime.configSaved = srv.noteConfigSaved
	localRuntime.awayRecapConfigFn = srv.readAwayRecapConfig
	srv.agentLink = newAgentLinkSupervisor(srv)
	srv.ensureEndpointStates()
	srv.primeLocalEndpointState(ctx)
	return srv, nil
}

func runConsole(ctx context.Context, cfg serveConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	prof := startupprofile.FromContext(ctx)
	if prof != nil {
		defer prof.Emit()
	}
	lockSpan := startupprofile.StartContext(ctx, "console.owner_lock_and_listen")
	lockCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	err := fsstore.WithLock(lockCtx, filepath.Join(cfg.stateDir, "console", "owner.lck"), func() error {
		// Bind before recovering the store; an older server may own the port
		// without participating in the per-state-directory lock.
		ln, err := net.Listen("tcp", cfg.listen)
		lockSpan.End(startupprofile.KV("ok", err == nil))
		if err != nil {
			return err
		}
		defer ln.Close()
		srv, err := newServerWithContext(ctx, cfg)
		if err != nil {
			return err
		}
		defer srv.localRuntime.Close()
		defer func() { _ = srv.sessions.Close() }()
		defer srv.managed.Close()
		return srv.serve(ctx, ln)
	})
	lockSpan.End()
	if errors.Is(err, fsstore.ErrLockTimeout) {
		if c, found, _ := localconsole.Load(cfg.stateDir); found && c.Probe(ctx) == nil {
			return fmt.Errorf("Console is already running at %s; use morph console stop to stop it", c.WebURL)
		}
	}
	return err
}

func (s *server) serve(ctx context.Context, ln net.Listener) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if ln == nil {
		return errors.New("console listener is nil")
	}
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	s.stopMu.Lock()
	s.stopServing = cancelRun
	s.stopMu.Unlock()

	apiPrefix := joinBasePath(s.cfg.basePath, "/api")
	muxSpan := startupprofile.StartContext(runCtx, "console.http_mux")
	httpSrv := newConsoleHTTPServer(s)
	httpSrv.BaseContext = func(net.Listener) context.Context {
		return runCtx
	}
	muxSpan.End()
	fatalErrCh := make(chan error, 1)
	if s != nil && s.managed != nil {
		managedStartSpan := startupprofile.StartContext(runCtx, "console.managed_start")
		err := s.managed.Start(runCtx, func(err error) {
			if err == nil {
				return
			}
			select {
			case fatalErrCh <- err:
			default:
			}
			cancelRun()
		})
		managedStartSpan.End(startupprofile.KV("ok", err == nil))
		if err != nil {
			_ = ln.Close()
			return err
		}
	}
	s.startEndpointBackground(runCtx)
	s.agentLink.start(runCtx)
	s.startRelayTunnel(runCtx)
	s.startPairing(runCtx)
	s.startRuntimeConfigPoller(runCtx)
	if s.localRuntime != nil && s.cfg.stateDir != "" {
		localChatSpan := startupprofile.StartContext(runCtx, "console.local_chat_endpoint")
		webURL := "http://" + ln.Addr().String() + displayBasePath(s.cfg.basePath)
		cleanup, err := s.startLocalChatEndpoint(runCtx, cancelRun, webURL)
		localChatSpan.End(startupprofile.KV("ok", err == nil))
		if err != nil {
			cancelRun()
			s.runtimeConfigPollerWG.Wait()
			s.endpointWorkersWG.Wait()
			_ = ln.Close()
			return err
		}
		defer cleanup()
	}
	fmt.Fprintf(os.Stdout, "console serve listening on http://%s%s\n", ln.Addr().String(), displayBasePath(s.cfg.basePath))
	if !s.cfg.staticAssetsEnabled() {
		fmt.Fprintf(os.Stdout, "console serve static assets disabled; API available under http://%s%s\n", ln.Addr().String(), apiPrefix)
	}
	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- httpSrv.Serve(ln)
	}()
	s.noteStartupHTTPListening(runCtx, ln.Addr().String())

	var serveErr error
	serveReturned := false
	select {
	case serveErr = <-serveErrCh:
		serveReturned = true
	case <-runCtx.Done():
	}

	// Stop accepting work before releasing runtime resources. BaseContext makes
	// cancellation visible to ordinary handlers; Shutdown then joins them.
	_ = ln.Close()
	cancelRun()
	s.webSockets.CloseAndWait()
	shutdownErr := httpSrv.Shutdown(context.Background())
	if !serveReturned {
		serveErr = <-serveErrCh
	}
	s.runtimeConfigPollerWG.Wait()
	s.endpointWorkersWG.Wait()

	select {
	case fatalErr := <-fatalErrCh:
		return fatalErr
	default:
	}
	if !isBenignServeCloseError(serveErr) {
		return serveErr
	}
	if shutdownErr != nil && !isBenignServeCloseError(shutdownErr) {
		return shutdownErr
	}
	return nil
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	apiPrefix := joinBasePath(s.cfg.basePath, "/api")

	mux.HandleFunc("/health", s.handleHealth)

	mux.HandleFunc(apiPrefix+"/auth/config", s.handleAuthConfig)
	mux.HandleFunc(apiPrefix+"/auth/login", s.handleLogin)
	mux.HandleFunc(apiPrefix+"/auth/logout", s.withAuth(s.handleLogout))
	mux.HandleFunc(apiPrefix+"/auth/me", s.withAuth(s.handleAuthMe))
	mux.HandleFunc(apiPrefix+"/auth/renew", s.handleAuthRenew)
	mux.HandleFunc(apiPrefix+"/auth/devices", s.withAuth(s.handleAuthDevices))
	mux.HandleFunc(apiPrefix+"/auth/devices/revoke", s.withAuth(s.handleAuthDevicesRevoke))
	mux.HandleFunc(apiPrefix+"/auth/devices/trust", s.withAuth(s.handleAuthDevicesTrust))
	mux.HandleFunc(apiPrefix+"/auth/trust/challenge", s.handleAuthTrustChallenge)
	mux.HandleFunc(apiPrefix+"/auth/trust/login", s.handleAuthTrustLogin)
	mux.HandleFunc(apiPrefix+"/auth/e2e-session", s.handleAuthE2ESession)
	mux.HandleFunc(apiPrefix+"/pairing/reconnect", s.withAuth(s.handleConsolePairingReconnect))
	mux.HandleFunc(apiPrefix+"/settings/console/pairing-status", s.withAuth(s.handleConsolePairingStatus))
	mux.HandleFunc(apiPrefix+"/settings/console/pairing/rotate", s.withAuth(s.handleConsolePairingRotate))
	mux.HandleFunc(apiPrefix+"/settings/console/pairing/reconnect", s.withAuth(s.handleConsolePairingReconnect))
	s.registerConsoleOwnedSettingsRoutes(mux, apiPrefix, s.withAuth)
	mux.HandleFunc(apiPrefix+"/settings/wecom", s.withAuth(s.handleWeCom))
	mux.HandleFunc(apiPrefix+"/secrets/info", s.withAuth(s.handleSecretsInfo))
	mux.HandleFunc(apiPrefix+"/secrets/reveal", s.withAuth(s.handleSecretReveal))
	mux.HandleFunc(apiPrefix+"/secrets/keys", s.withAuth(s.handleSecretKeys))
	mux.HandleFunc(apiPrefix+"/endpoints", s.withAuth(s.handleEndpoints))
	mux.HandleFunc(apiPrefix+"/commands", s.withAuth(s.handleRuntimeCommands))
	mux.HandleFunc(apiPrefix+"/settings/credits", s.withAuth(s.handleCredits))
	mux.HandleFunc(apiPrefix+"/settings/tools/schemas", s.withAuth(s.handleToolSchemas))
	mux.HandleFunc(apiPrefix+"/system/restart", s.withAuth(s.handleSystemRestart))
	mux.HandleFunc(apiPrefix+"/proxy", s.withAuth(s.handleProxy))
	mux.HandleFunc(apiPrefix+"/proxy/download", s.withAuth(s.handleProxyDownload))
	mux.HandleFunc(apiPrefix+"/topics/", s.withAuth(s.handleTopicsAPI))
	mux.HandleFunc(apiPrefix+"/attachments", s.withAuth(s.handleReceivedAttachment))
	mux.HandleFunc(apiPrefix+"/artifacts/preview-ticket", s.withAuth(s.handleArtifactPreviewTicket))
	mux.HandleFunc(apiPrefix+"/artifacts/preview-ticket/renew", s.withAuth(s.handleArtifactPreviewTicketRenew))
	mux.HandleFunc(apiPrefix+"/artifacts/preview/", s.handleArtifactPreview)
	mux.HandleFunc(apiPrefix+"/stream/ticket", s.withAuth(s.handleStreamTicket))
	mux.HandleFunc(apiPrefix+"/stream/ws", s.handleStreamWebSocket)
	mux.HandleFunc(apiPrefix+"/notifications/ws", s.handleNotificationWebSocket)
	mux.HandleFunc(apiPrefix+"/notifications/events", s.withAuth(s.handleNotificationEvents))
	mux.HandleFunc(apiPrefix+"/pwa/manifest.webmanifest", s.handlePWAManifest)
	mux.HandleFunc(apiPrefix+"/pwa/icon", s.handlePWAIcon)
	// A channel plugin's webhook is called by the messaging service, which has no Console session:
	// it is outside withAuth, and the plugin's onWebhook checks the service's signature itself.
	mux.HandleFunc(joinBasePath(s.cfg.basePath, pluginWebhookPath), s.handlePluginWebhook)

	if s.localRuntime != nil {
		runtimePrefix := joinBasePath(s.cfg.basePath, consoleRuntimeAPIPath)
		mux.Handle(runtimePrefix+"/", http.StripPrefix(runtimePrefix, s.incomingRuntimeHandler()))
	}

	if s.cfg.staticAssetsEnabled() {
		if s.cfg.basePath == "/" {
			mux.HandleFunc("/", s.handleSPA)
		} else {
			mux.HandleFunc(s.cfg.basePath, s.handleSPA)
			mux.HandleFunc(s.cfg.basePath+"/", s.handleSPA)
		}
	}

	return serverpolicy.WithBodyReadDeadline(mux, func(r *http.Request) time.Duration {
		return consoleBodyReadTimeout(r, apiPrefix)
	})
}

func consoleBodyReadTimeout(r *http.Request, apiPrefix string) time.Duration {
	if r == nil {
		return 0
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return 0
	}
	if r.URL != nil && r.URL.Path == apiPrefix+"/settings/plugins/preview-archive" {
		return serverpolicy.UploadBodyReadTimeout
	}
	if r.URL != nil && r.URL.Path == apiPrefix+"/proxy" {
		if target, err := url.Parse(strings.TrimSpace(r.URL.Query().Get("uri"))); err == nil && (target.Path == "/files/upload" || target.Path == "/voice/transcribe" || target.Path == "/settings/plugins/preview-archive") {
			return serverpolicy.UploadBodyReadTimeout
		}
	}
	basePath := strings.TrimSuffix(apiPrefix, "/api")
	if r.URL != nil && (r.URL.Path == basePath+consoleRuntimeAPIPath+"/files/upload" || r.URL.Path == basePath+consoleRuntimeAPIPath+"/voice/transcribe" || r.URL.Path == basePath+consoleRuntimeAPIPath+"/settings/plugins/preview-archive") {
		return serverpolicy.UploadBodyReadTimeout
	}
	return serverpolicy.BodyReadTimeout
}

func newConsoleHTTPServer(s *server) *http.Server {
	return &http.Server{
		Addr:              s.cfg.listen,
		Handler:           s.handler(),
		ReadHeaderTimeout: serverpolicy.ReadHeaderTimeout,
		IdleTimeout:       serverpolicy.IdleTimeout,
	}
}

func isBenignServeCloseError(err error) bool {
	return err == nil || errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed)
}

func (s *server) logger() *slog.Logger {
	if s != nil && s.localRuntime != nil {
		return s.localRuntime.currentLogger()
	}
	return slog.Default()
}

func (s *server) currentRuntimeConfigReader() *viper.Viper {
	if s != nil && s.localRuntime != nil {
		if reader := s.localRuntime.currentConfigReader(); reader != nil {
			return reader
		}
	}
	return viper.New()
}

func (s *server) startRuntimeConfigPoller(ctx context.Context) {
	if s == nil || strings.TrimSpace(s.cfg.configPath) == "" {
		return
	}
	interval := s.runtimeConfigPollInterval
	if interval <= 0 {
		interval = consoleConfigPollInterval
	}
	maxBackoff := s.runtimeConfigRetryMaxBackoff
	if maxBackoff <= 0 {
		maxBackoff = consoleConfigReloadMaxBackoff
	}
	applied, err := fingerprintConfigPath(s.cfg.configPath)
	if err != nil {
		s.logger().Warn("console_runtime_config_poll_stat_failed", "error", err.Error())
	}
	retry := newConfigReloadRetry(applied, interval, maxBackoff)
	reloadRuntimeConfig := s.reloadRuntimeConfig
	if s.reloadRuntimeConfigFunc != nil {
		reloadRuntimeConfig = s.reloadRuntimeConfigFunc
	}
	s.runtimeConfigPollerWG.Add(1)
	go func() {
		defer s.runtimeConfigPollerWG.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			woken := false
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-s.configSaved:
				woken = true
			}
			observed, err := fingerprintConfigPath(s.cfg.configPath)
			if err != nil {
				s.logger().Warn("console_runtime_config_poll_stat_failed", "error", err.Error())
				continue
			}
			if !retry.due(observed, time.Now(), woken) {
				continue
			}
			// The reload runs to its end even when ctx is cancelled meanwhile: the poller's
			// WaitGroup is how shutdown waits for it.
			if err := reloadRuntimeConfig(); err != nil {
				retryIn := retry.failed(observed, time.Now())
				s.logger().Warn("console_runtime_reload_failed",
					"error", err.Error(),
					"failed_attempts", retry.failures,
					"retry_in", retryIn.String(),
				)
				continue
			}
			attrs := []any{"config_path", strings.TrimSpace(s.cfg.configPath)}
			if failedAttempts := retry.succeeded(observed); failedAttempts > 0 {
				attrs = append(attrs, "failed_attempts", failedAttempts)
			}
			s.logger().Info("console_runtime_reloaded", attrs...)
		}
	}()
}

// configReloadRetry decides when the config poller reloads. The fingerprint of a config counts as
// applied only once its reload succeeded, so a reload that failed is tried again without the
// config having to change once more. Retries of the same config back off: the first comes one
// poll interval after the failure, and the wait doubles with each further failure up to
// maxBackoff, so a config that cannot be applied does not have the runtime rebuilt every second.
// A config that changed again, and a save the agent reported (noteConfigSaved), are tried at once.
type configReloadRetry struct {
	base       time.Duration
	maxBackoff time.Duration
	// applied is the fingerprint of the config the runtime runs with.
	applied consoleConfigFingerprint
	// pending is the fingerprint whose reload failed last, failures how many times in a row, and
	// nextAttempt when the poller tries it again.
	pending     consoleConfigFingerprint
	failures    int
	nextAttempt time.Time
}

func newConfigReloadRetry(applied consoleConfigFingerprint, base, maxBackoff time.Duration) *configReloadRetry {
	if maxBackoff < base {
		maxBackoff = base
	}
	return &configReloadRetry{base: base, maxBackoff: maxBackoff, applied: applied}
}

// due reports whether to reload now, with observed the config's fingerprint at this poll. woken
// says the poll was asked for by a save rather than by the ticker.
func (r *configReloadRetry) due(observed consoleConfigFingerprint, now time.Time, woken bool) bool {
	if observed == r.applied {
		// Back at the config the runtime runs with: nothing is left to apply.
		r.pending, r.failures = "", 0
		return false
	}
	if r.failures == 0 || observed != r.pending {
		r.pending, r.failures = observed, 0
		return true
	}
	return woken || !now.Before(r.nextAttempt)
}

// failed records a failed reload of observed and returns the wait before its next attempt.
func (r *configReloadRetry) failed(observed consoleConfigFingerprint, now time.Time) time.Duration {
	if observed != r.pending {
		r.pending, r.failures = observed, 0
	}
	r.failures++
	wait := r.base
	for i := 1; i < r.failures && wait < r.maxBackoff; i++ {
		wait *= 2
	}
	if wait > r.maxBackoff {
		wait = r.maxBackoff
	}
	r.nextAttempt = now.Add(wait)
	return wait
}

// succeeded records that observed is applied and returns how many attempts failed before it.
func (r *configReloadRetry) succeeded(observed consoleConfigFingerprint) int {
	failures := r.failures
	r.applied, r.pending, r.failures = observed, "", 0
	return failures
}

// noteConfigSaved has the config poller reload the config now, as it would on its next tick: the
// agent's config_set saved a change. It never blocks.
func (s *server) noteConfigSaved(context.Context) error {
	if s == nil || s.configSaved == nil {
		return nil
	}
	select {
	case s.configSaved <- struct{}{}:
	default:
	}
	return nil
}

func (s *server) reloadRuntimeConfig() error {
	if s == nil {
		return nil
	}
	// Do not publish a snapshot read before a concurrent security settings save.
	s.settingsWriteMu.Lock()
	defer s.settingsWriteMu.Unlock()
	reader, err := loadConsoleRuntimeConfig(s.cfg.configPath, s.cfg.runtimeOverrides)
	if err != nil {
		s.disableWeComForReloadFailure(context.Background())
		return err
	}
	// Also fence file edits and resolved secret changes *before* preparing
	// other runtimes. Any of those preparations can fail.
	s.revokeWeComForReload(context.Background(), reader)
	var preparedLocal *consoleLocalRuntimeGeneration
	if s.localRuntime != nil {
		preparedLocal, err = s.localRuntime.prepareGeneration(reader)
		if err != nil {
			return err
		}
	}
	var preparedManaged *managedRuntimePrepared
	if s.managed != nil {
		preparedManaged, err = s.managed.PrepareReloadWithMCP(context.Background(), reader, preparedLocal.sharedMCP())
		if err != nil {
			if preparedLocal != nil {
				preparedLocal.cleanupNow()
			}
			return err
		}
	}
	if preparedLocal != nil {
		if err := s.localRuntime.applyPreparedGeneration(preparedLocal); err != nil {
			preparedLocal.cleanupNow()
			if preparedManaged != nil {
				preparedManaged.cleanup()
			}
			return err
		}
	}
	if preparedManaged != nil {
		if err := s.managed.ApplyPrepared(preparedManaged); err != nil {
			return err
		}
		s.wecomPolicyPending = false
	}
	s.syncRelayTunnel(reader)
	s.syncPairing(reader)
	return nil
}

func (s *server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del("X-Console-Token-Expires-At")
		if e2eConn := relaye2e.ConnFromContext(r.Context()); e2eConn != nil {
			expiresAt, _, ok := s.authorizeE2ERequest(r, e2eConn)
			if !ok {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			r.Header.Set("X-Console-Token-Expires-At", expiresAt.Format(time.RFC3339))
			next(w, r)
			return
		}
		if s != nil && s.authState().disabled() {
			if token, ok := bearerToken(r); ok {
				if expiresAt, valid := s.sessions.Validate(token); valid {
					r.Header.Set("X-Console-Token-Expires-At", expiresAt.Format(time.RFC3339))
				}
			}
			next(w, r)
			return
		}
		token, ok := bearerToken(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		expiresAt, ok := s.sessions.Validate(token)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		r.Header.Set("X-Console-Token-Expires-At", expiresAt.Format(time.RFC3339))
		next(w, r)
	}
}

func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"mode":           "ready",
		"setup_required": false,
	})
}

// loginRequest is the body of POST /auth/login. Device is what the client says of itself, for the
// list of devices; none of it is trusted for anything else.
type loginRequest struct {
	Password string          `json:"password"`
	Device   loginDeviceSaid `json:"device"`
}

func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if e2eConn := relaye2e.ConnFromContext(r.Context()); e2eConn != nil {
		s.serveE2EDeviceLogin(w, r, e2eConn)
		return
	}
	var req loginRequest
	// One policy for the whole request, whatever is saved meanwhile.
	auth := s.authState()
	if auth.disabled() {
		// No password to read: a body that names the device is taken, any other is let be.
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
		token, expiresAt, err := s.sessions.CreateFor(s.cfg.sessionTTL, loginDevice(r, req.Device))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to create session")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"access_token": token,
			"token_type":   "Bearer",
			"expires_at":   expiresAt.Format(time.RFC3339),
		})
		return
	}
	if auth.locked() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "the saved console password cannot be read; repair the config and restart the console",
			"code":  authConfigUnavailableCode,
		})
		return
	}

	now := time.Now().UTC()
	ip := clientIP(r.RemoteAddr)
	key := "console@" + ip
	if remaining, locked := s.limiter.CheckLocked(key, now); locked {
		w.Header().Set("Retry-After", strconv.Itoa(int(remaining.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "too many failed attempts")
		return
	}

	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}

	if !auth.verifier.Verify(req.Password) {
		lockUntil := s.limiter.RecordFailure(ip, key, now)
		time.Sleep(s.limiter.FailureDelay())
		if !lockUntil.IsZero() {
			retry := int(lockUntil.Sub(time.Now().UTC()).Seconds()) + 1
			if retry < 1 {
				retry = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeError(w, http.StatusTooManyRequests, "too many failed attempts")
			return
		}
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}

	s.limiter.RecordSuccess(ip, key, now)
	token, expiresAt, err := s.sessions.CreateFor(s.cfg.sessionTTL, loginDevice(r, req.Device))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"access_token": token,
		"token_type":   "Bearer",
		"expires_at":   expiresAt.Format(time.RFC3339),
	})
}

func (s *server) handleAuthConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if relaye2e.ConnFromContext(r.Context()) != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"password_required": false,
			"e2e_paired":        true,
		})
		return
	}
	auth := s.authState()
	out := map[string]any{
		"password_required": !auth.disabled(),
	}
	if auth.locked() {
		out["config_unavailable"] = true
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	token, hasToken := bearerToken(r)
	if hasToken {
		// A device that logs out is no longer trusted: its owner meant to leave.
		if id := s.sessions.DeviceOf(token); id != "" {
			_, _ = s.sessions.UntrustDevice(id)
		}
		s.sessions.Delete(token)
	} else if devID := s.requestDeviceID(r); devID != "" {
		_, _ = s.sessions.UntrustDevice(devID)
		_, _ = s.sessions.RevokeDevice(devID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	expires := strings.TrimSpace(r.Header.Get("X-Console-Token-Expires-At"))
	// account is the fixed sign-in account. user_name is the saved name of the Console's human
	// ("" when none is saved) and display_name the name to show: the same source new tasks use.
	userName := s.userName.saved()
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"account":       "console",
		"expires_at":    expires,
		"user_name":     userName,
		"display_name":  consoleuser.DisplayName(userName),
	})
}

func (s *server) handleAuthRenew(w http.ResponseWriter, r *http.Request) {
	if e2eConn := relaye2e.ConnFromContext(r.Context()); e2eConn != nil {
		token, ok := bearerToken(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if r.Method != http.MethodPost {
			if _, _, valid := s.sessions.ValidateDeviceSession(token); !valid {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		_, devID, valid := s.sessions.ValidateDeviceSession(token)
		if !valid {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if bound := e2eConn.DeviceID(); bound != "" && bound != devID {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		expiresAt, _, ok := s.sessions.Renew(token, s.cfg.sessionTTL)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		e2eConn.BindDeviceID(devID)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"authenticated": true,
			"expires_at":    expiresAt.Format(time.RFC3339),
		})
		return
	}
	if s != nil && s.authState().disabled() {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if strings.TrimSpace(r.Header.Get("Authorization")) == "" {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":            true,
				"authenticated": true,
				"expires_at":    "",
			})
			return
		}
		token, ok := bearerToken(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		expiresAt, _, ok := s.sessions.Renew(token, s.cfg.sessionTTL)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"authenticated": true,
			"expires_at":    expiresAt.Format(time.RFC3339),
		})
		return
	}

	token, ok := bearerToken(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if r.Method != http.MethodPost {
		if _, valid := s.sessions.Validate(token); !valid {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	expiresAt, _, ok := s.sessions.Renew(token, s.cfg.sessionTTL)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"authenticated": true,
		"expires_at":    expiresAt.Format(time.RFC3339),
	})
}

func (s *server) handleEndpoints(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	type endpointSnapshot struct {
		Ref               string
		Name              string
		URL               string
		Connected         bool
		AgentName         string
		Mode              string
		CanSubmit         bool
		SubmitEndpointRef string
		ProfileImageURL   string
		InstanceID        string
		HealthPending     bool
	}

	s.ensureEndpointStates()
	s.endpointStateMu.RLock()
	snapshots := make([]endpointSnapshot, len(s.endpoints))
	for i, ep := range s.endpoints {
		state := s.endpointStates[i]
		snapshots[i] = endpointSnapshot{
			Ref:             ep.Ref,
			Name:            ep.Name,
			URL:             ep.URL,
			Connected:       state.Connected,
			AgentName:       state.Health.AgentName,
			Mode:            state.Health.Mode,
			CanSubmit:       state.Health.CanSubmit,
			ProfileImageURL: state.ProfileImageURL,
			InstanceID:      state.Health.InstanceID,
			HealthPending:   !state.HealthReady,
		}
	}
	s.endpointStateMu.RUnlock()

	items := make([]map[string]any, 0, len(snapshots))
	for _, item := range snapshots {
		items = append(items, map[string]any{
			"endpoint_ref":        item.Ref,
			"name":                item.Name,
			"url":                 item.URL,
			"connected":           item.Connected,
			"agent_name":          item.AgentName,
			"mode":                item.Mode,
			"can_submit":          item.CanSubmit,
			"submit_endpoint_ref": item.SubmitEndpointRef,
			"profile_image_url":   item.ProfileImageURL,
			"instance_id":         item.InstanceID,
			"health_pending":      item.HealthPending,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
	})
}

func (s *server) ensureEndpointStates() {
	if s == nil {
		return
	}
	s.endpointStateMu.Lock()
	defer s.endpointStateMu.Unlock()
	if len(s.endpointStates) != len(s.endpoints) {
		s.endpointStates = make([]endpointCachedState, len(s.endpoints))
	}
}

func (s *server) setEndpointProfileImage(ref string, profileImageURL string) {
	if s == nil {
		return
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return
	}
	s.ensureEndpointStates()
	s.endpointStateMu.Lock()
	defer s.endpointStateMu.Unlock()
	for i, endpoint := range s.endpoints {
		if endpoint.Ref != ref {
			continue
		}
		state := s.endpointStates[i]
		state.ProfileImageURL = profileImageURL
		state.ProfileImageReady = true
		s.endpointStates[i] = state
		return
	}
}

func (s *server) startEndpointBackground(ctx context.Context) {
	if s == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.ensureEndpointStates()
	s.endpointStateMu.Lock()
	if s.endpointRefresh != nil {
		s.endpointStateMu.Unlock()
		return
	}
	refresh := make(chan struct{}, 1)
	s.endpointRefresh = refresh
	s.endpointWorkersWG.Add(1)
	s.endpointStateMu.Unlock()
	go func() {
		defer s.endpointWorkersWG.Done()
		ticker := time.NewTicker(endpointHealthRefreshInterval)
		defer ticker.Stop()
		// Prime local endpoint profile image and Agent Link right away so slow remote endpoints
		// cannot stall Console Local's readiness for up to endpointHealthTimeout.
		s.refreshEndpointProfileImages(ctx)
		s.syncAgentLinks(ctx)
		healthSpan := startupprofile.StartContext(ctx, "console.endpoints_initial_health")
		s.refreshEndpointHealthWithOptions(ctx, true)
		connected, total := s.endpointConnectionCounts()
		healthSpan.End(startupprofile.KV("connected", connected), startupprofile.KV("total", total))
		s.noteStartupInitialHealthChecked(ctx, connected, total)
		s.refreshEndpointProfileImages(ctx)
		s.syncAgentLinks(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-refresh:
			}
			s.refreshEndpointHealth(ctx)
			s.refreshEndpointProfileImages(ctx)
			s.syncAgentLinks(ctx)
		}
	}()
}

func (s *server) syncAgentLinks(ctx context.Context) {
	if s == nil || s.agentLink == nil {
		return
	}
	s.endpointStateMu.RLock()
	endpoints := append([]runtimeEndpoint(nil), s.endpoints...)
	s.endpointStateMu.RUnlock()
	s.agentLink.sync(ctx, endpoints)
}

func (s *server) refreshEndpointProfileImages(ctx context.Context) {
	if s == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.ensureEndpointStates()
	s.endpointStateMu.RLock()
	endpoints := append([]runtimeEndpoint(nil), s.endpoints...)
	states := append([]endpointCachedState(nil), s.endpointStates...)
	generation := s.endpointGeneration
	s.endpointStateMu.RUnlock()
	var wg sync.WaitGroup
	for i, endpoint := range endpoints {
		state := states[i]
		if !state.Connected || state.ProfileImageReady {
			continue
		}
		wg.Add(1)
		go func(i int, endpoint runtimeEndpoint) {
			defer wg.Done()
			profileImageCtx, cancel := context.WithTimeout(ctx, endpointProfileImageTimeout)
			profileImageURL, ready := fetchEndpointProfileImageDataURL(profileImageCtx, endpoint.Client)
			cancel()
			if ctx.Err() != nil || !ready {
				return
			}
			s.endpointStateMu.Lock()
			defer s.endpointStateMu.Unlock()
			if s.endpointGeneration != generation {
				return
			}
			state := s.endpointStates[i]
			if state.ProfileImageReady {
				return
			}
			state.ProfileImageURL = profileImageURL
			state.ProfileImageReady = true
			s.endpointStates[i] = state
		}(i, endpoint)
	}
	wg.Wait()
}

func (s *server) primeLocalEndpointState(ctx context.Context) {
	if s == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.ensureEndpointStates()
	s.endpointStateMu.RLock()
	endpoints := append([]runtimeEndpoint(nil), s.endpoints...)
	generation := s.endpointGeneration
	s.endpointStateMu.RUnlock()

	for i, endpoint := range endpoints {
		if endpoint.URL != consoleLocalEndpointURL && endpoint.Ref != consoleLocalEndpointRef {
			continue
		}
		if endpoint.Client == nil {
			continue
		}
		healthCtx, cancel := context.WithTimeout(ctx, endpointHealthTimeout)
		health, err := endpoint.Client.Health(healthCtx)
		cancel()
		if ctx.Err() != nil {
			return
		}
		s.endpointStateMu.Lock()
		if s.endpointGeneration == generation && i < len(s.endpointStates) {
			state := s.endpointStates[i]
			state.Health = health
			state.Connected = err == nil
			state.HealthReady = true
			if strings.TrimSpace(health.ProfileImageURL) != "" {
				state.ProfileImageURL = strings.TrimSpace(health.ProfileImageURL)
				state.ProfileImageReady = true
			}
			s.endpointStates[i] = state
		}
		s.endpointStateMu.Unlock()
		if err == nil {
			startupprofile.FromContext(ctx).MarkOnce(
				"local_endpoint_ready",
				startupprofile.KV("ref", endpoint.Ref),
				startupprofile.KV("can_submit", health.CanSubmit),
			)
		}
	}
}

func (s *server) refreshEndpointHealth(ctx context.Context) {
	s.refreshEndpointHealthWithOptions(ctx, false)
}

func (s *server) refreshEndpointHealthWithOptions(ctx context.Context, skipReadyLocal bool) {
	if s == nil {
		return
	}
	s.ensureEndpointStates()
	s.endpointStateMu.RLock()
	endpoints := append([]runtimeEndpoint(nil), s.endpoints...)
	states := append([]endpointCachedState(nil), s.endpointStates...)
	generation := s.endpointGeneration
	s.endpointStateMu.RUnlock()
	var wg sync.WaitGroup
	for i, endpoint := range endpoints {
		if skipReadyLocal && i < len(states) && states[i].HealthReady && (endpoint.URL == consoleLocalEndpointURL || endpoint.Ref == consoleLocalEndpointRef) {
			continue
		}
		wg.Add(1)
		go func(i int, endpoint runtimeEndpoint) {
			defer wg.Done()
			healthCtx, cancel := context.WithTimeout(ctx, endpointHealthTimeout)
			health, err := endpoint.Client.Health(healthCtx)
			cancel()
			if ctx.Err() != nil {
				return
			}
			s.endpointStateMu.Lock()
			defer s.endpointStateMu.Unlock()
			if s.endpointGeneration != generation {
				return
			}
			state := s.endpointStates[i]
			state.Health = health
			state.Connected = err == nil
			state.HealthReady = true
			if strings.TrimSpace(health.ProfileImageURL) != "" {
				state.ProfileImageURL = strings.TrimSpace(health.ProfileImageURL)
				state.ProfileImageReady = true
			}
			s.endpointStates[i] = state
			if endpoint.Ref == consoleLocalEndpointRef && state.Connected {
				startupprofile.FromContext(ctx).MarkOnce(
					"local_endpoint_ready",
					startupprofile.KV("ref", endpoint.Ref),
					startupprofile.KV("can_submit", health.CanSubmit),
				)
			}
		}(i, endpoint)
	}
	wg.Wait()
}

func (s *server) endpointConnectionCounts() (connected int, total int) {
	if s == nil {
		return 0, 0
	}
	s.endpointStateMu.RLock()
	defer s.endpointStateMu.RUnlock()
	total = len(s.endpointStates)
	for _, st := range s.endpointStates {
		if st.Connected {
			connected++
		}
	}
	return connected, total
}

func (s *server) noteStartupHTTPListening(ctx context.Context, addr string) {
	prof := startupprofile.FromContext(ctx)
	if prof == nil || s == nil {
		return
	}
	prof.MarkOnce("http_listening", startupprofile.KV("addr", addr))
	s.startupProfileMu.Lock()
	s.startupHTTPListening = true
	readyToEmit := s.startupHTTPListening && s.startupInitialHealthChecked
	s.startupProfileMu.Unlock()
	if readyToEmit {
		prof.Emit()
	}
}

func (s *server) noteStartupInitialHealthChecked(ctx context.Context, connected, total int) {
	prof := startupprofile.FromContext(ctx)
	if prof == nil || s == nil {
		return
	}
	prof.MarkOnce("all_endpoints_checked", startupprofile.KV("connected", connected), startupprofile.KV("total", total))
	s.startupProfileMu.Lock()
	s.startupInitialHealthChecked = true
	readyToEmit := s.startupHTTPListening && s.startupInitialHealthChecked
	s.startupProfileMu.Unlock()
	if readyToEmit {
		prof.Emit()
	}
}

func fetchEndpointProfileImageDataURL(ctx context.Context, client runtimeEndpointClient) (string, bool) {
	if client == nil {
		return "", true
	}
	download, err := client.Download(ctx, "/persona/profile_image")
	if err != nil {
		return "", false
	}
	if download.Body != nil {
		defer download.Body.Close()
	}
	if download.Status < 200 || download.Status >= 300 {
		if download.Status <= 0 || download.Status == http.StatusRequestTimeout || download.Status == http.StatusTooManyRequests || download.Status >= 500 {
			return "", false
		}
		return "", true
	}
	if download.Body == nil {
		return "", true
	}
	raw, err := io.ReadAll(io.LimitReader(download.Body, endpointProfileImageMaxBytes+1))
	if err != nil {
		return "", false
	}
	profileImageURL, valid := encodeEndpointProfileImageDataURL(raw, download.Header.Get("Content-Type"))
	if !valid {
		return "", true
	}
	return profileImageURL, true
}

func encodeEndpointProfileImageDataURL(raw []byte, contentType string) (string, bool) {
	if len(raw) == 0 || len(raw) > endpointProfileImageMaxBytes {
		return "", false
	}
	mediaType := strings.TrimSpace(contentType)
	if parsed, _, err := mime.ParseMediaType(mediaType); err == nil {
		mediaType = parsed
	}
	if mediaType == "" {
		mediaType = "image/webp"
	}
	if !strings.HasPrefix(strings.ToLower(mediaType), "image/") {
		return "", false
	}
	return "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(raw), true
}

func (s *server) handleProxy(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	endpoint, err := s.resolveRuntimeEndpoint(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	parsedURI, err := resolveProxyTargetURI(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if r.Method == http.MethodPost && parsedURI.Path == "/files/upload" {
		// Streamed, never buffered whole (proxy_upload.go).
		s.handleProxyUpload(w, r, endpoint, parsedURI)
		return
	}

	var body []byte
	if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete {
		maxBodyBytes := int64(4 << 20)
		switch parsedURI.Path {
		case "/files/upload":
			maxBodyBytes = daemonruntime.FileUploadMaxRequestBytes
		case "/voice/transcribe":
			maxBodyBytes = 26 << 20
		case "/settings/plugins/preview-archive":
			maxBodyBytes = plugins.MaxArchiveUploadRequestBytes
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		body, err = io.ReadAll(r.Body)
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "request body is too large")
				return
			}
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
	}

	// The runtime sees this hop; tell it the browser's own address.
	proxyCtx := daemonruntime.WithClientRemote(r.Context(), daemonruntime.DirectRemote(r))
	var status int
	var raw []byte
	switch {
	case r.Method == http.MethodGet && parsedURI.Path == coderusage.QuotaPath && parsedURI.RawQuery == "":
		status, raw, err = s.savedSharedGrok(proxyCtx, endpoint)
	case r.Method == http.MethodPost && parsedURI.Path == coderusage.QuotaRefreshPath && (parsedURI.RawQuery == grokShareQuery || parsedURI.RawQuery == grokShareOnlyQuery) && len(body) == 0:
		status, raw, err = s.refreshSharedGrok(proxyCtx, endpoint, parsedURI.RawQuery == grokShareOnlyQuery)
	case endpoint.Ref == consoleLocalEndpointRef && isConsoleSkillSuggestionRoute(parsedURI.Path):
		status, raw, err = s.serveLocalSkillSuggestionProxy(proxyCtx, r.Method, parsedURI.RequestURI(), body)
	default:
		status, raw, err = proxyEndpointRequest(proxyCtx, endpoint.Client, r, parsedURI.RequestURI(), body)
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if status >= 200 && status < 300 && parsedURI.Path == "/persona/profile_image" {
		switch r.Method {
		case http.MethodPut:
			if profileImageURL, valid := encodeEndpointProfileImageDataURL(body, r.Header.Get("Content-Type")); valid {
				s.setEndpointProfileImage(endpoint.Ref, profileImageURL)
			}
		case http.MethodDelete:
			s.setEndpointProfileImage(endpoint.Ref, "")
		}
	}
	w.Header().Set(proxyUpstreamResponseHeader, "1")
	writeJSONProxyResponse(w, status, raw)
}

func forwardedProxyRequestHeaders(r *http.Request) http.Header {
	out := make(http.Header)
	for _, key := range []string{"Content-Type", "Content-Disposition", "X-Filename"} {
		if v := strings.TrimSpace(r.Header.Get(key)); v != "" {
			out.Set(key, v)
		}
	}
	return out
}

func proxyEndpointRequest(ctx context.Context, client runtimeEndpointClient, r *http.Request, targetURI string, body []byte) (int, []byte, error) {
	hdr := forwardedProxyRequestHeaders(r)
	if withHeaders, ok := client.(runtimeEndpointHeaderProxy); ok {
		return withHeaders.ProxyWithHeaders(ctx, r.Method, targetURI, body, hdr)
	}
	return client.Proxy(ctx, r.Method, targetURI, body, hdr.Get("Content-Type"))
}

func (s *server) handleProxyDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	endpoint, err := s.resolveRuntimeEndpoint(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	parsedURI, err := resolveProxyTargetURI(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	switch parsedURI.Path {
	case "/files/download", "/persona/profile_image", "/contacts/profile_image", "/plugins/logo":
	default:
		writeError(w, http.StatusBadRequest, "invalid download uri")
		return
	}

	download, err := endpoint.Client.Download(r.Context(), parsedURI.RequestURI())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set(proxyUpstreamResponseHeader, "1")
	if download.Body != nil {
		defer download.Body.Close()
	}
	status := download.Status
	if status <= 0 {
		status = http.StatusInternalServerError
	}
	if status < 200 || status >= 300 {
		if parsedURI.Path == "/persona/profile_image" && status == http.StatusNotFound {
			s.setEndpointProfileImage(endpoint.Ref, "")
		}
		raw := []byte(nil)
		if download.Body != nil {
			raw, _ = io.ReadAll(io.LimitReader(download.Body, 1<<20))
		}
		writeJSONProxyResponse(w, status, raw)
		return
	}

	switch parsedURI.Path {
	case "/contacts/profile_image":
		copyDownloadHeader(w.Header(), download.Header, "Cache-Control")
		copyDownloadHeader(w.Header(), download.Header, "Last-Modified")
	case "/plugins/logo":
		copyDownloadHeader(w.Header(), download.Header, "Cache-Control")
		copyDownloadHeader(w.Header(), download.Header, "ETag")
		copyDownloadHeader(w.Header(), download.Header, "Last-Modified")
		copyDownloadHeader(w.Header(), download.Header, "Content-Security-Policy")
	default:
		setNoCacheHeaders(w.Header())
	}
	copyDownloadHeader(w.Header(), download.Header, "Content-Type")
	copyDownloadHeader(w.Header(), download.Header, "Content-Disposition")
	copyDownloadHeader(w.Header(), download.Header, "Content-Length")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	if w.Header().Get("Content-Disposition") == "" {
		w.Header().Set("Content-Disposition", "attachment")
	}
	if parsedURI.Path == "/persona/profile_image" && download.Body != nil {
		raw, readErr := io.ReadAll(io.LimitReader(download.Body, endpointProfileImageMaxBytes+1))
		if readErr == nil {
			if profileImageURL, valid := encodeEndpointProfileImageDataURL(raw, download.Header.Get("Content-Type")); valid {
				s.setEndpointProfileImage(endpoint.Ref, profileImageURL)
			}
		}
		w.WriteHeader(status)
		_, _ = w.Write(raw)
		if len(raw) > endpointProfileImageMaxBytes {
			_, _ = io.Copy(w, download.Body)
		}
		return
	}
	w.WriteHeader(status)
	if download.Body != nil {
		_, _ = io.Copy(w, download.Body)
	}
}

func resolveProxyTargetURI(r *http.Request) (*url.URL, error) {
	targetURI := strings.TrimSpace(r.URL.Query().Get("uri"))
	if targetURI == "" {
		return nil, fmt.Errorf("missing uri")
	}
	if !strings.HasPrefix(targetURI, "/") {
		targetURI = "/" + targetURI
	}
	parsedURI, err := url.ParseRequestURI(targetURI)
	if err != nil || parsedURI == nil || strings.TrimSpace(parsedURI.Path) == "" {
		return nil, fmt.Errorf("invalid uri")
	}
	if parsedURI.Host != "" || parsedURI.Scheme != "" {
		return nil, fmt.Errorf("invalid uri")
	}
	return parsedURI, nil
}

func copyDownloadHeader(dst http.Header, src http.Header, key string) {
	if value := strings.TrimSpace(src.Get(key)); value != "" {
		dst.Set(key, value)
	}
}

func writeJSONProxyResponse(w http.ResponseWriter, status int, raw []byte) {
	setNoCacheHeaders(w.Header())
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if status <= 0 {
		status = http.StatusInternalServerError
	}
	w.WriteHeader(status)

	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		_, _ = w.Write([]byte("{}\n"))
		return
	}
	if json.Valid(trimmed) {
		_, _ = w.Write(trimmed)
		if len(trimmed) > 0 && trimmed[len(trimmed)-1] != '\n' {
			_, _ = w.Write([]byte("\n"))
		}
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": strings.TrimSpace(string(trimmed)),
	})
}

func (s *server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.cfg.basePath != "/" && r.URL.Path == s.cfg.basePath {
		target := s.cfg.basePath + "/"
		if strings.TrimSpace(r.URL.RawQuery) != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusTemporaryRedirect)
		return
	}
	apiPrefix := joinBasePath(s.cfg.basePath, "/api")
	if strings.HasPrefix(r.URL.Path, apiPrefix+"/") || r.URL.Path == apiPrefix {
		http.NotFound(w, r)
		return
	}
	runtimePrefix := joinBasePath(s.cfg.basePath, consoleRuntimeAPIPath)
	if strings.HasPrefix(r.URL.Path, runtimePrefix+"/") || r.URL.Path == runtimePrefix {
		http.NotFound(w, r)
		return
	}

	rel := strings.TrimPrefix(r.URL.Path, strings.TrimRight(s.cfg.basePath, "/"))
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		s.serveSPAIndex(w, r)
		return
	}

	clean := path.Clean("/" + rel)
	if s.serveStaticAsset(w, r, strings.TrimPrefix(clean, "/")) {
		return
	}
	s.serveSPAIndex(w, r)
}

func (s *server) serveSPAIndex(w http.ResponseWriter, r *http.Request) {
	if s == nil {
		http.NotFound(w, r)
		return
	}
	raw, err := s.readStaticAsset("index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	body := renderSPAIndex(raw, s.cfg.basePath)
	// It names the hashed files of the current build: always revalidated.
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(body))
}

func renderSPAIndex(raw []byte, basePath string) []byte {
	display := html.EscapeString(displayBasePath(basePath))
	body := bytes.ReplaceAll(raw, []byte("__MISTERMORPH_BASE_PATH__"), []byte(display))
	body = bytes.ReplaceAll(body, []byte("__MISTERMORPH_BASE_HREF__"), []byte(html.EscapeString(displayBaseHref(basePath))))
	return body
}

func joinBasePath(basePath, suffix string) string {
	basePath = strings.TrimSpace(basePath)
	suffix = strings.TrimSpace(suffix)
	if basePath == "" || basePath == "/" {
		if suffix == "" {
			return "/"
		}
		if strings.HasPrefix(suffix, "/") {
			return suffix
		}
		return "/" + suffix
	}
	if suffix == "" {
		return basePath
	}
	if strings.HasPrefix(suffix, "/") {
		return basePath + suffix
	}
	return basePath + "/" + suffix
}

func displayBasePath(basePath string) string {
	basePath = strings.TrimSpace(basePath)
	if basePath == "" {
		return "/"
	}
	return basePath
}

func displayBaseHref(basePath string) string {
	basePath = displayBasePath(basePath)
	if basePath == "/" {
		return "/"
	}
	return strings.TrimRight(basePath, "/") + "/"
}

func (s *server) resolveRuntimeEndpoint(r *http.Request) (runtimeEndpoint, error) {
	if s == nil || r == nil {
		return runtimeEndpoint{}, fmt.Errorf("invalid endpoint")
	}
	ref := strings.TrimSpace(r.URL.Query().Get("endpoint"))
	if ref == "" {
		return runtimeEndpoint{}, fmt.Errorf("missing endpoint")
	}
	endpoint, ok := s.lookupRuntimeEndpoint(ref)
	if !ok {
		return runtimeEndpoint{}, fmt.Errorf("invalid endpoint")
	}
	return endpoint, nil
}

func (s *server) lookupRuntimeEndpoint(ref string) (runtimeEndpoint, bool) {
	if s == nil {
		return runtimeEndpoint{}, false
	}
	s.endpointStateMu.RLock()
	defer s.endpointStateMu.RUnlock()
	endpoint, ok := s.endpointByRef[ref]
	return endpoint, ok
}

func bearerToken(r *http.Request) (string, bool) {
	raw := strings.TrimSpace(r.Header.Get("Authorization"))
	if raw == "" {
		return "", false
	}
	const prefix = "Bearer "
	if len(raw) <= len(prefix) {
		return "", false
	}
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(raw[:len(prefix)])), []byte(strings.ToLower(prefix))) != 1 {
		return "", false
	}
	token := strings.TrimSpace(raw[len(prefix):])
	if token == "" {
		return "", false
	}
	return token, true
}

func clientIP(remoteAddr string) string {
	host := strings.TrimSpace(remoteAddr)
	if strings.Contains(host, ":") {
		if h, _, err := net.SplitHostPort(remoteAddr); err == nil && strings.TrimSpace(h) != "" {
			return strings.TrimSpace(h)
		}
	}
	return host
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	setNoCacheHeaders(w.Header())
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func setNoCacheHeaders(h http.Header) {
	if h == nil {
		return
	}
	h.Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	h.Set("Pragma", "no-cache")
	h.Set("Expires", "0")
	h.Set("Vary", "Authorization")
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": strings.TrimSpace(msg)})
}

// listenIsLoopback reports whether a listen address only takes connections from this machine.
func listenIsLoopback(listen string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil {
		return false
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
