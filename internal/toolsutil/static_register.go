package toolsutil

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/caprefs"
	"github.com/quailyquaily/mistermorph/internal/configtools"
	"github.com/quailyquaily/mistermorph/internal/elevate"
	"github.com/quailyquaily/mistermorph/internal/jobconfig"
	"github.com/quailyquaily/mistermorph/internal/larklegacy"
	"github.com/quailyquaily/mistermorph/internal/linelegacy"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/pluginreader"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/secref"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/quailyquaily/mistermorph/internal/slacklegacy"
	"github.com/quailyquaily/mistermorph/internal/telegramlegacy"
	"github.com/quailyquaily/mistermorph/secrets"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/quailyquaily/mistermorph/tools/builtin"
	"github.com/spf13/viper"
)

const (
	BuiltinReadFile      = "read_file"
	BuiltinWriteFile     = "write_file"
	BuiltinEditFile      = "edit_file"
	BuiltinBash          = "bash"
	BuiltinPowerShell    = "powershell"
	BuiltinURLFetch      = "url_fetch"
	BuiltinWebSearch     = "web_search"
	BuiltinPlanCreate    = "plan_create"
	BuiltinJobManage     = jobconfig.ToolName
	BuiltinJobList       = jobconfig.ListToolName
	BuiltinTodoList      = BuiltinJobList
	BuiltinImageGenerate = "image_generate"
	BuiltinImageEdit     = "image_edit"
	BuiltinContactsSend  = "contacts_send"
	BuiltinAgentSend     = "agent_send"
	BuiltinContactsList  = "contacts_list"
	BuiltinSpawn         = "spawn"
	BuiltinCoder         = "coder"
	BuiltinConfigGet     = configtools.GetToolName
	BuiltinConfigSet     = configtools.SetToolName
)

// SearchableContactsSendTrigger is the trigger an ordinary run with tool search on passes to
// RegisterStaticTools: when tools.contacts_send.enabled is true, contacts_send is registered as a
// deferred tool, hidden until tool_search finds it. Awareness and an explicit $contacts_send
// still register the visible tool instead. Unlike the explicit trigger, it never registers a
// disabled contacts_send. It is not a tool name, so a task's $ reference cannot set it.
const SearchableContactsSendTrigger = "contacts_send/searchable"

var builtinToolNameSet = map[string]struct{}{
	BuiltinReadFile:      {},
	BuiltinWriteFile:     {},
	BuiltinEditFile:      {},
	BuiltinBash:          {},
	BuiltinPowerShell:    {},
	BuiltinURLFetch:      {},
	BuiltinWebSearch:     {},
	BuiltinPlanCreate:    {},
	BuiltinJobManage:     {},
	BuiltinJobList:       {},
	BuiltinImageGenerate: {},
	BuiltinImageEdit:     {},
	BuiltinContactsSend:  {},
	BuiltinAgentSend:     {},
	BuiltinContactsList:  {},
	BuiltinSpawn:         {},
	BuiltinCoder:         {},
	BuiltinConfigGet:     {},
	BuiltinConfigSet:     {},
}

type StaticRegistryConfig struct {
	Common       StaticCommonConfig
	ReadFile     StaticReadFileConfig
	WriteFile    StaticWriteFileConfig
	EditFile     StaticEditFileConfig
	Bash         StaticBashConfig
	PowerShell   StaticPowerShellConfig
	URLFetch     StaticURLFetchConfig
	WebSearch    StaticWebSearchConfig
	ContactsSend StaticContactsSendConfig
	TodoList     StaticTodoListConfig
	Config       StaticConfigToolsConfig
}

// StaticConfigToolsConfig is config_get's and config_set's (internal/configtools). Both are
// deferred, so they are registered only with tool search on; config_set never in an awareness
// registry (heartbeat and scheduled runs have nobody to approve a change).
type StaticConfigToolsConfig struct {
	GetEnabled bool
	SetEnabled bool
	ToolSearch bool
	// ConfigPath is the config they work on; empty registers neither.
	ConfigPath string
	StateDir   string
}

// StaticTodoListConfig is todo_list's: the cron.yaml path of the runtime's own TODO list, the
// one job_manage changes.
type StaticTodoListConfig struct {
	CronPath string
}

type StaticCommonConfig struct {
	UserAgent                   string
	PathRoots                   pathroots.PathRoots
	PluginsStateDir             string
	AuthenticatedHTTPConfigured bool
	Awareness                   bool
}

type StaticReadFileConfig struct {
	MaxBytes  int64
	DenyPaths []string
}

type StaticEditFileConfig struct {
	Enabled  bool
	MaxBytes int
}

type StaticWriteFileConfig struct {
	Enabled  bool
	MaxBytes int
}

type StaticBashConfig struct {
	Enabled         bool
	Timeout         time.Duration
	MaxOutputBytes  int
	DenyPaths       []string
	PathExtra       []string
	InjectedEnvVars []shellenv.InjectedEnvVar
	Elevation       elevate.Config
}

type StaticPowerShellConfig struct {
	Enabled         bool
	Timeout         time.Duration
	MaxOutputBytes  int
	DenyPaths       []string
	InjectedEnvVars []shellenv.InjectedEnvVar
	Elevation       elevate.Config
}

type StaticURLFetchConfig struct {
	Enabled          bool
	Timeout          time.Duration
	MaxBytes         int64
	MaxBytesDownload int64
	Auth             *builtin.URLFetchAuth
}

type StaticWebSearchConfig struct {
	Enabled    bool
	Timeout    time.Duration
	MaxResults int
}

type StaticContactsSendConfig struct {
	Enabled           bool
	ContactsDir       string
	TelegramBotToken  string
	TelegramBaseURL   string
	SlackBotToken     string
	SlackBaseURL      string
	LineChannelToken  string
	LineBaseURL       string
	LarkAppID         string
	LarkAppSecret     string
	LarkBaseURL       string
	MixinKeystoreFile string
	FailureCooldown   time.Duration
	AgentSendCooldown time.Duration
	StateDir          string
	// AgentLinkReplyTimeout is how long agent_send waits for an Agent Link agent's answer.
	AgentLinkReplyTimeout time.Duration
}

type StaticRegistryConfigReader interface {
	Get(string) any
	GetBool(string) bool
	GetDuration(string) time.Duration
	GetInt(string) int
	GetInt64(string) int64
	GetString(string) string
	GetStringSlice(string) []string
	IsSet(string) bool
	UnmarshalKey(string, any, ...viper.DecoderConfigOption) error
}

// StaticRegistryConfigFromReader decodes and validates the process-independent
// static tool configuration. Entry points may still choose tools, add triggers,
// and mark an awareness registry when registering this value.
func StaticRegistryConfigFromReader(reader StaticRegistryConfigReader) (StaticRegistryConfig, error) {
	if reader == nil {
		return StaticRegistryConfig{}, fmt.Errorf("static registry config reader is nil")
	}

	decodedAuthProfiles := map[string]secrets.AuthProfile{}
	if err := reader.UnmarshalKey("auth_profiles", &decodedAuthProfiles); err != nil {
		return StaticRegistryConfig{}, fmt.Errorf("decode auth_profiles: %w", err)
	}
	authProfiles := make(map[string]secrets.AuthProfile, len(decodedAuthProfiles))
	for rawID, profile := range decodedAuthProfiles {
		profile.ID = strings.TrimSpace(rawID)
		if err := profile.Validate(); err != nil {
			return StaticRegistryConfig{}, err
		}
		if _, exists := authProfiles[profile.ID]; exists {
			return StaticRegistryConfig{}, fmt.Errorf("duplicate auth profile id after normalization: %q", profile.ID)
		}
		authProfiles[profile.ID] = profile
	}

	allowProfiles := make(map[string]bool)
	for _, id := range reader.GetStringSlice("secrets.allow_profiles") {
		if id = strings.TrimSpace(id); id != "" {
			allowProfiles[id] = true
		}
	}
	authenticatedHTTPConfigured := false
	for id := range allowProfiles {
		if _, ok := authProfiles[id]; ok {
			authenticatedHTTPConfigured = true
			break
		}
	}

	paths := runtimepaths.FromReader(reader)
	failureCooldown := 72 * time.Hour
	if reader.IsSet("contacts.proactive.failure_cooldown") {
		if configured := reader.GetDuration("contacts.proactive.failure_cooldown"); configured > 0 {
			failureCooldown = configured
		}
	}

	// contacts_send calls the Telegram Bot API itself when no Telegram channel runs in this
	// process, with the channel-telegram plugin's token or the legacy telegram.bot_token.
	telegramToken, telegramBaseURL := telegramlegacy.Credentials(context.Background(), reader)

	pluginsStateDir := ""
	if strings.TrimSpace(paths.PluginsDir) != "" {
		pluginsStateDir = strings.TrimSpace(paths.StateDir)
	}

	return StaticRegistryConfig{
		Common: StaticCommonConfig{
			UserAgent:                   strings.TrimSpace(reader.GetString("user_agent")),
			PathRoots:                   pathroots.New("", paths.CacheDir, paths.StateDir),
			PluginsStateDir:             pluginsStateDir,
			AuthenticatedHTTPConfigured: authenticatedHTTPConfigured,
		},
		ReadFile: StaticReadFileConfig{
			MaxBytes:  reader.GetInt64("tools.read_file.max_bytes"),
			DenyPaths: append([]string(nil), reader.GetStringSlice("tools.read_file.deny_paths")...),
		},
		WriteFile: StaticWriteFileConfig{
			Enabled:  reader.GetBool("tools.write_file.enabled"),
			MaxBytes: reader.GetInt("tools.write_file.max_bytes"),
		},
		EditFile: StaticEditFileConfig{
			Enabled:  reader.GetBool("tools.edit_file.enabled"),
			MaxBytes: reader.GetInt("tools.edit_file.max_bytes"),
		},
		Bash: StaticBashConfig{
			Enabled:         reader.GetBool("tools.bash.enabled"),
			Timeout:         reader.GetDuration("tools.bash.timeout"),
			MaxOutputBytes:  reader.GetInt("tools.bash.max_output_bytes"),
			DenyPaths:       append([]string(nil), reader.GetStringSlice("tools.bash.deny_paths")...),
			PathExtra:       append([]string(nil), reader.GetStringSlice("tools.bash.path_extra")...),
			InjectedEnvVars: shellenv.InjectedEnvVarsFromConfig(reader.Get("tools.bash.injected_env_vars")),
			Elevation: elevate.Config{
				Key:             "tools.bash.elevation",
				Enabled:         reader.GetBool("tools.bash.elevation.enabled"),
				ApprovalTimeout: reader.GetDuration("tools.bash.elevation.approval_timeout"),
				Dialog:          strings.TrimSpace(reader.GetString("tools.bash.elevation.dialog")),
				Askpass:         strings.TrimSpace(reader.GetString("tools.bash.elevation.askpass")),
				Approver:        strings.TrimSpace(reader.GetString("tools.bash.elevation.approver")),
			},
		},
		PowerShell: StaticPowerShellConfig{
			Enabled:         reader.GetBool("tools.powershell.enabled"),
			Timeout:         reader.GetDuration("tools.powershell.timeout"),
			MaxOutputBytes:  reader.GetInt("tools.powershell.max_output_bytes"),
			DenyPaths:       append([]string(nil), reader.GetStringSlice("tools.powershell.deny_paths")...),
			InjectedEnvVars: shellenv.InjectedEnvVarsFromConfig(reader.Get("tools.powershell.injected_env_vars")),
			Elevation: elevate.Config{
				Key:             "tools.powershell.elevation",
				Enabled:         reader.GetBool("tools.powershell.elevation.enabled"),
				ApprovalTimeout: reader.GetDuration("tools.powershell.elevation.approval_timeout"),
			},
		},
		URLFetch: StaticURLFetchConfig{
			Enabled:          reader.GetBool("tools.url_fetch.enabled"),
			Timeout:          reader.GetDuration("tools.url_fetch.timeout"),
			MaxBytes:         reader.GetInt64("tools.url_fetch.max_bytes"),
			MaxBytesDownload: reader.GetInt64("tools.url_fetch.max_bytes_download"),
			Auth: &builtin.URLFetchAuth{
				AllowProfiles: allowProfiles,
				Profiles:      secrets.NewProfileStore(authProfiles),
			},
		},
		WebSearch: StaticWebSearchConfig{
			Enabled:    reader.GetBool("tools.web_search.enabled"),
			Timeout:    reader.GetDuration("tools.web_search.timeout"),
			MaxResults: reader.GetInt("tools.web_search.max_results"),
		},
		ContactsSend: StaticContactsSendConfig{
			Enabled:          reader.GetBool("tools.contacts_send.enabled"),
			ContactsDir:      paths.ContactsDir,
			TelegramBotToken: telegramToken,
			TelegramBaseURL:  telegramBaseURL,
			// The legacy token; the Slack plugin's own comes before it when the tool sends.
			SlackBotToken: slacklegacy.BotToken(reader),
			SlackBaseURL:  strings.TrimSpace(reader.GetString("slack.base_url")),
			// The legacy token; the LINE plugin's own comes before it when the tool sends.
			LineChannelToken: linelegacy.AccessToken(reader),
			LineBaseURL:      strings.TrimSpace(reader.GetString("line.base_url")),
			// The legacy credentials; the Lark plugin's own come before them when the tool sends.
			LarkAppID:             larklegacy.AppID(reader),
			LarkAppSecret:         larklegacy.AppSecret(reader),
			LarkBaseURL:           strings.TrimSpace(reader.GetString("lark.base_url")),
			MixinKeystoreFile:     pathutil.ResolveConfigRelativePath(reader.GetString("mixin.keystore_file"), reader.GetString("config")),
			FailureCooldown:       failureCooldown,
			AgentSendCooldown:     reader.GetDuration("contacts.agent_send.cooldown"),
			StateDir:              paths.StateDir,
			AgentLinkReplyTimeout: reader.GetDuration("contacts.agent_link.reply_timeout"),
		},
		TodoList: StaticTodoListConfig{CronPath: paths.CronPath},
		Config: StaticConfigToolsConfig{
			GetEnabled: reader.GetBool("tools.config_get.enabled"),
			SetEnabled: reader.GetBool("tools.config_set.enabled"),
			ToolSearch: reader.GetBool("tools.tool_search.enabled"),
			ConfigPath: pathutil.ExpandHomePath(strings.TrimSpace(reader.GetString("config"))),
			StateDir:   paths.StateDir,
		},
	}, nil
}

// IsKnownBuiltinToolName reports whether name is a built-in tool, by its name or an earlier one
// (todo_update for job_manage).
func IsKnownBuiltinToolName(name string) bool {
	_, ok := builtinToolNameSet[CanonicalBuiltinToolName(name)]
	return ok
}

// CanonicalBuiltinToolName is name in lower case, with a tool's earlier name replaced by its
// current one: todo_update is job_manage.
func CanonicalBuiltinToolName(name string) string {
	return jobconfig.CanonicalToolName(strings.ToLower(strings.TrimSpace(name)))
}

func ExplicitBuiltinToolRefs(task string, consumed map[string]bool) map[string]bool {
	names := caprefs.Names(task)
	if len(names) == 0 {
		return nil
	}
	out := make(map[string]bool, len(names))
	for _, name := range names {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			continue
		}
		if consumed[name] {
			continue
		}
		name = CanonicalBuiltinToolName(name)
		if consumed[name] {
			continue
		}
		if !IsKnownBuiltinToolName(name) {
			continue
		}
		out[name] = true
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func BuiltinToolTriggers(task string, consumed map[string]bool) map[string]bool {
	return AddImageToolIntentTriggers(ExplicitBuiltinToolRefs(task, consumed), task, false)
}

func AddImageToolIntentTriggers(triggers map[string]bool, task string, activeImage bool) map[string]bool {
	if !ImageToolIntentMatches(task, activeImage) {
		return triggers
	}
	if triggers == nil {
		triggers = make(map[string]bool, 2)
	}
	triggers[BuiltinImageGenerate] = true
	triggers[BuiltinImageEdit] = true
	return triggers
}

func RegisterStaticTools(reg *tools.Registry, cfg StaticRegistryConfig, selected map[string]bool, triggers map[string]bool) {
	if reg == nil {
		return
	}
	isSelected := func(name string) bool {
		if len(selected) == 0 {
			return true
		}
		if selected[name] {
			return true
		}
		if name == BuiltinJobList && selected[jobconfig.LegacyListToolName] {
			return true
		}
		if name == BuiltinJobManage && selected[jobconfig.LegacyToolName] {
			return true
		}
		return false
	}
	isEnabled := func(name string, enabled bool) bool {
		return enabled || triggers[name]
	}

	if isSelected(BuiltinReadFile) {
		_ = reg.Replace(builtin.NewReadFileToolWithDenyPaths(
			cfg.ReadFile.MaxBytes,
			append([]string(nil), cfg.ReadFile.DenyPaths...),
			cfg.Common.PathRoots,
		))
	}

	if isSelected(BuiltinWriteFile) && isEnabled(BuiltinWriteFile, cfg.WriteFile.Enabled) {
		_ = reg.Replace(builtin.NewWriteFileTool(
			true,
			cfg.WriteFile.MaxBytes,
			cfg.Common.PathRoots,
		))
	}

	if isSelected(BuiltinEditFile) && isEnabled(BuiltinEditFile, cfg.EditFile.Enabled) {
		// edit_file shows a file's text in its diff, so it refuses what read_file refuses.
		_ = reg.Replace(builtin.NewEditFileToolWithDenyPaths(
			true,
			cfg.EditFile.MaxBytes,
			cfg.ReadFile.DenyPaths,
			cfg.Common.PathRoots,
		))
	}

	if isSelected(BuiltinBash) && isEnabled(BuiltinBash, cfg.Bash.Enabled) {
		bt := builtin.NewBashTool(
			true,
			cfg.Bash.Timeout,
			cfg.Bash.MaxOutputBytes,
			cfg.Common.PathRoots,
		)
		bt.DenyPaths = append([]string(nil), cfg.Bash.DenyPaths...)
		bt.PathExtra = append([]string(nil), cfg.Bash.PathExtra...)
		bt.InjectedEnvVars = shellenv.CloneInjectedEnvVars(cfg.Bash.InjectedEnvVars)
		bt.Elevation = cfg.Bash.Elevation
		if cfg.Common.AuthenticatedHTTPConfigured {
			// Safety default: allow bash for local automation, but deny curl when authenticated HTTP is configured.
			bt.DenyTokens = append(bt.DenyTokens, "curl")
		}
		_ = reg.Replace(bt)
	}

	if isSelected(BuiltinPowerShell) && isEnabled(BuiltinPowerShell, cfg.PowerShell.Enabled) {
		pt := builtin.NewPowerShellTool(
			true,
			cfg.PowerShell.Timeout,
			cfg.PowerShell.MaxOutputBytes,
			cfg.Common.PathRoots,
		)
		pt.DenyPaths = append([]string(nil), cfg.PowerShell.DenyPaths...)
		pt.InjectedEnvVars = shellenv.CloneInjectedEnvVars(cfg.PowerShell.InjectedEnvVars)
		pt.Elevation = cfg.PowerShell.Elevation
		if cfg.Common.AuthenticatedHTTPConfigured {
			pt.DenyTokens = append(pt.DenyTokens, "curl")
		}
		_ = reg.Replace(pt)
	}

	if isSelected(BuiltinURLFetch) && isEnabled(BuiltinURLFetch, cfg.URLFetch.Enabled) {
		uf := builtin.NewURLFetchToolWithAuthLimits(
			true,
			cfg.URLFetch.Timeout,
			cfg.URLFetch.MaxBytes,
			cfg.URLFetch.MaxBytesDownload,
			strings.TrimSpace(cfg.Common.UserAgent),
			strings.TrimSpace(cfg.Common.PathRoots.FileCacheDir),
			cfg.URLFetch.Auth,
		)
		if mgr := pluginreader.For(cfg.Common.PluginsStateDir); mgr != nil {
			uf.Reader = mgr
		}
		_ = reg.Replace(uf)
	}

	if isSelected(BuiltinWebSearch) && isEnabled(BuiltinWebSearch, cfg.WebSearch.Enabled) {
		ws := builtin.NewWebSearchTool(
			true,
			cfg.WebSearch.Timeout,
			cfg.WebSearch.MaxResults,
			strings.TrimSpace(cfg.Common.UserAgent),
		)
		if mgr := pluginreader.For(cfg.Common.PluginsStateDir); mgr != nil {
			ws.Extension = mgr
		}
		_ = reg.Replace(ws)
	}

	// contacts_list reads the contacts in agent.db, as reading the contacts files with read_file did.
	if isSelected(BuiltinContactsList) && strings.TrimSpace(cfg.ContactsSend.ContactsDir) != "" {
		_ = reg.Replace(builtin.NewContactsListTool(cfg.ContactsSend.StateDir, cfg.ContactsSend.ContactsDir))
	}

	// job_list reads the scheduled jobs in agent.db. It only reads, so it does not depend on
	// tools.job_manage.enabled.
	if isSelected(BuiltinJobList) && strings.TrimSpace(cfg.TodoList.CronPath) != "" {
		_ = reg.Replace(builtin.NewJobListTool(cfg.TodoList.CronPath))
	}

	contactSendOpts := builtin.ContactsSendToolOptions{
		Enabled:               true,
		ContactsDir:           cfg.ContactsSend.ContactsDir,
		TelegramBotToken:      strings.TrimSpace(cfg.ContactsSend.TelegramBotToken),
		TelegramBaseURL:       strings.TrimSpace(cfg.ContactsSend.TelegramBaseURL),
		SlackBotToken:         strings.TrimSpace(cfg.ContactsSend.SlackBotToken),
		SlackBaseURL:          strings.TrimSpace(cfg.ContactsSend.SlackBaseURL),
		LineChannelToken:      strings.TrimSpace(cfg.ContactsSend.LineChannelToken),
		LineBaseURL:           strings.TrimSpace(cfg.ContactsSend.LineBaseURL),
		LarkAppID:             strings.TrimSpace(cfg.ContactsSend.LarkAppID),
		LarkAppSecret:         strings.TrimSpace(cfg.ContactsSend.LarkAppSecret),
		LarkBaseURL:           strings.TrimSpace(cfg.ContactsSend.LarkBaseURL),
		MixinKeystoreFile:     strings.TrimSpace(cfg.ContactsSend.MixinKeystoreFile),
		FailureCooldown:       cfg.ContactsSend.FailureCooldown,
		AgentSendCooldown:     cfg.ContactsSend.AgentSendCooldown,
		StateDir:              cfg.ContactsSend.StateDir,
		AgentLinkReplyTimeout: cfg.ContactsSend.AgentLinkReplyTimeout,
		PathRoots:             cfg.Common.PathRoots,
	}
	if isSelected(BuiltinAgentSend) {
		available, err := builtin.AgentSendAvailableInStateDir(context.Background(), cfg.ContactsSend.StateDir, cfg.ContactsSend.ContactsDir)
		if err == nil && available {
			_ = reg.Replace(builtin.NewAgentSendTool(contactSendOpts))
		}
	}

	// The config tools belong to the base registries; a run's triggered registration adds none
	// (an awareness run also adds triggered tools, and must never get config_set).
	if triggers == nil {
		registerConfigTools(reg, cfg, isSelected)
	}

	contactsSendEnabled := cfg.Common.Awareness && cfg.ContactsSend.Enabled
	if isSelected(BuiltinContactsSend) {
		switch {
		case isEnabled(BuiltinContactsSend, contactsSendEnabled):
			_ = reg.Replace(builtin.NewContactsSendTool(contactSendOpts))
		case cfg.ContactsSend.Enabled && triggers[SearchableContactsSendTrigger]:
			_ = reg.Replace(builtin.NewDeferredContactsSendTool(contactSendOpts))
		}
	}
}

// registerConfigTools registers config_get, and outside awareness config_set, as deferred tools.
func registerConfigTools(reg *tools.Registry, cfg StaticRegistryConfig, isSelected func(string) bool) {
	c := cfg.Config
	if !c.ToolSearch || strings.TrimSpace(c.ConfigPath) == "" {
		return
	}
	opts := configtools.Options{ConfigPath: c.ConfigPath, StateDir: c.StateDir}
	if c.GetEnabled && isSelected(BuiltinConfigGet) {
		_ = reg.Replace(configtools.NewGetTool(opts))
	}
	if c.SetEnabled && !cfg.Common.Awareness && isSelected(BuiltinConfigSet) {
		opts.SecretStore = secref.NewOSStore()
		_ = reg.Replace(configtools.NewSetTool(opts))
	}
}
