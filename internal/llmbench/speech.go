package llmbench

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/llm"
)

// speechBenchmarkText is what the speech benchmark has read aloud.
const speechBenchmarkText = "The quick brown fox jumps over the lazy dog."

// speechBenchmarkMinBytes is the least audio that counts as the sentence spoken: a quarter of a
// second of the smallest format a provider sends (8 kHz, one byte a sample).
const speechBenchmarkMinBytes = 2000

// RunSpeechBenchmark checks that the client reads text aloud: it has a short sentence spoken and
// looks for audio. buildErr is why the client could not be made (a provider without speech, say);
// the benchmark then fails with it.
func RunSpeechBenchmark(ctx context.Context, client llm.SpeechClient, buildErr error, model string) BenchmarkResult {
	const id = BenchmarkSpeech
	if buildErr != nil {
		return BenchmarkResult{ID: id, Error: strings.TrimSpace(buildErr.Error())}
	}
	if client == nil {
		return BenchmarkResult{ID: id, Error: "no speech client"}
	}
	start := time.Now()
	stream, err := client.Speak(ctx, llm.SpeechRequest{
		Model: strings.TrimSpace(model),
		Input: speechBenchmarkText,
		Scene: "console.settings_test.speech",
	})
	if err != nil {
		return BenchmarkResult{ID: id, DurationMS: time.Since(start).Milliseconds(), Error: strings.TrimSpace(err.Error()), RawResponse: RawResponseFromError(err)}
	}
	n, err := io.Copy(io.Discard, io.LimitReader(stream.Audio, 16<<20))
	_ = stream.Audio.Close()
	durationMS := time.Since(start).Milliseconds()
	if err != nil {
		return BenchmarkResult{ID: id, DurationMS: durationMS, Error: strings.TrimSpace(err.Error()), RawResponse: RawResponseFromError(err)}
	}
	if n < speechBenchmarkMinBytes {
		return BenchmarkResult{ID: id, DurationMS: durationMS, Error: fmt.Sprintf("the model returned %d bytes of audio, too little to be the sentence", n)}
	}
	detail := fmt.Sprintf("%d KB of %s", (n+512)/1024, firstNonEmptyString(stream.MIMEType, stream.Format, "audio"))
	return BenchmarkResult{ID: id, OK: true, DurationMS: durationMS, Detail: detail}
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
