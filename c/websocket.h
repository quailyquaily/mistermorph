#ifndef MORPH_WEBSOCKET_H
#define MORPH_WEBSOCKET_H
#include "cli.h"
#include <stdatomic.h>
typedef struct ws_client ws_client;
size_t ws_header(unsigned char h[10], int, size_t);
bool ws_accept(char accept[32], const char *key);
ws_client *ws_dial(const char *base, const char *path, const char *token, atomic_bool *stop);
bool ws_replaced(ws_client *);
void ws_close(ws_client *);
bool ws_send(ws_client *, int op, const void *, size_t);
char *ws_receive(ws_client *, int op, size_t *length);
#endif
