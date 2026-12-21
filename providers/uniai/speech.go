package uniai

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/quailyquaily/mistermorph/llm"
	uniaiapi "github.com/quailyquaily/uniai"
)

// Speak starts reading req.Input aloud and returns once the first audio arrived. The request
// timeout covers the whole clip: it ends when the audio is read to its end or closed.
func (c *Client) Speak(ctx context.Context, req llm.SpeechRequest) (*llm.SpeechStream, error) {
	if strings.TrimSpace(req.Input) == "" {
		return nil, fmt.Errorf("uniai: speech input is empty")
	}
	cancel := context.CancelFunc(func() {})
	if c.requestTimeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, c.requestTimeout)
	}
	res, err := c.client.Speech(ctx, buildSpeechOptions(req, c.provider, c.model)...)
	if err = c.redactError(err); err != nil {
		cancel()
		return nil, err
	}
	if res == nil || res.Audio == nil {
		cancel()
		return nil, fmt.Errorf("uniai: empty speech response")
	}
	return &llm.SpeechStream{
		Audio:      &speechAudio{ReadCloser: res.Audio, cancel: cancel},
		Format:     res.Format,
		MIMEType:   res.MIMEType,
		SampleRate: res.SampleRate,
		Model:      firstNonEmpty(res.Model, req.Model, c.model),
		Usage: func() llm.Usage {
			usage := res.Usage()
			if usage == nil {
				return llm.Usage{}
			}
			out := toLLMAudioUsage(usage)
			if usage.OutputAudioTokens > 0 {
				if out.Cache.Details == nil {
					out.Cache.Details = map[string]int{}
				}
				out.Cache.Details["output_audio_tokens"] = usage.OutputAudioTokens
			}
			out.Cost = toLLMUsageCost(usage.Cost)
			return out
		},
	}, nil
}

func buildSpeechOptions(req llm.SpeechRequest, defaultProvider, defaultModel string) []uniaiapi.SpeechOption {
	opts := []uniaiapi.SpeechOption{
		uniaiapi.WithSpeechModel(firstNonEmpty(req.Model, defaultModel)),
		uniaiapi.WithSpeechInput(req.Input),
	}
	if provider := firstNonEmpty(req.Provider, defaultProvider); provider != "" {
		opts = append(opts, uniaiapi.WithSpeechProvider(provider))
	}
	if voice := strings.TrimSpace(req.Voice); voice != "" {
		opts = append(opts, uniaiapi.WithSpeechVoice(voice))
	}
	if instructions := strings.TrimSpace(req.Instructions); instructions != "" {
		opts = append(opts, uniaiapi.WithSpeechInstructions(instructions))
	}
	if format := strings.TrimSpace(req.Format); format != "" {
		opts = append(opts, uniaiapi.WithSpeechFormat(format))
	}
	if req.Speed > 0 {
		opts = append(opts, uniaiapi.WithSpeechSpeed(req.Speed))
	}
	return opts
}

// speechAudio ends the request's timeout with the audio.
type speechAudio struct {
	io.ReadCloser
	cancel context.CancelFunc
	once   sync.Once
}

func (a *speechAudio) Read(p []byte) (int, error) {
	n, err := a.ReadCloser.Read(p)
	if err != nil {
		a.once.Do(a.cancel)
	}
	return n, err
}

func (a *speechAudio) Close() error {
	err := a.ReadCloser.Close()
	a.once.Do(a.cancel)
	return err
}
