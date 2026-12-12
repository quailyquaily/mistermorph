package llmbench

import (
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/llm"
)

type benchSpeech struct {
	bytes int
	got   llm.SpeechRequest
}

func (b *benchSpeech) Speak(_ context.Context, req llm.SpeechRequest) (*llm.SpeechStream, error) {
	b.got = req
	return &llm.SpeechStream{Audio: io.NopCloser(bytes.NewReader(make([]byte, b.bytes))), MIMEType: "audio/wav"}, nil
}

func TestSpeechBenchmark(t *testing.T) {
	client := &benchSpeech{bytes: 48000}
	res := RunSpeechBenchmark(context.Background(), client, nil, "gpt-realtime-test")
	if !res.OK || res.ID != BenchmarkSpeech || !strings.Contains(res.Detail, "audio/wav") {
		t.Fatalf("result = %+v", res)
	}
	if client.got.Input != speechBenchmarkText || client.got.Model != "gpt-realtime-test" {
		t.Fatalf("request = %+v", client.got)
	}
	if res := RunSpeechBenchmark(context.Background(), &benchSpeech{bytes: 44}, nil, ""); res.OK || !strings.Contains(res.Error, "too little") {
		t.Fatalf("a header alone passed: %+v", res)
	}
	if res := RunSpeechBenchmark(context.Background(), nil, errors.New("provider cannot speak"), ""); res.OK || res.Error != "provider cannot speak" {
		t.Fatalf("build error result = %+v", res)
	}
}

func TestSpeechProfilesRunTheSpeechBenchmark(t *testing.T) {
	only := ProfileMetadata{Abilities: []string{"speech"}}
	if ids := BenchmarkIDs(only); !reflect.DeepEqual(ids, []string{BenchmarkSpeech}) {
		t.Fatalf("speech-only benchmarks = %v", ids)
	}
	if NeedsChat(only) || !NeedsSpeech(only) {
		t.Fatalf("speech-only: NeedsChat %v, NeedsSpeech %v", NeedsChat(only), NeedsSpeech(only))
	}
	both := ProfileMetadata{Abilities: []string{"text", "speech"}}
	if ids := BenchmarkIDs(both); ids[len(ids)-1] != BenchmarkSpeech || !NeedsChat(both) {
		t.Fatalf("text and speech benchmarks = %v", ids)
	}
}
