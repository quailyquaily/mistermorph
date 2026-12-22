package toolsutil

import (
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/imagesession"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/quailyquaily/mistermorph/tools/builtin"
	"github.com/spf13/viper"
)

type RuntimeToolsRegisterConfig struct {
	PlanCreate PlanCreateRegisterConfig
	JobManage  JobManageRegisterConfig
	Image      ImageToolsRegisterConfig
	ToolSearch ToolSearchConfig
	CodeMode   CodeModeConfig
	Memories   MemoriesConfig
}

// MemoriesConfig is memories: when enabled, a run that has an audience gets the memory and journal
// tools and the memories it may hear in its prompt.
type MemoriesConfig struct {
	Enabled bool
}

// CodeModeConfig is tools.codemode: the codemode tool, which runs a model-written JavaScript
// program that calls the run's tools.
type CodeModeConfig struct {
	Enabled          bool
	Timeout          time.Duration
	MaxToolCalls     int
	MaxParallelCalls int
	// MaxMemoryBytes is the memory limit of one script's JavaScript runtime.
	MaxMemoryBytes int64
}

// ToolSearchConfig is tools.tool_search: when enabled, MCP tools and tools.Deferred tools stay
// hidden until the model finds them with tool_search.
type ToolSearchConfig struct {
	Enabled bool
}

type runtimeRegisterConfigReader interface {
	GetBool(string) bool
	GetDuration(string) time.Duration
	GetInt(string) int
	GetInt64(string) int64
	GetString(string) string
	GetStringSlice(string) []string
	IsSet(string) bool
}

type RuntimeToolLLMOptions struct {
	DefaultClient    llm.Client
	DefaultModel     string
	PlanCreateClient llm.Client
	PlanCreateModel  string
	ImageClient      llm.ImageClient
	ImageSession     *imagesession.Store
	ImageScope       imagesession.Scope
	ImageRetained    bool
	ToolTriggers     map[string]bool
	PersonaDir       string
	// DecisionClient, when set, is the decision route's own client, for structured judgments
	// such as matching a TODO to delete.
	DecisionClient llm.Client
	DecisionModel  string
}

func LoadRuntimeToolsRegisterConfigFromViper() RuntimeToolsRegisterConfig {
	return LoadRuntimeToolsRegisterConfigFromReader(viper.GetViper())
}

func LoadRuntimeToolsRegisterConfigFromReader(r runtimeRegisterConfigReader) RuntimeToolsRegisterConfig {
	return RuntimeToolsRegisterConfig{
		PlanCreate: LoadPlanCreateRegisterConfigFromReader(r),
		JobManage:  LoadJobManageRegisterConfigFromReader(r),
		Image:      LoadImageToolsRegisterConfigFromReader(r),
		ToolSearch: ToolSearchConfig{
			Enabled: r.GetBool("tools.tool_search.enabled"),
		},
		Memories: MemoriesConfig{
			Enabled: r.GetBool("memories.enabled"),
		},
		CodeMode: CodeModeConfig{
			Enabled:          r.GetBool("tools.codemode.enabled"),
			Timeout:          r.GetDuration("tools.codemode.timeout"),
			MaxToolCalls:     r.GetInt("tools.codemode.max_tool_calls"),
			MaxParallelCalls: r.GetInt("tools.codemode.max_parallel_calls"),
			MaxMemoryBytes:   r.GetInt64("tools.codemode.max_memory_bytes"),
		},
	}
}

func RegisterRuntimeTools(reg *tools.Registry, cfg RuntimeToolsRegisterConfig, opts RuntimeToolLLMOptions) {
	if reg == nil {
		return
	}
	planClient := opts.PlanCreateClient
	if planClient == nil {
		planClient = opts.DefaultClient
	}
	planModel := opts.PlanCreateModel
	if strings.TrimSpace(planModel) == "" {
		planModel = strings.TrimSpace(opts.DefaultModel)
	}
	if opts.ToolTriggers[BuiltinPlanCreate] {
		cfg.PlanCreate.Enabled = true
	}
	if opts.ToolTriggers[BuiltinJobManage] {
		cfg.JobManage.Enabled = true
	}
	imageCfg := cfg.Image
	if opts.ToolTriggers[BuiltinImageGenerate] {
		imageCfg.GenerateEnabled = true
	}
	if opts.ToolTriggers[BuiltinImageEdit] {
		imageCfg.EditEnabled = true
	}
	if strings.TrimSpace(imageCfg.Model) == "" {
		imageCfg.Model = strings.TrimSpace(opts.DefaultModel)
	}
	imageCfg.SessionStore = opts.ImageSession
	imageCfg.SessionScope = opts.ImageScope
	imageTriggered := opts.ImageRetained ||
		opts.ToolTriggers[BuiltinImageGenerate] ||
		opts.ToolTriggers[BuiltinImageEdit]
	RegisterImageTools(reg, imageCfg, opts.ImageClient, imageTriggered)
	RegisterPlanTool(reg, cfg.PlanCreate, planClient, planModel, opts.PersonaDir)
	RegisterJobManageTool(reg, cfg.JobManage, opts.DefaultClient, opts.DefaultModel)
	if opts.DecisionClient != nil {
		if tool, ok := reg.Get(BuiltinJobManage); ok {
			if todoTool, ok := tool.(*builtin.JobManageTool); ok {
				todoTool.DecisionClient = opts.DecisionClient
				todoTool.DecisionModel = opts.DecisionModel
			}
		}
	}
}
