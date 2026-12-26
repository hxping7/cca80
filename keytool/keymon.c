/*
 * keymon.c - CC-A80 (Cubieboard4 / Allwinner A80) key & GPIO change monitor
 *
 * 用途：在板端运行后，按下按键（接到 GPIO 的按键、排针上的按键、或板载电源键），
 *       实时打印发生变化的那条 GPIO 的编号/端口名/电平值；同时监听 /dev/input/event*
 *       的按键事件（例如 AXP809 电源键 axp20x-pek）。
 *
 * 依赖：Linux GPIO 字符设备 v2 ABI (/dev/gpiochip*)，debugfs（解析 pinmux 状态，
 *       用于跳过已被外设占用/复用为非 GPIO 功能的引脚，避免误改复用导致掉线）。
 *
 * 交叉编译：arm-linux-gnueabihf-gcc -O2 -static -Wall -o keymon keymon.c
 *
 * License: MIT
 */
#define _GNU_SOURCE
#include <ctype.h>
#include <dirent.h>
#include <errno.h>
#include <fcntl.h>
#include <getopt.h>
#include <inttypes.h>
#include <limits.h>
#include <poll.h>
#include <signal.h>
#include <stdarg.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#include <linux/gpio.h>
#include <linux/input.h>

#define VERSION "1.0"

#define MAX_CHIPS   16
#define MAX_LINES   1024
#define MAX_FDS     1400
#define MAX_INPUTS  32
#define MAX_GPIO    1024
#define MAX_FILTER  32
#define MAX_SKIP_LOG 64

struct chip {
    char dev[32];       /* /dev/gpiochip0 */
    char name[32];      /* gpiochip0 (cdev id) */
    char label[64];     /* 8002c00.pinctrl */
    unsigned int nlines;
    int base;           /* legacy global GPIO base, -1 = unknown */
    int have_pinmux;    /* 1 = 已解析 debugfs pinmux-pins */
    int fd;             /* /dev/gpiochipN fd */
};

/* per-line state gathered from debugfs, indexed by legacy global gpio */
struct gpio_meta {
    char pin[12];        /* PL5 / PH6 ... */
    char mux[48];        /* non-empty = muxed to a peripheral function */
    char gpio_owner[48]; /* non-empty = requested by a gpio consumer */
    char consumer[48];   /* friendly consumer name from /sys/kernel/debug/gpio */
    int  dir_out;        /* -1 unknown, 0 in, 1 out */
    int  level;          /* -1 unknown, 0 low, 1 high */
    int  seen;           /* pinmux line parsed */
};

struct line {
    int chip;
    unsigned int offset;
    int gpio;            /* legacy global number, -1 unknown */
    char pin[12];
    int state;           /* 0 free, 1 muxed, 2 claimed, 3 no-mux-info */
    char owner[48];
    int lfd;             /* line fd when armed, else -1 */
    int mode;            /* 0 off, 1 edge, 2 polled */
    int last;            /* last known level */
    int64_t last_ev_ns;
    unsigned long dropped;
    unsigned long events;
};

struct filter {
    int kind;            /* 1 = pin name, 2 = global gpio, 3 = chip:offset */
    char pin[12];
    int gpio;
    char chip[32];
    int offset;
};

static struct chip chips[MAX_CHIPS];
static int nchips;
static struct gpio_meta meta[MAX_GPIO];
static struct line lines[MAX_LINES];
static int nlines_total;

static struct {
    int fd;
    char dev[32];
    char name[80];
} inputs[MAX_INPUTS];
static int ninputs;

static struct filter filters[MAX_FILTER];     /* -g */
static int nfilters;
static char chip_filters[MAX_FILTER][64];     /* -c */
static int nchipfilters;

/* options */
static int opt_list;
static int opt_no_gpio, opt_no_input;
static int opt_verbose, opt_force;
static int opt_debounce_ms = 30;
static int opt_seconds;
static int opt_bias;            /* 0 as-is, 1 pull-up, 2 pull-down */
static const char *opt_output;
static FILE *logfp;
static unsigned long input_event_count;

static volatile sig_atomic_t stop_flag;
static int64_t t0_ns;

/* ---------- small helpers ---------- */

static int64_t mono_ns(void)
{
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (int64_t)ts.tv_sec * 1000000000LL + ts.tv_nsec;
}

static void on_signal(int sig)
{
    (void)sig;
    stop_flag = 1;
}

static char *trim(char *s)
{
    char *e;
    while (*s && isspace((unsigned char)*s))
        s++;
    e = s + strlen(s);
    while (e > s && isspace((unsigned char)e[-1]))
        *--e = 0;
    return s;
}

static int cmp_suffix(const void *a, const void *b)
{
    const char *x = *(const char *const *)a;
    const char *y = *(const char *const *)b;
    return atoi(x + 8) - atoi(y + 8);   /* both are "gpiochipN" / "eventN" */
}

static void emit(const char *fmt, ...)
{
    va_list ap;
    va_start(ap, fmt);
    vprintf(fmt, ap);
    va_end(ap);
    if (logfp) {
        va_start(ap, fmt);
        vfprintf(logfp, fmt, ap);
        va_end(ap);
        fflush(logfp);
    }
    fflush(stdout);
}

/* synthesize allwinner port name from chip label + offset when debugfs pin name missing */
static void synth_pin(const struct chip *c, unsigned int off, char *out, size_t n)
{
    if (strstr(c->label, "6000800")) {
        if (off < 256)
            snprintf(out, n, "P%c%u", 'A' + off / 32, off % 32);
        else
            snprintf(out, n, "?%u", off);
    } else if (strstr(c->label, "8002c00")) {
        static const char *banks[] = { "L", "M", "N" };
        if (off < 96)
            snprintf(out, n, "P%s%u", banks[off / 32], off % 32);
        else
            snprintf(out, n, "?%u", off);
    } else if (strstr(c->label, "axp")) {
        snprintf(out, n, "AXP_GPIO%u", off);
    } else {
        snprintf(out, n, "L%u", off);
    }
}

static const char *chip_kind(const struct chip *c)
{
    if (strstr(c->label, "6000800"))
        return "PIO PA..PH";
    if (strstr(c->label, "8002c00"))
        return "R_PIO PL..PN";
    if (strstr(c->label, "axp"))
        return "AXP PMIC GPIO";
    return "";
}

/* ---------- debugfs parsing ---------- */

/*
 * Parse sunxi pinctrl debugfs pinmux-pins:
 *   pin 230 (PH6): (MUX UNCLAIMED) 6000800.pinctrl:230
 *   pin 0 (PA0): 830000.ethernet (GPIO UNCLAIMED) function gmac group PA0
 * Other formats (e.g. axp20x-gpio: "pin 0 (GPIO0): UNCLAIMED") are ignored.
 * returns number of accepted lines; minp/maxp are pin-number (legacy gpio) range.
 */
static int parse_pinmux_pins(const char *path, int *minp, int *maxp)
{
    FILE *f = fopen(path, "r");
    char buf[512];
    int count = 0;

    *minp = INT_MAX;
    *maxp = -1;
    if (!f)
        return 0;
    while (fgets(buf, sizeof(buf), f)) {
        int num = -1, consumed = 0;
        char pname[24];
        char *r;
        if (!strstr(buf, "(MUX UNCLAIMED)") && !strstr(buf, "(GPIO UNCLAIMED)") &&
            !strstr(buf, "function "))
            continue;
        if (sscanf(buf, "pin %d (%23[^)]) :%n", &num, pname, &consumed) < 2)
            continue;
        if (num < 0 || num >= MAX_GPIO)
            continue;
        count++;
        if (num < *minp) *minp = num;
        if (num > *maxp) *maxp = num;
        r = buf + consumed;
        while (*r == ' ')
            r++;

        memset(&meta[num], 0, sizeof(meta[num]));
        meta[num].dir_out = -1;
        meta[num].level = -1;
        meta[num].seen = 1;
        strncpy(meta[num].pin, pname, sizeof(meta[num].pin) - 1);

        if (strncmp(r, "(MUX UNCLAIMED)", 15) == 0) {
            r += 15;
        } else {
            char tok[48] = "";
            if (sscanf(r, "%47s", tok) == 1) {
                strncpy(meta[num].mux, tok, sizeof(meta[num].mux) - 1);
                r += strlen(tok);
            }
        }
        while (*r == ' ')
            r++;
        if (strncmp(r, "(GPIO UNCLAIMED)", 16) == 0) {
            /* free pin */
        } else {
            char tok[48] = "";
            if (sscanf(r, "%47s", tok) == 1)
                strncpy(meta[num].gpio_owner, tok, sizeof(meta[num].gpio_owner) - 1);
        }
    }
    fclose(f);
    return count;
}

static void parse_debug_gpio(void)
{
    FILE *f = fopen("/sys/kernel/debug/gpio", "r");
    char buf[512];
    if (!f)
        return;
    while (fgets(buf, sizeof(buf), f)) {
        if (strncmp(buf, "gpiochip", 8) == 0) {
            int lo, hi;
            char *p = strstr(buf, "GPIOs ");
            char *par = strstr(buf, "parent:");
            if (p && par && sscanf(p, "GPIOs %d-%d", &lo, &hi) == 2) {
                char *q = strchr(par, ',');
                if (q) {
                    char lab[64];
                    char *lbl = q + 1;
                    char *end;
                    snprintf(lab, sizeof(lab), "%s", lbl);
                    end = lab;
                    while (*end && *end != ',' && *end != ':' && *end != '\n')
                        end++;
                    *end = 0;
                    lbl = trim(lab);
                    for (int i = 0; i < nchips; i++) {
                        if (strcmp(chips[i].label, lbl) == 0)
                            chips[i].base = lo;
                    }
                }
            }
        } else {
            char *gp = strstr(buf, "gpio-");
            int g;
            if (gp && sscanf(gp, "gpio-%d", &g) == 1 && g >= 0 && g < MAX_GPIO) {
                char *bar = strchr(buf, '|');
                char *rp = bar ? strchr(bar, ')') : NULL;
                if (bar && rp) {
                    size_t len = (size_t)(rp - bar - 1);
                    if (len >= sizeof(meta[g].consumer))
                        len = sizeof(meta[g].consumer) - 1;
                    memcpy(meta[g].consumer, bar + 1, len);
                    meta[g].consumer[len] = 0;
                    {
                        char *t = trim(meta[g].consumer);
                        if (t != meta[g].consumer)
                            memmove(meta[g].consumer, t, strlen(t) + 1);
                    }
                }
                if (rp) {
                    char dir[8] = "", lvl[8] = "";
                    if (sscanf(rp + 1, " %7s %7s", dir, lvl) == 2) {
                        if (strcmp(dir, "out") == 0)
                            meta[g].dir_out = 1;
                        else if (strcmp(dir, "in") == 0)
                            meta[g].dir_out = 0;
                        if (strcmp(lvl, "hi") == 0)
                            meta[g].level = 1;
                        else if (strcmp(lvl, "lo") == 0)
                            meta[g].level = 0;
                    }
                }
            }
        }
    }
    fclose(f);
}

/* ---------- discovery ---------- */

static void discover_chips(void)
{
    DIR *d = opendir("/dev");
    struct dirent *de;
    char *names[64];
    int n = 0;

    if (!d) {
        perror("opendir /dev");
        return;
    }
    while ((de = readdir(d)) != NULL) {
        if (strncmp(de->d_name, "gpiochip", 8) == 0 &&
            isdigit((unsigned char)de->d_name[8]) && n < 64) {
            names[n++] = strdup(de->d_name);
        }
    }
    closedir(d);
    qsort(names, n, sizeof(char *), cmp_suffix);

    for (int i = 0; i < n && nchips < MAX_CHIPS; i++) {
        struct chip *c = &chips[nchips];
        struct gpiochip_info ci;
        char path[256];

        memset(c, 0, sizeof(*c));
        snprintf(c->dev, sizeof(c->dev), "/dev/%s", names[i]);
        c->fd = open(c->dev, O_RDWR | O_CLOEXEC);
        if (c->fd < 0) {
            fprintf(stderr, "warning: open %s: %s\n", c->dev, strerror(errno));
            free(names[i]);
            continue;
        }
        memset(&ci, 0, sizeof(ci));
        if (ioctl(c->fd, GPIO_GET_CHIPINFO_IOCTL, &ci) < 0) {
            fprintf(stderr, "warning: %s: GPIO_GET_CHIPINFO_IOCTL: %s\n",
                    c->dev, strerror(errno));
            close(c->fd);
            free(names[i]);
            continue;
        }
        snprintf(c->name, sizeof(c->name), "%s", ci.name);
        snprintf(c->label, sizeof(c->label), "%s", ci.label);
        c->nlines = ci.lines;
        c->base = -1;
        c->have_pinmux = 0;

        /* pinmux-pins: pin names + mux/gpio ownership; also yields base = min pin */
        snprintf(path, sizeof(path), "/sys/kernel/debug/pinctrl/%s/pinmux-pins", c->label);
        if (access(path, R_OK) == 0) {
            int minp = INT_MAX, maxp = -1;
            int cnt = parse_pinmux_pins(path, &minp, &maxp);
            if (cnt > 0 && maxp >= minp) {
                c->base = minp;       /* lowest pin number = base: PA0=0, PL0=352 */
                c->have_pinmux = 1;
            }
        }
        nchips++;
        free(names[i]);
    }
    parse_debug_gpio();
}

static void build_lines(void)
{
    nlines_total = 0;
    for (int ci = 0; ci < nchips; ci++) {
        struct chip *c = &chips[ci];
        for (unsigned int off = 0; off < c->nlines && nlines_total < MAX_LINES; off++) {
            struct line *l = &lines[nlines_total++];
            memset(l, 0, sizeof(*l));
            l->chip = ci;
            l->offset = off;
            l->gpio = (c->base >= 0) ? c->base + (int)off : -1;
            l->lfd = -1;
            l->mode = 0;
            l->last = -1;

            if (l->gpio >= 0 && l->gpio < MAX_GPIO && meta[l->gpio].seen) {
                strncpy(l->pin, meta[l->gpio].pin, sizeof(l->pin) - 1);
            }
            if (!l->pin[0])
                synth_pin(c, off, l->pin, sizeof(l->pin));

            if (c->have_pinmux && l->gpio >= 0 && l->gpio < MAX_GPIO && meta[l->gpio].seen) {
                if (meta[l->gpio].mux[0]) {
                    l->state = 1;
                    strncpy(l->owner, meta[l->gpio].mux, sizeof(l->owner) - 1);
                } else if (meta[l->gpio].gpio_owner[0] || meta[l->gpio].consumer[0]) {
                    l->state = 2;
                    if (meta[l->gpio].consumer[0])
                        strncpy(l->owner, meta[l->gpio].consumer, sizeof(l->owner) - 1);
                    else
                        strncpy(l->owner, meta[l->gpio].gpio_owner, sizeof(l->owner) - 1);
                } else {
                    l->state = 0;
                }
            } else {
                /*
                 * state 3:
                 *  - pinmux-pins 里没有这条线：该引脚不在 pinctrl 驱动的引脚表里，
                 *    内核不允许申请为 GPIO（request 返回 -EPROBE_DEFER）；
                 *  - 或整个芯片没有 sunxi 格式的 pinmux 信息（AXP809 PMIC GPIO）。
                 * 默认不申请。
                 */
                l->state = 3;
            }
        }
    }
}

static void discover_inputs(void)
{
    DIR *d = opendir("/dev/input");
    struct dirent *de;
    char *names[64];
    int n = 0;
    if (!d)
        return;
    while ((de = readdir(d)) != NULL) {
        if (strncmp(de->d_name, "event", 5) == 0 &&
            isdigit((unsigned char)de->d_name[5]) && n < 64)
            names[n++] = strdup(de->d_name);
    }
    closedir(d);
    qsort(names, n, sizeof(char *), cmp_suffix);
    for (int i = 0; i < n && ninputs < MAX_INPUTS; i++) {
        char path[64];
        int fd;
        snprintf(path, sizeof(path), "/dev/input/%s", names[i]);
        fd = open(path, O_RDONLY | O_NONBLOCK | O_CLOEXEC);
        if (fd < 0) {
            free(names[i]);
            continue;
        }
        inputs[ninputs].fd = fd;
        snprintf(inputs[ninputs].dev, sizeof(inputs[ninputs].dev), "%s", names[i]);
        memset(inputs[ninputs].name, 0, sizeof(inputs[ninputs].name));
        if (ioctl(fd, EVIOCGNAME(sizeof(inputs[ninputs].name) - 1),
                  inputs[ninputs].name) < 0)
            snprintf(inputs[ninputs].name, sizeof(inputs[ninputs].name), "?");
        ninputs++;
        free(names[i]);
    }
}

/* ---------- line request ---------- */

static uint64_t bias_flag(void)
{
    switch (opt_bias) {
    case 1: return GPIO_V2_LINE_FLAG_BIAS_PULL_UP;
    case 2: return GPIO_V2_LINE_FLAG_BIAS_PULL_DOWN;
    default: return 0;
    }
}

/*
 * returns line fd >= 0 on success.
 * *edge_out = 1 if edge events armed, 0 if input-only (polled).
 * returns -1 and sets *err (errno) on failure.
 */
static int request_one(int chipfd, unsigned int offset, int want_edge,
                       int *edge_out, int *err)
{
    struct gpio_v2_line_request req;
    uint64_t flags = GPIO_V2_LINE_FLAG_INPUT | bias_flag();
    int try, last_err = 0;

    for (try = 0; try < 4; try++) {
        uint64_t fl = flags;
        int use_db_attr = 0;

        switch (try) {
        case 0: /* edges + hw debounce attr (if driver supports) */
            if (!want_edge) { continue; }
            fl |= GPIO_V2_LINE_FLAG_EDGE_RISING | GPIO_V2_LINE_FLAG_EDGE_FALLING;
            use_db_attr = (opt_debounce_ms > 0);
            break;
        case 1: /* edges, no hw debounce */
            if (!want_edge) { continue; }
            fl |= GPIO_V2_LINE_FLAG_EDGE_RISING | GPIO_V2_LINE_FLAG_EDGE_FALLING;
            break;
        case 2: /* input only, with bias -> polled */
            break;
        case 3: /* input only, no bias */
            fl = GPIO_V2_LINE_FLAG_INPUT;
            break;
        }

        memset(&req, 0, sizeof(req));
        req.offsets[0] = offset;
        req.num_lines = 1;
        req.event_buffer_size = 16;
        snprintf(req.consumer, sizeof(req.consumer), "keymon");
        req.config.flags = fl;
        if (use_db_attr) {
            req.config.num_attrs = 1;
            req.config.attrs[0].attr.id = GPIO_V2_LINE_ATTR_ID_DEBOUNCE;
            req.config.attrs[0].attr.debounce_period_us = (uint64_t)opt_debounce_ms * 1000;
            req.config.attrs[0].mask = 1;
        }
        if (ioctl(chipfd, GPIO_V2_GET_LINE_IOCTL, &req) == 0) {
            int lfd = req.fd;
            int fl2 = fcntl(lfd, F_GETFL, 0);
            if (fl2 >= 0)
                fcntl(lfd, F_SETFL, fl2 | O_NONBLOCK);
            *edge_out = (try <= 1) ? 1 : 0;
            *err = last_err;    /* errno of the last failed attempt (for diagnostics) */
            return lfd;
        }
        last_err = errno;
        *err = errno;
        if (*err == EBUSY || *err == EPERM || *err == ENODEV || *err == EACCES)
            break;      /* no point retrying */
        /* EINVAL / EOPNOTSUPP: fall through to next, less demanding attempt */
    }
    *edge_out = 0;
    return -1;
}

static int read_value(int lfd, int *val)
{
    struct gpio_v2_line_values v;
    memset(&v, 0, sizeof(v));
    v.mask = 1;
    if (ioctl(lfd, GPIO_V2_LINE_GET_VALUES_IOCTL, &v) < 0)
        return -1;
    *val = (int)(v.bits & 1);
    return 0;
}

/* ---------- filter ---------- */

static int parse_filter(const char *spec, struct filter *f)
{
    memset(f, 0, sizeof(*f));
    if (strchr(spec, ':')) {
        char tmp[64];
        char *colon;
        snprintf(tmp, sizeof(tmp), "%s", spec);
        colon = strchr(tmp, ':');
        *colon = 0;
        f->kind = 3;
        snprintf(f->chip, sizeof(f->chip), "%s", tmp);
        f->offset = atoi(colon + 1);
        return 0;
    }
    if (isdigit((unsigned char)spec[0])) {
        f->kind = 2;
        f->gpio = atoi(spec);
        return 0;
    }
    if ((spec[0] == 'P' || spec[0] == 'p') && isalpha((unsigned char)spec[1])) {
        f->kind = 1;
        snprintf(f->pin, sizeof(f->pin), "P%c%s", toupper((unsigned char)spec[1]), spec + 2);
        return 0;
    }
    return -1;
}

static int line_matches(const struct line *l)
{
    const struct chip *c = &chips[l->chip];

    if (nchipfilters) {
        int hit = 0;
        for (int i = 0; i < nchipfilters; i++) {
            if (strcmp(chip_filters[i], c->name) == 0 ||
                strcmp(chip_filters[i], c->label) == 0 ||
                strcmp(chip_filters[i], c->dev) == 0) {
                hit = 1;
                break;
            }
        }
        if (!hit)
            return 0;
    }
    if (nfilters == 0)
        return 1;
    for (int i = 0; i < nfilters; i++) {
        const struct filter *f = &filters[i];
        if (f->kind == 1 && strcasecmp(f->pin, l->pin) == 0)
            return 1;
        if (f->kind == 2 && l->gpio == f->gpio)
            return 1;
        if (f->kind == 3 &&
            (strcmp(f->chip, c->name) == 0 || strcmp(f->chip, c->label) == 0 ||
             strcmp(f->chip, c->dev) == 0) &&
            (int)l->offset == f->offset)
            return 1;
    }
    return 0;
}

/* returns meta[] entry for a line or NULL */
static struct gpio_meta *line_meta(const struct line *l)
{
    if (l->gpio < 0 || l->gpio >= MAX_GPIO || !meta[l->gpio].seen)
        return NULL;
    return &meta[l->gpio];
}

/* ---------- key names ---------- */

static const char *key_name(unsigned int code)
{
    switch (code) {
    case KEY_POWER: return "KEY_POWER";
    case KEY_POWER2: return "KEY_POWER2";
    case KEY_VOLUMEUP: return "KEY_VOLUMEUP";
    case KEY_VOLUMEDOWN: return "KEY_VOLUMEDOWN";
    case KEY_MUTE: return "KEY_MUTE";
    case KEY_HOME: return "KEY_HOME";
    case KEY_BACK: return "KEY_BACK";
    case KEY_MENU: return "KEY_MENU";
    case KEY_ENTER: return "KEY_ENTER";
    case KEY_ESC: return "KEY_ESC";
    case KEY_UP: return "KEY_UP";
    case KEY_DOWN: return "KEY_DOWN";
    case KEY_LEFT: return "KEY_LEFT";
    case KEY_RIGHT: return "KEY_RIGHT";
    case KEY_OK: return "KEY_OK";
    case KEY_SELECT: return "KEY_SELECT";
    case KEY_PLAYPAUSE: return "KEY_PLAYPAUSE";
    case KEY_RECORD: return "KEY_RECORD";
    case KEY_0: return "KEY_0";
    case KEY_1: return "KEY_1";
    case KEY_2: return "KEY_2";
    case KEY_3: return "KEY_3";
    case KEY_4: return "KEY_4";
    case KEY_5: return "KEY_5";
    case KEY_6: return "KEY_6";
    case KEY_7: return "KEY_7";
    case KEY_8: return "KEY_8";
    case KEY_9: return "KEY_9";
    default: return NULL;
    }
}

/* ---------- output of events ---------- */

static void emit_gpio_event(const struct line *l, int value, int rising, int64_t ts)
{
    const struct chip *c = &chips[l->chip];
    char tbuf[32];
    snprintf(tbuf, sizeof(tbuf), "%10.6f", (double)(ts - t0_ns) / 1e9);
    emit("[+%s] GPIO  gpio=%d  pin=%-5s chip=%s line=%u  %-7s value=%d (%s)\n",
         tbuf, l->gpio, l->pin, c->name, l->offset,
         rising ? "RISING" : "FALLING", value, value ? "high" : "low");
}

static void emit_input_event(int idx, unsigned int code, int value, int64_t ts)
{
    char tbuf[32];
    const char *kn = key_name(code);
    const char *vs = value == 1 ? "press" : value == 0 ? "release" : "repeat";
    snprintf(tbuf, sizeof(tbuf), "%10.6f", (double)(ts - t0_ns) / 1e9);
    emit("[+%s] INPUT %s \"%s\"  %s code=%u  value=%d (%s)\n",
         tbuf, inputs[idx].dev, inputs[idx].name,
         kn ? kn : "KEY_?", code, value, vs);
}

/* ---------- arming ---------- */

static void arm_lines(void)
{
    int armed = 0, edge = 0, polled = 0;
    int skip_used = 0, skip_mux = 0, skip_noinfo = 0, fail = 0;
    int skip_logged = 0;

    for (int i = 0; i < nlines_total; i++) {
        struct line *l = &lines[i];
        const struct chip *c = &chips[l->chip];
        int matched = line_matches(l);

        if (!matched)
            continue;

        if (l->state == 1 || l->state == 2) {
            if (l->state == 1) skip_mux++; else skip_used++;
            if ((opt_verbose || nfilters || nchipfilters) && skip_logged < MAX_SKIP_LOG) {
                emit("skip  gpio=%d pin=%-5s %s:%u  %s (%s)\n", l->gpio, l->pin,
                     c->name, l->offset,
                     l->state == 1 ? "muxed-to-peripheral" : "claimed-by-driver",
                     l->owner);
                skip_logged++;
            }
            continue;
        }
        if (l->state == 3 && !opt_force) {
            skip_noinfo++;
            if ((opt_verbose || nfilters || nchipfilters) && skip_logged < MAX_SKIP_LOG) {
                emit("skip  gpio=%d pin=%-5s %s:%u  %s\n",
                     l->gpio, l->pin, c->name, l->offset,
                     c->have_pinmux ? "unlisted-by-pinctrl-driver" : "no-pinmux-info");
                skip_logged++;
            }
            continue;
        }

        {
            int isedge = 0, err = 0;
            int lfd = request_one(c->fd, l->offset, 1, &isedge, &err);
            if (lfd < 0) {
                if (err == EBUSY || err == EPERM) {
                    l->state = 2;
                    skip_used++;
                    if ((opt_verbose || nfilters || nchipfilters) && skip_logged < MAX_SKIP_LOG) {
                        emit("skip  gpio=%d pin=%-5s %s:%u  busy (%s)\n",
                             l->gpio, l->pin, c->name, l->offset, strerror(err));
                        skip_logged++;
                    }
                } else {
                    fail++;
                    if (opt_verbose && skip_logged < MAX_SKIP_LOG) {
                        emit("fail  gpio=%d pin=%-5s %s:%u  %s\n",
                             l->gpio, l->pin, c->name, l->offset, strerror(err));
                        skip_logged++;
                    }
                }
                continue;
            }
            l->lfd = lfd;
            l->mode = isedge ? 1 : 2;
            l->last = -1;
            read_value(lfd, &l->last);
            armed++;
            if (isedge) edge++; else polled++;
            if (!isedge && (opt_verbose || nfilters))
                emit("arm   gpio=%d pin=%-5s %s:%u  edge-irq unsupported (%s) -> polled\n",
                     l->gpio, l->pin, c->name, l->offset, strerror(err));
        }
    }

    emit("gpio: armed %d lines (edge-irq=%d polled=%d)  skipped: claimed=%d muxed=%d unlisted/noinfo=%d failed=%d\n",
         armed, edge, polled, skip_used, skip_mux, skip_noinfo, fail);
    if (skip_noinfo)
        emit("note: %d pins skipped (not exposed as GPIO by the pinctrl driver, or PMIC GPIO not armed)\n",
             skip_noinfo);
}

/* ---------- list mode ---------- */

static void list_mode(void)
{
    emit("keymon " VERSION " - CC-A80 gpio / input inventory\n");
    for (int ci = 0; ci < nchips; ci++) {
        struct chip *c = &chips[ci];
        emit("\n[%s] %s  label=%s  lines=%u  legacy-gpio-base=%d  (%s)\n",
             c->name, c->dev, c->label, c->nlines, c->base, chip_kind(c));
        emit("  line  gpio  pin    state     dir  lvl  owner/consumer\n");
        for (int i = 0; i < nlines_total; i++) {
            struct line *l = &lines[i];
            const char *st;
            int lvl = -1, dir = -1;
            char buf[48] = "-";

            if (l->chip != ci)
                continue;
            switch (l->state) {
            case 0: st = "free"; break;
            case 1: st = "muxed"; break;
            case 2: st = "claimed"; break;
            default: st = c->have_pinmux ? "unlisted" : "noinfo"; break;
            }

            if (l->state == 0) {
                int isedge = 0, err = 0, lfd;
                lfd = request_one(c->fd, l->offset, 0, &isedge, &err);
                if (lfd >= 0) {
                    if (read_value(lfd, &lvl) == 0)
                        dir = 0;
                    close(lfd);
                } else if (err == EBUSY) {
                    st = "claimed";
                }
            }
            if (l->gpio >= 0 && meta[l->gpio].seen) {
                if (lvl < 0 && meta[l->gpio].level >= 0)
                    lvl = meta[l->gpio].level;
                if (dir < 0 && meta[l->gpio].dir_out >= 0)
                    dir = meta[l->gpio].dir_out;
            }
            {
                struct gpio_meta *gm = line_meta(l);
                if (gm) {
                    if (gm->level >= 0)
                        lvl = gm->level;
                    if (gm->dir_out >= 0)
                        dir = gm->dir_out;
                }
            }
            if (l->owner[0])
                snprintf(buf, sizeof(buf), "%s", l->owner);
            emit("  %4u  %4d  %-5s  %-8s  %-3s  %-3s  %s\n",
                 l->offset, l->gpio, l->pin, st,
                 dir < 0 ? "-" : (dir ? "out" : "in"),
                 lvl < 0 ? "-" : (lvl ? "hi" : "lo"),
                 buf);
        }
    }
    emit("\ninput devices:\n");
    if (!ninputs)
        emit("  (none)\n");
    for (int i = 0; i < ninputs; i++)
        emit("  /dev/input/%s  \"%s\"\n", inputs[i].dev, inputs[i].name);
}

/* ---------- event loop ---------- */

struct fdmap {
    int kind;   /* 1 = gpio line, 2 = input */
    int idx;
};

static void run_loop(void)
{
    static struct pollfd pfds[MAX_FDS];
    static struct fdmap fmap[MAX_FDS];
    int npolled = 0;
    char tbuf[32];
    int64_t settle_until = mono_ns() + 400000000LL;   /* 申请后前 0.4s 电平稳定期，忽略毛刺 */

    for (int i = 0; i < nlines_total; i++)
        if (lines[i].mode == 2)
            npolled++;

    while (!stop_flag) {
        int nf = 0;
        int timeout = npolled ? 10 : 1000;
        int r;

        for (int i = 0; i < nlines_total; i++) {
            struct line *l = &lines[i];
            if (l->mode == 0 || l->lfd < 0)
                continue;
            pfds[nf].fd = l->lfd;
            pfds[nf].events = POLLIN;
            fmap[nf].kind = 1;
            fmap[nf].idx = i;
            nf++;
        }
        for (int i = 0; i < ninputs; i++) {
            pfds[nf].fd = inputs[i].fd;
            pfds[nf].events = POLLIN;
            fmap[nf].kind = 2;
            fmap[nf].idx = i;
            nf++;
        }

        if (opt_seconds > 0) {
            int64_t left_ms = (int64_t)opt_seconds * 1000 - (mono_ns() - t0_ns) / 1000000;
            if (left_ms <= 0)
                break;
            if (left_ms < timeout)
                timeout = (int)left_ms;
        }

        r = poll(pfds, nf, timeout);
        if (r < 0) {
            if (errno == EINTR)
                continue;
            perror("poll");
            break;
        }

        for (int k = 0; k < nf && r > 0; k++) {
            if (!(pfds[k].revents & (POLLIN | POLLERR | POLLHUP)))
                continue;
            if (pfds[k].revents & POLLIN)
                r--;
            if (fmap[k].kind == 1) {
                struct line *l = &lines[fmap[k].idx];
                struct gpio_v2_line_event ev;
                for (;;) {
                    ssize_t n = read(l->lfd, &ev, sizeof(ev));
                    if (n < 0) {
                        if (errno == EAGAIN || errno == EWOULDBLOCK)
                            break;
                        break;
                    }
                    if (n != (ssize_t)sizeof(ev))
                        break;
                    {
                        int rising = (ev.id == GPIO_V2_LINE_EVENT_RISING_EDGE);
                        int value = rising ? 1 : 0;
                        int64_t ts = (int64_t)ev.timestamp_ns;
                        if (ts <= 0)
                            ts = mono_ns();
                        if (ts < settle_until) {
                            l->last = value;
                            continue;
                        }
                        if (opt_debounce_ms > 0 && l->last_ev_ns &&
                            ts - l->last_ev_ns < (int64_t)opt_debounce_ms * 1000000LL) {
                            l->dropped++;
                            continue;
                        }
                        l->last_ev_ns = ts;
                        l->last = value;
                        l->events++;
                        emit_gpio_event(l, value, rising, ts);
                    }
                }
            } else {
                int idx = fmap[k].idx;
                struct input_event ie;
                for (;;) {
                    ssize_t n = read(inputs[idx].fd, &ie, sizeof(ie));
                    if (n != (ssize_t)sizeof(ie))
                        break;
                    if (ie.type == EV_KEY) {
                        int64_t ts = mono_ns();
                        input_event_count++;
                        emit_input_event(idx, ie.code, ie.value, ts);
                    }
                }
            }
        }

        /* polled (non-edge-capable) lines */
        if (npolled) {
            for (int i = 0; i < nlines_total; i++) {
                struct line *l = &lines[i];
                int v;
                if (l->mode != 2)
                    continue;
                if (read_value(l->lfd, &v) == 0 && v != l->last) {
                    int64_t ts = mono_ns();
                    if (ts < settle_until) {
                        l->last = v;
                        continue;
                    }
                    if (opt_debounce_ms > 0 && l->last_ev_ns &&
                        ts - l->last_ev_ns < (int64_t)opt_debounce_ms * 1000000LL)
                        continue;
                    l->last_ev_ns = ts;
                    l->last = v;
                    l->events++;
                    emit_gpio_event(l, v, v, ts);
                }
            }
        }
    }

    {
        unsigned long total = 0;
        for (int i = 0; i < nlines_total; i++)
            total += lines[i].events;
        snprintf(tbuf, sizeof(tbuf), "%.3f", (double)(mono_ns() - t0_ns) / 1e9);
        emit("\nkeymon: stopped after %ss, %lu gpio event(s), %lu input key event(s)\n",
             tbuf, total, input_event_count);
    }
}

/* ---------- usage ---------- */

static void usage(FILE *out)
{
    fprintf(out,
"keymon " VERSION " - CC-A80 (Cubieboard4 / A80) 按键/GPIO 检测工具\n"
"\n"
"用法: keymon [选项]\n"
"  不带选项直接运行: 监听所有空闲 GPIO 的双边沿 + 所有 /dev/input/event* 的按键事件，\n"
"  按下按键即打印该 GPIO 的 id(全局编号/端口名/chip:line)和电平值。\n"
"\n"
"选项:\n"
"  -l, --list            列出所有 GPIO 线（状态/方向/电平/占用者）和输入设备后退出\n"
"  -g, --gpio SPEC       只监听指定引脚；SPEC 可为端口名 PL5 / PH6，全局编号 357，\n"
"                        或 chip:line 如 gpiochip0:5；可重复或用逗号分隔\n"
"  -G, --no-gpio         不监听 GPIO（只监听 input 事件，如板载电源键）\n"
"  -I, --no-input        不监听 /dev/input/event*\n"
"  -d, --debounce MS     软件防抖窗口，默认 30ms；0 关闭\n"
"      --bias MODE       申请时的偏置: as-is(默认) | pull-up | pull-down\n"
"                        （按键接 GND 且无外部上拉时建议 --bias pull-up）\n"
"  -t, --time SEC        运行 SEC 秒后自动退出（默认一直运行）\n"
"  -o, --output FILE     事件同时追加写入 FILE\n"
"  -v, --verbose         打印被跳过的 GPIO（已占用/复用/无 pinmux 信息）\n"
"      --force           允许申请没有 pinmux 信息的芯片上的线（危险: AXP GPIO 等）\n"
"  -h, --help            显示本帮助\n"
"  -V, --version         显示版本\n"
"\n"
"输出示例:\n"
"  [+ 12.345678] GPIO  gpio=357  pin=PL5   chip=gpiochip0 line=5  FALLING value=0 (low)\n"
"  [+ 12.678901] GPIO  gpio=357  pin=PL5   chip=gpiochip0 line=5  RISING  value=1 (high)\n"
"  [+ 15.000123] INPUT event0 \"axp20x-pek\"  KEY_POWER code=116  value=1 (press)\n"
"\n"
"gpio 编号说明: legacy 全局编号 = /sys/class/gpio/gpioN 的 N；\n"
"  gpiochip1(6000800.pinctrl) = PIO PA..PH, gpio = bank*32 + pin (PA0=0 … PH31=255);\n"
"  gpiochip0(8002c00.pinctrl) = R_PIO, gpio 352..383=PL0..31, 384..415=PM0..31, 416..447=PN0..31;\n"
"  gpiochip2(axp20x-gpio)     = AXP809 GPIO0/1 (gpio 512/513)，默认不申请。\n");
}

int main(int argc, char **argv)
{
    static const struct option longopts[] = {
        { "list",     no_argument,       0, 'l' },
        { "gpio",     required_argument, 0, 'g' },
        { "chip",     required_argument, 0, 'c' },
        { "no-gpio",  no_argument,       0, 'G' },
        { "no-input", no_argument,       0, 'I' },
        { "debounce", required_argument, 0, 'd' },
        { "bias",     required_argument, 0, 1000 },
        { "time",     required_argument, 0, 't' },
        { "output",   required_argument, 0, 'o' },
        { "verbose",  no_argument,       0, 'v' },
        { "force",    no_argument,       0, 1001 },
        { "help",     no_argument,       0, 'h' },
        { "version",  no_argument,       0, 'V' },
        { 0, 0, 0, 0 }
    };
    int c;

    while ((c = getopt_long(argc, argv, "lg:c:GId:t:o:vhV", longopts, NULL)) != -1) {
        switch (c) {
        case 'l': opt_list = 1; break;
        case 'G': opt_no_gpio = 1; break;
        case 'I': opt_no_input = 1; break;
        case 'd': opt_debounce_ms = atoi(optarg); if (opt_debounce_ms < 0) opt_debounce_ms = 0; break;
        case 't': opt_seconds = atoi(optarg); break;
        case 'o': opt_output = optarg; break;
        case 'v': opt_verbose = 1; break;
        case 1000:
            if (strcmp(optarg, "pull-up") == 0) opt_bias = 1;
            else if (strcmp(optarg, "pull-down") == 0) opt_bias = 2;
            else if (strcmp(optarg, "as-is") == 0) opt_bias = 0;
            else { fprintf(stderr, "unknown bias: %s\n", optarg); return 2; }
            break;
        case 1001: opt_force = 1; break;
        case 'V': printf("keymon %s\n", VERSION); return 0;
        case 'h': usage(stdout); return 0;
        case 'g': {
            char tmp[128];
            char *tok, *save = NULL;
            snprintf(tmp, sizeof(tmp), "%s", optarg);
            for (tok = strtok_r(tmp, ",", &save); tok; tok = strtok_r(NULL, ",", &save)) {
                if (nfilters >= MAX_FILTER) break;
                if (parse_filter(tok, &filters[nfilters]) == 0)
                    nfilters++;
                else
                    fprintf(stderr, "warning: bad --gpio spec: %s\n", tok);
            }
            break;
        }
        case 'c':
            if (nchipfilters < MAX_FILTER)
                snprintf(chip_filters[nchipfilters++], sizeof(chip_filters[0]), "%s", optarg);
            break;
        default: usage(stderr); return 2;
        }
    }

    if (optind < argc) {
        fprintf(stderr, "unexpected argument: %s\n", argv[optind]);
        usage(stderr);
        return 2;
    }

    if (opt_output) {
        logfp = fopen(opt_output, "a");
        if (!logfp) {
            fprintf(stderr, "cannot open output %s: %s\n", opt_output, strerror(errno));
            return 1;
        }
    }

    t0_ns = mono_ns();
    discover_chips();
    if (!nchips) {
        fprintf(stderr, "error: no /dev/gpiochip* found (need root and CONFIG_GPIO_CDEV)\n");
        return 1;
    }
    {
        int anypinmux = 0;
        for (int i = 0; i < nchips; i++)
            anypinmux |= chips[i].have_pinmux;
        if (!anypinmux && !opt_no_gpio && !opt_force) {
            fprintf(stderr,
                "error: cannot read /sys/kernel/debug/pinctrl/*/pinmux-pins;\n"
                "       refusing to request GPIOs without knowing which pins are muxed to peripherals.\n"
                "       mount debugfs (mount -t debugfs none /sys/kernel/debug) or pass --force.\n");
            return 1;
        }
    }
    build_lines();
    discover_inputs();

    if (opt_list) {
        list_mode();
        return 0;
    }

    /* startup banner */
    emit("keymon " VERSION " - CC-A80 GPIO/input key monitor\n");
    for (int i = 0; i < nchips; i++) {
        struct chip *ch = &chips[i];
        if (ch->base >= 0)
            emit("  %s  %s  label=%s  lines=%u  gpio=%d..%d  [%s]\n",
                 ch->name, ch->dev, ch->label, ch->nlines, ch->base,
                 ch->base + (int)ch->nlines - 1, chip_kind(ch));
        else
            emit("  %s  %s  label=%s  lines=%u  gpio-base=?  [%s]\n",
                 ch->name, ch->dev, ch->label, ch->nlines, chip_kind(ch));
    }

    if (!opt_no_gpio) {
        emit("arming GPIO lines (bias=%s, debounce=%dms) ...\n",
             opt_bias == 1 ? "pull-up" : opt_bias == 2 ? "pull-down" : "as-is",
             opt_debounce_ms);
        arm_lines();
    }
    if (!opt_no_input) {
        emit("input: %d device(s)", ninputs);
        for (int i = 0; i < ninputs; i++)
            emit("%s %s \"%s\"", i ? ";" : "", inputs[i].dev, inputs[i].name);
        emit("\n");
    }
    emit("ready. 按下按键即可看到事件（Ctrl-C 退出）%s\n",
         opt_seconds > 0 ? " ..." : "");

    signal(SIGINT, on_signal);
    signal(SIGTERM, on_signal);
    signal(SIGPIPE, SIG_IGN);

    if (!opt_no_gpio || !opt_no_input)
        run_loop();

    if (logfp)
        fclose(logfp);
    return 0;
}