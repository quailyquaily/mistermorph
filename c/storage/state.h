#ifndef MORPH_STATE_H
#define MORPH_STATE_H
#include "internal.h"
#include "morph_sqlite.h"
#include <sqlite3.h>

struct morph_state {
    sqlite3 *agent, *journal, *memory, *usage;
    char *identity, *soul;
};
sqlite3 *open_agent_config(const char *);
bool store_pairing_code(const char *root, char code[44], char rid[65], bool rotate);
char *sqlite_topic_ids(sqlite3 *, const char *);
int sql_scalar(sqlite3 *, const char *);
bool replace_settings(sqlite3 *, J *);
bool import_segments(sqlite3 *, const char *, bool);
bool sql_exec(sqlite3 *, const char *);
int64_t utc_now(char stamp[32]);
bool record_id(char id[41], const char *);
bool replay_event(yyjson_mut_doc *, J *, strmap *, V *);
char *journal_topic(void *, const char *);
bool journal_load(void *, const char *, char **);
bool journal_event(void *, const char *, const char *);
void record_usage(void *, const morph_request_info *);
bool read_identity(morph_state *, morph_config *);
const char *memory_rule(V *, const char *, bool);
bool save_context(morph_state *, const morph_request_info *, const char *, const char *);
void *raw_deflate(const char *, size_t *);
char *raw_inflate(const void *, size_t);
char *index_text(const char *, const char *, V *);
char *recall_memory(void *, const char *);
char *memory_search(morph_run *, const char *, void *);
char *search_events(morph_state *, const char *, const char *, const char *, const char *, const char *, int,
                    bool);
char *journal_search(morph_run *, const char *, void *);
char *journal_read(morph_run *, const char *, void *);
#endif
