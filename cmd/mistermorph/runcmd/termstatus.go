package runcmd

import (
	"strings"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/termstatus"
)

func newRunTermReporter(deps Dependencies) *termstatus.Reporter {
	if deps.newTermReporter != nil {
		return deps.newTermReporter()
	}
	return termstatus.New(termstatus.Options{})
}

func runPlanProgress(runCtx *agent.Context) *int {
	if runCtx == nil || runCtx.Plan == nil || len(runCtx.Plan.Steps) == 0 {
		return nil
	}
	completed := 0
	for _, step := range runCtx.Plan.Steps {
		if step.Status == agent.PlanStatusCompleted {
			completed++
		}
	}
	return termstatus.Progress(completed * 100 / len(runCtx.Plan.Steps))
}

func runToolStatusMsg(call agent.ToolCall) string {
	if name := termstatus.SingleLine(strings.TrimSpace(call.Name)); name != "" {
		return name
	}
	return "Thinking..."
}
