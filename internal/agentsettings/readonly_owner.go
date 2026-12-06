package agentsettings

import (
	"context"
	"fmt"
	"github.com/quailyquaily/mistermorph/internal/rolesets"
	"net/http"
	"strings"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/configstore"
	"github.com/quailyquaily/mistermorph/internal/jobconfig"
)

type readOnlyOwner struct {
	reader Reader
	reason string
}

func NewReadOnlyOwner(reader Reader, reason string) Owner {
	return &readOnlyOwner{
		reader: NewReaderSnapshot(reader),
		reason: strings.TrimSpace(reason),
	}
}

func (o *readOnlyOwner) CurrentReader() Reader {
	if o == nil {
		return nil
	}
	return o.reader
}

func (o *readOnlyOwner) View(ctx context.Context) (AgentSettingsView, error) {
	if o == nil || o.reader == nil {
		return AgentSettingsView{}, fmt.Errorf("agent settings reader is unavailable")
	}
	llmSettings, err := settingsFromRuntimeReader(o.reader)
	if err != nil {
		return AgentSettingsView{}, err
	}
	envManaged := CurrentEnvManaged(llmSettings.Provider)
	SanitizeManagedLLMFields(&llmSettings.LLMConfigFieldsPayload, envManaged.LLM, llmSettings.Provider)
	if len(envManaged.LLM) == 0 {
		envManaged.LLM = nil
	}
	skills, err := buildAgentSkillsSettingsPayloadFromReader(o.reader)
	if err != nil {
		return AgentSettingsView{}, err
	}
	configPath := strings.TrimSpace(o.reader.ConfigFileUsed())
	if configPath == "" {
		configPath = strings.TrimSpace(o.reader.GetString("config"))
	}
	configExists := false
	if configPath != "" {
		configExists, _ = configstore.Exists(configPath)
	}
	reason := o.reason
	if reason == "" {
		reason = "settings writer is unavailable"
	}
	view := AgentSettingsView{
		LLM:            llmSettings,
		EnvManaged:     envManaged,
		Skills:         skills,
		Tools:          toolsSettingsFromReader(o.reader),
		Avatars:        avatarsSettingsFromReader(o.reader),
		MCP:            mcpSettingsFromReader(o.reader),
		ConfigPath:     configPath,
		ConfigExists:   configExists,
		ConfigValid:    true,
		ConfigSource:   "runtime",
		ReadOnly:       true,
		ReadOnlyReason: reason,
	}
	if err := viewRoleSets(ctx, roleSetStore(o.reader), &view); err != nil {
		return AgentSettingsView{}, err
	}
	return view, nil
}

func (o *readOnlyOwner) Update(context.Context, AgentSettingsUpdate) (AgentSettingsView, error) {
	reason := "settings writer is unavailable"
	if o != nil && strings.TrimSpace(o.reason) != "" {
		reason = strings.TrimSpace(o.reason)
	}
	return AgentSettingsView{}, &StatusError{Status: http.StatusMethodNotAllowed, Message: reason}
}

func toolsSettingsFromReader(reader Reader) ToolsSettingsPayload {
	if reader == nil {
		return ToolsSettingsPayload{}
	}
	return ToolsSettingsPayload{
		WriteFile:        ToolEnabledPayload{Enabled: reader.GetBool("tools.write_file.enabled")},
		Spawn:            ToolEnabledPayload{Enabled: reader.GetBool("tools.spawn.enabled")},
		Coder:            ToolEnabledPayload{Enabled: reader.GetBool("tools.coder.enabled")},
		ContactsSend:     ToolEnabledPayload{Enabled: reader.GetBool("tools.contacts_send.enabled")},
		JobManage:        ToolEnabledPayload{Enabled: jobconfig.ToolEnabled(reader)},
		LegacyTodoUpdate: ToolEnabledPayload{Enabled: jobconfig.ToolEnabled(reader)},
		PlanCreate:       ToolEnabledPayload{Enabled: reader.GetBool("tools.plan_create.enabled")},
		CodeMode:         ToolEnabledPayload{Enabled: reader.GetBool("tools.codemode.enabled")},
		ToolSearch:       ToolEnabledPayload{Enabled: reader.GetBool("tools.tool_search.enabled")},
		URLFetch:         ToolEnabledPayload{Enabled: reader.GetBool("tools.url_fetch.enabled")},
		WebSearch:        ToolEnabledPayload{Enabled: reader.GetBool("tools.web_search.enabled")},
		Bash:             ToolEnabledPayload{Enabled: reader.GetBool("tools.bash.enabled")},
		PowerShell:       ToolEnabledPayload{Enabled: reader.GetBool("tools.powershell.enabled")},
		AgentNameSet:     agent.NormalizeWorkerNameSet(reader.GetString(agentNameSetConfigPath)),
		AgentRoleSet:     strings.TrimSpace(reader.GetString(rolesets.WorkerConfigKey)),
	}
}
