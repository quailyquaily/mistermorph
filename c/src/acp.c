#include "transport.h"
#include <sys/socket.h>
#include <sys/wait.h>

typedef struct acp_client {
    channel io;
    char *session, *cwd;
    bool grok;
    uint64_t id;
} client;

void acp_close(client *c) {
    if (!c) return;
    if (c->io.pid > 0) {
        shutdown(c->io.fd, SHUT_WR);
        for (int i = 0; i < 20; i++) {
            if (waitpid(c->io.pid, NULL, WNOHANG) == c->io.pid) {
                c->io.pid = 0;
                break;
            }
            usleep(5000);
        }
    }
    channel_stop(&c->io);
    free(c->session);
    free(c->cwd);
    free(c);
}

static bool send_rpc(client *c, limit l, J *msg) {
    char *line = yyjson_mut_val_write(msg, 0, NULL);
    bool ok = line && send_text(&c->io, l, line) && send_text(&c->io, l, "\n");
    free(line);
    return ok;
}

static bool request(client *c, limit l, const char *method, const char *text) {
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *msg = yyjson_mut_obj(d);
    yyjson_mut_obj_add_str(d, msg, "jsonrpc", "2.0");
    yyjson_mut_obj_add_str(d, msg, "method", method);
    if (!eq(method, "session/cancel")) yyjson_mut_obj_add_uint(d, msg, "id", ++c->id);
    J *params = yyjson_mut_obj_add_obj(d, msg, "params");
    if (eq(method, "initialize")) {
        yyjson_mut_obj_add_uint(d, params, "protocolVersion", 1);
        yyjson_mut_obj_add_obj(d, params, "clientCapabilities");
    } else if (eq(method, "session/new")) {
        yyjson_mut_obj_add_str(d, params, "cwd", text);
        yyjson_mut_obj_add_arr(d, params, "mcpServers");
    } else {
        yyjson_mut_obj_add_str(d, params, "sessionId", c->session);
        if (text) {
            J *block = yyjson_mut_arr_add_obj(d, yyjson_mut_obj_add_arr(d, params, "prompt"));
            yyjson_mut_obj_add_str(d, block, "type", "text");
            yyjson_mut_obj_add_str(d, block, "text", text);
        }
    }
    bool ok = send_rpc(c, l, msg);
    yyjson_mut_doc_free(d);
    return ok;
}

// No filesystem, terminal or automatic permission grants from the ACP client.
static bool reject(client *c, limit l, V *id, const char *method) {
    if (!yyjson_is_str(id) && !yyjson_is_int(id)) return false;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *msg = yyjson_mut_obj(d);
    yyjson_mut_obj_add_str(d, msg, "jsonrpc", "2.0");
    yyjson_mut_obj_add_val(d, msg, "id", yyjson_val_mut_copy(d, id));
    if (eq(method, "session/request_permission")) {
        J *result = yyjson_mut_obj_add_obj(d, msg, "result");
        yyjson_mut_obj_add_str(d, yyjson_mut_obj_add_obj(d, result, "outcome"), "outcome", "cancelled");
    } else {
        J *error = yyjson_mut_obj_add_obj(d, msg, "error");
        yyjson_mut_obj_add_int(d, error, "code", -32601);
        yyjson_mut_obj_add_str(d, error, "message", "Method not found");
    }
    bool ok = send_rpc(c, l, msg);
    yyjson_mut_doc_free(d);
    return ok;
}

static bool receive(client *c, limit l, char **output) {
    size_t length = 0;
    while (morph_remaining_ms(l.run)) {
        char *line = read_line(&c->io, l, NULL);
        if (!line) break;
        yyjson_doc *d = yyjson_read(line, strlen(line), 0);
        free(line);
        V *root = yyjson_doc_get_root(d), *id = yyjson_obj_get(root, "id");
        const char *method = json_string(root, "method");
        bool ok = yyjson_equals_str(yyjson_obj_get(root, "jsonrpc"), "2.0");
        if (ok && !method) {
            V *result = yyjson_obj_get(root, "result");
            ok = yyjson_is_obj(result) && yyjson_get_uint(id) == c->id;
            if (ok && c->id == 1)
                ok = yyjson_get_uint(yyjson_obj_get(result, "protocolVersion")) == 1;
            else if (ok && c->id == 2) {
                const char *sid = json_string(result, "sessionId");
                ok = sid && *sid && (c->session = strdup(sid));
            } else if (ok)
                ok = yyjson_equals_str(yyjson_obj_get(result, "stopReason"), "end_turn");
            yyjson_doc_free(d);
            return ok;
        }
        if (ok && id)
            ok = reject(c, l, id, method);
        else if (ok && output && eq(method, "session/update")) {
            V *params = yyjson_obj_get(root, "params"), *update = yyjson_obj_get(params, "update");
            if (yyjson_equals_str(yyjson_obj_get(params, "sessionId"), c->session) &&
                yyjson_equals_str(yyjson_obj_get(update, "sessionUpdate"), "agent_message_chunk")) {
                V *content = yyjson_obj_get(update, "content");
                const char *text = json_string(content, "text");
                if (text && yyjson_equals_str(yyjson_obj_get(content, "type"), "text")) {
                    ok = append_text(output, &length, text, strlen(text));
                    if (ok) preview_text(l.run, text, strlen(text));
                }
            }
        }
        yyjson_doc_free(d);
        if (!ok) break;
    }
    return false;
}

static bool initialize(client *c, limit l, const char *cwd) {
    return request(c, l, "initialize", NULL) && receive(c, l, NULL) && request(c, l, "session/new", cwd) &&
           receive(c, l, NULL);
}

char *acp_coder(morph_run *r, const char *backend, const char *task, int dir) {
    char *grok[] = {"grok", "agent", "stdio", NULL},
         *copilot[] = {"copilot", "--acp", "--disable-builtin-mcps", NULL};
    char path[64], *output = NULL;
    snprintf(path, sizeof path, "/proc/self/fd/%d", dir);
    char *cwd = realpath(path, NULL);
    limit l = {r, r->deadline};
    client *c = r->coder ? *r->coder : NULL;
    bool use_grok = eq(backend, "grok");
    if (!cwd) return NULL;
    if (c && (!eq(c->cwd, cwd) || c->grok != use_grok)) {
        acp_close(c);
        *r->coder = NULL;
        c = NULL;
    }
    if (!c) {
        c = calloc(1, sizeof *c);
        if (!c) {
            free(cwd);
            return NULL;
        }
        c->io.fd = -1;
        c->cwd = cwd;
        c->grok = use_grok;
        if (!channel_launch(&c->io, use_grok ? grok : copilot, NULL) || !initialize(c, l, cwd)) {
            acp_close(c);
            return NULL;
        }
    } else
        free(cwd);
    if (!request(c, l, "session/prompt", task) || !receive(c, l, &output)) {
        free(output);
        output = NULL;
        if (r->coder) *r->coder = NULL;
        acp_close(c);
    } else if (r->coder)
        *r->coder = c;
    else
        acp_close(c);
    return output;
}

bool acp_prompt(morph_run *r) {
    client *c = r->acp ? *r->acp : NULL;
    limit l = {r, r->deadline};
    char *output = NULL;
    bool ok = false;
    if (!c) {
        c = calloc(1, sizeof(*c));
        if (!c) return false;
        c->io.fd = -1;
        char *cwd = realpath(r->engine->cfg.directory ?: ".", NULL);
        bool started =
            cwd && channel_start(&c->io, yyjson_doc_get_root(r->engine->acp_config)) && initialize(c, l, cwd);
        free(cwd);
        if (!started) goto done;
    }
    if (!request(c, l, "session/prompt", str(yyjson_mut_arr_get_last(r->history), "text")) ||
        !receive(c, l, &output)) {
        if (!morph_remaining_ms(r)) request(c, (limit){NULL, now_ms() + 100}, "session/cancel", NULL);
        goto done;
    }
    message(r, "assistant", output ?: "");
    ok = true;
done:
    free(output);
    if (!ok || !r->acp) {
        acp_close(c);
        c = NULL;
    }
    if (r->acp) *r->acp = c;
    if (!ok) strcpy(r->error, "ACP session failed");
    return ok;
}
