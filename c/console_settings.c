#include "cli.h"
#include "src/transport.h"
#include <errno.h>

// Only expose fields understood by the C configuration reader. Never serialize
// the source document into a response (it can also contain arbitrary MCP env).
static const struct field {
    const char *path, *kind;
} fields[] = {{"llm.model", "text"},
              {"llm.provider", "text"},
              {"llm.inference_provider", "text"},
              {"llm.description", "text"},
              {"llm.abilities", "list"},
              {"llm.endpoint", "text"},
              {"llm.api_key", "secret"},
              {"llm.context_window_tokens", "number"},
              {"llm.request_timeout", "duration"},
              {"fallback.provider", "text"},
              {"fallback.model", "text"},
              {"fallback.endpoint", "text"},
              {"fallback.api_key", "secret"},
              {"timeout", "duration"},
              {"max_steps", "number"},
              {"console.user_name", "text"},
              {"auto_update.enabled", "bool"},
              {"auto_update.channel", "text"},
              {"console.listen", "listen"},
              {"console.base_path", "path"},
              {"console.session_ttl", "duration"},
              {"console.password", "secret"},
              {"console.password_hash", "secret"},
              {"console.pairing.enabled", "bool"},
              {"server.auth_token", "secret"},
              {"server.relay.enabled", "bool"},
              {"server.relay.url", "relay"},
              {"server.relay.token", "secret"},
              {"logging.level", "level"},
              {"logging.add_source", "bool"},
              {"logging.include_thoughts", "bool"},
              {"logging.include_tool_params", "bool"},
              {"logging.include_skill_contents", "bool"},
              {"logging.max_thought_chars", "number"},
              {"logging.max_json_bytes", "number"},
              {"logging.max_string_value_chars", "number"},
              {"logging.max_skill_content_chars", "number"},
              {"logging.format", "format"},
              {"logging.file.max_age", "duration"}};

static bool valid_field(const char *kind, V *v) {
    if (yyjson_is_null(v)) return true;
    if (eq(kind, "list")) {
        if (!yyjson_is_arr(v) || yyjson_arr_size(v) > 64) return false;
        size_t i, n;
        V *item;
        yyjson_arr_foreach(v, i, n,
                           item) if (!yyjson_is_str(item) || yyjson_get_len(item) > 128) return false;
        return true;
    }
    if (eq(kind, "number"))
        return yyjson_is_uint(v) && yyjson_get_uint(v) > 0 && yyjson_get_uint(v) <= 2147483647;
    if (eq(kind, "bool")) return yyjson_is_bool(v);
    const char *s = yyjson_get_str(v);
    if (!s || strlen(s) != yyjson_get_len(v) || strlen(s) > 8192 || strpbrk(s, "\r\n")) return false;
    if (eq(kind, "level") || eq(kind, "format")) return log_choice(kind, s) >= 0;
    if (!*s) return false;
    if (eq(kind, "duration")) return duration_ms(s) > 0;
    if (eq(kind, "relay")) return valid_relay_url(s);
    if (eq(kind, "path")) return *s == '/' && !strpbrk(s, "?# \\") && !strstr(s, "..");
    if (eq(kind, "listen")) {
        if (strncmp(s, "127.0.0.1:", 10) && strncmp(s, "localhost:", 10)) return false;
        char *end;
        long port = strtol(s + 10, &end, 10);
        return !*end && port > 0 && port <= 65535;
    }
    return true;
}

static void model_view(yyjson_mut_doc *d, J *dst, J *secret, J *source) {
    for (size_t i = 0; i < sizeof fields / sizeof *fields; i++) {
        const struct field f = fields[i];
        if (strncmp(f.path, "llm.", 4)) continue;
        const char *key = f.path + 4;
        J *v = get(source, key);
        if (eq(f.kind, "secret")) {
            J *entry = yyjson_mut_obj_add_obj(d, secret, key);
            yyjson_mut_obj_add_bool(d, entry, "configured", *str(source, key) != 0);
            yyjson_mut_obj_add_bool(d, entry, "editable", true);
        } else if (v && (!yyjson_mut_is_ctn(v) || (eq(f.kind, "list") && yyjson_mut_is_arr(v))))
            yyjson_mut_obj_add_val(d, dst, key, yyjson_mut_val_mut_copy(d, v));
    }
}

int console_settings(const cli_options *o, bool post, V *input, const char *resource, char **out) {
    char *dir = state_path(o, "");
    if (!dir) return 500;
    dir[strlen(dir) - 1] = 0;

    int revision = -1;
    yyjson_doc *src = NULL;
    if (o->config && eq(o->config, "-")) {
        free(dir);
        return 409;
    }
    if (o->config) src = read_config(o->config);
#ifdef MORPH_SQLITE
    else
        src = load_settings(dir, NULL, &revision);
#endif
    int status = 409;
    yyjson_mut_doc *d = src ? yyjson_doc_mut_copy(src, NULL) : yyjson_mut_doc_new(NULL);
    yyjson_doc_free(src);

    J *root = yyjson_mut_doc_get_root(d);
    if (!yyjson_mut_is_obj(root)) goto done;
    J *reply = yyjson_mut_obj(d), *items = yyjson_mut_obj_add_arr(d, reply, "items");
    V *v;
    J *profiles = get(get(root, "llm"), "profiles");
    bool scoped = eq(resource, "settings/console") || eq(resource, "settings/system") ||
                  eq(resource, "settings/agent") || eq(resource, "settings/auto-update");
    char rev[32] = "";
    if (revision >= 0) snprintf(rev, sizeof rev, "%d", revision);
    bool reveal = eq(resource, "secrets/reveal");
    if (reveal || eq(resource, "secrets/keys")) {
        bool available = o->config && !eq(o->config, "-");
        const char *target = json_string(input, "path");
        J *keys = yyjson_mut_obj_add_arr(d, reply, "keys"),
          *metadata = yyjson_mut_obj_add_obj(d, reply, "fields");
        yyjson_mut_obj_add_bool(d, reply, "available", available);
        status = 400;
        if (available)
            for (size_t j = 0; j < sizeof fields / sizeof *fields; j++) {
                const char *path = fields[j].path;
                if (!eq(fields[j].kind, "secret") || !strncmp(path, "console.", 8) ||
                    !strncmp(path, "server.", 7))
                    continue;
                J *value = NULL;
                change_value(d, root, path, NULL, false, &value);
                const char *key = yyjson_mut_get_str(value);
                if (reveal) {
                    if (!target || !eq(target, path)) continue;
                    if (!key || !*key) {
                        status = 404;
                        goto done;
                    }
                    if (strstr(key, "${")) {
                        status = 503;
                        goto done;
                    }
                    yyjson_mut_obj_add_str(d, reply, "value", key);
                    status = 200;
                    break;
                }
                if (!key || !*key) continue;
                J *entry = yyjson_mut_arr_add_obj(d, keys);
                bool reference = strstr(key, "${") != NULL;
                const char *kind = reference ? "env" : "file";
                yyjson_mut_obj_add_str(d, entry, "id", path);
                yyjson_mut_obj_add_str(d, entry, "kind", kind);
                yyjson_mut_obj_add_str(d, yyjson_mut_obj_add_obj(d, metadata, path), "kind", kind);
                yyjson_mut_arr_add_str(d, yyjson_mut_obj_add_arr(d, entry, "used_by"), path);
                if (reference)
                    yyjson_mut_obj_add_bool(d, entry, "unavailable", true);
                else
                    yyjson_mut_obj_add_str(d, entry, "reveal_path", path);
            }
        if (reveal && status != 200) goto done;
        *out = yyjson_mut_val_write(reply, 0, NULL);
        status = *out ? 200 : 500;
        goto done;
    }
    if (eq(resource, "llm/profiles")) {
        J *def = yyjson_mut_obj_add_obj(d, reply, "default");
        J *route = get(get(get(root, "llm"), "routes"), "main_loop");
        const char *name = o->profile ?: yyjson_mut_get_str(route) ?: str(route, "profile");
        yyjson_mut_obj_add_str(d, def, "name", *name ? name : "default");
        yyjson_mut_obj_add_str(d, def, "model", o->cfg.model.model ?: "");
        size_t idx, len;
        J *k, *p;
        yyjson_mut_obj_foreach(profiles, idx, len, k, p) {
            J *item = yyjson_mut_arr_add_obj(d, items);
            yyjson_mut_obj_add_str(d, item, "name", yyjson_mut_get_str(k));
            yyjson_mut_obj_add_str(d, item, "model", str(p, "model"));
            yyjson_mut_obj_add_str(d, item, "inference_provider", str(p, "inference_provider"));
        }
        *out = yyjson_mut_val_write(reply, 0, NULL);
        status = *out ? 200 : 500;
        goto done;
    }
    J *values = yyjson_mut_obj_add_obj(d, reply, "config_values"),
      *states = yyjson_mut_obj_add_obj(d, reply, "field_states");
    const char *requested = json_string(input, "config_revision");
    if (post && requested && *requested && !eq(requested, rev)) goto done;
    if (scoped) {
        yyjson_mut_obj_add_str(d, reply, "config_revision", rev);
        yyjson_mut_obj_add_str(d, reply, "config_path", o->config ?: "agent.db");
        if (eq(resource, "settings/auto-update")) {
            J *au = yyjson_mut_obj_add_obj(d, reply, "auto_update");
            yyjson_mut_obj_add_bool(d, au, "enabled",
                                    yyjson_mut_is_true(get(get(root, "auto_update"), "enabled")));
            yyjson_mut_obj_add_str(d, au, "channel", str(get(root, "auto_update"), "channel"));
        }
        if (eq(resource, "settings/console")) {
            status =
                endpoint_preferences(o, d, reply, post ? yyjson_obj_get(input, "endpoints") : NULL, revision);
            if (status != 200) goto done;
            if (post && yyjson_obj_get(input, "endpoints")) goto done;
        }
    }
    if (eq(resource, "settings/agent")) {
        J *llm = yyjson_mut_obj_add_obj(d, reply, "llm");
        J *secrets = yyjson_mut_obj_add_obj(d, reply, "secret_fields");
        model_view(d, llm, yyjson_mut_obj_add_obj(d, secrets, "llm"), get(root, "llm"));
        if (!get(llm, "model")) yyjson_mut_obj_add_str(d, llm, "model", o->cfg.model.model ?: "");
        if (!get(llm, "provider") && !get(llm, "inference_provider"))
            yyjson_mut_obj_add_str(d, llm, "provider", o->cfg.model.provider ?: "openai");
        J *views = yyjson_mut_obj_add_arr(d, llm, "profiles"),
          *keys = yyjson_mut_obj_add_obj(d, secrets, "llm_profiles");
        J *k, *p;
        size_t i, n;
        yyjson_mut_obj_foreach(profiles, i, n, k, p) {
            const char *name = yyjson_mut_get_str(k);
            J *row = yyjson_mut_arr_add_obj(d, views);
            yyjson_mut_obj_add_str(d, row, "name", name);
            model_view(d, row, yyjson_mut_obj_add_obj(d, keys, name), p);
        }
        yyjson_mut_obj_add_str(d, values, "workspace_dir", o->cfg.directory ?: "");
    }
    J *names = yyjson_mut_obj_add_arr(d, reply, "profiles"), *key, *record;
    size_t idx, len;
    yyjson_mut_obj_foreach(profiles, idx, len, key, record) {
        const char *name = yyjson_mut_get_str(key);
        if (*name && strlen(name) <= 80 &&
            !name[strspn(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-")])
            yyjson_mut_arr_add_str(d, names, name);
    }
    const char *profile =
        !post && strchr(resource, '?') ? strchr(resource, '?') + 9 : json_string(input, "profile");
    if (profile && *profile) {
        if (!get(profiles, profile) || strlen(profile) > 80 ||
            profile[strspn(profile, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-")])
            goto done;
    }
    status = 400;
    V *changes = yyjson_obj_get(input, scoped ? "config_changes" : "changes");
    if (post && (!yyjson_is_obj(changes) || !yyjson_obj_size(changes))) goto done;
    size_t applied = 0;
    for (size_t j = 0; j < sizeof fields / sizeof *fields; j++) {
        const struct field f = fields[j];
        if (eq(f.path, "console.password_hash") && (!post || !eq(resource, "settings/console"))) continue;
        if (scoped) {
            bool console = !strncmp(f.path, "console.", 8) || !strncmp(f.path, "server.", 7);
            bool system = !strncmp(f.path, "logging.", 8);
            bool update = !strncmp(f.path, "auto_update.", 12);
            if (console != eq(resource, "settings/console") || system != eq(resource, "settings/system") ||
                update != eq(resource, "settings/auto-update"))
                continue;
        }
        if (!scoped && eq(f.kind, "list")) continue;
        J *value = NULL;
        char path[192];
        if (profile && *profile) {
            if (strncmp(f.path, "llm.", 4)) continue;
            snprintf(path, sizeof path, "llm.profiles.%s.%s", profile, f.path + 4);
        } else
            snprintf(path, sizeof path, "%s", f.path);
        if (post) {
            v = yyjson_obj_get(changes, f.path);
            if (!v) continue;
            if (!valid_field(f.kind, v) ||
                !change_value(d, root, path, yyjson_val_mut_copy(d, v), yyjson_is_null(v), NULL))
                goto done;
            applied++;
        } else {
            J *row = yyjson_mut_arr_add_obj(d, items);
            yyjson_mut_obj_add_str(d, row, "path", f.path);
            yyjson_mut_obj_add_str(d, row, "kind", f.kind);
            change_value(d, root, path, NULL, false, &value);
            yyjson_mut_obj_add_bool(d, row, "configured", value != NULL);
            if (scoped) {
                J *state = yyjson_mut_obj_add_obj(d, states, f.path);
                yyjson_mut_obj_add_bool(d, state, "configured", value != NULL);
                yyjson_mut_obj_add_bool(d, state, "explicit", value != NULL);
                yyjson_mut_obj_add_bool(d, state, "sensitive", eq(f.kind, "secret"));
                yyjson_mut_obj_add_bool(d, state, "editable", true);
                yyjson_mut_obj_add_str(d, state, "source", value ? "file" : "default");
                yyjson_mut_obj_add_str(d, state, "apply_mode", "process_restart");
                if (value && !eq(f.kind, "secret") && !yyjson_mut_is_ctn(value))
                    yyjson_mut_obj_add_val(d, values, f.path, yyjson_mut_val_mut_copy(d, value));
            }
            if (value && !eq(f.kind, "secret") && !yyjson_mut_is_ctn(value))
                yyjson_mut_obj_add_val(d, row, "value", yyjson_mut_val_mut_copy(d, value));
        }
    }
    if (post) {
        if (applied != yyjson_obj_size(changes) || !validate_name(d, root)) goto done;
        J *relay = get(get(root, "server"), "relay");
        if (yyjson_mut_is_true(get(relay, "enabled")) && !*str(relay, "url")) goto done;
        if (yyjson_obj_get(changes, "console.password_hash")) {
            char *devices = state_path(o, "console/devices.json");
            bool revoked = devices && (!unlink(devices) || errno == ENOENT);
            free(devices);
            if (!revoked) {
                status = 500;
                goto done;
            }
        }
        bool ok = false;
        if (o->config) {
            const char *ext = strrchr(o->config, '.');
            char *text = encode_config(root, ext && eq(ext, ".json"));
            ok = text && write_atomic(o->config, text, 0600);
            free(text);
        }
#ifdef MORPH_SQLITE
        else
            ok = patch_settings(dir, profile, changes, "console", revision);
#endif
        if (!ok) {
            status = errno == EAGAIN ? 409 : 500;
            goto done;
        }
        yyjson_mut_obj_add_bool(d, reply, "restart_required", true);
    }
    *out = yyjson_mut_val_write(reply, 0, NULL);
    status = *out ? 200 : 500;
done:
    yyjson_mut_doc_free(d);
    free(dir);
    return status;
}

static int repair_secret(const cli_options *o, bool reset, V *input, char **out) {
    const char *path = json_string(input, "field_path"), *value = json_string(input, "value");
    if (!path || (!eq(path, "llm.api_key") && !eq(path, "fallback.api_key")) ||
        (!reset && (!value || !*value)))
        return 400;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *req = yyjson_mut_obj(d), *changes = yyjson_mut_obj_add_obj(d, req, "changes");
    if (reset)
        yyjson_mut_obj_add_null(d, changes, path);
    else
        yyjson_mut_obj_add_str(d, changes, path, value);
    yyjson_doc *doc = yyjson_mut_val_imut_copy(req, NULL);
    int status = console_settings(o, true, yyjson_doc_get_root(doc), "settings/config", out);
    yyjson_doc_free(doc);
    yyjson_mut_doc_free(d);
    return status;
}

int console_preferences(cli_options *o, const char *method, const char *resource, const char *body,
                        char **out, bool *changed) {
    if (eq(method, "GET") || eq(method, "HEAD")) return console_settings(o, false, NULL, resource, out);
    bool repair = eq(resource, "setup/secret");
    if (!eq(method, "PUT") && !(repair && eq(method, "DELETE"))) return 405;
    yyjson_doc *doc = yyjson_read(body, strlen(body), 0);
    if (repair) {
        int status = repair_secret(o, eq(method, "DELETE"), yyjson_doc_get_root(doc), out);
        yyjson_doc_free(doc);
        return status;
    }
    V *input = yyjson_doc_get_root(doc);
    int status = 400;
    yyjson_mut_doc *patch = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(patch);
    yyjson_mut_doc_set_root(patch, root);
    V *changes = yyjson_obj_get(input, "config_changes"), *reset = yyjson_obj_get(input, "reset");
    V *update = yyjson_obj_get(input, "auto_update"), *eps = yyjson_obj_get(input, "endpoints");
    V *llm = yyjson_obj_get(input, "llm"), *tools = yyjson_obj_get(input, "tools");
    V *revision = yyjson_obj_get(input, "config_revision");
    V *password = yyjson_obj_get(input, "new_password"), *clear = yyjson_obj_get(input, "clear_password");
    char hash[64] = {0};
    if (!yyjson_is_obj(input) ||
        yyjson_obj_size(input) != (size_t)(!!changes + !!reset + !!update + !!eps + !!revision + !!password +
                                           !!clear + !!llm + !!tools) ||
        (revision && !yyjson_is_str(revision)))
        goto done;
    if ((llm || tools) &&
        (!eq(resource, "settings/agent") || !yyjson_is_obj(llm) ||
         (tools && !yyjson_is_null(tools) && (!yyjson_is_obj(tools) || yyjson_obj_size(tools)))))
        goto done;
    if ((password || clear) && (!eq(resource, "settings/console") || eps || changes || reset || update ||
                                (clear && (!yyjson_is_true(clear) || password))))
        goto done;
    if (eps) {
        if (!eq(resource, "settings/console") || changes || reset || update) goto done;
        status = console_settings(o, true, input, resource, out);
    } else {
        if ((changes && !yyjson_is_obj(changes)) || (reset && !yyjson_is_arr(reset))) goto done;
        J *fields = changes ? yyjson_val_mut_copy(patch, changes) : yyjson_mut_obj(patch);
        size_t i, n;
        V *k, *v;
        if (llm) {
            yyjson_obj_foreach(llm, i, n, k, v) {
                const char *key = yyjson_get_str(k);
                if (!*key || strlen(key) > 64 || strlen(key) != yyjson_get_len(k) || strchr(key, '.'))
                    goto done;
                if (eq(key, "fallback_profiles") && yyjson_is_arr(v) && !yyjson_arr_size(v)) continue;
                if (yyjson_equals_str(v, "") &&
                    (!strncmp(key, "bedrock_", 8) || !strncmp(key, "cloudflare_", 11)))
                    continue;
                char path[72];
                snprintf(path, sizeof path, "llm.%s", key);
                if (get(fields, path)) goto done;
                J *value = yyjson_equals_str(v, "") ? yyjson_mut_null(patch) : yyjson_val_mut_copy(patch, v);
                yyjson_mut_obj_add(fields, yyjson_mut_strcpy(patch, path), value);
            }
            if (get(fields, "llm.inference_provider") && !get(fields, "llm.provider"))
                yyjson_mut_obj_add_null(patch, fields, "llm.provider");
        }
        if (update) {
            if (!eq(resource, "settings/auto-update") || changes || !yyjson_is_obj(update)) goto done;
            yyjson_obj_foreach(update, i, n, k, v) {
                const char *name = yyjson_get_str(k);
                if (eq(name, "enabled") && yyjson_is_bool(v))
                    yyjson_mut_obj_add_bool(patch, fields, "auto_update.enabled", yyjson_get_bool(v));
                else if (eq(name, "channel") && yyjson_is_str(v) &&
                         (eq(yyjson_get_str(v), "community") || eq(yyjson_get_str(v), "pro")))
                    yyjson_mut_obj_add_str(patch, fields, "auto_update.channel", yyjson_get_str(v));
                else
                    goto done;
            }
        }
        yyjson_arr_foreach(reset, i, n, v) {
            const char *name = yyjson_get_str(v);
            if (!name || strlen(name) != yyjson_get_len(v) || get(fields, name)) goto done;
            yyjson_mut_obj_add_null(patch, fields, name);
        }
        if (get(fields, "console.password_hash") || get(fields, "console.password")) goto done;
        if (password || clear) {
            if (getenv("MISTER_MORPH_CONSOLE_PASSWORD") || getenv("MISTER_MORPH_CONSOLE_PASSWORD_HASH")) {
                status = 409;
                goto done;
            }
            if (password) {
                const char *value = yyjson_get_str(password);
                if (!value || !*value || strlen(value) != yyjson_get_len(password) || strlen(value) > 72)
                    goto done;
                if (!console_hash_password(value, hash)) {
                    status = 500;
                    goto done;
                }
                yyjson_mut_obj_add_str(patch, fields, "console.password_hash", hash);
            } else
                yyjson_mut_obj_add_null(patch, fields, "console.password_hash");
            yyjson_mut_obj_add_null(patch, fields, "console.password");
        }
        if (revision)
            yyjson_mut_obj_add_val(patch, root, "config_revision", yyjson_val_mut_copy(patch, revision));
        yyjson_mut_obj_add_val(patch, root, "config_changes", fields);
        yyjson_doc *payload = yyjson_mut_doc_imut_copy(patch, NULL);
        if (payload) status = console_settings(o, true, yyjson_doc_get_root(payload), resource, out);
        yyjson_doc_free(payload);
    }
    if (status == 200) {
        if (password || clear) {
            *changed = true;
            o->password = NULL;
            memcpy(o->updated_hash, hash, sizeof hash);
            o->password_hash = password ? o->updated_hash : NULL;
        }
        free(*out);
        *out = NULL;
        status = console_settings(o, false, NULL, resource, out);
    }
done:
    yyjson_mut_doc_free(patch);
    yyjson_doc_free(doc);
    return status;
}

// The development CLI has no release version to compare. Report the channel
// manifest and a matching client asset, without downloading an executable.
int console_update_check(char *resource, char **out) {
    const char *channel = update_channel, *os = NULL, *arch = NULL;
    char *q = strchr(resource, '?');
    if (q) q++;
    while (q) {
        char *arg = strsep(&q, "&"), *key = strsep(&arg, "=");
        if (!arg || !decode_component(arg)) return 400;
        if (eq(key, "channel") && *arg) channel = arg;
        if (eq(key, "download_os")) os = arg;
        if (eq(key, "download_arch")) arch = arg;
    }
    if (!eq(channel, "community") && !eq(channel, "pro")) return 400;
    char url[256];
    snprintf(url, sizeof url, "%s/%s/latest/update.json", update_base, channel);
    char *raw = download_text(url, 4000, 1048576);
    yyjson_doc *doc = raw ? yyjson_read(raw, strlen(raw), 0) : NULL;
    free(raw);
    V *manifest = yyjson_doc_get_root(doc), *platforms = yyjson_obj_get(manifest, "platforms");
    const char *latest = json_string(manifest, "version");
    if (!latest || !*latest || !yyjson_is_obj(platforms)) {
        yyjson_doc_free(doc);
        *out = strdup("{\"error\":\"Cannot read release manifest\"}");
        return 502;
    }
    bool switched = !eq(channel, update_channel);
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *r = yyjson_mut_obj(d);
    yyjson_mut_obj_add_str(d, r, "status", switched ? "update_available" : "current_version_unknown");
    yyjson_mut_obj_add_str(d, r, "current_version", "dev");
    yyjson_mut_obj_add_str(d, r, "latest_version", latest);
    yyjson_mut_obj_add_str(d, r, "channel", channel);
    yyjson_mut_obj_add_str(d, r, "current_channel", update_channel);
    yyjson_mut_obj_add_bool(d, r, "channel_switch", switched);
    yyjson_mut_obj_add_str(d, r, "platform", update_platform);
    yyjson_mut_obj_add_bool(d, r, "mandatory", yyjson_is_true(yyjson_obj_get(manifest, "mandatory")));
    yyjson_mut_obj_add_bool(d, r, "update_available", switched);
    yyjson_mut_obj_add_bool(d, r, "downloaded", false);
    yyjson_mut_obj_add_str(d, r, "release_date", json_string(manifest, "release_date") ?: "");
    yyjson_mut_obj_add_str(d, r, "release_notes", json_string(manifest, "release_notes") ?: "");
    if (os) {
        char target[128];
        int n = snprintf(target, sizeof target, "%s-%s", eq(os, "darwin") ? "macos" : os, arch ?: "");
        V *asset = n > 0 && (size_t)n < sizeof target ? yyjson_obj_get(platforms, target) : NULL;
        const char *link = json_string(asset, "url");
        J *download = yyjson_mut_obj_add_obj(d, r, "download");
        yyjson_mut_obj_add_str(d, download, "os", os);
        yyjson_mut_obj_add_str(d, download, "arch", arch ?: "");
        if (link && web_endpoint(link, false)) {
            yyjson_mut_obj_add_str(d, download, "status", "available");
            yyjson_mut_obj_add_str(d, download, "url", link);
            yyjson_mut_obj_add_str(d, download, "platform", target);
            yyjson_mut_obj_add_str(d, download, "checksum", json_string(asset, "checksum") ?: "");
            yyjson_mut_obj_add_uint(d, download, "size", yyjson_get_uint(yyjson_obj_get(asset, "size")));
        } else {
            yyjson_mut_obj_add_str(d, download, "status", "unavailable");
            yyjson_mut_obj_add_str(d, download, "reason", "not_published");
        }
    }
    *out = yyjson_mut_val_write(r, 0, NULL);
    yyjson_mut_doc_free(d);
    yyjson_doc_free(doc);
    return *out ? 200 : 500;
}
