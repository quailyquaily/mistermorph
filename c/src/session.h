#ifndef MORPH_SESSION_H
#define MORPH_SESSION_H
#include "internal.h"
#include "morph_runtime.h"

typedef struct {
    char *id, *history;
    bool loaded;
    struct acp_client *acp, *coder;
} session;
morph_run *session_start(session *, morph_engine *, const morph_store *, const char *);
bool session_commit(session *, const morph_store *, morph_run *);
#endif
