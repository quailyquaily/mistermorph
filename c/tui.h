#ifndef MORPH_TUI_H
#define MORPH_TUI_H
#include "cli.h"

typedef struct {
    const char *model;
    char *history[64], *draft;
    size_t history_count;
    long started, refresh;
    char context[96];
    struct editor *active;
    bool stop;
} chat_ui;

char *tui_input(chat_ui *, const char *topic);
char *tui_progress(chat_ui *, log_options *, yyjson_val *);
void tui_steered(chat_ui *, const char *, bool);
void tui_answer(chat_ui *, const char *text, bool failed);
char *tui_topics(chat_ui *, morph_runtime *, paired *, const char *, const char *, const char *);
void tui_context(chat_ui *, yyjson_val *);
#endif
