#include "cli.h"
#include "storage/state.h"
#include <errno.h>

// A plain setting is JSON at a dotted path. Keep model credentials in
// llm_profiles, where both runtimes look them up.
static const char *fields[] = {
    "provider",       "model", "endpoint", "api_key", "inference_provider", "context_window_tokens",
    "request_timeout"};
static bool read_profiles(sqlite3 *db, yyjson_mut_doc *d, J *root, bool partial) {
    sqlite3_stmt *q = NULL;
    if (sqlite3_prepare_v2(db,
                           "SELECT "
                           "name,provider,model,endpoint,api_key,inference_provider,context_window_tokens,"
                           "request_timeout FROM "
                           "llm_profiles ORDER BY position",
                           -1, &q, NULL))
        return false;
    J *llm = NULL, *profiles = NULL;
    int rc;
    while ((rc = sqlite3_step(q)) == SQLITE_ROW) {
        const char *name = (const char *)sqlite3_column_text(q, 0);
        if (!llm) llm = yyjson_mut_obj_add_obj(d, root, "llm");
        J *target = llm;
        if (!eq(name, "default")) {
            if (!profiles) profiles = yyjson_mut_obj_add_obj(d, llm, "profiles");
            target = yyjson_mut_obj(d);
            yyjson_mut_obj_add(profiles, yyjson_mut_strcpy(d, name), target);
        }
        for (int i = 0; i < (partial ? 7 : 6); i++) {
            const char *s = (const char *)sqlite3_column_text(q, i + 1);
            if (!s || !*s) continue;
            if (i == 5)
                yyjson_mut_obj_add_int(d, target, fields[i], sqlite3_column_int(q, i + 1));
            else
                yyjson_mut_obj_add_strcpy(d, target, fields[i], s);
        }
    }
    sqlite3_finalize(q);
    return rc == SQLITE_DONE;
}

static bool supported_settings(sqlite3 *db) {
    // Do not discard collections which this writer cannot round-trip.
    sqlite3_stmt *q = NULL;
    bool ok =
        !sqlite3_prepare_v2(db,
                            "SELECT 1 FROM mcp_servers UNION ALL SELECT 1 FROM auth_profiles UNION ALL "
                            "SELECT 1 FROM console_endpoints UNION ALL SELECT 1 FROM llm_routes LIMIT 1",
                            -1, &q, NULL) &&
        sqlite3_step(q) == SQLITE_DONE;
    sqlite3_finalize(q);
    if (!ok) fprintf(stderr, "cannot round-trip specialized settings tables in C\n");
    return ok;
}

yyjson_doc *load_settings(const char *root, bool *missing) {
    sqlite3 *db = open_agent_config(root);
    if (!db) return NULL;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *cfg = yyjson_mut_obj(d);
    yyjson_mut_doc_set_root(d, cfg);
    sqlite3_stmt *q = NULL;
    // A partial read is only used for field-level updates, never for replacement.
    bool partial = missing == NULL;
    bool ok = sql_exec(db, "BEGIN") && (partial || supported_settings(db)) &&
              read_profiles(db, d, cfg, partial) &&
              !sqlite3_prepare_v2(db, "SELECT path,value FROM settings ORDER BY path", -1, &q, NULL);
    while (ok) {
        int rc = sqlite3_step(q);
        if (rc == SQLITE_DONE) break;
        if (rc != SQLITE_ROW) {
            ok = false;
            break;
        }
        const char *path = (const char *)sqlite3_column_text(q, 0);
        const char *raw = (const char *)sqlite3_column_text(q, 1);
        yyjson_doc *item = yyjson_read(raw, strlen(raw), 0);
        ok = item &&
             change_value(d, cfg, path, yyjson_val_mut_copy(d, yyjson_doc_get_root(item)), false, NULL);
        yyjson_doc_free(item);
    }
    sqlite3_finalize(q);
    sql_exec(db, "ROLLBACK");
    sqlite3_close(db);
    if (missing) *missing = ok && !yyjson_mut_obj_size(cfg);
    yyjson_doc *out = ok && (!missing || !*missing) ? yyjson_mut_doc_imut_copy(d, NULL) : NULL;
    yyjson_mut_doc_free(d);
    return out;
}

static bool save_profile(sqlite3 *db, const char *name, J *v, int pos, const char *stamp) {
    if (!yyjson_mut_is_obj(v)) return false;
    const char *sql = "INSERT INTO "
                      "llm_profiles(name,position,provider,model,endpoint,api_key,inference_provider,context_"
                      "window_tokens,updated_at,updated_by) "
                      "VALUES(?1,?2,?3,?4,?5,?6,?7,?8,?9,'cli') ON CONFLICT(name) DO UPDATE SET "
                      "position=?2,provider=?3,model=?4,endpoint=?5,api_key=?6,inference_provider=?7,context_"
                      "window_tokens=?8,updated_at=?9,updated_by='cli'";
    sqlite3_stmt *q = NULL;
    bool ok = !sqlite3_prepare_v2(db, sql, -1, &q, NULL) &&
              !sqlite3_bind_text(q, 1, name, -1, SQLITE_STATIC) && !sqlite3_bind_int(q, 2, pos);
    for (int i = 0; ok && i < 5; i++) {
        J *val = get(v, fields[i]);
        ok = (!val || yyjson_mut_is_str(val)) &&
             !sqlite3_bind_text(q, 3 + i, str(v, fields[i]), -1, SQLITE_STATIC);
    }
    J *window = get(v, fields[5]);
    if (ok && window)
        ok = yyjson_mut_is_int(window) && !sqlite3_bind_int64(q, 8, yyjson_mut_get_sint(window));
    ok = ok && !sqlite3_bind_text(q, 9, stamp, -1, SQLITE_STATIC) && sqlite3_step(q) == SQLITE_DONE;
    sqlite3_finalize(q);
    if (ok)
        for (int i = 0; i < 6; i++) yyjson_mut_obj_remove_key(v, fields[i]);
    return ok;
}

static bool save_tree(sqlite3_stmt *q, const char *prefix, J *obj, unsigned depth) {
    if (!depth) return false;
    J *k, *v;
    size_t i, n;
    yyjson_mut_obj_foreach(obj, i, n, k, v) {
        const char *key = yyjson_mut_get_str(k);
        char *path;
        if (!*key || strchr(key, '.') || asprintf(&path, "%s%s%s", prefix, *prefix ? "." : "", key) < 0)
            return false;
        bool ok;
        if (yyjson_mut_is_obj(v) && yyjson_mut_obj_size(v)) {
            ok = save_tree(q, path, v, depth - 1);
        } else {
            char *json = yyjson_mut_val_write(v, 0, NULL);
            const char *kind = yyjson_mut_is_bool(v)   ? "bool"
                               : yyjson_mut_is_str(v)  ? "string"
                               : yyjson_mut_is_int(v)  ? "int"
                               : yyjson_mut_is_real(v) ? "float"
                                                       : "json";
            ok = json && !sqlite3_bind_text(q, 1, path, -1, SQLITE_TRANSIENT) &&
                 !sqlite3_bind_text(q, 2, kind, -1, SQLITE_STATIC) &&
                 !sqlite3_bind_text(q, 3, json, -1, SQLITE_TRANSIENT) && sqlite3_step(q) == SQLITE_DONE;
            sqlite3_reset(q);
            free(json);
        }
        free(path);
        if (!ok) return false;
    }
    return true;
}

static bool config_revision(sqlite3 *db) {
    return sql_exec(db, "INSERT OR REPLACE INTO meta(key,value) "
                        "VALUES('config_saved_at',strftime('%Y-%m-%dT%H:%M:%SZ','now'));"
                        "INSERT INTO meta(key,value) VALUES('config_revision','1') ON CONFLICT(key) DO "
                        "UPDATE SET value=CAST(value AS INTEGER)+1;");
}

bool replace_settings(sqlite3 *db, J *value) {
    if (!yyjson_mut_is_obj(value) || get(value, "file_state_dir")) return false;
    char stamp[32];
    utc_now(stamp);
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *cfg = yyjson_mut_val_mut_copy(d, value);
    bool ok = cfg != NULL;
    sqlite3_stmt *q = NULL;
    if (ok) ok = supported_settings(db);
    J *llm = get(cfg, "llm"), *profiles = yyjson_mut_obj_remove_key(llm, "profiles");
    char *json = yyjson_mut_val_write(value, 0, NULL);
    if (ok)
        ok = json &&
             !sqlite3_prepare_v2(
                 db,
                 "DELETE FROM llm_profiles WHERE (name='default' AND json_type(?1,'$.llm') IS NULL) OR "
                 "(name!='default' AND name NOT IN (SELECT key FROM json_each(?1,'$.llm.profiles')))",
                 -1, &q, NULL) &&
             !sqlite3_bind_text(q, 1, json, -1, SQLITE_STATIC) && sqlite3_step(q) == SQLITE_DONE;
    sqlite3_finalize(q);
    q = NULL;
    free(json);
    if (ok && llm) {
        ok = save_profile(db, "default", llm, 0, stamp);
        if (!yyjson_mut_obj_size(llm)) yyjson_mut_obj_remove_key(cfg, "llm");
    }
    if (ok && profiles) {
        J *key, *v;
        size_t i, n;
        ok = yyjson_mut_is_obj(profiles);
        yyjson_mut_obj_foreach(profiles, i, n, key, v) {
            const char *name = yyjson_mut_get_str(key);
            if (!ok || eq(name, "default") || !save_profile(db, name, v, (int)i + 1, stamp) ||
                yyjson_mut_obj_size(v)) {
                ok = false;
                break;
            }
        }
    }
    if (ok)
        ok = sql_exec(db, "DELETE FROM settings") &&
             !sqlite3_prepare_v2(
                 db, "INSERT INTO settings(path,kind,value,updated_at,updated_by) VALUES(?,?,?,?,'cli')", -1,
                 &q, NULL) &&
             !sqlite3_bind_text(q, 4, stamp, -1, SQLITE_STATIC) && save_tree(q, "", cfg, 80);
    sqlite3_finalize(q);
    if (ok) ok = config_revision(db);
    yyjson_mut_doc_free(d);
    return ok;
}

bool save_settings(const char *root, J *value) {
    sqlite3 *db = open_agent_config(root);
    if (!db) return false;
    bool ok = sql_exec(db, "BEGIN IMMEDIATE") && replace_settings(db, value) && sql_exec(db, "COMMIT");
    if (!ok) sql_exec(db, "ROLLBACK");
    sqlite3_close(db);
    return ok;
}

bool install_state(const char *root, const char *soul) {
    sqlite3 *db = open_agent_config(root);
    if (!db) return false;
    sqlite3_stmt *q = NULL;
    bool ok = sql_exec(db, "BEGIN IMMEDIATE") &&
              !sqlite3_prepare_v2(db,
                                  "INSERT OR IGNORE INTO identity(id,soul,updated_at,updated_by) "
                                  "VALUES(1,?,strftime('%Y-%m-%dT%H:%M:%SZ','now'),'cli')",
                                  -1, &q, NULL) &&
              !sqlite3_bind_text(q, 1, soul, -1, SQLITE_STATIC) && sqlite3_step(q) == SQLITE_DONE;
    sqlite3_finalize(q);
    if (ok)
        ok = sql_exec(db, "INSERT OR IGNORE INTO meta(key,value) "
                          "VALUES('config_saved_at',strftime('%Y-%m-%dT%H:%M:%SZ','now')); COMMIT");
    if (!ok) sql_exec(db, "ROLLBACK");
    sqlite3_close(db);
    return ok;
}

// Update only the submitted leaves. A Console edit must not replace routes,
// endpoint rows, MCP definitions or provider options it does not understand.
bool patch_settings(const char *root, const char *profile, V *changes) {
    sqlite3 *db = open_agent_config(root);
    if (!db) return false;
    bool ok = sql_exec(db, "BEGIN IMMEDIATE");
    char stamp[32];
    utc_now(stamp);
    size_t i, n;
    V *k, *v;
    yyjson_obj_foreach(changes, i, n, k, v) {
        if (!ok) break;
        const char *path = yyjson_get_str(k);
        sqlite3_stmt *q = NULL;
        if (!strncmp(path, "llm.", 4)) {
            const char *column = NULL;
            for (size_t j = 0; j < sizeof fields / sizeof *fields; j++)
                if (eq(fields[j], path + 4)) column = fields[j];
            if (!column) {
                ok = false;
                break;
            }
            char sql[512];
            snprintf(sql, sizeof sql,
                     "INSERT INTO llm_profiles(name,position,%s,updated_at,updated_by) "
                     "VALUES(?1,(SELECT coalesce(max(position),-1)+1 FROM llm_profiles),?2,?3,'console') "
                     "ON CONFLICT(name) DO UPDATE SET %s=?2,updated_at=?3,updated_by='console'",
                     column, column);
            ok = !sqlite3_prepare_v2(db, sql, -1, &q, NULL) &&
                 !sqlite3_bind_text(q, 1, profile && *profile ? profile : "default", -1, SQLITE_TRANSIENT) &&
                 !sqlite3_bind_text(q, 3, stamp, -1, SQLITE_STATIC);
            if (ok && eq(column, "context_window_tokens")) {
                if (!yyjson_is_null(v)) ok = !sqlite3_bind_int64(q, 2, yyjson_get_sint(v));
            } else if (ok)
                ok = !sqlite3_bind_text(q, 2, yyjson_get_str(v) ?: "", -1, SQLITE_TRANSIENT);
        } else if (yyjson_is_null(v)) {
            ok = !sqlite3_prepare_v2(db, "DELETE FROM settings WHERE path=?", -1, &q, NULL) &&
                 !sqlite3_bind_text(q, 1, path, -1, SQLITE_TRANSIENT);
        } else {
            const char *kind = yyjson_is_bool(v) ? "bool" : yyjson_is_int(v) ? "int" : "string";
            char *json = yyjson_val_write(v, 0, NULL);
            ok = json &&
                 !sqlite3_prepare_v2(db,
                                     "INSERT OR REPLACE INTO settings(path,kind,value,updated_at,updated_by) "
                                     "VALUES(?,?,?,?,'console')",
                                     -1, &q, NULL) &&
                 !sqlite3_bind_text(q, 1, path, -1, SQLITE_TRANSIENT) &&
                 !sqlite3_bind_text(q, 2, kind, -1, SQLITE_STATIC) &&
                 !sqlite3_bind_text(q, 3, json, -1, SQLITE_TRANSIENT) &&
                 !sqlite3_bind_text(q, 4, stamp, -1, SQLITE_STATIC);
            free(json);
        }
        ok = ok && sqlite3_step(q) == SQLITE_DONE;
        sqlite3_finalize(q);
    }
    ok = ok && config_revision(db) && sql_exec(db, "COMMIT");
    if (!ok) sql_exec(db, "ROLLBACK");
    sqlite3_close(db);
    return ok;
}
