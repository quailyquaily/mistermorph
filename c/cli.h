#ifndef MORPH_CLI_H
#define MORPH_CLI_H
#include "morph_runtime.h"
#include <yyjson.h>
#include <stdio.h>
typedef struct {
    const char *level, *format;
    int source, thoughts, params, skills;
    int thought_chars, json_bytes, string_chars, skill_chars;
    const char **redact;
    size_t nredact;
    morph_level threshold;
    bool json, tui;
    char activity[96];
    char *dir;
    int64_t max_age;
    char day[11];
    FILE *file;
} log_options;

typedef struct {
    morph_config cfg;
    yyjson_val *settings;
    struct morph_state *state;
    struct scheduler *scheduler;
    const char *command, *config_error, *config, *state_dir, *db, *mcp, *topic, *profile, *remote;
    char *task, *token_file;
    const char *args[2], *dest;
    int nargs, max_bytes, skip_count;
    const char **skip;
    bool unset, set_default, dry_run, yes, skip_existing, clean, json, no_descriptions;
    const char *relay_url, *registration, *server_token;
    int port, concurrency, cold_days, bus_days;
    int64_t retention_ms;
    double ratio;
    bool force, profile_startup, listen_set;
    const char *password, *password_hash, *console_user;
    char updated_hash[64];
    log_options log;
    int64_t ttl;
    long started;
    const char *listen, *relay_token, *static_dir, *base_path;
    bool memory, verbose, heartbeat, persist_tasks;
    bool restart;
    bool skills_enabled, interactive, inspect_prompt, inspect_request;
    const char **roots, **skills;
} cli_options;
void scheduler_tick(morph_runtime *, cli_options *, bool);
int scheduler_route(morph_runtime *, const cli_options *, const char *, const char *, const char *, char **);
int log_choice(const char *kind, const char *value);
const char *configure_log(cli_options *, yyjson_doc *);
void log_event(void *, const morph_event *);
#define CLI_LOG(o, severity, name, ...)                                                                      \
    log_event(                                                                                               \
        &(o)->log,                                                                                           \
        &(morph_event){.level = severity, .event = name, .file = __FILE__, .line = __LINE__, __VA_ARGS__})
bool validate_name(yyjson_mut_doc *, yyjson_mut_val *);
bool trim_task(char *);
enum { CLI_NATIVE = -1, CLI_GO = -2 };
int parse_cli(cli_options *, int argc, char **argv);
void cli_defaults(cli_options *);
int duration_ms(const char *);
int64_t duration_limit(const char *, int64_t);
bool valid_relay_url(const char *base);
bool remote_valid(const char *base);
typedef struct paired paired;
paired *connect_endpoint(const char *, const char *);
void pair_close(paired *);
typedef struct endpoint endpoint;
endpoint *endpoint_start(cli_options *, morph_runtime *);
void endpoint_stop(endpoint *);
int pairing_api(endpoint *, bool, const char *, char **);
yyjson_mut_doc *console_registry(const cli_options *, const char *, char **);
bool console_save(const char *, yyjson_mut_val *);
int console_upgrade(int, const char *, const char *);
int console_tick(morph_runtime *);
#define LOCAL_ENDPOINT "ep_console_local"
bool decode_component(char *);
int console_update_check(char *, char **);
int console_logs(const cli_options *, char *, char **);
int console_proxy(int, morph_runtime *, cli_options *, const char *, char *, const char *, size_t, char **);
void bind_profiles(morph_engine *, cli_options *);
bool install_skill_tools(morph_engine *);
bool install_image_tools(morph_engine *, cli_options *);
bool install_state_tools(morph_engine *, cli_options *);
char *run_code(morph_run *, const char *, void *);
int console_state(const cli_options *, const char *, char *, const char *, char **);
bool console_hash_password(const char *, char[64]);
int endpoint_preferences(const cli_options *, yyjson_mut_doc *, yyjson_mut_val *, yyjson_val *, int);
int console_settings(const cli_options *, bool, yyjson_val *, const char *, char **);
int console_preferences(cli_options *, const char *, const char *, const char *, char **, bool *);
int console_admin(morph_runtime *, const cli_options *, bool, char *, const char *, char **);
bool random_hex_32(char out[65]);
bool send_all(int, const void *, size_t);
int upload_form(morph_runtime *, bool, const char *, size_t, char **);
int voice_route(morph_runtime *, bool, bool, const char *, size_t, const char *, char **);
int runtime_directory(morph_runtime *, const char *);
int endpoint_route(morph_runtime *, cli_options *, const char *, char *, const char *, char **);
int request_restart(morph_runtime *, cli_options *, const char *, char **);

void preview_close(void);
int console_asset(int, const cli_options *, char *, bool);
void console_oauth_stop(void);
int console_oauth(const cli_options *, bool, const char *, const char *, char **);
int console_api(int, morph_runtime *, endpoint *, cli_options *, const char *, const char *, const char *,
                char *, const char *, size_t, char **);
int topic_change_route(morph_runtime *, const char *, char *, const char *, char **);
int runtime_route(morph_runtime *, bool, char *, const char *, char **);
bool paired_resource(const char *, const char *);
int endpoint_request(paired *, const char *, const char *, const char *, char **);
yyjson_doc *remote_api(paired *, const char *, const char *, const char *);
yyjson_doc *remote_task(paired *session, const char *base, const char *id, const char *topic,
                        const char *text, bool stop);
int relay_serve(cli_options *);
int state_files(cli_options *);
int compact_state(const cli_options *);
int snapshot(const cli_options *);
int stop_console(const cli_options *);
int serve(morph_runtime *rt, cli_options *o, const char *token);
bool install_owner_tools(morph_engine *, cli_options *, bool);
bool configure(cli_options *, yyjson_doc *);
char *read_document(const char *);
yyjson_doc *read_config(const char *path);
yyjson_mut_val *parse_value(yyjson_mut_doc *doc, const char *input);
char *encode_config(yyjson_mut_val *root, bool json);
char *state_path(const cli_options *, const char *);
bool ensure_directory(const char *);
bool write_atomic(const char *, const char *, int);
char *resolve_state_root(const cli_options *, yyjson_doc *);
yyjson_doc *load_settings(const char *, bool *, int *);
const char *profile_field(const char *path);
bool patch_settings(const char *, const char *, yyjson_val *, const char *actor, int expected);
bool load_paired_endpoints(struct morph_state *, yyjson_mut_doc **);
bool save_paired_endpoints(const char *, yyjson_mut_val *, int);
bool save_settings(const char *, yyjson_mut_val *);
typedef struct {
    const char *name, *data;
} skill_file;
extern const skill_file skill_files[];
extern const char update_platform[], update_channel[], update_base[];
extern const char console_commands_json[], console_credits_json[], console_models_json[];
extern const char *const oauth_models[];
extern const char default_soul[];
bool install_state(const char *, const char *);
int install_skills(cli_options *);
int skill_store(morph_engine *, char **);
int console_skills(const morph_config *, bool, const char *, char *, const char *, char **);
enum directory_view { SKILL_FILES, WORKSPACE_TREE, WORKSPACE_DIRS };
int directory_entries(int, const char *, enum directory_view, bool, yyjson_mut_doc *, yyjson_mut_val *);
bool write_atomic_at(int, const char *, const char *, int);
int console_model_check(const cli_options *, bool, const char *, char **);
int benchmark(cli_options *, yyjson_doc *);
int admin_command(cli_options *);
#endif
