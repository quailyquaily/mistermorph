package main

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	"github.com/quailyquaily/mistermorph/internal/codexauth"
	"github.com/quailyquaily/mistermorph/internal/configutil"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/xaiauth"
)

func (w *setupWizard) required(label, def string, secret bool) (string, error) {
	for {
		v, err := w.ask(label, def, secret)
		if err != nil || v != "" {
			return v, err
		}
		fmt.Fprintln(w.out, "A value is required.")
	}
}

func (w *setupWizard) provider(options []llmutil.InferenceProviderInfo, def string) (llmutil.InferenceProviderInfo, error) {
	ids := make([]string, 0, len(options))
	for _, p := range options {
		ids = append(ids, p.Value)
	}
	choice, err := w.choose("Provider", ids, def)
	if err != nil {
		return llmutil.InferenceProviderInfo{}, err
	}
	p, _ := llmutil.InferenceProviderInfoByValue(choice)
	return p, nil
}

func (w *setupWizard) endpoint(def string, required bool) (string, error) {
	for {
		value, err := w.ask("API base", def, false)
		if err != nil {
			return "", err
		}
		if !required && value == "" {
			return "", nil
		}
		parsed, err := url.Parse(value)
		if err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Hostname() != "" && parsed.User == nil {
			return value, nil
		}
		fmt.Fprintln(w.out, "Enter an HTTP or HTTPS base URL without credentials.")
	}
}

func (w *setupWizard) credential(label string, saved, optional bool) (string, error) {
	if saved {
		return w.ask(label+" (hidden, Enter keeps saved value)", "", true)
	}
	if optional {
		return w.ask(label+" (hidden, optional)", "", true)
	}
	return w.required(label+" (hidden)", "", true)
}

func (w *setupWizard) model() error {
	for {
		view, err := w.owner.View(w.ctx)
		if err != nil {
			return err
		}
		if !view.ConfigValid {
			return errors.New("repair the configuration with morph config edit before setup")
		}
		if profile := view.LLM.CurrentProfile; profile != "" && profile != "default" {
			fmt.Fprintf(w.out, "The main route uses profile %q. Setup changes the default model only.\n", profile)
		}
		agentsettings.FillLastModels(w.ctx, &view)
		form, update, err := w.modelForm(view)
		if err != nil {
			return err
		}
		save, err := w.confirmModel(agentsettings.ConnectionTestRequest{LLM: form})
		if err != nil {
			return err
		}
		if !save {
			continue
		}
		if update == (agentsettings.LLMSettingsUpdate{}) {
			return nil
		}
		return w.save(view, agentsettings.AgentSettingsUpdate{LLM: update})
	}
}

// The connection test uses the draft. No settings are written until Save.
func (w *setupWizard) confirmModel(request agentsettings.ConnectionTestRequest) (bool, error) {
	for {
		action, err := w.choose("Model", []string{"save", "test", "edit"}, "save")
		if err != nil {
			return false, err
		}
		if action != "test" {
			return action == "save", nil
		}
		if err := w.testModel(request); err != nil {
			fmt.Fprintln(w.out, "Connection test failed:", err)
		}
	}
}

func (w *setupWizard) modelForm(view agentsettings.AgentSettingsView) (agentsettings.LLMSettingsPayload, agentsettings.LLMSettingsUpdate, error) {
	var f agentsettings.LLMSettingsPayload
	var u agentsettings.LLMSettingsUpdate
	saved := view.LLM
	env := view.EnvManaged.LLM
	agentsettings.SanitizeManagedLLMFields(&saved.LLMConfigFieldsPayload, env, saved.Provider)
	old := saved.InferenceProvider
	if v := env["inference_provider"].Value; v != "" {
		old = v
	} else if env["provider"].Value != "" {
		old = ""
	}
	if old == "" {
		old = llmutil.InferInferenceProvider(saved.Provider, saved.Endpoint)
	}
	managed := func(key string) bool {
		item, ok := env[key]
		if ok {
			fmt.Fprintf(w.out, "%s is managed by %s\n", key, agentsettings.FirstNonEmpty(item.EnvName, item.Source))
		}
		return ok
	}
	p, ok := llmutil.InferenceProviderInfoByValue(old)
	var err error
	if managed("inference_provider") || managed("provider") {
		if !ok || p.EvaluateOnly {
			return f, u, errors.New("environment must select a chat provider")
		}
	} else {
		p, err = w.provider(llmutil.ChatInferenceProviders(), old)
		if err != nil {
			return f, u, err
		}
		if p.Value != old || saved.InferenceProvider == "" || !view.FieldStates["llm.inference_provider"].Explicit {
			u.InferenceProvider = &p.Value
		}
	}
	f.InferenceProvider = p.Value
	same := old == p.Value
	if managed("endpoint") {
		f.Endpoint = saved.Endpoint
	} else {
		if p.SupportsCustomAPIBase && p.Value != "openai_codex" {
			base := view.LLMLastAPIBases[p.Value]
			if same {
				base = saved.Endpoint
			}
			f.Endpoint, err = w.endpoint(base, p.RequiresAPIBase)
			if err != nil {
				return f, u, err
			}
		}
		if !same || p.SupportsCustomAPIBase && f.Endpoint != saved.Endpoint {
			u.Endpoint = &f.Endpoint
		}
	}
	sameTarget := same && strings.TrimSuffix(f.Endpoint, "/") == strings.TrimSuffix(saved.Endpoint, "/")
	if !p.SupportsCustomAPIBase {
		sameTarget = same
	}
	key := func(field, label string, dst *string, change **string, optional bool) error {
		status := view.SecretFields.LLM[field]
		if managed(field) || status.Configured && !status.Editable {
			if !sameTarget && status.Configured && !env[field].FromEnvironment {
				return fmt.Errorf("cannot reuse managed %s at a different provider or API base", field)
			}
			return nil
		}
		value, e := w.credential(label, sameTarget && status.Configured, optional)
		if e != nil {
			return e
		}
		if value != "" || !sameTarget {
			*dst = value
			*change = dst
		}
		return nil
	}
	switch p.Value {
	case "openai_codex", "xai_oauth":
		if p.Value == "openai_codex" && !codexauth.ReadStatus(w.dir, time.Now()).LoggedIn {
			err = runCodexLogin(w.ctx, codexLoginOptions{loginOnly: true})
		}
		if p.Value == "xai_oauth" && !xaiauth.ReadStatus(w.dir, time.Now()).LoggedIn {
			err = runXAILogin(w.ctx, xaiLoginOptions{}, xaiauth.OAuthConfig{}, w.out)
		}
		if !same && !managed("api_key") {
			u.APIKey = &f.APIKey
		}
	case "cloudflare":
		f.CloudflareAccountID = saved.CloudflareAccountID
		if !managed("cloudflare_account_id") {
			f.CloudflareAccountID, err = w.required("Cloudflare account ID", saved.CloudflareAccountID, false)
			if f.CloudflareAccountID != saved.CloudflareAccountID {
				u.CloudflareAccountID = &f.CloudflareAccountID
			}
		}
		if err == nil {
			err = key("cloudflare_api_token", "Cloudflare API token", &f.CloudflareAPIToken, &u.CloudflareAPIToken, false)
		}
	case "bedrock":
		if err = key("bedrock_aws_key", "AWS access key", &f.BedrockAWSKey, &u.BedrockAWSKey, false); err != nil {
			return f, u, err
		}
		if err = key("bedrock_aws_secret", "AWS secret key", &f.BedrockAWSSecret, &u.BedrockAWSSecret, false); err != nil {
			return f, u, err
		}
		f.BedrockRegion = saved.BedrockRegion
		if !managed("bedrock_region") {
			f.BedrockRegion, err = w.required("AWS region", saved.BedrockRegion, false)
			if f.BedrockRegion != saved.BedrockRegion {
				u.BedrockRegion = &f.BedrockRegion
			}
		}
		if err == nil && !managed("bedrock_model_arn") {
			f.BedrockModelARN, err = w.ask("Model ARN (optional)", saved.BedrockModelARN, false)
			if f.BedrockModelARN != saved.BedrockModelARN {
				u.BedrockModelARN = &f.BedrockModelARN
			}
		}
	default:
		err = key("api_key", "API key", &f.APIKey, &u.APIKey, p.Value == "magpie" || p.Value == "cc_switch")
	}
	if err != nil {
		return f, u, err
	}
	if managed("model") {
		if saved.Model == "" {
			return f, u, errors.New("set the managed model before continuing")
		}
		f.Model = saved.Model
		return f, u, nil
	}
	def := view.LLMLastModels[p.Value]
	if same {
		def = saved.Model
	}
	for {
		label := "Model ID"
		lookup := p.Value != "bedrock" && p.Value != "qwen" && p.Value != "xai_oauth"
		if lookup {
			label += " (? lists models)"
		}
		f.Model, err = w.required(label, def, false)
		if err != nil {
			return f, u, err
		}
		if f.Model != "?" || !lookup {
			break
		}
		models, e := w.models(f)
		if e != nil {
			fmt.Fprintln(w.out, "Model lookup failed:", e)
			continue
		}
		if len(models) == 0 {
			fmt.Fprintln(w.out, "No models returned.")
			continue
		}
		f.Model, err = w.choose("Model", models, "")
		if err != nil {
			return f, u, err
		}
		break
	}
	if f.Model != saved.Model || !view.FieldStates["llm.model"].Explicit {
		u.Model = &f.Model
	}
	return f, u, nil
}

func (w *setupWizard) models(f agentsettings.LLMSettingsPayload) ([]string, error) {
	reader := w.owner.CurrentReader()
	values, err := agentsettings.EffectiveRuntimeValues(reader)
	if err != nil {
		return nil, err
	}
	lookup, err := agentsettings.ResolveModelLookup(agentsettings.SettingsPayloadFromRuntimeValues(values), agentsettings.ModelLookupRequest{
		InferenceProvider: f.InferenceProvider, Endpoint: f.Endpoint, APIKey: agentsettings.FirstNonEmpty(f.APIKey, f.CloudflareAPIToken), CloudflareAccountID: f.CloudflareAccountID, FileStateDir: w.dir,
	}, func(v string) (string, error) {
		return agentsettings.ResolveConnectionTestFieldValue(v, configutil.SecretRefSourceFromReader(reader))
	})
	if err != nil {
		return nil, err
	}
	var models []agentsettings.ModelInfo
	if lookup.CodexCLI {
		models, err = agentsettings.FetchCodexModels(w.ctx, reader)
	} else {
		models, err = agentsettings.FetchModels(w.ctx, lookup)
	}
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(models))
	for _, m := range models {
		ids = append(ids, m.ID)
	}
	return ids, nil
}

func (w *setupWizard) testModel(request agentsettings.ConnectionTestRequest) error {
	values, err := agentsettings.ConnectionTestValues(w.owner.CurrentReader(), request)
	if err != nil {
		return err
	}
	result, err := agentsettings.RunConnectionTest(w.ctx, values, agentsettings.ConnectionTestOptions{})
	if err != nil {
		return err
	}
	for _, b := range result.Benchmarks {
		fmt.Fprintf(w.out, "%s · ok=%t · %d ms %s\n", b.ID, b.OK, b.DurationMS, b.Error)
	}
	return nil
}
