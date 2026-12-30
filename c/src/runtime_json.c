#include "runtime_internal.h"

static const char *states[] = {"queued", "running", "pending", "done", "failed", "canceled"};

static void timestamp(yyjson_mut_doc *d, J *obj, const char *field, time_t when) {
    struct tm tm;
    char s[32];
    gmtime_r(&when, &tm);
    strftime(s, sizeof(s), "%Y-%m-%dT%H:%M:%SZ", &tm);
    yyjson_mut_obj_add_strcpy(d, obj, field, s);
}

static void context_json(yyjson_mut_doc *d, J *o, context_usage u) {
    if (!u.input && !u.window) return;
    yyjson_mut_obj_add_uint(d, o, "used_input_tokens", u.input);
    yyjson_mut_obj_add_int(d, o, "context_window_tokens", u.window);
    yyjson_mut_obj_add_bool(d, o, "context_estimated", u.estimated);
}

// A structured answer may contain private fields before output. Only expose
// a decoded final.output, never a partial JSON envelope or a tool delta.
static void preview_json(yyjson_mut_doc *d, J *o, morph_run *r) {
    size_t len = r->preview_len;
    if (!len) return;
    char *text = r->preview;
    if (r->engine->acp_config || text[strspn(text, " \r\n\t")] != '{') {
        yyjson_mut_obj_add_strncpy(d, o, "preview", text, len);
        return;
    }
    yyjson_doc *doc = yyjson_read(text, len, 0);
    if (!doc) {
        memcpy(text + len, "\"}", 3);
        doc = yyjson_read(text, len + 2, 0);
        text[len] = 0;
    }
    V *root = yyjson_doc_get_root(doc);
    const char *kind = json_string(root, "type"), *output = json_string(root, "output");
    if (kind && output && (eq(kind, "final") || eq(kind, "final_answer")))
        yyjson_mut_obj_add_strcpy(d, o, "preview", output);
    yyjson_doc_free(doc);
}

static size_t brief_length(const char *text) {
    size_t len = strnlen(text, 120);
    while (len && (text[len] & 0xc0) == 0x80) len--;
    return len;
}

static J *task_info(morph_runtime *rt, yyjson_mut_doc *d, task *t, bool brief) {
    J *o = yyjson_mut_obj(d);
    yyjson_mut_obj_add_str(d, o, "id", t->id);
    yyjson_mut_obj_add_str(d, o, "status", states[t->status]);
    yyjson_mut_obj_add_str(d, o, "topic_id", t->owner->chat.id);
    if (brief) {
        yyjson_mut_obj_add_strn(d, o, "task", t->text, brief_length(t->text));
        return o;
    }
    yyjson_mut_obj_add_str(d, o, "task", t->text);
    if (t->status != RUNNING) context_json(d, o, t->usage);
    yyjson_mut_obj_add_str(d, o, "model", rt->engine->cfg.model.model);
    timestamp(d, o, "created_at", t->created);
    char duration[32];
    snprintf(duration, sizeof(duration), "%dms", t->timeout);
    yyjson_mut_obj_add_strcpy(d, o, "timeout", duration);
    if (t->status == PENDING) yyjson_mut_obj_add_str(d, o, "approval_request_id", t->approval);
    if (t->status == FAILED) yyjson_mut_obj_add_str(d, o, "error", t->output ?: "failed");
    if (t->status == DONE) {
        J *result = yyjson_mut_obj_add_obj(d, o, "result");
        J *final = yyjson_mut_obj_add_obj(d, result, "final");
        yyjson_mut_obj_add_str(d, final, "output", t->output ?: "");
    }
    return o;
}

// Serialize a local view without publishing a terminal state before the append succeeds.
bool runtime_record(morph_runtime *rt, task *t, state status, const char *output) {
    if (!rt->store.event) return true;
    task view = {.owner = t->owner,
                 .text = t->text,
                 .created = t->created,
                 .timeout = t->timeout,
                 .status = status,
                 .output = (char *)output};
    memcpy(view.id, t->id, sizeof(view.id));
    memcpy(view.approval, t->approval, sizeof(view.approval));
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *o = task_info(rt, d, &view, false);
    if (status >= DONE) timestamp(d, o, "finished_at", time(NULL));
    char *json = yyjson_mut_val_write(o, 0, NULL);
    bool ok = json && rt->store.event(rt->store.data, status == QUEUED ? "task_upsert" : "task_update", json);
    free(json);
    yyjson_mut_doc_free(d);
    return ok;
}

static J *topic_info(yyjson_mut_doc *d, topic *p) {
    J *o = yyjson_mut_obj(d);
    yyjson_mut_obj_add_str(d, o, "id", p->chat.id);
    yyjson_mut_obj_add_str(d, o, "title", p->chat.id);
    context_json(d, o, p->usage);
    timestamp(d, o, "created_at", p->created);
    timestamp(d, o, "updated_at", p->updated);
    return o;
}

char *morph_topic_json(morph_runtime *rt, const char *id) {
    pthread_mutex_lock(&rt->lock);
    size_t *idx = map_slot(&rt->by_topic, id, "", false);
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    char *out = idx ? yyjson_mut_val_write(topic_info(d, rt->topics[*idx]), 0, NULL) : NULL;
    yyjson_mut_doc_free(d);
    pthread_mutex_unlock(&rt->lock);
    return out;
}

// Stored history is a conversation snapshot. Never expose tool arguments,
// private fields or an incomplete tool turn as an editable task.
static void stored_turns(morph_runtime *rt, yyjson_mut_doc *d, J *items, const char *name, size_t limit) {
    char *json = NULL;
    if (!rt->store.load(rt->store.data, name, &json) || !json) {
        free(json);
        return;
    }
    yyjson_doc *doc = yyjson_read(json, strlen(json), 0);
    free(json);
    V *messages = yyjson_obj_get(yyjson_doc_get_root(doc), "messages");
    const char *answer = NULL;
    for (size_t i = yyjson_arr_size(messages); i && count(items) < limit; i--) {
        V *m = yyjson_arr_get(messages, i - 1);
        const char *role = json_string(m, "role") ?: "", *text = json_string(m, "text");
        if (eq(role, "assistant") && !answer && !yyjson_obj_get(m, "calls")) answer = text;
        if (!eq(role, "user")) continue;
        const char *id = json_string(m, "task_id");
        if (answer && text && (!id || !runtime_find_task(rt, id))) {
            J *row = yyjson_mut_arr_add_obj(d, items);
            yyjson_mut_obj_add_bool(d, row, "archived", true);
            yyjson_mut_obj_add_str(d, row, "status", "done");
            yyjson_mut_obj_add_strcpy(d, row, "topic_id", name);
            yyjson_mut_obj_add_strcpy(d, row, "task", text);
            J *result = yyjson_mut_obj_add_obj(d, row, "result");
            yyjson_mut_obj_add_strcpy(d, yyjson_mut_obj_add_obj(d, result, "final"), "output", answer);
        }
        answer = NULL;
    }
    yyjson_doc_free(doc);
}

static void stored_topics(morph_runtime *rt, yyjson_mut_doc *d, J *items, strmap *seen, size_t limit) {
    char *json = rt->store.topics(rt->store.data);
    if (!json) return;
    yyjson_doc *doc = yyjson_read(json, strlen(json), 0);
    free(json);
    V *ids = yyjson_doc_get_root(doc), *v;
    size_t i, n;
    yyjson_arr_foreach(ids, i, n, v) {
        if (count(items) >= limit) break;
        const char *id = yyjson_get_str(v);
        if (!id || !*id || strlen(id) > 128 || map_slot(seen, id, "", false)) continue;
        J *row = yyjson_mut_arr_add_obj(d, items);
        yyjson_mut_obj_add_strcpy(d, row, "id", id);
        yyjson_mut_obj_add_strcpy(d, row, "title", id);
        yyjson_mut_obj_add_bool(d, row, "archived", true);
    }
    yyjson_doc_free(doc);
}

char *morph_page_json(morph_runtime *rt, bool topics, const char *topic_id, const char *status, size_t limit,
                      const char *cursor) {
    pthread_mutex_lock(&rt->lock);
    bool first_page = !cursor || !*cursor;
    task *rows[TASK_CAP];
    size_t n = 0;
    for (task *t = rt->first; t; t = t->next) rows[n++] = t;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d), *items = yyjson_mut_obj_add_arr(d, root, "items");
    yyjson_mut_obj_add_uint(d, root, "limit", limit);
    strmap seen = {0};
    bool more = false;
    const char *last = NULL;
    while (n) {
        task *t = rows[--n];
        const char *name = t->owner->chat.id;
        if (topics) {
            size_t *visited = map_slot(&seen, name, "", true);
            if (!visited || (*visited)++) continue;
        } else if ((topic_id && !eq(topic_id, name)) || (status && !eq(status, states[t->status])))
            continue;
        if (cursor && *cursor) {
            if (eq(cursor, t->id)) cursor = NULL;
            continue;
        }
        if (count(items) >= limit) {
            more = true;
            break;
        }
        J *item = topics ? topic_info(d, t->owner) : task_info(rt, d, t, false);
        if (topics) {
            yyjson_mut_obj_add_strn(d, item, "last_message", t->text, brief_length(t->text));
        }
        yyjson_mut_arr_append(items, item);
        last = t->id;
    }
    if (first_page && count(items) < limit && rt->store.topics) {
        if (topics)
            stored_topics(rt, d, items, &seen, limit);
        else if (topic_id && *topic_id && !status)
            stored_turns(rt, d, items, topic_id, limit);
    }
    free(seen.entries);
    yyjson_mut_obj_add_bool(d, root, "has_next", more);
    if (more) yyjson_mut_obj_add_str(d, root, "next_cursor", last);
    char *out = yyjson_mut_val_write(root, 0, NULL);
    yyjson_mut_doc_free(d);
    pthread_mutex_unlock(&rt->lock);
    return out;
}

char *morph_task_json(morph_runtime *rt, const char *id, bool wait) {
    pthread_mutex_lock(&rt->lock);
    task *t = runtime_find_task(rt, id);
    char *out = NULL;
    if (t) {
        t->readers++;
        while (wait && t->status < PENDING) pthread_cond_wait(&rt->changed, &rt->lock);
        yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
        J *o = task_info(rt, d, t, false);
        if (t->status == RUNNING && t->run) {
            pthread_mutex_lock(&t->run->lock);
            context_json(d, o, t->run->usage);
            preview_json(d, o, t->run);
            pthread_mutex_unlock(&t->run->lock);
        }
        out = yyjson_mut_val_write(o, YYJSON_WRITE_ALLOW_INVALID_UNICODE, NULL);
        yyjson_mut_doc_free(d);
        t->readers--;
    }
    pthread_mutex_unlock(&rt->lock);
    return out;
}

char *morph_approvals_json(morph_runtime *rt, const char *id) {
    pthread_mutex_lock(&rt->lock);
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d), *items = NULL;
    if (!id) items = yyjson_mut_obj_add_arr(d, root, "items");
    bool found = false;
    for (task *t = rt->first; t; t = t->next) {
        if (t->status != PENDING || (id && !eq(id, t->approval))) continue;
        found = true;
        J *o = id ? root : yyjson_mut_arr_add_obj(d, items);
        J *pending = get(t->run->state, "pending");
        yyjson_mut_obj_add_str(d, o, "approval_request_id", t->approval);
        yyjson_mut_obj_add_str(d, o, "task_id", t->id);
        yyjson_mut_obj_add_str(d, o, "topic_id", t->owner->chat.id);
        yyjson_mut_obj_add_str(d, o, "status", "pending");
        yyjson_mut_obj_add_str(d, o, "tool_name", str(pending, "name"));
        yyjson_mut_obj_add_val(d, o, "tool_params", yyjson_mut_raw(d, str(pending, "args")));
        timestamp(d, o, "created_at", t->paused);
        timestamp(d, o, "expires_at", t->paused + 86400);
        if (id) break;
    }
    char *out = found || !id ? yyjson_mut_val_write(root, 0, NULL) : NULL;
    yyjson_mut_doc_free(d);
    pthread_mutex_unlock(&rt->lock);
    return out;
}

char *morph_settings_json(morph_runtime *rt, bool workspace) {
    pthread_mutex_lock(&rt->lock);
    const morph_config *cfg = &rt->engine->cfg;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *o = yyjson_mut_obj(d), *config = o;
    if (!workspace) {
        config = yyjson_mut_obj_add_obj(d, o, "config_values");
        J *llm = yyjson_mut_obj_add_obj(d, o, "llm");
        yyjson_mut_obj_add_str(d, llm, "model", cfg->model.model);
        yyjson_mut_obj_add_str(d, llm, "provider", cfg->acp_config ? "acp" : cfg->model.provider ?: "openai");
    }
    yyjson_mut_obj_add_str(d, config, "workspace_dir", cfg->directory ?: "");
    yyjson_mut_obj_add_str(d, config, "relative_dir", rt->workspace ?: ".");
    char *out = yyjson_mut_val_write(o, 0, NULL);
    yyjson_mut_doc_free(d);
    pthread_mutex_unlock(&rt->lock);
    return out;
}

// Notifications contain bounded summaries, never full answers or tool results.
char *morph_notifications_json(morph_runtime *rt) {
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d), *items = yyjson_mut_obj_add_arr(d, root, "items");
    pthread_mutex_lock(&rt->lock);
    size_t skip = rt->count > 20 ? rt->count - 20 : 0;
    for (task *t = rt->first; t; t = t->next) {
        if (skip) {
            skip--;
            continue;
        }
        yyjson_mut_arr_prepend(items, task_info(rt, d, t, true));
    }
    char *out = yyjson_mut_val_write(root, 0, NULL);
    pthread_mutex_unlock(&rt->lock);
    yyjson_mut_doc_free(d);
    return out;
}
