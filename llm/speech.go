package llm

import (
	"context"
	"io"
)

// SpeechRequest is text to read aloud.
type SpeechRequest struct {
	Provider string
	Model    string
	// Input is the text to read.
	Input string
	// Voice is the provider's voice name; empty uses its default.
	Voice string
	// Instructions say how to speak (tone, pace, accent).
	Instructions string
	// Format is the audio format ("wav", "pcm"); empty uses the provider's default.
	Format string
	// Speed is the speaking rate; zero uses the provider's default.
	Speed float64
	// Scene tags the request in usage records (e.g. "console.speech").
	Scene string
}

// SpeechStream is a synthesis in progress. Read Audio to the end, or close it: the provider's
// session stays open until then.
type SpeechStream struct {
	// Audio is the synthesized audio, streamed as the provider produces it.
	Audio      io.ReadCloser
	Format     string
	MIMEType   string
	SampleRate int
	Model      string
	// Usage is what the provider reported; it is known only once Audio ended.
	Usage func() Usage
}

type SpeechClient interface {
	Speak(ctx context.Context, req SpeechRequest) (*SpeechStream, error)
}
