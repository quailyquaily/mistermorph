// Package voiceoutput reads text aloud with the model llm.routes.speech points at.
package voiceoutput

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/llm"
)

// MaxInputRunes is the longest text read in one request: a few sentences. A caller with more
// sends it piece by piece, which is also what lets the first piece be heard early.
const MaxInputRunes = 1200

// MaxAudioBytes is the most audio one request returns (about three minutes of 24 kHz PCM).
const MaxAudioBytes = 8 << 20

// SceneConsole tags the Console's speech requests in usage records.
const SceneConsole = "console.speech"

// Speaker reads text aloud with one route's model, voice and manner.
type Speaker struct {
	Client       llm.SpeechClient
	Voice        string
	Instructions string
}

// Clip is one finished piece of speech.
type Clip struct {
	Audio      []byte
	Format     string
	MIMEType   string
	SampleRate int
}

// New builds the speaker from LLM values, recording usage in usageDBPath (none when empty). It
// returns (nil, nil) when llm.routes.speech is not set.
func New(values llmutil.RuntimeValues, usageDBPath string, logger *slog.Logger) (*Speaker, error) {
	routeValues, err := llmutil.SpeechRouteValues(values)
	if errors.Is(err, llmutil.ErrSpeechRouteUnset) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	client, err := llmutil.SpeechClientFromValues(routeValues)
	if err != nil {
		return nil, err
	}
	meta, _ := llmutil.ResolveSpeechClientMetadata(routeValues)
	return &Speaker{
		Client: llmstats.WrapSpeechClient(client, llmstats.ClientOptions{
			Provider:     meta.Provider,
			APIBase:      meta.Endpoint,
			DefaultModel: meta.Model,
			UsageDBPath:  usageDBPath,
			Logger:       logger,
		}),
		Voice:        strings.TrimSpace(routeValues.SpeechVoice),
		Instructions: strings.TrimSpace(routeValues.SpeechInstructions),
	}, nil
}

// Close releases the speaker's client.
func (s *Speaker) Close() error {
	if s == nil {
		return nil
	}
	if closer, ok := s.Client.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}

// ErrInputTooLong is returned for text over MaxInputRunes.
var ErrInputTooLong = fmt.Errorf("text is over %d characters", MaxInputRunes)

// Speak reads text aloud and returns the whole clip.
func (s *Speaker) Speak(ctx context.Context, text, scene string) (Clip, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Clip{}, fmt.Errorf("text is empty")
	}
	if utf8.RuneCountInString(text) > MaxInputRunes {
		return Clip{}, ErrInputTooLong
	}
	stream, err := s.Client.Speak(ctx, llm.SpeechRequest{Input: text, Voice: s.Voice, Instructions: s.Instructions, Scene: scene})
	if err != nil {
		return Clip{}, err
	}
	defer stream.Audio.Close()
	audio, err := io.ReadAll(io.LimitReader(stream.Audio, MaxAudioBytes+1))
	if err != nil {
		return Clip{}, err
	}
	if len(audio) > MaxAudioBytes {
		return Clip{}, fmt.Errorf("speech is over %d MB", MaxAudioBytes>>20)
	}
	if len(audio) == 0 {
		return Clip{}, fmt.Errorf("the speech model returned no audio")
	}
	return Clip{Audio: finishWAV(audio, stream.Format), Format: stream.Format, MIMEType: stream.MIMEType, SampleRate: stream.SampleRate}, nil
}

// finishWAV writes the real lengths into a streamed WAV's header, which carries 0xFFFFFFFF for
// both while its length is unknown: some players read such a file as endless or refuse it.
func finishWAV(audio []byte, format string) []byte {
	if format != "wav" || len(audio) < 44 || string(audio[0:4]) != "RIFF" || string(audio[8:12]) != "WAVE" {
		return audio
	}
	put := func(at int, v uint32) {
		audio[at], audio[at+1], audio[at+2], audio[at+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
	}
	put(4, uint32(len(audio)-8))
	// The data chunk follows the format chunk; find it rather than assume a 44-byte header.
	for at := 12; at+8 <= len(audio); {
		size := uint32(audio[at+4]) | uint32(audio[at+5])<<8 | uint32(audio[at+6])<<16 | uint32(audio[at+7])<<24
		if string(audio[at:at+4]) == "data" {
			put(at+4, uint32(len(audio)-at-8))
			break
		}
		if size == 0xFFFFFFFF {
			break
		}
		at += 8 + int(size) + int(size&1)
	}
	return audio
}
