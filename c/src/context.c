#include "internal.h"

static const struct {
    const char *provider, *model;
    int tokens;
} windows[] = {
#include "windows.inc"
};

bool morph_append(morph_run *r, const chacha_message *s) {
    if (!r || !s || get(r->state, "steps") || (s->role && !eq(s->role, "user")) ||
        (!s->content && !s->image_url && !s->image_base64) || (s->image_url && s->image_base64) ||
        s->tool_call_id || s->tool_call_count || s->reasoning_content || s->encrypted_content ||
        s->anthropic_content_json)
        return false;
    J *m = message(r, "user", s->content ? s->content : "");
    put(r, m, "url", s->image_url);
    put(r, m, "base64", s->image_base64);
    put(r, m, "mime", s->image_mime_type);
    put(r, m, "ttl", s->cache_ttl);
    if (s->cache_breakpoint) number(r, m, "cache", 1);
    return true;
}

// Keep the original task and the most recent complete interaction. Never cut
// between an assistant tool call and the corresponding tool observations.
bool compact(morph_run *r, bool force) {
    morph_config *cfg = &r->engine->cfg;
    int budget = cfg->context_tokens;
    if (!budget) {
        const char *provider = cfg->model.provider ? cfg->model.provider : "openai";
        for (size_t i = 0; i < sizeof(windows) / sizeof(*windows); ++i) {
            if (eq(provider, windows[i].provider) && eq(cfg->model.model, windows[i].model)) {
                budget = windows[i].tokens;
                break;
            }
        }
    }
    if (!budget && !force) return true;
    size_t bytes = 0;
    char *json = yyjson_mut_val_write(r->history, 0, &bytes);
    if (!json) return false;
    free(json);
    size_t reserve = cfg->output_reserve > 0 ? (size_t)cfg->output_reserve : (size_t)budget / 4;
    for (size_t i = 0; i < r->engine->n; i++) {
        const char *schema = r->engine->tools[i].definition.parameters_json;
        if (schema) bytes += strlen(schema);
    }
    if (!force && bytes / 4 + reserve < (size_t)budget) return true;
    size_t cut = count(r->history) - 1;
    while (cut > 2 && eq(str(at(r->history, cut), "role"), "tool")) --cut;
    if (cut <= 2) return !force;
    J *prefix = yyjson_mut_arr(r->doc);
    for (size_t i = 0; i < cut; i++) {
        J *m = yyjson_mut_val_mut_copy(r->doc, at(r->history, i));
        if (eq(str(m, "role"), "tool") && strlen(str(m, "text")) > 4096)
            put(r, m, "text", "[older large tool output omitted]");
        if (get(m, "url") || get(m, "base64")) {
            yyjson_mut_obj_remove_key(m, "url");
            yyjson_mut_obj_remove_key(m, "base64");
            yyjson_mut_obj_remove_key(m, "mime");
            if (!*str(m, "text")) put(r, m, "text", "[image omitted]");
        }
        yyjson_mut_arr_append(prefix, m);
    }
    J *prompt = yyjson_mut_obj(r->doc);
    put(r, prompt, "role", "user");
    put(r, prompt, "text",
        "Summarize task progress, decisions, files and unfinished work. Do not use tools.");
    yyjson_mut_arr_append(prefix, prompt);
    chacha_result *res = summarize(r, prefix);
    if (!res || !res->text || !*res->text || (res->finish_reason && eq(res->finish_reason, "length"))) {
        chacha_result_free(res);
        strcpy(r->error, "summary failed");
        return false;
    }
    J *summary = yyjson_mut_obj(r->doc);
    put(r, summary, "role", "assistant");
    put(r, summary, "text", res->text);
    chacha_result_free(res);
    yyjson_mut_arr_remove_range(r->history, 2, cut - 2);
    yyjson_mut_arr_insert(r->history, summary, 2);
    // Reclaim discarded tool output and temporary summary input.
    yyjson_mut_doc *next = yyjson_mut_doc_mut_copy(r->doc, NULL);
    if (!next) return false;
    yyjson_mut_doc_free(r->doc);
    r->doc = next;
    r->state = yyjson_mut_doc_get_root(next);
    r->history = get(r->state, "messages");
    return true;
}
