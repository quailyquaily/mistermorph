#include "cli.h"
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

static char *image_tool(morph_run *r, const char *args, void *edit) {
    morph_engine *e = r->engine;
    yyjson_doc *input = yyjson_read(args, strlen(args), 0), *response = NULL;
    V *v = yyjson_doc_get_root(input);
    const char *prompt = json_string(v, "prompt"), *path = json_string(v, "output_path"),
               *src = json_string(v, "input_path");
    yyjson_mut_doc *d = yyjson_mut_doc_new(NULL);
    J *req = yyjson_mut_obj(d);
    char *image = NULL, *body = NULL, *url = NULL, *auth = NULL, *raw = NULL, *out = NULL;
    unsigned char *decoded = NULL;
    channel io = {.fd = -1};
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
        image = input_image(e->dir, src);
        if (!image) goto done;
        J *item = yyjson_mut_arr_add_obj(d, yyjson_mut_obj_add_arr(d, req, "images"));
        yyjson_mut_obj_add_str(d, item, "image_url", image);
    }
    yyjson_mut_obj_add_str(d, req, "prompt", prompt);
    yyjson_mut_obj_add_str(d, req, "model", cfg.model);
    body = yyjson_mut_val_write(req, 0, NULL);
    const char *base = cfg.base_url ?: "https://api.openai.com/v1";
    if (!body || !web_endpoint(base, false) ||
        asprintf(&url, "%s%simages/%s", base, base[strlen(base) - 1] == '/' ? "" : "/",
                 edit ? "edits" : "generations") < 0 ||
        asprintf(&auth, "Bearer %s", cfg.api_key) < 0)
        goto done;
    char *argv[] = {"curl",           "-q",       "-fs", "--proto", "=https", "--globoff",
                    "--max-filesize", "16777216", "-K",  "-",       NULL};
    if (!channel_launch(&io, argv, NULL) || !curl_header(&io, l, "Authorization", auth) ||
        !curl_header(&io, l, "Content-Type", "application/json") ||
        (cfg.ca_file && !curl_option(&io, l, "cacert = ", cfg.ca_file)) ||
        !curl_option(&io, l, "data-raw = ", body) || !curl_option(&io, l, "url = ", url) ||
        shutdown(io.fd, SHUT_WR))
        goto done;
    raw = curl_response(&io, l, 16777216);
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
    if (!morph_remaining_ms(r) || !workspace_create(e->dir, path, decoded, size)) goto done;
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
    channel_stop(&io);
    free(image);
    free(body);
    free(url);
    free(auth);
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
