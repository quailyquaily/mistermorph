#ifndef MORPH_INTERNAL_H
#define MORPH_INTERNAL_H
#include "morph.h"
#include "collections.h"
#include <yyjson.h>
#include <pthread.h>
#include <stdlib.h>
#include <string.h>
#include <stdio.h>
#include <unistd.h>
#include <poll.h>
#include <fcntl.h>
#include <time.h>

typedef yyjson_mut_val J;
typedef yyjson_val V;
const char *json_string(V *, const char *);
bool denied_path(V *, const char *, const char *);
bool workspace_create(int, const char *, const void *, size_t);
int workspace_open(int, const char *, int);
bool schedule_due(const char *, const char *, const char *, time_t);
bool cron_matches(const char *, const struct tm *);
bool change_value(yyjson_mut_doc *, yyjson_mut_val *, const char *, yyjson_mut_val *, bool,
                  yyjson_mut_val **);
const char *main_profile(V *route);
#define get yyjson_mut_obj_get
#define at yyjson_mut_arr_get
#define count(array) yyjson_mut_arr_size(array)
#define each yyjson_mut_arr_foreach
#define eq(a, b) (strcmp((a), (b)) == 0)

typedef struct skill {
    char *id, *path, *body, *meta;
    const char *name, *description, *profiles;
    size_t rank;
    bool root_skill;
} skill;

struct morph_engine {
    morph_config cfg;
    morph_tool *tools;
    size_t n, tool_capacity;
    strmap tool_index;
    int dir;
    struct skill *catalog;
    size_t skill_count, skill_capacity;
    strmap skill_index;
    struct mcp_server *servers;
    yyjson_doc *mcp_config;
    yyjson_doc *acp_config;
    V *profiles, *settings;
    char *(*recall)(void *, const char *);
    void *recall_data;
    const char *image_profile;
    bool (*load_profile)(chacha_config *, V *, bool);
};
typedef struct {
    uint64_t input;
    int window;
    bool estimated;
} context_usage;

struct morph_run {
    // The worker publishes only this snapshot under lock, never its mutable history.
    context_usage usage;
    size_t history_bytes; // Measured during compaction for the next model request.
    char *preview;
    size_t preview_len, preview_cap;
    morph_engine *engine;
    bool automated, private_registry, owns_dir;
    morph_run *shell_observer, *web_observer; // Borrowed until the parent joins this child.
    int dir;
    struct morph_runtime *runtime;
    struct acp_client **acp, **coder;
    uint64_t child_tokens;
    yyjson_mut_doc *doc;
    J *state, *history;
    int wake[2], depth;
    long deadline;
    pthread_mutex_t lock;
    char *steer;
    const char *task_id, *topic;
    chacha_config selected;
    const char *profile_name;
    V *allowed_tools; // Borrowed for synchronous spawn only.
    bool finished, waiting, managed;
    morph_status status;
    char error[256];
};

#define RUN_LOG(run, severity, name, ...)                                                                    \
    do {                                                                                                     \
        const morph_config *lc = &(run)->engine->cfg;                                                        \
        if (lc->log)                                                                                         \
            lc->log(lc->log_data, &(morph_event){.level = (severity),                                        \
                                                 .event = (name),                                            \
                                                 .file = __FILE__,                                           \
                                                 .line = __LINE__,                                           \
                                                 .task_id = (run)->task_id,                                  \
                                                 .run_id = yyjson_mut_get_uint(get((run)->state, "id")),     \
                                                 .step = yyjson_mut_get_uint(get((run)->state, "steps")),    \
                                                 __VA_ARGS__});                                              \
    } while (0)

long now_ms(void);
const char *str(J *, const char *);
void put(morph_run *, J *, const char *, const char *);
void number(morph_run *, J *, const char *, uint64_t);
J *message(morph_run *, const char *, const char *);
unsigned loop_blocked(morph_run *, const char *, const char *);
void loop_observe(morph_run *, const char *, const char *, const char *);
void preview_text(morph_run *, const char *, size_t);
bool drain_steer(morph_run *, bool finish);
bool discover_skills(morph_engine *);
void free_skills(morph_engine *);
char *system_prompt(morph_run *, const char *task);
char *skill_read(morph_run *, const char *path);
bool task_ref(const char *task, const char *prefix, const char *name);
enum { DIRECTORY_DEPTH = 32 };
#define SKILL_ROOT "file_state_dir/skills/"
bool web_endpoint(const char *, bool origin);
char *web_tool(morph_run *, const char *, void *);
bool install_tools(morph_engine *);
bool visible(morph_run *, morph_tool *);
bool dispatch(morph_run *, int decision);
chacha_result *auxiliary_request(morph_run *, J *history, const char *model, const char *purpose);
int context_window(int, const char *, const char *);
bool compact(morph_run *, bool force);
bool ask_model(morph_run *);
bool acp_prompt(morph_run *);
void acp_close(struct acp_client *);
// Takes ownership even on failure.
bool mcp_for_task(morph_run *, const char *);
bool mcp_load_doc(morph_engine *, yyjson_doc *, const char *, char *, size_t);
void mcp_close_all(morph_engine *e);
pid_t start_process(int dir, char **argv, char **env, int input, int output, bool merge_err);
int stop_process(pid_t pid, bool reaped, int status);
char *acp_coder(morph_run *, const char *, const char *, int);
char *subtask_result(const char *, const char *, const char *, bool);
char *run_shell(morph_run *, const char *, V *);
void tool_schemas(yyjson_mut_doc *, J *);
bool register_builtin(morph_engine *, const char *, char *(*)(morph_run *, const char *, void *), void *,
                      bool, bool);
morph_tool *lookup_tool(morph_run *, const char *);
char *create_plan(morph_run *, V *);
#endif
