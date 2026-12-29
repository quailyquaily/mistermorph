#include "mcp.h"
#include <ctype.h>
#include <strings.h>

struct mcp_tool {
    server *owner;
    char *name, *schema, *description;
    char *remote;
    mcp_tool *next;
};

static V *result(yyjson_doc *d) { return yyjson_obj_get(yyjson_doc_get_root(d), "result"); }

static bool answer_request(server *s, limit l, V *method, V *id) {
    if (!id) return true;
    if (s->url || (!yyjson_is_int(id) && !yyjson_is_str(id))) return false;
    char *key = yyjson_val_write(id, 0, NULL);
    char *msg = NULL;
    const char *reply = yyjson_equals_str(method, "ping")
                            ? "\"result\":{}"
                            : "\"error\":{\"code\":-32601,\"message\":\"Method not found\"}";
    bool ok =
        key && asprintf(&msg, "{\"jsonrpc\":\"2.0\",\"id\":%s,%s}", key, reply) >= 0 && mcp_send(s, l, msg);
    free(msg);
    free(key);
    return ok;
}

static yyjson_doc *rpc(server *s, limit l, const char *method, const char *name, const char *args) {
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d);
    yyjson_mut_obj_add_str(d, root, "jsonrpc", "2.0");
    yyjson_mut_obj_add_str(d, root, "method", method);
    yyjson_mut_obj_add_uint(d, root, "id", ++s->id);
    J *params = yyjson_mut_obj_add_obj(d, root, "params");
    if (eq(method, "initialize")) {
        yyjson_mut_obj_add_str(d, params, "protocolVersion", "2025-11-25");
        yyjson_mut_obj_add_obj(d, params, "capabilities");
        J *info = yyjson_mut_obj_add_obj(d, params, "clientInfo");
        yyjson_mut_obj_add_str(d, info, "name", "morph");
        yyjson_mut_obj_add_str(d, info, "version", "1");
    } else if (name) {
        yyjson_mut_obj_add_str(d, params, "name", name);
        yyjson_mut_obj_add_val(d, params, "arguments", yyjson_mut_raw(d, args));
    } else if (args)
        yyjson_mut_obj_add_str(d, params, "cursor", args);
    char *json = yyjson_mut_val_write(root, 0, NULL);
    yyjson_mut_doc_free(d);
    bool sent = json && mcp_send(s, l, json);
    free(json);
    if (!sent) return NULL;
    while (now_ms() < l.deadline) {
        char *line = mcp_receive(s, l);
        if (!line) break;
        yyjson_doc *doc = yyjson_read(line, strlen(line), 0);
        free(line);
        V *obj = yyjson_doc_get_root(doc), *id = yyjson_obj_get(obj, "id"),
          *request = yyjson_obj_get(obj, "method");
        bool ok = yyjson_equals_str(yyjson_obj_get(obj, "jsonrpc"), "2.0");
        if (ok && request)
            ok = answer_request(s, l, request, id);
        else {
            if (ok && yyjson_is_uint(id) && yyjson_get_uint(id) == s->id &&
                (yyjson_is_obj(result(doc)) || yyjson_is_obj(yyjson_obj_get(obj, "error"))))
                return doc;
            ok = false;
        }
        yyjson_doc_free(doc);
        if (!ok) break;
    }
    return NULL;
}

static bool initialize(server *s, limit l) {
    s->version[0] = s->session[0] = 0;
    if (!mcp_start(s)) return false;
    yyjson_doc *doc = rpc(s, l, "initialize", NULL, NULL);
    V *res = result(doc);
    const char *v = mcp_string(res, "protocolVersion");
    bool ok = v &&
              (eq(v, "2025-11-25") || eq(v, "2025-06-18") || eq(v, "2025-03-26") ||
               (!s->url && eq(v, "2024-11-05"))) &&
              yyjson_is_obj(yyjson_obj_get(yyjson_obj_get(res, "capabilities"), "tools"));
    if (ok) {
        strcpy(s->version, v);
        ok = mcp_send(s, l, "{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}");
    }
    yyjson_doc_free(doc);
    return ok;
}

static char *format(yyjson_doc *doc) {
    V *res = result(doc), *error = yyjson_obj_get(yyjson_doc_get_root(doc), "error");
    V *structured = yyjson_obj_get(res, "structuredContent"), *items = yyjson_obj_get(res, "content");
    bool failed = error || yyjson_is_true(yyjson_obj_get(res, "isError"));
    char *out = NULL;
    if (error)
        out = strdup(mcp_string(error, "message") ?: "JSON-RPC error");
    else if (structured && (yyjson_obj_size(structured) || !yyjson_arr_size(items)))
        out = yyjson_val_write(structured, 0, NULL);
    else {
        size_t i, n, used = 0;
        V *v;
        yyjson_arr_foreach(items, i, n, v) {
            const char *text = mcp_string(v, "text");
            if (!text) text = mcp_string(yyjson_obj_get(v, "resource"), "text");
            char *other = text ? NULL : yyjson_val_write(v, 0, NULL);
            if (!text) text = other;
            size_t len = text ? strlen(text) : 0;
            char *p = realloc(out, used + len + 2);
            if (!p || !text) {
                free(p ? p : out);
                free(other);
                return NULL;
            }
            out = p;
            if (used) out[used++] = '\n';
            memcpy(out + used, text, len + 1);
            used += len;
            free(other);
        }
    }
    if (failed) {
        char *msg = NULL;
        if (asprintf(&msg, "MCP error: %s", out ?: "tool failed") < 0) msg = NULL;
        free(out);
        return msg;
    }
    return out ?: strdup("");
}

static char *call(morph_run *r, const char *args, void *data) {
    mcp_tool *t = data;
    server *s = t->owner;
    limit l = {r, r->deadline};
    while (pthread_mutex_trylock(&s->lock)) {
        if (!morph_remaining_ms(r)) return NULL;
        usleep(5000);
    }
    yyjson_doc *doc = NULL;
    if (morph_remaining_ms(r) && (*s->version || initialize(s, l)))
        doc = rpc(s, l, "tools/call", t->remote, args);
    // A lost response does not prove that the operation failed. Reconnect
    // on the next invocation only. Never automatically replay this call.
    if (!doc || s->url) mcp_stop(s);
    if (!doc) s->version[0] = 0;
    pthread_mutex_unlock(&s->lock);
    char *out = doc ? format(doc) : strdup("MCP transport failed; outcome unknown, do not repeat");
    yyjson_doc_free(doc);
    return out;
}

static bool add_tool(morph_engine *e, server *s, V *spec, V *allowed) {
    const char *name = mcp_string(spec, "name");
    if (!name || !*name) return false;
    if (yyjson_arr_size(allowed)) {
        bool found = false;
        size_t i, n;
        V *v;
        yyjson_arr_foreach(allowed, i, n, v) if (yyjson_equals_str(v, name)) found = true;
        if (!found) return true;
    }
    V *schema = yyjson_obj_get(spec, "inputSchema");
    if (!yyjson_is_obj(schema)) return false;
    mcp_tool *t = calloc(1, sizeof(*t));
    if (!t) return false;
    t->owner = s;
    t->next = s->tools;
    s->tools = t;
    if (asprintf(&t->name, "mcp_%s__%s", s->name, name) < 0 ||
        asprintf(&t->description, "[mcp:%s] %s", s->name, mcp_string(spec, "description") ?: "") < 0)
        return false;
    t->remote = strdup(name);
    t->schema = yyjson_val_write(schema, 0, NULL);
    return t->remote && t->schema &&
           morph_register(e, (morph_tool){.definition = {.name = t->name,
                                                         .description = t->description,
                                                         .parameters_json = t->schema},
                                          .execute = call,
                                          .data = t});
}

static bool discover(morph_engine *e, server *s, limit l) {
    V *allowed = yyjson_obj_get(s->config, "allowed_tools");
    if (allowed && !yyjson_is_arr(allowed)) return false;
    if (!initialize(s, l)) return false;
    char *cursor = NULL;
    do {
        yyjson_doc *doc = rpc(s, l, "tools/list", NULL, cursor);
        V *res = result(doc), *tools = yyjson_obj_get(res, "tools"), *tool;
        bool ok = yyjson_is_arr(tools);
        size_t i, n;
        yyjson_arr_foreach(tools, i, n, tool) {
            if (!add_tool(e, s, tool, allowed)) {
                ok = false;
                break;
            }
        }
        const char *next = mcp_string(res, "nextCursor");
        if (cursor && next && eq(cursor, next)) ok = false;
        free(cursor);
        cursor = ok && next && *next ? strdup(next) : NULL;
        if (ok && next && *next && !cursor) ok = false;
        yyjson_doc_free(doc);
        if (!ok) return false;
    } while (cursor);
    if (s->url) mcp_stop(s);
    return true;
}

static bool selected(const char *task, const char *name) {
    size_t n = strlen(name);
    for (const char *p = task; p && *p; p++) {
        if (strncasecmp(p, "$mcp_", 5) || strncasecmp(p + 5, name, n)) continue;
        unsigned char c = p[5 + n];
        if (!isalnum(c) && c != '_' && c != '-') return true;
    }
    return false;
}

bool morph_mcp_load(morph_engine *e, const char *file, const char *task, char *err, size_t cap) {
    if (!e || !file || e->mcp_config) {
        snprintf(err, cap, "MCP: provide one configuration per engine");
        return false;
    }
    size_t start = e->n;
    yyjson_doc *doc = yyjson_read_file(file, 0, NULL, NULL);
    e->mcp_config = doc;
    V *cfg = yyjson_doc_get_root(doc);
    if (yyjson_obj_get(cfg, "mcp")) cfg = yyjson_obj_get(cfg, "mcp");
    V *items = yyjson_obj_get(cfg, "servers"), *item;
    bool ok = false;
    size_t i, n;
    snprintf(err, cap, "MCP: expected a JSON configuration with servers");
    if (!yyjson_is_arr(items)) goto done;
    yyjson_arr_foreach(items, i, n, item) {
        const char *name = mcp_string(item, "name"), *type = mcp_string(item, "type");
        snprintf(err, cap, "MCP: invalid server at index %zu", i);
        if (!name || !isalpha((unsigned char)*name) ||
            strspn(name, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-") != strlen(name))
            goto done;
        V *enabled = yyjson_obj_get(item, "enable"), *demand = yyjson_obj_get(item, "on_demand");
        if ((enabled && !yyjson_is_bool(enabled)) || (demand && !yyjson_is_bool(demand))) goto done;
        if (yyjson_is_false(enabled) || (yyjson_is_true(demand) && !selected(task, name))) continue;
        for (server *p = e->servers; p; p = p->next)
            if (!strcasecmp(p->name, name)) goto done;
        server *s = calloc(1, sizeof(*s));
        if (!s) goto done;
        pthread_mutex_init(&s->lock, NULL);
        s->fd = -1;
        s->next = e->servers;
        e->servers = s;
        s->config = item;
        s->name = name;
        if (!type && yyjson_obj_get(item, "type")) goto done;
        if (type && eq(type, "http")) {
            s->url = mcp_string(item, "url");
            if (!s->url || (strncmp(s->url, "https://", 8) && strncmp(s->url, "http://", 7))) goto done;
        } else if (type && !eq(type, "stdio"))
            goto done;
        int ms = e->cfg.timeout_ms;
        snprintf(err, cap, "MCP: %s initialization or tool discovery failed", name);
        if (!discover(e, s, (limit){NULL, now_ms() + (ms < 10000 ? ms : 10000)})) goto done;
    }
    ok = true;
done:
    if (!ok) {
        e->n = start;
        mcp_close_all(e);
    }
    return ok;
}

void mcp_close_all(morph_engine *e) {
    while (e->servers) {
        server *s = e->servers;
        e->servers = s->next;
        if (s->url && *s->session && *s->version) mcp_send(s, (limit){NULL, now_ms() + 500}, NULL);
        mcp_stop(s);
        while (s->tools) {
            mcp_tool *t = s->tools;
            s->tools = t->next;
            free(t->schema);
            free(t->description);
            free(t->name);
            free(t->remote);
            free(t);
        }

        pthread_mutex_destroy(&s->lock);
        free(s);
    }
    yyjson_doc_free(e->mcp_config);
    e->mcp_config = NULL;
}
