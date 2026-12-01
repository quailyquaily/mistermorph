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
}

func NewContextCompactionConfig(enabled bool, triggerRatio float64) ContextCompactionConfig {
	return ContextCompactionConfig{
		Enabled:      &enabled,
		TriggerRatio: triggerRatio,
	}
}

func (config ContextCompactionConfig) Validate() error {
	usesDefaultTriggerRatio := config.TriggerRatio == 0 && config.Enabled == nil
	if !usesDefaultTriggerRatio && (config.TriggerRatio <= 0 || config.TriggerRatio >= 1) {
		return fmt.Errorf("context compaction trigger ratio must be greater than 0 and less than 1")
	}
	return nil
}

type resolvedContextCompactionConfig struct {
	Enabled      bool
	TriggerRatio float64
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
		Enabled:      enabled && !disabledForRun,
		TriggerRatio: ratio,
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
	if trigger < 1 {
		trigger = 1
	}
	return inputLimit, trigger, outputReserve
}

// ContextCompactionTriggerTokens is the input size, in tokens, at which a streamed run of model
// compacts its context: the configured ratio of the window less the output the run reserves, which
// is its default max output tokens or, for a model without one, the default output reserve. A run
// that sets its own max output tokens reserves that instead, so its trigger differs. It returns 0
// when compaction is off or the window is unknown.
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
