#include "internal.h"
#include <chacha/subscription.h>
#include <sys/random.h>
#include <limits.h>

// Select once when the engine loads. The returned name belongs to route.
const char *main_profile(V *route) {
    if (!route) return "default";
    if (yyjson_is_str(route)) return yyjson_get_str(route);
    if (!yyjson_is_obj(route)) return NULL;
    const char *name = json_string(route, "profile");
    V *list = yyjson_obj_get(route, "candidates"), *item;
    if (list && !yyjson_is_arr(list)) return NULL;
    if (!yyjson_arr_size(list)) return name && *name ? name : "default";
    if (name && *name) return NULL;
    size_t i, n;
    uint64_t total = 0;
    yyjson_arr_foreach(list, i, n, item) {
        uint64_t weight = yyjson_get_uint(yyjson_obj_get(item, "weight"));
        const char *profile = json_string(item, "profile");
        if (!weight || weight > INT_MAX || !profile || !*profile || total > UINT64_MAX - weight) return NULL;
        total += weight;
    }
    uint64_t pick;
    if (getrandom(&pick, sizeof pick, 0) != sizeof pick) return NULL;
    pick %= total;
    yyjson_arr_foreach(list, i, n, item) {
        uint64_t weight = yyjson_get_uint(yyjson_obj_get(item, "weight"));
        if (pick < weight) return json_string(item, "profile");
        pick -= weight;
    }
    return NULL;
}

typedef struct {
    morph_run *run;
    bool emitted;
} stream_state;

static int forward(void *data, const chacha_event *event) {
    stream_state *s = data;
    morph_config *cfg = &s->run->engine->cfg;
    if (!morph_remaining_ms(s->run)) return 1;
    if (event->text && event->text_len) preview_text(s->run, event->text, event->text_len);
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
    if (!summary && !get(r->state, "conclude"))
        for (i = 0; i < r->engine->n; i++) {
            morph_tool *t = &r->engine->tools[i];
            if (visible(r, t)) tools[nt++] = t->definition;
        }
    int left = morph_remaining_ms(r);
    if (!left) goto done;
    if (!profile.timeout_ms || profile.timeout_ms > left) profile.timeout_ms = left;
    const morph_config *cfg = &r->engine->cfg;
    bool subscription = cfg->subscription_token && profile.provider &&
                        (eq(profile.provider, "openai_codex") || eq(profile.provider, "xai_oauth"));
    chacha_client *client = subscription ? NULL : chacha_client_new(&profile, err);
    if (!subscription && !client) goto done;
    chacha_request req = {.model = profile.model,
                          .messages = messages,
                          .message_count = n,
                          .tools = tools,
                          .tool_count = nt,
                          .cancel_fd = &r->wake[0],
                          .options.discard_raw = true,
                          .on_stream = summary ? NULL : forward,
                          .context = stream};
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
    int window = context_window(cfg->context_tokens, profile.provider, profile.model);
    if (!summary && r->managed) {
        preview_text(r, NULL, 0);
        size_t bytes = r->history_bytes;
        if (!bytes) {
            char *json = yyjson_mut_val_write(history, 0, &bytes);
            free(json);
        }
        for (size_t k = 0; k < nt; k++)
            if (tools[k].parameters_json) bytes += strlen(tools[k].parameters_json);
        pthread_mutex_lock(&r->lock);
        r->usage = (context_usage){.input = (bytes + 3) / 4, .window = window, .estimated = true};
        pthread_mutex_unlock(&r->lock);
    }
    if (cfg->inspect) cfg->inspect(cfg->observer, &req, summary);
    RUN_LOG(r, MORPH_DEBUG, summary ? "summary_start" : "llm_call_start", .model = profile.model,
            .provider = profile.provider, .messages = n);
    long started = now_ms();
    chacha_config_view view;
    if (subscription) {
        chacha_subscription sub = {.backend = eq(profile.provider, "xai_oauth") ? "xai" : "codex",
                                   .ca_file = profile.ca_file,
                                   .token_file = cfg->subscription_token,
                                   .timeout_ms = profile.timeout_ms,
                                   .cancel_fd = &r->wake[0]};
        result = chacha_subscription_chat(&sub, &req, err);
        view = (chacha_config_view){.provider = profile.provider, .model = profile.model};
    } else {
        result = chacha_chat(client, &req, err);
        view = chacha_get_config(client);
    }
    if (result)
        RUN_LOG(r, MORPH_DEBUG, summary ? "summary_done" : "llm_call_done", .model = profile.model,
                .duration_ms = now_ms() - started, .tokens = result->usage.total_tokens);
    if (!summary && result && result->usage.prompt_tokens && r->managed) {
        pthread_mutex_lock(&r->lock);
        r->usage = (context_usage){.input = result->usage.prompt_tokens, .window = window};
        pthread_mutex_unlock(&r->lock);
    }
    if (result && cfg->report) {
        morph_request_info info = {.profile = view,
                                   .usage = &result->usage,
                                   .task_id = r->task_id,
                                   .topic = r->depth ? NULL : r->topic,
                                   .run_id = yyjson_mut_get_uint(get(r->state, "id")),
                                   .duration_ms = now_ms() - started,
                                   .window = window,
                                   .summary = summary};
        cfg->report(cfg->report_data, &info);
    }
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

static bool named_model(morph_engine *e, const char *name, chacha_config *profile) {
    if (!name || !*name) return false;
    V *llm = yyjson_obj_get(e->settings, "llm");
    V *config = eq(name, "default") ? llm : yyjson_obj_get(e->profiles, name);
    *profile = (chacha_config){0};
    return config && e->load_profile && e->load_profile(profile, config, false);
}
static V *route_config(morph_engine *e, const char *purpose) {
    return yyjson_obj_get(yyjson_obj_get(yyjson_obj_get(e->settings, "llm"), "routes"), purpose);
}
chacha_result *auxiliary_request(morph_run *r, J *history, const char *model, const char *purpose) {
    chacha_error err = {0};
    chacha_config profile = r->selected.model ? r->selected : r->engine->cfg.model;
    V *route = route_config(r->engine, purpose);
    if (route && !named_model(r->engine, main_profile(route), &profile)) return NULL;
    if (model && *model) profile.model = model;
    chacha_result *result = request(r, profile, history, true, NULL, &err);
    size_t i, n;
    V *item;
    yyjson_arr_foreach(yyjson_obj_get(route, "fallback_profiles"), i, n, item) {
        if (result || !morph_remaining_ms(r)) break;
        if (named_model(r->engine, yyjson_get_str(item), &profile))
            result = request(r, profile, history, true, NULL, &err);
    }
    return result;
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
    strmap ids = {0};
    for (size_t i = 0; i < choice->tool_call_count; i++) {
        chacha_tool_call *t = &choice->tool_calls[i];
        if (!t->name || !*t->name || !t->id || !*t->id ||
            (choice->tool_call_count > 1 && !map_slot(&ids, t->id, "", true))) {
            free(ids.entries);
            return false;
        }
    }
    free(ids.entries);
    if (choice->tool_call_count > 1 && ids.used != choice->tool_call_count) return false;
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
            const char *thought = json_string(root, "thought");
            if (thought) RUN_LOG(r, MORPH_INFO, "final_thought", .thought = thought);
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
    V *fallbacks =
        r->selected.model ? NULL : yyjson_obj_get(route_config(r->engine, "main_loop"), "fallback_profiles");
    size_t nprofiles = yyjson_arr_size(fallbacks);
    for (size_t p = 0; p <= nprofiles + (!r->selected.model && cfg->fallback.model != NULL); ++p) {
        chacha_config profile = p ? cfg->fallback : r->selected.model ? r->selected : cfg->model;
        if (p && p <= nprofiles &&
            !named_model(r->engine, yyjson_get_str(yyjson_arr_get(fallbacks, p - 1)), &profile))
            continue;
        if (p) RUN_LOG(r, MORPH_WARN, "llm_fallback", .model = profile.model);
        for (int i = 0; morph_remaining_ms(r); ++i) {
            stream_state stream = {.run = r};
            chacha_error err = {0};
            chacha_result *result = request(r, profile, r->history, false, &stream, &err);
            if (result) {
                if (cfg->token_budget > 0 && morph_tokens(r) > (uint64_t)cfg->token_budget &&
                    result->choice_count && result->choices[0].tool_call_count) {
                    chacha_result_free(result);
                    if (get(r->state, "conclude")) {
                        strcpy(r->error, "token budget exceeded");
                        return false;
                    }
                    number(r, r->state, "conclude", 1);
                    message(r, "user",
                            "The token budget is exhausted. Give a final answer without using tools.");
                    continue;
                }
                bool valid = accept(r, result);
                chacha_result_free(result);
                if (valid) {
                    r->error[0] = 0;
                    return true;
                }
                err.code = CHACHA_PROTOCOL;
            }
            snprintf(r->error, sizeof(r->error), "model error %d (HTTP %d)", err.code, err.http_status);
            RUN_LOG(r, MORPH_WARN, "llm_call_error", .model = profile.model, .attempt = i + 1,
                    .http_status = err.http_status, .error = r->error);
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
            int retries =
                err.code == CHACHA_PROTOCOL && cfg->parse_retries > 0 ? cfg->parse_retries : cfg->retries;
            if (i >= retries ||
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
