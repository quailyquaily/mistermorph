package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCapabilityOrchestrationParsePreviewAndGate(t *testing.T) {
	stateDir := t.TempDir()
	store := NewStore(stateDir)
	ctx := context.Background()

	orchDir := filepath.Join(t.TempDir(), "swarm")
	writeFile(t, filepath.Join(orchDir, NativeManifest), `{
		"name": "swarm",
		"capabilities": ["orchestration", "workspace"]
	}`)
	plainDir := filepath.Join(t.TempDir(), "plain")
	writeFile(t, filepath.Join(plainDir, NativeManifest), `{
		"name": "plain",
		"capabilities": ["voice"]
	}`)

	if _, err := store.Install(ctx, InstallOptions{Source: orchDir, FromPerson: true}); err != nil {
		t.Fatalf("Install(swarm): %v", err)
	}
	if _, err := store.Install(ctx, InstallOptions{Source: plainDir, FromPerson: true}); err != nil {
		t.Fatalf("Install(plain): %v", err)
	}

	p, err := CheckOrchestrationCapability(stateDir, "true", "swarm")
	if err != nil || p == nil || !p.HasCapability(CapabilityOrchestration) {
		t.Fatalf("CheckOrchestrationCapability(swarm) = %+v, %v", p, err)
	}

	// Preview summary names create, message, read, and stop conversations.
	formatted := strings.Join(FormatPreviewCapabilities(PreviewOf(p).Capabilities), ", ")
	for _, word := range []string{"orchestration", "create", "message", "read", "stop", "conversations"} {
		if !strings.Contains(formatted, word) {
			t.Fatalf("FormatPreviewCapabilities = %q, missing %q", formatted, word)
		}
	}

	assertDenied := func(label, pluginsEnabled, pluginName string) {
		t.Helper()
		_, checkErr := CheckOrchestrationCapability(stateDir, pluginsEnabled, pluginName)
		if checkErr == nil {
			t.Fatalf("%s: expected capability_not_declared error, got nil", label)
		}
		var capErr *CapabilityError
		if !errors.As(checkErr, &capErr) {
			t.Fatalf("%s: expected *CapabilityError, got %T (%v)", label, checkErr, checkErr)
		}
		if capErr.HTTPStatus() != http.StatusForbidden || capErr.ErrorCode() != ErrCodeCapabilityNotDeclared {
			t.Fatalf("%s: status=%d code=%q, want 403 %q", label, capErr.HTTPStatus(), capErr.ErrorCode(), ErrCodeCapabilityNotDeclared)
		}
	}

	assertDenied("empty plugin", "true", "")
	assertDenied("missing plugin", "true", "ghost")
	assertDenied("undeclared capability", "true", "plain")
	assertDenied("plugins.enabled=false", "false", "swarm")

	if err := store.SetEnabled("swarm", false); err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}
	assertDenied("disabled plugin", "true", "swarm")

	// VerifyInstalledAndEnabledPlugins reuses the same store lookup (without requiring the
	// attached plugin itself to declare "orchestration").
	if err := VerifyInstalledAndEnabledPlugins(stateDir, "true", []string{"plain"}); err != nil {
		t.Fatalf("VerifyInstalledAndEnabledPlugins(plain) = %v, want nil", err)
	}
	if err := VerifyInstalledAndEnabledPlugins(stateDir, "true", []string{"plain", "swarm"}); err == nil || !strings.Contains(err.Error(), `"swarm" is disabled`) {
		t.Fatalf("VerifyInstalledAndEnabledPlugins(disabled swarm) = %v, want disabled error naming swarm", err)
	}
	if err := VerifyInstalledAndEnabledPlugins(stateDir, "true", []string{"ghost"}); err == nil || !strings.Contains(err.Error(), `"ghost" is not installed`) {
		t.Fatalf("VerifyInstalledAndEnabledPlugins(ghost) = %v, want not installed error naming ghost", err)
	}
	if err := VerifyInstalledAndEnabledPlugins(stateDir, "false", []string{"plain"}); err == nil || !strings.Contains(err.Error(), "plugins are disabled") {
		t.Fatalf("VerifyInstalledAndEnabledPlugins(plugins.enabled=false) = %v, want disabled error", err)
	}
}

func TestMorphPluginNameExportedInHooksAndCanvasActions(t *testing.T) {
	stateDir := t.TempDir()
	store := NewStore(stateDir)
	ctx := context.Background()

	hookEnvOut := filepath.Join(t.TempDir(), "hook_env.txt")
	canvasEnvOut := filepath.Join(t.TempDir(), "canvas_env.txt")

	pluginDir := filepath.Join(t.TempDir(), "board-plugin")
	writeFile(t, filepath.Join(pluginDir, NativeManifest), `{
		"name": "board-plugin",
		"capabilities": ["orchestration"],
		"hooks": {
			"hooks": {
				"SessionStart": [
					{ "hooks": [{ "type": "command", "command": "printf '%s' \"$MORPH_PLUGIN_NAME\" > '`+hookEnvOut+`'" }] }
				]
			}
		},
		"canvas": {
			"entry": "canvas/index.html",
			"actions": [
				{ "name": "ping", "confirm": false, "command": "printf '%s' \"$MORPH_PLUGIN_NAME\" > '`+canvasEnvOut+`'" }
			]
		}
	}`)
	writeFile(t, filepath.Join(pluginDir, "canvas/index.html"), "<!doctype html><title>Board</title>")

	if _, err := store.Install(ctx, InstallOptions{Source: pluginDir, FromPerson: true}); err != nil {
		t.Fatalf("Install: %v", err)
	}

	run := For(stateDir).Begin(nil, "console:test-topic", "")
	if run == nil {
		t.Fatal("expected active plugin run")
	}
	_ = run.PromptBlock(ctx)

	gotHook, err := os.ReadFile(hookEnvOut)
	if err != nil {
		t.Fatalf("read hook env file: %v", err)
	}
	if string(gotHook) != "board-plugin" {
		t.Fatalf("hook MORPH_PLUGIN_NAME = %q, want %q", string(gotHook), "board-plugin")
	}

	res, err := store.CanvasAction(ctx, CanvasActionRequest{
		Name:   "board-plugin",
		Action: "ping",
		Args:   json.RawMessage(`{}`),
	}, nil)
	if err != nil || !res.Ran {
		t.Fatalf("CanvasAction = %+v, %v", res, err)
	}
	gotCanvas, err := os.ReadFile(canvasEnvOut)
	if err != nil {
		t.Fatalf("read canvas env file: %v", err)
	}
	if string(gotCanvas) != "board-plugin" {
		t.Fatalf("canvas MORPH_PLUGIN_NAME = %q, want %q", string(gotCanvas), "board-plugin")
	}
}
