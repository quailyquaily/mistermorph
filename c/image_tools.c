#include "cli.h"
#include "src/runtime_internal.h"
#include <sys/mman.h>
#include "src/transport.h"
#include <mbedtls/base64.h>
#include <sys/socket.h>
#include <sys/stat.h>

static const char *image_type(const unsigned char *raw, size_t size) {
    if (size >= 8 && !memcmp(raw, "\x89PNG\r\n\x1a\n", 8)) return "image/png";
    if (size >= 3 && !memcmp(raw, "\xff\xd8\xff", 3)) return "image/jpeg";
    if (size >= 12 && !memcmp(raw, "RIFF", 4) && !memcmp(raw + 8, "WEBP", 4)) return "image/webp";
    return NULL;
}

static char *input_image(int dir, const char *path) {
    int fd = workspace_open(dir, path, O_RDONLY);
    struct stat st;
    char *encoded = NULL;
    if (fd < 0) return NULL;
    if (!fstat(fd, &st) && S_ISREG(st.st_mode) && st.st_nlink == 1 && st.st_size > 0 &&
        st.st_size <= 8 * 1024 * 1024) {
        size_t size = st.st_size, cap = 4 * ((size + 2) / 3) + 64, n;
        unsigned char *raw = malloc(size);
        const char *mime = raw && pread(fd, raw, size, 0) == (ssize_t)size ? image_type(raw, size) : NULL;
        if (mime && (encoded = malloc(cap))) {
            int prefix = snprintf(encoded, cap, "data:%s;base64,", mime);
            if (mbedtls_base64_encode((unsigned char *)encoded + prefix, cap - prefix, &n, raw, size)) {
                free(encoded);
                encoded = NULL;
            }
        }
        free(raw);
    }
    close(fd);
    return encoded;
}

// Curl reads request options on stdin. Binary recordings live only in an anonymous file.
static char *media_request(chacha_config cfg, limit l, const char *resource, const char *body,
                           const char *audio, size_t len, const char *ext, size_t *size) {
    const char *base = cfg.base_url ?: "https://api.openai.com/v1";
    if (!web_endpoint(base, false) || !cfg.api_key || !*cfg.api_key || !cfg.model) return NULL;
    char *url = NULL, *auth = NULL, *raw = NULL, *model = NULL;
    int file = -1;
    channel io = {.fd = -1};
    char *argv[] = {"curl",           "-q",       "-fs", "--proto", "=https", "--globoff",
                    "--max-filesize", "16777216", "-K",  "-",       NULL};
    if (asprintf(&url, "%s%s%s", base, base[strlen(base) - 1] == '/' ? "" : "/", resource) < 0) return NULL;
    if (asprintf(&auth, "Bearer %s", cfg.api_key) < 0) {
        free(url);
        return NULL;
    }
    if (!channel_launch(&io, argv, NULL) || !curl_header(&io, l, "Authorization", auth) ||
        (cfg.ca_file && !curl_option(&io, l, "cacert = ", cfg.ca_file)) ||
        !curl_option(&io, l, "url = ", url))
        goto done;
    if (audio) {
        file = memfd_create("morph-recording", MFD_CLOEXEC);
        if (file < 0 || write(file, audio, len) != (ssize_t)len) goto done;
        char form[128];
        snprintf(form, sizeof form, "file=@/proc/%d/fd/%d;filename=audio.%s", getpid(), file, ext);
        if (asprintf(&model, "model=%s", cfg.model) < 0) {
            model = NULL;
            goto done;
        }
        if (!curl_option(&io, l, "form-string = ", model) || !curl_option(&io, l, "form = ", form)) goto done;
    } else if (!curl_header(&io, l, "Content-Type", "application/json") ||
               !curl_option(&io, l, "data-raw = ", body))
        goto done;
    if (!shutdown(io.fd, SHUT_WR)) raw = curl_bytes(&io, l, 16777216, size);
done:
    channel_stop(&io);
    if (file >= 0) close(file);
    free(url);
    free(auth);
    free(model);
    return raw;
}

int voice_route(morph_runtime *rt, bool speech, bool post, const char *body, size_t bytes,
                const char *filename, char **out) {
    morph_engine *e = rt->engine;
    const char *purpose = speech ? "speech" : "transcription";
    V *llm = yyjson_obj_get(e->settings, "llm"),
      *route = yyjson_obj_get(yyjson_obj_get(llm, "routes"), purpose),
      *settings = yyjson_obj_get(llm, purpose);
    const char *name = route ? main_profile(route) : NULL;
    chacha_config cfg = {0};
    bool ready = name && *name;
    if (ready && eq(name, "default"))
        cfg = e->cfg.model;
    else if (ready)
        ready = e->load_profile && e->load_profile(&cfg, yyjson_obj_get(e->profiles, name), false);
    ready = ready && cfg.model && cfg.api_key && *cfg.api_key &&
            (!cfg.provider || eq(cfg.provider, "openai") || eq(cfg.provider, "openai_resp"));
    if (bytes > 25 * 1024 * 1024) return 413;
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *obj = yyjson_mut_obj(d);
    yyjson_doc *doc = NULL;
    int status = 200;
    char *request = NULL, *raw = NULL, *encoded = NULL;
    if (!post || !ready) {
        yyjson_mut_obj_add_bool(d, obj, "available", ready);
        if (ready) {
            yyjson_mut_obj_add_str(d, obj, "profile", name);
            yyjson_mut_obj_add_str(d, obj, "model", cfg.model);
        } else if (post)
            status = 409;
        goto result;
    }
    status = 400;
    const char *ext = NULL;
    if (speech) {
        doc = yyjson_read(body, strlen(body), 0);
        const char *text = json_string(yyjson_doc_get_root(doc), "text");
        if (!text || !*text || strlen(text) > 16384) goto done;
        J *params = yyjson_mut_obj(d);
        yyjson_mut_obj_add_str(d, params, "model", cfg.model);
        yyjson_mut_obj_add_str(d, params, "input", text);
        const char *voice = json_string(settings, "voice"),
                   *instructions = json_string(settings, "instructions");
        yyjson_mut_obj_add_str(d, params, "voice", voice && *voice ? voice : "alloy");
        if (instructions && *instructions) yyjson_mut_obj_add_str(d, params, "instructions", instructions);
        yyjson_mut_obj_add_str(d, params, "response_format", "mp3");
        request = yyjson_mut_val_write(params, 0, NULL);
        if (!request) goto done;
    } else {
        if (!bytes || !filename) goto done;
        ext = strrchr(filename, '.');
        if (!ext || !ext[1] || strlen(ext) > 9 ||
            ext[1 + strspn(ext + 1, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")])
            goto done;
        ext++;
    }
    size_t size = 0;
    int timeout = duration_ms(json_string(settings, "request_timeout") ?: "60s");
    raw = media_request(cfg, (limit){NULL, now_ms() + (timeout > 0 ? timeout : 60000)},
                        speech ? "audio/speech" : "audio/transcriptions", request, speech ? NULL : body,
                        bytes, ext, &size);
    status = 502;
    if (!raw || !size) goto done;
    if (speech) {
        size_t capacity = 4 * ((size + 2) / 3) + 1, n;
        encoded = calloc(capacity, 1);
        if (!encoded ||
            mbedtls_base64_encode((unsigned char *)encoded, capacity, &n, (unsigned char *)raw, size))
            goto done;
        yyjson_mut_obj_add_str(d, obj, "audio", encoded);
        yyjson_mut_obj_add_str(d, obj, "mime_type", "audio/mpeg");
        yyjson_mut_obj_add_str(d, obj, "format", "mp3");
    } else {
        doc = yyjson_read(raw, size, 0);
        V *root = yyjson_doc_get_root(doc);
        const char *text = json_string(root, "text");
        if (!text) goto done;
        yyjson_mut_obj_add_str(d, obj, "text", text);
        yyjson_mut_obj_add_str(d, obj, "language", json_string(root, "language") ?: "");
    }
    status = 200;
result:
    *out = yyjson_mut_val_write(obj, 0, NULL);
    if (!*out) status = 500;
done:
    free(encoded);
    free(request);
    free(raw);
    yyjson_doc_free(doc);
    yyjson_mut_doc_free(d);
    return status;
}
static char *image_tool(morph_run *r, const char *args, void *edit) {
    morph_engine *e = r->engine;
    yyjson_doc *input = yyjson_read(args, strlen(args), 0), *response = NULL;
    V *v = yyjson_doc_get_root(input);
    const char *prompt = json_string(v, "prompt"), *path = json_string(v, "output_path"),
               *src = json_string(v, "input_path");
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *req = yyjson_mut_obj(d);
    char *image = NULL, *body = NULL, *raw = NULL, *out = NULL;
    unsigned char *decoded = NULL;
    limit l = {r, r->deadline};
    chacha_config cfg = e->cfg.model;
    const char *profile = e->image_profile;
    if (profile && !eq(profile, "default")) {
        cfg = (chacha_config){0};
        if (!e->load_profile(&cfg, yyjson_obj_get(e->profiles, profile), false)) goto done;
    }
    if (!prompt || !*prompt || strlen(prompt) > 8192 || !cfg.api_key || !*cfg.api_key ||
        (cfg.provider && !eq(cfg.provider, "openai") && !eq(cfg.provider, "openai_resp")))
        goto done;
    if (edit) {
        if (!src && !yyjson_is_false(yyjson_obj_get(v, "use_active_image")))
            src = str(r->state, "active_image");
        image = input_image(r->dir, src);
        if (!image) goto done;
        J *item = yyjson_mut_arr_add_obj(d, yyjson_mut_obj_add_arr(d, req, "images"));
        yyjson_mut_obj_add_str(d, item, "image_url", image);
    }
    yyjson_mut_obj_add_str(d, req, "prompt", prompt);
    yyjson_mut_obj_add_str(d, req, "model", cfg.model);
    body = yyjson_mut_val_write(req, 0, NULL);
    if (!body) goto done;
    size_t bytes = 0;
    raw = media_request(cfg, l, edit ? "images/edits" : "images/generations", body, NULL, 0, NULL, &bytes);
    if (raw && memchr(raw, 0, bytes)) goto done;
    if (!raw) goto done;
    response = yyjson_read(raw, strlen(raw), 0);
    V *root = yyjson_doc_get_root(response), *item = yyjson_arr_get_first(yyjson_obj_get(root, "data"));
    const char *encoded = json_string(item, "b64_json");
    if (!encoded) goto done;
    size_t cap = strlen(encoded), size = 0;
    decoded = malloc(cap);
    if (!decoded || mbedtls_base64_decode(decoded, cap, &size, (const unsigned char *)encoded, cap))
        goto done;
    const char *mime = image_type(decoded, size);
    char generated[96], id[65];
    if (!mime || !random_hex_32(id)) goto done;
    if (!path) {
        snprintf(generated, sizeof generated, "image-%.16s.%s", id, mime + 6);
        path = generated;
    }
    if (!morph_remaining_ms(r) || !workspace_create(r->dir, path, decoded, size)) goto done;
    put(r, r->state, "active_image", path);
    J *result = yyjson_mut_obj(d), *file = yyjson_mut_obj_add_obj(d, result, "image");
    yyjson_mut_obj_add_str(d, file, "path", path);
    yyjson_mut_obj_add_str(d, file, "mime_type", mime);
    yyjson_mut_obj_add_uint(d, file, "bytes", size);
    yyjson_mut_obj_add_str(d, result, "model", cfg.model);
    yyjson_mut_obj_add_str(d, result, "provider", cfg.provider ?: "openai");
    V *usage = yyjson_obj_get(root, "usage");
    if (usage) yyjson_mut_obj_add_val(d, result, "usage", yyjson_val_mut_copy(d, usage));
    out = yyjson_mut_val_write(result, 0, NULL);
done:
    free(image);
    free(body);
    free(raw);
    free(decoded);
    yyjson_doc_free(input);
    yyjson_doc_free(response);
    yyjson_mut_doc_free(d);
    return out ?: strdup("image request failed, missing input or unavailable output path");
}

bool install_image_tools(morph_engine *e, cli_options *o) {
    V *llm = yyjson_obj_get(o->settings, "llm"),
      *route = yyjson_obj_get(yyjson_obj_get(llm, "routes"), "image"),
      *tools = yyjson_obj_get(o->settings, "tools");
    if (!route && !strstr(e->cfg.model.model, "gpt-image")) return true;
    e->image_profile = main_profile(route);
    if (!e->image_profile) return false;
    return (yyjson_is_false(yyjson_obj_get(yyjson_obj_get(tools, "image_generate"), "enabled")) ||
            register_builtin(e, "image_generate", image_tool, NULL, false, false)) &&
           (yyjson_is_false(yyjson_obj_get(yyjson_obj_get(tools, "image_edit"), "enabled")) ||
            register_builtin(e, "image_edit", image_tool, "edit", false, false));
}
