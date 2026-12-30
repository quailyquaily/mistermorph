#ifndef MORPH_RUNTIME_INTERNAL_H
#define MORPH_RUNTIME_INTERNAL_H
#include "session.h"

enum { TASK_CAP = 256 };
typedef struct task task;
typedef struct {
    session chat;
    task *head, *tail;
    time_t created, updated;
    context_usage usage;
    size_t records;
} topic;
typedef enum { QUEUED, RUNNING, PENDING, DONE, FAILED, CANCELED } state;

struct task {
    task *next, *following;
    topic *owner;
    char id[32], approval[32], *text, *output, *checkpoint;
    time_t created, paused;
    state status;
    int timeout, remaining, decision;
    unsigned readers;
    bool cancel, committing;
    context_usage usage;
    morph_run *run;
};

struct morph_runtime {
    morph_engine *engine;
    char *workspace;
    int workspace_root;
    morph_store store;
    pthread_mutex_t lock;
    pthread_cond_t changed;
    unsigned nworkers;
    bool closing;
    task *first, *last;
    size_t count;
    strmap by_topic;
    topic **topics;
    size_t n, capacity;
    pthread_t workers[];
};

void runtime_forget_topic(morph_runtime *, topic *);
bool runtime_record(morph_runtime *, task *, state, const char *);
task *runtime_find_task(morph_runtime *, const char *id);
#endif
