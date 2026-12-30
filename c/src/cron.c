#include "internal.h"

static int part(const char **s) {
    if (**s < '0' || **s > '9') return -1;
    int v = 0;
    while (**s >= '0' && **s <= '9') {
        v = v * 10 + *(*s)++ - '0';
        if (v > 100) return -1;
    }
    return v;
}
// Standard five-field cron. Restricted month-day and weekday are alternatives.
bool cron_matches(const char *spec, const struct tm *tm) {
    int value[] = {tm->tm_min, tm->tm_hour, tm->tm_mday, tm->tm_mon + 1, tm->tm_wday};
    int lo[] = {0, 0, 1, 1, 0}, hi[] = {59, 23, 31, 12, 7};
    bool match[5] = {0}, star[5] = {0};
    const char *p = spec;
    for (int i = 0; i < 5; i++) {
        p += strspn(p, " \t");

        for (;;) {
            int a = lo[i], b = hi[i], step = 1;
            bool wildcard = *p == '*';
            if (wildcard)
                p++;
            else {
                a = b = part(&p);
                if (*p == '-') {
                    p++;
                    b = part(&p);
                }
            }
            if (*p == '/') {
                p++;
                step = part(&p);
            }
            if (wildcard && step == 1) star[i] = true;
            if (a < lo[i] || b > hi[i] || a > b || step < 1) return false;
            for (int j = a; j <= b; j += step)
                if ((i == 4 ? j % 7 : j) == value[i]) match[i] = true;
            if (*p != ',') break;
            p++;
        }
        if (i != 4 && *p != ' ' && *p != '\t') return false;
    }
    return !p[strspn(p, " \t")] && match[0] && match[1] && match[3] &&
           (star[2] || star[4] ? match[2] && match[4] : match[2] || match[4]);
}

static uint32_t be32(const unsigned char *p) {
    return (uint32_t)p[0] << 24 | (uint32_t)p[1] << 16 | (uint32_t)p[2] << 8 | p[3];
}

// Read the active UTC offset from the system TZif transition table.
// A process-wide TZ change would race other workers and child processes.
static bool zone_offset(const char *name, time_t when, int *offset) {
    if (!strcasecmp(name, "UTC")) {
        *offset = 0;
        return true;
    }
    if (!strncasecmp(name, "UTC+", 4) || !strncasecmp(name, "UTC-", 4)) {
        const char *p = name + 4;
        size_t n = strspn(p, "0123456789");
        if (!n || n > 4) return false;
        bool colon = p[n] == ':';
        if (colon && (n > 2 || strspn(p + n + 1, "0123456789") != 2 || p[n + 3])) return false;
        if (!colon && p[n]) return false;
        int h = atoi(p), m = colon ? atoi(p + n + 1) : 0;
        if (n > 2) {
            m = h % 100;
            h /= 100;
        }
        if (m > 59 || h * 60 + m > 840) return false;
        *offset = (name[3] == '-' ? -60 : 60) * (h * 60 + m);
        return true;
    }
    if (*name == '/' || strstr(name, "..") || strlen(name) > 128 ||
        name[strspn(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/_+-")])
        return false;
    char path[160];
    snprintf(path, sizeof path, "/usr/share/zoneinfo/%s", name);
    FILE *f = fopen(path, "re");
    if (!f) return false;
    unsigned char header[44], row[8];
    bool ok = false;
    for (int width = 4; width <= 8; width += 4) {
        if (fread(header, 1, 44, f) != 44 || memcmp(header, "TZif", 4)) break;
        uint32_t transitions = be32(header + 32), types = be32(header + 36);
        if (!types || types > 256 || transitions > 65536) break;
        if (width == 4 && header[4]) {
            long skip = 5L * transitions + 6L * types + be32(header + 40) + 8L * be32(header + 28) +
                        be32(header + 24) + be32(header + 20);
            if (fseek(f, skip, SEEK_CUR)) break;
            continue;
        }
        long begin = ftell(f);
        if (begin < 0) break;
        uint32_t lo = 0, hi = transitions;
        while (lo < hi) {
            uint32_t mid = lo + (hi - lo) / 2;
            if (fseek(f, begin + width * mid, SEEK_SET) || fread(row, 1, width, f) != (size_t)width)
                goto done;
            int64_t at_time =
                width == 4 ? (int32_t)be32(row) : (int64_t)(((uint64_t)be32(row) << 32) | be32(row + 4));
            if (at_time <= when)
                lo = mid + 1;
            else
                hi = mid;
        }
        long indexes = begin + width * transitions;
        int type = 0;
        if (lo) {
            if (fseek(f, indexes + lo - 1, SEEK_SET)) break;
            type = fgetc(f);
        }
        if (type < 0 || (uint32_t)type >= types || fseek(f, indexes + transitions + type * 6, SEEK_SET) ||
            fread(row, 1, 4, f) != 4)
            break;
        *offset = (int32_t)be32(row);
        ok = true;
        break;
    }
done:
    fclose(f);
    return ok;
}

bool schedule_due(const char *at_time, const char *spec, const char *zone, time_t now) {
    if (!!*at_time == !!*spec) return false;
    struct tm tm = {0};
    bool local = !*zone || eq(zone, "Local");
    if (*at_time) {
        char *end = strptime(at_time, "%Y-%m-%d %H:%M", &tm);
        if (!end || *end) return false;
        tm.tm_isdst = -1;
        time_t base = local ? mktime(&tm) : timegm(&tm);
        char stamp[32];
        if (!strftime(stamp, sizeof stamp, "%Y-%m-%d %H:%M", &tm) || !eq(stamp, at_time)) return false;
        if (local) return base <= now;
        int offset;
        if (!zone_offset(zone, base, &offset) || !zone_offset(zone, base - offset, &offset)) return false;
        return base - offset <= now;
    }
    if (local) {
        if (!localtime_r(&now, &tm)) return false;
    } else {
        int offset;
        if (!zone_offset(zone, now, &offset)) return false;
        now += offset;
        if (!gmtime_r(&now, &tm)) return false;
    }
    return cron_matches(spec, &tm);
}
