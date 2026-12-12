package llmstats

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/llm"
)

type stubSpeechClient struct{}

func (stubSpeechClient) Speak(context.Context, llm.SpeechRequest) (*llm.SpeechStream, error) {
	return &llm.SpeechStream{
		Audio: io.NopCloser(strings.NewReader("audio")),
		Model: "gpt-realtime-test",
		Usage: func() llm.Usage { return llm.Usage{InputTokens: 12, OutputTokens: 30, TotalTokens: 42} },
	}, nil
}

func TestSpeechUsageClientRecordsOnceTheAudioEnded(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "usage.db")
	client := WrapSpeechClient(stubSpeechClient{}, ClientOptions{
		Provider:     "openai",
		APIBase:      "https://api.openai.com",
		DefaultModel: "gpt-realtime-test",
		UsageDBPath:  path,
	})
	defer func() { _ = client.(io.Closer).Close() }()

	stream, err := client.Speak(context.Background(), llm.SpeechRequest{Input: "hello", Scene: "console.speech"})
	if err != nil {
		t.Fatalf("Speak() error = %v", err)
	}
	if _, err := io.ReadAll(stream.Audio); err != nil {
		t.Fatalf("read audio: %v", err)
	}
	// Closing after the end must not write a second row.
	_ = stream.Audio.Close()

	rec := readTestRecords(t, path, 1)[0]
	if rec.Operation != operationSpeak || rec.Scene != "console.speech" || rec.Model != "gpt-realtime-test" {
		t.Fatalf("record = %+v", rec)
	}
	if rec.TotalTokens != 42 || rec.OutputTokens != 30 {
		t.Fatalf("record usage = %+v", rec)
	}
}

func TestSpeechUsageClientRecordsAClosedClip(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "usage.db")
	client := WrapSpeechClient(stubSpeechClient{}, ClientOptions{Provider: "openai", UsageDBPath: path})
	defer func() { _ = client.(io.Closer).Close() }()

	stream, err := client.Speak(context.Background(), llm.SpeechRequest{Input: "hello"})
	if err != nil {
		t.Fatalf("Speak() error = %v", err)
	}
	_ = stream.Audio.Close()
	if rec := readTestRecords(t, path, 1)[0]; rec.Scene != "speech" {
		t.Fatalf("record = %+v", rec)
	}
}
