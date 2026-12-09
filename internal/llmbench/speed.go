package llmbench

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/llm"
)

// speedBenchmarkLines is how far the speed benchmark asks the model to count: a reply of a few
// hundred tokens, long enough for a rate and the same for every model.
const speedBenchmarkLines = 200

// RunSpeedBenchmark asks for a reply of a known length, streamed, and measures how long the
// first piece takes to arrive and how many tokens a second the request produced.
//
// The first piece is the first streamed text, reasoning or tool call delta. A provider that
// keeps a model's reasoning to itself (Meta's Muse models) sends nothing while the model
// reasons, so there the first token is the first one of the answer. A reply that does not
// arrive in pieces (a provider that does not stream) has no first-token time.
//
// The rate is the provider's output token count over the whole request. That count includes
// reasoning tokens, and no provider says when unseen reasoning began, so the time must include
// it too: counted from the first piece, a model that reasons out of sight for two seconds and
// then sends its answer at once would show thousands of tokens a second. Without a token count
// from the provider there is no rate: none is guessed.
func RunSpeedBenchmark(ctx context.Context, client llm.Client, model string) BenchmarkResult {
	const id = BenchmarkSpeed
	start := time.Now()
	var firstPiece time.Time
	pieces := 0
	result, err := client.Chat(ctx, llm.Request{
		Model: strings.TrimSpace(model),
		Scene: "console.settings_test.speed",
		Messages: []llm.Message{
			{Role: "system", Content: "You follow the instruction exactly and write nothing else."},
			{Role: "user", Content: fmt.Sprintf("Count from 1 to %d. Write one number per line.", speedBenchmarkLines)},
		},
		Parameters: map[string]any{
			"max_tokens": 4096,
		},
		OnStream: func(event llm.StreamEvent) error {
			if !streamEventHasContent(event) {
				return nil
			}
			if pieces == 0 {
				firstPiece = time.Now()
			}
			pieces++
			return nil
		},
	})
	end := time.Now()
	durationMS := end.Sub(start).Milliseconds()
	if err != nil {
		return BenchmarkResult{ID: id, DurationMS: durationMS, Error: strings.TrimSpace(err.Error()), RawResponse: RawResponseFromError(err)}
	}
	if strings.TrimSpace(result.Text) == "" {
		return BenchmarkResult{ID: id, DurationMS: durationMS, Error: "received an empty text reply", RawResponse: RawResponse(result)}
	}

	out := BenchmarkResult{ID: id, OK: true, DurationMS: durationMS, RawResponse: RawResponse(result), OutputTokens: result.Usage.OutputTokens}
	// A reply that came as one piece was not streamed to us: its arrival says nothing about when
	// the model started writing.
	if pieces > 1 {
		out.FirstTokenMS = max(firstPiece.Sub(start).Milliseconds(), 1)
	}
	if whole := end.Sub(start); out.OutputTokens > 0 && whole > 0 {
		out.TokensPerSecond = math.Round(float64(out.OutputTokens)/whole.Seconds()*10) / 10
	}
	out.Detail = speedDetail(out)
	return out
}

func streamEventHasContent(event llm.StreamEvent) bool {
	if event.Delta != "" {
		return true
	}
	if event.ReasoningDelta != nil && event.ReasoningDelta.Delta != "" {
		return true
	}
	return event.ToolCallDelta != nil
}

func speedDetail(result BenchmarkResult) string {
	var parts []string
	if result.TokensPerSecond > 0 {
		parts = append(parts, fmt.Sprintf("%.1f tokens/s", result.TokensPerSecond))
	}
	if result.FirstTokenMS > 0 {
		parts = append(parts, fmt.Sprintf("first token %.2fs", float64(result.FirstTokenMS)/1000))
	}
	if result.OutputTokens > 0 {
		parts = append(parts, fmt.Sprintf("%d output tokens", result.OutputTokens))
	} else {
		parts = append(parts, "the provider reported no token count")
	}
	return strings.Join(parts, ", ")
}
