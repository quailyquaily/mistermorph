package pluginmemory

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/memorytools"
	"github.com/quailyquaily/mistermorph/tools"
)

// Tools are the memory tools of a run whose memories are scope's, under the names of the built-in
// memory tools, which they replace: memory_search, memory_save when the module can add, and
// memory_forget when it can forget. readOnly leaves out the two that write.
func (p *Provider) Tools(scope string, readOnly bool) []tools.Tool {
	if p == nil || scope == "" {
		return nil
	}
	out := []tools.Tool{&searchTool{p: p, scope: scope}}
	if !readOnly && p.CanAdd() {
		out = append(out, &saveTool{p: p, scope: scope})
	}
	if !readOnly && p.CanForget() {
		out = append(out, &forgetTool{p: p, scope: scope})
	}
	return out
}

// PromptBlock tells the model what its memory is in a run that has these tools.
func (p *Provider) PromptBlock(readOnly bool) string {
	var b strings.Builder
	b.WriteString("## Memory\nWhat you remember about the people you talk with is kept by the " + p.Plugin + " plugin, apart for each person and each group.")
	if p.Recall {
		b.WriteString(" Memories that bear on a message are given to you with it.")
	}
	b.WriteString(" Use memory_search when you need one that was not given.")
	if !readOnly && p.CanAdd() {
		b.WriteString(" When the person corrects you, confirms an approach, or tells you something lasting about themselves or their work, keep it with memory_save, as one plain sentence that will make sense later.")
	}
	if !readOnly && p.CanForget() {
		b.WriteString(" Delete a memory that turned out wrong with memory_forget.")
	}
	return b.String()
}

func schema(props map[string]any, required ...string) string {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	data, _ := json.Marshal(s)
	return string(data)
}

func prop(kind, description string) map[string]any {
	return map[string]any{"type": kind, "description": description}
}

func result(v any) (string, error) {
	data, err := json.Marshal(v)
	return string(data), err
}

func stringParam(params map[string]any, key string) string {
	s, _ := params[key].(string)
	return strings.TrimSpace(s)
}

type searchTool struct {
	p     *Provider
	scope string
}

func (t *searchTool) Name() string       { return memorytools.SearchName }
func (t *searchTool) Deferred() bool     { return true }
func (t *searchTool) ParallelSafe() bool { return true }

func (t *searchTool) Description() string {
	return "Searches what you remember about the people in this conversation, best match first. Use it when a memory you need was not given with the message, and before saving, so you do not save what is already kept."
}

func (t *searchTool) ParameterSchema() string {
	return schema(map[string]any{
		"query": prop("string", "What to look for, in plain words."),
		"limit": prop("integer", "At most this many, 1-50. Default 5."),
	}, "query")
}

func (t *searchTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	query := stringParam(params, "query")
	if query == "" {
		return "", errors.New("query is required")
	}
	limit := 0
	switch v := params["limit"].(type) {
	case float64:
		limit = int(v)
	case int:
		limit = v
	}
	items, err := t.p.Search(ctx, t.scope, query, limit)
	if err != nil {
		return "", err
	}
	if items == nil {
		items = []Item{}
	}
	return result(map[string]any{"memories": items})
}

type saveTool struct {
	p     *Provider
	scope string
}

func (t *saveTool) Name() string { return memorytools.SaveName }

func (t *saveTool) Description() string {
	return "Keeps one lasting fact about the people in this conversation or their work, to recall in later conversations with them. Not for what only matters to the task at hand."
}

func (t *saveTool) ParameterSchema() string {
	return schema(map[string]any{
		"text": prop("string", "The fact, as one plain sentence that will make sense on its own later."),
	}, "text")
}

func (t *saveTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	id, err := t.p.Add(ctx, t.scope, stringParam(params, "text"))
	if err != nil {
		return "", err
	}
	out := map[string]any{"saved": true}
	if id != "" {
		out["id"] = id
	}
	return result(out)
}

type forgetTool struct {
	p     *Provider
	scope string
}

func (t *forgetTool) Name() string   { return memorytools.ForgetName }
func (t *forgetTool) Deferred() bool { return true }

func (t *forgetTool) Description() string {
	return "Deletes a memory that turned out to be wrong or no longer holds, by its id from memory_search or from the memories given with the message."
}

func (t *forgetTool) ParameterSchema() string {
	return schema(map[string]any{"id": prop("string", "The memory's id.")}, "id")
}

func (t *forgetTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	if err := t.p.Forget(ctx, t.scope, stringParam(params, "id")); err != nil {
		return "", err
	}
	return result(map[string]any{"forgotten": true})
}
