#ifndef MORPH_SQLITE_H
#define MORPH_SQLITE_H
#include "morph_runtime.h"
// Use a dedicated private file. Close only after the runtime is destroyed.
bool morph_sqlite_open(morph_store *store, const char *path);
void morph_sqlite_close(morph_store *store);
// The state owns the persona strings and callbacks. Close after the engine and runtime.
typedef struct morph_state morph_state;
morph_state *morph_state_open(const char *root);
void morph_state_close(morph_state *);
bool morph_state_bind(morph_state *, morph_config *, morph_store *);
// Caller frees the returned JSON. Omit the key when overriding the profile endpoint.
char *morph_state_config(morph_state *, const char *profile, bool include_key);
char *morph_state_heartbeat(morph_state *);
bool morph_state_install_memory(morph_engine *, morph_state *);
#endif
