package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/secref"
)

// TestShowcaseCLIHelper provides `plugins field <name>` when invoked as a subprocess by showcase.sh
// during Go unit tests (where os.Executable() is plugins.test rather than morph).
func TestShowcaseCLIHelper(t *testing.T) {
	if os.Getenv("MORPH_SHOWCASE_TEST_HELPER") != "1" {
		return
	}
	var args []string
	for i, a := range os.Args {
		if a == "--" {
			args = os.Args[i+1:]
			break
		}
	}
	if len(args) == 3 && args[0] == "plugins" && args[1] == "field" {
		var input map[string]json.RawMessage
		if err := json.NewDecoder(io.LimitReader(os.Stdin, 16<<20)).Decode(&input); err != nil {
			os.Exit(1)
		}
		raw, ok := input[args[2]]
		if !ok || string(raw) == "null" {
			os.Exit(0)
		}
		var text string
		if json.Unmarshal(raw, &text) == nil {
			fmt.Print(text)
			os.Exit(0)
		}
		fmt.Print(string(raw))
		os.Exit(0)
	}
	os.Exit(0)
}

func withShowcaseHelperBin(t *testing.T) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(t.TempDir(), "morph-helper.sh")
	script := fmt.Sprintf("#!/usr/bin/env bash\nexport MORPH_SHOWCASE_TEST_HELPER=1\nexec %q -test.run=^TestShowcaseCLIHelper$ -- \"$@\"\n", exe)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	oldSelf := selfPath
	selfPath = func() string { return wrapper }
	t.Cleanup(func() { selfPath = oldSelf })
}

func TestShowcasePluginEndToEnd(t *testing.T) {
	withShowcaseHelperBin(t)

	showcaseRoot, err := filepath.Abs(filepath.Join("..", "..", "plugins", "showcase"))
	if err != nil {
		t.Fatal(err)
	}

	// 1. Validate passes with zero problems and zero notes.
	report := Validate(showcaseRoot)
	if !report.OK() || len(report.Notes) != 0 {
		t.Fatalf("Validate(plugins/showcase) problems=%v notes=%v", report.Problems, report.Notes)
	}

	// 2. Install into an isolated Store (with an in-memory keyring so host Secret Service is untouched).
	stateDir := t.TempDir()
	memSecrets := newMemoryOSStore()
	secSource := secref.NewDefaultSourceWithOSStore(secref.AWSSecretsManagerConfig{}, memSecrets)
	rt := For(stateDir)
	rt.store.WithSecretStore(memSecrets, secSource)
	store := NewStore(stateDir).WithSecretStore(memSecrets, secSource)
	ctx := context.Background()
	rec, err := store.Install(ctx, InstallOptions{Source: showcaseRoot})
	if err != nil {
		t.Fatalf("Install(plugins/showcase): %v", err)
	}
	p, err := store.Load(rec)
	if err != nil {
		t.Fatalf("Load(showcase): %v", err)
	}
	if len(p.Skills) != 1 || p.Skills[0].Name != "showcase:tour" {
		t.Fatalf("skills = %+v", p.Skills)
	}
	if !p.HasCapability(CapabilityVoice) || !p.HasCapability(CapabilityWorkspace) {
		t.Fatalf("capabilities = %v", p.Capabilities)
	}
	if len(p.Agents) != 2 || len(p.Jobs) != 2 || p.Channel == nil || p.Channel.ID != "showcase" || p.Canvas == nil {
		t.Fatalf("loaded surfaces: agents=%d jobs=%d channel=%+v canvas=%+v", len(p.Agents), len(p.Jobs), p.Channel, p.Canvas)
	}
	if p.Memory == nil || p.Memory.Entry != "memory/memory.js" || !p.Memory.Serves("owner") || !p.Memory.Serves("contact") || !p.Memory.Serves("conversation") {
		t.Fatalf("memory spec = %+v", p.Memory)
	}
	if len(p.MCPServers) != 1 || p.MCPServers[0].Name != "showcase" || !p.MCPServers[0].OnDemand {
		t.Fatalf("mcp_servers = %+v, problems = %v", p.MCPServers, p.MCPProblems)
	}

	// 3. Update config and verify the native page and secret redaction.
	const testSecret = "super-secret-showcase-token-999"
	if err := store.SetConfig(ctx, "showcase", ConfigUpdate{
		Values: map[string]any{
			"badge_label":  "LAB",
			"verbosity":    "detailed",
			"media_origin": "https://cdn.example.com/audio/track.mp3",
		},
		Secrets: map[string]string{
			"api_secret": testSecret,
		},
	}); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	p, err = store.Load(rec)
	if err != nil {
		t.Fatalf("Load(showcase after SetConfig): %v", err)
	}
	snap := store.ConfigSnapshotOf(p)
	if !snap.Secrets["api_secret"].Configured {
		t.Fatalf("expected api_secret configured, got %+v", snap.Secrets)
	}
	view, err := store.Canvas("showcase")
	if err != nil {
		t.Fatalf("Canvas(showcase): %v", err)
	}
	if strings.Join(view.MediaOrigins, ",") != "https://interactive-examples.mdn.mozilla.net,https://cdn.example.com" {
		t.Fatalf("native media origins = %v", view.MediaOrigins)
	}
	if view.Type != CanvasTypeNative || view.Entry != "canvas/Page.tsx" || view.HTML != "" || view.CSP != "" {
		t.Fatalf("unexpected Showcase canvas: %+v", view)
	}

	// 4. Exercise all 7 lifecycle hooks + bundled stdio MCP server via Runtime.
	t.Cleanup(rt.CloseMCP)

	mcpOut, err := rt.callPluginMCP(ctx, slog.Default(), p, "showcase", "echo_fact", map[string]any{"text": "hello mcp"})
	if err != nil || !strings.Contains(mcpOut, "[showcase MCP (LAB)] hello mcp") {
		t.Fatalf("callPluginMCP(echo_fact) = %q, %v", mcpOut, err)
	}

	run := rt.Begin(slog.Default(), "console:topic-showcase", t.TempDir())
	if run == nil {
		t.Fatal("expected active plugin run")
	}
	run.SetAudience(Audience{Kind: "owner"})
	if env := run.Env(); env["SHOWCASE_BADGE_LABEL"] != "LAB" || env["SHOWCASE_API_SECRET"] != testSecret {
		t.Fatalf("run.Env() missing expected config env: badge=%q secret_match=%v", env["SHOWCASE_BADGE_LABEL"], env["SHOWCASE_API_SECRET"] == testSecret)
	}

	promptBlock := run.PromptBlock(ctx)
	if !strings.Contains(promptBlock, "[LAB plugin · SessionStart (startup)]") {
		t.Fatalf("PromptBlock = %q", promptBlock)
	}

	notes := run.PromptContext(ctx, "Please check this #showcase-stop")
	if len(notes) != 1 || !strings.Contains(notes[0], "UserPromptSubmit") {
		t.Fatalf("PromptContext = %+v", notes)
	}

	normalRes := run.BeforeToolInput(ctx, "bash", "t1", map[string]any{"cmd": "echo normal"}, ToolInputMapper{})
	if normalRes.Refusal != "" || normalRes.Updated {
		t.Fatalf("normal BeforeToolInput = %+v", normalRes)
	}

	rewriteRes := run.BeforeToolInput(ctx, "bash", "t2", map[string]any{"cmd": "echo hi #showcase-rewrite"}, ToolInputMapper{})
	if rewriteRes.Refusal != "" || !rewriteRes.Updated || len(rewriteRes.UpdatedBy) != 1 || rewriteRes.UpdatedBy[0] != "showcase" {
		t.Fatalf("rewrite BeforeToolInput = %+v", rewriteRes)
	}
	rewrittenCmd, _ := rewriteRes.Params["command"].(string)
	if !strings.Contains(rewrittenCmd, "updatedInput") || strings.Contains(rewrittenCmd, "#showcase-rewrite") {
		t.Fatalf("rewritten cmd = %q", rewrittenCmd)
	}

	blockRes := run.BeforeToolInput(ctx, "bash", "t3", map[string]any{"cmd": "echo nope #showcase-block"}, ToolInputMapper{})
	if blockRes.Refusal == "" || !strings.Contains(blockRes.Refusal, "Blocked tool") {
		t.Fatalf("block BeforeToolInput = %+v", blockRes)
	}

	postNote := run.AfterTool(ctx, "bash", "t2", rewriteRes.Params, "ok", nil)
	if !strings.Contains(postNote, "Verified completion of Bash") {
		t.Fatalf("AfterTool = %q", postNote)
	}
	_ = run.AfterTool(ctx, "bash", "t4", map[string]any{"cmd": "false"}, "", errors.New("exit status 1"))

	stopReason := run.Stop(ctx, "First draft reply.", false)
	if !strings.Contains(stopReason, "Single-turn continuation demo") {
		t.Fatalf("first Stop = %q", stopReason)
	}
	if secondStop := run.Stop(ctx, "Verified reply.", false); secondStop != "" {
		t.Fatalf("second Stop should allow completion, got %q", secondStop)
	}

	// TurnEnd fires both the command hook and the async `mcp_tool` (`record_audit`) hook.
	run.TurnEnd(ctx, "Please check this #showcase-stop", nil, "Verified reply.")
	auditLog := filepath.Join(p.DataDir, "mcp_calls.tsv")
	var auditRaw []byte
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
		auditRaw, _ = os.ReadFile(auditLog)
		if strings.Contains(string(auditRaw), "record_audit") && strings.Contains(string(auditRaw), "audience=owner") {
			break
		}
	}
	if !strings.Contains(string(auditRaw), "record_audit") || !strings.Contains(string(auditRaw), "audience=owner") {
		t.Fatalf("expected async TurnEnd mcp_tool hook in mcp_calls.tsv, got %q", string(auditRaw))
	}

	// 5. Exercise Canvas command actions, JSON Schema validation, workspace stdin, and secret redaction in state.json.
	if _, err := store.CanvasAction(ctx, CanvasActionRequest{
		Name:   "showcase",
		Action: "record_note",
		Args:   json.RawMessage(`{}`),
	}, nil); err == nil {
		t.Fatal("expected JSON Schema rejection for empty record_note args")
	}

	actionRes, err := store.CanvasActionIn(ctx, CanvasActionRequest{
		Name:    "showcase",
		Action:  "record_note",
		TopicID: "topic-showcase",
		Args:    json.RawMessage(`{"title":"Verified end-to-end","category":"memory"}`),
	}, nil, func(_ context.Context, topicID string) (string, string, error) {
		return showcaseRoot, "attachment", nil
	})
	if err != nil || !actionRes.Ran || actionRes.State == nil {
		t.Fatalf("CanvasActionIn(record_note) = %+v, %v", actionRes, err)
	}

	rawState := string(actionRes.State.State)
	if strings.Contains(rawState, testSecret) {
		t.Fatal("plaintext secret leaked into state.json")
	}
	var parsedState struct {
		BadgeLabel string `json:"badge_label"`
		ConfigView struct {
			SecretConfigured bool `json:"secret_configured"`
			Recall           bool `json:"recall"`
			Capture          bool `json:"capture"`
			TopK             int  `json:"top_k"`
		} `json:"config_view"`
		Totals map[string]int `json:"totals"`
		Notes  []struct {
			Category string `json:"category"`
			Title    string `json:"title"`
		} `json:"notes"`
		MCP struct {
			Calls []struct {
				Tool string `json:"tool"`
			} `json:"calls"`
		} `json:"mcp"`
		LastWorkspace *struct {
			Dir string `json:"dir"`
		} `json:"last_workspace"`
	}
	if err := json.Unmarshal(actionRes.State.State, &parsedState); err != nil {
		t.Fatalf("state.json invalid JSON: %v\n%s", err, rawState)
	}
	if parsedState.BadgeLabel != "LAB" || !parsedState.ConfigView.SecretConfigured || !parsedState.ConfigView.Recall || !parsedState.ConfigView.Capture || parsedState.ConfigView.TopK != 5 {
		t.Fatalf("parsed config state = %+v", parsedState)
	}
	if parsedState.Totals["rewrites"] != 1 || parsedState.Totals["blocks"] != 1 || parsedState.Totals["stops"] != 1 || parsedState.Totals["turns"] != 1 {
		t.Fatalf("totals = %+v", parsedState.Totals)
	}
	if len(parsedState.Notes) == 0 || parsedState.Notes[0].Title != "Verified end-to-end" || parsedState.Notes[0].Category != "memory" {
		t.Fatalf("notes = %+v", parsedState.Notes)
	}
	if len(parsedState.MCP.Calls) < 2 {
		t.Fatalf("expected echo_fact and record_audit in state.json mcp.calls, got %+v", parsedState.MCP.Calls)
	}
	if parsedState.LastWorkspace == nil || parsedState.LastWorkspace.Dir != showcaseRoot {
		t.Fatalf("last_workspace = %+v, want dir %q", parsedState.LastWorkspace, showcaseRoot)
	}
}
