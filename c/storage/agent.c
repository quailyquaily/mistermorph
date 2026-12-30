#include "state.h"

char *morph_state_config(morph_state *s, const char *profile, bool include_key) {
    sqlite3_stmt *q = NULL;
    yyjson_doc *route = NULL;
    if (!profile || !*profile) {
        const char *select_route =
            "SELECT json_object('profile',profile,'candidates',json((SELECT json_group_array("
            "json_object('profile',profile,'weight',weight)) FROM llm_route_candidates "
            "WHERE purpose='main_loop'))) FROM llm_routes WHERE purpose='main_loop'";
        if (sqlite3_prepare_v2(s->agent, select_route, -1, &q, NULL) != SQLITE_OK) return NULL;
        int status = sqlite3_step(q);
        if (status == SQLITE_ROW) {
            const char *raw = (const char *)sqlite3_column_text(q, 0);
            if (raw) route = yyjson_read(raw, strlen(raw), 0);
        }
        sqlite3_finalize(q);
        if (!route && status != SQLITE_DONE) return NULL;
        profile = main_profile(yyjson_doc_get_root(route));
    }
    const char *sql =
        "SELECT provider,model,endpoint,api_key,context_window_tokens,inference_provider,request_timeout "
        "FROM llm_profiles WHERE name=?1";
    bool is_default = profile && eq(profile, "default");
    q = NULL;
    bool bound = profile && !sqlite3_prepare_v2(s->agent, sql, -1, &q, NULL) &&
                 !sqlite3_bind_text(q, 1, profile, -1, SQLITE_TRANSIENT);
    yyjson_doc_free(route);
    if (!bound) {
        sqlite3_finalize(q);
        return NULL;
    }
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *root = yyjson_mut_obj(d), *llm = yyjson_mut_obj_add_obj(d, root, "llm");
    int rc = sqlite3_step(q);
    if (rc == SQLITE_ROW) {
        for (int i = 0; i < sqlite3_column_count(q); i++) {
            if (i == 4 || (i == 3 && !include_key)) continue;
            const char *value = (const char *)sqlite3_column_text(q, i);
            if (value && *value)
                yyjson_mut_obj_add(llm, yyjson_mut_strcpy(d, sqlite3_column_name(q, i)),
                                   yyjson_mut_strcpy(d, value));
        }
        int window = sqlite3_column_int(q, 4);
        if (window > 0) yyjson_mut_obj_add_int(d, llm, "context_window_tokens", window);
    }
    // Copy SQLite text before stepping or finalizing the query.
    bool ok = rc == SQLITE_ROW || (rc == SQLITE_DONE && is_default);
    sqlite3_finalize(q);
    q = NULL;
    if (ok)
        ok = !sqlite3_prepare_v2(
            s->agent,
            "SELECT path,value FROM settings WHERE path IN "
            "('max_steps','timeout','tasks.persistence_targets') OR path LIKE 'logging.%' "
            "OR path LIKE 'console.%' OR path LIKE 'server.%' OR path LIKE 'fallback.%'",
            -1, &q, NULL);
    while (ok) {
        rc = sqlite3_step(q);
        if (rc == SQLITE_DONE) break;
        if (rc != SQLITE_ROW) {
            ok = false;
            break;
        }
        const char *key = (const char *)sqlite3_column_text(q, 0);
        const char *raw = (const char *)sqlite3_column_text(q, 1);
        yyjson_doc *v = raw ? yyjson_read(raw, strlen(raw), 0) : NULL;
        ok = key && v &&
             change_value(d, root, key, yyjson_val_mut_copy(d, yyjson_doc_get_root(v)), false, NULL);
        yyjson_doc_free(v);
    }
    sqlite3_finalize(q);
    char *out = ok ? yyjson_mut_val_write(root, 0, NULL) : NULL;
    yyjson_mut_doc_free(d);
    return out;
}

bool read_identity(morph_state *s, morph_config *cfg) {
    if (cfg->persona_dir || cfg->system || (cfg->identity && cfg->soul)) return true;
    sqlite3_stmt *q = NULL;
    const char *sql = "SELECT json_object('name',name,'name_alts',json(name_alts),'creature',creature,"
                      "'vibe',vibe,'emoji',emoji,'extra',json(extra)),soul FROM identity WHERE id=1";
    if (sqlite3_prepare_v2(s->agent, sql, -1, &q, NULL) != SQLITE_OK) return false;
    int rc = sqlite3_step(q);
    if (rc == SQLITE_ROW) {
        const char *id = (const char *)sqlite3_column_text(q, 0),
                   *soul = (const char *)sqlite3_column_text(q, 1);
        if (!s->identity && id) s->identity = strdup(id);
        if (!s->soul && soul) s->soul = strdup(soul);
        if (!cfg->identity) cfg->identity = s->identity;
        if (!cfg->soul) cfg->soul = s->soul;
    }
    sqlite3_finalize(q);
    return rc == SQLITE_DONE || (rc == SQLITE_ROW && cfg->identity && cfg->soul);
}

bool save_context(morph_state *s, const morph_request_info *info, const char *run, const char *stamp) {
    sqlite3_stmt *q = NULL;
    const char *sql =
        "INSERT INTO topic_contexts(conversation_key,topic_id,runtime,model,normalized_model,"
        "context_window_tokens,used_input_tokens,cached_input_tokens,cache_creation_input_tokens,usage_ratio,"
        "last_run_id,updated_at) VALUES('console:'||?1,?1,'console',?2,?2,?3,?4,?5,?6,?7,?8,?9) "
        "ON CONFLICT(conversation_key) DO UPDATE SET "
        "model=excluded.model,normalized_model=excluded.normalized_model,"
        "context_window_tokens=excluded.context_window_tokens,used_input_tokens=excluded.used_input_tokens,"
        "cached_input_tokens=excluded.cached_input_tokens,cache_creation_input_tokens=excluded.cache_"
        "creation_input_tokens,"
        "usage_ratio=excluded.usage_ratio,last_run_id=excluded.last_run_id,updated_at=excluded.updated_at";
    const chacha_usage *u = info->usage;
    bool ok = !sqlite3_prepare_v2(s->agent, sql, -1, &q, NULL) &&
              !sqlite3_bind_text(q, 1, info->topic, -1, SQLITE_STATIC) &&
              !sqlite3_bind_text(q, 2, info->profile.model, -1, SQLITE_STATIC) &&
              !sqlite3_bind_int(q, 3, info->window) && !sqlite3_bind_int64(q, 4, u->prompt_tokens) &&
              !sqlite3_bind_int64(q, 5, u->cached_tokens) &&
              !sqlite3_bind_int64(q, 6, u->cache_write_tokens) &&
              !sqlite3_bind_double(q, 7, info->window ? (double)u->prompt_tokens / info->window : 0) &&
              !sqlite3_bind_text(q, 8, run, -1, SQLITE_STATIC) &&
              !sqlite3_bind_text(q, 9, stamp, -1, SQLITE_STATIC) && sqlite3_step(q) == SQLITE_DONE;
    sqlite3_finalize(q);
    return ok;
}

// Render enabled workflows in the same order as personastore.HeartbeatTask.
char *morph_state_heartbeat(morph_state *s) {
    const char *sql = "SELECT CASE WHEN max(length(steps))>0 THEN group_concat('## '||title||"
                      "CASE WHEN steps='' THEN '' ELSE char(10,10)||steps END,char(10,10)) ELSE '' END "
                      "FROM (SELECT trim(title) AS title,trim(instructions,char(9,10,13,32)) AS steps "
                      "FROM heartbeat_workflows WHERE enabled ORDER BY position,created_at,id)";
    sqlite3_stmt *q = NULL;
    char *text = NULL;
    if (sqlite3_prepare_v2(s->agent, sql, -1, &q, NULL) == SQLITE_OK && sqlite3_step(q) == SQLITE_ROW) {
        const char *v = (const char *)sqlite3_column_text(q, 0);
        if (v) text = strdup(v);
    }
    sqlite3_finalize(q);
    return text;
}
