#ifndef MORPH_MCP_H
#define MORPH_MCP_H
#include "transport.h"
typedef struct mcp_tool mcp_tool;
typedef struct mcp_server {
    struct mcp_server *next;
    pthread_mutex_t lock;
    V *config;
    const char *name, *url;
    mcp_tool *tools;
    uint64_t id;
    char version[16], session[1025];
    channel io;
    bool sse;
} server;

bool mcp_send(server *s, limit l, const char *json);
char *mcp_receive(server *s, limit l);
#endif
