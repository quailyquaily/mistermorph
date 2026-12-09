package llmbench

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/llm"
)

// speedStub answers with text, sending it first as stream events spaced by gap.
type speedStub struct {
	events []llm.StreamEvent
	gap    time.Duration
	text   string
	tokens int
	err    error
}

func (s speedStub) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	if s.err != nil {
		return llm.Result{}, s.err
	}
	for _, event := range s.events {
		time.Sleep(s.gap)
		if req.OnStream != nil {
			if err := req.OnStream(event); err != nil {
				return llm.Result{}, err
			}
		}
	}
	return llm.Result{Text: s.text, Usage: llm.Usage{OutputTokens: s.tokens}}, nil
}

func TestRunSpeedBenchmark(t *testing.T) {
	const gap = 20 * time.Millisecond
	text := []llm.StreamEvent{{Delta: "1\n"}, {Delta: "2\n"}, {Delta: "3\n"}, {Done: true}}
	tests := []struct {
		name       string
		stub       speedStub
		wantOK     bool
		wantFirst  bool
		wantRate   bool
		wantDetail string
	}{
		{name: "streamed with usage", stub: speedStub{events: text, gap: gap, text: "1\n2\n3", tokens: 60}, wantOK: true, wantFirst: true, wantRate: true, wantDetail: "60 output tokens"},
		{name: "reasoning comes first", stub: speedStub{events: []llm.StreamEvent{
			{ReasoningDelta: &llm.ReasoningDelta{Delta: "thinking"}}, {Delta: "1\n"}, {Done: true},
		}, gap: gap, text: "1", tokens: 30}, wantOK: true, wantFirst: true, wantRate: true},
		{name: "usage-only events are not a first token", stub: speedStub{events: []llm.StreamEvent{
			{Usage: &llm.Usage{OutputTokens: 9}}, {Done: true},
		}, gap: gap, text: "1\n2", tokens: 9}, wantOK: true, wantRate: true},
		{name: "one piece is not a stream", stub: speedStub{events: []llm.StreamEvent{{Delta: "1\n2\n3"}}, gap: gap, text: "1\n2\n3", tokens: 12}, wantOK: true, wantRate: true},
		{name: "no token count", stub: speedStub{events: text, gap: gap, text: "1\n2\n3"}, wantOK: true, wantFirst: true, wantDetail: "no token count"},
		{name: "empty reply", stub: speedStub{events: text, gap: gap}},
		{name: "request fails", stub: speedStub{err: errors.New("status 401: nope")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RunSpeedBenchmark(context.Background(), tt.stub, "m")
			if got.ID != BenchmarkSpeed || got.OK != tt.wantOK {
				t.Fatalf("result = %+v, want ok = %v", got, tt.wantOK)
			}
			if !got.OK {
				if got.Error == "" || got.FirstTokenMS != 0 || got.TokensPerSecond != 0 {
					t.Fatalf("failure = %+v, want an error and no measurements", got)
				}
				return
			}
			if (got.FirstTokenMS > 0) != tt.wantFirst || (got.TokensPerSecond > 0) != tt.wantRate {
				t.Fatalf("first token = %dms, rate = %v; want first %v, rate %v", got.FirstTokenMS, got.TokensPerSecond, tt.wantFirst, tt.wantRate)
			}
			if tt.wantFirst && (got.FirstTokenMS < gap.Milliseconds() || got.FirstTokenMS > got.DurationMS) {
				t.Fatalf("first token = %dms of %dms, want at least one gap and within the request", got.FirstTokenMS, got.DurationMS)
			}
			if !strings.Contains(got.Detail, tt.wantDetail) {
				t.Fatalf("detail = %q, want it to contain %q", got.Detail, tt.wantDetail)
			}
		})
	}
}

// The rate is over the whole request: a model whose reasoning is not streamed sends nothing for
// most of it, and its token count still includes that reasoning.
func TestRunSpeedBenchmarkRateIsOverTheWholeRequest(t *testing.T) {
	const gap = 40 * time.Millisecond
	got := RunSpeedBenchmark(context.Background(), speedStub{
		events: []llm.StreamEvent{{Delta: "1\n"}, {Delta: "2\n"}, {Delta: "3\n"}},
		gap:    gap, text: "1\n2\n3", tokens: 100,
	}, "m")
	// Three gaps in all, so at most 100 tokens over 120ms; never the rate of the last two gaps.
	ceiling := 100 / (3 * gap).Seconds()
	if got.TokensPerSecond <= 0 || got.TokensPerSecond > ceiling {
		t.Fatalf("rate = %v tokens/s, want above 0 and at most %v", got.TokensPerSecond, ceiling)
	}
}
