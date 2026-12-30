#ifndef MORPH_TRANSPORT_H
#define MORPH_TRANSPORT_H
#include "internal.h"
typedef struct {
    int fd;
    pid_t pid;
    char buffer[8192];
    size_t pos, end;
} channel;
typedef struct {
    morph_run *run;
    long deadline;
} limit;
bool channel_launch(channel *, char **argv, V *env);
bool channel_start(channel *, V *config);
void channel_stop(channel *);
bool send_text(channel *, limit, const char *);
char *read_line(channel *, limit, bool *eof);
bool append_text(char **, size_t *, const char *, size_t);
char *download_text(const char *, int, int);
char *curl_bytes(channel *, limit, size_t, size_t *);
char *curl_response(channel *, limit, size_t);
bool curl_header(channel *, limit, const char *, const char *);
bool curl_option(channel *, limit, const char *, const char *);
#endif
