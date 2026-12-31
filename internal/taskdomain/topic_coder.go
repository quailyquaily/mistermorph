package taskdomain

import (
	"fmt"
	"strings"
)

const (
	TopicCoderCodex   = "codex"
	TopicCoderClaude  = "claude"
	TopicCoderAgy     = "agy"
	TopicCoderGrok    = "grok"
	TopicCoderCopilot = "copilot"
	TopicCoderMuse    = "muse"
)

// TopicCoder binds a topic directly to a local coding CLI session so turns go straight
// through codersessions without outer agent.Engine LLM turns.
type TopicCoder struct {
	Backend         string `json:"backend"`
	WorkspaceDir    string `json:"workspace_dir,omitempty"`
	SessionID       string `json:"session_id,omitempty"`
	BypassApprovals bool   `json:"bypass_approvals,omitempty"`
	// RoleGiven says the topic was started with a role chosen for it (work_thread's role): that
	// role's prompt goes ahead of every task the CLI is given. A coder topic whose avatar only
	// took the set's first role, nobody having chosen one, sends its tasks as they are.
	RoleGiven bool `json:"role_given,omitempty"`
}

func ValidTopicCoderBackend(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case TopicCoderCodex:
		return TopicCoderCodex, true
	case TopicCoderClaude:
		return TopicCoderClaude, true
	case TopicCoderAgy:
		return TopicCoderAgy, true
	case TopicCoderGrok:
		return TopicCoderGrok, true
	case TopicCoderCopilot:
		return TopicCoderCopilot, true
	case TopicCoderMuse:
		return TopicCoderMuse, true
	default:
		return "", false
	}
}

func NormalizeTopicCoder(in *TopicCoder) (*TopicCoder, error) {
	if in == nil {
		return nil, nil
	}
	backend, ok := ValidTopicCoderBackend(in.Backend)
	if !ok {
		return nil, fmt.Errorf("unsupported coder backend %q", strings.TrimSpace(in.Backend))
	}
	return &TopicCoder{
		Backend:         backend,
		WorkspaceDir:    strings.TrimSpace(in.WorkspaceDir),
		SessionID:       strings.TrimSpace(in.SessionID),
		BypassApprovals: in.BypassApprovals,
		RoleGiven:       in.RoleGiven,
	}, nil
}

func CloneTopicCoder(in *TopicCoder) *TopicCoder {
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}
