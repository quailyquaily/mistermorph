#include "internal.h"

typedef struct {
    morph_run *run;
    bool emitted;
} stream_state;

static int forward(void *data, const chacha_event *event) {
    stream_state *s = data;
    morph_config *cfg = &s->run->engine->cfg;
    if (!morph_remaining_ms(s->run)) return 1;
    if (!cfg->stream || s->run->depth) return 0;
    s->emitted = true;
    if (!cfg->stream(cfg->data, event)) return 0;
    morph_cancel(s->run);
    return 1;
}

static const char *optional(J *m, const char *key) { return yyjson_mut_get_str(get(m, key)); }

static chacha_result *request(morph_run *r, chacha_config profile, J *history, bool summary,
                              stream_state *stream, chacha_error *err) {
    size_t n = count(history), i, len;
    chacha_message *messages = calloc(n, sizeof(*messages));
    chacha_tool *tools = calloc(r->engine->n + 1, sizeof(*tools));
    chacha_result *result = NULL;
    err->code = CHACHA_MEMORY;
    if (!messages || !tools) goto done;
    J *m;
    each(history, i, len, m) {
        J *calls = get(m, "calls");
        messages[i] = (chacha_message){.image_url = optional(m, "url"),
                                       .image_base64 = optional(m, "base64"),
                                       .image_mime_type = optional(m, "mime"),
                                       .cache_ttl = optional(m, "ttl"),
                                       .cache_breakpoint = get(m, "cache") != NULL,
                                       .role = str(m, "role"),
                                       .content = str(m, "text"),
                                       .tool_call_id = optional(m, "id"),
                                       .reasoning_content = optional(m, "reasoning"),
                                       .encrypted_content = optional(m, "encrypted"),
                                       .anthropic_content_json = optional(m, "blocks"),
                                       .tool_call_count = count(calls)};
        if (!count(calls)) continue;
        chacha_tool_call *items = calloc(count(calls), sizeof(*items));
        if (!items) goto done;
        messages[i].tool_calls = items;
        size_t j, total;
        J *c;
        each(calls, j, total, c) {
            items[j] = (chacha_tool_call){.index = j,
                                          .id = str(c, "id"),
                                          .name = str(c, "name"),
                                          .arguments = str(c, "args"),
                                          .thought_signature = optional(c, "signature")};
        }
    }
    size_t nt = 0;
    if (!summary)
        for (i = 0; i < r->engine->n; i++) {
            morph_tool *t = &r->engine->tools[i];
            if (visible(r, t)) tools[nt++] = t->definition;
        }
    int left = morph_remaining_ms(r);
    if (!left) goto done;
    if (!profile.timeout_ms || profile.timeout_ms > left) profile.timeout_ms = left;
    chacha_client *client = chacha_client_new(&profile, err);
    if (!client) goto done;
    chacha_request req = {.model = profile.model,
                          .messages = messages,
                          .message_count = n,
                          .tools = tools,
                          .tool_count = nt,
                          .cancel_fd = &r->wake[0],
                          .options.discard_raw = true,
                          .on_stream = summary ? NULL : forward,
                          .context = stream};
    const morph_config *cfg = &r->engine->cfg;
    char *raw = NULL;
    if (cfg->cache_key && !get(r->state, "omit_cache")) {
        yyjson_mut_doc *doc = yyjson_mut_doc_new(NULL);
        J *obj = yyjson_mut_obj(doc);
        yyjson_mut_obj_add_str(doc, obj, "prompt_cache_key", cfg->cache_key);
        raw = yyjson_mut_val_write(obj, 0, NULL);
        yyjson_mut_doc_free(doc);
        req.options.raw_json = raw;
    }
    if (!get(r->state, "omit_temperature")) req.options.temperature = cfg->temperature;
    result = chacha_chat(client, &req, err);
    free(raw);
    if (result && cfg->usage) cfg->usage(cfg->data, profile.model, &result->usage);
    chacha_client_free(client);
    if (result) number(r, r->state, "tokens", morph_tokens(r) + result->usage.total_tokens);
done:
    if (messages)
        for (i = 0; i < n; i++) free((void *)messages[i].tool_calls);
    free(messages);
    free(tools);
    return result;
}

chacha_result *summarize(morph_run *r, J *history) {
    chacha_error err = {0};
    return request(r, r->engine->cfg.model, history, true, NULL, &err);
}

static bool accept(morph_run *r, chacha_result *result) {
    if (!result->choice_count) return false;
    chacha_choice *choice = result->choices;
    if (choice->finish_reason &&
        (eq(choice->finish_reason, "length") || eq(choice->finish_reason, "content_filter")))
        return false;
    if (!choice->tool_call_count &&
        (!choice->text || !*choice->text || !choice->text[strspn(choice->text, " \t\n\r")]))
        return false;
    for (size_t i = 0; i < choice->tool_call_count; i++) {
        chacha_tool_call *t = &choice->tool_calls[i];
        if (!t->name || !*t->name || !t->id || !*t->id) return false;
        for (size_t j = 0; j < i; j++)
            if (eq(t->id, choice->tool_calls[j].id)) return false;
    }
    J *m = message(r, "assistant", choice->text ? choice->text : "");
    put(r, m, "reasoning", choice->reasoning_content);
    put(r, m, "encrypted", choice->encrypted_content);
    put(r, m, "blocks", result->anthropic_content_json);
    if (!choice->tool_call_count) {
        yyjson_doc *doc = yyjson_read(choice->text, strlen(choice->text), 0);
        yyjson_val *root = yyjson_doc_get_root(doc);
        yyjson_val *type = yyjson_obj_get(root, "type");
        if (yyjson_equals_str(type, "final") || yyjson_equals_str(type, "final_answer")) {
            const char *output = yyjson_get_str(yyjson_obj_get(root, "output"));
            if (!output || !*output) {
                yyjson_doc_free(doc);
                yyjson_mut_arr_remove_last(r->history);
                return false;
            }
            put(r, m, "text", output);
        }
        yyjson_doc_free(doc);
        return true;
    }
    J *calls = yyjson_mut_obj_add_arr(r->doc, m, "calls");
    for (size_t i = 0; i < choice->tool_call_count; i++) {
        chacha_tool_call *t = &choice->tool_calls[i];
        J *c = yyjson_mut_arr_add_obj(r->doc, calls);
        put(r, c, "name", t->name);
        put(r, c, "id", t->id);
        put(r, c, "args", t->arguments ? t->arguments : "{}");
        put(r, c, "signature", t->thought_signature);
    }
    number(r, r->state, "batch", count(r->history) - 1);
    number(r, r->state, "index", 0);
    return true;
}

bool ask_model(morph_run *r) {
    morph_config *cfg = &r->engine->cfg;
    bool recovered = false;
    for (int p = 0; p <= (cfg->fallback.model != NULL); ++p) {
        chacha_config profile = p ? cfg->fallback : cfg->model;
        for (int i = 0; morph_remaining_ms(r); ++i) {
            stream_state stream = {.run = r};
            chacha_error err = {0};
            chacha_result *result = request(r, profile, r->history, false, &stream, &err);
            if (result) {
                bool valid = accept(r, result);
                chacha_result_free(result);
                if (valid) {
                    r->error[0] = 0;
                    return true;
                }
                err.code = CHACHA_PROTOCOL;
            }
            snprintf(r->error, sizeof(r->error), "model error %d (HTTP %d)", err.code, err.http_status);
            if (stream.emitted || err.code == CHACHA_CANCELLED || err.code == CHACHA_CALLBACK) return false;
            if (err.http_status == 400 &&
                (strstr(err.message, "unsupported") || strstr(err.message, "not supported") ||
                 strstr(err.message, "unknown parameter"))) {
                if (cfg->temperature && strstr(err.message, "temperature") &&
                    !get(r->state, "omit_temperature")) {
                    number(r, r->state, "omit_temperature", 1);
                    continue;
                }
                if (cfg->cache_key && strstr(err.message, "prompt_cache_key") &&
                    !get(r->state, "omit_cache")) {
                    number(r, r->state, "omit_cache", 1);
                    continue;
                }
            }
            if (!recovered && (err.http_status == 413 || strstr(err.message, "context_length"))) {
                recovered = true;
                if (!compact(r, true)) return false;
                continue;
            }
            if (i >= cfg->retries ||
                !(err.http_status == 429 || err.http_status >= 500 || err.code == CHACHA_TIMEOUT ||
                  err.code == CHACHA_NETWORK || err.code == CHACHA_PROTOCOL))
                break;
            struct pollfd fd = {.fd = r->wake[0], .events = POLLIN};
            int wait = 100 << (i < 4 ? i : 4);
            int left = morph_remaining_ms(r);
            poll(&fd, 1, wait < left ? wait : left);
        }
    }
    return false;
}

// Keep prompt_tokens fixed so all components use the same pricing tier.
bool morph_estimate(const char *provider, const char *model, const chacha_usage *u, morph_cost *cost) {
    if (!u || !cost || u->cached_tokens > u->prompt_tokens ||
        u->cache_write_tokens > u->prompt_tokens - u->cached_tokens)
        return false;
    chacha_usage all = *u;
    if (!chacha_estimate(provider, model, &all)) return false;
    if (!u->prompt_tokens) {
        *cost = (morph_cost){.output = all.cost};
        return true;
    }
    chacha_usage base = {.prompt_tokens = u->prompt_tokens};
    if (!chacha_estimate(provider, model, &base)) return false;
    double unit = base.cost / u->prompt_tokens;
    chacha_usage hit = {.prompt_tokens = u->prompt_tokens, .cached_tokens = u->cached_tokens};
    chacha_usage write = {.prompt_tokens = u->prompt_tokens, .cache_write_tokens = u->cache_write_tokens};
    if (!chacha_estimate(provider, model, &hit) || !chacha_estimate(provider, model, &write)) return false;
    *cost = (morph_cost){.input = unit * (u->prompt_tokens - u->cached_tokens - u->cache_write_tokens),
                         .cached = hit.cost - unit * (u->prompt_tokens - u->cached_tokens),
                         .cache_write = write.cost - unit * (u->prompt_tokens - u->cache_write_tokens),
                         .output = all.cost - hit.cost - write.cost + base.cost};
    return true;
}
