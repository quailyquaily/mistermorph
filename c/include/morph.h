#ifndef MORPH_H
#define MORPH_H
#include <chacha/chacha.h>

typedef struct morph_engine morph_engine;
typedef struct morph_run morph_run;
typedef enum { MORPH_DONE, MORPH_PENDING, MORPH_ERROR, MORPH_CANCELLED, MORPH_LIMIT } morph_status;
typedef enum { MORPH_DENY, MORPH_ALLOW, MORPH_ASK } morph_decision;

// Configuration and tool definitions are borrowed until engine destruction.
// Callbacks receive borrowed strings. execute, rewrite and redact return malloc
// strings. NULL means failure. Parallel tools must be thread safe.
typedef struct {
    chacha_tool definition;
    char *(*execute)(morph_run *, const char *arguments, void *data);
    void *data;
    bool parallel, child_visible;
} morph_tool;

typedef struct {
    double input, cached, cache_write, output;
} morph_cost;

// Uses Chacha's catalog. Returns false when the selected rate is unknown.
bool morph_estimate(const char *provider, const char *model, const chacha_usage *, morph_cost *);

typedef struct {
    chacha_config_view profile;
    const chacha_usage *usage;
    const char *task_id, *topic;
    uint64_t run_id;
    long duration_ms;
    int window;
    bool summary;
} morph_request_info;

// Optional lifecycle observer. Fields are borrowed for the duration of the call.
// The observer may run concurrently. Treat tool arguments and skill text as private.
typedef enum { MORPH_DEBUG, MORPH_INFO, MORPH_WARN, MORPH_ERR } morph_level;
typedef struct {
    morph_level level;
    const char *event, *file;
    int line;
    const char *task_id, *model, *provider, *tool, *params, *skill, *content, *thought, *error, *source,
        *listen;
    uint64_t run_id, step, tokens;
    long duration_ms;
    size_t messages;
    int http_status, attempt;
} morph_event;

typedef struct {
    chacha_config model, fallback;
    void (*log)(void *, const morph_event *);
    void *log_data;
    const char *system, *directory, *cache_key;
    const char *fetch_origin, *search_url;
    const char *acp_config, *subscription_token;
    // system overrides the entire generated prompt. The other fields configure its inputs.
    const char *persona_dir, *identity, *soul;
    const char *const *skill_roots, *const *skills;
    size_t skill_root_count, skill_count;
    const double *temperature;
    int output_reserve;
    void *observer;
    void (*after_step)(void *, morph_run *, uint64_t step);
    void (*inspect)(void *, const chacha_request *, bool summary);
    void (*checkpoint)(void *, const char *snapshot);
    void (*usage)(void *, const char *model, const chacha_usage *);
    void (*report)(void *, const morph_request_info *);
    void *report_data;
    int steps, timeout_ms, retries, context_tokens, max_depth;
    int parse_retries, token_budget, repeat_limit;
    bool files, shell, workers, plan, powershell, coder;
    void *data;
    int (*stream)(void *, const chacha_event *);
    char *(*rewrite)(void *, const char *name, const char *arguments);
    morph_decision (*guard)(void *, const char *name, const char *arguments);
    char *(*redact)(void *, const char *name, const char *output);
    // Atomically consume one approval bound to the exact pending JSON.
    // This must also reject replay across restored runs.
    bool (*claim)(void *, const char *pending_json);
} morph_config;

morph_engine *morph_new(const morph_config *);
bool morph_register(morph_engine *, morph_tool);
// Load trusted JSON server definitions and discover tools before starting runs.
// The task selects on-demand servers. On failure destroy the engine.
bool morph_mcp_load(morph_engine *, const char *file, const char *task, char *error, size_t capacity);
void morph_free(morph_engine *);

// Register tools before starting runs. One driver per run. Only cancel,
// remaining_ms and steer may be called concurrently with execute.
morph_run *morph_start(morph_engine *, const char *task);
// Append an ordered user segment before execution. The SDK represents each
// segment as a separate user message with at most one image.
bool morph_append(morph_run *, const chacha_message *segment);
morph_status morph_execute(morph_run *);
bool morph_steer(morph_run *, const char *message);
void morph_cancel(morph_run *);
int morph_remaining_ms(morph_run *);
const char *morph_output(morph_run *);
uint64_t morph_tokens(morph_run *);
// Trusted private snapshots only. Caller frees snapshot and pending JSON.
char *morph_snapshot(morph_run *);
morph_run *morph_restore(morph_engine *, const char *snapshot);
char *morph_pending(morph_run *);
morph_status morph_resume(morph_run *, bool approve);
void morph_run_free(morph_run *);
#endif
