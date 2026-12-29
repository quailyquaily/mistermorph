#include "internal.h"
#include <errno.h>
#include <sys/random.h>

long now_ms(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return t.tv_sec * 1000L + t.tv_nsec / 1000000;
}

const char *str(J *obj, const char *key) {
    const char *p = yyjson_mut_get_str(get(obj, key));
    return p ? p : "";
}

void put(morph_run *r, J *obj, const char *key, const char *value) {
    if (value) yyjson_mut_obj_put(obj, yyjson_mut_str(r->doc, key), yyjson_mut_strcpy(r->doc, value));
}

void number(morph_run *r, J *obj, const char *key, uint64_t value) {
    yyjson_mut_obj_put(obj, yyjson_mut_str(r->doc, key), yyjson_mut_uint(r->doc, value));
}

J *message(morph_run *r, const char *role, const char *text) {
    J *m = yyjson_mut_obj(r->doc);
    put(r, m, "role", role);
    put(r, m, "text", text);
    yyjson_mut_arr_append(r->history, m);
    return m;
}

bool morph_register(morph_engine *e, morph_tool t) {
    if (!e || !t.definition.name || !*t.definition.name || !t.execute) return false;
    for (size_t i = 0; i < e->n; ++i)
        if (eq(e->tools[i].definition.name, t.definition.name)) return false;
    morph_tool *tools = realloc(e->tools, (e->n + 1) * sizeof(t));
    if (!tools) return false;
    e->tools = tools;
    tools[e->n++] = t;
    return true;
}

morph_engine *morph_new(const morph_config *cfg) {
    if (!cfg || !cfg->model.model || !*cfg->model.model) return NULL;
    morph_engine *e = calloc(1, sizeof(*e));
    if (!e) return NULL;
    e->cfg = *cfg;
    e->dir = -1;
    if (e->cfg.timeout_ms <= 0) e->cfg.timeout_ms = 120000;
    if (e->cfg.steps <= 0) e->cfg.steps = 16;
    if (e->cfg.max_depth <= 0) e->cfg.max_depth = 1;
    if (cfg->files || cfg->shell) {
        if (!cfg->directory || (e->dir = open(cfg->directory, O_DIRECTORY | O_RDONLY | O_CLOEXEC)) < 0)
            goto fail;
    }
    if (install_tools(e)) return e;
fail:
    morph_free(e);
    return NULL;
}

void morph_free(morph_engine *e) {
    if (!e) return;
    mcp_close_all(e);
    if (e->dir >= 0) close(e->dir);
    free(e->tools);
    free(e);
}

static morph_run *allocate(morph_engine *e, yyjson_mut_doc *doc) {
    morph_run *r = calloc(1, sizeof(*r));
    if (!e || !r || !doc || pipe2(r->wake, O_NONBLOCK | O_CLOEXEC)) {
        free(r);
        yyjson_mut_doc_free(doc);
        return NULL;
    }
    pthread_mutex_init(&r->lock, NULL);
    r->engine = e;
    r->doc = doc;
    r->deadline = now_ms() + e->cfg.timeout_ms;
    return r;
}

morph_run *morph_start(morph_engine *e, const char *task) {
    uint64_t id;
    if (!task || !*task || getrandom(&id, sizeof(id), 0) != sizeof(id)) return NULL;
    morph_run *r = allocate(e, yyjson_mut_doc_new(NULL));
    if (!r) return NULL;
    r->state = yyjson_mut_obj(r->doc);
    yyjson_mut_doc_set_root(r->doc, r->state);
    number(r, r->state, "version", 1);
    number(r, r->state, "id", id);
    r->history = yyjson_mut_obj_add_arr(r->doc, r->state, "messages");
    message(r, "system", e->cfg.system ? e->cfg.system : "Use tools when needed. Report results accurately.");
    message(r, "user", task);
    return r;
}

void morph_run_free(morph_run *r) {
    if (!r) return;
    close(r->wake[0]);
    close(r->wake[1]);
    pthread_mutex_destroy(&r->lock);
    free(r->steer);
    yyjson_mut_doc_free(r->doc);
    free(r);
}

void morph_cancel(morph_run *r) {
    while (write(r->wake[1], "x", 1) < 0 && errno == EINTR) {
    }
}

int morph_remaining_ms(morph_run *r) {
    struct pollfd fd = {.fd = r->wake[0], .events = POLLIN};
    long left = r->deadline - now_ms();
    return left > 0 && poll(&fd, 1, 0) == 0 ? (int)left : 0;
}

bool morph_steer(morph_run *r, const char *s) {
    if (!s || !*s) return false;
    pthread_mutex_lock(&r->lock);
    bool ok = !r->finished;
    if (ok) {
        size_t n = r->steer ? strlen(r->steer) : 0;
        char *p = realloc(r->steer, n + strlen(s) + 2);
        if (p) {
            if (n) p[n++] = '\n';
            strcpy(p + n, s);
            r->steer = p;
        } else
            ok = false;
    }
    pthread_mutex_unlock(&r->lock);
    return ok;
}

bool drain_steer(morph_run *r, bool finish) {
    pthread_mutex_lock(&r->lock);
    char *s = r->steer;
    r->steer = NULL;
    if (!s && finish) r->finished = true;
    pthread_mutex_unlock(&r->lock);
    if (!s) return false;
    message(r, "user", s);
    free(s);
    return true;
}

const char *morph_output(morph_run *r) {
    if (r->waiting) return "approval required";
    if (*r->error) return r->error;
    return str(yyjson_mut_arr_get_last(r->history), "text");
}

uint64_t morph_tokens(morph_run *r) { return yyjson_mut_get_uint(get(r->state, "tokens")); }

char *morph_snapshot(morph_run *r) {
    if (r->finished || r->depth) return NULL;
    pthread_mutex_lock(&r->lock);
    number(r, r->state, "remaining", morph_remaining_ms(r));
    put(r, r->state, "steer", r->steer ? r->steer : "");
    char *s = yyjson_mut_write(r->doc, 0, NULL);
    pthread_mutex_unlock(&r->lock);
    return s;
}

morph_run *morph_restore(morph_engine *e, const char *data) {
    if (!data) return NULL;
    yyjson_doc *doc = yyjson_read(data, strlen(data), 0);
    if (!doc) return NULL;
    morph_run *r = allocate(e, yyjson_doc_mut_copy(doc, NULL));
    yyjson_doc_free(doc);
    if (!r) return NULL;
    r->state = yyjson_mut_doc_get_root(r->doc);
    r->history = get(r->state, "messages");
    r->waiting = yyjson_mut_is_obj(get(r->state, "pending"));
    uint64_t left = yyjson_mut_get_uint(get(r->state, "remaining"));
    if (yyjson_mut_get_uint(get(r->state, "version")) != 1 || count(r->history) < 2 ||
        left > (uint64_t)e->cfg.timeout_ms || (get(r->state, "batch") && !r->waiting)) {
        morph_run_free(r);
        return NULL;
    }
    r->deadline = now_ms() + left;
    morph_steer(r, str(r->state, "steer"));
    return r;
}

char *morph_pending(morph_run *r) {
    return r->waiting ? yyjson_mut_val_write(get(r->state, "pending"), 0, NULL) : NULL;
}

static morph_status drive(morph_run *r, int decision) {
    const morph_config *cfg = &r->engine->cfg;
    r->status = MORPH_ERROR;
    while (morph_remaining_ms(r)) {
        if (get(r->state, "batch")) {
            if (!dispatch(r, decision)) {
                if (r->waiting) return MORPH_PENDING;
                break;
            }
            decision = 0;
        }
        if (!morph_remaining_ms(r)) break;
        drain_steer(r, false);
        if (cfg->checkpoint && !r->depth) {
            char *snapshot = morph_snapshot(r);
            if (!snapshot) break;
            cfg->checkpoint(cfg->data, snapshot);
            free(snapshot);
        }
        uint64_t steps = yyjson_mut_get_uint(get(r->state, "steps"));
        if (steps >= (uint64_t)cfg->steps) {
            r->status = MORPH_LIMIT;
            strcpy(r->error, "step limit");
            break;
        }
        number(r, r->state, "steps", steps + 1);
        if (!compact(r, false) || !ask_model(r)) break;
        if (!morph_remaining_ms(r)) break;
        if (!get(r->state, "batch") && !drain_steer(r, true)) return r->status = MORPH_DONE;
    }
    if (!morph_remaining_ms(r)) {
        r->status = MORPH_CANCELLED;
        strcpy(r->error, "cancelled or timed out");
    }
    if (!*r->error) strcpy(r->error, "task failed");
    pthread_mutex_lock(&r->lock);
    r->finished = true;
    pthread_mutex_unlock(&r->lock);
    return r->status;
}

morph_status morph_execute(morph_run *r) {
    if (r->finished) return r->status;
    return r->waiting ? MORPH_PENDING : drive(r, 0);
}

morph_status morph_resume(morph_run *r, bool approve) {
    if (!r->waiting) return MORPH_ERROR;
    if (!morph_remaining_ms(r)) return MORPH_CANCELLED;
    morph_config *cfg = &r->engine->cfg;
    J *bound = get(r->state, "pending");
    J *batch = at(r->history, yyjson_mut_get_uint(get(r->state, "batch")));
    J *call = at(get(batch, "calls"), yyjson_mut_get_uint(get(r->state, "index")));
    if (!call || !eq(str(bound, "id"), str(call, "id")) || !eq(str(bound, "name"), str(call, "name")) ||
        !eq(str(bound, "args"), str(call, "args")) ||
        yyjson_mut_get_uint(get(bound, "run")) != yyjson_mut_get_uint(get(r->state, "id")) ||
        yyjson_mut_get_uint(get(bound, "step")) != yyjson_mut_get_uint(get(r->state, "steps")))
        return MORPH_ERROR;
    char *pending = morph_pending(r);
    bool ok = pending && cfg->claim && cfg->claim(cfg->data, pending);
    free(pending);
    if (!ok) return MORPH_ERROR;
    r->waiting = false;
    return drive(r, approve ? 1 : -1);
}
