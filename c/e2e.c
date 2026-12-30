#include "pair.h"
#include "src/transport.h"
#include <mbedtls/platform_util.h>
#ifdef MORPH_SQLITE
#include "storage/state.h"
#endif

// HTTP over the v1 encrypted multiplexer. A client has one outstanding
// request at a time, with a separate request ID for each poll.
static bool send_chunk(paired *p, const char *type, uint32_t id, const char *body, size_t size, int value) {
    char header[160];
    snprintf(header, sizeof(header), "{\"t\":\"%s\",\"id\":%u,\"n\":%d}", type, id, value);
    return pair_send(p, header, body, size);
}
static yyjson_doc *receive_id(paired *p, uint32_t id, char **data, size_t *size) {
    for (;;) {
        yyjson_doc *doc = pair_recv(p, data, size);
        if (!doc) return NULL;
        V *v = yyjson_doc_get_root(doc);
        if (yyjson_get_uint(yyjson_obj_get(v, "id")) == id) return doc;
        free(*data);
        yyjson_doc_free(doc);
    }
}

paired *connect_endpoint(const char *base, const char *code) {
    char rid[65], path[128];
    if (!routing_id(code, rid)) return NULL;
    snprintf(path, sizeof(path), "/v1/e2e/client?rid=%s", rid);
    paired *p = calloc(1, sizeof(*p));
    if (!p) return NULL;
    if (pair_start(p, ws_dial(base, path, NULL, NULL), code, false)) return p;
    pair_close(p);
    return NULL;
}

bool paired_resource(const char *method, const char *resource) {
    if (strlen(resource) > 900 || strstr(resource, "..") || strpbrk(resource, "#\\ \r\n")) return false;
    bool read = eq(method, "GET"), post = eq(method, "POST"), put = eq(method, "PUT"),
         del = eq(method, "DELETE");
    if (read || post || put || del || eq(method, "PATCH")) {
        const char *allowed[] = {"workspace",    "todo",           "heartbeat",       "persona",
                                 "contacts",     "stats",          "memories",        "journal",
                                 "llm/profiles", "settings/agent", "settings/config", "artifacts/preview",
                                 "attachments",  "voice"};
        for (size_t i = 0; i < sizeof allowed / sizeof *allowed; i++) {
            size_t len = strlen(allowed[i]);
            if (!strncmp(resource, allowed[i], len) &&
                (!resource[len] || resource[len] == '?' || resource[len] == '/')) {
                if (!strncmp(resource, "workspace/open", 14)) return false;
                return true;
            }
        }
    }
    if (put || del) return !strncmp(resource, "topics/", 7);
    bool get = eq(method, "GET");
    if (!get && !eq(method, "POST")) return false;
    size_t n = strcspn(resource, "/?");
    if ((n == 5 && !strncmp(resource, "tasks", n)) || (n == 6 && !strncmp(resource, "topics", n)) ||
        (n == 9 && !strncmp(resource, "approvals", n)))
        return true;
    return get && (eq(resource, "endpoints") || eq(resource, "commands") || eq(resource, "overview") ||
                   eq(resource, "health") || eq(resource, "models/library"));
}

int endpoint_request(paired *p, const char *method, const char *path, const char *body, char **out) {
    uint32_t id = ++p->request;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *h = yyjson_mut_obj(d), *fields = yyjson_mut_obj_add_obj(d, h, "headers");
    yyjson_mut_obj_add_str(d, h, "t", "hreq");
    yyjson_mut_obj_add_uint(d, h, "id", id);
    yyjson_mut_obj_add_str(d, h, "method", method);
    yyjson_mut_obj_add_str(d, h, "path", path);
    yyjson_mut_arr_add_str(d, yyjson_mut_obj_add_arr(d, fields, "Content-Type"), "application/json");
    char *text = yyjson_mut_val_write(h, 0, NULL);
    bool ok = text && pair_send(p, text, NULL, 0);
    free(text);
    yyjson_mut_doc_free(d);
    size_t left = body ? strlen(body) : 0, credit = 262144;
    bool sent = false, done = false;
    uint64_t status = 0;
    char *result = NULL;
    size_t total = 0;
    while (ok && !done) {
        while (left && credit && ok) {
            size_t take = left > 32768 ? 32768 : left;
            if (take > credit) take = credit;
            ok = send_chunk(p, "hbody", id, body, take, 0);
            body += take;
            left -= take;
            credit -= take;
        }
        if (ok && !sent && !left) ok = sent = send_chunk(p, "hreqend", id, NULL, 0, 0);
        if (!ok) break;
        char *data;
        size_t n;
        yyjson_doc *doc = receive_id(p, id, &data, &n);
        if (!doc) break;
        V *v = yyjson_doc_get_root(doc);
        const char *type = json_string(v, "t") ?: "";
        if (eq(type, "hack"))
            credit += yyjson_get_uint(yyjson_obj_get(v, "n"));
        else if (eq(type, "hres"))
            status = yyjson_get_uint(yyjson_obj_get(v, "status"));
        else if (eq(type, "hchunk"))
            ok = append_text(&result, &total, data, n) && send_chunk(p, "hrack", id, NULL, 0, n);
        else if (eq(type, "hend"))
            done = true;
        else
            ok = false;
        free(data);
        yyjson_doc_free(doc);
    }
    if (!done || status < 200 || status > 599 || (result && strlen(result) != total)) {
        free(result);
        return 502;
    }
    *out = result;
    return (int)status;
}

enum relay_state { CONNECTING, CONNECTED, REPLACED, FAILED };
struct endpoint {
    morph_runtime *runtime;
    cli_options *options;
    const char *base, *registration, *state_dir;
    char code[44], rid[65];
    bool fixed, started;
    atomic_bool stop;
    atomic_int state, sessions;
    pthread_t thread;
};
typedef struct {
    endpoint *server;
    char sid[33];
    pthread_t thread;
    atomic_bool done;
    bool started;
} session_slot;

enum { MAX_STREAMS = 16, WINDOW = 262144 };
typedef struct {
    uint32_t id;
    yyjson_doc *head;
    char *body, *result;
    size_t length, offset, credit;
} stream;

static void release_stream(stream *r) {
    yyjson_doc_free(r->head);
    free(r->body);
    free(r->result);
    *r = (stream){0};
}

static bool flush_response(paired *p, stream *r) {
    while (r->offset < r->length && r->credit) {
        size_t n = r->length - r->offset;
        if (n > 32768) n = 32768;
        if (n > r->credit) n = r->credit;
        if (!send_chunk(p, "hchunk", r->id, r->result + r->offset, n, 0)) return false;
        r->offset += n;
        r->credit -= n;
    }
    if (r->offset < r->length) return true;
    bool ok = send_chunk(p, "hend", r->id, NULL, 0, 0);
    release_stream(r);
    return ok;
}

static bool handle_frame(endpoint *e, paired *p, stream *streams, yyjson_doc **doc, char *data, size_t size) {
    V *h = yyjson_doc_get_root(*doc);
    uint64_t id = yyjson_get_uint(yyjson_obj_get(h, "id"));
    const char *kind = json_string(h, "t") ?: "";
    if (id > UINT32_MAX) return false;
    stream *r = NULL, *available = NULL;
    for (int i = 0; i < MAX_STREAMS; ++i) {
        if (!streams[i].head)
            available = streams + i;
        else if (streams[i].id == id)
            r = streams + i;
    }
    if (eq(kind, "hreq")) {
        if (r || !available) return false;
        *available = (stream){.id = id, .head = *doc, .credit = WINDOW};
        *doc = NULL;
        return true;
    }
    if (!r) return true; // Late acknowledgements after hend.
    if (eq(kind, "hcancel")) {
        release_stream(r);
        return true;
    }
    if (r->result) {
        uint64_t n = yyjson_get_uint(yyjson_obj_get(h, "n"));
        if (!eq(kind, "hrack") || !n || n > WINDOW - r->credit) return false;
        r->credit += n;
        return flush_response(p, r);
    }
    if (eq(kind, "hbody"))
        return size && size <= 1048576 - r->length && !memchr(data, 0, size) &&
               append_text(&r->body, &r->length, data, size) && send_chunk(p, "hack", id, NULL, 0, size);
    if (!eq(kind, "hreqend")) return false;
    V *request = yyjson_doc_get_root(r->head);
    char *body = r->body, *out = NULL;
    const char *path = json_string(request, "path") ?: "", *method = json_string(request, "method") ?: "";
    // pair_start has authenticated the peer. Only expose runtime resources.
    int status = 403;
    if (eq(path, "/health") && eq(method, "GET")) {
        out = strdup("{\"status\":\"ok\",\"mode\":\"morph-c\"}");
        status = 200;
    } else if (!strncmp(path, "/api/", 5) && paired_resource(method, path + 5)) {
        char resource[1024];
        strcpy(resource, path + 5);
        status = endpoint_route(e->runtime, e->options, method, resource, body ?: "", &out);
    }
    char header[160];
    snprintf(header, sizeof(header),
             "{\"t\":\"hres\",\"id\":%u,\"status\":%d,\"headers\":{\"Content-Type\":[\"application/json\"]}}",
             r->id, status);
    r->result = out ?: strdup("{\"error\":\"request rejected\"}");
    if (!r->result || !pair_send(p, header, NULL, 0)) return false;
    r->length = strlen(r->result);
    return flush_response(p, r);
}
static void *serve_session(void *data) {
    session_slot *slot = data;
    endpoint *e = slot->server;
    char path[160];
    snprintf(path, sizeof(path), "/v1/e2e/host?rid=%s&sid=%s", e->rid, slot->sid);
    paired *p = calloc(1, sizeof(*p));
    if (p && pair_start(p, ws_dial(e->base, path, e->registration, &e->stop), e->code, true)) {
        atomic_fetch_add(&e->sessions, 1);
        stream streams[MAX_STREAMS] = {0};
        while (!atomic_load(&e->stop)) {
            char *payload;
            size_t size;
            yyjson_doc *doc = pair_recv(p, &payload, &size);
            if (!doc) break;
            bool ok = handle_frame(e, p, streams, &doc, payload, size);
            free(payload);
            yyjson_doc_free(doc);
            if (!ok) break;
        }
        atomic_fetch_sub(&e->sessions, 1);
        for (int i = 0; i < MAX_STREAMS; ++i) release_stream(streams + i);
    }
    if (p) pair_close(p);
    atomic_store(&slot->done, true);
    return NULL;
}

static void *register_endpoint(void *data) {
    endpoint *e = data;
    char path[128];
    snprintf(path, sizeof(path), "/v1/e2e/host?rid=%s", e->rid);
    session_slot slots[16] = {0};
    while (!atomic_load(&e->stop)) {
        ws_client *ws = ws_dial(e->base, path, e->registration, &e->stop);
        int prior = atomic_exchange(&e->state, ws ? CONNECTED : FAILED);
        if (ws)
            CLI_LOG(e->options, MORPH_INFO, "relay_connected");
        else if (prior != FAILED)
            CLI_LOG(e->options, MORPH_WARN, "relay_connect_failed");
        while (ws && !atomic_load(&e->stop)) {
            size_t size;
            char *raw = ws_receive(ws, 1, &size);
            if (!raw) break;
            yyjson_doc *doc = yyjson_read(raw, size, 0);
            free(raw);
            V *h = yyjson_doc_get_root(doc);
            const char *sid = json_string(h, "sid");
            if (yyjson_equals_str(yyjson_obj_get(h, "t"), "accept") && sid && strlen(sid) == 32 &&
                strspn(sid, "0123456789abcdef") == 32) {
                for (size_t i = 0; i < 16; i++) {
                    session_slot *slot = slots + i;
                    if (slot->started) {
                        if (!atomic_load(&slot->done)) continue;
                        pthread_join(slot->thread, NULL);
                    }
                    slot->server = e;
                    strcpy(slot->sid, sid);
                    atomic_store(&slot->done, false);
                    slot->started = !pthread_create(&slot->thread, NULL, serve_session, slot);
                    break;
                }
            }
            yyjson_doc_free(doc);
        }
        bool replaced = ws_replaced(ws);
        ws_close(ws);
        atomic_store(&e->state, replaced ? REPLACED : FAILED);
        if (replaced) {
            CLI_LOG(e->options, MORPH_WARN, "relay_replaced");
            atomic_store(&e->stop, true);
            break;
        }
        for (int i = 0; i < 20 && !atomic_load(&e->stop); i++) usleep(100000);
    }
    for (size_t i = 0; i < 16; i++)
        if (slots[i].started) pthread_join(slots[i].thread, NULL);
    return NULL;
}

// Only the loopback HTTP thread changes the registration. Joining also waits
// for every session using the old code before changing either credential.
static void stop_registration(endpoint *e) {
    if (!e->started) return;
    atomic_store(&e->stop, true);
    pthread_join(e->thread, NULL);
    e->started = false;
}

static bool start_registration(endpoint *e) {
    atomic_store(&e->state, CONNECTING);
    atomic_store(&e->stop, false);
    e->started = !pthread_create(&e->thread, NULL, register_endpoint, e);
    if (!e->started) atomic_store(&e->state, FAILED);
    return e->started;
}

static bool set_code(endpoint *e, const char *fixed, bool rotate) {
    char code[44], rid[65];
    if (fixed) {
        if (strlen(fixed) != 43) return false;
        memcpy(code, fixed, sizeof code);
    } else if (!generate_code(code))
        return false;
    bool ok = routing_id(code, rid);
#ifdef MORPH_SQLITE
    if (ok && !fixed && e->state_dir) {
        char check[65];
        ok = store_pairing_code(e->state_dir, code, rid, rotate) && routing_id(code, check) &&
             !memcmp(check, rid, sizeof rid);
    }
#else
    (void)rotate;
#endif
    if (ok) {
        memcpy(e->code, code, sizeof code);
        memcpy(e->rid, rid, sizeof rid);
    }
    mbedtls_platform_zeroize(code, sizeof code);
    return ok;
}

endpoint *endpoint_start(cli_options *o, morph_runtime *rt) {
    endpoint *e = calloc(1, sizeof(*e));
    if (!e) return NULL;
    e->runtime = rt;
    e->options = o;
    e->registration = o->registration;
    e->base = o->relay_url;
#ifdef MORPH_SQLITE
    if (!o->db && !o->cfg.acp_config) e->state_dir = o->state_dir;
#endif
    const char *fixed = getenv("MISTER_MORPH_CONNECT_CODE");
    e->fixed = fixed != NULL;
    if (!e->registration || !*e->registration || strpbrk(e->registration, "\r\n") ||
        !valid_relay_url(e->base) || !set_code(e, fixed, false) || !start_registration(e)) {
        CLI_LOG(o, MORPH_ERR, "endpoint_start_failed",
                .error = "check relay URL, registration token and pairing code store");
        endpoint_stop(e);
        return NULL;
    }
    return e;
}

void endpoint_stop(endpoint *e) {
    if (!e) return;
    stop_registration(e);
    mbedtls_platform_zeroize(e->code, sizeof e->code);
    free(e);
}

static char *pairing_uri(const endpoint *e) {
    size_t n = strlen(e->base);
    while (n && e->base[n - 1] == '/') n--;
    char *uri = malloc(3 * n + 96);
    if (!uri) return NULL;
    char *p = stpcpy(uri, "morph://connect?r=");
    const char hex[] = "0123456789ABCDEF";
    for (size_t i = 0; i < n; i++) {
        unsigned char c = e->base[i];
        if ((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || strchr("-_.~", c))
            *p++ = c;
        else {
            *p++ = '%';
            *p++ = hex[c >> 4];
            *p++ = hex[c & 15];
        }
    }
    snprintf(p, 64, "&k=%s&e2e=1", e->code);
    return uri;
}

int pairing_api(endpoint *e, bool post, const char *resource, char **out) {
    bool status_only = eq(resource, "settings/console/relay-status");
    bool rotate = eq(resource, "settings/console/pairing/rotate");
    bool reconnect = eq(resource, "settings/console/pairing/reconnect") || eq(resource, "pairing/reconnect");
    if (!status_only && !rotate && !reconnect && !eq(resource, "settings/console/pairing-status")) return 404;
    if (post != (rotate || reconnect)) return 405;
    if (post) {
        if (!e || (rotate && e->fixed)) return 409;
        stop_registration(e);
        bool ok = !rotate || set_code(e, NULL, true);
        if (!start_registration(e) || !ok) return 500;
        CLI_LOG(e->options, MORPH_INFO, rotate ? "console_pairing_code_rotated" : "relay_reconnect");
    }
    int state = e ? atomic_load(&e->state) : 0;
    const char *names[] = {"connecting", "connected", "replaced", "error"};
    const char *relay = e ? names[state] : "disabled";
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d);
    yyjson_mut_doc_set_root(d, root);
    if (status_only) {
        yyjson_mut_obj_add_bool(d, root, "enabled", e != NULL);
        yyjson_mut_obj_add_str(d, root, "state", relay);
        if (e) yyjson_mut_obj_add_str(d, root, "endpoint_url", e->base);
        *out = yyjson_mut_write(d, 0, NULL);
        yyjson_mut_doc_free(d);
        return *out ? 200 : 500;
    }
    J *s = root;
    if (reconnect) {
        yyjson_mut_obj_add_bool(d, root, "ok", true);
        s = yyjson_mut_obj_add_obj(d, root, "pairing_status");
        yyjson_mut_obj_add_str(d, yyjson_mut_obj_add_obj(d, root, "relay_status"), "state", relay);
    }
    yyjson_mut_obj_add_bool(d, s, "enabled", e != NULL);
    yyjson_mut_obj_add_str(d, s, "state", state == CONNECTED ? "connected_relay" : relay);
    yyjson_mut_obj_add_bool(d, s, "lan_direct", false);
    yyjson_mut_obj_add_int(d, s, "lan_port", 0);
    yyjson_mut_obj_add_arr(d, s, "lan_hosts");
    yyjson_mut_obj_add_arr(d, s, "tailnet_hosts");
    yyjson_mut_obj_add_bool(d, s, "relay_enabled", e != NULL);
    yyjson_mut_obj_add_str(d, s, "relay_state", relay);
    yyjson_mut_obj_add_int(d, s, "active_sessions", e ? atomic_load(&e->sessions) : 0);
    char *uri = NULL;
    if (e) {
        yyjson_mut_obj_add_str(d, s, "relay_url", e->base);
        yyjson_mut_obj_add_str(d, s, "code_source",
                               e->fixed       ? "environment"
                               : e->state_dir ? "agent.db"
                                              : "memory");
        uri = pairing_uri(e);
        if (uri) yyjson_mut_obj_add_str(d, s, "pairing_uri", uri);
    }
    *out = yyjson_mut_write(d, 0, NULL);
    free(uri);
    yyjson_mut_doc_free(d);
    return *out ? 200 : 500;
}
