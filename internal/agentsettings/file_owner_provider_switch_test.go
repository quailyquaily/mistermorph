package agentsettings

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/codexauth"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
)

// unsetEnvForTest removes name for the test and puts back what it held after.
func unsetEnvForTest(t *testing.T, name string) {
	t.Helper()
	t.Setenv(name, "")
	if err := os.Unsetenv(name); err != nil {
		t.Fatal(err)
	}
}

// accountProviderClears are the credential clears a save switching to a provider that signs in
// with an account sends.
func accountProviderClears() LLMConfigFieldsUpdate {
	empty := func() *string { value := ""; return &value }
	return LLMConfigFieldsUpdate{
		Endpoint:            empty(),
		APIKey:              empty(),
		CloudflareAPIToken:  empty(),
		CloudflareAccountID: empty(),
		BedrockAWSKey:       empty(),
		BedrockAWSSecret:    empty(),
		BedrockRegion:       empty(),
		BedrockModelARN:     empty(),
	}
}

func writeProviderSwitchConfig(t *testing.T, config string) (string, *FileOwner) {
	t.Helper()
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return configPath, NewFileOwner(FileOwnerOptions{ConfigPath: configPath, Reader: readFileOwnerTestConfig(t, configPath)})
}

func readProviderSwitchConfig(t *testing.T, configPath string) string {
	t.Helper()
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read updated config: %v", err)
	}
	return string(raw)
}

// providerSwitchPlaceholders are config.yaml credentials a switch to Codex or xAI OAuth meets.
// keeps names what the switch leaves; gone, what it removes, by provider. Codex sends a key it
// holds in place of the sign-in, so a switch to it removes an api_key placeholder; xAI OAuth
// never sends one, so the placeholder stays.
var providerSwitchPlaceholders = []struct {
	name  string
	llm   string
	keeps map[string][]string
	gone  map[string][]string
}{
	{
		name:  "cloudflare token placeholder",
		llm:   "  api_key: sk-literal\n  cloudflare:\n    api_token: ${CLOUDFLARE_API_TOKEN}\n",
		keeps: map[string][]string{"openai_codex": {"api_token: ${CLOUDFLARE_API_TOKEN}"}, "xai_oauth": {"api_token: ${CLOUDFLARE_API_TOKEN}"}},
		gone:  map[string][]string{"openai_codex": {"sk-literal"}, "xai_oauth": {"sk-literal"}},
	},
	{
		name:  "api key placeholder",
		llm:   "  api_key: ${OPENAI_API_KEY}\n",
		keeps: map[string][]string{"xai_oauth": {"api_key: ${OPENAI_API_KEY}"}},
		gone:  map[string][]string{"openai_codex": {"api_key:"}},
	},
	{
		name: "both placeholders",
		llm:  "  api_key: ${OPENAI_API_KEY}\n  cloudflare:\n    api_token: ${CLOUDFLARE_API_TOKEN}\n    account_id: ${CLOUDFLARE_ACCOUNT_ID}\n",
		keeps: map[string][]string{
			"openai_codex": {"api_token: ${CLOUDFLARE_API_TOKEN}", "account_id: ${CLOUDFLARE_ACCOUNT_ID}"},
			"xai_oauth":    {"api_key: ${OPENAI_API_KEY}", "api_token: ${CLOUDFLARE_API_TOKEN}", "account_id: ${CLOUDFLARE_ACCOUNT_ID}"},
		},
		gone: map[string][]string{"openai_codex": {"api_key:"}},
	},
}

// checkProviderSwitchConfig checks raw against what keeps and gone list for target.
func checkProviderSwitchConfig(t *testing.T, raw string, keeps, gone []string) {
	t.Helper()
	for _, want := range keeps {
		if !strings.Contains(raw, want) {
			t.Fatalf("%q was not kept:\n%s", want, raw)
		}
	}
	for _, unwanted := range gone {
		if strings.Contains(raw, unwanted) {
			t.Fatalf("%q was kept:\n%s", unwanted, raw)
		}
	}
}

// resolvedRoute resolves the route config.yaml now gives purpose, or profile when not empty.
func resolvedRoute(t *testing.T, configPath, profile string) llmutil.ResolvedRoute {
	t.Helper()
	values, err := llmutil.RuntimeValuesFromReader(readFileOwnerTestConfig(t, configPath))
	if err != nil {
		t.Fatalf("RuntimeValuesFromReader() error = %v", err)
	}
	var route llmutil.ResolvedRoute
	if profile == "" {
		route, err = llmutil.ResolveRoute(values, llmutil.RoutePurposeMainLoop)
	} else {
		route, err = llmutil.ResolveRouteWithProfileOverride(values, llmutil.RoutePurposeMainLoop, profile)
	}
	if err != nil {
		t.Fatalf("resolve route: %v", err)
	}
	return route
}

func TestFileOwnerSwitchingToAccountProviderKeepsUnusedPlaceholders(t *testing.T) {
	for _, target := range []string{"openai_codex", "xai_oauth"} {
		for _, tc := range providerSwitchPlaceholders {
			t.Run(target+"/"+tc.name, func(t *testing.T) {
				for _, name := range []string{"CLOUDFLARE_API_TOKEN", "CLOUDFLARE_ACCOUNT_ID", "OPENAI_API_KEY"} {
					unsetEnvForTest(t, name)
				}
				configPath, owner := writeProviderSwitchConfig(t, "llm:\n"+
					"  inference_provider: openai_response_compatible\n"+
					"  provider: openai_resp\n"+
					"  endpoint: https://compatible.example.test/v1\n"+
					"  model: gpt-5.5\n"+tc.llm)

				update := accountProviderClears()
				update.InferenceProvider = &target
				model := "gpt-5.5"
				update.Model = &model
				if _, err := owner.Update(context.Background(), AgentSettingsUpdate{
					LLM: LLMSettingsUpdate{LLMConfigFieldsUpdate: update},
				}); err != nil {
					t.Fatalf("Update() error = %v", err)
				}
				raw := readProviderSwitchConfig(t, configPath)
				if !strings.Contains(raw, "inference_provider: "+target) {
					t.Fatalf("provider was not switched to %s:\n%s", target, raw)
				}
				checkProviderSwitchConfig(t, raw, tc.keeps[target], tc.gone[target])
			})
		}
	}
}

func TestFileOwnerSwitchingProfileToAccountProviderKeepsUnusedPlaceholders(t *testing.T) {
	for _, target := range []string{"openai_codex", "xai_oauth"} {
		for _, tc := range providerSwitchPlaceholders {
			for _, bulk := range []bool{false, true} {
				mode := "single"
				if bulk {
					mode = "bulk"
				}
				t.Run(target+"/"+tc.name+"/"+mode, func(t *testing.T) {
					for _, name := range []string{"CLOUDFLARE_API_TOKEN", "CLOUDFLARE_ACCOUNT_ID", "OPENAI_API_KEY"} {
						unsetEnvForTest(t, name)
					}
					profileLLM := strings.ReplaceAll(tc.llm, "\n  ", "\n      ")
					configPath, owner := writeProviderSwitchConfig(t, "llm:\n"+
						"  provider: openai\n"+
						"  model: gpt-main\n"+
						"  profiles:\n"+
						"    backup:\n"+
						"      inference_provider: openai_response_compatible\n"+
						"      provider: openai_resp\n"+
						"      endpoint: https://compatible.example.test/v1\n"+
						"      model: gpt-backup\n"+
						"    "+profileLLM)

					profile := LLMProfileSettingsPayload{
						Name: "backup",
						LLMConfigFieldsPayload: LLMConfigFieldsPayload{
							InferenceProvider: target,
							Model:             "gpt-next",
						},
					}
					update := AgentSettingsUpdate{}
					if bulk {
						update.LLM.Profiles = &[]LLMProfileSettingsPayload{profile}
					} else {
						// The single-profile save sends its secret clears explicitly.
						data := []byte(`{"original_name":"backup","name":"backup","inference_provider":"` + target + `","model":"gpt-next",` +
							`"endpoint":"","api_key":"","cloudflare_api_token":"","cloudflare_account_id":"",` +
							`"bedrock_aws_key":"","bedrock_aws_secret":"","bedrock_aws_session_token":"","bedrock_region":"","bedrock_model_arn":""}`)
						var single LLMProfileUpdate
						if err := single.UnmarshalJSON(data); err != nil {
							t.Fatal(err)
						}
						update.LLM.Profile = &single
					}
					if _, err := owner.Update(context.Background(), update); err != nil {
						t.Fatalf("Update() error = %v", err)
					}
					raw := readProviderSwitchConfig(t, configPath)
					if !strings.Contains(raw, "inference_provider: "+target) || !strings.Contains(raw, "model: gpt-next") {
						t.Fatalf("profile was not switched to %s:\n%s", target, raw)
					}
					checkProviderSwitchConfig(t, raw, tc.keeps[target], tc.gone[target])
				})
			}
		}
	}
}

func TestFileOwnerStillRefusesClearingEnvironmentFieldInUse(t *testing.T) {
	t.Setenv("OWNER_TEST_API_KEY", "resolved-secret")
	_, owner := writeProviderSwitchConfig(t, `
llm:
  provider: openai
  model: gpt-test
  api_key: ${OWNER_TEST_API_KEY}
`)
	empty := ""
	_, err := owner.Update(context.Background(), AgentSettingsUpdate{
		LLM: LLMSettingsUpdate{LLMConfigFieldsUpdate: LLMConfigFieldsUpdate{APIKey: &empty}},
	})
	var statusErr *StatusError
	if !errors.As(err, &statusErr) || statusErr.Status != http.StatusConflict || !strings.Contains(err.Error(), "llm.api_key") {
		t.Fatalf("Update() error = %v, want 409 on llm.api_key", err)
	}
}

func TestFileOwnerChecksManagedFieldsOfTheTargetProvider(t *testing.T) {
	t.Setenv("OWNER_TEST_TOKEN", "resolved-token")
	// Under bedrock the api_key path is not Cloudflare's token; switching to Cloudflare makes it so.
	_, owner := writeProviderSwitchConfig(t, `
llm:
  provider: bedrock
  model: anthropic.claude
  api_key: ${OWNER_TEST_TOKEN}
  bedrock:
    region: us-east-1
`)
	provider := "cloudflare"
	token := "literal-token"
	_, err := owner.Update(context.Background(), AgentSettingsUpdate{
		LLM: LLMSettingsUpdate{LLMConfigFieldsUpdate: LLMConfigFieldsUpdate{InferenceProvider: &provider, CloudflareAPIToken: &token}},
	})
	var statusErr *StatusError
	if !errors.As(err, &statusErr) || statusErr.Status != http.StatusConflict || !strings.Contains(err.Error(), "cloudflare_api_token") {
		t.Fatalf("Update() error = %v, want 409 on cloudflare_api_token", err)
	}
}

func TestLLMProviderUsesCredentialField(t *testing.T) {
	tests := []struct {
		provider string
		field    string
		want     bool
	}{
		{"openai_codex", "api_key", true},
		{"openai_codex", "cloudflare_api_token", false},
		{"openai_codex", "bedrock_region", false},
		{"xai_oauth", "api_key", false},
		{"xai_oauth", "cloudflare_account_id", false},
		{"openai_resp", "api_key", true},
		{"openai_resp", "cloudflare_api_token", false},
		{"cloudflare", "cloudflare_api_token", true},
		{"cloudflare", "api_key", false},
		{"bedrock", "bedrock_aws_key", true},
		{"bedrock", "api_key", false},
		{"", "cloudflare_api_token", true},
		{"openai_codex", "model", true},
	}
	for _, tc := range tests {
		if got := llmProviderUsesCredentialField(tc.provider, tc.field); got != tc.want {
			t.Errorf("llmProviderUsesCredentialField(%q, %q) = %v, want %v", tc.provider, tc.field, got, tc.want)
		}
	}
}

// A placeholder whose variable is set: the switch to Codex still saves, and the Codex route it
// leaves signs in with the account instead of sending that key to ChatGPT.
func TestFileOwnerSwitchingToCodexDropsASetAPIKeyPlaceholder(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-platform")
	t.Setenv("CLOUDFLARE_API_TOKEN", "cf-token")
	unsetEnvForTest(t, "MISTER_MORPH_LLM_API_KEY")
	placeholders := "api_key: ${OPENAI_API_KEY}\n  cloudflare:\n    api_token: ${CLOUDFLARE_API_TOKEN}\n"

	checkRoute := func(t *testing.T, configPath, profile string) {
		t.Helper()
		route := resolvedRoute(t, configPath, profile)
		if route.ClientConfig.Provider != "openai_codex" {
			t.Fatalf("route provider = %q, want openai_codex", route.ClientConfig.Provider)
		}
		if route.ClientConfig.APIKey != "" || codexauth.UsesAPIKey(route.ClientConfig.Endpoint, route.ClientConfig.APIKey) {
			t.Fatalf("Codex route carries API key %q, want the account's sign-in", route.ClientConfig.APIKey)
		}
	}

	t.Run("default", func(t *testing.T) {
		configPath, owner := writeProviderSwitchConfig(t, "llm:\n"+
			"  inference_provider: openai_response_compatible\n"+
			"  provider: openai_resp\n"+
			"  endpoint: https://compatible.example.test/v1\n"+
			"  model: gpt-5.5\n"+
			"  "+placeholders)
		update := accountProviderClears()
		target := "openai_codex"
		update.InferenceProvider = &target
		if _, err := owner.Update(context.Background(), AgentSettingsUpdate{
			LLM: LLMSettingsUpdate{LLMConfigFieldsUpdate: update},
		}); err != nil {
			t.Fatalf("Update() error = %v", err)
		}
		raw := readProviderSwitchConfig(t, configPath)
		checkProviderSwitchConfig(t, raw, []string{"inference_provider: openai_codex", "api_token: ${CLOUDFLARE_API_TOKEN}"}, []string{"api_key:"})
		checkRoute(t, configPath, "")
	})

	for _, bulk := range []bool{false, true} {
		mode := "profile/single"
		if bulk {
			mode = "profile/bulk"
		}
		t.Run(mode, func(t *testing.T) {
			configPath, owner := writeProviderSwitchConfig(t, "llm:\n"+
				"  provider: openai\n"+
				"  model: gpt-main\n"+
				"  profiles:\n"+
				"    backup:\n"+
				"      inference_provider: openai_response_compatible\n"+
				"      provider: openai_resp\n"+
				"      endpoint: https://compatible.example.test/v1\n"+
				"      model: gpt-backup\n"+
				"      "+strings.ReplaceAll(placeholders, "\n  ", "\n      "))
			update := AgentSettingsUpdate{}
			if bulk {
				update.LLM.Profiles = &[]LLMProfileSettingsPayload{{
					Name:                   "backup",
					LLMConfigFieldsPayload: LLMConfigFieldsPayload{InferenceProvider: "openai_codex", Model: "gpt-next"},
				}}
			} else {
				var single LLMProfileUpdate
				if err := single.UnmarshalJSON([]byte(`{"original_name":"backup","name":"backup","inference_provider":"openai_codex","model":"gpt-next",` +
					`"endpoint":"","api_key":"","cloudflare_api_token":"","cloudflare_account_id":""}`)); err != nil {
					t.Fatal(err)
				}
				update.LLM.Profile = &single
			}
			if _, err := owner.Update(context.Background(), update); err != nil {
				t.Fatalf("Update() error = %v", err)
			}
			raw := readProviderSwitchConfig(t, configPath)
			checkProviderSwitchConfig(t, raw, []string{"inference_provider: openai_codex", "api_token: ${CLOUDFLARE_API_TOKEN}"}, []string{"api_key:"})
			checkRoute(t, configPath, "backup")
		})
	}
}

// The environment itself setting the key: a clear of it for Codex is still refused.
func TestFileOwnerSwitchingToCodexRefusesClearingAnEnvironmentKey(t *testing.T) {
	t.Setenv("MISTER_MORPH_LLM_API_KEY", "sk-environment")
	unsetEnvForTest(t, "OPENAI_API_KEY")
	_, owner := writeProviderSwitchConfig(t, `
llm:
  provider: openai_resp
  model: gpt-5.5
  api_key: ${OPENAI_API_KEY}
`)
	update := accountProviderClears()
	target := "openai_codex"
	update.InferenceProvider = &target
	_, err := owner.Update(context.Background(), AgentSettingsUpdate{LLM: LLMSettingsUpdate{LLMConfigFieldsUpdate: update}})
	var statusErr *StatusError
	if !errors.As(err, &statusErr) || statusErr.Status != http.StatusConflict || !strings.Contains(err.Error(), "llm.api_key") {
		t.Fatalf("Update() error = %v, want 409 on llm.api_key", err)
	}
}

// The environment sets the key for Codex only (Bedrock takes none), so the Console showed the key
// as an ordinary field and sends its clear with the switch: the save goes through, the clear dropped.
func TestFileOwnerSwitchingFromBedrockToCodexSavesPastAnEnvironmentKey(t *testing.T) {
	t.Setenv("MISTER_MORPH_LLM_API_KEY", "sk-environment")
	configPath, owner := writeProviderSwitchConfig(t, `
llm:
  provider: bedrock
  model: some-model
  bedrock:
    region: us-east-1
`)
	update := accountProviderClears()
	target := "openai_codex"
	update.InferenceProvider = &target
	if _, err := owner.Update(context.Background(), AgentSettingsUpdate{LLM: LLMSettingsUpdate{LLMConfigFieldsUpdate: update}}); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if got := readProviderSwitchConfig(t, configPath); !strings.Contains(got, "openai_codex") || strings.Contains(got, "sk-environment") {
		t.Fatalf("config after the switch:\n%s", got)
	}
}

// Codex on an API base of its own uses its key on purpose: the placeholder stays managed.
func TestFileOwnerCodexOnItsOwnAPIBaseKeepsItsKeyManaged(t *testing.T) {
	t.Setenv("CODEX_TEST_KEY", "sk-codex")
	_, owner := writeProviderSwitchConfig(t, `
llm:
  provider: openai_codex
  endpoint: https://codex-proxy.example.test/v1
  model: gpt-5.5
  api_key: ${CODEX_TEST_KEY}
`)
	empty := ""
	_, err := owner.Update(context.Background(), AgentSettingsUpdate{
		LLM: LLMSettingsUpdate{LLMConfigFieldsUpdate: LLMConfigFieldsUpdate{APIKey: &empty}},
	})
	var statusErr *StatusError
	if !errors.As(err, &statusErr) || statusErr.Status != http.StatusConflict || !strings.Contains(err.Error(), "llm.api_key") {
		t.Fatalf("Update() error = %v, want 409 on llm.api_key", err)
	}
}

// A placeholder only the provider switched to reads, with its variable unset, is the ordinary
// field the Console shows: a key typed in it saves.
func TestFileOwnerSwitchingFromBedrockTakesATypedKeyOverAnUnsetPlaceholder(t *testing.T) {
	unsetEnvForTest(t, "OPENAI_API_KEY")
	unsetEnvForTest(t, "MISTER_MORPH_LLM_API_KEY")
	config := `
llm:
  provider: bedrock
  model: anthropic.claude
  api_key: ${OPENAI_API_KEY}
  bedrock:
    region: us-east-1
`
	update := func() AgentSettingsUpdate {
		provider := "openai"
		endpoint := ""
		key := "sk-typed"
		return AgentSettingsUpdate{LLM: LLMSettingsUpdate{LLMConfigFieldsUpdate: LLMConfigFieldsUpdate{
			InferenceProvider: &provider, Endpoint: &endpoint, APIKey: &key,
		}}}
	}

	t.Run("unset", func(t *testing.T) {
		configPath, owner := writeProviderSwitchConfig(t, config)
		if _, err := owner.Update(context.Background(), update()); err != nil {
			t.Fatalf("Update() error = %v", err)
		}
		raw := readProviderSwitchConfig(t, configPath)
		checkProviderSwitchConfig(t, raw, []string{"inference_provider: openai"}, []string{"${OPENAI_API_KEY}"})
	})

	t.Run("set", func(t *testing.T) {
		// Once the variable is set, the placeholder does set the key the switch puts in use.
		t.Setenv("OPENAI_API_KEY", "sk-platform")
		_, owner := writeProviderSwitchConfig(t, config)
		_, err := owner.Update(context.Background(), update())
		var statusErr *StatusError
		if !errors.As(err, &statusErr) || statusErr.Status != http.StatusConflict || !strings.Contains(err.Error(), "llm.api_key") {
			t.Fatalf("Update() error = %v, want 409 on llm.api_key", err)
		}
	})
}

func TestLLMCredentialClearApplies(t *testing.T) {
	tests := []struct {
		target llmSaveTarget
		field  string
		want   bool
	}{
		{llmSaveTarget{Provider: "openai_codex"}, "api_key", true},
		{llmSaveTarget{Provider: "openai_codex", Endpoint: codexauth.DefaultAPIBase + "/"}, "api_key", true},
		{llmSaveTarget{Provider: "openai_codex", Endpoint: "https://codex-proxy.example.test/v1"}, "api_key", false},
		{llmSaveTarget{Provider: "openai_codex"}, "cloudflare_api_token", false},
		{llmSaveTarget{Provider: "xai_oauth"}, "api_key", false},
		{llmSaveTarget{Provider: "openai_resp"}, "api_key", false},
	}
	for _, tc := range tests {
		if got := llmCredentialClearApplies(tc.target, tc.field); got != tc.want {
			t.Errorf("llmCredentialClearApplies(%+v, %q) = %v, want %v", tc.target, tc.field, got, tc.want)
		}
	}
}
