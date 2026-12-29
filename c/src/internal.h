#ifndef MORPH_INTERNAL_H
#define MORPH_INTERNAL_H
#include "morph.h"
#include <yyjson.h>
#include <pthread.h>
#include <stdlib.h>
#include <string.h>
#include <stdio.h>
#include <unistd.h>
#include <poll.h>
#include <fcntl.h>
#include <time.h>

typedef yyjson_mut_val J;
#define get yyjson_mut_obj_get
#define at yyjson_mut_arr_get
#define count yyjson_mut_arr_size
#define each yyjson_mut_arr_foreach
#define eq(a, b) (strcmp((a), (b)) == 0)

struct morph_engine {
    morph_config cfg;
    morph_tool *tools;
    size_t n;
    int dir;
    struct mcp_server *servers;
    yyjson_doc *mcp_config;
};
struct morph_run {
    morph_engine *engine;
    yyjson_mut_doc *doc;
    J *state, *history;
    int wake[2], depth;
    long deadline;
    pthread_mutex_t lock;
    char *steer;
    bool finished, waiting;
    morph_status status;
    char error[256];
};

long now_ms(void);
const char *str(J *, const char *);
void put(morph_run *, J *, const char *, const char *);
void number(morph_run *, J *, const char *, uint64_t);
J *message(morph_run *, const char *, const char *);
bool drain_steer(morph_run *, bool finish);
bool install_tools(morph_engine *);
bool visible(morph_run *, morph_tool *);
bool dispatch(morph_run *, int decision);
chacha_result *summarize(morph_run *, J *history);
bool compact(morph_run *, bool force);
bool ask_model(morph_run *);
void mcp_close_all(morph_engine *e);
pid_t start_process(int dir, char **argv, char **env, int input, int output, bool merge_err);
int stop_process(pid_t pid, bool reaped, int status);
char *run_shell(morph_run *, const char *);
#endif
