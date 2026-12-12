package llmstats

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/llm"
)

// SpeechUsageClient records the usage of text-to-speech requests, each once its audio ended.
type SpeechUsageClient struct {
	Base         llm.SpeechClient
	Usage        *UsageSink
	Provider     string
	APIBase      string
	DefaultModel string
	Logger       *slog.Logger
	now          func() time.Time
}

func WrapSpeechClient(base llm.SpeechClient, opts ClientOptions) llm.SpeechClient {
	if base == nil {
		return nil
	}
	if strings.TrimSpace(opts.UsageDBPath) == "" {
		return base
	}
	return &SpeechUsageClient{
		Base:         base,
		Usage:        NewUsageSink(opts.UsageDBPath, opts.Logger),
		Provider:     normalizeProvider(opts.Provider),
		APIBase:      normalizeAPIBase(opts.APIBase),
		DefaultModel: normalizeModel(opts.DefaultModel),
		Logger:       opts.Logger,
		now:          time.Now,
	}
}

func (c *SpeechUsageClient) Speak(ctx context.Context, req llm.SpeechRequest) (*llm.SpeechStream, error) {
	if c == nil || c.Base == nil {
		return nil, fmt.Errorf("speech usage client is not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	start := c.now()
	stream, err := c.Base.Speak(ctx, req)
	if err != nil || stream == nil {
		return stream, err
	}
	record := func() {
		finished := c.now()
		usage := llm.Usage{}
		if stream.Usage != nil {
			usage = stream.Usage()
		}
		// The request's context may be over by now (the client went away): the row is still written.
		c.Usage.Record(context.WithoutCancel(ctx), requestRecordFromUsage(ctx, requestRecordInput{
			TS:         finished,
			Provider:   c.Provider,
			APIBase:    c.APIBase,
			Model:      firstNonEmpty(strings.TrimSpace(req.Model), strings.TrimSpace(stream.Model), c.DefaultModel),
			Operation:  operationSpeak,
			Scene:      firstNonEmpty(req.Scene, "speech"),
			Usage:      usage,
			DurationMs: durationMillis(0, finished.Sub(start)),
		}))
	}
	out := *stream
	out.Audio = &recordedAudio{ReadCloser: stream.Audio, done: record}
	return &out, nil
}

func (c *SpeechUsageClient) Close() error {
	if c == nil {
		return nil
	}
	var firstErr error
	if c.Usage != nil {
		firstErr = c.Usage.Close()
	}
	if closer, ok := c.Base.(io.Closer); ok {
		if err := closer.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// recordedAudio calls done once, when the audio ended or was closed.
type recordedAudio struct {
	io.ReadCloser
	done func()
	once sync.Once
}

func (a *recordedAudio) Read(p []byte) (int, error) {
	n, err := a.ReadCloser.Read(p)
	if err != nil {
		a.once.Do(a.done)
	}
	return n, err
}

func (a *recordedAudio) Close() error {
	err := a.ReadCloser.Close()
	a.once.Do(a.done)
	return err
}
