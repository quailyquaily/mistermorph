#ifndef MORPH_MCP_H
#define MORPH_MCP_H
#include "internal.h"
typedef yyjson_val V;
typedef struct mcp_tool mcp_tool;
typedef struct mcp_server {
    struct mcp_server *next;
    pthread_mutex_t lock;
    V *config;
    const char *name, *url;
    mcp_tool *tools;
    uint64_t id;
    char version[16], session[1025];
    int fd;
    bool sse;
    pid_t pid;
    char buffer[8192];
    size_t pos, end;
} server;

// Discovery has its own deadline. Tool calls use the caller's cancellation pipe.
typedef struct {
    morph_run *run;
    long deadline;
} limit;

const char *mcp_string(V *obj, const char *key);
bool mcp_start(server *s);
void mcp_stop(server *s);
bool mcp_send(server *s, limit l, const char *json);
char *mcp_receive(server *s, limit l);
#endif
