#include "state.h"

void record_usage(void *data, const morph_request_info *info) {
    morph_state *s = data;
    const chacha_usage *u = info->usage;
    const chacha_config_view *p = &info->profile;
    const char *base = p->base_url ?: "", *host = strstr(base, "://");
    host = host ? host + 3 : base;
    if (strchr(host, '@') || strpbrk(base, "?#")) base = host = "";
    char run[32], stamp[32];
    int64_t ts = utc_now(stamp);
    snprintf(run, sizeof(run), "%llu", (unsigned long long)info->run_id);
    morph_cost cost = {0};
    bool priced = u->currency && morph_estimate(p->provider, p->model, u, &cost);
    sqlite3_stmt *q = NULL;
    const char *sql = "INSERT INTO llm_requests(ts,run_id,origin_event_id,provider,api_base,api_host,model,"
                      "operation,scene,input_tokens,output_tokens,total_tokens,cached_input_tokens,cache_"
                      "creation_input_tokens,"
                      "duration_ms,cost_currency,cost_estimated,cost_source,input_cost,cached_input_cost,"
                      "cache_creation_input_cost,"
                      "output_cost,total_cost) VALUES(?,?,?,?,?,?,?,'chat',?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)";
    bool ok =
        !sqlite3_prepare_v2(s->usage, sql, -1, &q, NULL) && !sqlite3_bind_int64(q, 1, ts) &&
        !sqlite3_bind_text(q, 2, run, -1, SQLITE_STATIC) &&
        !sqlite3_bind_text(q, 3, info->task_id ?: "", -1, SQLITE_STATIC) &&
        !sqlite3_bind_text(q, 4, p->provider, -1, SQLITE_STATIC) &&
        !sqlite3_bind_text(q, 5, base, -1, SQLITE_STATIC) &&
        !sqlite3_bind_text(q, 6, host, (int)strcspn(host, "/"), SQLITE_STATIC) &&
        !sqlite3_bind_text(q, 7, p->model, -1, SQLITE_STATIC) &&
        !sqlite3_bind_text(q, 8, info->summary ? "compaction" : "agent", -1, SQLITE_STATIC) &&
        !sqlite3_bind_int64(q, 9, u->prompt_tokens) && !sqlite3_bind_int64(q, 10, u->completion_tokens) &&
        !sqlite3_bind_int64(q, 11, u->total_tokens) && !sqlite3_bind_int64(q, 12, u->cached_tokens) &&
        !sqlite3_bind_int64(q, 13, u->cache_write_tokens) && !sqlite3_bind_int64(q, 14, info->duration_ms) &&
        !sqlite3_bind_text(q, 15, u->currency ?: "", -1, SQLITE_STATIC) && !sqlite3_bind_int(q, 16, priced) &&
        !sqlite3_bind_text(q, 17, priced ? "catalog" : "", -1, SQLITE_STATIC) &&
        !sqlite3_bind_double(q, 18, cost.input) && !sqlite3_bind_double(q, 19, cost.cached) &&
        !sqlite3_bind_double(q, 20, cost.cache_write) && !sqlite3_bind_double(q, 21, cost.output) &&
        !sqlite3_bind_double(q, 22, u->cost) && sqlite3_step(q) == SQLITE_DONE;
    sqlite3_finalize(q);
    if (!ok) fprintf(stderr, "state: cannot save usage\n");
    if (info->topic && !info->summary && u->present && !save_context(s, info, run, stamp))
        fprintf(stderr, "state: cannot save topic context\n");
}
