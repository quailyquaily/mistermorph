package consolecmd

import (
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/llmutil"
)

// Console serve started with only MISTER_MORPH_* environment variables and no config file: the
// environment alone decides the default model's supports_image_parts on the main route.
func TestConsoleRuntimeSupportsImagePartsFromEnvironment(t *testing.T) {
	for _, tc := range []struct {
		name    string
		setEnv  bool
		env     string
		want    string
		wantErr bool
	}{
		{name: "unset", want: "nil"},
		{name: "empty", setEnv: true, env: "", want: "nil"},
		{name: "true", setEnv: true, env: "true", want: "true"},
		{name: "false", setEnv: true, env: "false", want: "false"},
		{name: "upper case", setEnv: true, env: "TRUE", want: "true"},
		{name: "invalid", setEnv: true, env: "maybe", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("MISTER_MORPH_WORKSPACE_DIR", t.TempDir())
			t.Setenv("MISTER_MORPH_FILE_STATE_DIR", t.TempDir())
			t.Setenv("MISTER_MORPH_LLM_PROVIDER", "openai")
			t.Setenv("MISTER_MORPH_LLM_API_KEY", "test-key")
			// A gateway alias: the model name says nothing about images.
			t.Setenv("MISTER_MORPH_LLM_MODEL", "sol-default")
			t.Setenv("MISTER_MORPH_LLM_REASONING_EFFORT", "high")
			if tc.setEnv {
				t.Setenv("MISTER_MORPH_LLM_SUPPORTS_IMAGE_PARTS", tc.env)
			}

			reader, err := loadConsoleRuntimeConfig("", nil)
			if err != nil {
				t.Fatalf("loadConsoleRuntimeConfig() error = %v", err)
			}
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			snapshot, err := buildConsoleLocalRuntimeConfigSnapshot(logger, nil, reader)
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "llm.supports_image_parts") {
					t.Fatalf("buildConsoleLocalRuntimeConfigSnapshot() error = %v, want llm.supports_image_parts error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("buildConsoleLocalRuntimeConfigSnapshot() error = %v", err)
			}
			route, err := snapshot.commonDeps.ResolveLLMRoute(llmutil.RoutePurposeMainLoop)
			if err != nil {
				t.Fatalf("ResolveLLMRoute(main_loop) error = %v", err)
			}
			if route.ClientConfig.Model != "sol-default" || route.Values.ReasoningEffortRaw != "high" {
				t.Fatalf("main route model/effort = %q/%q, want the environment's", route.ClientConfig.Model, route.Values.ReasoningEffortRaw)
			}
			got := "nil"
			if route.Values.SupportsImageParts != nil {
				got = map[bool]string{true: "true", false: "false"}[*route.Values.SupportsImageParts]
			}
			if got != tc.want {
				t.Fatalf("main route supports_image_parts = %s, want %s", got, tc.want)
			}
		})
	}
}
