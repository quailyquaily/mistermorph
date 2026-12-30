#include "cli.h"
#include "src/internal.h"
#include <errno.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <ctype.h>
#include <chacha/subscription.h>

bool validate_name(yyjson_mut_doc *doc, J *root) {
    J *console = get(root, "console"), *v = get(console, "user_name");
    if (!v) return true;
    const char *s = yyjson_mut_get_str(v);
    if (!s) return false;
    char *name = strdup(s);
    bool valid = name && trim_task(name);
    unsigned chars = 0;
    for (const unsigned char *p = (const unsigned char *)name; valid && *p; p++) {
        if (*p < 32 || *p == 127 || (*p == 0xc2 && p[1] < 0xa0) ||
            (*p == 0xe2 && p[1] == 0x80 && (p[2] == 0xa8 || p[2] == 0xa9)))
            valid = false;
        if ((*p & 0xc0) != 0x80) chars++;
    }
    if (valid && chars <= 80)
        valid = yyjson_mut_obj_put(console, yyjson_mut_str(doc, "user_name"), yyjson_mut_strcpy(doc, name));
    else
        valid = false;
    free(name);
    return valid;
}

static yyjson_doc *edit_document(J *root) {
    const char *editor = getenv("EDITOR");
    if (!editor || !*editor) editor = "vi";
    char tmp[] = "/tmp/morph-edit-XXXXXX";
    int fd = mkstemp(tmp);
    if (fd < 0) return NULL;
    close(fd);
    char *text = encode_config(root, false);
    yyjson_doc *result = NULL;
    if (write_atomic(tmp, text, 0600)) {
        pid_t child = fork();
        if (!child) {
            execlp(editor, editor, tmp, (char *)NULL);
            _exit(127);
        }
        int code;
        if (child > 0 && waitpid(child, &code, 0) == child && !code) result = read_config(tmp);
    }
    free(text);
    unlink(tmp);
    return result;
}

static int config_command(cli_options *o) {
    const char *op = o->command + 7, *arg = o->args[0], *path = o->config;
    int n = eq(op, "where") || eq(op, "edit") ? 0 : eq(op, "set") && !o->unset ? 2 : 1;
    if (o->nargs != n) {
        fprintf(stderr, "config %s expects %d argument(s)\n", op, n);
        return 1;
    }
    if (eq(op, "where")) {
        char *db = path ? NULL : state_path(o, "agent.db#config.yaml");
        if (!db && !path) return 1;
        printf("%s (%s)\n", path ?: db, path ? "file" : "agent_db");
        free(db);
        return 0;
    }
    bool write = !eq(op, "get") && !eq(op, "export");
    yyjson_doc *original = NULL;
    char *dbpath = NULL;
    if (!path) {
        dbpath = state_path(o, "");
        if (!dbpath) return 1;
        dbpath[strlen(dbpath) - 1] = 0;
    }
    bool missing = false;
    if (eq(op, "import"))
        original = read_config(arg);
    else if (path) {
        missing = access(path, F_OK) && errno == ENOENT;
        if (!missing) original = read_config(path);
    }
#ifdef MORPH_SQLITE
    else
        original = load_settings(dbpath, &missing, NULL);
#endif
    yyjson_mut_doc *d = original ? yyjson_doc_mut_copy(original, NULL) : NULL;
    yyjson_doc_free(original);
    if (missing && write) {
        d = yyjson_mut_doc_new(NULL);
        yyjson_mut_doc_set_root(d, yyjson_mut_obj(d));
    }
    J *root = yyjson_mut_doc_get_root(d);
    bool ok = false;
    char *text = NULL;
    const char *error = NULL;
    if (!root) {
        error = missing ? "no saved configuration"
                : path  ? "cannot read configuration file"
                        : "cannot load configuration from agent.db";
        goto done;
    }
    if (eq(op, "get")) {
        J *v = NULL;
        if (!change_value(d, root, arg, NULL, false, &v)) {
            fprintf(stderr, "%s is not set\n", arg);
            if (eq(arg, "console.password")) {
                J *hash = get(get(root, "console"), "password_hash");
                if (yyjson_mut_is_str(hash) && yyjson_mut_get_len(hash))
                    fprintf(
                        stderr,
                        "console.password_hash is configured. The original password is not stored here.\n");
            }
            error = "";
            goto done;
        }
        if (yyjson_mut_is_str(v)) {
            puts(yyjson_mut_get_str(v));
            ok = true;
            goto done;
        }
        root = v;
    } else if (eq(op, "set")) {
        J *existing = NULL;
        bool found = change_value(d, root, arg, NULL, false, &existing);
        if (o->unset && !found) {
            ok = true;
            goto done;
        }
        J *v = o->unset ? NULL : parse_value(d, o->args[1]);
        if ((!o->unset && !v) || !change_value(d, root, arg, v, o->unset, NULL)) goto done;
#ifdef MORPH_SQLITE
        // Only patch standalone leaves. Array indices and collection keys do
        // not correspond to a row with the same dotted path.
        bool plain = strncmp(arg, "llm.", 4) && strncmp(arg, "mcp.", 4) &&
                     strncmp(arg, "auth_profiles.", 14) && strncmp(arg, "console.endpoints", 17) &&
                     !eq(arg, "file_state_dir") && !eq(arg, "llm") && !eq(arg, "mcp") &&
                     !eq(arg, "auth_profiles") && !eq(arg, "console") && !yyjson_mut_is_ctn(existing) &&
                     !yyjson_mut_is_ctn(v) && !yyjson_mut_is_null(v);
        for (const char *p = arg; plain && *p; p++)
            if (*p == '.' && isdigit((unsigned char)p[1])) plain = false;
        if (!path && (profile_field(arg) || plain)) {
            if (!validate_name(d, root)) goto done;
            if (o->unset)
                v = yyjson_mut_null(d);
            else if (!change_value(d, root, arg, NULL, false, &v))
                goto done;
            J *changes = yyjson_mut_obj(d);
            if (!v || !yyjson_mut_obj_add(changes, yyjson_mut_str(d, arg), yyjson_mut_val_mut_copy(d, v)))
                goto done;
            yyjson_doc *patch = yyjson_mut_val_imut_copy(changes, NULL);
            ok = patch && patch_settings(dbpath, NULL, yyjson_doc_get_root(patch), "cli", -1);
            yyjson_doc_free(patch);
            goto done;
        }
#endif
    } else if (eq(op, "oauth")) {
        J *llm = get(root, "llm");
        if (!o->set_default && llm &&
            (*str(llm, "api_key") || *str(llm, "provider") || *str(llm, "inference_provider"))) {
            ok = true;
            goto done;
        }
        if (!llm) llm = yyjson_mut_obj_add_obj(d, root, "llm");
        if (!yyjson_mut_is_obj(llm)) goto done;
        bool xai = eq(arg, "xai");
        const char *provider = xai ? "xai_oauth" : "openai_codex";
        yyjson_mut_obj_remove_key(llm, "api_key");
        yyjson_mut_obj_remove_key(llm, "endpoint");
        yyjson_mut_obj_put(llm, yyjson_mut_str(d, "provider"), yyjson_mut_str(d, provider));
        yyjson_mut_obj_put(llm, yyjson_mut_str(d, "inference_provider"), yyjson_mut_str(d, provider));
        yyjson_mut_obj_put(llm, yyjson_mut_str(d, "model"), yyjson_mut_str(d, oauth_models[xai]));
    } else if (eq(op, "edit")) {
        yyjson_doc *edited = edit_document(root);
        if (!edited) goto done;
        root = yyjson_val_mut_copy(d, yyjson_doc_get_root(edited));
        yyjson_doc_free(edited);
    }
    if (write && (!root || !validate_name(d, root))) goto done;
    if (write && !path) {
#ifdef MORPH_SQLITE
        ok = save_settings(dbpath, root);
#endif
        goto done;
    }
    if (eq(op, "export")) path = arg;
    bool file = write || eq(op, "export");
    const char *ext = path ? strrchr(path, '.') : NULL;
    text = encode_config(root, file && ext && eq(ext, ".json"));
    if (!text) goto done;
    if (file && ext && (eq(ext, ".db") || eq(ext, ".sqlite") || eq(ext, ".sqlite3"))) goto done;
    if (file && !eq(path, "-"))
        ok = write_atomic(path, text, 0600);
    else
        ok = fputs(text, stdout) >= 0;
done:
    if (!ok && (!error || *error))
        fprintf(stderr, "config %s failed: %s\n", op, error ?: "check the path, value or document");
    yyjson_mut_doc_free(d);
    free(text);
    free(dbpath);
    return !ok;
}

static int authorize(void *data, const char *url, const char *code, char *callback, size_t capacity) {
    (void)data;
    (void)callback;
    (void)capacity;
    printf("Open this URL and enter the code:\n\n%s\n\nCode: %s\nWaiting for authorization...\n", url, code);
    fflush(stdout);
    return 0;
}

static int auth_command(cli_options *o) {
    bool codex = !strncmp(o->command, "auth codex ", 11);
    const char *name = codex ? "OpenAI Codex" : "xAI Grok", *op = strrchr(o->command, ' ') + 1;
    char *file = state_path(o, codex ? "auth/codex.json" : "auth/xai.json");
    if (!file) return 1;
    chacha_subscription sub = {
        .backend = codex ? "codex" : "xai", .token_file = file, .ca_file = getenv("SSL_CERT_FILE")};
    chacha_error err = {0};
    bool ok = false;
    if (eq(op, "login")) {
        char *dir = state_path(o, "auth");
        ok = ensure_directory(dir) && chacha_login(&sub, authorize, NULL, &err);
        free(dir);
        if (ok) {
            printf("Logged in with %s OAuth.\n", name);
            cli_options update = *o;
            update.command = "config oauth";
            update.args[0] = sub.backend;
            update.nargs = 1;
            if (config_command(&update)) {
                free(file);
                return 1;
            }
        }
    } else if (access(file, F_OK) && errno == ENOENT) {
        if (eq(op, "status"))
            printf("%s OAuth: not logged in\n", name);
        else
            printf("%s OAuth token was not present.\n", name);
        ok = true;
    } else if (eq(op, "status")) {
        chacha_token_status t = {0};
        ok = chacha_status(&sub, &t, &err);
        if (ok)
            printf("%s OAuth: logged in\nToken file: <file_state_dir>/auth/%s.json\nRefresh token present: "
                   "%s\nAccess token expired: %s\n",
                   name, sub.backend, t.refreshable ? "true" : "false", t.expired ? "true" : "false");
    } else {
        ok = chacha_logout(&sub, &err);
        if (ok) printf("Deleted local %s OAuth token at <file_state_dir>/auth/%s.json.\n", name, sub.backend);
    }
    if (!ok) fprintf(stderr, "%s OAuth %s failed: %s\n", name, op, err.message);
    free(file);
    return !ok;
}

int admin_command(cli_options *o) {
    if (eq(o->command, "relay serve")) return relay_serve(o);
    if (!strncmp(o->command, "state ", 6)) {
#ifdef MORPH_SQLITE
        if (eq(o->command, "state snapshot")) return snapshot(o);
        if (eq(o->command, "state compact")) return compact_state(o);
        return state_files(o);
#else
        fprintf(stderr, "state commands require SQLite support\n");
        return 1;
#endif
    }
    if (eq(o->command, "console stop")) return stop_console(o);
    if (!strncmp(o->command, "config ", 7)) return config_command(o);
    if (!strncmp(o->command, "auth ", 5)) return auth_command(o);
    if (eq(o->command, "skills install")) return install_skills(o);
    if (eq(o->command, "doctor")) {
        yyjson_doc *doc = NULL;
        char *dir = state_path(o, "");
        if (o->config) doc = read_config(o->config);
#ifdef MORPH_SQLITE
        else if (dir) {
            bool missing = false;
            dir[strlen(dir) - 1] = 0;
            doc = load_settings(dir, &missing, NULL);
        }
#endif
        printf("MisterMorph doctor\n\nConfig\n  Path  %s\n  Load  %s\n",o->config?:dir?:"",doc?"OK":"ERROR");
        bool ok = doc && configure(o, doc);
        if (ok)
            printf("  Provider  %s\n  Model  %s\n", o->cfg.model.provider ?: "openai", o->cfg.model.model);
        printf("\nSummary\n  Status  %s\n", ok ? "OK" : "FAILED");
        yyjson_doc_free(doc);
        free(dir);
        return !ok;
    }
    if (eq(o->command, "install")) {
#ifdef MORPH_SQLITE
        char *dir = o->nargs ? strdup(o->args[0]) : state_path(o, "");
        if (!o->nargs && dir) dir[strlen(dir) - 1] = 0;
        if (!dir || !*dir) {
            free(dir);
            return 1;
        }
        if (!o->yes) {
            fprintf(stderr, "Install into %s? [y/N] ", dir);
            char answer[16];
            if (!fgets(answer, sizeof(answer), stdin) || tolower((unsigned char)answer[0]) != 'y') {
                free(dir);
                return 1;
            }
        }
        bool ok = ensure_directory(dir) && install_state(dir, default_soul);
        if (ok) printf("Installed state in %s\n", dir);
        free(dir);
        return !ok;
#else
        return 1;
#endif
    }
    return CLI_NATIVE;
}
