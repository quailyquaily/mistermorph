#ifndef MORPH_PAIR_H
#define MORPH_PAIR_H
#include "websocket.h"
#include <mbedtls/gcm.h>
struct paired {
    uint32_t request;
    ws_client *socket;
    mbedtls_gcm_context send, receive;
    uint64_t next, highest, window[1024];
};
bool generate_code(char code[44]);
bool routing_id(const char *code, char id[65]);
bool pair_start(paired *, ws_client *, const char *code, bool host);
void pair_close(paired *);
bool pair_send(paired *, const char *header, const char *body, size_t size);
yyjson_doc *pair_recv(paired *, char **body, size_t *size);
#endif
