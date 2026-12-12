package voiceoutput

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/llm"
)

type fakeSpeech struct {
	audio []byte
	got   llm.SpeechRequest
}

func (f *fakeSpeech) Speak(_ context.Context, req llm.SpeechRequest) (*llm.SpeechStream, error) {
	f.got = req
	return &llm.SpeechStream{Audio: io.NopCloser(bytes.NewReader(f.audio)), Format: "wav", MIMEType: "audio/wav", SampleRate: 24000}, nil
}

// streamedWAV is a WAV whose header does not know its length yet, as a streamed one is sent.
func streamedWAV(samples int) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(0xFFFFFFFF))
	b.WriteString("WAVEfmt ")
	_ = binary.Write(&b, binary.LittleEndian, uint32(16))
	_ = binary.Write(&b, binary.LittleEndian, []uint16{1, 1})
	_ = binary.Write(&b, binary.LittleEndian, []uint32{24000, 48000})
	_ = binary.Write(&b, binary.LittleEndian, []uint16{2, 16})
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(0xFFFFFFFF))
	b.Write(make([]byte, samples*2))
	return b.Bytes()
}

func TestSpeakReturnsAClipWithItsRealLengths(t *testing.T) {
	client := &fakeSpeech{audio: streamedWAV(100)}
	speaker := &Speaker{Client: client, Voice: "marin", Instructions: "Speak calmly."}
	clip, err := speaker.Speak(context.Background(), "  Hello there.  ", SceneConsole)
	if err != nil {
		t.Fatalf("Speak() error = %v", err)
	}
	if client.got.Input != "Hello there." || client.got.Voice != "marin" || client.got.Instructions != "Speak calmly." || client.got.Scene != SceneConsole {
		t.Fatalf("request = %#v", client.got)
	}
	if clip.MIMEType != "audio/wav" || clip.SampleRate != 24000 {
		t.Fatalf("clip = %q %d", clip.MIMEType, clip.SampleRate)
	}
	if riff := binary.LittleEndian.Uint32(clip.Audio[4:8]); riff != uint32(len(clip.Audio)-8) {
		t.Fatalf("RIFF length = %d, want %d", riff, len(clip.Audio)-8)
	}
	if data := binary.LittleEndian.Uint32(clip.Audio[40:44]); data != 200 {
		t.Fatalf("data length = %d, want 200", data)
	}
}

func TestSpeakRefusals(t *testing.T) {
	speaker := &Speaker{Client: &fakeSpeech{}}
	if _, err := speaker.Speak(context.Background(), "   ", SceneConsole); err == nil {
		t.Fatal("empty text was read")
	}
	if _, err := speaker.Speak(context.Background(), strings.Repeat("字", MaxInputRunes+1), SceneConsole); !errors.Is(err, ErrInputTooLong) {
		t.Fatalf("error = %v, want ErrInputTooLong", err)
	}
	if _, err := speaker.Speak(context.Background(), "Hello.", SceneConsole); err == nil || !strings.Contains(err.Error(), "no audio") {
		t.Fatalf("error = %v, want no audio", err)
	}
}

func TestFinishWAVLeavesOtherAudioAlone(t *testing.T) {
	pcm := []byte("RIFFnot a wave file at all, only bytes that start alike....")
	if got := finishWAV(append([]byte(nil), pcm...), "pcm"); !bytes.Equal(got, pcm) {
		t.Fatal("pcm was changed")
	}
	if got := finishWAV(append([]byte(nil), pcm...), "wav"); !bytes.Equal(got, pcm) {
		t.Fatal("a file that is not WAVE was changed")
	}
}
