package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/quailyquaily/mistermorph/internal/toolparams"
	"github.com/quailyquaily/mistermorph/tools"
)

// ToolInputMapper projects canonical tool parameters to hook-facing aliases and canonicalizes
// PreToolUse updatedInput objects back into the tool's own parameter names.
type ToolInputMapper struct {
	// ToHookInput returns a deep-cloned map of canonical parameters enriched with any hook aliases
	// supported by the target tool.
	ToHookInput func(canonical map[string]any) map[string]any
	// Canonicalize maps supported hook aliases in updated back to the tool's actual parameter names
	// and rejects conflicting alias values deterministically.
	Canonicalize func(updated map[string]any) (map[string]any, error)
}

// ToolHookBeforeResult is the outcome of running a PreToolUse hook chain for one tool call.
type ToolHookBeforeResult struct {
	// Refusal, when non-empty, refuses the call (block, invalid updatedInput, or alias conflict).
	Refusal string
	// Updated reports whether any hook replaced the tool input via updatedInput.
	Updated bool
	// Params holds the canonicalized replacement parameters when Updated is true.
	Params map[string]any
	// UpdatedBy lists the plugins that updated the input, in execution order.
	UpdatedBy []string
}

type hookAliasPair struct {
	alias     string
	canonical string
}

var hookAliasPairs = []hookAliasPair{
	{alias: "file_path", canonical: "path"},
	{alias: "command", canonical: "cmd"},
}

type toolSchemaInfo struct {
	name                   string
	hasProperties          bool
	hasAdditionalProps     bool
	hasPatternProps        bool
	properties             map[string]bool
	hasSchema              bool
	resolvedStrict         *jsonschema.Resolved
	resolveErr             error
	activeAliasToCanonical map[string]string
	activeCanonicalToAlias map[string]string
}

func inspectToolSchema(tool tools.Tool) toolSchemaInfo {
	info := toolSchemaInfo{
		properties:             map[string]bool{},
		activeAliasToCanonical: map[string]string{},
		activeCanonicalToAlias: map[string]string{},
	}
	if tool == nil {
		return info
	}
	info.name = tool.Name()
	rawStr := strings.TrimSpace(tool.ParameterSchema())
	if rawStr == "" || rawStr == "{}" {
		return info
	}
	var rawObj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(rawStr), &rawObj); err != nil {
		info.hasSchema = true
		info.resolveErr = fmt.Errorf("invalid tool parameter schema: %w", err)
		return info
	}
	if len(rawObj) == 0 {
		return info
	}
	info.hasSchema = true
	_, info.hasProperties = rawObj["properties"]
	_, info.hasAdditionalProps = rawObj["additionalProperties"]
	_, info.hasPatternProps = rawObj["patternProperties"]

	var schema jsonschema.Schema
	if err := json.Unmarshal([]byte(rawStr), &schema); err != nil {
		info.resolveErr = fmt.Errorf("invalid tool parameter schema: %w", err)
		return info
	}
	for prop := range schema.Properties {
		info.properties[prop] = true
	}
	for _, pair := range hookAliasPairs {
		hasCanonical := info.properties[pair.canonical]
		hasAlias := info.properties[pair.alias]
		switch {
		case hasCanonical && !hasAlias:
			info.activeAliasToCanonical[pair.alias] = pair.canonical
			info.activeCanonicalToAlias[pair.canonical] = pair.alias
		case hasAlias && !hasCanonical:
			info.activeAliasToCanonical[pair.canonical] = pair.alias
			info.activeCanonicalToAlias[pair.alias] = pair.canonical
		}
	}
	if info.hasProperties && !info.hasAdditionalProps && !info.hasPatternProps {
		schema.AdditionalProperties = &jsonschema.Schema{Not: &jsonschema.Schema{}}
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		info.resolveErr = fmt.Errorf("resolve tool parameter schema: %w", err)
		return info
	}
	info.resolvedStrict = resolved
	return info
}

func (info toolSchemaInfo) mapper() ToolInputMapper {
	return ToolInputMapper{
		ToHookInput:  info.toHookInput,
		Canonicalize: info.canonicalize,
	}
}

func (info toolSchemaInfo) toHookInput(canonical map[string]any) map[string]any {
	out := cloneToolParams(canonical)
	if out == nil {
		out = map[string]any{}
	}
	for actual, alias := range info.activeCanonicalToAlias {
		val, exists := out[actual]
		if !exists || val == nil {
			continue
		}
		if _, aliasExists := out[alias]; !aliasExists {
			out[alias] = cloneToolValue(val)
		}
	}
	return out
}

func (info toolSchemaInfo) canonicalize(updated map[string]any) (map[string]any, error) {
	if updated == nil {
		return nil, errors.New("updatedInput must be a JSON object")
	}
	out := cloneToolParams(updated)
	if out == nil {
		out = map[string]any{}
	}
	// Deterministic alias order.
	aliases := make([]string, 0, len(info.activeAliasToCanonical))
	for alias := range info.activeAliasToCanonical {
		aliases = append(aliases, alias)
	}
	sort.Strings(aliases)

	for _, alias := range aliases {
		actual := info.activeAliasToCanonical[alias]
		aliasVal, hasAlias := out[alias]
		if !hasAlias {
			continue
		}
		if actualVal, hasActual := out[actual]; hasActual {
			if !toolValuesEqual(actualVal, aliasVal) {
				return nil, fmt.Errorf("conflicting alias parameters %q and %q", alias, actual)
			}
			delete(out, alias)
			continue
		}
		out[actual] = aliasVal
		delete(out, alias)
	}
	return toolparams.Normalize(info.name, out, func(key string) bool { return info.properties[key] })
}

func (info toolSchemaInfo) validate(params map[string]any) error {
	if params == nil {
		return errors.New("tool input must be a JSON object")
	}
	if !info.hasSchema {
		return nil
	}
	if info.resolveErr != nil {
		return info.resolveErr
	}
	if info.resolvedStrict == nil {
		return nil
	}
	normalized, err := normalizeToolParamsJSON(params)
	if err != nil {
		return err
	}
	return info.resolvedStrict.Validate(normalized)
}

func normalizeToolParamsJSON(params map[string]any) (map[string]any, error) {
	if params == nil {
		return nil, errors.New("tool input must be a JSON object")
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("encode tool input: %w", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode tool input: %w", err)
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

func cloneToolParams(params map[string]any) map[string]any {
	if params == nil {
		return nil
	}
	if len(params) == 0 {
		return map[string]any{}
	}
	if raw, err := json.Marshal(params); err == nil {
		var cloned map[string]any
		if err := json.Unmarshal(raw, &cloned); err == nil && cloned != nil {
			return cloned
		}
	}
	out := make(map[string]any, len(params))
	for k, v := range params {
		out[k] = cloneToolValue(v)
	}
	return out
}

func cloneToolValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneToolParams(x)
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = cloneToolValue(x[i])
		}
		return out
	default:
		return v
	}
}

func toolValuesEqual(a, b any) bool {
	ra, errA := json.Marshal(a)
	rb, errB := json.Marshal(b)
	if errA == nil && errB == nil {
		return bytes.Equal(ra, rb)
	}
	return reflect.DeepEqual(a, b)
}

func appendInputUpdatedBy(dst []string, plugins ...string) []string {
	for _, name := range plugins {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if len(dst) > 0 && dst[len(dst)-1] == name {
			continue
		}
		dst = append(dst, name)
	}
	return dst
}

// effectiveToolHooks are the hooks around a tool call made under ctx: those of the run that
// started this one (a subagent's calls go through its parent's hooks), then the run's own.
func (e *Engine) effectiveToolHooks(ctx context.Context) []ToolHooks {
	inherited := inheritedToolHooks(ctx)
	if len(inherited) == 0 {
		return e.toolHooks
	}
	return append(append([]ToolHooks(nil), inherited...), e.toolHooks...)
}

func (e *Engine) runBeforeToolHooks(ctx context.Context, tc ToolCall, tool tools.Tool) ToolHookBeforeResult {
	toolHooks := e.effectiveToolHooks(ctx)
	if len(toolHooks) == 0 {
		return ToolHookBeforeResult{}
	}
	schemaInfo := inspectToolSchema(tool)
	mapper := schemaInfo.mapper()

	current := cloneToolParams(tc.Params)
	if current == nil {
		current = map[string]any{}
	}
	updated := false
	var updatedBy []string

	for _, hooks := range toolHooks {
		stepCall := tc
		stepCall.Params = cloneToolParams(current)
		switch {
		case hooks.BeforeInput != nil:
			res := hooks.BeforeInput(ctx, stepCall, mapper)
			if refusal := strings.TrimSpace(res.Refusal); refusal != "" {
				return ToolHookBeforeResult{Refusal: refusal}
			}
			if res.Updated {
				if res.Params == nil {
					plugin := responsiblePluginName(res.UpdatedBy)
					return ToolHookBeforeResult{
						Refusal: fmt.Sprintf("The plugin %s returned invalid updatedInput for %s: expected a JSON object", plugin, tc.Name),
					}
				}
				canonical, err := schemaInfo.canonicalize(res.Params)
				if err != nil {
					plugin := responsiblePluginName(res.UpdatedBy)
					return ToolHookBeforeResult{
						Refusal: fmt.Sprintf("The plugin %s returned invalid updatedInput for %s: %s", plugin, tc.Name, err.Error()),
					}
				}
				current = canonical
				updated = true
				updatedBy = appendInputUpdatedBy(updatedBy, res.UpdatedBy...)
			}
		case hooks.Before != nil:
			if refusal := strings.TrimSpace(hooks.Before(ctx, stepCall)); refusal != "" {
				return ToolHookBeforeResult{Refusal: refusal}
			}
		}
	}

	if !updated {
		if refusal := confineToolCall(ctx, toolHooks, tc, current); refusal != "" {
			return ToolHookBeforeResult{Refusal: refusal}
		}
		return ToolHookBeforeResult{}
	}
	if err := schemaInfo.validate(current); err != nil {
		plugin := responsiblePluginName(updatedBy)
		return ToolHookBeforeResult{
			Refusal: fmt.Sprintf("The plugin %s updated input for %s failed validation: %s", plugin, tc.Name, err.Error()),
		}
	}
	normalized, err := normalizeToolParamsJSON(current)
	if err != nil {
		plugin := responsiblePluginName(updatedBy)
		return ToolHookBeforeResult{
			Refusal: fmt.Sprintf("The plugin %s updated input for %s failed validation: %s", plugin, tc.Name, err.Error()),
		}
	}
	if refusal := confineToolCall(ctx, toolHooks, tc, normalized); refusal != "" {
		return ToolHookBeforeResult{Refusal: refusal}
	}
	return ToolHookBeforeResult{
		Updated:   true,
		Params:    normalized,
		UpdatedBy: updatedBy,
	}
}

// confineToolCall asks the hooks' Confine about the call as it will run, with params as its input.
func confineToolCall(ctx context.Context, toolHooks []ToolHooks, tc ToolCall, params map[string]any) string {
	for _, hooks := range toolHooks {
		if hooks.Confine == nil {
			continue
		}
		final := tc
		final.Params = cloneToolParams(params)
		if refusal := strings.TrimSpace(hooks.Confine(ctx, final)); refusal != "" {
			return refusal
		}
	}
	return ""
}

func (e *Engine) runAfterToolHooks(ctx context.Context, tc ToolCall, tool tools.Tool, observation string, toolErr error) string {
	toolHooks := e.effectiveToolHooks(ctx)
	if len(toolHooks) == 0 {
		return ""
	}
	schemaInfo := inspectToolSchema(tool)
	mapper := schemaInfo.mapper()

	var notes []string
	for _, hooks := range toolHooks {
		callCopy := tc
		callCopy.Params = cloneToolParams(tc.Params)
		var note string
		switch {
		case hooks.AfterInput != nil:
			note = strings.TrimSpace(hooks.AfterInput(ctx, callCopy, mapper, observation, toolErr))
		case hooks.After != nil:
			note = strings.TrimSpace(hooks.After(ctx, callCopy, observation, toolErr))
		}
		if note != "" {
			notes = append(notes, note)
		}
	}
	return strings.Join(notes, "\n\n")
}

func responsiblePluginName(updatedBy []string) string {
	for i := len(updatedBy) - 1; i >= 0; i-- {
		if name := strings.TrimSpace(updatedBy[i]); name != "" {
			return name
		}
	}
	return "unknown"
}

func (e *Engine) formatPluginInputUpdateNote(tc ToolCall, updatedBy []string, executed bool) string {
	if len(updatedBy) == 0 {
		return ""
	}
	redacted := redactToolParamValues(tc.Name, tc.Params)
	if redacted == nil {
		redacted = map[string]any{}
	}
	var opts LogOptions
	if e != nil {
		opts = normalizeLogOptions(e.logOpts)
	} else {
		opts = DefaultLogOptions()
	}
	inputJSON := paramsAsJSON(redacted, 4096, 1024, opts.RedactKeys)
	if inputJSON == "" {
		inputJSON = "{}"
	}
	if e != nil && e.guard != nil && e.guard.Enabled() {
		inputJSON, _ = e.guard.RedactString(inputJSON)
	}
	quoted := make([]string, 0, len(updatedBy))
	for _, name := range updatedBy {
		if name = strings.TrimSpace(name); name != "" {
			quoted = append(quoted, "`"+name+"`")
		}
	}
	label := "plugin " + strings.Join(quoted, ", ")
	if len(quoted) > 1 {
		label = "plugins " + strings.Join(quoted, ", ")
	}
	verb := "updated input"
	if executed {
		verb = "input ran"
	}
	return fmt.Sprintf("[[ Plugin Input Update ]]\nPreToolUse hook from %s updated the `%s` tool input; %s: %s", label, strings.TrimSpace(tc.Name), verb, inputJSON)
}
