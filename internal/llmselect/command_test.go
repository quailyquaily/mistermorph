package llmselect

import (
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/llmutil"
)

func TestExecuteCommandText_Inspect(t *testing.T) {
	values := llmutil.RuntimeValues{
		Provider: "openai",
		Model:    "gpt-5.2",
		Profiles: map[string]llmutil.ProfileConfig{
			"cheap": {Model: "gpt-4.1-mini"},
		},
		Routes: llmutil.RoutesConfig{
			PurposeRoutes: llmutil.PurposeRoutes{
				MainLoop: llmutil.RoutePolicyConfig{
					Candidates: []llmutil.RouteCandidateConfig{
						{Profile: llmutil.RouteProfileDefault, Weight: 80},
						{Profile: "cheap", Weight: 20},
					},
				},
			},
		},
	}
	store := NewStore()

	currentText, handled, err := ExecuteCommandText(values, store, "/model")
	if err != nil {
		t.Fatalf("ExecuteCommandText(/model) error = %v", err)
	}
	if !handled {
		t.Fatal("expected /model to be handled")
	}
	if !strings.Contains(currentText, "Current LLM selection: auto") {
		t.Fatalf("current text = %q, want auto selection", currentText)
	}
	if !strings.Contains(currentText, "weighted candidates") {
		t.Fatalf("current text = %q, want weighted candidates", currentText)
	}

	if !strings.Contains(currentText, "cheap") {
		t.Fatal(currentText)
	}
	if _, ok, err := ExecuteCommandText(values, store, "/models"); ok || err != nil {
		t.Fatal("obsolete command accepted")
	}
	if _, ok, err := ExecuteCommandText(values, store, "<@U123> /model@bot set cheap"); !ok || err == nil || store.Get().Mode != ModeAuto {
		t.Fatal("unexpected selection change")
	}
}
