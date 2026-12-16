package taskdomain

import (
	"fmt"
	"strings"
)

const (
	TopicCoderCodex  = "codex"
	TopicCoderClaude = "claude"
	TopicCoderAgy    = "agy"
	TopicCoderGrok   = "grok"
)

// TopicCoder binds a topic directly to a local coding CLI session so turns go straight
// through codersessions without outer agent.Engine LLM turns.
type TopicCoder struct {
	Backend         string `json:"backend"`
	WorkspaceDir    string `json:"workspace_dir,omitempty"`
	SessionID       string `json:"session_id,omitempty"`
	BypassApprovals bool   `json:"bypass_approvals,omitempty"`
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
	}, nil
}

func CloneTopicCoder(in *TopicCoder) *TopicCoder {
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}
