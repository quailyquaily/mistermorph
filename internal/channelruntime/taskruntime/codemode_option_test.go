package taskruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/spf13/viper"
)

func TestCodeModeOption(t *testing.T) {
	reader := viper.New()
	configdefaults.Apply(reader)
	cfg := toolsutil.LoadRuntimeToolsRegisterConfigFromReader(reader).CodeMode
	if !cfg.Enabled || cfg.Timeout != 120*time.Second || cfg.MaxToolCalls != 256 || cfg.MaxParallelCalls != 4 || cfg.MaxMemoryBytes != 64<<20 {
		t.Fatalf("defaults = %+v", cfg)
	}

	tests := []struct {
		name    string
		cfg     toolsutil.CodeModeConfig
		reg     func() *tools.Registry
		wantNil bool
		wantErr string
	}{
		{name: "on", cfg: cfg, reg: tools.NewRegistry},
		{name: "off", cfg: toolsutil.CodeModeConfig{}, reg: tools.NewRegistry, wantNil: true},
		{name: "invalid limits", cfg: toolsutil.CodeModeConfig{Enabled: true, Timeout: time.Second}, reg: tools.NewRegistry, wantErr: "must be positive"},
		{name: "no memory limit", cfg: toolsutil.CodeModeConfig{Enabled: true, Timeout: time.Second, MaxToolCalls: 1, MaxParallelCalls: 1}, reg: tools.NewRegistry, wantErr: "max_memory_bytes must be positive"},
		{name: "name taken", cfg: cfg, reg: func() *tools.Registry {
			reg := tools.NewRegistry()
			_ = reg.Register(namedTool{name: "codemode"})
			return reg
		}, wantErr: "named codemode"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			option, err := CodeModeOption(tt.reg(), tt.cfg)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || (option == nil) != tt.wantNil {
				t.Fatalf("option = %v, err = %v", option != nil, err)
			}
		})
	}
}

// tools.codemode.max_memory_bytes as a config file gives it: a value that is not a positive count
// of bytes stops Code Mode from being set up, instead of running scripts without a limit or with
// the default in its place.
func TestCodeModeOptionRefusesABadMemoryLimit(t *testing.T) {
	for _, value := range []any{0, -1, "64MiB", "", false} {
		t.Run(fmt.Sprintf("%#v", value), func(t *testing.T) {
			reader := viper.New()
			configdefaults.Apply(reader)
			reader.Set("tools.codemode.max_memory_bytes", value)
			cfg := toolsutil.LoadRuntimeToolsRegisterConfigFromReader(reader).CodeMode
			option, err := CodeModeOption(tools.NewRegistry(), cfg)
			if option != nil || err == nil || !strings.Contains(err.Error(), "max_memory_bytes must be positive") {
				t.Fatalf("limit %d: option = %v, err = %v", cfg.MaxMemoryBytes, option != nil, err)
			}
		})
	}
}

// The configured limit reaches the runtime of a script the engine runs.
func TestCodeModeOptionCarriesTheMemoryLimit(t *testing.T) {
	reader := viper.New()
	configdefaults.Apply(reader)
	reader.Set("tools.codemode.max_memory_bytes", 4<<20)
	option, err := CodeModeOption(tools.NewRegistry(), toolsutil.LoadRuntimeToolsRegisterConfigFromReader(reader).CodeMode)
	if err != nil || option == nil {
		t.Fatalf("option = %v, err = %v", option != nil, err)
	}
	client := &scriptedClient{results: []llm.Result{
		{ToolCalls: []llm.ToolCall{{ID: "cm", Name: "codemode", Arguments: map[string]any{
			"code": `const keep = []; for (;;) keep.push({i: keep.length, s: "abc" + keep.length});`,
		}}}},
		{Text: `{"type":"final","reasoning":"t","output":"done"}`},
	}}
	engine := agent.New(client, tools.NewRegistry(), agent.Config{MaxSteps: 3}, agent.DefaultPromptSpec(), option)
	if _, _, err := engine.Run(context.Background(), "x", agent.RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(client.requests) != 2 {
		t.Fatalf("model requests = %d, want 2", len(client.requests))
	}
	seen, err := json.Marshal(client.requests[1].Messages)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(seen), "memory_limit") || !strings.Contains(string(seen), "the script passed its memory limit of 4194304 bytes") {
		t.Fatalf("the model was not told of the limit: %s", seen)
	}
}
