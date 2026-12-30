#include "cli.h"
#include "storage/state.h"
#include <errno.h>

// A plain setting is JSON at a dotted path. Keep model credentials in
// llm_profiles, where both runtimes look them up.
static const char *fields[] = {
    "provider",       "model", "endpoint", "api_key", "inference_provider", "context_window_tokens",
    "request_timeout"};
static bool apply_setting(yyjson_mut_doc *d, J *cfg, sqlite3_stmt *q) {
    const char *path = (const char *)sqlite3_column_text(q, 0);
    const char *raw = (const char *)sqlite3_column_text(q, 1);
    if (!path || !raw) return false;
    // Go stores untyped list fields under e.g. mcp.servers[local].timeout.
    const char *open = strchr(path, '[');
    if (open && (!strncmp(path, "mcp.servers[", 12) || !strncmp(path, "console.endpoints[", 18))) {
        const char *end = strstr(open, "].");
        if (!end) return false;
        J *list = path[0] == 'm' ? get(get(cfg, "mcp"), "servers") : get(get(cfg, "console"), "endpoints");
        size_t i, n;
        J *entry;
        cfg = NULL;
        each(list, i, n, entry) {
            const char *name = str(entry, "name");
            if (strlen(name) == (size_t)(end - open - 1) && !memcmp(name, open + 1, strlen(name))) {
                cfg = entry;
                break;
            }
        }
        if (!cfg) return false;
        path = end + 2;
    }
    yyjson_doc *item = yyjson_read(raw, strlen(raw), 0);
    J *v = item ? yyjson_val_mut_copy(d, yyjson_doc_get_root(item)) : NULL;
    bool ok = v && change_value(d, cfg, path, v, false, NULL);
    yyjson_doc_free(item);
    return ok;
}

// Rebuild the named collections before applying explicit values from settings.
// An ordinary read never needs permission to replace these tables.
static bool read_collections(sqlite3 *db, yyjson_mut_doc *d, J *cfg) {
    static const char *queries[] = {
        "SELECT CASE WHEN name='default' THEN 'llm' ELSE 'llm.profiles.'||name END,"
        "json_patch(provider_options,json_object('description',nullif(description,''),"
        "'abilities',json(nullif(abilities,'[]')),'inference_provider',nullif(inference_provider,''),"
        "'provider',nullif(provider,''),'endpoint',nullif(endpoint,''),'api_key',nullif(api_key,''),"
        "'model',nullif(model,''),'supports_image_parts',json(CASE supports_image_parts WHEN 0 THEN 'false' "
        "WHEN 1 THEN 'true' END),"
        "'context_window_tokens',context_window_tokens,'headers',json(nullif(headers,'{}')),"
        "'cache_ttl',nullif(cache_ttl,''),'cache_key_prefix',nullif(cache_key_prefix,''),"
        "'request_timeout',nullif(request_timeout,''),'tools_emulation_mode',nullif(tools_emulation_mode,''),"
        "'temperature',temperature,'reasoning_effort',nullif(reasoning_effort,''),"
        "'reasoning_budget_tokens',reasoning_budget_tokens)) FROM llm_profiles ORDER BY name='default' "
        "DESC,position",
        "SELECT 'llm.routes.'||purpose,CASE WHEN profile!='' AND fallback_profiles='[]' AND candidates='[]' "
        "AND NOT EXISTS(SELECT 1 FROM settings WHERE path GLOB 'llm.routes.'||purpose||'.*') THEN "
        "json_quote(profile) "
        "ELSE "
        "json_patch('{}',json_object('profile',nullif(profile,''),'fallback_profiles',json(nullif(fallback_"
        "profiles,'[]')),"
        "'candidates',json(nullif(candidates,'[]')))) END FROM "
        "(SELECT r.*,(SELECT json_group_array(json_object('profile',profile,'weight',weight) ORDER BY "
        "position) "
        "FROM llm_route_candidates WHERE purpose=r.purpose) candidates FROM llm_routes r)",
        "SELECT 'mcp.servers',json_group_array(json_patch('{}',json_object('name',name,"
        "'enable',json(CASE WHEN NOT enabled THEN 'false' END),'on_demand',json(CASE WHEN on_demand THEN "
        "'true' END),"
        "'type',nullif(type,'stdio'),'description',nullif(description,''),'command',nullif(command,''),"
        "'url',nullif(url,''),'args',json(nullif(args,'[]')),'env',json(nullif(env,'{}')),"
        "'headers',json(nullif(headers,'{}')),'allowed_tools',json(nullif(allowed_tools,'[]')))) ORDER BY "
        "position) "
        "FROM mcp_servers HAVING count(*)>0",
        "SELECT 'console.endpoints',json_group_array(json_patch('{}',json_object('name',name,'url',url,"
        "'auth_token',nullif(auth_token,''))) ORDER BY position) FROM console_endpoints HAVING count(*)>0",
        "SELECT 'auth_profiles.'||name,json_patch('{}',json_object('credential',json(CASE WHEN "
        "credential_kind!='' OR "
        "credential_secret!='' THEN "
        "json_object('kind',nullif(credential_kind,''),'secret',nullif(credential_secret,'')) END),"
        "'allow',json(nullif(allow,'{}')),'bindings',json(nullif(bindings,'{}')))) FROM auth_profiles",
    };
    for (size_t i = 0; i < sizeof queries / sizeof *queries; i++) {
        sqlite3_stmt *q = NULL;
        if (sqlite3_prepare_v2(db, queries[i], -1, &q, NULL)) return false;
        int rc;
        while ((rc = sqlite3_step(q)) == SQLITE_ROW) {
            if (!apply_setting(d, cfg, q)) break;
        }
        sqlite3_finalize(q);
        if (rc != SQLITE_DONE) return false;
    }
    return true;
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

static const char revision_query[] =
    "SELECT coalesce((SELECT CAST(value AS INTEGER) FROM meta WHERE key='config_revision'),0)";

yyjson_doc *load_settings(const char *root, bool *missing, int *revision) {
    sqlite3 *db = open_agent_config(root);
    if (!db) return NULL;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *cfg = yyjson_mut_obj(d);
    yyjson_mut_doc_set_root(d, cfg);
    sqlite3_stmt *q = NULL;
    bool ok = sql_exec(db, "BEGIN") && read_collections(db, d, cfg) &&
              !sqlite3_prepare_v2(db, "SELECT path,value FROM settings ORDER BY path", -1, &q, NULL);
    while (ok) {
        int rc = sqlite3_step(q);
        if (rc == SQLITE_DONE) break;
        ok = rc == SQLITE_ROW && apply_setting(d, cfg, q);
    }
    sqlite3_finalize(q);
    if (ok && revision) ok = (*revision = sql_scalar(db, revision_query)) >= 0;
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
                      "window_tokens,request_timeout,updated_at,updated_by) "
                      "VALUES(?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,'cli') ON CONFLICT(name) DO UPDATE SET "
                      "position=?2,provider=?3,model=?4,endpoint=?5,api_key=?6,inference_provider=?7,context_"
                      "window_tokens=?8,request_timeout=?9,updated_at=?10,updated_by='cli'";
    sqlite3_stmt *q = NULL;
    bool ok = !sqlite3_prepare_v2(db, sql, -1, &q, NULL) &&
              !sqlite3_bind_text(q, 1, name, -1, SQLITE_STATIC) && !sqlite3_bind_int(q, 2, pos);
    for (size_t i = 0; ok && i < sizeof fields / sizeof *fields; i++) {
        J *val = get(v, fields[i]);
        if (eq(fields[i], "context_window_tokens")) {
            if (val) ok = yyjson_mut_is_int(val) && !sqlite3_bind_int64(q, 3 + i, yyjson_mut_get_sint(val));
        } else {
            ok = (!val || yyjson_mut_is_str(val)) &&
                 !sqlite3_bind_text(q, 3 + i, str(v, fields[i]), -1, SQLITE_STATIC);
        }
    }
    ok = ok && !sqlite3_bind_text(q, 10, stamp, -1, SQLITE_STATIC) && sqlite3_step(q) == SQLITE_DONE;
    sqlite3_finalize(q);
    if (ok)
        for (size_t i = 0; i < sizeof fields / sizeof *fields; i++) yyjson_mut_obj_remove_key(v, fields[i]);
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

// Only allow known column names in dynamically constructed SQL.
const char *profile_field(const char *path) {
    if (strncmp(path, "llm.", 4)) return NULL;
    const char *key = path + 4;
    if (!strncmp(key, "profiles.", 9)) {
        const char *name = key + 9, *dot = strchr(name, '.');
        if (!dot || dot == name || !strncmp(name, "default.", 8)) return NULL;
        key = dot + 1;
    }
    for (size_t j = 0; j < sizeof fields / sizeof *fields; j++)
        if (eq(fields[j], key)) return fields[j];
    return NULL;
}

static bool begin_patch(sqlite3 *db, int expected) {
    if (!sql_exec(db, "BEGIN IMMEDIATE")) return false;
    if (expected < 0 || sql_scalar(db, revision_query) == expected) return true;
    sql_exec(db, "ROLLBACK");
    errno = EAGAIN;
    return false;
}

// Codes for an encrypted relay are separate from the direct HTTP credentials
// in console_endpoints. Older Go builds must never send them as bearer tokens.
bool load_paired_endpoints(morph_state *state, yyjson_mut_doc **rows) {
    sqlite3_stmt *q = NULL;
    if (sqlite3_prepare_v2(state->agent, "SELECT value FROM meta WHERE key='c.e2e.endpoints'", -1, &q, NULL))
        return false;
    int rc = sqlite3_step(q);
    if (rc == SQLITE_ROW) {
        const char *value = (const char *)sqlite3_column_text(q, 0);
        yyjson_doc *doc = value ? yyjson_read(value, sqlite3_column_bytes(q, 0), 0) : NULL;
        if (yyjson_is_arr(yyjson_doc_get_root(doc))) *rows = yyjson_doc_mut_copy(doc, NULL);
        yyjson_doc_free(doc);
    }
    sqlite3_finalize(q);
    return rc == SQLITE_DONE || *rows;
}

bool save_paired_endpoints(const char *root, J *rows, int expected) {
    sqlite3 *db = open_agent_config(root);
    if (!db) return false;
    bool ok = begin_patch(db, expected);
    sqlite3_stmt *q = NULL;
    char *json = yyjson_mut_val_write(rows, 0, NULL);
    ok = ok && json && strlen(json) <= 1048576 &&
         !sqlite3_prepare_v2(db, "INSERT OR REPLACE INTO meta(key,value) VALUES('c.e2e.endpoints',?)", -1, &q,
                             NULL) &&
         !sqlite3_bind_text(q, 1, json, -1, SQLITE_STATIC) && sqlite3_step(q) == SQLITE_DONE;
    sqlite3_finalize(q);
    free(json);
    ok = ok && config_revision(db) && sql_exec(db, "COMMIT");
    if (!sqlite3_get_autocommit(db)) sql_exec(db, "ROLLBACK");
    sqlite3_close(db);
    return ok;
}

// Update only the submitted leaves. A Console edit must not replace routes,
// endpoint rows, MCP definitions or provider options it does not understand.
bool patch_settings(const char *root, const char *profile, V *changes, const char *actor, int expected) {
    sqlite3 *db = open_agent_config(root);
    if (!db) return false;
    if (!begin_patch(db, expected)) {
        sqlite3_close(db);
        return false;
    }
    bool ok = true;
    char stamp[32];
    utc_now(stamp);
    size_t i, n;
    V *k, *v;
    yyjson_obj_foreach(changes, i, n, k, v) {
        if (!ok) break;
        const char *path = yyjson_get_str(k);
        sqlite3_stmt *q = NULL;
        if (!strncmp(path, "llm.", 4)) {
            const char *column = profile_field(path);
            bool abilities = eq(path, "llm.abilities");
            if (abilities) column = "abilities";
            if (eq(path, "llm.description")) column = "description";
            bool window = column && eq(column, "context_window_tokens");
            if (!column || (profile && !eq(column, path + 4)) ||
                (!yyjson_is_null(v) && !(window      ? yyjson_is_int(v)
                                         : abilities ? yyjson_is_arr(v)
                                                     : yyjson_is_str(v)))) {
                ok = false;
                break;
            }
            const char *name = profile && *profile ? profile : "default";
            int len = -1;
            if (!eq(column, path + 4)) {
                name = path + strlen("llm.profiles.");
                len = (int)(strchr(name, '.') - name);
            }
            // An explicit default or a legacy CLI value may shadow the typed column.
            ok = !sqlite3_prepare_v2(db,
                                     "DELETE FROM settings WHERE path=CASE WHEN ?1='default' THEN ?2 "
                                     "ELSE 'llm.profiles.'||?1||'.'||?3 END",
                                     -1, &q, NULL) &&
                 !sqlite3_bind_text(q, 1, name, len, SQLITE_TRANSIENT) &&
                 !sqlite3_bind_text(q, 2, path, -1, SQLITE_TRANSIENT) &&
                 !sqlite3_bind_text(q, 3, column, -1, SQLITE_STATIC) && sqlite3_step(q) == SQLITE_DONE;
            sqlite3_finalize(q);
            q = NULL;
            if (!ok) break;
            char sql[512];
            snprintf(sql, sizeof sql,
                     "INSERT INTO llm_profiles(name,position,%s,updated_at,updated_by) "
                     "VALUES(?1,CASE WHEN ?1='default' THEN 0 ELSE "
                     "(SELECT coalesce(max(position),0)+1 FROM llm_profiles) END,?2,?3,?4) "
                     "ON CONFLICT(name) DO UPDATE SET %s=?2,updated_at=?3,updated_by=?4",
                     column, column);
            ok = !sqlite3_prepare_v2(db, sql, -1, &q, NULL) &&
                 !sqlite3_bind_text(q, 1, name, len, SQLITE_TRANSIENT) &&
                 !sqlite3_bind_text(q, 4, actor, -1, SQLITE_STATIC) &&
                 !sqlite3_bind_text(q, 3, stamp, -1, SQLITE_STATIC);
            if (ok && abilities) {
                char *json = yyjson_is_null(v) ? strdup("[]") : yyjson_val_write(v, 0, NULL);
                ok = json && !sqlite3_bind_text(q, 2, json, -1, SQLITE_TRANSIENT);
                free(json);
            } else if (ok && window) {
                if (!yyjson_is_null(v)) ok = !sqlite3_bind_int64(q, 2, yyjson_get_sint(v));
            } else if (ok)
                ok = !sqlite3_bind_text(q, 2, yyjson_get_str(v) ?: "", -1, SQLITE_TRANSIENT);
        } else if (yyjson_is_null(v)) {
            ok = !sqlite3_prepare_v2(db, "DELETE FROM settings WHERE path=?", -1, &q, NULL) &&
                 !sqlite3_bind_text(q, 1, path, -1, SQLITE_TRANSIENT);
        } else {
            const char *kind = yyjson_is_bool(v)   ? "bool"
                               : yyjson_is_int(v)  ? "int"
                               : yyjson_is_real(v) ? "float"
                               : yyjson_is_str(v)  ? "string"
                                                   : "json";
            char *json = yyjson_val_write(v, 0, NULL);
            ok = json &&
                 !sqlite3_prepare_v2(db,
                                     "INSERT OR REPLACE INTO settings(path,kind,value,updated_at,updated_by) "
                                     "VALUES(?,?,?,?,?)",
                                     -1, &q, NULL) &&
                 !sqlite3_bind_text(q, 1, path, -1, SQLITE_TRANSIENT) &&
                 !sqlite3_bind_text(q, 2, kind, -1, SQLITE_STATIC) &&
                 !sqlite3_bind_text(q, 3, json, -1, SQLITE_TRANSIENT) &&
                 !sqlite3_bind_text(q, 4, stamp, -1, SQLITE_STATIC) &&
                 !sqlite3_bind_text(q, 5, actor, -1, SQLITE_STATIC);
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
