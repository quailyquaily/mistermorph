package taskruntime

import (
	"context"
	"log/slog"
	"strings"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/pluginmemory"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/tools"
)

// pluginMemory is a run's memories when a plugin keeps them (internal/pluginmemory): the plugin's
// running module and whose memories this run's are.
type pluginMemory struct {
	provider *pluginmemory.Provider
	scope    string
	// session names the conversation, as the plugin is told it with an exchange.
	session  string
	readOnly bool
}

// PluginMemoryFor returns the memory plugin's part in a run that answers who, nil when no enabled
// plugin keeps memories, the one that does keeps none for this kind of audience, or the run
// answers no one. Such a run has the built-in memories.
func PluginMemoryFor(ctx context.Context, paths runtimepaths.Paths, who audience.Audience, session string, readOnly bool, logger *slog.Logger) *pluginMemory {
	stateDir := strings.TrimSpace(paths.StateDir)
	if stateDir == "" || strings.TrimSpace(paths.PluginsDir) == "" || who.IsZero() {
		return nil
	}
	as := pluginAudience(who)
	provider := pluginmemory.For(stateDir).Active(ctx, logger)
	if !provider.Serves(as) {
		return nil
	}
	return &pluginMemory{provider: provider, scope: pluginmemory.Scope(as), session: strings.TrimSpace(session), readOnly: readOnly}
}

// attach puts the plugin's memory tools in the run's registry, under the names of the built-in
// memory tools: the model, and the rules for what a steer run may call, see the same tools
// whatever keeps the memories.
func (m *pluginMemory) attach(reg *tools.Registry) error {
	if m == nil || reg == nil {
		return nil
	}
	for _, tool := range m.provider.Tools(m.scope, m.readOnly) {
		if err := reg.Replace(tool); err != nil {
			return err
		}
	}
	return nil
}

// appendPrompt adds what the model is told about its memory.
func (m *pluginMemory) appendPrompt(spec *agent.PromptSpec) {
	if m == nil || spec == nil {
		return
	}
	spec.Blocks = append(spec.Blocks, agent.PromptBlock{Content: m.provider.PromptBlock(m.readOnly)})
}

// runContext gives a fresh run, and a steer run, the memories that bear on its message.
func (m *pluginMemory) runContext(logger *slog.Logger) agent.RunContext {
	if m == nil || !m.provider.Recall {
		return nil
	}
	return func(ctx context.Context, in agent.RunInput) []string {
		prompt := in.Task
		if in.Current != nil {
			if text := messageText(*in.Current); strings.TrimSpace(text) != "" {
				prompt = text
			}
		}
		if note := m.provider.RecallNote(ctx, logger, m.scope, prompt); note != "" {
			return []string{note}
		}
		return nil
	}
}

// ingest sends a finished turn to the plugin, in the background: the message, what was sent while
// the run worked with the reply each got, and the reply the person got in the end.
func (m *pluginMemory) ingest(ctx context.Context, logger *slog.Logger, task string, steers []plugins.Steer, reply string) {
	if m == nil || m.readOnly || !m.provider.Capture || !m.provider.CanIngest() || strings.TrimSpace(task) == "" || strings.TrimSpace(reply) == "" {
		return
	}
	messages := []pluginmemory.Message{{Role: "user", Content: task}}
	for _, steer := range steers {
		messages = append(messages, pluginmemory.Message{Role: "user", Content: steer.Prompt}, pluginmemory.Message{Role: "assistant", Content: steer.Reply})
	}
	messages = append(messages, pluginmemory.Message{Role: "assistant", Content: reply})
	provider, scope, session := m.provider, m.scope, m.session
	ctx = context.WithoutCancel(ctx)
	go func() {
		if err := provider.Ingest(ctx, scope, session, messages); err != nil && logger != nil {
			logger.Warn("plugin_memory_ingest_failed", "plugin", provider.Plugin, "error", err.Error())
		}
	}()
}
