#ifndef MORPH_RUNTIME_H
#define MORPH_RUNTIME_H
#include "morph.h"

// Trusted storage. A missing topic returns true with *json == NULL.
// load returns malloc memory. save must replace the whole record atomically.
// Different topics may access the store concurrently.
typedef struct {
    void *data;
    bool (*load)(void *data, const char *topic, char **json);
    bool (*save)(void *data, const char *topic, const char *json);
    // Event stores reconstruct history on load and need no snapshot save.
    bool (*event)(void *data, const char *type, const char *task_json);
    // Optional JSON array of recent topic IDs, newest first. Caller frees the result.
    char *(*topics)(void *data);
    // Optional topic metadata as JSON. A missing or deleted topic returns NULL.
    char *(*topic)(void *data, const char *id);
    // Optional private approval store. Create only if absent, consume only
    // when the entire record matches. Never publish these snapshots as events.
    // Return 1 on success, 0 on a stale claim, -1 on storage errors.
    int (*approval)(void *data, const char *topic, const char *record, bool consume);
    bool (*recover)(void *data, void *ctx, bool (*visit)(void *, const char *, const char *));
    // Workspace attachments are absolute paths. A missing attachment reads as NULL.
    bool (*load_workspace)(void *, const char *, char **);
    // NULL topic records a recent use only. NULL path removes the attachment.
    bool (*save_workspace)(void *, const char *, const char *);
} morph_store;

typedef struct morph_runtime morph_runtime;
// Engine and store data must outlive the runtime. Engine callbacks must be thread safe.
morph_runtime *morph_runtime_new(morph_engine *, const morph_store *, unsigned workers);
// Stop external callers before destruction. Queued work is discarded and active runs cancelled.
void morph_runtime_free(morph_runtime *);
// Returned strings belong to the caller. NULL topic creates a new conversation.
// The timeout starts on dispatch, zero uses the engine default.
char *morph_submit(morph_runtime *, const char *topic, const char *text, int timeout_ms);
char *morph_replace(morph_runtime *, const char *topic, const char *id, const char *text, int timeout_ms);
// wait blocks until approval is needed or execution ends. Retains at most 256 task records.
char *morph_task_json(morph_runtime *, const char *id, bool wait);
// Accepted text is appended before the next model step, including after a final response.
bool morph_task_steer(morph_runtime *, const char *id, const char *text);
bool morph_task_stop(morph_runtime *, const char *id);
bool morph_topic_stop(morph_runtime *, const char *id);
char *morph_settings_json(morph_runtime *, bool workspace);
// NULL title deletes an idle topic. Returns an HTTP status and optional owned JSON.
int morph_change_topic(morph_runtime *, const char *id, const char *title, char **out);
char *morph_topic_json(morph_runtime *, const char *id);
char *morph_activity_json(morph_runtime *);
char *morph_page_json(morph_runtime *, bool topics, const char *topic_id, const char *status, size_t limit,
                      const char *cursor);
char *morph_notifications_json(morph_runtime *);
char *morph_approvals_json(morph_runtime *, const char *id);
char *morph_decide(morph_runtime *, const char *approval_id, bool approve);
#endif
