package agentsettings

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

var providerSwitchPlaceholders = []struct {
	name   string
	llm    string
	keeps  string
	envVar string
}{
	{
		name:   "cloudflare token placeholder",
		llm:    "  api_key: sk-literal\n  cloudflare:\n    api_token: ${CLOUDFLARE_API_TOKEN}\n",
		keeps:  "api_token: ${CLOUDFLARE_API_TOKEN}",
		envVar: "CLOUDFLARE_API_TOKEN",
	},
	{
		name:   "api key placeholder",
		llm:    "  api_key: ${OPENAI_API_KEY}\n",
		keeps:  "api_key: ${OPENAI_API_KEY}",
		envVar: "OPENAI_API_KEY",
	},
	{
		name:   "both placeholders",
		llm:    "  api_key: ${OPENAI_API_KEY}\n  cloudflare:\n    api_token: ${CLOUDFLARE_API_TOKEN}\n    account_id: ${CLOUDFLARE_ACCOUNT_ID}\n",
		keeps:  "api_token: ${CLOUDFLARE_API_TOKEN}",
		envVar: "CLOUDFLARE_API_TOKEN",
	},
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
				if !strings.Contains(raw, tc.keeps) {
					t.Fatalf("placeholder %q was not kept:\n%s", tc.keeps, raw)
				}
				if strings.Contains(raw, "sk-literal") {
					t.Fatalf("a literal key the provider does not use was kept:\n%s", raw)
				}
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
					if !strings.Contains(raw, tc.keeps) {
						t.Fatalf("placeholder %q was not kept:\n%s", tc.keeps, raw)
					}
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
		{"openai_codex", "api_key", false},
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
