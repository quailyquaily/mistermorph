package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/fsstore"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/secref"
)

const (
	maxConfigFields      = 32
	configDirName        = ".config"
	builtinConfigDirName = ".builtin"

	ConfigTypeString  = "string"
	ConfigTypeText    = "text"
	ConfigTypeNumber  = "number"
	ConfigTypeBoolean = "boolean"
	ConfigTypeSelect  = "select"
	ConfigTypePath    = "path"
	ConfigTypeSecret  = "secret"
)

var configKeyRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// ConfigOption is one choice of a "select" config field.
type ConfigOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// ConfigField is one user-configurable setting declared in .morph-plugin/plugin.json.
type ConfigField struct {
	Key         string         `json:"key"`
	Type        string         `json:"type"`
	Label       string         `json:"label,omitempty"`
	Description string         `json:"description,omitempty"`
	Placeholder string         `json:"placeholder,omitempty"`
	Default     any            `json:"default,omitempty"`
	Required    bool           `json:"required,omitempty"`
	Min         *float64       `json:"min,omitempty"`
	Max         *float64       `json:"max,omitempty"`
	Integer     bool           `json:"integer,omitempty"`
	Options     []ConfigOption `json:"options,omitempty"`
	Env         string         `json:"env,omitempty"`
}

// SecretFieldStatus reports whether a secret config field is set and where its value lives, without
// ever exposing the secret value itself.
type SecretFieldStatus struct {
	Configured bool   `json:"configured"`
	Source     string `json:"source,omitempty"`
}

// ConfigSnapshot is the non-secret effective values, secret statuses, and missing required keys of
// an installed plugin.
type ConfigSnapshot struct {
	Values  map[string]any               `json:"values,omitempty"`
	Secrets map[string]SecretFieldStatus `json:"secrets,omitempty"`
	Missing []string                     `json:"missing,omitempty"`
}

// ConfigUpdate changes a plugin's stored configuration.
type ConfigUpdate struct {
	// Values sets non-secret fields by key. Omitted keys keep their stored values.
	Values map[string]any `json:"values,omitempty"`
	// Secrets updates secret fields by key: an omitted key is left untouched, "" clears it, and a
	// non-empty string stores the new secret (or secret reference).
	Secrets map[string]string `json:"secrets,omitempty"`
	// Unset deletes the stored values of the named keys so defaults apply (and clears secrets).
	Unset []string `json:"unset,omitempty"`
}

type storedPluginConfig struct {
	Values map[string]any `json:"values,omitempty"`
}

func checkPluginEnvName(file, where, name string) error {
	upper := strings.ToUpper(name)
	switch {
	case !envNameRE.MatchString(name):
		return fmt.Errorf("%s: %s: invalid env name %q", file, where, name)
	case upper == "PATH", upper == "HOME", upper == "SHELL", upper == "IFS", upper == "BASH_ENV", upper == "ENV",
		strings.HasPrefix(upper, "LD_"), strings.HasPrefix(upper, "DYLD_"),
		strings.HasPrefix(upper, "MISTERMORPH_"), strings.HasPrefix(upper, "MISTER_MORPH_"),
		strings.HasPrefix(upper, "MORPH_PLUGIN_"), strings.HasPrefix(upper, "MORPH_PROJECT_"),
		strings.HasPrefix(upper, "MORPH_CANVAS_"),
		strings.HasPrefix(upper, "CLAUDE_"):
		return fmt.Errorf("%s: %s: %s cannot be set by a plugin", file, where, name)
	}
	return nil
}

// parseManifestConfig reads and validates the `config` array of a native manifest.
func parseManifestConfig(file string, raw json.RawMessage, staticEnv map[string]string) ([]ConfigField, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil, fmt.Errorf("%s: config must be a list of fields", file)
	}
	if len(items) == 0 {
		return nil, nil
	}
	if len(items) > maxConfigFields {
		return nil, fmt.Errorf("%s: config declares %d fields (at most %d)", file, len(items), maxConfigFields)
	}
	seenKeys := make(map[string]bool, len(items))
	seenEnv := make(map[string]bool, len(items)+len(staticEnv))
	for k := range staticEnv {
		seenEnv[strings.ToUpper(k)] = true
	}

	out := make([]ConfigField, 0, len(items))
	for i, item := range items {
		var decoded struct {
			Key         string          `json:"key"`
			Type        string          `json:"type"`
			Label       string          `json:"label"`
			Description string          `json:"description"`
			Placeholder string          `json:"placeholder"`
			Default     json.RawMessage `json:"default"`
			Required    bool            `json:"required"`
			Min         *float64        `json:"min"`
			Max         *float64        `json:"max"`
			Integer     bool            `json:"integer"`
			Options     []ConfigOption  `json:"options"`
			Env         string          `json:"env"`
		}
		dec := json.NewDecoder(bytes.NewReader(item))
		dec.UseNumber()
		if err := dec.Decode(&decoded); err != nil {
			return nil, fmt.Errorf("%s: config[%d]: %w", file, i, err)
		}
		key := strings.TrimSpace(decoded.Key)
		if !configKeyRE.MatchString(key) {
			return nil, fmt.Errorf("%s: config[%d]: invalid key %q (must match %s)", file, i, decoded.Key, configKeyRE.String())
		}
		if seenKeys[key] {
			return nil, fmt.Errorf("%s: config[%d]: duplicate key %q", file, i, key)
		}
		seenKeys[key] = true

		kind := strings.TrimSpace(decoded.Type)
		switch kind {
		case ConfigTypeString, ConfigTypeText, ConfigTypeNumber, ConfigTypeBoolean, ConfigTypeSelect, ConfigTypePath, ConfigTypeSecret:
		default:
			return nil, fmt.Errorf("%s: config.%s: unknown type %q", file, key, decoded.Type)
		}

		desc := strings.TrimSpace(decoded.Description)
		field := ConfigField{
			Key:         key,
			Type:        kind,
			Label:       strings.TrimSpace(decoded.Label),
			Description: desc,
			Placeholder: strings.TrimSpace(decoded.Placeholder),
			Required:    decoded.Required,
		}

		if envName := strings.TrimSpace(decoded.Env); envName != "" {
			if err := checkPluginEnvName(file, "config."+key, envName); err != nil {
				return nil, err
			}
			upperEnv := strings.ToUpper(envName)
			if seenEnv[upperEnv] {
				return nil, fmt.Errorf("%s: config.%s: duplicate env variable %q", file, key, envName)
			}
			seenEnv[upperEnv] = true
			field.Env = envName
		}

		switch kind {
		case ConfigTypeSecret:
			if len(bytes.TrimSpace(decoded.Default)) > 0 && !bytes.Equal(bytes.TrimSpace(decoded.Default), []byte("null")) {
				return nil, fmt.Errorf("%s: config.%s: secret field cannot declare a default value", file, key)
			}
		case ConfigTypeNumber:
			if decoded.Min != nil {
				if math.IsNaN(*decoded.Min) || math.IsInf(*decoded.Min, 0) {
					return nil, fmt.Errorf("%s: config.%s: invalid min", file, key)
				}
				v := *decoded.Min
				field.Min = &v
			}
			if decoded.Max != nil {
				if math.IsNaN(*decoded.Max) || math.IsInf(*decoded.Max, 0) {
					return nil, fmt.Errorf("%s: config.%s: invalid max", file, key)
				}
				v := *decoded.Max
				field.Max = &v
			}
			if field.Min != nil && field.Max != nil && *field.Min > *field.Max {
				return nil, fmt.Errorf("%s: config.%s: min cannot exceed max", file, key)
			}
			field.Integer = decoded.Integer
		case ConfigTypeSelect:
			if len(decoded.Options) == 0 {
				return nil, fmt.Errorf("%s: config.%s: select field must declare options", file, key)
			}
			seenOpts := make(map[string]bool, len(decoded.Options))
			opts := make([]ConfigOption, 0, len(decoded.Options))
			for j, opt := range decoded.Options {
				val := strings.TrimSpace(opt.Value)
				if val == "" {
					return nil, fmt.Errorf("%s: config.%s.options[%d]: value is required", file, key, j)
				}
				if seenOpts[val] {
					return nil, fmt.Errorf("%s: config.%s.options[%d]: duplicate value %q", file, key, j, val)
				}
				seenOpts[val] = true
				lbl := strings.TrimSpace(opt.Label)
				if lbl == "" {
					lbl = val
				}
				opts = append(opts, ConfigOption{Value: val, Label: lbl})
			}
			field.Options = opts
		}

		if rawDef := bytes.TrimSpace(decoded.Default); len(rawDef) > 0 && !bytes.Equal(rawDef, []byte("null")) {
			var defVal any
			decDef := json.NewDecoder(bytes.NewReader(rawDef))
			decDef.UseNumber()
			if err := decDef.Decode(&defVal); err != nil {
				return nil, fmt.Errorf("%s: config.%s: invalid default: %w", file, key, err)
			}
			coerced, hasVal, err := coerceNonSecretValue(field, defVal)
			if err != nil || !hasVal {
				if err == nil {
					err = errors.New("default value cannot be empty")
				}
				return nil, fmt.Errorf("%s: config.%s: invalid default: %w", file, key, err)
			}
			field.Default = coerced
		}
		out = append(out, field)
	}
	return out, nil
}

// coerceNonSecretValue validates and normalizes a value for a non-secret ConfigField.
// When clearable empty input is passed (nil, or "" for number), hasValue is false and err is nil.
func coerceNonSecretValue(field ConfigField, raw any) (any, bool, error) {
	if raw == nil {
		return nil, false, nil
	}
	switch field.Type {
	case ConfigTypeString, ConfigTypeText, ConfigTypePath:
		s, ok := raw.(string)
		if !ok {
			return nil, false, errors.New("must be a string")
		}
		if field.Type == ConfigTypeString || field.Type == ConfigTypePath {
			s = strings.TrimSpace(s)
		}
		if s == "" && field.Default == nil {
			return "", false, nil
		}
		return s, true, nil

	case ConfigTypeBoolean:
		b, ok := raw.(bool)
		if !ok {
			return nil, false, errors.New("must be a boolean")
		}
		return b, true, nil

	case ConfigTypeSelect:
		s, ok := raw.(string)
		if !ok {
			return nil, false, errors.New("must be a string")
		}
		s = strings.TrimSpace(s)
		if s == "" {
			if field.Default == nil {
				return "", false, nil
			}
			return nil, false, errors.New("must choose one of the options")
		}
		for _, opt := range field.Options {
			if opt.Value == s {
				return s, true, nil
			}
		}
		return nil, false, fmt.Errorf("%q is not one of the allowed options", s)

	case ConfigTypeNumber:
		var num float64
		switch v := raw.(type) {
		case json.Number:
			if strings.TrimSpace(v.String()) == "" {
				return nil, false, nil
			}
			parsed, err := v.Float64()
			if err != nil {
				return nil, false, errors.New("must be a number")
			}
			num = parsed
		case float64:
			num = v
		case int:
			num = float64(v)
		case int64:
			num = float64(v)
		case string:
			trimmed := strings.TrimSpace(v)
			if trimmed == "" {
				return nil, false, nil
			}
			parsed, err := strconv.ParseFloat(trimmed, 64)
			if err != nil {
				return nil, false, errors.New("must be a number")
			}
			num = parsed
		default:
			return nil, false, errors.New("must be a number")
		}
		if math.IsNaN(num) || math.IsInf(num, 0) {
			return nil, false, errors.New("must be a finite number")
		}
		if field.Integer && math.Trunc(num) != num {
			return nil, false, errors.New("must be an integer")
		}
		if field.Min != nil && num < *field.Min {
			return nil, false, fmt.Errorf("must be at least %s", formatConfigNumber(*field.Min))
		}
		if field.Max != nil && num > *field.Max {
			return nil, false, fmt.Errorf("must be at most %s", formatConfigNumber(*field.Max))
		}
		if field.Integer {
			return int64(num), true, nil
		}
		return num, true, nil
	}
	return nil, false, fmt.Errorf("unsupported type %q", field.Type)
}

func formatConfigNumber(v float64) string {
	if math.Trunc(v) == v && math.Abs(v) < 1e15 {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func formatConfigEnvValue(field ConfigField, val any) (string, bool) {
	if val == nil {
		return "", false
	}
	switch field.Type {
	case ConfigTypeString, ConfigTypeText, ConfigTypeSelect:
		s, ok := val.(string)
		if !ok || s == "" {
			return "", false
		}
		return s, true
	case ConfigTypePath:
		s, ok := val.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return "", false
		}
		return pathutil.ExpandHomePath(s), true
	case ConfigTypeBoolean:
		b, ok := val.(bool)
		if !ok {
			return "", false
		}
		return strconv.FormatBool(b), true
	case ConfigTypeNumber:
		switch n := val.(type) {
		case int64:
			return strconv.FormatInt(n, 10), true
		case int:
			return strconv.Itoa(n), true
		case float64:
			return formatConfigNumber(n), true
		case json.Number:
			return n.String(), true
		}
	}
	return "", false
}

func secretSourceKind(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	ref, ok := secref.ParseSingleRef(raw)
	if !ok {
		return "file"
	}
	switch ref.Kind {
	case secref.RefKindOS:
		return "os"
	case secref.RefKindEnv:
		return "env"
	case secref.RefKindAWSSecretsManager:
		return "aws-sm"
	default:
		return "file"
	}
}

func osSecretIDOf(raw string) string {
	ref, ok := secref.ParseSingleRef(strings.TrimSpace(raw))
	if ok && ref.Kind == secref.RefKindOS {
		return ref.SecretID
	}
	return ""
}

func (s *Store) configDir() string        { return filepath.Join(s.dir, configDirName) }
func (s *Store) builtinConfigDir() string { return filepath.Join(s.configDir(), builtinConfigDirName) }

// legacySharedConfigBuiltins are the built-in plugins released before built-in configuration lived
// under .config/.builtin/. Their unnamespaced .config/<name>.json is read only while no external
// record of the same name exists in the index, and migrated on the next SetConfig. Built-in plugins
// introduced later (including channel-slack) never read .config/<name>.json.
var legacySharedConfigBuiltins = map[string]bool{
	"channel-discord": true,
	"channel-x":       true,
}

// ConfigPath is the 0600 file holding user-configured values (and secret references) for an
// external (non-built-in) plugin name, outside MORPH_PLUGIN_DATA.
func (s *Store) ConfigPath(name string) string {
	return filepath.Join(s.configDir(), name+".json")
}

func (s *Store) configPath(name string, builtin bool) string {
	if builtin {
		return filepath.Join(s.builtinConfigDir(), name+".json")
	}
	return s.ConfigPath(name)
}

func (s *Store) hasExternalRecord(name string) bool {
	if s == nil {
		return false
	}
	var idx index
	ok, err := fsstore.ReadJSON(s.indexPath(), &idx)
	if err != nil {
		return true
	}
	if !ok {
		return false
	}
	for _, r := range idx.Plugins {
		if !r.Builtin && strings.EqualFold(r.Name, name) {
			return true
		}
	}
	return false
}

func readStoredConfigFile(path string) (storedPluginConfig, bool, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return storedPluginConfig{}, false, nil
	}
	if err != nil {
		return storedPluginConfig{}, false, err
	}
	var out storedPluginConfig
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return storedPluginConfig{}, false, err
	}
	return out, true, nil
}

func (s *Store) readStoredConfigFor(name string, builtin bool) (storedPluginConfig, error) {
	if !ValidName(name) {
		return storedPluginConfig{}, nil
	}
	if !builtin {
		cfg, _, err := readStoredConfigFile(s.ConfigPath(name))
		return cfg, err
	}
	cfg, found, err := readStoredConfigFile(s.configPath(name, true))
	if err != nil || found {
		return cfg, err
	}
	if legacySharedConfigBuiltins[name] && !s.hasExternalRecord(name) {
		cfg, _, err := readStoredConfigFile(s.ConfigPath(name))
		return cfg, err
	}
	return storedPluginConfig{}, nil
}

func (s *Store) writeStoredConfigFor(name string, builtin bool, cfg storedPluginConfig) error {
	target := s.configPath(name, builtin)
	if len(cfg.Values) == 0 {
		if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
			return err
		}
	} else {
		if err := fsstore.WriteJSONAtomic(target, cfg, fsstore.FileOptions{
			FilePerm: 0o600,
			DirPerm:  0o700,
		}); err != nil {
			return err
		}
	}
	if builtin && legacySharedConfigBuiltins[name] && !s.hasExternalRecord(name) {
		_ = os.Remove(s.ConfigPath(name))
	}
	return nil
}

func (s *Store) deleteStoredPluginConfig(ctx context.Context, name string) {
	if !ValidName(name) {
		return
	}
	cfg, err := s.readStoredConfigFor(name, false)
	if err == nil && len(cfg.Values) > 0 {
		var secretIDs []string
		for _, v := range cfg.Values {
			if str, ok := v.(string); ok {
				if id := osSecretIDOf(str); id != "" {
					secretIDs = append(secretIDs, id)
				}
			}
		}
		if len(secretIDs) > 0 {
			secref.DeleteOSSecrets(ctx, s.effectiveOSStore(), secretIDs)
		}
	}
	_ = os.Remove(s.ConfigPath(name))
}

func (s *Store) configStamp() string {
	type stampedFile struct {
		label string
		path  string
	}
	var files []stampedFile
	collect := func(dir, prefix string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
				files = append(files, stampedFile{
					label: prefix + entry.Name(),
					path:  filepath.Join(dir, entry.Name()),
				})
			}
		}
	}
	collect(s.configDir(), "")
	collect(s.builtinConfigDir(), builtinConfigDirName+"/")
	if len(files) == 0 {
		return ""
	}
	sort.Slice(files, func(i, j int) bool { return files[i].label < files[j].label })
	var b strings.Builder
	for _, f := range files {
		info, err := os.Stat(f.path)
		if err != nil {
			continue
		}
		fmt.Fprintf(&b, "|%s:%d/%d", f.label, info.ModTime().UnixNano(), info.Size())
	}
	return b.String()
}

func (s *Store) readStoredConfigForPlugin(p *Plugin) (storedPluginConfig, error) {
	if s == nil || p == nil {
		return storedPluginConfig{}, nil
	}
	if p.localDir {
		records, err := s.List()
		if err != nil {
			return storedPluginConfig{}, err
		}
		matched := false
		for _, rec := range records {
			if strings.EqualFold(rec.Name, p.Name) {
				matched = !rec.Builtin && filepath.Clean(s.Root(rec)) == filepath.Clean(p.Root)
				break
			}
		}
		if !matched {
			return storedPluginConfig{}, nil
		}
	}
	return s.readStoredConfigFor(p.Name, p.Builtin)
}

// ConfigSnapshotOf computes the current non-secret values, secret storage tags, and missing
// required keys for p.
func (s *Store) ConfigSnapshotOf(p *Plugin) ConfigSnapshot {
	if p == nil || len(p.Config) == 0 {
		return ConfigSnapshot{}
	}
	stored, _ := s.readStoredConfigForPlugin(p)
	snap := ConfigSnapshot{}
	for _, field := range p.Config {
		raw, hasStored := stored.Values[field.Key]
		if field.Type == ConfigTypeSecret {
			if snap.Secrets == nil {
				snap.Secrets = map[string]SecretFieldStatus{}
			}
			str, _ := raw.(string)
			str = strings.TrimSpace(str)
			if str != "" {
				snap.Secrets[field.Key] = SecretFieldStatus{Configured: true, Source: secretSourceKind(str)}
			} else if field.Env != "" && strings.TrimSpace(os.Getenv(field.Env)) != "" {
				snap.Secrets[field.Key] = SecretFieldStatus{Configured: true, Source: "env"}
			} else {
				snap.Secrets[field.Key] = SecretFieldStatus{Configured: false}
				if field.Required {
					snap.Missing = append(snap.Missing, field.Key)
				}
			}
			continue
		}
		if snap.Values == nil {
			snap.Values = map[string]any{}
		}
		var effective any
		var present bool
		if hasStored {
			if v, ok, err := coerceNonSecretValue(field, raw); err == nil && ok {
				effective, present = v, true
			}
		}
		if !present && field.Env != "" {
			if envRaw := strings.TrimSpace(os.Getenv(field.Env)); envRaw != "" {
				if v, ok, err := coerceNonSecretValue(field, envRaw); err == nil && ok {
					effective, present = v, true
				}
			}
		}
		if !present && field.Default != nil {
			effective, present = field.Default, true
		}
		if !present && field.Type == ConfigTypeBoolean {
			effective = false
		}
		if effective != nil {
			snap.Values[field.Key] = effective
		}
		if field.Required && isMissingRequiredValue(field, effective, present) {
			snap.Missing = append(snap.Missing, field.Key)
		}
	}
	return snap
}

// OwnConfigKeys are the settings of p the owner gave a value: one saved for the plugin, or the
// environment variable the field names. A setting that only has its default is not among them.
func (s *Store) OwnConfigKeys(p *Plugin) map[string]bool {
	own := map[string]bool{}
	if p == nil {
		return own
	}
	var stored storedPluginConfig
	if s != nil {
		stored, _ = s.readStoredConfigForPlugin(p)
	}
	for _, field := range p.Config {
		raw, hasStored := stored.Values[field.Key]
		switch {
		case field.Type == ConfigTypeSecret:
			str, _ := raw.(string)
			own[field.Key] = strings.TrimSpace(str) != ""
		case hasStored:
			_, ok, err := coerceNonSecretValue(field, raw)
			own[field.Key] = err == nil && ok
		}
		if !own[field.Key] && field.Env != "" && strings.TrimSpace(os.Getenv(field.Env)) != "" {
			own[field.Key] = true
		}
		if !own[field.Key] {
			delete(own, field.Key)
		}
	}
	return own
}

func isMissingRequiredValue(field ConfigField, val any, present bool) bool {
	if !present || val == nil {
		return true
	}
	switch field.Type {
	case ConfigTypeString, ConfigTypeText, ConfigTypePath, ConfigTypeSelect:
		s, _ := val.(string)
		return strings.TrimSpace(s) == ""
	}
	return false
}

// configEnvName is the variable a hook reads the setting key from.
func configEnvName(key string) string { return "MORPH_PLUGIN_CONFIG_" + strings.ToUpper(key) }

// populatePluginConfigEnv resolves p's stored configuration (including secret references) into
// hook/canvas command environment variables and explicit shared tool environment variables.
func (s *Store) populatePluginConfigEnv(p *Plugin) {
	if p == nil || len(p.Config) == 0 {
		return
	}
	stored, _ := s.readStoredConfigForPlugin(p)
	var resolver *secref.Resolver
	for _, field := range p.Config {
		raw, hasStored := stored.Values[field.Key]
		var envVal string
		var ok bool

		if field.Type == ConfigTypeSecret {
			str, _ := raw.(string)
			str = strings.TrimSpace(str)
			if str == "" {
				continue
			}
			if resolver == nil {
				resolver = secref.NewResolver(s.effectiveSecretSource())
			}
			res, err := resolver.ResolveString(context.Background(), str, secref.Options{EnvMissing: secref.EnvMissingWarn})
			if err != nil || res.Value == "" {
				continue
			}
			envVal, ok = res.Value, true
		} else {
			var effective any
			if hasStored {
				if v, hasVal, err := coerceNonSecretValue(field, raw); err == nil && hasVal {
					effective = v
				}
			}
			if effective == nil && field.Default != nil {
				effective = field.Default
			}
			envVal, ok = formatConfigEnvValue(field, effective)
		}

		if !ok {
			continue
		}
		if p.configHookEnv == nil {
			p.configHookEnv = map[string]string{}
		}
		p.configHookEnv[configEnvName(field.Key)] = envVal
		if field.Env != "" {
			p.configHookEnv[field.Env] = envVal
			if p.configSharedEnv == nil {
				p.configSharedEnv = map[string]string{}
			}
			p.configSharedEnv[field.Env] = envVal
		}
	}
}

// SetConfig validates and persists configuration updates for an installed plugin. Secret values are
// written to the OS secret store when available (storing an opaque ${secret:...} reference on disk)
// and fall back to the 0600 config file on headless systems without a keyring.
func (s *Store) SetConfig(ctx context.Context, name string, update ConfigUpdate) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("plugin name is required")
	}
	return s.locked(func() error {
		records, err := s.List()
		if err != nil {
			return err
		}
		idx, err := find(records, name)
		if err != nil {
			return err
		}
		record := records[idx]
		p, err := s.Load(record)
		if err != nil {
			return err
		}
		if p.ConfigProblem != "" {
			return fmt.Errorf("plugin %q has an invalid config manifest: %s", record.Name, p.ConfigProblem)
		}
		if len(p.Config) == 0 {
			return fmt.Errorf("plugin %q declares no configuration fields", record.Name)
		}
		fieldsByKey := make(map[string]ConfigField, len(p.Config))
		for _, f := range p.Config {
			fieldsByKey[f.Key] = f
		}

		stored, err := s.readStoredConfigFor(record.Name, record.Builtin)
		if err != nil {
			return err
		}
		if stored.Values == nil {
			stored.Values = map[string]any{}
		}

		var retiredSecretIDs []string
		retireOldSecret := func(key string) {
			if prev, ok := stored.Values[key].(string); ok {
				if id := osSecretIDOf(prev); id != "" {
					retiredSecretIDs = append(retiredSecretIDs, id)
				}
			}
		}

		for _, key := range update.Unset {
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			if _, ok := fieldsByKey[key]; !ok {
				return fmt.Errorf("unknown config field %q", key)
			}
			retireOldSecret(key)
			delete(stored.Values, key)
		}

		for key, rawVal := range update.Values {
			field, ok := fieldsByKey[key]
			if !ok {
				return fmt.Errorf("unknown config field %q", key)
			}
			if field.Type == ConfigTypeSecret {
				return fmt.Errorf("%s: secret values must be sent in secrets", key)
			}
			coerced, hasVal, err := coerceNonSecretValue(field, rawVal)
			if err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
			if !hasVal {
				delete(stored.Values, key)
			} else {
				stored.Values[key] = coerced
			}
		}

		var createdSecretIDs []string
		osStore := s.effectiveOSStore()
		osStoreChecked := false
		osStoreUsable := false
		checkKeyring := func() bool {
			if !osStoreChecked {
				osStoreChecked = true
				osStoreUsable = osStore != nil && secref.CheckOSStore(ctx, osStore) == nil
			}
			return osStoreUsable
		}

		secretKeys := make([]string, 0, len(update.Secrets))
		for key := range update.Secrets {
			secretKeys = append(secretKeys, key)
		}
		sort.Strings(secretKeys)

		for _, key := range secretKeys {
			field, ok := fieldsByKey[key]
			if !ok {
				secref.DeleteOSSecrets(ctx, osStore, createdSecretIDs)
				return fmt.Errorf("unknown config field %q", key)
			}
			if field.Type != ConfigTypeSecret {
				secref.DeleteOSSecrets(ctx, osStore, createdSecretIDs)
				return fmt.Errorf("%s: is not a secret field", key)
			}
			val := strings.TrimSpace(update.Secrets[key])
			if val == "" {
				retireOldSecret(key)
				delete(stored.Values, key)
				continue
			}
			if _, isRef := secref.ParseSingleRef(val); isRef {
				if prev, _ := stored.Values[key].(string); strings.TrimSpace(prev) != val {
					retireOldSecret(key)
				}
				stored.Values[key] = val
				continue
			}
			if checkKeyring() {
				id, err := secref.NewOSSecretID()
				if err != nil {
					secref.DeleteOSSecrets(ctx, osStore, createdSecretIDs)
					return fmt.Errorf("%s: %w", key, err)
				}
				labelKey := "plugins." + record.Name + "." + key
				if record.Builtin {
					labelKey = "plugins.builtin." + record.Name + "." + key
				}
				if err := osStore.Put(ctx, id, labelKey, []byte(val)); err != nil {
					if !errors.Is(err, secref.ErrOSStoreUnavailable) {
						secref.DeleteOSSecrets(ctx, osStore, createdSecretIDs)
						return fmt.Errorf("%s: %w", key, err)
					}
					// Fallback to 0600 file when OS keyring refuses at runtime.
					retireOldSecret(key)
					stored.Values[key] = val
					continue
				}
				createdSecretIDs = append(createdSecretIDs, id)
				retireOldSecret(key)
				stored.Values[key] = secref.OSSecretRef(id)
			} else {
				retireOldSecret(key)
				stored.Values[key] = val
			}
		}

		if err := s.writeStoredConfigFor(record.Name, record.Builtin, stored); err != nil {
			secref.DeleteOSSecrets(ctx, osStore, createdSecretIDs)
			return err
		}
		if len(retiredSecretIDs) > 0 {
			secref.DeleteOSSecrets(ctx, osStore, retiredSecretIDs)
		}
		return nil
	})
}
