#include "runtime_internal.h"
#include <sys/random.h>

static bool identifier(char *out, const char *kind) {
    uint64_t value;
    if (getrandom(&value, sizeof(value), 0) != sizeof(value)) return false;
    snprintf(out, 32, "%s-%016llx", kind, (unsigned long long)value);
    return true;
}

task *runtime_find_task(morph_runtime *rt, const char *id) {
    for (task *t = rt->first; t; t = t->next)
        if (eq(id, t->id)) return t;
    return NULL;
}

static void release(task *t) {
    morph_run_free(t->run);
    free(t->text);
    free(t->output);
    free(t);
}

// Tasks stay in submission order for scheduling and status queries. Each topic
// has a FIFO of unfinished turns. A pending head occupies no worker.
static void finish(task *t, state status) {
    t->status = status;
    topic *p = t->owner;
    task **link = &p->head, *prev = NULL;
    while (*link != t) {
        prev = *link;
        link = &prev->following;
    }
    *link = t->following;
    if (p->tail == t) p->tail = prev;
    morph_run_free(t->run);
    t->run = NULL;
}

// A suspended task has a journal entry but no worker to close it.
static void cancel_waiting(morph_runtime *rt, task *t) {
    if (t->run && rt->store.event) {
        t->committing = true;
        t->status = RUNNING;
        pthread_mutex_unlock(&rt->lock);
        runtime_record(rt, t, CANCELED, NULL);
        pthread_mutex_lock(&rt->lock);
    }
    finish(t, CANCELED);
}

static void *worker(void *data) {
    morph_runtime *rt = data;
    pthread_mutex_lock(&rt->lock);
    while (!rt->closing) {
        time_t expiry = 0, now = time(NULL);
        for (task *p = rt->first; p; p = p->next) {
            if (p->status != PENDING) continue;
            time_t deadline = p->paused + 86400;
            if (deadline <= now) {
                cancel_waiting(rt, p);
                pthread_cond_broadcast(&rt->changed);
            } else if (!expiry || deadline < expiry)
                expiry = deadline;
        }
        task *t = rt->first;
        while (t && (t->status != QUEUED || t->owner->head != t)) t = t->next;
        if (!t) {
            if (expiry)
                pthread_cond_timedwait(&rt->changed, &rt->lock, &(struct timespec){.tv_sec = expiry});
            else
                pthread_cond_wait(&rt->changed, &rt->lock);
            continue;
        }
        t->status = RUNNING;
        session *s = &t->owner->chat;
        morph_run *r = t->run;
        pthread_mutex_unlock(&rt->lock);
        bool recorded = r || runtime_record(rt, t, QUEUED, NULL);
        if (!r && recorded) r = session_start(s, rt->engine, &rt->store, t->text);
        pthread_mutex_lock(&rt->lock);
        t->run = r;
        if (!r || t->cancel || rt->closing) {
            if (!r) t->output = strdup("cannot load conversation");
            state status = (t->cancel || rt->closing) ? CANCELED : FAILED;
            if (recorded) {
                t->committing = true;
                pthread_mutex_unlock(&rt->lock);
                runtime_record(rt, t, status, t->output);
                pthread_mutex_lock(&rt->lock);
            }
            finish(t, status);
            pthread_cond_broadcast(&rt->changed);
            continue;
        }
        if (!t->decision) put(r, yyjson_mut_arr_get_last(r->history), "task_id", t->id);
        r->managed = true;
        r->task_id = t->id;
        r->topic = s->id;
        r->acp = &s->acp;
        r->deadline = now_ms() + (t->decision ? t->remaining : t->timeout);
        pthread_mutex_unlock(&rt->lock);
        morph_status result = t->decision ? morph_resume(r, t->decision > 0) : morph_execute(r);
        pthread_mutex_lock(&rt->lock);
        t->usage = r->usage;
        if (result == MORPH_DONE) t->owner->usage = r->usage;
        if (t->cancel || rt->closing || result == MORPH_CANCELLED) {
            pthread_mutex_unlock(&rt->lock);
            runtime_record(rt, t, CANCELED, NULL);
            pthread_mutex_lock(&rt->lock);
            finish(t, CANCELED);
        } else if (result == MORPH_PENDING && identifier(t->approval, "approval")) {
            t->paused = time(NULL);
            t->remaining = morph_remaining_ms(r);
            t->status = PENDING;
        } else {
            t->committing = true;
            pthread_mutex_unlock(&rt->lock);
            char *output = strdup(morph_output(r));
            if (!runtime_record(rt, t, result == MORPH_DONE ? DONE : FAILED, output) ||
                (result == MORPH_DONE && !rt->engine->acp_config && !session_commit(s, &rt->store, r))) {
                free(output);
                output = strdup("cannot save conversation");
                result = MORPH_ERROR;
            }
            pthread_mutex_lock(&rt->lock);
            t->output = output;
            finish(t, result == MORPH_DONE ? DONE : FAILED);
        }
        pthread_cond_broadcast(&rt->changed);
    }
    pthread_mutex_unlock(&rt->lock);
    return NULL;
}

morph_runtime *morph_runtime_new(morph_engine *e, const morph_store *store, unsigned workers) {
    if (!e || (store && e->acp_config) || !workers || workers > 64 ||
        (store && (!store->load || (!store->save && !store->event))))
        return NULL;
    morph_runtime *rt = calloc(1, sizeof(*rt) + workers * sizeof(pthread_t));
    if (!rt) return NULL;
    rt->engine = e;
    rt->workspace_root = -1;
    if (store) rt->store = *store;
    pthread_mutex_init(&rt->lock, NULL);
    pthread_cond_init(&rt->changed, NULL);
    while (rt->nworkers < workers) {
        if (pthread_create(&rt->workers[rt->nworkers], NULL, worker, rt)) {
            morph_runtime_free(rt);
            return NULL;
        }
        rt->nworkers++;
    }
    return rt;
}

static void free_topic(topic *p) {
    acp_close(p->chat.acp);
    free(p->chat.history);
    free(p->chat.id);
    free(p);
}

void morph_runtime_free(morph_runtime *rt) {
    if (!rt) return;
    pthread_mutex_lock(&rt->lock);
    rt->closing = true;
    for (task *t = rt->first; t; t = t->next)
        if (t->status == RUNNING && t->run && !t->committing) morph_cancel(t->run);
    pthread_cond_broadcast(&rt->changed);
    pthread_mutex_unlock(&rt->lock);
    for (unsigned i = 0; i < rt->nworkers; i++) pthread_join(rt->workers[i], NULL);
    while (rt->first) {
        task *next = rt->first->next;
        if (rt->first->run) runtime_record(rt, rt->first, CANCELED, NULL);
        release(rt->first);
        rt->first = next;
    }
    for (size_t i = 0; i < rt->n; i++) free_topic(rt->topics[i]);
    free(rt->topics);
    if (rt->workspace_root >= 0) close(rt->workspace_root);
    free(rt->workspace);
    free(rt->by_topic.entries);
    pthread_cond_destroy(&rt->changed);
    pthread_mutex_destroy(&rt->lock);
    free(rt);
}

static topic *conversation(morph_runtime *rt, const char *name) {
    size_t *idx = map_slot(&rt->by_topic, name, "", false);
    if (idx) return rt->topics[*idx];
    topic **topics = array_grow(rt->topics, rt->n, &rt->capacity, sizeof(topic *));
    if (!topics) return NULL;
    rt->topics = topics;
    topic *p = calloc(1, sizeof(*p));
    if (!p) return NULL;
    p->chat.id = strdup(name);
    if (!p->chat.id || !(idx = map_slot(&rt->by_topic, p->chat.id, "", true))) {
        free(p->chat.id);
        free(p);
        return NULL;
    }
    *idx = rt->n;
    return rt->topics[rt->n++] = p;
}

static void enqueue(morph_runtime *rt, task *t) {
    topic *p = t->owner;
    if (!p->records++) p->created = t->created;
    p->updated = t->created;
    if (p->tail)
        p->tail->following = t;
    else
        p->head = t;
    p->tail = t;
    if (rt->last)
        rt->last->next = t;
    else
        rt->first = t;
    rt->last = t;
    rt->count++;
    pthread_cond_broadcast(&rt->changed);
}

static void remove_topic(morph_runtime *rt, topic *owner) {
    size_t pos = *map_slot(&rt->by_topic, owner->chat.id, "", false);
    rt->topics[pos] = rt->topics[--rt->n];
    map_clear(&rt->by_topic);
    for (size_t i = 0; i < rt->n; i++) *map_slot(&rt->by_topic, rt->topics[i]->chat.id, "", true) = i;
    free_topic(owner);
}

// Called under rt->lock after persisting a topic deletion.
void runtime_forget_topic(morph_runtime *rt, topic *p) {
    rt->last = NULL;
    for (task **link = &rt->first; *link;) {
        task *v = *link;
        if (v->owner == p) {
            *link = v->next;
            release(v);
            rt->count--;
        } else {
            rt->last = v;
            link = &v->next;
        }
    }
    remove_topic(rt, p);
}

char *morph_submit(morph_runtime *rt, const char *name, const char *text, int timeout) {
    char generated[32];
    if (!name) {
        if (!identifier(generated, "topic")) return NULL;
        name = generated;
    }
    if (!*name || strlen(name) > 128 || !text || !*text || timeout < 0) return NULL;
    task *t = calloc(1, sizeof(*t));
    if (!t) return NULL;
    char *id = NULL;
    pthread_mutex_lock(&rt->lock);
    if (rt->count >= TASK_CAP) {
        task **link = &rt->first, *prev = NULL;
        while (*link && ((*link)->status < DONE || (*link)->readers)) {
            prev = *link;
            link = &prev->next;
        }
        task *old = *link;
        if (!old) goto done;
        *link = old->next;
        if (rt->last == old) rt->last = prev;
        topic *owner = old->owner;
        if (!--owner->records && !eq(owner->chat.id, name)) {
            remove_topic(rt, owner);
        }
        release(old);
        rt->count--;
    }
    if (!identifier(t->id, "task") || !(t->text = strdup(text)) || !(t->owner = conversation(rt, name)) ||
        !(id = strdup(t->id)))
        goto done;
    t->created = time(NULL);
    t->timeout = timeout ? timeout : rt->engine->cfg.timeout_ms;
    enqueue(rt, t);
done:
    pthread_mutex_unlock(&rt->lock);
    if (!id) release(t);
    return id;
}

static bool stop_task(morph_runtime *rt, task *t) {
    if (!t || t->status >= DONE || t->committing) return false;
    t->cancel = true;
    if (t->status != RUNNING)
        cancel_waiting(rt, t);
    else if (t->run)
        morph_cancel(t->run);
    return true;
}

bool morph_task_steer(morph_runtime *rt, const char *id, const char *text) {
    pthread_mutex_lock(&rt->lock);
    task *t = runtime_find_task(rt, id);
    bool ok =
        t && t->status == RUNNING && t->run && !t->cancel && !t->committing && morph_steer(t->run, text);
    pthread_mutex_unlock(&rt->lock);
    return ok;
}

bool morph_task_stop(morph_runtime *rt, const char *id) {
    pthread_mutex_lock(&rt->lock);
    bool active = stop_task(rt, runtime_find_task(rt, id));
    pthread_cond_broadcast(&rt->changed);
    pthread_mutex_unlock(&rt->lock);
    return active;
}

bool morph_topic_stop(morph_runtime *rt, const char *id) {
    pthread_mutex_lock(&rt->lock);
    bool active = false;
    for (task *t = rt->first; t; t = t->next)
        if (eq(t->owner->chat.id, id) && stop_task(rt, t)) active = true;
    pthread_cond_broadcast(&rt->changed);
    pthread_mutex_unlock(&rt->lock);
    return active;
}

char *morph_decide(morph_runtime *rt, const char *id, bool approve) {
    char *out = NULL;
    pthread_mutex_lock(&rt->lock);
    for (task *t = rt->first; t; t = t->next) {
        if (t->status != PENDING || !eq(id, t->approval)) continue;
        if (time(NULL) >= t->paused + 86400)
            cancel_waiting(rt, t);
        else {
            t->decision = approve ? 1 : -1;
            t->status = QUEUED;
            if (asprintf(
                    &out,
                    "{\"approval_request_id\":\"%s\",\"task_id\":\"%s\",\"status\":\"%s\",\"resumed\":true}",
                    t->approval, t->id, approve ? "approved" : "denied") < 0)
                out = NULL;
        }
        pthread_cond_broadcast(&rt->changed);
        break;
    }
    pthread_mutex_unlock(&rt->lock);
    return out;
}

// Replace the selected turn and its suffix. A busy topic or a compacted
// turn cannot be edited safely. Keep unrelated topic queues intact.
char *morph_replace(morph_runtime *rt, const char *name, const char *id, const char *text, int timeout) {
    if (!name || !id || !text || !*text || timeout < 0) return NULL;
    char *reply = NULL, *history = NULL;
    yyjson_doc *old = NULL;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    task *t = calloc(1, sizeof(*t));
    pthread_mutex_lock(&rt->lock);
    task *target = runtime_find_task(rt, id);
    char *archive = NULL;
    if (!t || !d || rt->engine->acp_config || rt->closing || !*name || strlen(name) > 128 || !*id) goto done;
    size_t *idx = map_slot(&rt->by_topic, name, "", false);
    topic *p = idx ? rt->topics[*idx] : NULL;
    if (p && p->head) goto done;
    if (target && (target->status != DONE || target->owner != p)) goto done;
    const char *source = p ? p->chat.history : NULL;
    if (!target) {
        if (!rt->store.event || rt->count >= TASK_CAP) goto done;
        if (!source) {
            if (!rt->store.load(rt->store.data, name, &archive)) goto done;
            source = archive;
        }
    }
    if (!source) goto done;
    old = yyjson_read(source, strlen(source), 0);
    J *root = yyjson_val_mut_copy(d, yyjson_doc_get_root(old)), *messages = get(root, "messages"), *m;
    size_t i, n;
    each(messages, i, n, m) if (eq(str(m, "task_id"), id)) break;
    if (i >= count(messages)) goto done;
    J *response = yyjson_mut_obj(d), *removed = yyjson_mut_obj_add_arr(d, response, "removed_task_ids");
    // Archived turns precede the live queue. Include every superseded id so
    // replay cannot resurrect the old suffix after another restart.
    if (!target) {
        for (size_t j = i; j < count(messages); j++) {
            const char *old_id = str(at(messages, j), "task_id");
            if (*old_id && !runtime_find_task(rt, old_id) &&
                !yyjson_mut_arr_prepend(removed, yyjson_mut_str(d, old_id)))
                goto done;
        }
        if (!p && !(p = conversation(rt, name))) goto done;
    }
    if (!yyjson_mut_arr_remove_range(messages, i, count(messages) - i)) goto done;
    history = yyjson_mut_val_write(root, 0, NULL);
    if (!history || !identifier(t->id, "task") || !(t->text = strdup(text))) goto done;
    t->owner = p;
    t->created = time(NULL);
    t->timeout = timeout ? timeout : rt->engine->cfg.timeout_ms;
    for (task *v = target ?: rt->first; v; v = v->next)
        if (v->owner == p) {
            if (v->readers || !yyjson_mut_arr_prepend(removed, yyjson_mut_str(d, v->id))) goto done;
        }
    yyjson_mut_obj_add_str(d, response, "replaced_task_id", id);
    yyjson_mut_obj_add_str(d, response, "topic_id", name);
    yyjson_mut_obj_add_str(d, response, "status", "queued");
    yyjson_mut_obj_add_str(d, response, "id", t->id);
    reply = yyjson_mut_val_write(response, 0, NULL);
    if (!reply) goto done;
    if (rt->store.event) {
        yyjson_mut_obj_add_str(d, response, "task", text);
        char *event = yyjson_mut_val_write(response, 0, NULL);
        bool ok = event && rt->store.event(rt->store.data, "task_replace", event);
        free(event);
        if (!ok) goto failed;
    } else if (rt->store.save && !rt->store.save(rt->store.data, name, history))
        goto failed;
    free(p->chat.history);
    p->chat.history = history;
    p->chat.loaded = true;
    history = NULL;
    p->usage = (context_usage){0};
    bool drop = !target;
    rt->last = NULL;
    for (task **link = &rt->first; *link;) {
        task *v = *link;
        if (!drop && v == target) drop = true;
        if (drop && v->owner == p) {
            *link = v->next;
            release(v);
            rt->count--;
            p->records--;
        } else {
            rt->last = v;
            link = &v->next;
        }
    }
    enqueue(rt, t);
    t = NULL;
    goto done;
failed:
    free(reply);
    reply = NULL;
done:
    pthread_mutex_unlock(&rt->lock);
    if (t) release(t);
    free(history);
    free(archive);
    yyjson_mut_doc_free(d);
    yyjson_doc_free(old);
    return reply;
}
