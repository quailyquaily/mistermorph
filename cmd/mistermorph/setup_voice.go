package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/agentsettings"
)

func voiceRoute(view agentsettings.AgentSettingsView, ability string) string {
	route, _ := view.ConfigValues["llm.routes."+ability].(map[string]any)
	if profile, _ := route["profile"].(string); profile != "" {
		return profile
	}
	if len(route) > 0 {
		return "custom"
	}
	return "off"
}

func (w *setupWizard) voice() error {
	for _, ability := range []string{"transcription", "speech"} {
		view, err := w.owner.View(w.ctx)
		if err != nil {
			return err
		}
		for {
			update, err := w.voiceChannel(view, ability)
			if err != nil {
				return err
			}
			if update == nil {
				break
			}
			if p := update.LLM.Profile; p != nil {
				draft := agentsettings.LLMSettingsPayload{LLMConfigFieldsPayload: p.LLMConfigFieldsPayload}
				if p.CopySecretFrom == "default" {
					draft.InferenceProvider = view.LLM.InferenceProvider
				}
				save, err := w.confirmModel(agentsettings.ConnectionTestRequest{LLM: draft})
				if err != nil {
					return err
				}
				if !save {
					continue
				}
			}
			if err := w.save(view, *update); err != nil {
				return err
			}
			break
		}
	}
	return nil
}

func (w *setupWizard) voiceChannel(view agentsettings.AgentSettingsView, ability string) (*agentsettings.AgentSettingsUpdate, error) {
	key := "llm.routes." + ability
	if state := view.FieldStates[key]; state.EnvName != "" {
		fmt.Fprintln(w.out, ability, "managed by", state.EnvName)
		return nil, nil
	}
	route := voiceRoute(view, ability)
	choice, err := w.choose(ability+" ("+route+")", []string{"keep", "off", "configure"}, "keep")
	if err != nil || choice == "keep" {
		return nil, err
	}
	changes := map[string]json.RawMessage{key: json.RawMessage("{}")}
	update := &agentsettings.AgentSettingsUpdate{ConfigChanges: changes}
	if choice == "off" {
		return update, nil
	}

	name := "voice"
	providers := []string{"openai", "openai_chat_compatible"}
	if ability == "transcription" {
		name = "ears"
		providers = append(providers, "groq", "cloudflare")
	}
	def := view.LLM.InferenceProvider
	if def == "openai_response_compatible" {
		def = "openai_chat_compatible"
	}
	options := []string{"custom"}
	if slices.Contains(providers, def) {
		options = append([]string{"reuse default"}, options...)
	}
	for _, existing := range view.LLM.Profiles {
		if slices.Contains(existing.Abilities, ability) {
			options = append(options, "profile "+existing.Name)
		}
	}
	source, err := w.choose("Connection", options, options[0])
	if err != nil {
		return nil, err
	}
	if profile, ok := strings.CutPrefix(source, "profile "); ok {
		name = profile
	} else {
		// Keep unrelated profiles and their credentials intact, even if they use a canonical name.
		baseName := name
		for i := 2; ; i++ {
			if !slices.ContainsFunc(view.LLM.Profiles, func(p agentsettings.LLMProfileSettingsPayload) bool { return p.Name == name }) {
				break
			}
			name = fmt.Sprintf("%s_%d", baseName, i)
		}
		p := &agentsettings.LLMProfileUpdate{}
		p.Name = name
		p.Abilities = []string{ability}
		if source == "reuse default" {
			p.InferenceProvider = def
			p.CopySecretFrom = "default"
			if def == "openai_chat_compatible" {
				p.Endpoint = view.LLM.Endpoint
			}
			if def == "cloudflare" {
				p.CloudflareAccountID = view.LLM.CloudflareAccountID
			}
		} else {
			p.InferenceProvider, err = w.choose("Voice provider", providers, "openai")
			if err != nil {
				return nil, err
			}
			if p.InferenceProvider == "openai_chat_compatible" {
				p.Endpoint, err = w.endpoint("", true)
				if err != nil {
					return nil, err
				}
			}
			if p.InferenceProvider == "cloudflare" {
				p.CloudflareAccountID, err = w.required("Cloudflare account ID", "", false)
				if err != nil {
					return nil, err
				}
				p.CloudflareAPIToken, err = w.credential("Cloudflare API token", false, false)
			} else {
				p.APIKey, err = w.credential("API key", false, false)
			}
			if err != nil {
				return nil, err
			}
		}
		model := "gpt-realtime-2.1-mini"
		if ability == "transcription" {
			model = map[string]string{"openai": "gpt-4o-mini-transcribe", "groq": "whisper-large-v3-turbo", "cloudflare": "@cf/openai/whisper-large-v3-turbo", "openai_chat_compatible": "whisper-1"}[p.InferenceProvider]
		}
		p.Model, err = w.required("Model ID", model, false)
		if err != nil {
			return nil, err
		}
		update.LLM.Profile = p
	}
	changes[key], _ = json.Marshal(map[string]string{"profile": name})
	if ability == "speech" && view.FieldStates["llm.speech.voice"].EnvName == "" {
		current, _ := view.ConfigValues["llm.speech.voice"].(string)
		voice, err := w.ask("Voice (marin, cedar, alloy, ash, ballad, coral, echo, sage, shimmer, verse)", current, false)
		if err != nil {
			return nil, err
		}
		if voice != current {
			changes["llm.speech.voice"], _ = json.Marshal(voice)
		}
	}
	return update, nil
}
