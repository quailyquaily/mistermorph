#include "cli.h"
#include "src/internal.h"
#include <arpa/inet.h>
#include <errno.h>
#include <signal.h>
#include <strings.h>
#include <limits.h>
#include <sys/stat.h>

static volatile sig_atomic_t stopping;
static void stop(int sig) {
    (void)sig;
    stopping = 1;
}

int topic_change_route(morph_runtime *rt, const char *method, char *resource, const char *body, char **out) {
    if (strncmp(resource, "topics/", 7)) return 405;
    char *id = resource + 7, *action = strchr(id, '/');
    if (!action && eq(method, "DELETE")) return morph_change_topic(rt, id, NULL, out);
    if (!action || !eq(method, "PUT") || !eq(action, "/title")) return 405;
    *action = 0;
    yyjson_doc *doc = yyjson_read(body, strlen(body), 0);
    const char *title = json_string(yyjson_doc_get_root(doc), "title");
    int status = title ? morph_change_topic(rt, id, title, out) : 400;
    yyjson_doc_free(doc);
    return status;
}

int runtime_route(morph_runtime *rt, bool post, char *resource, const char *body, char **out) {
    char *query = strchr(resource, '?');
    if (query) *query++ = 0;

    if (post && eq(resource, "shutdown")) {
        *out = strdup("{\"status\":\"stopping\"}");
        stopping = 1;
        return 200;
    }
    if (!post && eq(resource, "endpoints")) {
        *out = strdup("{\"items\":[{\"endpoint_ref\":\"default\",\"name\":\"Morph\",\"connected\":true,"
                      "\"mode\":\"console\",\"can_submit\":true,\"submit_endpoint_ref\":\"default\"}]}");
        return 200;
    }
    char *id = strchr(resource, '/');
    if (id) *id++ = 0;
    char *action = id ? strchr(id, '/') : NULL;
    if (action) *action++ = 0;
    bool topics = eq(resource, "topics");
    if (topics && action && eq(action, "title")) return 405;
    if (!post && !id && (topics || eq(resource, "tasks"))) {
        size_t limit = topics ? 100 : 20;
        const char *filter = NULL, *cursor = NULL, *status = NULL;
        while (query) {
            char *arg = strsep(&query, "&");
            if (!strncmp(arg, "topic_id=", 9)) filter = arg + 9;
            if (!strncmp(arg, "cursor=", 7)) cursor = arg + 7;
            if (!strncmp(arg, "status=", 7)) status = arg + 7;
            if (!strncmp(arg, "limit=", 6)) limit = strtoul(arg + 6, NULL, 10);
        }
        if (!limit || limit > 200) return 400;
        *out = morph_page_json(rt, topics, filter, status, limit, cursor);
    } else if (!post && !action && topics && id)
        *out = morph_topic_json(rt, id);
    else if (!post && !id && eq(resource, "workspace"))
        *out = morph_settings_json(rt, true);
    else if (!post && id && !action && eq(resource, "settings") && eq(id, "agent"))
        *out = morph_settings_json(rt, false);
    else if (post && id && action && eq(action, "stop") && (topics || eq(resource, "tasks"))) {
        bool found = topics ? morph_topic_stop(rt, id) : morph_task_stop(rt, id);
        *out = strdup(found ? "{\"status\":\"stopping\",\"found\":true}"
                            : "{\"status\":\"not_found\",\"found\":false}");
    } else if (eq(resource, "tasks")) {
        if (post && !id) {
            yyjson_doc *doc = yyjson_read(body, strlen(body), 0);
            V *root = yyjson_doc_get_root(doc);
            const char *text = json_string(root, "task"), *topic = json_string(root, "topic_id");
            const char *timeout = json_string(root, "timeout");
            int ms = duration_ms(timeout);
            bool valid =
                text && *text && (timeout ? ms > 0 : ms == 0) &&
                !yyjson_get_bool(yyjson_obj_get(root, "incognito")) &&
                !yyjson_obj_get(root, "workspace_dir") && !yyjson_obj_get(root, "file_references") &&
                !yyjson_obj_get(root, "steer_target_child_id") && !yyjson_obj_get(root, "coder") &&
                (timeout || !yyjson_obj_get(root, "timeout")) &&
                (topic ? (*topic && strlen(topic) <= 128 &&
                          !topic[strspn(topic,
                                        "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-")])
                       : !yyjson_obj_get(root, "topic_id"));
            char *key = valid ? morph_submit(rt, topic, text, ms) : NULL;
            yyjson_doc_free(doc);
            if (!key) return valid ? 503 : 400;
            *out = morph_task_json(rt, key, false);
            free(key);
        } else if (post && id && action && eq(action, "replace")) {
            yyjson_doc *d = yyjson_read(body, strlen(body), 0);
            V *v = yyjson_doc_get_root(d);
            const char *topic = json_string(v, "topic_id"), *text = json_string(v, "task"),
                       *timeout = json_string(v, "timeout");
            int ms = duration_ms(timeout);
            bool valid = topic && *topic && text && text[strspn(text, " \r\n\t")] &&
                         (!yyjson_obj_get(v, "timeout") || ms > 0);
            if (valid) *out = morph_replace(rt, topic, id, text, ms);
            yyjson_doc_free(d);
            if (!*out) return valid ? 409 : 400;
        } else if (post && id && action && eq(action, "steer")) {
            yyjson_doc *doc = yyjson_read(body, strlen(body), 0);
            const char *text = json_string(yyjson_doc_get_root(doc), "task");
            bool valid = text && *text;
            bool accepted = valid && morph_task_steer(rt, id, text);
            yyjson_doc_free(doc);
            if (!accepted) return valid ? 409 : 400;
            *out = strdup("{\"status\":\"accepted\"}");
        } else if (id && !action && !post)
            *out = morph_task_json(rt, id, false);
    } else if (eq(resource, "approvals")) {
        if (!post && !action)
            *out = morph_approvals_json(rt, id);
        else if (post && id && action && (eq(action, "approve") || eq(action, "deny")))
            *out = morph_decide(rt, id, eq(action, "approve"));
    }
    return *out ? 200 : 404;
}

// A loopback proxy can publish the Console on a different port from our socket.
// Check the browser's authority directly, never trust forwarded headers.
static bool loopback_authority(const char *host) {
    if (!host) return false;
    const char *end;
    if (!strncasecmp(host, "localhost", 9) || !strncmp(host, "127.0.0.1", 9))
        end = host + 9;
    else if (!strncmp(host, "[::1]", 5))
        end = host + 5;
    else
        return false;
    if (!*end) return true;
    if (*end++ != ':' || !*end) return false;
    unsigned port = 0;
    for (; *end; end++) {
        if (*end < '0' || *end > '9') return false;
        port = port * 10 + (*end - '0');
        if (port > 65535) return false;
    }
    return port != 0;
}

// One bounded request per loopback connection. Never accept chunked or
// ambiguous framing. Workers continue while the listener handles a request.
static int handle(morph_runtime *rt, endpoint *host, cli_options *o, int fd, const char *token, char **out,
                  bool *head) {
    char buf[8193];
    size_t used = 0;
    long end = now_ms() + 5000;
    char *body = NULL;
    while (!body && used < sizeof(buf) - 1 && now_ms() < end) {
        ssize_t n = recv(fd, buf + used, sizeof(buf) - 1 - used, 0);
        if (n <= 0 || memchr(buf + used, 0, n)) return 400;
        used += n;
        buf[used] = 0;
        body = strstr(buf, "\r\n\r\n");
    }
    if (!body) return 400;
    *body = 0;
    body += 4;
    char *save = NULL, *line = strtok_r(buf, "\r\n", &save);
    char method[8], path[1024], version[16], extra;
    if (!line || sscanf(line, "%7s %1023s %15s %c", method, path, version, &extra) != 3 ||
        (strcmp(version, "HTTP/1.1") && strcmp(version, "HTTP/1.0")))
        return 400;
    *head = eq(method, "HEAD");
    bool post = eq(method, "POST");
    bool change = eq(method, "PUT") || eq(method, "DELETE");
    if (!change && !post && !*head && !eq(method, "GET")) return 405;
    if (!change && !post && (eq(path, "/health") || eq(path, "/runtime/health"))) {
        *out = strdup("{\"status\":\"ok\",\"mode\":\"morph-c\",\"submit_enabled\":true}");
        return 200;
    }
    bool local = !strncmp(path, "/runtime/", 9);
    char *resource = path;
    if (!local && o->base_path && *o->base_path) {
        size_t n = strlen(o->base_path);
        while (n && o->base_path[n - 1] == '/') n--;
        if (strncmp(path, o->base_path, n) || (path[n] && path[n] != '/')) return 404;
        resource += n;
    }
    if (*resource == '/') resource++;
    if (!local && (strncmp(resource, "api/", 4) || !strncmp(resource, "api/pwa/", 8)))
        return post || change ? 404 : console_asset(fd, o, resource, *head);
    const char *bearer = NULL, *ws_key = NULL, *authority = NULL, *origin = NULL;
    bool ws = false, version13 = false;
    bool seen = false;
    size_t len = 0;
    while ((line = strtok_r(NULL, "\r\n", &save))) {
        char *value = strchr(line, ':');
        if (!value) return 400;
        *value++ = 0;
        value += strspn(value, " \t");
        if (!strcasecmp(line, "Host")) {
            if (authority) return 400;
            authority = value;
        } else if (!strcasecmp(line, "Origin")) {
            if (origin) return 400;
            origin = value;
        } else if (!strcasecmp(line, "Authorization")) {
            if (bearer || strncmp(value, "Bearer ", 7)) return 401;
            bearer = value + 7;
        } else if (!strcasecmp(line, "Sec-WebSocket-Key"))
            ws_key = value;
        else if (!strcasecmp(line, "Upgrade"))
            ws = !strcasecmp(value, "websocket");
        else if (!strcasecmp(line, "Sec-WebSocket-Version"))
            version13 = eq(value, "13");
        else if (!strcasecmp(line, "Transfer-Encoding"))
            return 400;
        else if (!strcasecmp(line, "Content-Length")) {
            if (seen || !*value || value[strspn(value, "0123456789")]) return 400;
            seen = true;
            len = strtoul(value, NULL, 10);
            if (len > 1024 * 1024) return 413;
        }
    }
    // A passwordless browser session is only for the loopback Console.
    if (!local && !o->password && !o->password_hash) {
        if (!loopback_authority(authority)) {
            *out = strdup("{\"error\":\"Passwordless Console requires a loopback Host (localhost, 127.0.0.1 "
                          "or [::1]).\"}");
            CLI_LOG(o, MORPH_WARN, "console_host_rejected");
            return 403;
        }
        if (origin) {
            const char *source = !strncasecmp(origin, "http://", 7)    ? origin + 7
                                 : !strncasecmp(origin, "https://", 8) ? origin + 8
                                                                       : NULL;
            if (!source || strcasecmp(source, authority)) {
                *out = strdup("{\"error\":\"Console Origin does not match Host. Preserve the browser Host "
                              "when forwarding.\"}");
                CLI_LOG(o, MORPH_WARN, "console_origin_rejected");
                return 403;
            }
        }
    }
    if (local && (!bearer || strcmp(bearer, token))) return 401;
    size_t have = used - (size_t)(body - buf);
    if (have > len) return 400;
    if (!change && ws && !local && !post && !*head && version13 && !len)
        return console_upgrade(fd, resource + 4, ws_key);
    char *data = malloc(len + 1);
    if (!data) return 503;
    memcpy(data, body, have);
    while (have < len && now_ms() < end) {
        ssize_t n = recv(fd, data + have, len - have, 0);
        if (n <= 0) break;
        have += n;
    }
    data[have] = 0;
    int status = have == len && !memchr(data, 0, len)
                     ? (local ? (change ? topic_change_route(rt, method, path + 9, data, out)
                                        : runtime_route(rt, post, path + 9, data, out))
                              : console_api(rt, host, o, token, bearer, method, resource + 4, data, out))
                     : 400;
    free(data);
    return status;
}

static char *publish(const cli_options *o, const char *token, struct stat *identity) {
    char *path = state_path(o, "console/runtime.json");
    if (!path) return NULL;
    char url[64];
    snprintf(url, sizeof(url), "http://127.0.0.1:%d/runtime", o->port);
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d);
    yyjson_mut_obj_add_str(d, root, "url", url);
    yyjson_mut_obj_add_str(d, root, "token", token);
    char *text = yyjson_mut_val_write(root, 0, NULL);
    yyjson_mut_doc_free(d);
    char *tmp;
    bool ok = false;
    if (text && asprintf(&tmp, "%s.%ld", path, (long)getpid()) >= 0) {
        if (write_atomic(tmp, text, 0600)) {
            ok = !lstat(tmp, identity) && !link(tmp, path);
            unlink(tmp);
        }
        free(tmp);
    }
    free(text);
    if (!ok) {
        free(path);
        return NULL;
    }
    return path;
}
int serve(morph_runtime *rt, cli_options *o, const char *token) {
    int port = o->port;
    char generated[65];
    if (!token || !*token) {
        if (!console_secret(generated)) {
            CLI_LOG(o, MORPH_ERR, "token_generation_failed");
            return 1;
        }
        token = generated;
    }
    if (port <= 0 || port > 65535 || (o->base_path && *o->base_path && *o->base_path != '/')) {
        CLI_LOG(o, MORPH_ERR, "config_error", .error = "invalid console port or base path");
        return 2;
    }
    int sock = socket(AF_INET, SOCK_STREAM | SOCK_CLOEXEC, 0);
    if (sock < 0) return 1;
    struct sockaddr_in addr = {
        .sin_family = AF_INET, .sin_port = htons(port), .sin_addr.s_addr = htonl(INADDR_LOOPBACK)};
    int one = 1;
    setsockopt(sock, SOL_SOCKET, SO_REUSEADDR, &one, sizeof(one));
    if (bind(sock, (void *)&addr, sizeof(addr)) || listen(sock, 32)) {
        CLI_LOG(o, MORPH_ERR, "listen_failed", .error = strerror(errno));
        close(sock);
        return 1;
    }
    struct sigaction action = {.sa_handler = stop};
    sigaction(SIGINT, &action, NULL);
    sigaction(SIGTERM, &action, NULL);
    char address[64];
    snprintf(address, sizeof address, "http://127.0.0.1:%d/runtime", port);
    CLI_LOG(o, MORPH_INFO, "console_listening", .listen = address);
    endpoint *host = o->relay_url ? endpoint_start(o, rt) : NULL;
    if (o->relay_url && !host) {
        close(sock);
        return 1;
    }
    struct stat identity, current;
    char *path = publish(o, token, &identity);
    if (!path) CLI_LOG(o, MORPH_WARN, "console_discovery_unavailable");
    if (o->profile_startup) CLI_LOG(o, MORPH_INFO, "console_startup", .duration_ms = now_ms() - o->started);
    while (!stopping) {
        struct pollfd p = {sock, POLLIN, 0};
        if (poll(&p, 1, console_tick(rt)) <= 0) continue;
        int fd = accept4(sock, NULL, NULL, SOCK_CLOEXEC);
        if (fd < 0) {
            if (errno == EINTR) continue;
            break;
        }
        struct timeval timeout = {.tv_sec = 3};
        setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &timeout, sizeof(timeout));
        setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &timeout, sizeof(timeout));
        char *out = NULL;
        bool head = false;
        int status = handle(rt, host, o, fd, token, &out, &head);
        if (!status) {
            close(fd);
            continue;
        }
        const char *body = status == 204 ? "" : out ?: "{\"error\":\"request rejected\"}";
        char *reply;
        int n = asprintf(&reply,
                         "HTTP/1.1 %d %s\r\nContent-Type: application/json\r\nCache-Control: no-store\r\n"
                         "Content-Length: %zu\r\nConnection: close\r\n\r\n%s",
                         status,
                         status == 200   ? "OK"
                         : status == 204 ? "No Content"
                                         : "Error",
                         strlen(body), head ? "" : body);
        if (n >= 0) {
            send_all(fd, reply, n);
            free(reply);
        }
        free(out);
        close(fd);
    }
    close(sock);
    console_tick(NULL);
    endpoint_stop(host);
    if (path && !lstat(path, &current) && current.st_dev == identity.st_dev &&
        current.st_ino == identity.st_ino)
        unlink(path);
    free(path);
    return 0;
}
