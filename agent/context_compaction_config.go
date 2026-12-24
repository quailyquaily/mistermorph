package agent

import "fmt"

const (
	defaultContextCompactionTriggerRatio = 0.80
	contextCompactionTargetRatio         = 0.60

	// checkpointMaxOutputCap is the most output tokens a checkpoint request asks for, and the output
	// reserve assumed when the context window is unknown. Reasoning counts against it too.
	checkpointMaxOutputCap = 16000
	// checkpointRetryMaxOutput is the cap of the second request, made when the first one did not fit
	// the context window.
	checkpointRetryMaxOutput = 4096
	// checkpointRetainedTokens is the size a checkpoint is expected to take in the context it replaces.
	checkpointRetainedTokens = 4096
)

type ContextCompactionConfig struct {
	Enabled      *bool
	TriggerRatio float64
	// MaxTriggerTokens caps the input size at which a run compacts, for models whose window is so
	// large that TriggerRatio of it is far more context than a conversation should carry. Zero is
	// no cap: the ratio alone decides.
	MaxTriggerTokens int
}

func NewContextCompactionConfig(enabled bool, triggerRatio float64) ContextCompactionConfig {
	return ContextCompactionConfig{
		Enabled:      &enabled,
		TriggerRatio: triggerRatio,
	}
}

// WithMaxTriggerTokens is config with its trigger capped at maxTriggerTokens input tokens
// (context_compaction.max_trigger_tokens); zero is no cap.
func (config ContextCompactionConfig) WithMaxTriggerTokens(maxTriggerTokens int) ContextCompactionConfig {
	config.MaxTriggerTokens = maxTriggerTokens
	return config
}

func (config ContextCompactionConfig) Validate() error {
	usesDefaultTriggerRatio := config.TriggerRatio == 0 && config.Enabled == nil
	if !usesDefaultTriggerRatio && (config.TriggerRatio <= 0 || config.TriggerRatio >= 1) {
		return fmt.Errorf("context compaction trigger ratio must be greater than 0 and less than 1")
	}
	if config.MaxTriggerTokens < 0 {
		return fmt.Errorf("context compaction max trigger tokens must not be negative")
	}
	return nil
}

type resolvedContextCompactionConfig struct {
	Enabled          bool
	TriggerRatio     float64
	MaxTriggerTokens int
}

func resolveContextCompactionConfig(config ContextCompactionConfig, disabledForRun bool) resolvedContextCompactionConfig {
	enabled := true
	if config.Enabled != nil {
		enabled = *config.Enabled
	}
	ratio := config.TriggerRatio
	if ratio <= 0 || ratio >= 1 {
		ratio = defaultContextCompactionTriggerRatio
	}
	return resolvedContextCompactionConfig{
		Enabled:          enabled && !disabledForRun,
		TriggerRatio:     ratio,
		MaxTriggerTokens: max(config.MaxTriggerTokens, 0),
	}
}

func contextInputLimits(contextWindowTokens int64, config resolvedContextCompactionConfig, requestMaxTokens int) (inputLimit int, trigger int, outputReserve int) {
	if contextWindowTokens <= 0 || contextWindowTokens > int64(^uint(0)>>1) {
		return 0, 0, 0
	}
	window := int(contextWindowTokens)
	outputReserve = requestMaxTokens
	if outputReserve <= 0 {
		outputReserve = defaultContextOutputReserve(window)
	}
	if outputReserve >= window {
		return 0, 0, outputReserve
	}
	inputLimit = window - outputReserve
	trigger = int(float64(inputLimit) * config.TriggerRatio)
	if config.MaxTriggerTokens > 0 && config.MaxTriggerTokens < trigger {
		trigger = config.MaxTriggerTokens
	}
	if trigger < 1 {
		trigger = 1
	}
	return inputLimit, trigger, outputReserve
}

// contextCompactionTargetLimit is the input limit a compaction's release target is scaled from:
// inputLimit, or, when MaxTriggerTokens caps the trigger below the ratio's, the limit that cap
// would be the ratio of. Scaled from the whole window, the target of a capped trigger would be
// above the trigger itself, and each compaction would fold a single block.
func contextCompactionTargetLimit(inputLimit int, trigger int, config resolvedContextCompactionConfig) int {
	if inputLimit <= 0 || config.TriggerRatio <= 0 || config.MaxTriggerTokens <= 0 {
		return inputLimit
	}
	if trigger >= int(float64(inputLimit)*config.TriggerRatio) {
		return inputLimit
	}
	return min(inputLimit, int(float64(trigger)/config.TriggerRatio))
}

// ContextCompactionTriggerTokens is the input size, in tokens, at which a streamed run of model
// compacts its context: the configured ratio of the window less the output the run reserves, which
// is its default max output tokens or, for a model without one, the default output reserve, and no
// more than the configured cap (MaxTriggerTokens). A run that sets its own max output tokens
// reserves that instead, so its trigger differs. It returns 0 when compaction is off or the window
// is unknown.
func ContextCompactionTriggerTokens(contextWindowTokens int64, model string, config ContextCompactionConfig) int64 {
	resolved := resolveContextCompactionConfig(config, false)
	if !resolved.Enabled {
		return 0
	}
	inputLimit, trigger, _ := contextInputLimits(contextWindowTokens, resolved, mainMaxOutputTokens(model, true))
	if inputLimit <= 0 {
		return 0
	}
	return int64(trigger)
}

func defaultContextOutputReserve(contextWindowTokens int) int {
	if contextWindowTokens <= 0 {
		return 0
	}
	reserve := contextWindowTokens / 10
	if reserve < 4096 {
		reserve = 4096
	}
	if reserve > 32768 {
		reserve = 32768
	}
	half := contextWindowTokens / 2
	if reserve > half {
		reserve = half
	}
	return reserve
}

// checkpointMaxOutputTokens is the output cap of a checkpoint request.
func checkpointMaxOutputTokens(outputReserve int) int {
	if outputReserve <= 0 {
		return 0
	}
	return min(checkpointMaxOutputCap, outputReserve)
}

// checkpointRetainedEstimate is how many tokens the checkpoint is expected to add back to the
// context. It is not the request's output cap, which leaves room for reasoning and long checkpoints.
func checkpointRetainedEstimate(outputReserve int) int {
	if outputReserve <= 0 {
		return 0
	}
	return min(checkpointRetainedTokens, outputReserve)
}
