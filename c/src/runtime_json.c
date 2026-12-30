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

static bool waiting_for_answer(task *t) {
    return t->status == PENDING && t->run && eq(str(get(t->run->state, "pending"), "name"), "ask_user");
}
static J *task_info(morph_runtime *rt, yyjson_mut_doc *d, task *t, bool brief) {
    J *o = yyjson_mut_obj(d);
    yyjson_mut_obj_add_str(d, o, "id", t->id);
    yyjson_mut_obj_add_str(d, o, "status", waiting_for_answer(t) ? "running" : states[t->status]);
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
    if (waiting_for_answer(t)) {
        const char *args = str(get(t->run->state, "pending"), "args");
        yyjson_doc *doc = yyjson_read(args, strlen(args), 0);
        V *v = yyjson_doc_get_root(doc);
        J *result = yyjson_mut_obj_add_obj(d, o, "result"),
          *q = yyjson_mut_arr_add_obj(d, yyjson_mut_obj_add_arr(d, result, "questions"));
        yyjson_mut_obj_add_str(d, q, "id", t->approval);
        yyjson_mut_obj_add_strcpy(d, q, "text", json_string(v, "question") ?: "");
        yyjson_mut_obj_add_str(d, q, "status", "open");
        if (yyjson_obj_get(v, "options"))
            yyjson_mut_obj_add_val(d, q, "options", yyjson_val_mut_copy(d, yyjson_obj_get(v, "options")));
        yyjson_mut_obj_add_bool(d, o, "awaiting_answer", true);
        yyjson_doc_free(doc);
    } else if (t->status == PENDING)
        yyjson_mut_obj_add_str(d, o, "approval_request_id", t->approval);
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

static J *topic_info(morph_runtime *rt, yyjson_mut_doc *d, const char *id, topic *p) {
    char *raw = rt->store.topic ? rt->store.topic(rt->store.data, id) : NULL;
    yyjson_doc *src = raw ? yyjson_read(raw, strlen(raw), 0) : NULL;
    J *o = src ? yyjson_val_mut_copy(d, yyjson_doc_get_root(src)) : NULL;
    yyjson_doc_free(src);
    free(raw);
    if (!o && p) {
        o = yyjson_mut_obj(d);
        yyjson_mut_obj_add_strcpy(d, o, "id", id);
        yyjson_mut_obj_add_strcpy(d, o, "title", id);
        timestamp(d, o, "created_at", p->created);
        timestamp(d, o, "updated_at", p->updated);
    }
    if (p && o) context_json(d, o, p->usage);
    return o;
}

char *morph_topic_json(morph_runtime *rt, const char *id) {
    pthread_mutex_lock(&rt->lock);
    size_t *idx = map_slot(&rt->by_topic, id, "", false);
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *o = topic_info(rt, d, id, idx ? rt->topics[*idx] : NULL);
    char *out = o ? yyjson_mut_val_write(o, 0, NULL) : NULL;
    yyjson_mut_doc_free(d);
    pthread_mutex_unlock(&rt->lock);
    return out;
}

int morph_change_topic(morph_runtime *rt, const char *id, const char *title, char **out) {
    *out = NULL;
    if (!id || !*id || strlen(id) > 128 || eq(id, "default") || eq(id, "_solo") || eq(id, "_awareness") ||
        !strncmp(id, "_cron_", 6) || !strncmp(id, "_agentlink_", 11))
        return 400;
    if (!rt->store.topic || !rt->store.event) return 503;
    char normalized[72 * 4 + 1];
    if (title) {
        size_t n = 0, runes = 0;
        bool space = false;
        for (const unsigned char *s = (const unsigned char *)title; *s; s++) {
            if (*s == ' ' || (*s >= 9 && *s <= 13)) {
                space = n != 0;
                continue;
            }
            if (*s < 32 || *s == 127) return 400;
            if (space) {
                if (n >= sizeof normalized - 1) return 400;
                normalized[n++] = ' ';
                runes++;
                space = false;
            }
            if ((*s & 0xc0) != 0x80) runes++;
            if (n >= sizeof normalized - 1 || runes > 72) return 400;
            normalized[n++] = *s;
        }
        if (!n) return 400;
        normalized[n] = 0;
    }
    pthread_mutex_lock(&rt->lock);
    size_t *idx = map_slot(&rt->by_topic, id, "", false);
    topic *p = idx ? rt->topics[*idx] : NULL;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *o = topic_info(rt, d, id, p);
    int status = 404;
    if (!o) goto done;
    if (!title && p) {
        status = 409;
        if (p->head) goto done;
        for (task *t = rt->first; t; t = t->next)
            if (t->owner == p && t->readers) goto done;
    }
    time_t now = time(NULL);
    yyjson_mut_obj_remove_key(o, "updated_at");
    timestamp(d, o, "updated_at", now);
    if (title) {
        uint64_t rev = yyjson_mut_get_uint(get(o, "title_revision"));
        yyjson_mut_obj_put(o, yyjson_mut_str(d, "title"), yyjson_mut_str(d, normalized));
        yyjson_mut_obj_put(o, yyjson_mut_str(d, "title_customized"), yyjson_mut_true(d));
        yyjson_mut_obj_put(o, yyjson_mut_str(d, "title_revision"), yyjson_mut_uint(d, rev + 1));
    } else
        timestamp(d, o, "deleted_at", now);
    char *json = yyjson_mut_val_write(o, 0, NULL);
    if (!json || !rt->store.event(rt->store.data, title ? "topic_title_updated" : "topic_deleted", json)) {
        free(json);
        status = 500;
    } else if (title) {
        *out = json;
        status = 200;
    } else {
        free(json);
        if (rt->store.save_workspace) rt->store.save_workspace(rt->store.data, id, NULL);
        if (p) runtime_forget_topic(rt, p);
        status = 204;
    }
done:
    yyjson_mut_doc_free(d);
    pthread_mutex_unlock(&rt->lock);
    return status;
}

// A cursor names the last visible row, including rows from a prior process.
static bool before_cursor(const char **cursor, const char *id) {
    if (!*cursor || !**cursor) return false;
    if (id && eq(id, *cursor)) *cursor = NULL;
    return true;
}

// Stored history is a conversation snapshot. Never expose tool arguments,
// private fields or an incomplete tool turn as an editable task.
static void stored_turns(morph_runtime *rt, yyjson_mut_doc *d, J *items, const char *name, size_t limit,
                         const char *cursor) {
    char *json = NULL;
    if (!rt->store.load(rt->store.data, name, &json) || !json) {
        free(json);
        return;
    }
    yyjson_doc *doc = yyjson_read(json, strlen(json), 0);
    free(json);
    V *messages = yyjson_obj_get(yyjson_doc_get_root(doc), "messages");
    const char *answer = NULL;
    for (size_t i = yyjson_arr_size(messages); i && count(items) <= limit; i--) {
        V *m = yyjson_arr_get(messages, i - 1);
        const char *role = json_string(m, "role") ?: "", *text = json_string(m, "text");
        if (eq(role, "assistant") && !answer && !yyjson_obj_get(m, "calls")) answer = text;
        if (!eq(role, "user")) continue;
        const char *id = json_string(m, "task_id");
        if (answer && text && (!id || !runtime_find_task(rt, id)) && !before_cursor(&cursor, id)) {
            J *row = yyjson_mut_arr_add_obj(d, items);
            if (id) yyjson_mut_obj_add_strcpy(d, row, "id", id);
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

static void stored_topics(morph_runtime *rt, yyjson_mut_doc *d, J *items, strmap *seen, size_t limit,
                          const char *cursor) {
    char *json = rt->store.topics(rt->store.data);
    if (!json) return;
    yyjson_doc *doc = yyjson_read(json, strlen(json), 0);
    free(json);
    V *ids = yyjson_doc_get_root(doc), *v;
    size_t i, n;
    yyjson_arr_foreach(ids, i, n, v) {
        if (count(items) > limit) break;
        const char *id = yyjson_get_str(v);
        if (!id || !*id || strlen(id) > 128 || map_slot(seen, id, "", false) || before_cursor(&cursor, id))
            continue;
        J *row = topic_info(rt, d, id, NULL);
        if (!row) {
            row = yyjson_mut_obj(d);
            yyjson_mut_obj_add_strcpy(d, row, "id", id);
            yyjson_mut_obj_add_strcpy(d, row, "title", id);
        }
        yyjson_mut_arr_append(items, row);
        yyjson_mut_obj_add_bool(d, row, "archived", true);
    }
    yyjson_doc_free(doc);
}

char *morph_page_json(morph_runtime *rt, bool topics, const char *topic_id, const char *status, size_t limit,
                      const char *cursor) {
    pthread_mutex_lock(&rt->lock);
    task *rows[TASK_CAP];
    size_t n = 0;
    for (task *t = rt->first; t; t = t->next) rows[n++] = t;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d), *items = yyjson_mut_obj_add_arr(d, root, "items");
    yyjson_mut_obj_add_uint(d, root, "limit", limit);
    strmap seen = {0};
    while (n) {
        task *t = rows[--n];
        const char *name = t->owner->chat.id;
        if (topics) {
            size_t *visited = map_slot(&seen, name, "", true);
            if (!visited || (*visited)++) continue;
        } else if ((topic_id && !eq(topic_id, name)) ||
                   (status && !eq(status, waiting_for_answer(t) ? "running" : states[t->status])))
            continue;
        if (before_cursor(&cursor, topics ? name : t->id)) continue;
        if (count(items) > limit) break;
        J *item = topics ? topic_info(rt, d, name, t->owner) : task_info(rt, d, t, false);
        if (topics) {
            yyjson_mut_obj_add_strn(d, item, "last_message", t->text, brief_length(t->text));
        }
        yyjson_mut_arr_append(items, item);
    }
    if (count(items) <= limit && rt->store.topics) {
        if (topics)
            stored_topics(rt, d, items, &seen, limit, cursor);
        else if (topic_id && *topic_id && (!status || eq(status, "done")))
            stored_turns(rt, d, items, topic_id, limit, cursor);
    }
    free(seen.entries);
    bool more = count(items) > limit;
    if (more) yyjson_mut_arr_remove_last(items);
    const char *last = str(yyjson_mut_arr_get_last(items), "id");
    more = more && *last;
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
        if (t->status != PENDING || (id && !eq(id, t->approval)) ||
            eq(str(get(t->run->state, "pending"), "name"), "ask_user"))
            continue;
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

char *morph_settings_json(morph_runtime *rt, bool workspace) { return runtime_settings(rt, workspace, NULL); }
char *runtime_settings(morph_runtime *rt, bool workspace, const char *name) {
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
    topic *p;
    if (!runtime_topic(rt, name, &p)) {
        yyjson_mut_doc_free(d);
        pthread_mutex_unlock(&rt->lock);
        return NULL;
    }
    const char *active = p && p->workspace ? p->workspace : rt->workspace;
    bool attached = workspace && active && !eq(active, ".");
    yyjson_mut_obj_add_str(d, config, "workspace_dir", attached ? active : cfg->directory ?: "");
    if (workspace)
        yyjson_mut_obj_add_str(d, config, "source",
                               attached         ? "attachment"
                               : cfg->directory ? "default"
                                                : "none");
    yyjson_mut_obj_add_str(d, config, "relative_dir", active ?: ".");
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

char *morph_activity_json(morph_runtime *rt) {
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d), *rows = yyjson_mut_obj_add_arr(d, root, "topics");
    timestamp(d, root, "now", time(NULL));
    pthread_mutex_lock(&rt->lock);
    for (size_t i = 0; i < rt->n; i++) {
        topic *owner = rt->topics[i];
        int running = 0, queued = 0, pending = 0, approvals = 0, waiting = 0;
        task *latest = NULL, *done = NULL;
        for (task *t = rt->first; t; t = t->next) {
            if (t->owner != owner) continue;
            if (waiting_for_answer(t)) {
                waiting++;
                running++;
            } else if (t->status == PENDING) {
                pending++;
                approvals += !!*t->approval;
            } else if (t->status == RUNNING || t->status == QUEUED) {
                running++;
                queued += t->status == QUEUED;
            } else {
                latest = t;
                if (t->status == DONE) done = t;
            }
        }
        if (!latest && !pending && !running) continue;
        J *row = yyjson_mut_arr_add_obj(d, rows);
        yyjson_mut_obj_add_str(d, row, "id", owner->chat.id);
        yyjson_mut_obj_add_str(d, row, "status",
                               waiting   ? "waiting"
                               : pending ? "pending"
                               : running ? "running"
                                         : "");
        yyjson_mut_obj_add_int(d, row, "waiting", waiting);
        yyjson_mut_obj_add_int(d, row, "running", running);
        yyjson_mut_obj_add_int(d, row, "queued", queued);
        yyjson_mut_obj_add_int(d, row, "pending", pending);
        yyjson_mut_obj_add_int(d, row, "approvals", approvals);
        if (latest) yyjson_mut_obj_add_str(d, row, "latest_outcome", states[latest->status]);
        if (done) {
            yyjson_mut_obj_add_str(d, row, "latest_done_task_id", done->id);
            timestamp(d, row, "latest_done_at", done->created);
        }
    }
    char *out = yyjson_mut_val_write(root, 0, NULL);
    pthread_mutex_unlock(&rt->lock);
    yyjson_mut_doc_free(d);
    return out;
}
