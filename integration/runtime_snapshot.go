package integration

import (
	"log/slog"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	"github.com/quailyquaily/mistermorph/internal/channelopts"
	"github.com/quailyquaily/mistermorph/internal/chatinfo"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/mcphost"
	"github.com/quailyquaily/mistermorph/internal/mixinlegacy"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/quailyquaily/mistermorph/internal/skillsutil"
	"github.com/quailyquaily/mistermorph/internal/slacklegacy"
	"github.com/quailyquaily/mistermorph/internal/telegramlegacy"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
)

type runtimeSnapshot struct {
	Logger              *slog.Logger
	InitErr             error
	LogOptions          agent.LogOptions
	LLMValues           llmutil.RuntimeValues
	LLMRequestTimeout   time.Duration
	AgentLimits         agent.Limits
	SkillsConfig        skillsutil.SkillsConfig
	StaticRegistry      toolsutil.StaticRegistryConfig
	Registry            registrySnapshot
	Guard               guard.Snapshot
	Telegram            telegramSnapshot
	Slack               slacklegacy.Settings
	PluginChannel       channelopts.PluginChannelConfig
	Mixin               mixinlegacy.Settings
	WeChat              channelopts.WeChatConfig
	WhatsApp            channelopts.WhatsAppConfig
	MCPServers          []mcphost.ServerConfig
	Paths               runtimepaths.Paths
	DefaultWorkspaceDir string
	AgentSettings       *agentsettings.ReaderSnapshot
	TaskTimeout         time.Duration
	Server              serverSnapshot
	// Heartbeat and Cron configure the job loop (see Runtime.RunJobs).
	Heartbeat channelopts.HeartbeatConfig
	Cron      channelopts.CronConfig
	// ChatInfo is how the job loop looks up the chats a job notifies.
	ChatInfo chatinfo.FetcherOptions
}

// serverSnapshot is the runtime API that ServeRuntimeAPI serves.
type serverSnapshot struct {
	Listen    string
	AuthToken string
	MaxQueue  int
}

type registrySnapshot struct {
	ToolsSpawnEnabled          bool
	ToolsCoderEnabled          bool
	ToolsCoderEnv              shellenv.CoderEnv
	ToolsCoderExtraEnv         map[string]string
	ToolsCoderIdleSleepTimeout time.Duration
	ToolsAgentNameSet          string
	ToolsAgentRoles            func() *agent.WorkerRoleSet
	ToolsAgentMaxConcurrency   int
	ToolsPlanCreateEnabled     bool
	ToolsPlanCreateMaxSteps    int
	ToolsJobManageEnabled      bool
	ToolsImageGenerateEnabled  bool
	ToolsImageEditEnabled      bool
	TaskPersistenceTargets     []string
	// ToolSearch and CodeMode are run options rather than registered tools, so BuiltinToolNames
	// does not select them; tools.tool_search.enabled and tools.codemode.enabled turn them off.
	ToolSearch toolsutil.ToolSearchConfig
	CodeMode   toolsutil.CodeModeConfig
}

func cloneLogOptions(in agent.LogOptions) agent.LogOptions {
	out := in
	out.RedactKeys = append([]string(nil), in.RedactKeys...)
	return out
}

func cloneSkillsConfig(in skillsutil.SkillsConfig) skillsutil.SkillsConfig {
	out := in
	out.Roots = append([]string(nil), in.Roots...)
	out.Requested = append([]string(nil), in.Requested...)
	return out
}

// telegramSnapshot is what the runtime's config says about the Telegram bot: what every plugin
// channel reads, how the legacy telegram.* keys run it, and the plugin's settings those keys give.
type telegramSnapshot struct {
	Base   channelopts.PluginChannelConfig
	Run    telegramlegacy.RunSettings
	Config map[string]any
}
