package plugintools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/quailyquaily/mistermorph/tools"
)

// Tools returns tools.Tool wrappers for all valid tools exported by this Provider, bound to callCtx.
func (p *Provider) Tools(callCtx CallContext) []tools.Tool {
	if p == nil || len(p.defs) == 0 {
		return nil
	}
	out := make([]tools.Tool, 0, len(p.defs))
	for _, def := range p.defs {
		out = append(out, &pluginTool{
			provider: p,
			def:      def,
			callCtx:  callCtx,
		})
	}
	return out
}

type pluginTool struct {
	provider *Provider
	def      *toolDef
	callCtx  CallContext
}

func (t *pluginTool) Name() string            { return t.def.regName }
func (t *pluginTool) Description() string     { return t.def.description }
func (t *pluginTool) ParameterSchema() string { return t.def.schemaJSON }
func (t *pluginTool) Deferred() bool          { return t.provider.deferred }

func (t *pluginTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	normalized := map[string]any{}
	if len(params) > 0 {
		raw, err := json.Marshal(params)
		if err != nil {
			return "", fmt.Errorf("tool %q invalid arguments: %w", t.Name(), err)
		}
		if err := json.Unmarshal(raw, &normalized); err != nil {
			return "", fmt.Errorf("tool %q invalid arguments: %w", t.Name(), err)
		}
	}
	if t.def.resolved != nil {
		if err := t.def.resolved.Validate(normalized); err != nil {
			return "", fmt.Errorf("tool %q invalid arguments: %w", t.Name(), err)
		}
	}

	req := map[string]any{
		"name":       t.def.name,
		"args":       normalized,
		"session_id": t.callCtx.SessionID,
		"cwd":        t.callCtx.CWD,
	}
	if a := t.callCtx.Audience; a.Kind != "" {
		aud := map[string]any{"kind": a.Kind}
		if a.ID != "" {
			aud["id"] = a.ID
		}
		if a.Speaker != "" {
			aud["speaker"] = a.Speaker
			aud["speaker_is_owner"] = a.SpeakerIsOwner
		}
		req["audience"] = aud
	}
	return t.provider.execute(ctx, t.Name(), req)
}

// IsTool reports whether tool is an embedded JS plugin tool.
func IsTool(tool tools.Tool) bool {
	_, ok := tool.(*pluginTool)
	return ok
}
