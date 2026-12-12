package llmutil

import (
	"errors"
	"strings"
	"testing"
)

const speechTestConfig = `
llm:
  provider: anthropic
  api_key: chat-key
  model: claude-sonnet-5-5
  speech:
    request_timeout: 45s
    voice: marin
    instructions: Speak calmly.
  profiles:
    voice:
      abilities: ["speech"]
      inference_provider: openai
      api_key: openai-key
      model: gpt-realtime-2.1-mini
    mute:
      inference_provider: openai
      api_key: openai-key
      model: gpt-realtime-2.1-mini
    claude:
      abilities: ["speech"]
      provider: anthropic
      api_key: chat-key
      model: claude-sonnet-5-5
`

func TestSpeechRouteValuesUsesTheRoutedProfile(t *testing.T) {
	values := transcriptionTestValues(t, speechTestConfig+"  routes:\n    speech: voice\n")
	routeValues, err := SpeechRouteValues(values)
	if err != nil {
		t.Fatalf("SpeechRouteValues() error = %v", err)
	}
	if routeValues.Model != "gpt-realtime-2.1-mini" || routeValues.APIKey != "openai-key" {
		t.Fatalf("route values = %#v, want the voice profile", routeValues)
	}
	if routeValues.SpeechTimeoutRaw != "45s" || routeValues.SpeechVoice != "marin" || routeValues.SpeechInstructions != "Speak calmly." {
		t.Fatalf("shared speech settings = %q %q %q", routeValues.SpeechTimeoutRaw, routeValues.SpeechVoice, routeValues.SpeechInstructions)
	}
	meta, err := ResolveSpeechClientMetadata(routeValues)
	if err != nil || meta.Provider != "openai" || meta.Model != "gpt-realtime-2.1-mini" {
		t.Fatalf("metadata = %#v, %v", meta, err)
	}
	if _, err := SpeechClientFromValues(routeValues); err != nil {
		t.Fatalf("SpeechClientFromValues() error = %v", err)
	}
}

func TestSpeechRouteValuesRefusals(t *testing.T) {
	cases := []struct {
		name   string
		routes string
		want   string
		unset  bool
	}{
		{name: "unset", routes: "", unset: true},
		{name: "profile without the ability", routes: "  routes:\n    speech: mute\n", want: "does not have the speech ability"},
		{name: "unknown profile", routes: "  routes:\n    speech: nobody\n", want: "nobody"},
		{name: "fallbacks", routes: "  routes:\n    speech:\n      profile: voice\n      fallback_profiles: [mute]\n", want: "takes one profile"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := SpeechRouteValues(transcriptionTestValues(t, speechTestConfig+tc.routes))
			if tc.unset {
				if !errors.Is(err, ErrSpeechRouteUnset) {
					t.Fatalf("error = %v, want ErrSpeechRouteUnset", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one naming %q", err, tc.want)
			}
		})
	}
}

func TestSpeechNeedsAProviderThatSpeaks(t *testing.T) {
	values := transcriptionTestValues(t, speechTestConfig+"  routes:\n    speech: claude\n")
	routeValues, err := SpeechRouteValues(values)
	if err != nil {
		t.Fatalf("SpeechRouteValues() error = %v", err)
	}
	if _, err := ResolveSpeechClientMetadata(routeValues); err == nil || !strings.Contains(err.Error(), "does not support speech") {
		t.Fatalf("error = %v, want unsupported provider", err)
	}
}

func TestNormalizeAbilitiesTakesSpeech(t *testing.T) {
	got, err := NormalizeAbilities([]string{"Speech", "text"})
	if err != nil || !HasAbility(got, AbilitySpeech) || !HasAbility(got, AbilityText) {
		t.Fatalf("NormalizeAbilities() = %v, %v", got, err)
	}
}
