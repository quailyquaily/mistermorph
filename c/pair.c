// Wire format and key labels are shared with internal/relaye2e.
#include "pair.h"
#include "src/internal.h"
#include <sys/random.h>
#include <mbedtls/base64.h>
#include <mbedtls/ecdh.h>
#include <mbedtls/hkdf.h>
#include <mbedtls/sha256.h>
#include <mbedtls/constant_time.h>
#include <mbedtls/platform_util.h>

#define VERSION "morph-relay-e2e/v1"
static int random_fill(void *ctx, unsigned char *p, size_t n) {
    (void)ctx;
    return getrandom(p, n, 0) == (ssize_t)n ? 0 : -1;
}
static bool encode64(const unsigned char *raw, size_t n, char *s, size_t cap) {
    size_t len;
    if (mbedtls_base64_encode((unsigned char *)s, cap, &len, raw, n)) return false;
    for (size_t i = 0; i < len; i++) {
        if (s[i] == '=')
            s[i] = 0;
        else if (s[i] == '/')
            s[i] = '_';
        else if (s[i] == '+')
            s[i] = '-';
    }
    return true;
}
static bool decode64(const char *s, unsigned char *raw, size_t n) {
    unsigned char tmp[96];
    if (!s || strlen(s) != (n * 8 + 5) / 6 || strlen(s) > 92) return false;
    size_t len = strlen(s), out;
    for (size_t i = 0; i < len; i++) tmp[i] = s[i] == '_' ? '/' : s[i] == '-' ? '+' : s[i];
    while (len % 4) tmp[len++] = '=';
    return !mbedtls_base64_decode(raw, n, &out, tmp, len) && out == n;
}
bool generate_code(char code[44]) {
    unsigned char raw[32];
    char encoded[45];
    bool ok = !random_fill(NULL, raw, sizeof raw) && encode64(raw, sizeof raw, encoded, sizeof encoded);
    if (ok) memcpy(code, encoded, 44);
    mbedtls_platform_zeroize(raw, sizeof raw);
    mbedtls_platform_zeroize(encoded, sizeof encoded);
    return ok;
}

bool routing_id(const char *code, char id[65]) {
    static const unsigned char salt[] = VERSION "/routing";
    unsigned char tok[16], sum[32];
    char token[32];
    unsigned char raw[32];
    char canonical[45];
    if (!decode64(code, raw, sizeof raw) || !encode64(raw, sizeof raw, canonical, sizeof canonical) ||
        !eq(code, canonical))
        return false;
    if (mbedtls_hkdf(mbedtls_md_info_from_type(MBEDTLS_MD_SHA256), salt, sizeof(salt) - 1,
                     (const unsigned char *)code, 43, NULL, 0, tok, 16) ||
        !encode64(tok, 16, token, sizeof(token)) ||
        mbedtls_sha256((unsigned char *)token, strlen(token), sum, 0))
        return false;
    for (int i = 0; i < 32; i++) snprintf(id + 2 * i, 3, "%02x", sum[i]);
    return true;
}

static yyjson_doc *read_hello(ws_client *s, const char *type) {
    size_t n;
    char *raw = ws_receive(s, 1, &n);
    yyjson_doc *d = raw && n <= 4096 ? yyjson_read(raw, n, 0) : NULL;
    free(raw);
    if (!yyjson_equals_str(yyjson_obj_get(yyjson_doc_get_root(d), "t"), type)) {
        yyjson_doc_free(d);
        return NULL;
    }
    return d;
}
bool pair_start(paired *p, ws_client *s, const char *code, bool host) {
    p->socket = s;
    mbedtls_gcm_init(&p->send);
    mbedtls_gcm_init(&p->receive);
    mbedtls_ecp_group group;
    mbedtls_ecp_point pub, other;
    mbedtls_mpi priv, secret;
    mbedtls_ecp_group_init(&group);
    mbedtls_ecp_point_init(&pub);
    mbedtls_ecp_point_init(&other);
    mbedtls_mpi_init(&priv);
    mbedtls_mpi_init(&secret);
    bool ok = false;
    yyjson_doc *hi = NULL, *reply = NULL;
    unsigned char transcript[sizeof(VERSION) - 1 + 162] = VERSION, dh[32], hash[32], keys[4][32], proof[32];
    unsigned char *points = transcript + sizeof(VERSION) - 1, *nonces = points + 130;
    char epk[96], nonce[32], confirm[48], message[320];
    size_t n;
    if (!s || !code || strlen(code) != 43 || mbedtls_ecp_group_load(&group, MBEDTLS_ECP_DP_SECP256R1) ||
        mbedtls_ecp_gen_keypair(&group, &priv, &pub, random_fill, NULL) ||
        mbedtls_ecp_point_write_binary(&group, &pub, MBEDTLS_ECP_PF_UNCOMPRESSED, &n, points + host * 65,
                                       65) ||
        n != 65 || random_fill(NULL, nonces + host * 16, 16) ||
        !encode64(points + host * 65, 65, epk, sizeof(epk)) ||
        !encode64(nonces + host * 16, 16, nonce, sizeof(nonce)))
        goto done;
    if (!host) {
        snprintf(message, sizeof(message), "{\"t\":\"hi\",\"bin\":1,\"epk\":\"%s\",\"n\":\"%s\"}", epk,
                 nonce);
        if (!ws_send(s, 1, message, strlen(message))) goto done;
    }
    hi = read_hello(s, "hi");
    V *v = yyjson_doc_get_root(hi);
    unsigned char *peer_key = points + (!host) * 65;
    if (yyjson_get_uint(yyjson_obj_get(v, "bin")) != 1 || !decode64(json_string(v, "epk"), peer_key, 65) ||
        peer_key[0] != 4 || !decode64(json_string(v, "n"), nonces + (!host) * 16, 16) ||
        mbedtls_ecp_point_read_binary(&group, &other, peer_key, 65) ||
        mbedtls_ecp_check_pubkey(&group, &other) ||
        mbedtls_ecdh_compute_shared(&group, &secret, &other, &priv, random_fill, NULL) ||
        mbedtls_mpi_write_binary(&secret, dh, 32) || mbedtls_sha256(transcript, sizeof(transcript), hash, 0))
        goto done;
    const char *labels[] = {"c2s|", "s2c|", "confirm-r|", "confirm-i|"};
    for (int i = 0; i < 4; i++) {
        unsigned char info[48];
        size_t k = strlen(labels[i]);
        memcpy(info, labels[i], k);
        memcpy(info + k, hash, 32);
        if (mbedtls_hkdf(mbedtls_md_info_from_type(MBEDTLS_MD_SHA256), (const unsigned char *)code, 43, dh,
                         32, info, k + 32, keys[i], 32))
            goto done;
    }
    if (!encode64(keys[host ? 2 : 3], 32, confirm, sizeof(confirm))) goto done;
    if (host) {
        snprintf(message, sizeof(message),
                 "{\"t\":\"hi\",\"bin\":1,\"epk\":\"%s\",\"n\":\"%s\",\"cr\":\"%s\"}", epk, nonce, confirm);
        if (!ws_send(s, 1, message, strlen(message))) goto done;
        reply = read_hello(s, "ok");
        v = yyjson_doc_get_root(reply);
    }
    if (!decode64(json_string(v, host ? "ci" : "cr"), proof, 32) ||
        mbedtls_ct_memcmp(proof, keys[host ? 3 : 2], 32))
        goto done;
    if (!host) {
        snprintf(message, sizeof(message), "{\"t\":\"ok\",\"ci\":\"%s\"}", confirm);
        if (!ws_send(s, 1, message, strlen(message))) goto done;
    }
    ok = !mbedtls_gcm_setkey(&p->send, MBEDTLS_CIPHER_ID_AES, keys[host], 256) &&
         !mbedtls_gcm_setkey(&p->receive, MBEDTLS_CIPHER_ID_AES, keys[!host], 256);
done:
    yyjson_doc_free(hi);
    yyjson_doc_free(reply);
    mbedtls_platform_zeroize(dh, sizeof(dh));
    mbedtls_platform_zeroize(keys, sizeof(keys));
    mbedtls_ecp_point_free(&pub);
    mbedtls_ecp_point_free(&other);
    mbedtls_mpi_free(&priv);
    mbedtls_mpi_free(&secret);
    mbedtls_ecp_group_free(&group);
    return ok;
}
void pair_close(paired *p) {
    mbedtls_gcm_free(&p->send);
    mbedtls_gcm_free(&p->receive);
    ws_close(p->socket);
    free(p);
}
bool pair_send(paired *p, const char *header, const char *body, size_t size) {
    size_t h = strlen(header), n = 5 + h + size;
    if (h > 262144 || size > 32768 || p->next == UINT64_MAX) return false;
    unsigned char *frame = calloc(1, n + 28);
    if (!frame) return false;
    for (int i = 0; i < 8; i++) frame[11 - i] = p->next >> (8 * i);
    p->next++;
    for (int i = 0; i < 4; i++) frame[16 - i] = h >> (8 * i);
    memcpy(frame + 17, header, h);
    if (size) memcpy(frame + 17 + h, body, size);
    bool ok = !mbedtls_gcm_crypt_and_tag(&p->send, MBEDTLS_GCM_ENCRYPT, n, frame, 12, NULL, 0, frame + 12,
                                         frame + 12, 16, frame + 12 + n) &&
              ws_send(p->socket, 2, frame, n + 28);
    free(frame);
    return ok;
}

yyjson_doc *pair_recv(paired *p, char **body, size_t *size) {
    *body = NULL;
    *size = 0;
    for (;;) {
        size_t n;
        unsigned char *frame = (unsigned char *)ws_receive(p->socket, 2, &n);
        if (!frame) return NULL;
        if (n < 33 || memcmp(frame, "\0\0\0\0", 4)) {
            free(frame);
            continue;
        }
        uint64_t seq = 0;
        for (int i = 4; i < 12; i++) seq = (seq << 8) | frame[i];
        if (seq == UINT64_MAX || (seq < p->highest && p->highest - seq >= 1024) ||
            p->window[seq % 1024] == seq + 1) {
            free(frame);
            continue;
        }
        n -= 28;
        unsigned char *plain = malloc(n + 1);
        if (!plain) {
            free(frame);
            return NULL;
        }
        int rc = mbedtls_gcm_auth_decrypt(&p->receive, n, frame, 12, NULL, 0, frame + 12 + n, 16, frame + 12,
                                          plain);
        free(frame);
        if (rc) {
            free(plain);
            continue;
        }
        if (seq > p->highest) p->highest = seq;
        p->window[seq % 1024] = seq + 1;
        size_t h = 0;
        for (int i = 1; i < 5; i++) h = (h << 8) | plain[i];
        yyjson_doc *d =
            plain[0] == 0 && h <= 262144 && h <= n - 5 ? yyjson_read((char *)plain + 5, h, 0) : NULL;
        if (!d) {
            free(plain);
            return NULL;
        }
        *size = n - h - 5;
        memmove(plain, plain + 5 + h, *size);
        plain[*size] = 0;
        *body = (char *)plain;
        return d;
    }
}
