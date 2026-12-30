package toolschema

import (
	"encoding/json"
	"testing"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/pluginchannel"
	"github.com/quailyquaily/mistermorph/internal/memorytools"
	"github.com/quailyquaily/mistermorph/internal/ownertools"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/tools"
	dmtools "github.com/quailyquaily/mistermorph/tools/accountdm"
	"github.com/quailyquaily/mistermorph/tools/builtin"
	larktools "github.com/quailyquaily/mistermorph/tools/lark"
	mixintools "github.com/quailyquaily/mistermorph/tools/mixin"
	slacktools "github.com/quailyquaily/mistermorph/tools/slack"
)

func TestDefaultVisibilityAndDeferredTools(t *testing.T) {
	var roots pathroots.PathRoots
	coreVisible := []tools.Tool{
		builtin.NewReadFileTool(0),
		builtin.NewWriteFileTool(true, 0, roots),
		builtin.NewBashTool(true, 0, 0, roots),
		builtin.NewPowerShellTool(true, 0, 0, roots),
		builtin.NewURLFetchTool(true, 0, 0, "", ""),
		builtin.NewWebSearchTool(true, "", 0, 0, ""),
		builtin.NewContactsListTool("", ""),
		builtin.NewJobListTool(""),
		builtin.NewChannelPostTool(),
		pluginchannel.NewReactToolForSchema("Telegram"),
		slacktools.NewReactTool(nil, "", "", nil, nil),
		larktools.NewReactTool(nil, ""),
	}
	coreVisible = append(coreVisible, agent.EngineTools()...)
	for _, tool := range coreVisible {
		if tools.IsDeferred(tool) {
			t.Errorf("core/direct tool %s should not be deferred", tool.Name())
		}
	}
	for _, tool := range memorytools.Catalog() {
		wantDeferred := tool.Name() != "memory_save"
		if tools.IsDeferred(tool) != wantDeferred {
			t.Errorf("memory tool %s deferred = %v, want %v", tool.Name(), tools.IsDeferred(tool), wantDeferred)
		}
	}
	for _, tool := range ownertools.Catalog() {
		wantDeferred := tool.Name() != ownertools.WorkspaceListName && tool.Name() != ownertools.TopicSearchName && tool.Name() != ownertools.WorkThreadName
		if tools.IsDeferred(tool) != wantDeferred {
			t.Errorf("owner tool %s deferred = %v, want %v", tool.Name(), tools.IsDeferred(tool), wantDeferred)
		}
	}

	deferredTools := []tools.Tool{
		builtin.NewPlanCreateTool(nil, "", nil, 0),
		builtin.NewJobManageTool(true, "", ""),
		builtin.NewAgentSendTool(builtin.ContactsSendToolOptions{}),
		builtin.NewDeferredContactsSendTool(builtin.ContactsSendToolOptions{}),
		dmtools.NewSendFileTool("Telegram", nil, "", 0),
		pluginchannel.NewSendPhotoToolForSchema("Telegram", 0),
		pluginchannel.NewSendVoiceToolForSchema("Telegram", 0),
		slacktools.NewSendFileTool(nil, "", "", nil, "", 0),
		larktools.NewSendFileTool(nil, "", "", 0),
		larktools.NewSendPhotoTool(nil, "", "", 0),
		larktools.NewSendVoiceTool(nil, "", "", 0),
		mixintools.NewSendAttachmentTool(nil, "", "", "", 0, mixintools.AttachmentFile),
		mixintools.NewSendAttachmentTool(nil, "", "", "", 0, mixintools.AttachmentPhoto),
		mixintools.NewSendAttachmentTool(nil, "", "", "", 0, mixintools.AttachmentAudio),
		dmtools.NewSendFileTool("Discord", nil, "", 0),
	}
	for _, tool := range deferredTools {
		if !tools.IsDeferred(tool) {
			t.Errorf("tool %s should be deferred", tool.Name())
		}
	}
}

func TestBuildListsEveryToolOnTheToolsPage(t *testing.T) {
	catalog := Build()
	for _, name := range []string{
		"read_file", "write_file", "bash", "powershell", "url_fetch", "web_search",
		"plan_create", "job_manage", "job_list", "codemode", "tool_search", "spawn", "coder",
		"contacts_send", "agent_send", "image_generate", "image_edit", "channel_post",
		"memory_save", "memory_search", "memory_forget", "journal_search", "journal_read",
	} {
		tool, ok := catalog.Tools[name]
		if !ok {
			t.Errorf("tool %s missing", name)
			continue
		}
		checkTool(t, tool)
	}
	channels := map[string][]string{
		"console":  {"skill_install_preview", "skill_install", "plugin_install_preview", "plugin_install"},
		"telegram": {"send_file", "send_photo", "send_voice", "message_react"},
		"slack":    {"send_file", "message_react"},
		"lark":     {"send_file", "send_photo", "send_voice", "message_react"},
		"mixin":    {"send_file", "send_photo", "send_voice"},
		"wechat":   {"send_file"},
		"whatsapp": {"send_file", "send_photo", "send_voice"},
		"discord":  {"send_file", "message_react"},
		"x":        {"channel_post"},
	}
	for channel, names := range channels {
		got := catalog.Channels[channel]
		if len(got) != len(names) {
			t.Errorf("%s tools = %d, want %d", channel, len(got), len(names))
			continue
		}
		for i, name := range names {
			if got[i].Name != name {
				t.Errorf("%s tool %d = %s, want %s", channel, i, got[i].Name, name)
			}
			checkTool(t, got[i])
		}
	}
}

func checkTool(t *testing.T, tool Tool) {
	t.Helper()
	if tool.Description == "" {
		t.Errorf("%s has no description", tool.Name)
	}
	var schema map[string]any
	if err := json.Unmarshal(tool.Parameters, &schema); err != nil || schema["type"] != "object" {
		t.Errorf("%s schema = %s (%v)", tool.Name, tool.Parameters, err)
	}
}
