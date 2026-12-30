#include "tui.h"
#include "src/internal.h"
#include <sys/ioctl.h>
#include <termios.h>
#include <wchar.h>

// Keep the transcript in terminal scrollback. Only the editor and status
// line are redrawn, so ordinary terminal selection and search still work.
enum { INPUT_LIMIT = 65536 };
typedef struct editor {
    struct termios saved;
    const char *context;
    bool running;
    char text[INPUT_LIMIT + 1];
    size_t length, cursor;
    int above;
    long quit;
    bool paste, overflow;
} editor;

static const char *commands[] = {"/help", "/status", "/new", "/topics", "/clear", "/exit"};

static size_t previous(const char *s, size_t pos) {
    if (pos)
        while (--pos && (s[pos] & 0xc0) == 0x80) {
        }
    return pos;
}

static size_t next_char(const char *s, size_t pos) {
    if (s[pos])
        while ((s[++pos] & 0xc0) == 0x80) {
        }
    return pos;
}

static void plain(const char *s) {
    for (; *s; s++) {
        unsigned char c = *s;
        if (c == '\n' || c == '\t' || (c >= 32 && c != 127)) putchar(c);
    }
}

static void erase(editor *e) {
    putchar('\r');
    if (e->above) printf("\033[%dA", e->above);
    e->above = 0;
    fputs("\033[J", stdout);
}

// Draw only the tail during generation. The completed reply is printed once
// into scrollback. Wrap wide characters explicitly so erase() can undo it.
static int preview(const char *s, int width, int rows) {
    if (!s || !*s || rows <= 0) return 0;
    size_t len = strlen(s), start = len;
    int col = 0, n = 1;
    while (start) {
        size_t i = previous(s, start);
        wchar_t c;
        int w = mbrtowc(&c, s + i, len - i, &(mbstate_t){0}) > 4 ? 1 : wcwidth(c);
        if (w < 0) w = 1;
        if (s[i] == '\n' || col + w > width) {
            if (++n > rows) break;
            col = 0;
        }
        if (s[i] != '\n') col += w;
        start = i;
    }
    col = 0;
    n = 1;
    fputs("\033[32m", stdout);
    for (size_t i = start; i < len;) {
        size_t next = next_char(s, i);
        wchar_t c;
        int w = mbrtowc(&c, s + i, len - i, &(mbstate_t){0}) > 4 ? -1 : wcwidth(c);
        if (s[i] == '\n' || col + w > width) {
            putchar('\n');
            n++;
            col = 0;
        }
        if (w >= 0) {
            fwrite(s + i, 1, next - i, stdout);
            col += w;
        }
        i = next;
    }
    fputs("\033[0m\n", stdout);
    return n;
}

static void draw(editor *e, const char *partial, const char *status) {
    struct winsize size = {0};
    ioctl(STDOUT_FILENO, TIOCGWINSZ, &size);
    int width = (size.ws_col ?: 80) - 3, rows = (size.ws_row ?: 24) - 3;
    if (width < 2) width = 2;
    if (rows < 1) rows = 1;
    int room = rows;
    if (e->running && rows > 3) rows = 3;
    if (rows > 10) rows = 10;
    size_t lines[INPUT_LIMIT + 2], n = 1;
    lines[0] = 0;
    int x = 0, col = 0;
    size_t row = 0;
    for (size_t i = 0; i < e->length;) {
        wchar_t c;
        int w = mbrtowc(&c, e->text + i, e->length - i, &(mbstate_t){0}) > 4 ? 1 : wcwidth(c);
        if (w < 0) w = 1;
        if (e->text[i] != '\n' && x + w > width) {
            lines[n++] = i;
            x = 0;
        }
        if (i == e->cursor) {
            row = n - 1;
            col = x;
        }
        if (e->text[i] == '\n') {
            lines[n++] = i + 1;
            x = 0;
        } else
            x += w;
        i = next_char(e->text, i);
    }
    if (e->cursor == e->length) {
        row = n - 1;
        col = x;
    }
    size_t first = row >= (size_t)rows ? row - rows + 1 : 0;
    size_t last = n < first + rows ? n : first + rows;
    erase(e);
    int extra = preview(partial, width, room > rows ? (room - rows > 8 ? 8 : room - rows) : 0);
    for (size_t i = first; i < last; i++) {
        size_t end = i + 1 < n ? lines[i + 1] : e->length;
        if (end && e->text[end - 1] == '\n') end--;
        fputs(i ? "  " : "\033[1;36m❯ \033[0m", stdout);
        if (end > lines[i]) fwrite(e->text + lines[i], 1, end - lines[i], stdout);
        putchar('\n');
    }
    const char *hint =
        width < 48 ? "Enter send  / commands" : "Enter send   Ctrl+J newline   ↑↓ history   / commands";
    if (e->text[0] == '/') hint = "/help   /status   /topics   /new   /clear   /exit";
    if (status) hint = status;
    if (e->quit) hint = "Ctrl+C again to exit";
    if (e->overflow) hint = "Over 64 KiB · Ctrl+C to discard";
    printf("\033[2m\033[?7l%s%s%s\033[?7h\033[0m\r\033[%zuA\033[%dC", *e->context ? e->context : "",
           *e->context ? "   " : "", hint, last - row, col + 2);
    e->above = extra + row - first;
    fflush(stdout);
}

static int key(void) {
    unsigned char c;
    return read(STDIN_FILENO, &c, 1) == 1 ? c : -1;
}

static void replace(editor *e, const char *text) {
    e->length = e->cursor = strlen(text);
    memcpy(e->text, text, e->length + 1);
}

static void cut(editor *e, size_t a, size_t b) {
    memmove(e->text + a, e->text + b, e->length - b + 1);
    e->length -= b - a;
    e->cursor = a;
}

static bool begin_edit(editor *e, chat_ui *ui) {
    if (tcgetattr(STDIN_FILENO, &e->saved)) return false;
    struct termios mode = e->saved;
    mode.c_lflag &= ~(ECHO | ICANON | IEXTEN);
    mode.c_iflag &= ~(ICRNL | IXON | INLCR);
    mode.c_cc[VINTR] = _POSIX_VDISABLE;
    mode.c_cc[VMIN] = 1;
    mode.c_cc[VTIME] = 0;
    if (tcsetattr(STDIN_FILENO, TCSANOW, &mode)) return false;
    e->context = ui->context;
    fputs("\033[?2004h", stdout);
    return true;
}

static void end_edit(editor *e) {
    erase(e);
    fputs("\033[?2004l", stdout);
    fflush(stdout);
    tcsetattr(STDIN_FILENO, TCSANOW, &e->saved);
}

static bool edit(chat_ui *ui, editor *e) {
    size_t idx = ui->history_count;
    char *draft = NULL;
    bool submit = false;
    if (!e->running) draw(e, NULL, NULL);
    for (;;) {
        struct pollfd ready = {.fd = STDIN_FILENO, .events = POLLIN};
        if (e->running && poll(&ready, 1, 0) <= 0) break;
        int k = key();
        if (k < 0 || (k == 4 && !e->length) || (e->running && k == 3)) {
            ui->stop = e->running;
            break;
        }
        if (k != 3) e->quit = 0;
        if (k == 27) {
            char seq[16] = {0};
            struct pollfd fd = {.fd = STDIN_FILENO, .events = POLLIN};
            for (size_t n = 0; n < sizeof(seq) - 1 && poll(&fd, 1, 40) > 0; n++) {
                int c = key();
                if (c < 0) break;
                seq[n] = c;
                if (n && c >= 64 && c <= 126) break;
            }
            if (eq(seq, "[200~"))
                e->paste = true;
            else if (eq(seq, "[201~"))
                e->paste = false;
            else if (!e->paste) {
                if (eq(seq, "[A") || eq(seq, "[B")) {
                    if (idx == ui->history_count) {
                        free(draft);
                        draft = strdup(e->text);
                    }
                    if (seq[1] == 'A' && idx) idx--;
                    if (seq[1] == 'B' && idx < ui->history_count) idx++;
                    replace(e, idx == ui->history_count ? (draft ?: "") : ui->history[idx]);
                } else if (eq(seq, "[D"))
                    e->cursor = previous(e->text, e->cursor);
                else if (eq(seq, "[C"))
                    e->cursor = next_char(e->text, e->cursor);
                else if (eq(seq, "[H"))
                    e->cursor = 0;
                else if (eq(seq, "[F"))
                    e->cursor = e->length;
                else if (eq(seq, "[3~"))
                    cut(e, e->cursor, next_char(e->text, e->cursor));
                else if (eq(seq, "[13;2u"))
                    k = 10;
            }
        }
        if (e->overflow && k != 3) {
            if (!e->paste && (k == 13 || k == 27)) draw(e, NULL, NULL);
            continue;
        }
        if (k == 13 && !e->paste) {
            submit = true;
            break;
        }
        if (k == 3) {
            if (e->quit && now_ms() < e->quit) break;
            e->quit = e->length ? 0 : now_ms() + 1500;
            replace(e, "");
            e->paste = e->overflow = false;
        } else if (k == 1)
            e->cursor = 0;
        else if (k == 5)
            e->cursor = e->length;
        else if (k == 21)
            cut(e, 0, e->cursor);
        else if (k == 11)
            cut(e, e->cursor, e->length);
        else if (k == 127 || k == 8)
            cut(e, previous(e->text, e->cursor), e->cursor);
        else if (k == 4)
            cut(e, e->cursor, next_char(e->text, e->cursor));
        else if (k == 9 && e->text[0] == '/' && !e->paste) {
            for (size_t i = 0; i < sizeof commands / sizeof *commands; i++)
                if (!strncmp(commands[i], e->text, e->length)) {
                    replace(e, commands[i]);
                    break;
                }
        } else if (k >= 32 || k == 10 || k == 13 || k == 9) {
            if (e->length == INPUT_LIMIT) {
                e->overflow = true;
                if (!e->paste) draw(e, NULL, NULL);
                continue;
            }
            memmove(e->text + e->cursor + 1, e->text + e->cursor, e->length - e->cursor + 1);
            e->text[e->cursor++] = k == 13 ? '\n' : k == 9 ? ' ' : k;
            e->length++;
        }
        if (!e->running && !e->paste && poll(&ready, 1, 0) <= 0) draw(e, NULL, NULL);
    }
    free(draft);
    return submit;
}

char *tui_input(chat_ui *ui, const char *topic) {
    editor e = {0};
    if (!begin_edit(&e, ui)) return NULL;
    if (ui->draft) {
        replace(&e, ui->draft);
        free(ui->draft);
        ui->draft = NULL;
    }
    bool submitted = edit(ui, &e);
    end_edit(&e);
    if (!submitted) return NULL;
    if (!trim_task(e.text)) return strdup("");
    if (eq(e.text, "/exit") || eq(e.text, "/quit")) return NULL;
    if (eq(e.text, "/clear")) {
        fputs("\033[H\033[2J", stdout);
        return strdup("");
    }
    if (eq(e.text, "/status")) {
        fputs("Model  ", stdout);
        plain(ui->model);
        fputs("\nTopic  ", stdout);
        plain(topic ?: "new");
        if (*ui->context) printf("\nContext  %s", ui->context);
        putchar('\n');
        return strdup("");
    }
    if (eq(e.text, "/help") || eq(e.text, "/")) {
        puts("/topics   Browse and resume topics\n/topic switch ID Open a topic by ID\n/topic history Show "
             "recent messages\n/topic delete Delete this topic after confirmation\n/new      Start a new "
             "topic\n/status   Show model and "
             "topic and context usage\n/clear    Clear the screen\n/exit "
             "    Leave chat\nCtrl+J    Insert a newline\nEnter     Steer a running task\nCtrl+C    Clear "
             "input or stop a running task");
        return strdup("");
    }
    if (eq(e.text, "/topics") || !strncmp(e.text, "/topic ", 7)) return strdup(e.text);
    if (!eq(e.text, "/new")) {
        if (ui->history_count == sizeof ui->history / sizeof *ui->history) {
            free(ui->history[0]);
            memmove(ui->history, ui->history + 1, --ui->history_count * sizeof *ui->history);
        }
        char *copy = strdup(e.text);
        if (copy) ui->history[ui->history_count++] = copy;
        fputs("\033[1;36m❯ \033[0m", stdout);
        plain(e.text);
        putchar('\n');
        ui->stop = false;
        ui->started = now_ms();
        ui->refresh = 0;
    }
    return strdup(e.text);
}

void tui_context(chat_ui *ui, V *o) {
    uint64_t used = yyjson_get_uint(yyjson_obj_get(o, "used_input_tokens"));
    uint64_t window = yyjson_get_uint(yyjson_obj_get(o, "context_window_tokens"));
    if (!used && !window) return;
    const char *estimated = yyjson_is_true(yyjson_obj_get(o, "context_estimated")) ? "~" : "";
    if (window)
        snprintf(ui->context, sizeof ui->context, "ctx %s%.0f%% (%llu/%llu)", estimated,
                 100.0 * used / window, (unsigned long long)used, (unsigned long long)window);
    else
        snprintf(ui->context, sizeof ui->context, "ctx %s%llu tokens", estimated, (unsigned long long)used);
}

char *tui_progress(chat_ui *ui, log_options *log, V *snapshot) {
    if (!ui->active) {
        editor *e = calloc(1, sizeof(*e));
        if (!e || !begin_edit(e, ui)) {
            free(e);
            return NULL;
        }
        e->running = true;
        ui->active = e;
    }
    editor *e = ui->active;
    bool entered = edit(ui, e);
    long now = now_ms();
    if (now >= ui->refresh || entered) {
        char line[160];
        ui->refresh = now + 80;
        flockfile(stderr);
        snprintf(line, sizeof line, "%c Running %.1fs  Enter steer  Ctrl+C stop  %.*s",
                 "|/-\\"[(now / 100) % 4], (now - ui->started) / 1000.,
                 (int)strcspn(log->activity, "\r\n\033"), log->activity);
        funlockfile(stderr);
        draw(e, json_string(snapshot, "preview"), line);
    }
    if (!entered || !trim_task(e->text)) {
        if (entered) replace(e, "");
        return NULL;
    }
    char *text = strdup(e->text);
    replace(e, "");
    return text;
}

void tui_steered(chat_ui *ui, const char *text, bool ok) {
    editor *e = ui->active;
    erase(e);
    if (ok) {
        fputs("\033[36m↳ \033[0m", stdout);
        plain(text);
        putchar('\n');
    } else {
        puts("Not accepted. Your draft is preserved.");
        replace(e, text);
    }
    ui->refresh = 0;
    fflush(stdout);
}

void tui_answer(chat_ui *ui, const char *text, bool failed) {
    if (ui->active) {
        end_edit(ui->active);
        if (ui->active->length) ui->draft = strdup(ui->active->text);
        free(ui->active);
        ui->active = NULL;
    }
    fputs(failed ? "\033[33m" : "\033[1;32mMorph\033[0m  ", stdout);
    plain(text);
    fputs("\033[0m\n\n", stdout);
    fflush(stdout);
}

static yyjson_doc *page(morph_runtime *rt, paired *session, const char *remote, const char *topic) {
    if (remote) {
        char path[180];
        if (topic)
            snprintf(path, sizeof path, "tasks?topic_id=%s&limit=10", topic);
        else
            strcpy(path, "topics?limit=200");
        return remote_api(session, remote, path, NULL);
    }
    char *text = morph_page_json(rt, !topic, topic, NULL, topic ? 10 : 200, NULL);
    yyjson_doc *d = text ? yyjson_read(text, strlen(text), 0) : NULL;
    free(text);
    return d;
}

char *tui_topics(chat_ui *ui, morph_runtime *rt, paired *session, const char *remote, const char *current,
                 const char *selected) {
    char *id = NULL;
    if (!selected) {
        yyjson_doc *list = page(rt, session, remote, NULL);
        V *items = yyjson_obj_get(yyjson_doc_get_root(list), "items"), *item;
        size_t i, n;
        yyjson_arr_foreach(items, i, n, item) {
            const char *name = json_string(item, "id") ?: "";
            printf("%c %zu  ", current && eq(current, name) ? '*' : ' ', i + 1);
            plain(name);
            fputs("  ", stdout);
            plain(yyjson_is_true(yyjson_obj_get(item,"title_customized")) ? json_string(item,"title") ?: name : json_string(item,"last_message") ?: json_string(item,"title") ?: "");
            putchar('\n');
        }
        if (!yyjson_arr_size(items))
            puts(list ? "No recent topics." : "Could not load topics.");
        else {
            puts("Enter a topic number or press Enter to return.");
            editor e = {0};
            if (begin_edit(&e, ui)) {
                bool submitted = edit(ui, &e);
                end_edit(&e);
                char *end;
                unsigned long index = strtoul(e.text, &end, 10);
                if (submitted && index && !*end) {
                    const char *name = json_string(yyjson_arr_get(items, index - 1), "id");
                    if (name)
                        id = strdup(name);
                    else
                        puts("Unknown topic.");
                }
            }
        }
        yyjson_doc_free(list);
    } else
        id = strdup(selected);
    if (!id) return NULL;
    if (!*id || strlen(id) > 128 ||
        id[strspn(id, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-")]) {
        puts("Invalid topic ID.");
        free(id);
        return NULL;
    }
    yyjson_doc *history = page(rt, session, remote, id);
    if (!history) {
        puts("Cannot load topic.");
        free(id);
        return NULL;
    }
    ui->context[0] = 0;
    fputs("\033[1mTopic · ", stdout);
    plain(id);
    puts("\033[0m");
    V *tasks = yyjson_obj_get(yyjson_doc_get_root(history), "items");
    for (size_t n = yyjson_arr_size(tasks); n; n--) {
        V *t = yyjson_arr_get(tasks, n - 1);
        if (!eq(json_string(t, "topic_id") ?: "", id)) continue;
        tui_context(ui, t);
        fputs("❯ ", stdout);
        plain(json_string(t, "task") ?: "");
        putchar('\n');
        const char *text = json_string(yyjson_obj_get(yyjson_obj_get(t, "result"), "final"), "output");
        if (text) tui_answer(ui, text, false);
    }
    yyjson_doc_free(history);
    return id;
}
