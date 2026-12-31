package main

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	"github.com/spf13/viper"
)

func TestSetupYAML(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	path := filepath.Join(dir, "config.yaml")
	reader := viper.New()
	reader.Set("file_state_dir", dir)
	owner := agentsettings.NewFileOwner(agentsettings.FileOwnerOptions{ConfigPath: path, Reader: reader})
	var output bytes.Buffer
	w := setupWizard{ctx: t.Context(), dir: dir, owner: owner, out: &output, in: bufio.NewReader(strings.NewReader("Example User\ndeepseek\nsample-key\ndeepseek-flash\nsave\nkeep\n:quit\n"))}
	if err := w.run(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "sample-key") {
		t.Fatal("secret printed")
	}
	view, err := owner.View(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if view.LLM.InferenceProvider != "deepseek" || view.LLM.Model != "deepseek-flash" || !view.SecretFields.LLM["api_key"].Configured {
		t.Fatal("model setup missing")
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(before, []byte("Example User")) {
		t.Fatal("name was not saved")
	}
	w.in = bufio.NewReader(strings.NewReader("\n\n\n\n\n:quit\n"))
	if err := w.run(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("accepting existing values rewrote configuration")
	}
	w.in = bufio.NewReader(strings.NewReader("configure\ncustom\ngroq\nvoice-test-key\n\nsave\nkeep\n"))
	if err := w.voice(); err != nil {
		t.Fatal(err)
	}
	view, err = owner.View(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if voiceRoute(view, "transcription") != "ears" || view.LLM.Model != "deepseek-flash" || !view.SecretFields.LLMProfiles["ears"]["api_key"].Configured {
		t.Fatal("voice setup did not preserve the model or save its own credentials")
	}
}

func TestSetupVoiceRoute(t *testing.T) {
	w := setupWizard{ctx: t.Context(), in: bufio.NewReader(strings.NewReader("configure\nreuse default\n\n")), out: &bytes.Buffer{}}
	view := agentsettings.AgentSettingsView{}
	view.LLM.InferenceProvider = "openai"
	view.LLM.Profiles = []agentsettings.LLMProfileSettingsPayload{{Name: "ears"}}
	change, err := w.voiceChannel(view, "transcription")
	if err != nil {
		t.Fatal(err)
	}
	p := change.LLM.Profile
	if p.Name == "ears" || p.CopySecretFrom != "default" || p.Model == "" || string(change.ConfigChanges["llm.routes.transcription"]) != "{\"profile\":\""+p.Name+"\"}" {
		t.Fatal("unexpected voice route")
	}
}
