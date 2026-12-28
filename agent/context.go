package agent

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/llm"
)

type Metrics struct {
	LLMRounds    int
	InputTokens  int
	OutputTokens int
	TotalTokens  int
	TotalCost    float64
	TotalCostUSD float64
	StartTime    time.Time
	ElapsedMs    int64
	ToolCalls    int
	ParseRetries int
}

type Context struct {
	RunID          string
	Task           string
	Steps          []Step
	MaxSteps       int
	Plan           *Plan
	Metrics        *Metrics
	RawFinalAnswer json.RawMessage
	// FoundTools are the hidden tools the run found or used through tool search, most recent first.
	FoundTools []string
	// Insights are the messages the run sent the user before its final answer, in order.
	Insights []string
}

func NewContext(task string, maxSteps int) *Context {
	return &Context{
		Task:     task,
		Steps:    []Step{},
		MaxSteps: maxSteps,
		Metrics:  &Metrics{StartTime: time.Now()},
	}
}

func (c *Context) RecordStep(step Step) {
	c.Steps = append(c.Steps, step)
	c.Metrics.ToolCalls++
}

func (c *Context) AddUsage(usage llm.Usage, dur time.Duration) {
	c.Metrics.LLMRounds++
	inTokens := max(0, usage.InputTokens)
	outTokens := max(0, usage.OutputTokens)
	c.Metrics.InputTokens += inTokens
	c.Metrics.OutputTokens += outTokens
	totalTokens := usage.TotalTokens
	if totalTokens <= 0 {
		totalTokens = inTokens + outTokens
	}
	c.Metrics.TotalTokens += totalTokens
	if usage.Cost != nil {
		c.Metrics.TotalCost += usage.Cost.Total
		cur := strings.ToUpper(strings.TrimSpace(usage.Cost.Currency))
		if (cur == "" || cur == "USD") && usage.Cost.Total > 0 {
			c.Metrics.TotalCostUSD += usage.Cost.Total
		}
	}
	c.Metrics.ElapsedMs = time.Since(c.Metrics.StartTime).Milliseconds()
	_ = dur
}
