package agent

const (
	DefaultMaxSteps            = 1024
	DefaultParseRetries        = 16
	DefaultToolRepeatLimit     = 256
	DefaultAgentMaxConcurrency = 4
)

// NormalizeAgentMaxConcurrency returns the per-task worker concurrency limit: n when at least 1,
// otherwise DefaultAgentMaxConcurrency.
func NormalizeAgentMaxConcurrency(n int) int {
	if n < 1 {
		return DefaultAgentMaxConcurrency
	}
	return n
}

// Limits groups loop-control knobs so upper layers can pass agent limits
// as a single value instead of repeating individual fields.
type Limits struct {
	MaxSteps          int
	ParseRetries      int
	MaxTokenBudget    int
	ToolRepeatLimit   int
	ContextCompaction ContextCompactionConfig
}

func (l Limits) ToConfig() Config {
	return Config{
		MaxSteps:          l.MaxSteps,
		ParseRetries:      l.ParseRetries,
		MaxTokenBudget:    l.MaxTokenBudget,
		ToolRepeatLimit:   l.ToolRepeatLimit,
		ContextCompaction: l.ContextCompaction,
	}
}

// NormalizeForRuntime applies channel/runtime defaults that historically
// treated <=0 values as unset for retries/repeat limits.
func (l Limits) NormalizeForRuntime() Limits {
	if l.MaxSteps <= 0 {
		l.MaxSteps = DefaultMaxSteps
	}
	if l.ParseRetries <= 0 {
		l.ParseRetries = DefaultParseRetries
	}
	if l.ToolRepeatLimit <= 0 {
		l.ToolRepeatLimit = DefaultToolRepeatLimit
	}
	if l.MaxTokenBudget < 0 {
		l.MaxTokenBudget = 0
	}
	return l
}
