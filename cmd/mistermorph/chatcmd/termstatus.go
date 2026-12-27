package chatcmd

import (
	"os"
	"strings"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"github.com/quailyquaily/mistermorph/internal/termstatus"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

var preservedChatSessionStringFlags = []string{
	"config",
	"state-dir",
	"runtime-url",
	"profile",
	"provider",
	"model",
	"workspace",
}

func resolveChatExecutable() string {
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		return exe
	}
	if len(os.Args) > 0 && strings.TrimSpace(os.Args[0]) != "" {
		return os.Args[0]
	}
	return "morph"
}

func lookupChangedChatFlag(cmd *cobra.Command, name string) (*pflag.Flag, bool) {
	for c := cmd; c != nil; c = c.Parent() {
		if f := c.Flags().Lookup(name); f != nil && f.Changed {
			return f, true
		}
		if f := c.PersistentFlags().Lookup(name); f != nil && f.Changed {
			return f, true
		}
	}
	if cmd != nil {
		if f := cmd.InheritedFlags().Lookup(name); f != nil && f.Changed {
			return f, true
		}
	}
	return nil, false
}

// buildChatResumeArgv constructs the deterministic OSC 7577 resume argv for morph chat.
func buildChatResumeArgv(exePath string, cmd *cobra.Command, activeTopicID string) []string {
	exePath = strings.TrimSpace(exePath)
	if exePath == "" {
		exePath = "morph"
	}
	argv := []string{exePath, "chat"}
	for _, name := range preservedChatSessionStringFlags {
		if f, ok := lookupChangedChatFlag(cmd, name); ok {
			argv = append(argv, "--"+name, f.Value.String())
		}
	}
	if f, ok := lookupChangedChatFlag(cmd, "no-workspace"); ok {
		if f.Value.String() == "true" {
			argv = append(argv, "--no-workspace")
		} else {
			argv = append(argv, "--no-workspace="+f.Value.String())
		}
	}
	if topicID := strings.TrimSpace(activeTopicID); topicID != "" {
		argv = append(argv, "--topic", topicID)
	}
	return argv
}

func newChatTermReporter(cmd *cobra.Command, cwd string) *termstatus.Reporter {
	if strings.TrimSpace(cwd) == "" {
		cwd, _ = os.Getwd()
	}
	exePath := resolveChatExecutable()
	r := termstatus.New(termstatus.Options{})
	r.ConfigureResume(cwd, func(topicID string) []string {
		return buildChatResumeArgv(exePath, cmd, topicID)
	})
	return r
}

func chatPlanProgress(plan *agent.Plan) *int {
	if plan == nil || len(plan.Steps) == 0 {
		return nil
	}
	completed := 0
	for _, step := range plan.Steps {
		if step.Status == agent.PlanStatusCompleted {
			completed++
		}
	}
	return termstatus.Progress(completed * 100 / len(plan.Steps))
}

func chatContextPlanProgress(runCtx *agent.Context) *int {
	if runCtx == nil {
		return nil
	}
	return chatPlanProgress(runCtx.Plan)
}

func chatApprovalStatusSummary(record guard.ApprovalRecord, supplied map[string]any) string {
	data := chatApprovalData(record, supplied)
	var parts []string
	if data.tool != "" {
		parts = append(parts, data.tool)
	}
	if data.action != "" {
		parts = append(parts, data.action)
	}
	summary := termstatus.SingleLine(strings.Join(parts, " · "))
	if summary == "" {
		return "Approval required"
	}
	return summary
}

func (m *chatModel) hasPendingRemoteApproval() bool {
	if m == nil || m.sharedChat == nil || m.listing || m.deleted {
		return false
	}
	for _, t := range m.tasks {
		if t.TopicID == m.id && t.Status == taskdomain.TaskPending && t.ApprovalRequestID != "" && !m.resolvedApprovals[t.ApprovalRequestID] {
			return true
		}
	}
	return false
}

func (m *chatModel) activeRemoteTopicID() string {
	if m == nil || m.sharedChat == nil {
		return ""
	}
	if m.id != "" {
		return m.id
	}
	if !m.listing {
		if d := m.drafts[""]; d != nil && d.bound != "" {
			return d.bound
		}
	}
	return ""
}

func (m *chatModel) markDeliberateExit() {
	if m == nil {
		return
	}
	m.deliberateExit = true
	if m.termStatus != nil {
		m.termStatus.ClearResume()
	}
}

func (m *chatModel) currentTermStatus() (termstatus.Status, bool) {
	if m == nil || m.deliberateExit || m.quitAfterTranscript {
		return termstatus.Status{}, false
	}
	if p := m.activePrompt(); p != nil {
		switch p.kind {
		case chatPromptQuestion:
			msg := termstatus.SingleLine(promptText(p.text))
			if msg == "" {
				msg = "Waiting for user answer"
			}
			return termstatus.Status{
				State: termstatus.StateBlocked,
				Kind:  termstatus.KindQuestion,
				Msg:   msg,
			}, true
		default:
			cmdText := termstatus.SingleLine(promptText(p.command))
			msg := "Administrator rights needed"
			if cmdText != "" {
				msg = "$ " + cmdText
			}
			return termstatus.Status{
				State: termstatus.StateBlocked,
				Kind:  termstatus.KindAuth,
				Msg:   msg,
			}, true
		}
	}
	if m.approval != nil {
		return termstatus.Status{
			State: termstatus.StateBlocked,
			Kind:  termstatus.KindPermission,
			Msg:   chatApprovalStatusSummary(*m.approval, m.approvalParams),
		}, true
	}
	if m.hasPendingRemoteApproval() {
		return termstatus.Status{
			State: termstatus.StateBlocked,
			Kind:  termstatus.KindPermission,
			Msg:   "Waiting for approval",
		}, true
	}
	if m.thinking {
		msg := termstatus.SingleLine(m.thinkingMessage)
		if msg == "" || msg == "waiting for model" {
			msg = "Thinking..."
		}
		return termstatus.Status{
			State:    termstatus.StateWorking,
			Progress: m.thinkingProgress,
			Msg:      msg,
		}, true
	}
	if m.turnErr != "" {
		return termstatus.Status{
			State: termstatus.StateError,
			Msg:   m.turnErr,
		}, true
	}
	if m.turnDone {
		return termstatus.Status{State: termstatus.StateDone}, true
	}
	return termstatus.Status{State: termstatus.StateIdle}, true
}

func (m *chatModel) syncTermStatus() {
	if m == nil || m.termStatus == nil {
		return
	}
	if m.sharedChat != nil && !m.deliberateExit && !m.quitAfterTranscript {
		m.termStatus.SetTopic(m.activeRemoteTopicID())
	}
	if st, ok := m.currentTermStatus(); ok {
		m.termStatus.Report(st)
	}
}
