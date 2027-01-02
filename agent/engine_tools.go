package agent

import (
	"context"
	"time"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/quailyquaily/mistermorph/tools"
)

type EngineToolsConfig struct {
	SpawnEnabled bool
	CoderEnabled bool
	ToolTriggers map[string]bool
	PathRoots    pathroots.PathRoots
	// CoderEnv builds the environment the coding CLIs start in and finds them in it: the
	// bash tool's environment (the PowerShell tool's on Windows) with tools.coder.path_extra in
	// front of its PATH (shellenv.CoderEnvFromConfig).
	CoderEnv shellenv.CoderEnv
	// CoderBypassApprovals names the backends ("codex", "claude", "agy", "grok", "copilot", "muse") whose Console sessions start
	// without approval prompts or sandbox. Other runtimes bypass them regardless.
	CoderBypassApprovals map[string]bool
	// CoderIdleSleepTimeout closes idle resumable coding CLI processes after this duration without
	// a turn while keeping session state for transparent resume (tools.coder.idle_sleep_timeout).
	CoderIdleSleepTimeout time.Duration
	// WorkerNameSet is the name set (see WorkerNameSets) a task started by this engine names
	// its spawn and coder workers from; empty or unknown means the scientists. Nested runs and
	// resumed tasks keep the set of their task.
	WorkerNameSet string
	// WorkerRoles gives the role set (worker_roles.go) a task started by this engine takes its
	// spawn and coder workers' roles from, in place of the name set; nil, or a nil result, means
	// the workers are named from WorkerNameSet. It is read when a task starts and when a tool's
	// parameters are listed.
	WorkerRoles func() *WorkerRoleSet
	// AgentMaxConcurrency bounds how many spawn sub-agents and coder workers a top-level task
	// runs at the same time (tools.agent_max_concurrency). Values below 1 mean
	// DefaultAgentMaxConcurrency (4); 1 runs workers one at a time. A task snapshots the limit
	// when it starts.
	AgentMaxConcurrency int
}

// workerRoles is the role set new tasks' workers take, nil without one.
func (c EngineToolsConfig) workerRoles() *WorkerRoleSet {
	if c.WorkerRoles == nil {
		return nil
	}
	return c.WorkerRoles().clone()
}

func DefaultEngineToolsConfig() EngineToolsConfig {
	return EngineToolsConfig{
		SpawnEnabled:        true,
		AgentMaxConcurrency: DefaultAgentMaxConcurrency,
	}
}

type spawnToolDeps struct {
	LookupTool func(name string) (tools.Tool, bool)
	Runner     SubtaskRunner
	// Roles is EngineToolsConfig.workerRoles: with a role set the tool offers and requires `role`.
	Roles func() *WorkerRoleSet
	// MaxConcurrency is the normalized per-task worker concurrency limit in effect for the run.
	MaxConcurrency int
}

type coderToolDeps struct {
	Runner SubtaskRunner
	// RunSessions runs a task in the runtime's session for the coder (internal/codersessions).
	RunSessions func(context.Context, CoderRequest) (string, error)
	Roots       pathroots.PathRoots
	// Env is EngineToolsConfig.CoderEnv.
	Env shellenv.CoderEnv
	// LookupTool finds a registered tool: the shell tool, for the variables it injects.
	LookupTool func(name string) (tools.Tool, bool)
	// BypassApprovals is EngineToolsConfig.CoderBypassApprovals.
	BypassApprovals map[string]bool
	// Usage gives the recorder of runs' usage and quotas (usage.db); nil records nothing.
	Usage func() *coderusage.Recorder
	// ReadAgyQuota reads the Antigravity CLI's quota after an agy run; nil reads none.
	ReadAgyQuota func(ctx context.Context, coderEnv shellenv.CoderEnv) (coderusage.Quota, error)
	// ReadCopilotQuota reads GitHub Copilot CLI's quota after a copilot run; nil reads none.
	ReadCopilotQuota func(ctx context.Context, coderEnv shellenv.CoderEnv) (coderusage.Quota, error)
	// ReadMuseQuota reads Muse Code's quota after a muse run; nil reads none.
	ReadMuseQuota func(ctx context.Context, coderEnv shellenv.CoderEnv) (coderusage.Quota, error)
	// Roles is EngineToolsConfig.workerRoles: with a role set the tool offers and requires `role`.
	Roles func() *WorkerRoleSet
	// MaxConcurrency is the normalized per-task worker concurrency limit in effect for the run.
	MaxConcurrency int
}

// registerEngineTools registers the enabled engine tools and returns the prompt blocks that go
// with them.
func registerEngineTools(reg *tools.Registry, cfg EngineToolsConfig, spawnDeps spawnToolDeps, coderDeps coderToolDeps, modelProfiles ModelProfileLister) []PromptBlock {
	if reg == nil {
		return nil
	}
	var blocks []PromptBlock
	limit := NormalizeAgentMaxConcurrency(cfg.AgentMaxConcurrency)
	spawnDeps.Roles, coderDeps.Roles = cfg.workerRoles, cfg.workerRoles
	spawnDeps.MaxConcurrency, coderDeps.MaxConcurrency = limit, limit
	spawnActive := cfg.SpawnEnabled || cfg.ToolTriggers[spawnToolName]
	if spawnActive {
		if err := reg.Replace(newSpawnTool(spawnDeps)); err != nil {
			panic(err)
		}
		blocks = append(blocks, PromptBlock{Content: subtaskDelegationPromptBlock})
	}
	_, hasWorkThread := reg.Get("work_thread")
	if modelProfiles != nil && (spawnActive || hasWorkThread) {
		if err := reg.Replace(newListModelProfilesTool(modelProfiles)); err != nil {
			panic(err)
		}
		blocks = append(blocks, PromptBlock{Content: modelProfilesPromptBlock})
	}
	if cfg.CoderEnabled || cfg.ToolTriggers[coderToolName] {
		coderDeps.Roots = cfg.PathRoots
		coderDeps.Env = cfg.CoderEnv
		coderDeps.BypassApprovals = cfg.CoderBypassApprovals
		if err := reg.Replace(newCoderTool(coderDeps)); err != nil {
			panic(err)
		}
	}
	return blocks
}
