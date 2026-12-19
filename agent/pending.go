package agent

import "strings"

// PendingOutput is returned as Final.Output when the run is paused awaiting an external approval.
// It is intentionally small and safe to serialize (no raw tool params or secrets).
type PendingOutput struct {
	Status            string `json:"status"`
	ApprovalRequestID string `json:"approval_request_id"`
	Message           string `json:"message"`
}

// PendingApprovalTool is the exact tool invocation bound to an approval.
type PendingApprovalTool struct {
	Name   string
	Params map[string]any
	// Display is what the tool says an approval card lists instead of Params (nil when it says
	// nothing): Params may hold a secret the card must not show.
	Display map[string]any
	// InputUpdatedBy lists the plugins whose PreToolUse hooks updated Params before approval.
	InputUpdatedBy []string
}

// PendingApprovalToolFromResumeState exposes only the pending tool invocation,
// keeping the rest of the private resume format inside the agent package.
func PendingApprovalToolFromResumeState(data []byte) (PendingApprovalTool, bool) {
	state, err := unmarshalResumeState(data)
	if err != nil {
		return PendingApprovalTool{}, false
	}
	name := strings.TrimSpace(state.PendingTool.ToolCall.Name)
	if name == "" {
		return PendingApprovalTool{}, false
	}
	return PendingApprovalTool{
		Name:           name,
		Params:         state.PendingTool.ToolCall.Params,
		Display:        state.PendingTool.Display,
		InputUpdatedBy: append([]string(nil), state.PendingTool.InputUpdatedBy...),
	}, true
}

// isPending tells whether a run paused for an approval (it goes on when resumed).
func isPending(final *Final) bool {
	if final == nil {
		return false
	}
	switch final.Output.(type) {
	case PendingOutput, *PendingOutput:
		return true
	}
	return false
}
