package agentsettings

import (
	"bytes"
	"context"
	"fmt"
	"github.com/quailyquaily/mistermorph/internal/rolesets"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/codexauth"
	"github.com/quailyquaily/mistermorph/internal/configstore"

	"github.com/quailyquaily/mistermorph/internal/configbootstrap"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/configrevision"
	"github.com/quailyquaily/mistermorph/internal/configsettings"
	"github.com/quailyquaily/mistermorph/internal/configutil"
	"github.com/quailyquaily/mistermorph/internal/jobconfig"
	"github.com/quailyquaily/mistermorph/internal/llmselect"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/mcphost"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/secref"
	"github.com/quailyquaily/mistermorph/internal/secretkeys"
	"github.com/quailyquaily/mistermorph/internal/skillsutil"
	"github.com/quailyquaily/mistermorph/skills"
	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"
)

const (
	llmSettingsKey    = "llm"
	skillsSettingsKey = "skills"
	toolsSettingsKey  = "tools"
	mcpSettingsKey    = "mcp"
)

var llmSecretFieldNames = []string{"api_key", "bedrock_aws_key", "bedrock_aws_secret", "bedrock_aws_session_token", "cloudflare_api_token"}

type FileSettings struct {
	LLM     LLMSettingsPayload
	Tools   ToolsSettingsPayload
	Avatars AvatarsSettingsPayload
	MCP     MCPSettingsPayload
}

type FileOwnerOptions struct {
	// RequireSecretStore prevents a failed keyring write from falling back to cleartext.
	RequireSecretStore bool
	ConfigPath         string
	Reader             Reader
	SecretSource       secref.Source
	OSStore            secref.OSStore
}

type FileOwner struct {
	requireSecretStore bool
	mu                 sync.RWMutex
	updateMu           sync.Mutex
	configPath         string
	base               *ReaderSnapshot
	reader             *ReaderSnapshot
	secretSource       secref.Source
	osStore            secref.OSStore
}

type StatusError struct {
	Status  int
	Message string
}

func (e *StatusError) Error() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Message)
}

func (e *StatusError) HTTPStatus() int {
	if e == nil || e.Status == 0 {
		return http.StatusInternalServerError
	}
	return e.Status
}

func NewFileOwner(opts FileOwnerOptions) *FileOwner {
	reader := NewReaderSnapshot(opts.Reader)
	osStore := opts.OSStore
	secretSource := opts.SecretSource
	if secretSource == nil {
		if osStore != nil {
			secretSource = secref.NewDefaultSourceWithOSStore(configutil.AWSSecretsManagerConfigFromReader(reader), osStore)
		} else {
			secretSource = configutil.SecretRefSourceFromReader(reader)
		}
	}
	return &FileOwner{
		requireSecretStore: opts.RequireSecretStore,
		configPath:         resolveFileOwnerConfigPath(opts.ConfigPath, opts.Reader),
		base:               reader,
		reader:             reader,
		secretSource:       secretSource,
		osStore:            osStore,
	}
}

func resolveFileOwnerConfigPath(explicit string, reader Reader) string {
	configPath := strings.TrimSpace(explicit)
	if configPath == "" && reader != nil {
		configPath = strings.TrimSpace(reader.ConfigFileUsed())
		if configPath == "" {
			configPath = strings.TrimSpace(reader.GetString("config"))
		}
	}
	if configPath == "" {
		configPath = pathutil.DefaultConfigPath()
	}
	return pathutil.ExpandHomePath(configPath)
}

func (o *FileOwner) CurrentReader() Reader {
	if o == nil {
		return nil
	}
	o.mu.RLock()
	defer o.mu.RUnlock()
	return o.reader
}

func (o *FileOwner) ConfigPath() string {
	if o == nil {
		return ""
	}
	return o.configPath
}

func (o *FileOwner) LoadCandidate() (Reader, error) {
	if o == nil {
		return nil, fmt.Errorf("agent settings owner is nil")
	}
	fileReader := viper.New()
	configdefaults.Apply(fileReader)
	fileReader.SetEnvPrefix("MISTER_MORPH")
	fileReader.SetEnvKeyReplacer(strings.NewReplacer("-", "_", ".", "_"))
	fileReader.AutomaticEnv()
	configPath := strings.TrimSpace(o.configPath)
	if configPath != "" {
		fileReader.SetConfigFile(configPath)
		if err := configutil.ReadExpandedConfigWithSource(fileReader, configPath, o.secretSource, nil); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		fileReader.Set("config", configPath)
	}

	reader := viper.New()
	configdefaults.Apply(reader)
	if o.base != nil {
		if err := reader.MergeConfigMap(o.base.AllSettings()); err != nil {
			return nil, err
		}
	}
	fileSettings := fileReader.AllSettings()
	for _, key := range []string{llmSettingsKey, skillsSettingsKey, toolsSettingsKey, mcpSettingsKey} {
		if value, ok := fileSettings[key]; ok {
			reader.Set(key, value)
		}
	}
	if configPath != "" {
		reader.Set("config", configPath)
	}
	// reader holds the base's settings as one layer: which of them the config holds is what the
	// base says, and for the sections read anew, what the file says.
	return NewReaderSnapshot(reader).withConfigLayerOf(o.base, NewReaderSnapshot(fileReader).config,
		llmSettingsKey, skillsSettingsKey, toolsSettingsKey, mcpSettingsKey), nil
}

func (o *FileOwner) ReplaceReader(reader Reader) {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.reader = NewReaderSnapshot(reader)
	o.mu.Unlock()
}

func (o *FileOwner) View(ctx context.Context) (AgentSettingsView, error) {
	if o == nil {
		return AgentSettingsView{}, fmt.Errorf("agent settings owner is nil")
	}
	snapshot, err := configrevision.Read(o.configPath)
	if err != nil {
		return AgentSettingsView{}, err
	}
	configExists, configSource, err := inspectAgentSettingsConfigSource(o.configPath)
	if err != nil {
		return AgentSettingsView{}, err
	}
	configValid := true
	settings, err := readFileSettingsWithSource(o.configPath, o.secretSource)
	if err != nil {
		if !isInvalidConfigYAMLError(err) {
			return AgentSettingsView{}, err
		}
		settings, err = defaultAgentSettingsPayload()
		if err != nil {
			return AgentSettingsView{}, err
		}
		configSource = "defaults"
		configValid = false
	}
	doc := configbootstrap.NewEmptyDocument()
	if configValid {
		doc, err = loadYAMLDocument(o.configPath)
		if err != nil {
			return AgentSettingsView{}, err
		}
	}
	runtimeLLM, err := settingsFromRuntimeReader(o.CurrentReader())
	if err != nil {
		return AgentSettingsView{}, err
	}
	settings, envManaged, secretFields := buildAgentSettingsResponseView(settings, doc, runtimeLLM)
	configView, err := configsettings.View(snapshot.Data, configsettings.AgentFields())
	if err != nil {
		if configValid {
			return AgentSettingsView{}, err
		}
		configView, err = configsettings.View(nil, configsettings.AgentFields())
		if err != nil {
			return AgentSettingsView{}, err
		}
	}
	skills, err := buildAgentSkillsSettingsResponse(o.configPath, configValid, o.secretSource, o.runtimeFileStateDir())
	if err != nil {
		return AgentSettingsView{}, err
	}
	view := AgentSettingsView{
		LLM:            settings.LLM,
		EnvManaged:     envManaged,
		SecretFields:   secretFields,
		Skills:         skills,
		Tools:          settings.Tools,
		Avatars:        settings.Avatars,
		MCP:            settings.MCP,
		ConfigPath:     o.configPath,
		ConfigExists:   configExists,
		ConfigValid:    configValid,
		ConfigSource:   configSource,
		ReadOnly:       false,
		ConfigRevision: snapshot.Revision,
		ConfigValues:   configView.Values,
		FieldStates:    configView.FieldStates,
	}
	if err := viewRoleSets(ctx, roleSetStore(o.CurrentReader()), &view); err != nil {
		return AgentSettingsView{}, err
	}
	return view, nil
}

func (o *FileOwner) Update(ctx context.Context, update AgentSettingsUpdate) (AgentSettingsView, error) {
	if o == nil {
		return AgentSettingsView{}, fmt.Errorf("agent settings owner is nil")
	}
	o.updateMu.Lock()
	defer o.updateMu.Unlock()
	snapshot, err := configrevision.Read(o.configPath)
	if err != nil {
		return AgentSettingsView{}, err
	}
	if expected := strings.TrimSpace(update.ConfigRevision); expected != "" && expected != snapshot.Revision {
		return AgentSettingsView{}, &StatusError{Status: http.StatusConflict, Message: "config changed; reload settings and try again"}
	}
	previousDoc, err := loadYAMLDocument(o.configPath)
	if err != nil && !os.IsNotExist(err) {
		return AgentSettingsView{}, err
	}
	previousSecretIDs := secref.OSSecretIDsInYAML(previousDoc)
	if err := protectManagedFields(o.configPath, o.CurrentReader(), o.secretSource, &update); err != nil {
		return AgentSettingsView{}, err
	}
	newSecretIDs, err := o.prepareLLMSecretUpdates(ctx, &update)
	if err != nil {
		return AgentSettingsView{}, err
	}
	configUpdate := configsettings.Update{Changes: update.ConfigChanges, Reset: update.Reset}
	protectedIDs, protectErr := configsettings.ProtectSecrets(ctx, &configUpdate, configsettings.AgentFields(), o.osStore)
	if protectErr != nil {
		slog.Warn("os_secret_store_write_failed", "scope", "agent_settings", "error", protectErr)
	} else {
		newSecretIDs = append(newSecretIDs, protectedIDs...)
	}
	committed := false
	defer func() {
		if !committed {
			secref.DeleteOSSecrets(ctx, o.osStore, newSecretIDs)
		}
	}()
	serialized, err := marshalFileSettingsUpdateWithSource(o.configPath, update, o.secretSource)
	if err != nil {
		return AgentSettingsView{}, &StatusError{Status: http.StatusBadRequest, Message: err.Error()}
	}
	if len(configUpdate.Changes) > 0 || len(configUpdate.Reset) > 0 {
		serialized, err = configsettings.Apply(serialized, configUpdate, configsettings.AgentFields())
		if err != nil {
			return AgentSettingsView{}, &StatusError{Status: http.StatusBadRequest, Message: err.Error()}
		}
	}
	// The role sets as this save leaves them, and the sets the two kinds are put on: a kind is
	// never put on a set that is not there.
	roleStore := roleSetStore(o.CurrentReader())
	roleSets, err := roleStore.List(ctx)
	if err != nil {
		return AgentSettingsView{}, err
	}
	previousRoleSets := roleSets
	if update.RoleSets != nil {
		roleSets, err = rolesets.Normalize(*update.RoleSets)
		if err != nil {
			return AgentSettingsView{}, &StatusError{Status: http.StatusBadRequest, Message: err.Error()}
		}
		// The plugins' sets are there whatever the save lists, and can be picked.
		roleSets = append(roleSets, roleStore.PluginSets()...)
	}
	if err := checkRoleSetPicks(serialized, snapshot.Data, roleSets, previousRoleSets); err != nil {
		return AgentSettingsView{}, &StatusError{Status: http.StatusBadRequest, Message: err.Error()}
	}
	effectiveLLM, err := resolveAgentSettingsLLMFromReader(o.CurrentReader(), update.LLM)
	if err != nil {
		return AgentSettingsView{}, err
	}
	if _, err := validateAgentConfigDocumentWithStateDir(serialized, effectiveLLM, skillsLoadFromConfigFile(o.configPath), o.runtimeFileStateDir()); err != nil {
		return AgentSettingsView{}, &StatusError{Status: http.StatusBadRequest, Message: err.Error()}
	}
	if err := os.MkdirAll(filepath.Dir(o.configPath), 0o755); err != nil {
		return AgentSettingsView{}, err
	}
	// The sets first: a pick that names a set the config write then misses reads as no pick, and
	// the other way round would leave the config naming a set that is not there.
	if update.RoleSets != nil {
		if _, err := roleStore.Replace(ctx, roleSets); err != nil {
			return AgentSettingsView{}, err
		}
	}
	if err := configstore.WriteFileBy(o.configPath, serialized, configstore.ByConsole); err != nil {
		return AgentSettingsView{}, err
	}
	committed = true
	view, err := o.persistedView(serialized)
	if err != nil {
		return AgentSettingsView{}, err
	}
	if err := viewRoleSets(ctx, roleStore, &view); err != nil {
		return AgentSettingsView{}, err
	}
	additionalModes := []configsettings.ApplyMode(nil)
	if hasStructuredAgentSettingsUpdate(update) {
		additionalModes = append(additionalModes, configsettings.ApplyNextGeneration)
	}
	applyResult := configsettings.ResultForUpdate(
		configUpdate,
		configsettings.AgentFields(),
		[]string{"agent"},
		additionalModes...,
	)
	view.ApplyMode = applyResult.ApplyMode
	view.ApplyStatus = applyResult.ApplyStatus
	view.RestartTargets = applyResult.RestartTargets
	doc, err := configbootstrap.LoadDocumentBytes(serialized)
	if err != nil {
		return AgentSettingsView{}, err
	}
	if reader := o.CurrentReader(); reader != nil {
		ledger := secretkeys.LedgerPath(reader.GetString("file_state_dir"))
		if _, err := secretkeys.Sync(ledger, secretkeys.Collect(previousDoc), secretkeys.Collect(doc), time.Now()); err != nil {
			slog.Warn("secret_keys_ledger_failed", "scope", "agent_settings", "error", err)
		}
	}
	currentSecretIDs := secref.OSSecretIDsInYAML(doc)
	if o.osStore != nil {
		for id := range previousSecretIDs {
			if !currentSecretIDs[id] {
				_ = o.osStore.Delete(ctx, id)
			}
		}
	}
	return view, nil
}

func hasStructuredAgentSettingsUpdate(update AgentSettingsUpdate) bool {
	llm := update.LLM
	fields := llm.LLMConfigFieldsUpdate
	return fields.InferenceProvider != nil || fields.Provider != nil || fields.Endpoint != nil ||
		fields.Model != nil || fields.ContextWindowTokens != nil || fields.SupportsImageParts != nil ||
		fields.Headers != nil || fields.CacheTTL != nil || fields.CacheKeyPrefix != nil ||
		fields.RequestTimeout != nil || fields.Temperature != nil || fields.ReasoningBudgetTokens != nil ||
		fields.APIKey != nil || fields.AzureDeployment != nil || fields.BedrockAWSKey != nil ||
		fields.BedrockAWSSecret != nil || fields.BedrockAWSSessionToken != nil || fields.BedrockAWSProfile != nil ||
		fields.BedrockRegion != nil || fields.BedrockModelARN != nil || fields.CloudflareAPIToken != nil ||
		fields.CloudflareAccountID != nil || fields.ReasoningEffort != nil || fields.ToolsEmulationMode != nil ||
		llm.Profiles != nil || llm.FallbackProfiles != nil || llm.Profile != nil || llm.DeleteProfile != nil ||
		update.Skills != nil || update.Tools != nil || update.Avatars != nil || update.MCP != nil || update.RoleSets != nil
}

func (o *FileOwner) prepareLLMSecretUpdates(ctx context.Context, update *AgentSettingsUpdate) ([]string, error) {
	if o == nil || update == nil {
		return nil, nil
	}
	if profile := update.LLM.Profile; profile != nil && strings.TrimSpace(profile.CopySecretFrom) != "" && strings.TrimSpace(profile.OriginalName) == "" {
		doc, err := loadYAMLDocument(o.configPath)
		if err != nil {
			return nil, err
		}
		fillCopiedLLMProfileSecrets(agentSettingsYAMLLLMNode(doc), profile)
	}
	if o.osStore == nil {
		return nil, nil
	}
	doc, err := loadYAMLDocument(o.configPath)
	if err != nil {
		return nil, err
	}
	current, err := readFileSettingsWithSource(o.configPath, o.secretSource)
	if err != nil {
		return nil, err
	}
	llmNode := agentSettingsYAMLLLMNode(doc)
	fields := []struct {
		name  string
		value **string
	}{
		{name: "api_key", value: &update.LLM.APIKey},
		{name: "bedrock_aws_key", value: &update.LLM.BedrockAWSKey},
		{name: "bedrock_aws_secret", value: &update.LLM.BedrockAWSSecret},
		{name: "bedrock_aws_session_token", value: &update.LLM.BedrockAWSSessionToken},
		{name: "cloudflare_api_token", value: &update.LLM.CloudflareAPIToken},
	}
	updates := make([]llmSecretUpdate, 0, len(fields))
	for _, field := range fields {
		if field.value == nil || *field.value == nil {
			continue
		}
		value := **field.value
		updates = append(updates, llmSecretUpdate{
			name: field.name, configKey: llmSecretConfigKey("llm", field.name), value: &value, target: field.value,
		})
	}
	if update.LLM.Profile != nil {
		profile := update.LLM.Profile
		currentName := firstNonEmpty(profile.OriginalName, profile.Name)
		profilesNode := configbootstrap.FindMappingValue(llmNode, "profiles")
		profileNode := configbootstrap.FindMappingValue(profilesNode, currentName)
		provider := profile.Provider
		for _, currentProfile := range current.LLM.Profiles {
			if strings.EqualFold(strings.TrimSpace(currentProfile.Name), strings.TrimSpace(currentName)) {
				provider = currentProfile.Provider
				break
			}
		}
		updates = append(updates,
			llmSecretUpdate{node: profileNode, provider: provider, name: "api_key", configKey: llmSecretConfigKey("llm.profiles."+strings.TrimSpace(profile.Name), "api_key"), value: &profile.APIKey, preserveExisting: !profile.secretFieldProvided("api_key", profile.APIKey)},
			llmSecretUpdate{node: profileNode, provider: provider, name: "bedrock_aws_key", configKey: llmSecretConfigKey("llm.profiles."+strings.TrimSpace(profile.Name), "bedrock_aws_key"), value: &profile.BedrockAWSKey, preserveExisting: !profile.secretFieldProvided("bedrock_aws_key", profile.BedrockAWSKey)},
			llmSecretUpdate{node: profileNode, provider: provider, name: "bedrock_aws_secret", configKey: llmSecretConfigKey("llm.profiles."+strings.TrimSpace(profile.Name), "bedrock_aws_secret"), value: &profile.BedrockAWSSecret, preserveExisting: !profile.secretFieldProvided("bedrock_aws_secret", profile.BedrockAWSSecret)},
			llmSecretUpdate{node: profileNode, provider: provider, name: "bedrock_aws_session_token", configKey: llmSecretConfigKey("llm.profiles."+strings.TrimSpace(profile.Name), "bedrock_aws_session_token"), value: &profile.BedrockAWSSessionToken, preserveExisting: !profile.secretFieldProvided("bedrock_aws_session_token", profile.BedrockAWSSessionToken)},
			llmSecretUpdate{node: profileNode, provider: provider, name: "cloudflare_api_token", configKey: llmSecretConfigKey("llm.profiles."+strings.TrimSpace(profile.Name), "cloudflare_api_token"), value: &profile.CloudflareAPIToken, preserveExisting: !profile.secretFieldProvided("cloudflare_api_token", profile.CloudflareAPIToken)},
		)
	}
	if update.LLM.Profiles != nil {
		profilesNode := configbootstrap.FindMappingValue(llmNode, "profiles")
		for i := range *update.LLM.Profiles {
			profile := &(*update.LLM.Profiles)[i]
			profileNode := configbootstrap.FindMappingValue(profilesNode, strings.TrimSpace(profile.Name))
			provider := profile.Provider
			for _, currentProfile := range current.LLM.Profiles {
				if strings.EqualFold(strings.TrimSpace(currentProfile.Name), strings.TrimSpace(profile.Name)) {
					provider = currentProfile.Provider
					break
				}
			}
			updates = append(updates,
				llmSecretUpdate{node: profileNode, provider: provider, name: "api_key", configKey: llmSecretConfigKey("llm.profiles."+strings.TrimSpace(profile.Name), "api_key"), value: &profile.APIKey, preserveExisting: true},
				llmSecretUpdate{node: profileNode, provider: provider, name: "bedrock_aws_key", configKey: llmSecretConfigKey("llm.profiles."+strings.TrimSpace(profile.Name), "bedrock_aws_key"), value: &profile.BedrockAWSKey, preserveExisting: true},
				llmSecretUpdate{node: profileNode, provider: provider, name: "bedrock_aws_secret", configKey: llmSecretConfigKey("llm.profiles."+strings.TrimSpace(profile.Name), "bedrock_aws_secret"), value: &profile.BedrockAWSSecret, preserveExisting: true},
				llmSecretUpdate{node: profileNode, provider: provider, name: "bedrock_aws_session_token", configKey: llmSecretConfigKey("llm.profiles."+strings.TrimSpace(profile.Name), "bedrock_aws_session_token"), value: &profile.BedrockAWSSessionToken, preserveExisting: true},
				llmSecretUpdate{node: profileNode, provider: provider, name: "cloudflare_api_token", configKey: llmSecretConfigKey("llm.profiles."+strings.TrimSpace(profile.Name), "cloudflare_api_token"), value: &profile.CloudflareAPIToken, preserveExisting: true},
			)
		}
	}
	newSecretIDs, err := o.storeLLMSecretUpdates(ctx, updates)
	if err != nil {
		if o.requireSecretStore {
			return nil, fmt.Errorf("save model credential in system secret store: %w", err)
		}
		slog.Warn("os_secret_store_write_failed", "scope", "agent_settings", "error", err)
		return nil, nil
	}
	return newSecretIDs, nil
}

// llmProfileCopySourceDefault is the CopySecretFrom value that names the default model.
const llmProfileCopySourceDefault = "default"

// fillCopiedLLMProfileSecrets gives a new profile the secrets of the one it was duplicated from
// (profile.CopySecretFrom): each secret field the update does not provide takes the source's raw
// config.yaml value. A reference is saved as it is, so both share the stored secret; a plain value
// is then handled like a typed one. A provided field, an empty one too, is left alone.
func fillCopiedLLMProfileSecrets(llmNode *yaml.Node, profile *LLMProfileUpdate) {
	if llmNode == nil || profile == nil {
		return
	}
	source := strings.TrimSpace(profile.CopySecretFrom)
	sourceNode := llmNode
	if source != llmProfileCopySourceDefault {
		sourceNode = configbootstrap.FindMappingValue(configbootstrap.FindMappingValue(llmNode, "profiles"), source)
	}
	if sourceNode == nil || sourceNode.Kind != yaml.MappingNode {
		return
	}
	// The source's own provider decides where its secrets sit (Cloudflare, Bedrock).
	scalar := func(key string) string {
		if node := configbootstrap.FindMappingValue(sourceNode, key); node != nil && node.Kind == yaml.ScalarNode {
			return strings.TrimSpace(node.Value)
		}
		return ""
	}
	sourceFields := ResolveInferenceProviderSettingsFields(LLMConfigFieldsPayload{
		InferenceProvider: scalar("inference_provider"),
		Provider:          scalar("provider"),
		Endpoint:          scalar("endpoint"),
	})
	provider := firstNonEmpty(strings.TrimSpace(sourceFields.Provider), strings.TrimSpace(sourceFields.InferenceProvider))
	fields := []struct {
		name  string
		value *string
	}{
		{name: "api_key", value: &profile.APIKey},
		{name: "bedrock_aws_key", value: &profile.BedrockAWSKey},
		{name: "bedrock_aws_secret", value: &profile.BedrockAWSSecret},
		{name: "bedrock_aws_session_token", value: &profile.BedrockAWSSessionToken},
		{name: "cloudflare_api_token", value: &profile.CloudflareAPIToken},
	}
	for _, field := range fields {
		if profile.secretFieldProvided(field.name, *field.value) {
			continue
		}
		for _, node := range agentSettingsYAMLFieldNodes(sourceNode, provider, field.name) {
			if node.Kind != yaml.ScalarNode || strings.TrimSpace(node.Value) == "" {
				continue
			}
			*field.value = strings.TrimSpace(node.Value)
			break
		}
	}
}

type llmSecretUpdate struct {
	node             *yaml.Node
	provider         string
	name             string
	configKey        string
	value            *string
	target           **string
	preserveExisting bool
}

func (o *FileOwner) storeLLMSecretUpdates(
	ctx context.Context,
	updates []llmSecretUpdate,
) ([]string, error) {
	type replacement struct {
		update llmSecretUpdate
		value  string
	}
	var newSecretIDs []string
	var replacements []replacement
	for _, update := range updates {
		value := strings.TrimSpace(*update.value)
		if value == "" {
			if update.preserveExisting {
				if id := osSecretIDFromYAML(update.node, update.provider, update.name); id != "" {
					*update.value = secref.OSSecretRef(id)
				}
			}
			continue
		}
		if isSecretReference(value) {
			continue
		}
		id, err := secref.NewOSSecretID()
		if err != nil {
			secref.DeleteOSSecrets(ctx, o.osStore, newSecretIDs)
			return nil, fmt.Errorf("%s: %w", update.name, err)
		}
		if err := o.osStore.Put(ctx, id, update.configKey, []byte(value)); err != nil {
			secref.DeleteOSSecrets(ctx, o.osStore, newSecretIDs)
			return nil, fmt.Errorf("%s: %w", update.name, err)
		}
		newSecretIDs = append(newSecretIDs, id)
		replacements = append(replacements, replacement{update: update, value: secref.OSSecretRef(id)})
	}
	for _, replacement := range replacements {
		if replacement.update.target != nil {
			value := replacement.value
			*replacement.update.target = &value
		} else {
			*replacement.update.value = replacement.value
		}
	}
	return newSecretIDs, nil
}

func llmSecretConfigKey(prefix, field string) string {
	suffix := field
	switch field {
	case "bedrock_aws_key":
		suffix = "bedrock.aws_key"
	case "bedrock_aws_secret":
		suffix = "bedrock.aws_secret"
	case "bedrock_aws_session_token":
		suffix = "bedrock.aws_session_token"
	case "cloudflare_api_token":
		suffix = "cloudflare.api_token"
	}
	return prefix + "." + suffix
}

func isSecretReference(value string) bool {
	_, ok := secref.ParseSingleRef(value)
	return ok
}

func osSecretIDFromYAML(node *yaml.Node, provider, field string) string {
	for _, current := range agentSettingsYAMLFieldNodes(node, provider, field) {
		ref, ok := secref.ParseSingleRef(strings.TrimSpace(current.Value))
		if ok && ref.Kind == secref.RefKindOS {
			return ref.SecretID
		}
	}
	return ""
}

func (o *FileOwner) runtimeFileStateDir() string {
	if o == nil {
		return ""
	}
	if r := o.CurrentReader(); r != nil {
		return strings.TrimSpace(r.GetString("file_state_dir"))
	}
	return ""
}

func (o *FileOwner) persistedView(serialized []byte) (AgentSettingsView, error) {
	expanded, err := readExpandedAgentSettingsConfigWithSource(o.configPath, o.secretSource)
	if err != nil {
		return AgentSettingsView{}, err
	}
	if stateDir := o.runtimeFileStateDir(); stateDir != "" {
		expanded.SetDefault("file_state_dir", stateDir)
	}
	next, err := readAgentSettingsFromReader(expanded)
	if err != nil {
		return AgentSettingsView{}, err
	}
	doc, err := configbootstrap.LoadDocumentBytes(serialized)
	if err != nil {
		return AgentSettingsView{}, err
	}
	current, err := settingsFromRuntimeReader(o.CurrentReader())
	if err != nil {
		return AgentSettingsView{}, err
	}
	next, envManaged, secretFields := buildAgentSettingsResponseView(next, doc, current)
	configView, err := configsettings.View(serialized, configsettings.AgentFields())
	if err != nil {
		return AgentSettingsView{}, err
	}
	skills, err := buildAgentSkillsSettingsPayloadFromReader(expanded)
	if err != nil {
		return AgentSettingsView{}, err
	}
	return AgentSettingsView{
		LLM:            next.LLM,
		EnvManaged:     envManaged,
		SecretFields:   secretFields,
		Skills:         skills,
		Tools:          next.Tools,
		Avatars:        next.Avatars,
		MCP:            mcpSettingsFromDocument(doc),
		ConfigPath:     o.configPath,
		ConfigExists:   true,
		ConfigValid:    true,
		ConfigSource:   "config",
		ReadOnly:       false,
		ConfigRevision: configrevision.Saved(o.configPath, serialized),
		ConfigValues:   configView.Values,
		FieldStates:    configView.FieldStates,
	}, nil
}

func protectManagedFields(configPath string, reader Reader, source secref.Source, update *AgentSettingsUpdate) error {
	if update == nil {
		return nil
	}
	doc, err := loadYAMLDocument(configPath)
	if err != nil {
		if isInvalidConfigYAMLError(err) {
			return nil
		}
		return err
	}
	current, err := readFileSettingsWithSource(configPath, source)
	if err != nil {
		if !isInvalidConfigYAMLError(err) {
			return err
		}
		current, err = defaultAgentSettingsPayload()
		if err != nil {
			return err
		}
	}
	llmNode := agentSettingsYAMLLLMNode(doc)
	// The managed fields are those of the provider saved before and of the one the save switches to.
	currentProvider := strings.TrimSpace(current.LLM.Provider)
	targetProvider := llmUpdateTargetProvider(currentProvider, &update.LLM.LLMConfigFieldsUpdate)
	if field, ok := CurrentEnvManaged(currentProvider).LLM["provider"]; ok && strings.TrimSpace(field.Value) != "" {
		// The environment sets the provider: a save cannot switch it.
		currentProvider = strings.TrimSpace(field.Value)
		targetProvider = currentProvider
	}
	// A field set by the environment itself stays as it is; one that config.yaml points at a
	// variable or AWS secret may be pointed at another key instead.
	fromEnvironment := map[string]bool{}
	managedFor := func(provider string) map[string]EnvManagedField {
		envFields := CurrentEnvManaged(provider).LLM
		for name := range envFields {
			fromEnvironment[name] = true
		}
		fields := current.LLM.LLMConfigFieldsPayload
		fields.Provider = provider
		return applyAgentSettingsYAMLEnvManaged(&fields, envFields, llmNode, provider)
	}
	// The managed fields of the provider saved before are those the Console shows as managed. A
	// field only the provider switched to takes from outside is one the Console showed as an
	// ordinary field: it counts only when something does set it.
	managed := managedFor(currentProvider)
	// A field of the target's the environment sets, which the Console showed as an ordinary field:
	// the Console cannot know to leave it out of the clears a switch sends.
	shownOrdinary := map[string]bool{}
	if targetProvider != currentProvider {
		targetFields := managedFieldsInEffect(managedFor(targetProvider))
		for name, field := range targetFields {
			if _, shown := managed[name]; !shown && field.FromEnvironment {
				shownOrdinary[name] = true
			}
		}
		managed = mergeManagedFieldSets(mergeManagedFieldSets(nil, managed), targetFields)
	}
	endpoint := current.LLM.Endpoint
	if update.LLM.Endpoint != nil {
		endpoint = *update.LLM.Endpoint
	}
	if field, ok := CurrentEnvManaged(targetProvider).LLM["endpoint"]; ok {
		endpoint = field.Value
	}
	target := llmSaveTarget{Provider: targetProvider, Endpoint: endpoint}
	if err := protectManagedLLMConfigUpdate(&update.LLM.LLMConfigFieldsUpdate, managed, "llm", target, fromEnvironment, shownOrdinary); err != nil {
		return err
	}
	profiles, managedProfiles := buildAgentSettingsProfileResponseView(current.LLM.Profiles, llmNode)
	profilesNode := configbootstrap.FindMappingValue(llmNode, "profiles")
	profileByName := make(map[string]LLMProfileSettingsPayload, len(profiles))
	for _, profile := range profiles {
		profileByName[strings.ToLower(strings.TrimSpace(profile.Name))] = profile
	}
	// protectProfile checks a profile saved over the current one called name, with the managed
	// fields of its provider now and of the one it switches to.
	protectProfile := func(name string, next *LLMProfileSettingsPayload) error {
		currentProfile, exists := profileByName[strings.ToLower(strings.TrimSpace(name))]
		if !exists {
			return nil
		}
		managedFields := managedProfileFields(managedProfiles, currentProfile.Name)
		currentProfileProvider := strings.TrimSpace(ResolveInferenceProviderSettingsFields(currentProfile.LLMConfigFieldsPayload).Provider)
		provider := firstNonEmpty(strings.TrimSpace(ResolveInferenceProviderSettingsFields(next.LLMConfigFieldsPayload).Provider), currentProfileProvider)
		if profileNode := configbootstrap.FindMappingValue(profilesNode, currentProfile.Name); profileNode != nil && provider != currentProfileProvider {
			fields := currentProfile.LLMConfigFieldsPayload
			fields.Provider = provider
			targetFields := managedFieldsInEffect(applyAgentSettingsYAMLEnvManaged(&fields, nil, profileNode, provider))
			managedFields = mergeManagedFieldSets(mergeManagedFieldSets(nil, managedFields), targetFields)
		}
		if len(managedFields) == 0 {
			return nil
		}
		target := llmSaveTarget{Provider: provider, Endpoint: next.Endpoint}
		return protectManagedLLMProfileUpdate(next, managedFields, "llm.profiles."+currentProfile.Name, target)
	}
	if update.LLM.Profile != nil {
		name := firstNonEmpty(update.LLM.Profile.OriginalName, update.LLM.Profile.Name)
		if err := protectProfile(name, &update.LLM.Profile.LLMProfileSettingsPayload); err != nil {
			return err
		}
	}
	if update.LLM.DeleteProfile != nil {
		name := strings.TrimSpace(*update.LLM.DeleteProfile)
		if managedFields := managedProfileFields(managedProfiles, name); len(managedFields) > 0 {
			return managedFieldDeletionError("llm.profiles."+name, managedFields)
		}
	}
	if update.LLM.Profiles != nil {
		incoming := make(map[string]int, len(*update.LLM.Profiles))
		for i, profile := range *update.LLM.Profiles {
			incoming[strings.ToLower(strings.TrimSpace(profile.Name))] = i
		}
		for _, currentProfile := range profiles {
			index, exists := incoming[strings.ToLower(strings.TrimSpace(currentProfile.Name))]
			if !exists {
				if managedFields := managedProfileFields(managedProfiles, currentProfile.Name); len(managedFields) > 0 {
					return managedFieldDeletionError("llm.profiles."+currentProfile.Name, managedFields)
				}
				continue
			}
			if err := protectProfile(currentProfile.Name, &(*update.LLM.Profiles)[index]); err != nil {
				return err
			}
		}
	}
	return nil
}

// llmUpdateTargetProvider is the provider a save leaves in place: the one it switches to, or
// current when it names none.
func llmUpdateTargetProvider(current string, update *LLMConfigFieldsUpdate) string {
	if update == nil {
		return current
	}
	fields := LLMConfigFieldsPayload{Provider: current}
	if update.Provider != nil && strings.TrimSpace(*update.Provider) != "" {
		fields.Provider = strings.TrimSpace(*update.Provider)
	}
	if update.InferenceProvider != nil && strings.TrimSpace(*update.InferenceProvider) != "" {
		fields.InferenceProvider = strings.TrimSpace(*update.InferenceProvider)
	}
	return firstNonEmpty(strings.TrimSpace(ResolveInferenceProviderSettingsFields(fields).Provider), current)
}

// mergeManagedFieldSets adds to first the fields of second it does not name.
func mergeManagedFieldSets(first, second map[string]EnvManagedField) map[string]EnvManagedField {
	if len(second) == 0 {
		return first
	}
	if first == nil {
		first = make(map[string]EnvManagedField, len(second))
	}
	for name, field := range second {
		if _, ok := first[name]; !ok {
			first[name] = field
		}
	}
	return first
}

// managedFieldsInEffect keeps of fields those something sets now: the environment, or a ${ENV}
// placeholder whose variable exists. An unset placeholder, or an AWS Secrets Manager reference the
// check cannot look up, is left out.
func managedFieldsInEffect(fields map[string]EnvManagedField) map[string]EnvManagedField {
	var out map[string]EnvManagedField
	for name, field := range fields {
		envName := strings.TrimSpace(field.EnvName)
		if envName == "" || strings.TrimSpace(field.Source) != "" {
			continue
		}
		if _, ok := os.LookupEnv(envName); !ok {
			continue
		}
		if out == nil {
			out = map[string]EnvManagedField{}
		}
		out[name] = field
	}
	return out
}

// llmSaveTarget is the provider a save leaves in place and the API base it gives it.
type llmSaveTarget struct {
	Provider string
	Endpoint string
}

// llmProviderUsesCredentialField reports whether provider takes its credentials from field. A
// provider signing in with an account takes none of them, but Codex sends a key it is given in
// place of the sign-in; an unknown provider is taken to use them all.
func llmProviderUsesCredentialField(provider, field string) bool {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		return true
	}
	switch field {
	case "api_key":
		switch provider {
		case "cloudflare", "bedrock", "xai_oauth":
			return false
		}
		return true
	case "cloudflare_api_token", "cloudflare_account_id":
		return provider == "cloudflare"
	case "bedrock_aws_key", "bedrock_aws_secret", "bedrock_aws_session_token", "bedrock_aws_profile", "bedrock_region", "bedrock_model_arn":
		return provider == "bedrock"
	}
	return true
}

// llmCredentialClearApplies reports whether a clear of field, which config.yaml takes from a
// placeholder, is written for target. Codex on its own API base sends any key it holds there in
// place of the account's sign-in, so a placeholder kept would send, once its variable is set, a
// platform key to ChatGPT: the clear removes it. With an API base of its own, the key is Codex's
// on purpose, and stays managed.
func llmCredentialClearApplies(target llmSaveTarget, field string) bool {
	if field != "api_key" || !strings.EqualFold(strings.TrimSpace(target.Provider), "openai_codex") {
		return false
	}
	endpoint := strings.TrimRight(strings.TrimSpace(target.Endpoint), "/")
	return endpoint == "" || strings.EqualFold(endpoint, codexauth.DefaultAPIBase)
}

// protectManagedLLMProfileUpdate checks a profile saved whole. A clear the check drops keeps the
// field as config.yaml has it, since a profile writes every field it carries.
func protectManagedLLMProfileUpdate(profile *LLMProfileSettingsPayload, managed map[string]EnvManagedField, prefix string, target llmSaveTarget) error {
	update := llmProfileSettingsAsUpdate(*profile)
	if err := protectManagedLLMConfigUpdate(&update, managed, prefix, target, nil, nil); err != nil {
		return err
	}
	for _, item := range []struct {
		name    string
		dropped bool
		value   *string
	}{
		{name: "api_key", dropped: update.APIKey == nil, value: &profile.APIKey},
		{name: "bedrock_aws_key", dropped: update.BedrockAWSKey == nil, value: &profile.BedrockAWSKey},
		{name: "bedrock_aws_secret", dropped: update.BedrockAWSSecret == nil, value: &profile.BedrockAWSSecret},
		{name: "bedrock_region", dropped: update.BedrockRegion == nil, value: &profile.BedrockRegion},
		{name: "bedrock_model_arn", dropped: update.BedrockModelARN == nil, value: &profile.BedrockModelARN},
		{name: "cloudflare_api_token", dropped: update.CloudflareAPIToken == nil, value: &profile.CloudflareAPIToken},
		{name: "cloudflare_account_id", dropped: update.CloudflareAccountID == nil, value: &profile.CloudflareAccountID},
	} {
		if field, ok := managed[item.name]; ok && item.dropped && strings.TrimSpace(*item.value) == "" {
			*item.value = field.RawValue
		}
	}
	return nil
}

func managedProfileFields(profiles map[string]map[string]EnvManagedField, name string) map[string]EnvManagedField {
	name = strings.TrimSpace(name)
	for profileName, fields := range profiles {
		if strings.EqualFold(strings.TrimSpace(profileName), name) {
			return fields
		}
	}
	return nil
}

func managedFieldDeletionError(prefix string, managed map[string]EnvManagedField) error {
	fields := make([]string, 0, len(managed))
	for field := range managed {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	if len(fields) == 0 {
		return nil
	}
	field := managed[fields[0]]
	return managedFieldConflictError(prefix, fields[0], field)
}

// protectManagedLLMConfigUpdate rejects changing a field config.yaml takes from the environment or
// AWS Secrets Manager. A secret field may still be pointed at another key's reference (the secret
// picker), unless fromEnvironment names it: the environment then sets it whatever config.yaml says.
// A clear of a credential field target's provider does not use is dropped: the field stays as it
// is, which does no harm under that provider. A clear llmCredentialClearApplies names is written,
// unless the environment sets the field. A clear of a field shownOrdinary names is dropped too:
// the environment sets it for the provider switched to only, so the Console, which showed it as an
// ordinary field, sent the clear without knowing; the environment's value stays in effect.
func protectManagedLLMConfigUpdate(update *LLMConfigFieldsUpdate, managed map[string]EnvManagedField, prefix string, target llmSaveTarget, fromEnvironment, shownOrdinary map[string]bool) error {
	if update == nil || len(managed) == 0 {
		return nil
	}
	fields := []struct {
		name  string
		value **string
	}{
		{name: "inference_provider", value: &update.InferenceProvider},
		{name: "provider", value: &update.Provider},
		{name: "endpoint", value: &update.Endpoint},
		{name: "model", value: &update.Model},
		{name: "context_window_tokens", value: &update.ContextWindowTokens},
		{name: "api_key", value: &update.APIKey},
		{name: "bedrock_aws_key", value: &update.BedrockAWSKey},
		{name: "bedrock_aws_secret", value: &update.BedrockAWSSecret},
		{name: "bedrock_region", value: &update.BedrockRegion},
		{name: "bedrock_model_arn", value: &update.BedrockModelARN},
		{name: "cloudflare_api_token", value: &update.CloudflareAPIToken},
		{name: "cloudflare_account_id", value: &update.CloudflareAccountID},
		{name: "reasoning_effort", value: &update.ReasoningEffort},
		{name: "tools_emulation_mode", value: &update.ToolsEmulationMode},
	}
	for _, item := range fields {
		if item.value == nil || *item.value == nil {
			continue
		}
		field, ok := managed[item.name]
		if !ok {
			continue
		}
		if strings.TrimSpace(**item.value) == strings.TrimSpace(field.RawValue) {
			*item.value = nil
			continue
		}
		if strings.TrimSpace(**item.value) == "" && !fromEnvironment[item.name] && llmCredentialClearApplies(target, item.name) {
			continue
		}
		if strings.TrimSpace(**item.value) == "" && (shownOrdinary[item.name] || !llmProviderUsesCredentialField(target.Provider, item.name)) {
			*item.value = nil
			continue
		}
		if !fromEnvironment[item.name] && slices.Contains(llmSecretFieldNames, item.name) && isSecretReference(strings.TrimSpace(**item.value)) {
			continue
		}
		return managedFieldConflictError(prefix, item.name, field)
	}
	return nil
}

func managedFieldConflictError(prefix, name string, field EnvManagedField) error {
	source := strings.TrimSpace(field.Source)
	if source == "" && strings.TrimSpace(field.EnvName) != "" {
		source = "environment"
	}
	if source == "" {
		source = "external source"
	}
	return &StatusError{
		Status:  http.StatusConflict,
		Message: fmt.Sprintf("%s.%s is managed by %s", strings.TrimSpace(prefix), strings.TrimSpace(name), source),
	}
}

func ReadFileSettings(configPath string) (FileSettings, error) {
	return readFileSettingsWithSource(configPath, nil)
}

func readFileSettingsWithSource(configPath string, source secref.Source) (FileSettings, error) {
	data, err := configstore.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return defaultAgentSettingsPayload()
		}
		return FileSettings{}, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return defaultAgentSettingsPayload()
	}
	tmp, err := readExpandedAgentSettingsConfigWithSource(configPath, source)
	if err != nil {
		return FileSettings{}, fmt.Errorf("invalid config yaml: %w", err)
	}
	settings, err := readAgentSettingsFromReader(tmp)
	if err != nil {
		return FileSettings{}, err
	}
	doc, err := loadYAMLDocument(configPath)
	if err != nil {
		return FileSettings{}, err
	}
	settings = normalizeAgentSettingsConfigView(settings, doc)
	settings.MCP = mcpSettingsFromDocument(doc)
	return settings, nil
}

func readExpandedAgentSettingsConfigWithSource(configPath string, source secref.Source) (*viper.Viper, error) {
	tmp := viper.New()
	configdefaults.Apply(tmp)
	if err := configutil.ReadExpandedConfigWithSource(tmp, configPath, source, nil); err != nil {
		return nil, err
	}
	return tmp, nil
}

func defaultAgentSettingsPayload() (FileSettings, error) {
	tmp := viper.New()
	configdefaults.Apply(tmp)
	settings, err := readAgentSettingsFromReader(tmp)
	if err != nil {
		return FileSettings{}, err
	}
	settings.LLM.Endpoint = ""
	settings.LLM.Model = ""
	return settings, nil
}

func buildAgentSkillsSettingsResponse(configPath string, configValid bool, source secref.Source, fallbackStateDir ...string) (SkillsSettingsPayload, error) {
	reader := viper.New()
	configdefaults.Apply(reader)
	stateDir := ""
	if len(fallbackStateDir) > 0 {
		stateDir = strings.TrimSpace(fallbackStateDir[0])
	}
	if stateDir != "" {
		reader.SetDefault("file_state_dir", stateDir)
	}
	if configValid {
		if exists, err := configstore.Exists(configPath); err != nil {
			return SkillsSettingsPayload{}, err
		} else if !exists {
			return buildAgentSkillsSettingsPayloadFromReader(reader)
		}
		expanded, err := readExpandedAgentSettingsConfigWithSource(configPath, source)
		if err != nil {
			return SkillsSettingsPayload{}, err
		}
		if stateDir != "" {
			expanded.SetDefault("file_state_dir", stateDir)
		}
		reader = expanded
	}
	return buildAgentSkillsSettingsPayloadFromReader(reader)
}

func buildAgentSkillsSettingsPayloadFromReader(reader Reader) (SkillsSettingsPayload, error) {
	cfg := skillsutil.SkillsConfigFromReader(reader)
	status, err := skillsutil.BuildSkillStatus(cfg, nil)
	if err != nil {
		return SkillsSettingsPayload{}, err
	}
	return SkillsSettingsPayload{
		Enabled: cfg.Enabled,
		AutoExtract: SkillsAutoExtractPayload{
			Enabled:      cfg.AutoExtractEnabled,
			MinToolCalls: cfg.AutoExtractMinToolCalls,
		},
		Load:      append([]string(nil), cfg.Requested...),
		Loaded:    status.Loaded,
		Available: status.Available,
	}, nil
}

func inspectAgentSettingsConfigSource(configPath string) (bool, string, error) {
	data, err := configstore.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, "defaults", nil
		}
		return false, "", err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return true, "defaults", nil
	}
	return true, "config", nil
}

func MarshalFileSettingsUpdate(configPath string, values AgentSettingsUpdate) ([]byte, error) {
	return marshalFileSettingsUpdateWithSource(configPath, values, nil)
}

func marshalFileSettingsUpdateWithSource(configPath string, values AgentSettingsUpdate, source secref.Source) ([]byte, error) {
	doc, err := loadYAMLDocument(configPath)
	if err != nil {
		if !isInvalidConfigYAMLError(err) {
			return nil, err
		}
		doc = configbootstrap.NewEmptyDocument()
	}
	current, err := defaultAgentSettingsPayload()
	if err != nil {
		return nil, err
	}
	if existing, readErr := readFileSettingsWithSource(configPath, source); readErr == nil {
		current = existing
	} else if !isInvalidConfigYAMLError(readErr) && !os.IsNotExist(readErr) {
		return nil, readErr
	}
	if err := applyAgentSettingsUpdateDocument(doc, current, values); err != nil {
		return nil, err
	}
	return configbootstrap.MarshalDocument(doc)
}

func applyAgentSettingsUpdateDocument(doc *yaml.Node, current FileSettings, values AgentSettingsUpdate) error {
	if values.LLM.Profiles != nil && (values.LLM.Profile != nil || values.LLM.DeleteProfile != nil) {
		return fmt.Errorf("profiles cannot be combined with a single profile update")
	}
	if values.LLM.Profile != nil && values.LLM.DeleteProfile != nil {
		return fmt.Errorf("profile and delete_profile cannot be combined")
	}
	nextLLM := applyLLMSettingsUpdate(current.LLM, values.LLM)
	root, err := configbootstrap.DocumentMapping(doc)
	if err != nil {
		return err
	}

	llmNode := configbootstrap.EnsureMappingValue(root, llmSettingsKey)
	applyLLMConfigFieldsUpdate(llmNode, nextLLM.LLMConfigFieldsPayload, values.LLM.LLMConfigFieldsUpdate)
	if values.LLM.Profiles != nil {
		profiles, err := normalizeLLMProfileSettings(*values.LLM.Profiles)
		if err != nil {
			return err
		}
		if err := setLLMProfilesNode(llmNode, profiles); err != nil {
			return err
		}
	}
	if values.LLM.Profile != nil {
		if err := setSingleLLMProfileNode(llmNode, values.LLM.Profile); err != nil {
			return err
		}
	}
	if values.LLM.DeleteProfile != nil {
		if err := deleteSingleLLMProfileNode(llmNode, *values.LLM.DeleteProfile); err != nil {
			return err
		}
	}
	fallbackProfiles := values.LLM.FallbackProfiles
	if values.LLM.Profile != nil {
		originalName := strings.TrimSpace(values.LLM.Profile.OriginalName)
		nextName := strings.TrimSpace(values.LLM.Profile.Name)
		if originalName != "" && originalName != nextName {
			next := append([]string(nil), current.LLM.FallbackProfiles...)
			for i := range next {
				if strings.EqualFold(strings.TrimSpace(next[i]), originalName) {
					next[i] = nextName
				}
			}
			fallbackProfiles = &next
		}
	}
	if values.LLM.DeleteProfile != nil {
		name := strings.TrimSpace(*values.LLM.DeleteProfile)
		next := make([]string, 0, len(current.LLM.FallbackProfiles))
		for _, fallback := range current.LLM.FallbackProfiles {
			if !strings.EqualFold(strings.TrimSpace(fallback), name) {
				next = append(next, fallback)
			}
		}
		fallbackProfiles = &next
	}
	if fallbackProfiles != nil {
		setMainLoopFallbackProfilesNode(llmNode, *fallbackProfiles)
	}

	configbootstrap.DeleteMappingKey(root, "multimodal")

	if values.Skills != nil {
		skillsNode := configbootstrap.EnsureMappingValue(root, skillsSettingsKey)
		if values.Skills.Enabled != nil {
			configbootstrap.SetMappingBoolValue(skillsNode, "enabled", *values.Skills.Enabled)
		}
		if values.Skills.AutoExtract != nil {
			if values.Skills.AutoExtract.Enabled != nil {
				configbootstrap.SetMappingBoolPath(skillsNode, "auto_extract", "enabled", *values.Skills.AutoExtract.Enabled)
			}
			if values.Skills.AutoExtract.MinToolCalls != nil {
				configbootstrap.SetMappingIntPath(skillsNode, "auto_extract", "min_tool_calls", configdefaults.ClampSkillsAutoExtractMinToolCalls(*values.Skills.AutoExtract.MinToolCalls))
			}
		}
		if values.Skills.Load != nil {
			load, err := normalizeSkillLoadSettings(*values.Skills.Load)
			if err != nil {
				return err
			}
			configbootstrap.SetMappingStringList(skillsNode, "load", load)
		}
	}

	if values.Tools != nil {
		toolsNode := configbootstrap.EnsureMappingValue(root, toolsSettingsKey)
		if enabled := toolEnabledUpdateValue(values.Tools.WriteFile); enabled != nil {
			configbootstrap.SetMappingBoolPath(toolsNode, "write_file", "enabled", *enabled)
		}
		if enabled := toolEnabledUpdateValue(values.Tools.Spawn); enabled != nil {
			configbootstrap.SetMappingBoolPath(toolsNode, "spawn", "enabled", *enabled)
		}
		if enabled := toolEnabledUpdateValue(values.Tools.Coder); enabled != nil {
			configbootstrap.SetMappingBoolPath(toolsNode, "coder", "enabled", *enabled)
		}
		if enabled := toolEnabledUpdateValue(values.Tools.ContactsSend); enabled != nil {
			configbootstrap.SetMappingBoolPath(toolsNode, "contacts_send", "enabled", *enabled)
		}
		jobManage := toolEnabledUpdateValue(values.Tools.JobManage)
		if jobManage == nil {
			jobManage = toolEnabledUpdateValue(values.Tools.LegacyTodoUpdate)
		}
		if jobManage != nil {
			configbootstrap.SetMappingBoolPath(toolsNode, "job_manage", "enabled", *jobManage)
			// A config that still has the earlier switch keeps it in step, so an earlier
			// version reading the file agrees.
			if legacy := configbootstrap.FindMappingValue(toolsNode, "todo_update"); legacy != nil && legacy.Kind == yaml.MappingNode {
				configbootstrap.SetMappingBoolValue(legacy, "enabled", *jobManage)
			}
		}
		if enabled := toolEnabledUpdateValue(values.Tools.CodeMode); enabled != nil {
			configbootstrap.SetMappingBoolPath(toolsNode, "codemode", "enabled", *enabled)
		}
		if enabled := toolEnabledUpdateValue(values.Tools.ToolSearch); enabled != nil {
			configbootstrap.SetMappingBoolPath(toolsNode, "tool_search", "enabled", *enabled)
		}
		if enabled := toolEnabledUpdateValue(values.Tools.PlanCreate); enabled != nil {
			configbootstrap.SetMappingBoolPath(toolsNode, "plan_create", "enabled", *enabled)
		}
		if enabled := toolEnabledUpdateValue(values.Tools.URLFetch); enabled != nil {
			configbootstrap.SetMappingBoolPath(toolsNode, "url_fetch", "enabled", *enabled)
		}
		if enabled := toolEnabledUpdateValue(values.Tools.WebSearch); enabled != nil {
			configbootstrap.SetMappingBoolPath(toolsNode, "web_search", "enabled", *enabled)
		}
		if enabled := toolEnabledUpdateValue(values.Tools.Bash); enabled != nil {
			configbootstrap.SetMappingBoolPath(toolsNode, "bash", "enabled", *enabled)
		}
		if enabled := toolEnabledUpdateValue(values.Tools.PowerShell); enabled != nil {
			configbootstrap.SetMappingBoolPath(toolsNode, "powershell", "enabled", *enabled)
		}
		if enabled := toolEnabledUpdateValue(values.Tools.ImageGenerate); enabled != nil {
			configbootstrap.SetMappingBoolPath(toolsNode, "image_generate", "enabled", *enabled)
		}
		if enabled := toolEnabledUpdateValue(values.Tools.ImageEdit); enabled != nil {
			configbootstrap.SetMappingBoolPath(toolsNode, "image_edit", "enabled", *enabled)
		}
		if values.Tools.AgentNameSet != nil {
			set, err := normalizeAgentNameSetUpdate(*values.Tools.AgentNameSet)
			if err != nil {
				return err
			}
			configbootstrap.SetOrDeleteMappingScalar(toolsNode, "agent_name_set", set)
		}
		if values.Tools.AgentRoleSet != nil {
			configbootstrap.SetOrDeleteMappingScalar(toolsNode, "agent_role_set", strings.TrimSpace(*values.Tools.AgentRoleSet))
		}
	}
	if values.Avatars != nil && values.Avatars.NameSet != nil {
		set, err := normalizeAvatarNameSetUpdate(*values.Avatars.NameSet)
		if err != nil {
			return err
		}
		avatarsNode := configbootstrap.EnsureMappingValue(root, "avatars")
		configbootstrap.SetOrDeleteMappingScalar(avatarsNode, "name_set", set)
	}
	if values.Avatars != nil && values.Avatars.RoleSet != nil {
		avatarsNode := configbootstrap.EnsureMappingValue(root, "avatars")
		configbootstrap.SetOrDeleteMappingScalar(avatarsNode, "role_set", strings.TrimSpace(*values.Avatars.RoleSet))
	}
	// The avatars and the subagents never share a name set: what is saved now, or else what is
	// stored. A kind on a role set uses no name set, so the name set its key keeps may be the
	// other kind's; and both kinds may be on one role set.
	if (values.Tools != nil && (values.Tools.AgentNameSet != nil || values.Tools.AgentRoleSet != nil)) ||
		(values.Avatars != nil && (values.Avatars.NameSet != nil || values.Avatars.RoleSet != nil)) {
		workers := agent.NormalizeWorkerNameSet(current.Tools.AgentNameSet)
		workersRoles := strings.TrimSpace(current.Tools.AgentRoleSet)
		if values.Tools != nil && values.Tools.AgentNameSet != nil {
			workers = agent.NormalizeWorkerNameSet(*values.Tools.AgentNameSet)
		}
		if values.Tools != nil && values.Tools.AgentRoleSet != nil {
			workersRoles = strings.TrimSpace(*values.Tools.AgentRoleSet)
		}
		avatars := taskdomain.NormalizeAvatarNameSet(current.Avatars.NameSet)
		avatarsRoles := strings.TrimSpace(current.Avatars.RoleSet)
		if values.Avatars != nil && values.Avatars.NameSet != nil {
			avatars = taskdomain.NormalizeAvatarNameSet(*values.Avatars.NameSet)
		}
		if values.Avatars != nil && values.Avatars.RoleSet != nil {
			avatarsRoles = strings.TrimSpace(*values.Avatars.RoleSet)
		}
		if workers == avatars && workersRoles == "" && avatarsRoles == "" {
			return fmt.Errorf("avatars.name_set and tools.agent_name_set must be different sets")
		}
	}
	if values.MCP != nil && values.MCP.Servers != nil {
		servers, err := normalizeMCPServers(*values.MCP.Servers)
		if err != nil {
			return err
		}
		mcpNode := configbootstrap.EnsureMappingValue(root, mcpSettingsKey)
		if err := setMCPServersNode(mcpNode, servers); err != nil {
			return err
		}
	}
	return nil
}

func mcpSettingsFromDocument(doc *yaml.Node) MCPSettingsPayload {
	root, err := configbootstrap.DocumentMapping(doc)
	if err != nil {
		return MCPSettingsPayload{}
	}
	mcpNode := configbootstrap.FindMappingValue(root, mcpSettingsKey)
	serversNode := configbootstrap.FindMappingValue(mcpNode, "servers")
	if serversNode == nil {
		return MCPSettingsPayload{}
	}
	var raw any
	if err := serversNode.Decode(&raw); err != nil {
		return MCPSettingsPayload{}
	}
	return MCPSettingsPayload{Servers: mcphost.ParseServers(raw)}
}

func mcpSettingsFromReader(reader Reader) MCPSettingsPayload {
	if reader == nil {
		return MCPSettingsPayload{}
	}
	current := viper.New()
	if err := current.MergeConfigMap(reader.AllSettings()); err != nil {
		return MCPSettingsPayload{}
	}
	return MCPSettingsPayload{Servers: mcphost.MCPConfigFromReader(current)}
}

func normalizeMCPServers(values []MCPServerSettings) ([]MCPServerSettings, error) {
	servers := make([]MCPServerSettings, len(values))
	seen := make(map[string]struct{}, len(values))
	for i, value := range values {
		if err := value.ValidateName(); err != nil {
			return nil, err
		}
		value.Type = strings.ToLower(strings.TrimSpace(value.Type))
		if value.Type == "" {
			value.Type = "stdio"
		}
		value.Command = strings.TrimSpace(value.Command)
		value.URL = strings.TrimSpace(value.URL)
		value.Args = append([]string(nil), value.Args...)
		value.Env = cloneStringMap(value.Env)
		value.Headers = cloneStringMap(value.Headers)
		value.AllowedTools = normalizeMCPStringList(value.AllowedTools)

		nameKey := strings.ToLower(value.Name)
		if _, exists := seen[nameKey]; exists {
			return nil, fmt.Errorf("mcp server name %q is duplicated", value.Name)
		}
		seen[nameKey] = struct{}{}
		if err := validateMCPMapKeys("environment variable", value.Env); err != nil {
			return nil, fmt.Errorf("mcp server %q: %w", value.Name, err)
		}
		if err := validateMCPMapKeys("header", value.Headers); err != nil {
			return nil, fmt.Errorf("mcp server %q: %w", value.Name, err)
		}
		if value.Enable {
			if err := value.Validate(); err != nil {
				return nil, err
			}
		} else if value.Type != "stdio" && value.Type != "http" {
			return nil, fmt.Errorf("mcp server %q: unsupported type %q (supported: stdio, http)", value.Name, value.Type)
		}
		servers[i] = value
	}
	return servers, nil
}

func cloneStringMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	cloned := make(map[string]string, len(values))
	for key, value := range values {
		cloned[strings.TrimSpace(key)] = value
	}
	return cloned
}

func validateMCPMapKeys(kind string, values map[string]string) error {
	for key := range values {
		if strings.TrimSpace(key) == "" {
			return fmt.Errorf("%s name is required", kind)
		}
	}
	return nil
}

func normalizeMCPStringList(values []string) []string {
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func setMCPServersNode(mcpNode *yaml.Node, servers []MCPServerSettings) error {
	var node yaml.Node
	if err := node.Encode(servers); err != nil {
		return err
	}
	if current := configbootstrap.FindMappingValue(mcpNode, "servers"); current != nil {
		*current = node
		return nil
	}
	mcpNode.Content = append(mcpNode.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "servers"},
		&node,
	)
	return nil
}

// previousSkillsLoad is skills.load as it was before this save. Skills listed there are not required to exist, so a
// skill removed from disk doesn't block saving unrelated settings; the runtime skips missing skills anyway.
func validateAgentConfigDocument(data []byte, effectiveLLM LLMSettingsPayload, previousSkillsLoad []string) (*viper.Viper, error) {
	return validateAgentConfigDocumentWithStateDir(data, effectiveLLM, previousSkillsLoad, "")
}

func validateAgentConfigDocumentWithStateDir(data []byte, effectiveLLM LLMSettingsPayload, previousSkillsLoad []string, fallbackStateDir string) (*viper.Viper, error) {
	tmp := viper.New()
	configdefaults.Apply(tmp)
	if strings.TrimSpace(fallbackStateDir) != "" {
		tmp.SetDefault("file_state_dir", strings.TrimSpace(fallbackStateDir))
	}
	tmp.SetConfigType("yaml")
	if err := tmp.ReadConfig(bytes.NewReader(data)); err != nil {
		return nil, fmt.Errorf("invalid config yaml: %w", err)
	}
	values, err := llmutil.RuntimeValuesFromReader(tmp)
	if err != nil {
		return nil, err
	}
	values.InferenceProvider = strings.TrimSpace(effectiveLLM.InferenceProvider)
	values.Provider = firstNonEmpty(strings.TrimSpace(effectiveLLM.Provider), values.Provider)
	values.Endpoint = firstNonEmpty(strings.TrimSpace(effectiveLLM.Endpoint), values.Endpoint)
	values.APIKey = firstNonEmpty(strings.TrimSpace(effectiveLLM.APIKey), values.APIKey)
	values.Model = firstNonEmpty(strings.TrimSpace(effectiveLLM.Model), values.Model)
	values.ContextWindowRaw = firstNonEmpty(strings.TrimSpace(effectiveLLM.ContextWindowTokens), values.ContextWindowRaw)
	values.BedrockAWSKey = firstNonEmpty(strings.TrimSpace(effectiveLLM.BedrockAWSKey), values.BedrockAWSKey)
	values.BedrockAWSSecret = firstNonEmpty(strings.TrimSpace(effectiveLLM.BedrockAWSSecret), values.BedrockAWSSecret)
	values.BedrockAWSRegion = firstNonEmpty(strings.TrimSpace(effectiveLLM.BedrockRegion), values.BedrockAWSRegion)
	values.BedrockModelARN = firstNonEmpty(strings.TrimSpace(effectiveLLM.BedrockModelARN), values.BedrockModelARN)
	values.CloudflareAPIToken = firstNonEmpty(strings.TrimSpace(effectiveLLM.CloudflareAPIToken), values.CloudflareAPIToken)
	values.CloudflareAccountID = firstNonEmpty(strings.TrimSpace(effectiveLLM.CloudflareAccountID), values.CloudflareAccountID)
	values.ReasoningEffortRaw = firstNonEmpty(strings.TrimSpace(effectiveLLM.ReasoningEffort), values.ReasoningEffortRaw)
	values.ToolsEmulationMode = firstNonEmpty(strings.TrimSpace(effectiveLLM.ToolsEmulationMode), values.ToolsEmulationMode)
	if _, err := llmutil.NormalizeAbilities(values.Abilities); err != nil {
		return nil, fmt.Errorf("llm.abilities: %w", err)
	}
	if err := validateAgentLLMRoute(values, llmutil.RoutePurposeMainLoop); err != nil {
		return nil, err
	}
	if err := validateAgentLLMRoute(values, llmutil.RoutePurposeDecision); err != nil {
		return nil, err
	}
	for name := range values.Profiles {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		profileValues := values
		profileValues.Routes.MainLoop = llmutil.RoutePolicyConfig{Profile: name}
		purpose := llmutil.RoutePurposeMainLoop
		profile, err := llmutil.ResolveProfile(values, name)
		if err != nil {
			return nil, err
		}
		if profile.ClientConfig.EvaluateOnly {
			purpose = llmutil.RoutePurposeDecision
			profileValues.Routes.Decision = llmutil.RoutePolicyConfig{Profile: name}
		}
		if err := validateAgentLLMRoute(profileValues, purpose); err != nil {
			return nil, err
		}
	}
	if err := validateAgentSkillsLoad(tmp, previousSkillsLoad); err != nil {
		return nil, err
	}
	return tmp, nil
}

func settingsFromRuntimeReader(reader Reader) (LLMSettingsPayload, error) {
	values, err := EffectiveRuntimeValues(reader)
	if err != nil {
		return LLMSettingsPayload{}, err
	}
	payload := SettingsPayloadFromRuntimeValues(values)
	selection := llmselect.ProcessStore().Get()
	if selection.Mode == llmselect.ModeManual {
		payload.CurrentProfile = selection.ManualProfile
	}
	return payload, nil
}

func resolveAgentSettingsLLMFromReader(reader Reader, overrides LLMSettingsUpdate) (LLMSettingsPayload, error) {
	values, err := settingsFromRuntimeReader(reader)
	if err != nil {
		return LLMSettingsPayload{}, err
	}
	return applyLLMSettingsUpdate(values, overrides), nil
}

func resolveAgentSettingsTestLLMFromReader(reader Reader, req ConnectionTestRequest) (LLMSettingsPayload, error) {
	values, err := ConnectionTestValues(reader, req)
	if err != nil {
		return LLMSettingsPayload{}, err
	}
	payload := SettingsPayloadFromRuntimeValues(values)
	payload.Profiles = nil
	payload.FallbackProfiles = nil
	return payload, nil
}

// ConnectionTestValues merges a setup form with saved credentials for the same provider.
func ConnectionTestValues(reader Reader, req ConnectionTestRequest) (llmutil.RuntimeValues, error) {
	targetProfile := agentSettingsTestTargetProfile(req)
	snapshot := req.LLM
	if targetProfile == "" || strings.EqualFold(targetProfile, llmutil.RouteProfileDefault) {
		saved, err := settingsFromRuntimeReader(reader)
		if err != nil {
			return llmutil.RuntimeValues{}, err
		}
		snapshot = applyLLMSettingsUpdate(saved, LLMSettingsPayloadAsNonEmptyUpdate(req.LLM))
		// A field the form leaves empty is the saved default's. Not when the form names another
		// provider than the saved one: its address and what it signs in with are that provider's,
		// and the test would call the saved provider's address, or send it the saved key.
		if testNamesAnotherProvider(saved.LLMConfigFieldsPayload, req.LLM.LLMConfigFieldsPayload) {
			form := req.LLM.LLMConfigFieldsPayload
			snapshot.Endpoint = strings.TrimSpace(form.Endpoint)
			snapshot.APIKey = strings.TrimSpace(form.APIKey)
			snapshot.Headers = form.Headers
			snapshot.AzureDeployment = strings.TrimSpace(form.AzureDeployment)
			snapshot.BedrockAWSKey = strings.TrimSpace(form.BedrockAWSKey)
			snapshot.BedrockAWSSecret = strings.TrimSpace(form.BedrockAWSSecret)
			snapshot.BedrockAWSSessionToken = strings.TrimSpace(form.BedrockAWSSessionToken)
			snapshot.BedrockAWSProfile = strings.TrimSpace(form.BedrockAWSProfile)
			snapshot.BedrockRegion = strings.TrimSpace(form.BedrockRegion)
			snapshot.BedrockModelARN = strings.TrimSpace(form.BedrockModelARN)
			snapshot.CloudflareAPIToken = strings.TrimSpace(form.CloudflareAPIToken)
			snapshot.CloudflareAccountID = strings.TrimSpace(form.CloudflareAccountID)
		}
	}
	return ResolveConnectionTestValues(
		reader,
		snapshot,
		targetProfile,
		configutil.SecretRefSourceFromReader(reader),
	)
}

// testNamesAnotherProvider reports whether the form of a connection test names an inference
// provider, and it is not the saved one.
func testNamesAnotherProvider(saved, form LLMConfigFieldsPayload) bool {
	if strings.TrimSpace(form.InferenceProvider) == "" && strings.TrimSpace(form.Provider) == "" {
		return false
	}
	named := func(fields LLMConfigFieldsPayload) string {
		values, err := llmutil.ResolveRuntimeValuesInferenceProvider(llmutil.RuntimeValues{
			InferenceProvider: strings.TrimSpace(fields.InferenceProvider),
			Provider:          NormalizeAgentSettingsProvider(fields.Provider),
			Endpoint:          strings.TrimSpace(fields.Endpoint),
		})
		if err != nil {
			return ""
		}
		return values.InferenceProvider
	}
	formProvider := named(form)
	return formProvider != "" && formProvider != named(saved)
}

func agentSettingsTestTargetProfile(req ConnectionTestRequest) string {
	if req.TargetProfile == nil {
		return ""
	}
	return strings.TrimSpace(*req.TargetProfile)
}

func applyLLMSettingsUpdate(current LLMSettingsPayload, incoming LLMSettingsUpdate) LLMSettingsPayload {
	merged := current
	if incoming.Description != nil {
		merged.Description = strings.TrimSpace(*incoming.Description)
	}
	if incoming.Abilities != nil {
		merged.Abilities = append([]string(nil), (*incoming.Abilities)...)
	}
	if incoming.InferenceProvider != nil {
		merged.InferenceProvider = strings.TrimSpace(*incoming.InferenceProvider)
	} else if incoming.Provider != nil || incoming.Endpoint != nil {
		merged.InferenceProvider = ""
	}
	if incoming.Provider != nil {
		merged.Provider = strings.TrimSpace(*incoming.Provider)
	}
	if incoming.Endpoint != nil {
		merged.Endpoint = strings.TrimSpace(*incoming.Endpoint)
	}
	if incoming.Model != nil {
		merged.Model = strings.TrimSpace(*incoming.Model)
	}
	if incoming.ContextWindowTokens != nil {
		merged.ContextWindowTokens = strings.TrimSpace(*incoming.ContextWindowTokens)
	}
	if incoming.SupportsImageParts != nil {
		merged.SupportsImageParts = strings.TrimSpace(*incoming.SupportsImageParts)
	}
	if incoming.Headers != nil {
		merged.Headers = *incoming.Headers
	}
	if incoming.CacheTTL != nil {
		merged.CacheTTL = strings.TrimSpace(*incoming.CacheTTL)
	}
	if incoming.CacheKeyPrefix != nil {
		merged.CacheKeyPrefix = strings.TrimSpace(*incoming.CacheKeyPrefix)
	}
	if incoming.RequestTimeout != nil {
		merged.RequestTimeout = strings.TrimSpace(*incoming.RequestTimeout)
	}
	if incoming.Temperature != nil {
		merged.Temperature = strings.TrimSpace(*incoming.Temperature)
	}
	if incoming.ReasoningBudgetTokens != nil {
		merged.ReasoningBudgetTokens = strings.TrimSpace(*incoming.ReasoningBudgetTokens)
	}
	if incoming.APIKey != nil {
		merged.APIKey = strings.TrimSpace(*incoming.APIKey)
	}
	if incoming.AzureDeployment != nil {
		merged.AzureDeployment = strings.TrimSpace(*incoming.AzureDeployment)
	}
	if incoming.BedrockAWSKey != nil {
		merged.BedrockAWSKey = strings.TrimSpace(*incoming.BedrockAWSKey)
	}
	if incoming.BedrockAWSSecret != nil {
		merged.BedrockAWSSecret = strings.TrimSpace(*incoming.BedrockAWSSecret)
	}
	if incoming.BedrockAWSSessionToken != nil {
		merged.BedrockAWSSessionToken = strings.TrimSpace(*incoming.BedrockAWSSessionToken)
	}
	if incoming.BedrockAWSProfile != nil {
		merged.BedrockAWSProfile = strings.TrimSpace(*incoming.BedrockAWSProfile)
	}
	if incoming.BedrockRegion != nil {
		merged.BedrockRegion = strings.TrimSpace(*incoming.BedrockRegion)
	}
	if incoming.BedrockModelARN != nil {
		merged.BedrockModelARN = strings.TrimSpace(*incoming.BedrockModelARN)
	}
	if incoming.CloudflareAPIToken != nil {
		merged.CloudflareAPIToken = strings.TrimSpace(*incoming.CloudflareAPIToken)
	}
	if incoming.CloudflareAccountID != nil {
		merged.CloudflareAccountID = strings.TrimSpace(*incoming.CloudflareAccountID)
	}
	if incoming.ReasoningEffort != nil {
		merged.ReasoningEffort = strings.TrimSpace(*incoming.ReasoningEffort)
	}
	if incoming.ToolsEmulationMode != nil {
		merged.ToolsEmulationMode = strings.TrimSpace(*incoming.ToolsEmulationMode)
	}
	if incoming.Profiles != nil {
		merged.Profiles = append([]LLMProfileSettingsPayload(nil), (*incoming.Profiles)...)
	}
	if incoming.FallbackProfiles != nil {
		merged.FallbackProfiles = NormalizeNamedProfileSequence(*incoming.FallbackProfiles)
	}
	merged.LLMConfigFieldsPayload = ResolveInferenceProviderSettingsFields(merged.LLMConfigFieldsPayload)
	merged.LLMConfigFieldsPayload = SanitizeProviderSpecificLLMFields(
		merged.LLMConfigFieldsPayload,
		merged.Provider,
	)
	return merged
}

func LLMSettingsPayloadAsNonEmptyUpdate(values LLMSettingsPayload) LLMSettingsUpdate {
	update := LLMSettingsUpdate{}
	if value := strings.TrimSpace(values.Description); value != "" {
		update.Description = stringPointer(value)
	}
	if len(values.Abilities) > 0 {
		abilities := append([]string(nil), values.Abilities...)
		update.Abilities = &abilities
	}
	if value := strings.TrimSpace(values.InferenceProvider); value != "" {
		update.InferenceProvider = stringPointer(value)
	}
	if value := strings.TrimSpace(values.Provider); value != "" {
		update.Provider = stringPointer(value)
	}
	if value := strings.TrimSpace(values.Endpoint); value != "" {
		update.Endpoint = stringPointer(value)
	}
	if value := strings.TrimSpace(values.Model); value != "" {
		update.Model = stringPointer(value)
	}
	if value := strings.TrimSpace(values.ContextWindowTokens); value != "" {
		update.ContextWindowTokens = stringPointer(value)
	}
	if value := strings.TrimSpace(values.SupportsImageParts); value != "" {
		update.SupportsImageParts = stringPointer(value)
	}
	if values.Headers != nil {
		headers := values.Headers
		update.Headers = &headers
	}
	if value := strings.TrimSpace(values.CacheTTL); value != "" {
		update.CacheTTL = stringPointer(value)
	}
	if value := strings.TrimSpace(values.CacheKeyPrefix); value != "" {
		update.CacheKeyPrefix = stringPointer(value)
	}
	if value := strings.TrimSpace(values.RequestTimeout); value != "" {
		update.RequestTimeout = stringPointer(value)
	}
	if value := strings.TrimSpace(values.Temperature); value != "" {
		update.Temperature = stringPointer(value)
	}
	if value := strings.TrimSpace(values.ReasoningBudgetTokens); value != "" {
		update.ReasoningBudgetTokens = stringPointer(value)
	}
	if value := strings.TrimSpace(values.APIKey); value != "" {
		update.APIKey = stringPointer(value)
	}
	if value := strings.TrimSpace(values.AzureDeployment); value != "" {
		update.AzureDeployment = stringPointer(value)
	}
	if value := strings.TrimSpace(values.BedrockAWSKey); value != "" {
		update.BedrockAWSKey = stringPointer(value)
	}
	if value := strings.TrimSpace(values.BedrockAWSSecret); value != "" {
		update.BedrockAWSSecret = stringPointer(value)
	}
	if value := strings.TrimSpace(values.BedrockAWSSessionToken); value != "" {
		update.BedrockAWSSessionToken = stringPointer(value)
	}
	if value := strings.TrimSpace(values.BedrockAWSProfile); value != "" {
		update.BedrockAWSProfile = stringPointer(value)
	}
	if value := strings.TrimSpace(values.BedrockRegion); value != "" {
		update.BedrockRegion = stringPointer(value)
	}
	if value := strings.TrimSpace(values.BedrockModelARN); value != "" {
		update.BedrockModelARN = stringPointer(value)
	}
	if value := strings.TrimSpace(values.CloudflareAPIToken); value != "" {
		update.CloudflareAPIToken = stringPointer(value)
	}
	if value := strings.TrimSpace(values.CloudflareAccountID); value != "" {
		update.CloudflareAccountID = stringPointer(value)
	}
	if value := strings.TrimSpace(values.ReasoningEffort); value != "" {
		update.ReasoningEffort = stringPointer(value)
	}
	if value := strings.TrimSpace(values.ToolsEmulationMode); value != "" {
		update.ToolsEmulationMode = stringPointer(value)
	}
	return update
}

func stringPointer(value string) *string {
	next := value
	return &next
}

// agentNameSetConfigPath is the shared name set preference of the spawn and coder tools.
const agentNameSetConfigPath = "tools.agent_name_set"

// avatarNameSetConfigPath is the name set of new topics' avatars.
const avatarNameSetConfigPath = "avatars.name_set"

func avatarsSettingsFromReader(reader interface{ GetString(string) string }) AvatarsSettingsPayload {
	if reader == nil {
		return AvatarsSettingsPayload{NameSet: taskdomain.DefaultAvatarNameSet}
	}
	return AvatarsSettingsPayload{
		NameSet: taskdomain.NormalizeAvatarNameSet(reader.GetString(avatarNameSetConfigPath)),
		RoleSet: strings.TrimSpace(reader.GetString(rolesets.AvatarConfigKey)),
	}
}

// normalizeAvatarNameSetUpdate checks a saved avatar name set: one of the sets, any case.
func normalizeAvatarNameSetUpdate(value string) (string, error) {
	set := strings.ToLower(strings.TrimSpace(value))
	if !slices.Contains(agent.WorkerNameSets(), set) {
		return "", fmt.Errorf("avatars.name_set must be one of %s", strings.Join(agent.WorkerNameSets(), ", "))
	}
	return set, nil
}

// normalizeAgentNameSetUpdate checks a saved name set: one of agent.WorkerNameSets, any case.
func normalizeAgentNameSetUpdate(value string) (string, error) {
	set := strings.ToLower(strings.TrimSpace(value))
	if !slices.Contains(agent.WorkerNameSets(), set) {
		return "", fmt.Errorf("tools.agent_name_set must be one of %s", strings.Join(agent.WorkerNameSets(), ", "))
	}
	return set, nil
}

func toolEnabledUpdateValue(update *ToolEnabledUpdate) *bool {
	if update == nil {
		return nil
	}
	return update.Enabled
}

func validateAgentLLMRoute(values llmutil.RuntimeValues, purpose string) error {
	route, err := llmutil.ResolveRoute(values, purpose)
	if err != nil {
		return err
	}
	_, err = llmutil.BuildRouteClient(route, nil, llmutil.ClientFromConfigWithValues, nil, nil)
	return err
}

func normalizeLLMProfileSettings(profiles []LLMProfileSettingsPayload) ([]LLMProfileSettingsPayload, error) {
	if len(profiles) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(profiles))
	out := make([]LLMProfileSettingsPayload, 0, len(profiles))
	for _, profile := range profiles {
		name := strings.TrimSpace(profile.Name)
		if name == "" {
			return nil, fmt.Errorf("profile name is required")
		}
		if strings.EqualFold(name, llmutil.RouteProfileDefault) {
			return nil, fmt.Errorf("profile name %q is reserved", name)
		}
		key := strings.ToLower(name)
		if _, ok := seen[key]; ok {
			return nil, fmt.Errorf("duplicate profile %q", name)
		}
		seen[key] = struct{}{}
		normalized := LLMProfileSettingsPayload{
			Name: name,
			LLMConfigFieldsPayload: LLMConfigFieldsPayload{
				Description:            strings.TrimSpace(profile.Description),
				InferenceProvider:      strings.TrimSpace(profile.InferenceProvider),
				Provider:               strings.TrimSpace(profile.Provider),
				Endpoint:               strings.TrimSpace(profile.Endpoint),
				Model:                  strings.TrimSpace(profile.Model),
				ContextWindowTokens:    strings.TrimSpace(profile.ContextWindowTokens),
				SupportsImageParts:     strings.TrimSpace(profile.SupportsImageParts),
				Headers:                profile.Headers,
				CacheTTL:               strings.TrimSpace(profile.CacheTTL),
				CacheKeyPrefix:         strings.TrimSpace(profile.CacheKeyPrefix),
				RequestTimeout:         strings.TrimSpace(profile.RequestTimeout),
				Temperature:            strings.TrimSpace(profile.Temperature),
				ReasoningBudgetTokens:  strings.TrimSpace(profile.ReasoningBudgetTokens),
				APIKey:                 strings.TrimSpace(profile.APIKey),
				AzureDeployment:        strings.TrimSpace(profile.AzureDeployment),
				BedrockAWSKey:          strings.TrimSpace(profile.BedrockAWSKey),
				BedrockAWSSecret:       strings.TrimSpace(profile.BedrockAWSSecret),
				BedrockAWSSessionToken: strings.TrimSpace(profile.BedrockAWSSessionToken),
				BedrockAWSProfile:      strings.TrimSpace(profile.BedrockAWSProfile),
				BedrockRegion:          strings.TrimSpace(profile.BedrockRegion),
				BedrockModelARN:        strings.TrimSpace(profile.BedrockModelARN),
				CloudflareAPIToken:     strings.TrimSpace(profile.CloudflareAPIToken),
				CloudflareAccountID:    strings.TrimSpace(profile.CloudflareAccountID),
				ReasoningEffort:        strings.TrimSpace(profile.ReasoningEffort),
				ToolsEmulationMode:     strings.TrimSpace(profile.ToolsEmulationMode),
			},
		}
		switch normalized.SupportsImageParts {
		case "", "true", "false":
		default:
			return nil, fmt.Errorf("profile %q supports_image_parts must be true, false, or empty", name)
		}
		abilities, err := llmutil.NormalizeAbilities(profile.Abilities)
		if err != nil {
			return nil, fmt.Errorf("llm.profiles.%s.abilities: %w", name, err)
		}
		normalized.Abilities = abilities
		normalized.LLMConfigFieldsPayload = ResolveInferenceProviderSettingsFields(normalized.LLMConfigFieldsPayload)
		if strings.EqualFold(normalized.Provider, "cloudflare") {
			normalized.CloudflareAPIToken = firstNonEmpty(normalized.CloudflareAPIToken, normalized.APIKey)
		}
		if normalized.Provider != "" {
			normalized.LLMConfigFieldsPayload = SanitizeProviderSpecificLLMFields(
				normalized.LLMConfigFieldsPayload,
				normalized.Provider,
			)
		}
		out = append(out, normalized)
	}
	return out, nil
}

func setSingleLLMProfileNode(llmNode *yaml.Node, update *LLMProfileUpdate) error {
	normalized, err := normalizeLLMProfileSettings([]LLMProfileSettingsPayload{
		update.LLMProfileSettingsPayload,
	})
	if err != nil {
		return err
	}
	profile := normalized[0]
	originalName := strings.TrimSpace(update.OriginalName)
	profilesNode := configbootstrap.FindMappingValue(llmNode, "profiles")
	targetIndex := -1
	if originalName != "" && profilesNode != nil && profilesNode.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(profilesNode.Content); i += 2 {
			if strings.EqualFold(strings.TrimSpace(profilesNode.Content[i].Value), originalName) {
				targetIndex = i
				break
			}
		}
	}
	if originalName != "" && targetIndex < 0 {
		return fmt.Errorf("profile %q not found", originalName)
	}
	if profilesNode != nil && profilesNode.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(profilesNode.Content); i += 2 {
			if i != targetIndex && strings.EqualFold(strings.TrimSpace(profilesNode.Content[i].Value), profile.Name) {
				return fmt.Errorf("duplicate profile %q", profile.Name)
			}
		}
	}

	var profileNode *yaml.Node
	if targetIndex >= 0 {
		profilesNode.Content[targetIndex].Value = profile.Name
		profileNode = profilesNode.Content[targetIndex+1]
	} else {
		profilesNode = configbootstrap.EnsureMappingValue(llmNode, "profiles")
		profileNode = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		profilesNode.Content = append(profilesNode.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: profile.Name},
			profileNode,
		)
	}

	fields := llmProfileSettingsAsUpdate(profile)
	if !update.secretFieldProvided("api_key", update.APIKey) {
		fields.APIKey = nil
	}
	if !update.secretFieldProvided("bedrock_aws_key", update.BedrockAWSKey) {
		fields.BedrockAWSKey = nil
	}
	if !update.secretFieldProvided("bedrock_aws_secret", update.BedrockAWSSecret) {
		fields.BedrockAWSSecret = nil
	}
	if !update.secretFieldProvided("bedrock_aws_session_token", update.BedrockAWSSessionToken) {
		fields.BedrockAWSSessionToken = nil
	}
	if !update.secretFieldProvided("cloudflare_api_token", update.CloudflareAPIToken) {
		fields.CloudflareAPIToken = nil
	}
	applyLLMConfigFieldsUpdate(profileNode, profile.LLMConfigFieldsPayload, fields)
	return nil
}

func deleteSingleLLMProfileNode(llmNode *yaml.Node, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("profile name is required")
	}
	profilesNode := configbootstrap.FindMappingValue(llmNode, "profiles")
	if profilesNode != nil && profilesNode.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(profilesNode.Content); i += 2 {
			if !strings.EqualFold(strings.TrimSpace(profilesNode.Content[i].Value), name) {
				continue
			}
			profilesNode.Content = append(profilesNode.Content[:i], profilesNode.Content[i+2:]...)
			if len(profilesNode.Content) == 0 {
				configbootstrap.DeleteMappingKey(llmNode, "profiles")
			}
			return nil
		}
	}
	return fmt.Errorf("profile %q not found", name)
}

func llmProfileSettingsAsUpdate(profile LLMProfileSettingsPayload) LLMConfigFieldsUpdate {
	abilities := append([]string(nil), profile.Abilities...)
	return LLMConfigFieldsUpdate{
		Description:            stringPointer(profile.Description),
		Abilities:              &abilities,
		InferenceProvider:      stringPointer(profile.InferenceProvider),
		Provider:               stringPointer(profile.Provider),
		Endpoint:               stringPointer(profile.Endpoint),
		Model:                  stringPointer(profile.Model),
		ContextWindowTokens:    stringPointer(profile.ContextWindowTokens),
		SupportsImageParts:     stringPointer(profile.SupportsImageParts),
		Headers:                &profile.Headers,
		CacheTTL:               stringPointer(profile.CacheTTL),
		CacheKeyPrefix:         stringPointer(profile.CacheKeyPrefix),
		RequestTimeout:         stringPointer(profile.RequestTimeout),
		Temperature:            stringPointer(profile.Temperature),
		ReasoningBudgetTokens:  stringPointer(profile.ReasoningBudgetTokens),
		APIKey:                 stringPointer(profile.APIKey),
		AzureDeployment:        stringPointer(profile.AzureDeployment),
		BedrockAWSKey:          stringPointer(profile.BedrockAWSKey),
		BedrockAWSSecret:       stringPointer(profile.BedrockAWSSecret),
		BedrockAWSSessionToken: stringPointer(profile.BedrockAWSSessionToken),
		BedrockAWSProfile:      stringPointer(profile.BedrockAWSProfile),
		BedrockRegion:          stringPointer(profile.BedrockRegion),
		BedrockModelARN:        stringPointer(profile.BedrockModelARN),
		CloudflareAPIToken:     stringPointer(profile.CloudflareAPIToken),
		CloudflareAccountID:    stringPointer(profile.CloudflareAccountID),
		ReasoningEffort:        stringPointer(profile.ReasoningEffort),
		ToolsEmulationMode:     stringPointer(profile.ToolsEmulationMode),
	}
}

func applyLLMConfigFieldsUpdate(node *yaml.Node, effective LLMConfigFieldsPayload, update LLMConfigFieldsUpdate) {
	if node == nil || node.Kind != yaml.MappingNode {
		return
	}
	if update.Description != nil {
		configbootstrap.SetOrDeleteMappingScalar(node, "description", strings.TrimSpace(*update.Description))
	}
	if update.Abilities != nil {
		setAbilitiesNode(node, *update.Abilities)
	}
	if update.InferenceProvider != nil {
		configbootstrap.SetOrDeleteMappingScalar(node, "inference_provider", *update.InferenceProvider)
		if update.Provider == nil {
			configbootstrap.SetOrDeleteMappingScalar(node, "provider", "")
		}
		if update.Endpoint == nil {
			if info, ok := llmutil.InferenceProviderInfoByValue(*update.InferenceProvider); ok && !info.SupportsCustomAPIBase {
				configbootstrap.SetOrDeleteMappingScalar(node, "endpoint", "")
			}
		}
	}
	if update.Provider != nil {
		configbootstrap.SetOrDeleteMappingScalar(node, "provider", *update.Provider)
	}
	if update.Endpoint != nil {
		configbootstrap.SetOrDeleteMappingScalar(node, "endpoint", *update.Endpoint)
	}
	if update.Model != nil {
		configbootstrap.SetOrDeleteMappingScalar(node, "model", *update.Model)
	}
	if update.ContextWindowTokens != nil {
		configbootstrap.SetOrDeleteMappingScalar(node, "context_window_tokens", *update.ContextWindowTokens)
	}
	if update.SupportsImageParts != nil {
		switch strings.ToLower(strings.TrimSpace(*update.SupportsImageParts)) {
		case "":
			configbootstrap.DeleteMappingKey(node, "supports_image_parts")
		case "true":
			configbootstrap.SetMappingBoolValue(node, "supports_image_parts", true)
		case "false":
			configbootstrap.SetMappingBoolValue(node, "supports_image_parts", false)
		}
	}
	if update.Headers != nil {
		if len(*update.Headers) == 0 {
			configbootstrap.DeleteMappingKey(node, "headers")
		} else {
			headersNode := configbootstrap.EnsureMappingValue(node, "headers")
			headersNode.Content = nil
			keys := make([]string, 0, len(*update.Headers))
			for key := range *update.Headers {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				configbootstrap.SetOrDeleteMappingScalar(headersNode, key, (*update.Headers)[key])
			}
		}
	}
	if update.CacheTTL != nil {
		configbootstrap.SetOrDeleteMappingScalar(node, "cache_ttl", *update.CacheTTL)
	}
	if update.CacheKeyPrefix != nil {
		configbootstrap.SetOrDeleteMappingScalar(node, "cache_key_prefix", *update.CacheKeyPrefix)
	}
	if update.RequestTimeout != nil {
		configbootstrap.SetOrDeleteMappingScalar(node, "request_timeout", *update.RequestTimeout)
	}
	if update.Temperature != nil {
		configbootstrap.SetOrDeleteMappingScalar(node, "temperature", *update.Temperature)
	}
	if update.ReasoningBudgetTokens != nil {
		configbootstrap.SetOrDeleteMappingScalar(node, "reasoning_budget_tokens", *update.ReasoningBudgetTokens)
	}
	if update.ReasoningEffort != nil {
		configbootstrap.SetOrDeleteMappingScalar(node, "reasoning_effort", *update.ReasoningEffort)
	}
	if update.ToolsEmulationMode != nil {
		configbootstrap.SetOrDeleteMappingScalar(node, "tools_emulation_mode", *update.ToolsEmulationMode)
	}
	if update.AzureDeployment != nil {
		if strings.TrimSpace(*update.AzureDeployment) == "" {
			configbootstrap.DeleteMappingKey(node, "azure")
		} else {
			azureNode := configbootstrap.EnsureMappingValue(node, "azure")
			configbootstrap.SetOrDeleteMappingScalar(azureNode, "deployment", *update.AzureDeployment)
		}
	}
	switch strings.ToLower(strings.TrimSpace(effective.Provider)) {
	// The providers signing in with an account use none of the other credentials. Those config.yaml
	// takes from the environment or AWS stay: unset, they do no harm.
	case "openai_codex":
		if update.APIKey != nil {
			configbootstrap.SetOrDeleteMappingScalar(node, "api_key", *update.APIKey)
		}
		pruneLLMBlockToExternalReferences(node, "cloudflare")
		pruneLLMBlockToExternalReferences(node, "bedrock")
		return
	case "xai_oauth":
		configbootstrap.SetOrDeleteMappingScalar(node, "endpoint", "")
		if !isExternalReferenceNode(configbootstrap.FindMappingValue(node, "api_key")) {
			configbootstrap.SetOrDeleteMappingScalar(node, "api_key", "")
		}
		pruneLLMBlockToExternalReferences(node, "cloudflare")
		pruneLLMBlockToExternalReferences(node, "bedrock")
		configbootstrap.DeleteMappingKey(node, "aws")
		return
	case "cloudflare":
		configbootstrap.SetOrDeleteMappingScalar(node, "api_key", "")
		configbootstrap.DeleteMappingKey(node, "bedrock")
		cloudflareNode := configbootstrap.FindMappingValue(node, "cloudflare")
		if cloudflareNode != nil && cloudflareNode.Kind != yaml.MappingNode {
			cloudflareNode = configbootstrap.EnsureMappingValue(node, "cloudflare")
		}
		if update.CloudflareAccountID != nil || update.CloudflareAPIToken != nil {
			if cloudflareNode == nil {
				cloudflareNode = configbootstrap.EnsureMappingValue(node, "cloudflare")
			}
			if update.CloudflareAccountID != nil {
				configbootstrap.SetOrDeleteMappingScalar(cloudflareNode, "account_id", *update.CloudflareAccountID)
			}
			if update.CloudflareAPIToken != nil {
				configbootstrap.SetOrDeleteMappingScalar(cloudflareNode, "api_token", *update.CloudflareAPIToken)
			}
		}
		if cloudflareNode != nil && len(cloudflareNode.Content) == 0 {
			configbootstrap.DeleteMappingKey(node, "cloudflare")
		}
		return
	case "bedrock":
		configbootstrap.SetOrDeleteMappingScalar(node, "api_key", "")
		configbootstrap.DeleteMappingKey(node, "cloudflare")
		bedrockNode := configbootstrap.FindMappingValue(node, "bedrock")
		if bedrockNode != nil && bedrockNode.Kind != yaml.MappingNode {
			bedrockNode = configbootstrap.EnsureMappingValue(node, "bedrock")
		}
		if update.BedrockAWSKey != nil || update.BedrockAWSSecret != nil || update.BedrockAWSSessionToken != nil || update.BedrockAWSProfile != nil || update.BedrockRegion != nil || update.BedrockModelARN != nil {
			if bedrockNode == nil {
				bedrockNode = configbootstrap.EnsureMappingValue(node, "bedrock")
			}
			if update.BedrockAWSKey != nil {
				configbootstrap.SetOrDeleteMappingScalar(bedrockNode, "aws_key", *update.BedrockAWSKey)
			}
			if update.BedrockAWSSecret != nil {
				configbootstrap.SetOrDeleteMappingScalar(bedrockNode, "aws_secret", *update.BedrockAWSSecret)
			}
			if update.BedrockAWSSessionToken != nil {
				configbootstrap.SetOrDeleteMappingScalar(bedrockNode, "aws_session_token", *update.BedrockAWSSessionToken)
			}
			if update.BedrockAWSProfile != nil {
				configbootstrap.SetOrDeleteMappingScalar(bedrockNode, "aws_profile", *update.BedrockAWSProfile)
			}
			if update.BedrockRegion != nil {
				configbootstrap.SetOrDeleteMappingScalar(bedrockNode, "region", *update.BedrockRegion)
			}
			if update.BedrockModelARN != nil {
				configbootstrap.SetOrDeleteMappingScalar(bedrockNode, "model_arn", *update.BedrockModelARN)
			}
		}
		if bedrockNode != nil && len(bedrockNode.Content) == 0 {
			configbootstrap.DeleteMappingKey(node, "bedrock")
		}
		return
	}
	if update.APIKey != nil {
		configbootstrap.SetOrDeleteMappingScalar(node, "api_key", *update.APIKey)
	}
	configbootstrap.DeleteMappingKey(node, "cloudflare")
	configbootstrap.DeleteMappingKey(node, "bedrock")
}

// pruneLLMBlockToExternalReferences keeps of node's key block only the values config.yaml takes
// from the environment or AWS Secrets Manager, and removes the block when none is left.
func pruneLLMBlockToExternalReferences(node *yaml.Node, key string) {
	block := configbootstrap.FindMappingValue(node, key)
	if block == nil || block.Kind != yaml.MappingNode {
		configbootstrap.DeleteMappingKey(node, key)
		return
	}
	kept := make([]*yaml.Node, 0, len(block.Content))
	for i := 0; i+1 < len(block.Content); i += 2 {
		if isExternalReferenceNode(block.Content[i+1]) {
			kept = append(kept, block.Content[i], block.Content[i+1])
		}
	}
	if len(kept) == 0 {
		configbootstrap.DeleteMappingKey(node, key)
		return
	}
	block.Content = kept
}

// isExternalReferenceNode reports whether node is a ${ENV} or AWS Secrets Manager reference. A
// keyring reference is the Console's own, and is not one.
func isExternalReferenceNode(node *yaml.Node) bool {
	if node == nil || node.Kind != yaml.ScalarNode {
		return false
	}
	ref, ok := secref.ParseSingleRef(strings.TrimSpace(node.Value))
	return ok && (ref.Kind == secref.RefKindEnv || ref.Kind == secref.RefKindAWSSecretsManager)
}

func setLLMProfilesNode(llmNode *yaml.Node, profiles []LLMProfileSettingsPayload) error {
	if llmNode == nil || llmNode.Kind != yaml.MappingNode {
		return nil
	}
	if len(profiles) == 0 {
		configbootstrap.DeleteMappingKey(llmNode, "profiles")
		return nil
	}
	existingProfiles := configbootstrap.FindMappingValue(llmNode, "profiles")
	existingNodes := make(map[string]*yaml.Node, len(profiles))
	if existingProfiles != nil && existingProfiles.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(existingProfiles.Content); i += 2 {
			name := strings.TrimSpace(existingProfiles.Content[i].Value)
			if name == "" {
				continue
			}
			existingNodes[name] = existingProfiles.Content[i+1]
		}
	}
	profilesNode := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, profile := range profiles {
		name := strings.TrimSpace(profile.Name)
		if name == "" {
			return fmt.Errorf("profile name is required")
		}
		profileNode := existingNodes[name]
		if profileNode == nil || profileNode.Kind != yaml.MappingNode {
			profileNode = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		effective := profile.LLMConfigFieldsPayload
		effective = ResolveInferenceProviderSettingsFields(effective)
		applyLLMConfigFieldsUpdate(profileNode, effective, llmProfileSettingsAsUpdate(profile))
		profilesNode.Content = append(profilesNode.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name},
			profileNode,
		)
	}
	for i := 0; i+1 < len(llmNode.Content); i += 2 {
		if !strings.EqualFold(strings.TrimSpace(llmNode.Content[i].Value), "profiles") {
			continue
		}
		llmNode.Content[i+1] = profilesNode
		return nil
	}
	llmNode.Content = append(llmNode.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "profiles"},
		profilesNode,
	)
	return nil
}

// setAbilitiesNode writes abilities as given after trimming; validation reports unknown values.
// An empty list removes the key, which means every ability.
func setAbilitiesNode(node *yaml.Node, abilities []string) {
	values := make([]string, 0, len(abilities))
	for _, value := range abilities {
		if value = strings.ToLower(strings.TrimSpace(value)); value != "" {
			values = append(values, value)
		}
	}
	if len(values) == 0 {
		configbootstrap.DeleteMappingKey(node, "abilities")
		return
	}
	list := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, value := range values {
		list.Content = append(list.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value})
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if strings.EqualFold(strings.TrimSpace(node.Content[i].Value), "abilities") {
			node.Content[i+1] = list
			return
		}
	}
	node.Content = append(node.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "abilities"},
		list,
	)
}

func setMappingOrderedStringList(node *yaml.Node, key string, values []string) {
	if node == nil || node.Kind != yaml.MappingNode {
		return
	}
	values = NormalizeNamedProfileSequence(values)
	if len(values) == 0 {
		configbootstrap.DeleteMappingKey(node, key)
		return
	}
	list := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, value := range values {
		list.Content = append(list.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value})
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if !strings.EqualFold(strings.TrimSpace(node.Content[i].Value), key) {
			continue
		}
		node.Content[i+1] = list
		return
	}
	node.Content = append(node.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		list,
	)
}

func setMainLoopFallbackProfilesNode(llmNode *yaml.Node, values []string) {
	if llmNode == nil || llmNode.Kind != yaml.MappingNode {
		return
	}
	values = NormalizeNamedProfileSequence(values)
	configbootstrap.DeleteMappingKey(llmNode, "fallback_profiles")

	routesNode := configbootstrap.FindMappingValue(llmNode, "routes")
	if len(values) == 0 {
		pruneMainLoopFallbackProfilesNode(llmNode, routesNode)
		return
	}
	if routesNode == nil || routesNode.Kind != yaml.MappingNode {
		routesNode = configbootstrap.EnsureMappingValue(llmNode, "routes")
	}
	mainLoopNode := ensureRoutePolicyMappingValue(routesNode, llmutil.RoutePurposeMainLoop)
	if mainLoopNode == nil {
		return
	}
	setMappingOrderedStringList(mainLoopNode, "fallback_profiles", values)
}

func pruneMainLoopFallbackProfilesNode(llmNode *yaml.Node, routesNode *yaml.Node) {
	if llmNode == nil || llmNode.Kind != yaml.MappingNode {
		return
	}
	if routesNode == nil || routesNode.Kind != yaml.MappingNode {
		return
	}
	mainLoopNode := configbootstrap.FindMappingValue(routesNode, llmutil.RoutePurposeMainLoop)
	if mainLoopNode == nil || mainLoopNode.Kind != yaml.MappingNode {
		return
	}
	configbootstrap.DeleteMappingKey(mainLoopNode, "fallback_profiles")
	if len(mainLoopNode.Content) == 0 {
		configbootstrap.DeleteMappingKey(routesNode, llmutil.RoutePurposeMainLoop)
	}
	if len(routesNode.Content) == 0 {
		configbootstrap.DeleteMappingKey(llmNode, "routes")
	}
}

func ensureRoutePolicyMappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	if value := configbootstrap.FindMappingValue(node, key); value != nil {
		if value.Kind == yaml.MappingNode {
			return value
		}
		profile := strings.TrimSpace(value.Value)
		*value = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		if profile != "" {
			value.Content = append(value.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "profile"},
				&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: profile},
			)
		}
		return value
	}
	child := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	node.Content = append(node.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		child,
	)
	return child
}

func loadYAMLDocument(configPath string) (*yaml.Node, error) {
	data, err := configstore.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return configbootstrap.NewEmptyDocument(), nil
		}
		return nil, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return configbootstrap.NewEmptyDocument(), nil
	}
	return configbootstrap.LoadDocumentBytes(data)
}

func isInvalidConfigYAMLError(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "invalid config yaml")
}

// skillsLoadFromConfigFile returns skills.load from the config file on disk, or nil if it can't be read.
func skillsLoadFromConfigFile(configPath string) []string {
	data, err := configstore.ReadFile(configPath)
	if err != nil {
		return nil
	}
	reader := viper.New()
	reader.SetConfigType("yaml")
	if err := reader.ReadConfig(bytes.NewReader(data)); err != nil {
		return nil
	}
	return reader.GetStringSlice("skills.load")
}

func validateAgentSkillsLoad(reader *viper.Viper, previous []string) error {
	cfg := skillsutil.SkillsConfigFromReader(reader)
	requested, err := normalizeSkillLoadSettings(cfg.Requested)
	if err != nil {
		return err
	}
	if len(requested) == 0 || (len(requested) == 1 && requested[0] == "*") {
		return nil
	}
	existing := map[string]bool{}
	for _, value := range previous {
		existing[strings.ToLower(strings.TrimSpace(value))] = true
	}
	unchanged := len(existing) == len(requested)
	for _, query := range requested {
		unchanged = unchanged && existing[strings.ToLower(query)]
	}
	if unchanged {
		return nil
	}
	discovered, err := skills.Discover(skills.DiscoverOptions{Roots: cfg.Roots})
	if err != nil {
		return err
	}
	for i, sk := range discovered {
		loaded, err := skills.LoadFrontmatter(sk, 64*1024)
		if err != nil {
			return err
		}
		discovered[i] = loaded
	}
	seenResolved := map[string]string{}
	for _, query := range requested {
		sk, err := skills.Resolve(discovered, query)
		if err != nil {
			if existing[strings.ToLower(query)] {
				continue
			}
			return fmt.Errorf("unknown skill %q", query)
		}
		key := strings.ToLower(strings.TrimSpace(sk.ID))
		if prev, ok := seenResolved[key]; ok {
			return fmt.Errorf("duplicate skill %q matches %q", query, prev)
		}
		seenResolved[key] = query
	}
	return nil
}

func normalizeSkillLoadSettings(values []string) ([]string, error) {
	seen := make(map[string]struct{}, len(values))
	normalized := make([]string, 0, len(values))
	wildcard := false
	for _, raw := range values {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		if strings.ContainsAny(value, "\r\n") {
			return nil, fmt.Errorf("skills.load entries must be one skill per item")
		}
		if value == "*" {
			wildcard = true
		}
		key := strings.ToLower(value)
		if _, ok := seen[key]; ok {
			return nil, fmt.Errorf("duplicate skill %q", value)
		}
		seen[key] = struct{}{}
		normalized = append(normalized, value)
	}
	if wildcard && len(normalized) > 1 {
		return nil, fmt.Errorf("skills.load wildcard '*' must be the only entry")
	}
	return normalized, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func normalizeAgentSettingsConfigView(settings FileSettings, doc *yaml.Node) FileSettings {
	if !agentSettingsYAMLHasLLMKey(doc, "endpoint") {
		settings.LLM.Endpoint = ""
	}
	if !agentSettingsYAMLHasLLMKey(doc, "model") {
		settings.LLM.Model = ""
	}
	settings.LLM.Profiles = sortAgentSettingsProfilesByYAMLOrder(settings.LLM.Profiles, doc)
	return settings
}

func buildAgentSettingsResponseView(
	settings FileSettings,
	doc *yaml.Node,
	runtimeLLM LLMSettingsPayload,
) (FileSettings, EnvManagedPayload, SecretFieldsPayload) {
	settings = normalizeAgentSettingsConfigView(settings, doc)
	if runtimeLLM.CurrentProfile != "" {
		settings.LLM.CurrentProfile = runtimeLLM.CurrentProfile
	}
	envManaged := CurrentEnvManaged(runtimeLLM.Provider)
	llmNode := agentSettingsYAMLLLMNode(doc)
	defaultProvider := strings.TrimSpace(settings.LLM.Provider)
	if field, ok := envManaged.LLM["provider"]; ok && strings.TrimSpace(field.Value) != "" {
		defaultProvider = strings.TrimSpace(field.Value)
	}
	envManaged.LLM = applyAgentSettingsYAMLEnvManaged(
		&settings.LLM.LLMConfigFieldsPayload,
		envManaged.LLM,
		llmNode,
		defaultProvider,
	)
	settings.LLM.Profiles, envManaged.LLMProfiles = buildAgentSettingsProfileResponseView(
		settings.LLM.Profiles,
		llmNode,
	)
	if len(envManaged.LLM) == 0 {
		envManaged.LLM = nil
	}
	if len(envManaged.LLMProfiles) == 0 {
		envManaged.LLMProfiles = nil
	}
	secretFields := buildAgentSecretFields(settings.LLM, doc, envManaged)
	redactAgentSettingsSecrets(&settings.LLM)
	return settings, envManaged, secretFields
}

func buildAgentSettingsProfileResponseView(
	profiles []LLMProfileSettingsPayload,
	llmNode *yaml.Node,
) ([]LLMProfileSettingsPayload, map[string]map[string]EnvManagedField) {
	if len(profiles) == 0 {
		return profiles, nil
	}
	profilesNode := configbootstrap.FindMappingValue(llmNode, "profiles")
	out := append([]LLMProfileSettingsPayload(nil), profiles...)
	envManaged := map[string]map[string]EnvManagedField{}
	for i := range out {
		name := strings.TrimSpace(out[i].Name)
		if name == "" {
			continue
		}
		profileNode := configbootstrap.FindMappingValue(profilesNode, name)
		profileFields := ResolveInferenceProviderSettingsFields(out[i].LLMConfigFieldsPayload)
		fields := applyAgentSettingsYAMLEnvManaged(
			&out[i].LLMConfigFieldsPayload,
			nil,
			profileNode,
			strings.TrimSpace(profileFields.Provider),
		)
		if len(fields) == 0 {
			continue
		}
		envManaged[name] = fields
	}
	if len(envManaged) == 0 {
		return out, nil
	}
	return out, envManaged
}

func applyAgentSettingsYAMLEnvManaged(
	fields *LLMConfigFieldsPayload,
	envManaged map[string]EnvManagedField,
	node *yaml.Node,
	provider string,
) map[string]EnvManagedField {
	if fields == nil {
		return envManaged
	}
	if _, ok := envManaged["inference_provider"]; !ok {
		if field, ok := YAMLManagedField(node, provider, "inference_provider"); ok {
			if envManaged == nil {
				envManaged = map[string]EnvManagedField{}
			}
			envManaged["inference_provider"] = field
		}
	}
	if _, ok := envManaged["provider"]; !ok {
		if field, ok := YAMLManagedField(node, provider, "provider"); ok {
			if envManaged == nil {
				envManaged = map[string]EnvManagedField{}
			}
			envManaged["provider"] = field
		}
	}
	effectiveProvider := firstNonEmpty(strings.TrimSpace(fields.Provider), provider)
	if field, ok := envManaged["provider"]; ok && strings.TrimSpace(field.Value) != "" {
		effectiveProvider = strings.TrimSpace(field.Value)
	}
	for _, fieldName := range []string{
		"endpoint",
		"model",
		"context_window_tokens",
		"api_key",
		"bedrock_aws_key",
		"bedrock_aws_secret",
		"bedrock_region",
		"bedrock_model_arn",
		"cloudflare_api_token",
		"cloudflare_account_id",
		"reasoning_effort",
		"tools_emulation_mode",
	} {
		if _, ok := envManaged[fieldName]; ok {
			continue
		}
		field, ok := YAMLManagedField(node, effectiveProvider, fieldName)
		if !ok {
			continue
		}
		if envManaged == nil {
			envManaged = map[string]EnvManagedField{}
		}
		envManaged[fieldName] = field
	}
	RedactManagedLLMSecrets(fields, envManaged, effectiveProvider)
	if len(envManaged) == 0 {
		return nil
	}
	return envManaged
}

func YAMLManagedField(
	node *yaml.Node,
	provider string,
	field string,
) (EnvManagedField, bool) {
	for _, current := range agentSettingsYAMLFieldNodes(node, provider, field) {
		entry, ok := YAMLPlaceholderField(current, field)
		if ok {
			return entry, true
		}
	}
	return EnvManagedField{}, false
}

func agentSettingsYAMLFieldNodes(node *yaml.Node, provider, field string) []*yaml.Node {
	fieldPathSets := [][]string{}
	switch strings.TrimSpace(field) {
	case "inference_provider":
		fieldPathSets = [][]string{{"inference_provider"}}
	case "provider":
		fieldPathSets = [][]string{{"provider"}}
	case "endpoint":
		normalizedProvider := strings.ToLower(strings.TrimSpace(provider))
		if normalizedProvider != "xai_oauth" {
			fieldPathSets = [][]string{{"endpoint"}}
		}
	case "model":
		fieldPathSets = [][]string{{"model"}}
		if strings.EqualFold(strings.TrimSpace(provider), "azure") {
			fieldPathSets = append([][]string{{"azure", "deployment"}}, fieldPathSets...)
		}
	case "context_window_tokens":
		fieldPathSets = [][]string{{"context_window_tokens"}}
	case "api_key":
		normalizedProvider := strings.ToLower(strings.TrimSpace(provider))
		if normalizedProvider != "cloudflare" && normalizedProvider != "bedrock" &&
			normalizedProvider != "xai_oauth" {
			fieldPathSets = [][]string{{"api_key"}}
		}
	case "bedrock_aws_key":
		fieldPathSets = [][]string{{"bedrock", "aws_key"}}
	case "bedrock_aws_secret":
		fieldPathSets = [][]string{{"bedrock", "aws_secret"}}
	case "bedrock_aws_session_token":
		fieldPathSets = [][]string{{"bedrock", "aws_session_token"}}
	case "bedrock_region":
		fieldPathSets = [][]string{{"bedrock", "region"}}
	case "bedrock_model_arn":
		fieldPathSets = [][]string{{"bedrock", "model_arn"}}
	case "cloudflare_api_token":
		normalizedProvider := strings.ToLower(strings.TrimSpace(provider))
		if normalizedProvider != "openai_codex" && normalizedProvider != "xai_oauth" {
			fieldPathSets = [][]string{{"cloudflare", "api_token"}}
		}
		if strings.EqualFold(strings.TrimSpace(provider), "cloudflare") {
			fieldPathSets = append(fieldPathSets, []string{"api_key"})
		}
	case "cloudflare_account_id":
		normalizedProvider := strings.ToLower(strings.TrimSpace(provider))
		if normalizedProvider != "xai_oauth" {
			fieldPathSets = [][]string{{"cloudflare", "account_id"}}
		}
	case "reasoning_effort":
		fieldPathSets = [][]string{{"reasoning_effort"}}
	case "tools_emulation_mode":
		fieldPathSets = [][]string{{"tools_emulation_mode"}}
	}
	nodes := make([]*yaml.Node, 0, len(fieldPathSets))
	for _, path := range fieldPathSets {
		current := node
		for _, key := range path {
			current = configbootstrap.FindMappingValue(current, key)
			if current == nil {
				break
			}
		}
		if current != nil {
			nodes = append(nodes, current)
		}
	}
	return nodes
}

func YAMLPlaceholderField(
	node *yaml.Node,
	field string,
) (EnvManagedField, bool) {
	if node == nil || node.Kind != yaml.ScalarNode {
		return EnvManagedField{}, false
	}
	value := strings.TrimSpace(node.Value)
	ref, ok := secref.ParseSingleRef(value)
	if !ok {
		return EnvManagedField{}, false
	}
	out := EnvManagedField{RawValue: value}
	if ref.Kind == secref.RefKindAWSSecretsManager {
		out.Source = string(secref.RefKindAWSSecretsManager)
		return out, true
	}
	if ref.Kind != secref.RefKindEnv || strings.TrimSpace(ref.EnvName) == "" {
		return EnvManagedField{}, false
	}
	out.EnvName = ref.EnvName
	switch strings.TrimSpace(field) {
	case "api_key", "bedrock_aws_key", "bedrock_aws_secret", "bedrock_aws_session_token", "cloudflare_api_token":
	default:
		if resolved, ok := os.LookupEnv(ref.EnvName); ok {
			out.Value = strings.TrimSpace(resolved)
		}
	}
	return out, true
}

func buildAgentSecretFields(settings LLMSettingsPayload, doc *yaml.Node, managed EnvManagedPayload) SecretFieldsPayload {
	out := SecretFieldsPayload{}
	llmNode := agentSettingsYAMLLLMNode(doc)
	out.LLM = mergeManagedSecretStatuses(llmSecretFieldStatuses(llmNode, settings.Provider), managed.LLM)
	profilesNode := configbootstrap.FindMappingValue(llmNode, "profiles")
	for _, profile := range settings.Profiles {
		name := strings.TrimSpace(profile.Name)
		if name == "" {
			continue
		}
		profileNode := configbootstrap.FindMappingValue(profilesNode, name)
		statuses := mergeManagedSecretStatuses(llmSecretFieldStatuses(profileNode, profile.Provider), managed.LLMProfiles[name])
		if len(statuses) == 0 {
			continue
		}
		if out.LLMProfiles == nil {
			out.LLMProfiles = map[string]map[string]SecretFieldStatus{}
		}
		out.LLMProfiles[name] = statuses
	}
	return out
}

func mergeManagedSecretStatuses(statuses map[string]SecretFieldStatus, managed map[string]EnvManagedField) map[string]SecretFieldStatus {
	for _, field := range llmSecretFieldNames {
		entry, ok := managed[field]
		if !ok {
			continue
		}
		if statuses == nil {
			statuses = map[string]SecretFieldStatus{}
		}
		source := strings.TrimSpace(entry.Source)
		if source == "" {
			source = string(secref.RefKindEnv)
		}
		statuses[field] = SecretFieldStatus{Configured: true, Source: source, Editable: false}
	}
	return statuses
}

func llmSecretFieldStatuses(node *yaml.Node, provider string) map[string]SecretFieldStatus {
	statuses := map[string]SecretFieldStatus{}
	for _, field := range llmSecretFieldNames {
		for _, current := range agentSettingsYAMLFieldNodes(node, provider, field) {
			value := strings.TrimSpace(current.Value)
			if value == "" {
				continue
			}
			status := SecretFieldStatus{Configured: true, Source: "file", Editable: true}
			if ref, ok := secref.ParseSingleRef(value); ok {
				switch ref.Kind {
				case secref.RefKindEnv:
					status.Source = string(secref.RefKindEnv)
					status.Editable = false
				case secref.RefKindAWSSecretsManager:
					status.Source = string(secref.RefKindAWSSecretsManager)
					status.Editable = false
				case secref.RefKindOS:
					status.Source = string(secref.RefKindOS)
				}
			}
			statuses[field] = status
			break
		}
	}
	if len(statuses) == 0 {
		return nil
	}
	return statuses
}

func redactAgentSettingsSecrets(settings *LLMSettingsPayload) {
	if settings == nil {
		return
	}
	redactLLMConfigFields(&settings.LLMConfigFieldsPayload)
	for i := range settings.Profiles {
		redactLLMConfigFields(&settings.Profiles[i].LLMConfigFieldsPayload)
	}
}

func redactLLMConfigFields(fields *LLMConfigFieldsPayload) {
	if fields == nil {
		return
	}
	fields.APIKey = ""
	fields.BedrockAWSKey = ""
	fields.BedrockAWSSecret = ""
	fields.BedrockAWSSessionToken = ""
	fields.CloudflareAPIToken = ""
}

func agentSettingsYAMLLLMNode(doc *yaml.Node) *yaml.Node {
	root, err := configbootstrap.DocumentMapping(doc)
	if err != nil {
		return nil
	}
	return configbootstrap.FindMappingValue(root, llmSettingsKey)
}

func sortAgentSettingsProfilesByYAMLOrder(profiles []LLMProfileSettingsPayload, doc *yaml.Node) []LLMProfileSettingsPayload {
	if len(profiles) <= 1 {
		return profiles
	}
	order := agentSettingsYAMLProfileOrder(doc)
	if len(order) == 0 {
		return profiles
	}
	indexByName := make(map[string]int, len(order))
	for idx, name := range order {
		indexByName[name] = idx
	}
	out := append([]LLMProfileSettingsPayload(nil), profiles...)
	sort.SliceStable(out, func(i, j int) bool {
		left := strings.TrimSpace(out[i].Name)
		right := strings.TrimSpace(out[j].Name)
		leftIndex, leftOK := indexByName[left]
		rightIndex, rightOK := indexByName[right]
		switch {
		case leftOK && rightOK:
			return leftIndex < rightIndex
		case leftOK:
			return true
		case rightOK:
			return false
		default:
			return left < right
		}
	})
	return out
}

func agentSettingsYAMLProfileOrder(doc *yaml.Node) []string {
	root, err := configbootstrap.DocumentMapping(doc)
	if err != nil {
		return nil
	}
	llmNode := configbootstrap.FindMappingValue(root, llmSettingsKey)
	if llmNode == nil || llmNode.Kind != yaml.MappingNode {
		return nil
	}
	profilesNode := configbootstrap.FindMappingValue(llmNode, "profiles")
	if profilesNode == nil || profilesNode.Kind != yaml.MappingNode {
		return nil
	}
	order := make([]string, 0, len(profilesNode.Content)/2)
	for i := 0; i+1 < len(profilesNode.Content); i += 2 {
		if name := strings.TrimSpace(profilesNode.Content[i].Value); name != "" {
			order = append(order, name)
		}
	}
	return order
}

func agentSettingsYAMLHasLLMKey(doc *yaml.Node, key string) bool {
	root, err := configbootstrap.DocumentMapping(doc)
	if err != nil {
		return false
	}
	llmNode := configbootstrap.FindMappingValue(root, llmSettingsKey)
	if llmNode == nil || llmNode.Kind != yaml.MappingNode {
		return false
	}
	return configbootstrap.FindMappingValue(llmNode, key) != nil
}

func readAgentSettingsFromReader(r interface {
	llmutil.ConfigReader
	GetBool(string) bool
	IsSet(string) bool
}) (FileSettings, error) {
	if r == nil {
		return FileSettings{}, fmt.Errorf("config reader is nil")
	}
	values, err := llmutil.RuntimeValuesFromReader(r)
	if err != nil {
		return FileSettings{}, err
	}
	return FileSettings{
		LLM: SettingsPayloadFromRuntimeValues(values),
		Tools: ToolsSettingsPayload{
			WriteFile:        ToolEnabledPayload{Enabled: r.GetBool("tools.write_file.enabled")},
			Spawn:            ToolEnabledPayload{Enabled: r.GetBool("tools.spawn.enabled")},
			Coder:            ToolEnabledPayload{Enabled: r.GetBool("tools.coder.enabled")},
			ContactsSend:     ToolEnabledPayload{Enabled: r.GetBool("tools.contacts_send.enabled")},
			JobManage:        ToolEnabledPayload{Enabled: jobconfig.ToolEnabled(r)},
			LegacyTodoUpdate: ToolEnabledPayload{Enabled: jobconfig.ToolEnabled(r)},
			PlanCreate:       ToolEnabledPayload{Enabled: r.GetBool("tools.plan_create.enabled")},
			CodeMode:         ToolEnabledPayload{Enabled: r.GetBool("tools.codemode.enabled")},
			ToolSearch:       ToolEnabledPayload{Enabled: r.GetBool("tools.tool_search.enabled")},
			URLFetch:         ToolEnabledPayload{Enabled: r.GetBool("tools.url_fetch.enabled")},
			WebSearch:        ToolEnabledPayload{Enabled: r.GetBool("tools.web_search.enabled")},
			Bash:             ToolEnabledPayload{Enabled: r.GetBool("tools.bash.enabled")},
			PowerShell:       ToolEnabledPayload{Enabled: r.GetBool("tools.powershell.enabled")},
			ImageGenerate:    ToolEnabledPayload{Enabled: r.GetBool("tools.image_generate.enabled")},
			ImageEdit:        ToolEnabledPayload{Enabled: r.GetBool("tools.image_edit.enabled")},
			AgentNameSet:     agent.NormalizeWorkerNameSet(r.GetString(agentNameSetConfigPath)),
			AgentRoleSet:     strings.TrimSpace(r.GetString(rolesets.WorkerConfigKey)),
		},
		Avatars: avatarsSettingsFromReader(r),
	}, nil
}
