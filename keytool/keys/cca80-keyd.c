/*
 * cca80-keyd - CC-A80 (Cubieboard4, Allwinner A80) on-board key adapter
 *
 * Hardware facts (from CubieTech CC-A80 V1.2 schematic, 2014-12-03):
 *   - PWER  (SW7 "POWER/ON") -> AXP809 PWRON (PEK) -> /dev/input/event0 "axp20x-pek" KEY_POWER.
 *       AXP809 also has a hardware "PEK off" timer (sysfs: .../axp221-pek/shutdown,
 *       4000/6000/8000/10000 ms): holding PWER that long cuts PMIC power in hardware.
 *   - RESET (SW6) -> pulls AP-RESET# (A80 nRESET, ball C26) low directly. It is a pure
 *       hardware reset: no GPIO, no interrupt, Linux never runs while the key is held.
 *   - BOOT  (SW8, "U_BOOT") -> pulls the A80 UBOOT strap pin (ball A21) low; sampled by
 *       BROM at power-on to enter FEL/USB flashing mode. Pure boot strap, invisible to Linux.
 *
 * This daemon implements what the hardware allows:
 *   1) PWER held >= POWER_HOLD_MS (default 5000 ms) -> raise the AXP809 hardware PEK
 *      shutdown time to 10000 ms (so the PMU does not hard-cut at 6 s) and request an
 *      orderly "systemctl poweroff". Shorter presses are only logged.
 *   2) RESET is an instant hard reset, so "hold 5 s" cannot be sensed. Instead the
 *      boot-time counter ("reset-tick" / "reset-clear") turns N (default 3) rapid
 *      RESET-key hard resets into a factory-reset trigger.
 *      Only real RESET-key presses count: pulling DC power and re-applying it must
 *      NOT advance the counter. To tell the two apart the counter uses the AXP809
 *      PEK register (REG 0x36, default 0x59) as a persistent marker:
 *        - bits[1:0] shutdown time  (sysfs .../axp221-pek/shutdown): 4000/6000/8000/10000 ms
 *          PMIC power-on default is 6000 ms. We "arm" it to PEK_SHUTDOWN_MS (10000 ms).
 *        - bits[7:6] startup time   (sysfs .../axp221-pek/startup): 128/1000/2000/3000 ms
 *          PMIC power-on default is 1000 ms. reset-clear "disarms" it to 3000 ms.
 *      The register is powered by the PMIC's always-on domain (same one that keeps the
 *      PMIC alive while the SoC resets), so it survives RESET (A80 nRESET) and is reset
 *      to 0x59 when DC power is actually removed:
 *        shutdown=10000, startup=1000  -> state left by this daemon = armed => hard reset counts
 *        shutdown=*,     startup=3000  -> left by reset-clear before a clean reboot => clean
 *        shutdown=6000,  startup=1000  -> PMIC cold power-on (power was pulled / first plug-in) => clean
 *      (debugfs regmap writes are not usable here: this kernel builds regmap debugfs
 *      "registers" as 0400 read-only, so write() always returns EINVAL.)
 *   3) BOOT needs no software: hold BOOT while powering on -> BROM FEL.
 *
 * Build: arm-linux-gnueabihf-gcc -static -O2 -Wall -o cca80-keyd cca80-keyd.c
 */
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <glob.h>
#include <linux/input.h>
#include <poll.h>
#include <signal.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/stat.h>
#include <sys/types.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

#define KEYD_VERSION "1.1"

#define CFG_PATH        "/etc/cca80-keys/keyd.conf"
#define STATE_DIR       "/var/lib/cca80-keys"
#define STATE_FILE      STATE_DIR "/reset.state"
#define BASELINE_DIR    STATE_DIR "/factory-baseline"
#define FACTORY_SCRIPT  "/usr/local/sbin/cca80-factory-reset"

/* AXP809 REG 0x36 (PEK) field encodings, see axp20x-pek sysfs in mainline. */
#define PEK_SHUTDOWN_DEFAULT_MS 6000   /* REG 0x36 reset value 0x59: bits[1:0]=01 */
#define MARK_STARTUP_DEFAULT_MS 1000   /* REG 0x36 reset value 0x59: bits[7:6]=01 */
#define MARK_STARTUP_DISARM_MS  3000   /* written by reset-clear before clean reboot */

struct cfg {
    int  power_hold_ms;     /* PWER hold time that triggers poweroff          */
    int  pek_shutdown_ms;   /* AXP809 hardware PEK-off time we program        */
    int  reset_window_s;    /* max seconds between rapid RESET hard resets    */
    int  reset_count;       /* how many rapid hard resets trigger factory rst */
    int  dry_run;           /* 1 = log actions only                           */
    int  no_grab;           /* 1 = do not EVIOCGRAB the power key             */
};

static struct cfg g_cfg = {
    .power_hold_ms   = 5000,
    .pek_shutdown_ms = 10000,
    .reset_window_s  = 60,
    .reset_count     = 3,
    .dry_run         = 0,
    .no_grab         = 0,
};

static volatile sig_atomic_t g_stop;

/* ------------------------------------------------------------------ helpers */

static void logmsg(const char *fmt, ...)
{
    char ts[32];
    time_t t = time(NULL);
    struct tm tm;
    localtime_r(&t, &tm);
    strftime(ts, sizeof(ts), "%Y-%m-%d %H:%M:%S", &tm);

    va_list ap;
    fprintf(stderr, "%s cca80-keyd: ", ts);
    va_start(ap, fmt);
    vfprintf(stderr, fmt, ap);
    va_end(ap);
    fputc('\n', stderr);
    fflush(stderr);
}

static uint64_t now_ms(void)
{
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000ULL + (uint64_t)ts.tv_nsec / 1000000ULL;
}

static void sleep_ms(int ms)
{
    struct timespec ts = { ms / 1000, (long)(ms % 1000) * 1000000L };
    while (nanosleep(&ts, &ts) == -1 && errno == EINTR)
        ;
}

static int read_int_file(const char *path, int *out)
{
    FILE *f = fopen(path, "r");
    if (!f)
        return -1;
    int v = 0;
    int r = fscanf(f, "%d", &v);
    fclose(f);
    if (r != 1)
        return -1;
    *out = v;
    return 0;
}

static int write_str_file(const char *path, const char *s)
{
    int fd = open(path, O_WRONLY | O_CLOEXEC);
    if (fd < 0)
        return -1;
    ssize_t n = write(fd, s, strlen(s));
    int e = errno;
    close(fd);
    errno = e;
    return (n == (ssize_t)strlen(s)) ? 0 : -1;
}

static int run_cmd(char *const argv[])
{
    pid_t pid = fork();
    if (pid < 0)
        return -1;
    if (pid == 0) {
        int devnull = open("/dev/null", O_RDONLY);
        if (devnull >= 0) {
            dup2(devnull, STDIN_FILENO);
            close(devnull);
        }
        execvp(argv[0], argv);
        _exit(127);
    }
    int st = 0;
    while (waitpid(pid, &st, 0) < 0 && errno == EINTR)
        ;
    if (WIFEXITED(st))
        return WEXITSTATUS(st);
    return 128 + (WIFSIGNALED(st) ? WTERMSIG(st) : 0);
}

/* ------------------------------------------------------------------- config */

static char *trim(char *s)
{
    while (*s == ' ' || *s == '\t')
        s++;
    char *e = s + strlen(s);
    while (e > s && (e[-1] == ' ' || e[-1] == '\t' || e[-1] == '\r' || e[-1] == '\n'))
        *--e = '\0';
    return s;
}

static void load_config(const char *path)
{
    FILE *f = fopen(path, "r");
    if (!f)
        return; /* keep defaults */
    char line[256];
    int lineno = 0;
    while (fgets(line, sizeof(line), f)) {
        lineno++;
        char *s = trim(line);
        if (*s == '\0' || *s == '#')
            continue;
        char *eq = strchr(s, '=');
        if (!eq) {
            logmsg("config %s:%d: missing '=' ignored", path, lineno);
            continue;
        }
        *eq = '\0';
        char *k = trim(s), *v = trim(eq + 1);
        int iv = atoi(v);
        if (!strcmp(k, "POWER_HOLD_MS"))
            g_cfg.power_hold_ms = iv;
        else if (!strcmp(k, "PEK_SHUTDOWN_MS"))
            g_cfg.pek_shutdown_ms = iv;
        else if (!strcmp(k, "RESET_WINDOW_S"))
            g_cfg.reset_window_s = iv;
        else if (!strcmp(k, "RESET_COUNT"))
            g_cfg.reset_count = iv;
        else if (!strcmp(k, "DRY_RUN"))
            g_cfg.dry_run = iv ? 1 : 0;
        else if (!strcmp(k, "NO_GRAB"))
            g_cfg.no_grab = iv ? 1 : 0;
        else
            logmsg("config %s:%d: unknown key '%s' ignored", path, lineno, k);
    }
    fclose(f);

    if (g_cfg.power_hold_ms < 100 || g_cfg.power_hold_ms > 600000) {
        logmsg("config: POWER_HOLD_MS out of range, reset to 5000");
        g_cfg.power_hold_ms = 5000;
    }
    /* AXP809 only supports 4000/6000/8000/10000 ms.
     * 6000 is the REG 0x36 power-on default, so it cannot be used as the "armed"
     * value without making every cold power-on look like a RESET-key hard reset. */
    if (g_cfg.pek_shutdown_ms != 4000 && g_cfg.pek_shutdown_ms != 6000 &&
        g_cfg.pek_shutdown_ms != 8000 && g_cfg.pek_shutdown_ms != 10000) {
        logmsg("config: PEK_SHUTDOWN_MS %d not 4000/6000/8000/10000, using 10000",
               g_cfg.pek_shutdown_ms);
        g_cfg.pek_shutdown_ms = 10000;
    }
    if (g_cfg.pek_shutdown_ms == PEK_SHUTDOWN_DEFAULT_MS) {
        logmsg("config: PEK_SHUTDOWN_MS=6000 is the AXP809 power-on default and collides with "
               "the RESET marker; using 10000");
        g_cfg.pek_shutdown_ms = 10000;
    }
    if (g_cfg.reset_window_s < 10)
        g_cfg.reset_window_s = 10;
    if (g_cfg.reset_count < 2)
        g_cfg.reset_count = 2;
}

/* -------------------------------------------------------------- hw discovery */

/* sysfs knob created by the mainline axp20x-pek driver (0644, ms value). */
static char g_pek_shutdown[512];

static int find_pek_sysfs(void)
{
    static const char *pats[] = {
        "/sys/devices/platform/soc@20000/*/*/axp221-pek/shutdown",
        "/sys/devices/platform/soc@20000/*/*/axp20x-pek/shutdown",
        "/sys/devices/platform/soc@20000/*/*/*/axp221-pek/shutdown",
        NULL,
    };
    for (int i = 0; pats[i]; i++) {
        glob_t g;
        if (glob(pats[i], 0, NULL, &g) == 0 && g.gl_pathc > 0) {
            snprintf(g_pek_shutdown, sizeof(g_pek_shutdown), "%s", g.gl_pathv[0]);
            globfree(&g);
            return 0;
        }
        globfree(&g);
    }
    return -1;
}

/* Build "<pek dir>/<attr>" for attr = "shutdown" or "startup". */
static int pek_attr_path(const char *attr, char *out, size_t out_sz)
{
    if (g_pek_shutdown[0] == '\0' && find_pek_sysfs() < 0)
        return -1;
    snprintf(out, out_sz, "%s", g_pek_shutdown);
    char *p = strrchr(out, '/');
    if (!p)
        return -1;
    snprintf(p, out_sz - (size_t)(p - out), "/%s", attr);
    return 0;
}

static int read_pek_attr(const char *attr, int *out)
{
    char path[512];
    if (pek_attr_path(attr, path, sizeof(path)) < 0)
        return -1;
    return read_int_file(path, out);
}

/* Returns 0 if the attribute already holds `ms` or the write succeeded. */
static int set_pek_attr(const char *attr, int ms, const char *what)
{
    char path[512];
    if (pek_attr_path(attr, path, sizeof(path)) < 0)
        return -1;
    int cur = -1;
    read_int_file(path, &cur);
    if (cur == ms)
        return 0;
    char buf[32];
    snprintf(buf, sizeof(buf), "%d", ms);
    int r = write_str_file(path, buf);
    if (r == 0)
        logmsg("AXP809 PEK %s (%s): %d ms -> %d ms", attr, what, cur, ms);
    else
        logmsg("failed to set %s to %d ms: %s", path, ms, strerror(errno));
    return r;
}

static int set_pek_shutdown(int ms)
{
    return set_pek_attr("shutdown", ms, "hardware force-off hold time");
}

/* Find the /dev/input/eventN whose name is "axp20x-pek". */
static int open_power_event(char *path_out, size_t path_sz)
{
    for (int i = 0; i < 32; i++) {
        char path[64], name[128] = {0};
        snprintf(path, sizeof(path), "/dev/input/event%d", i);
        int fd = open(path, O_RDONLY | O_NONBLOCK | O_CLOEXEC);
        if (fd < 0)
            continue;
        if (ioctl(fd, EVIOCGNAME(sizeof(name) - 1), name) >= 0 &&
            !strcmp(name, "axp20x-pek")) {
            if (path_out)
                snprintf(path_out, path_sz, "%s", path);
            return fd;
        }
        close(fd);
    }
    return -1;
}

/* ---------------------------------------------------------- PWER action path */

static void do_poweroff(void)
{
    logmsg("PWER held >= %d ms -> orderly poweroff requested", g_cfg.power_hold_ms);

    /* Give the kernel 5 s (or more) to shut down cleanly before the PMU
     * hardware force-off at PEK shutdown time kicks in. */
    if (g_cfg.dry_run)
        logmsg("DRY_RUN: skip writing AXP809 PEK shutdown time = %d ms", g_cfg.pek_shutdown_ms);
    else
        set_pek_shutdown(g_cfg.pek_shutdown_ms);

    if (g_cfg.dry_run) {
        logmsg("DRY_RUN: would run: systemctl poweroff --no-wall");
        return;
    }
    char *argv[] = { "/usr/bin/systemctl", "poweroff", "--no-wall", "--no-ask-password", NULL };
    int rc = run_cmd(argv);
    if (rc != 0)
        logmsg("systemctl poweroff returned %d (%s)", rc, strerror(errno));
}

/* Key state machine, shared by the daemon loop and --selftest. */
struct key_state {
    int pressed;
    int fired;
    uint64_t press_ms;
};

static void key_on_event(struct key_state *ks, int value)
{
    uint64_t t = now_ms();
    if (value == 1) {
        ks->pressed = 1;
        ks->fired = 0;
        ks->press_ms = t;
        logmsg("PWER pressed (hold %d ms to power off, short press has no action)",
               g_cfg.power_hold_ms);
    } else if (value == 0) {
        if (ks->pressed) {
            uint64_t held = t - ks->press_ms;
            if (ks->fired)
                logmsg("PWER released after %llu ms (action already fired)",
                       (unsigned long long)held);
            else
                logmsg("PWER released after %llu ms (< %d ms) -> no action",
                       (unsigned long long)held, g_cfg.power_hold_ms);
        }
        ks->pressed = 0;
        ks->fired = 0;
    }
}

/* returns poll timeout in ms for the state machine */
static int key_timeout(const struct key_state *ks)
{
    if (!ks->pressed || ks->fired)
        return -1;
    uint64_t held = now_ms() - ks->press_ms;
    if (held >= (uint64_t)g_cfg.power_hold_ms)
        return 0;
    return (int)((uint64_t)g_cfg.power_hold_ms - held);
}

/* returns 1 if action fired in this call */
static int key_check_timeout(struct key_state *ks)
{
    if (ks->pressed && !ks->fired &&
        now_ms() - ks->press_ms >= (uint64_t)g_cfg.power_hold_ms) {
        ks->fired = 1;
        do_poweroff();
        return 1;
    }
    return 0;
}

/* ------------------------------------------------------------------- daemon */

static void on_signal(int sig)
{
    (void)sig;
    g_stop = 1;
}

static int cmd_daemon(void)
{
    struct sigaction sa;
    memset(&sa, 0, sizeof(sa));
    sa.sa_handler = on_signal;
    sigaction(SIGTERM, &sa, NULL);
    sigaction(SIGINT, &sa, NULL);
    signal(SIGPIPE, SIG_IGN);

    char evpath[64] = "";
    int fd = open_power_event(evpath, sizeof(evpath));
    if (fd < 0) {
        logmsg("power key input device (axp20x-pek) not found");
        return 1;
    }
    if (!g_cfg.no_grab) {
        if (ioctl(fd, EVIOCGRAB, (void *)1) < 0)
            logmsg("EVIOCGRAB %s failed: %s (continuing without grab)", evpath, strerror(errno));
        else
            logmsg("grabbed %s exclusively (logind will not see PWER)", evpath);
    }

    if (g_cfg.dry_run)
        logmsg("DRY_RUN=1: actions are logged only");
    else
        set_pek_shutdown(g_cfg.pek_shutdown_ms);

    logmsg("daemon started: dev=%s hold=%d ms pek_shutdown=%d ms reset=%dx/%ds",
           evpath, g_cfg.power_hold_ms, g_cfg.pek_shutdown_ms,
           g_cfg.reset_count, g_cfg.reset_window_s);

    struct key_state ks;
    memset(&ks, 0, sizeof(ks));

    while (!g_stop) {
        int timeout = key_timeout(&ks);
        if (timeout == 0) {
            key_check_timeout(&ks);
            continue;
        }
        struct pollfd pfd = { .fd = fd, .events = POLLIN };
        int r = poll(&pfd, 1, timeout);
        if (r < 0) {
            if (errno == EINTR)
                continue;
            logmsg("poll: %s", strerror(errno));
            sleep_ms(200);
            continue;
        }
        if (r == 0) {
            key_check_timeout(&ks);
            continue;
        }
        if (pfd.revents & POLLIN) {
            struct input_event ev[16];
            ssize_t n;
            while ((n = read(fd, ev, sizeof(ev))) > 0) {
                size_t cnt = (size_t)n / sizeof(ev[0]);
                for (size_t i = 0; i < cnt; i++) {
                    if (ev[i].type == EV_KEY && ev[i].code == KEY_POWER)
                        key_on_event(&ks, ev[i].value);
                }
            }
            if (n < 0 && errno != EAGAIN)
                logmsg("read %s: %s", evpath, strerror(errno));
        } else if (pfd.revents & (POLLERR | POLLHUP | POLLNVAL)) {
            logmsg("%s hangup/error (0x%x), exiting for restart", evpath, pfd.revents);
            close(fd);
            return 2;
        }
    }
    logmsg("daemon stopping on signal");
    close(fd);
    return 0;
}

/* ---------------------------------------------------- reset-boot state machine */

struct rstate {
    int clean;      /* 1 = previous shutdown was clean */
    int resets;     /* consecutive rapid unclean boots observed */
    long long last; /* epoch of previous early-boot tick */
};

static void rstate_read(struct rstate *rs)
{
    memset(rs, 0, sizeof(*rs));
    rs->clean = 1; /* no file == clean baseline */
    FILE *f = fopen(STATE_FILE, "r");
    if (!f)
        return;
    char line[128];
    while (fgets(line, sizeof(line), f)) {
        if (sscanf(line, "clean=%d", &rs->clean) == 1)
            continue;
        if (sscanf(line, "resets=%d", &rs->resets) == 1)
            continue;
        sscanf(line, "last=%lld", &rs->last);
    }
    fclose(f);
}

static void rstate_write(const struct rstate *rs)
{
    mkdir(STATE_DIR, 0700);
    char tmp[256];
    snprintf(tmp, sizeof(tmp), STATE_FILE ".tmp");
    FILE *f = fopen(tmp, "w");
    if (!f) {
        logmsg("cannot write %s: %s", tmp, strerror(errno));
        return;
    }
    fprintf(f, "clean=%d\nresets=%d\nlast=%lld\n", rs->clean, rs->resets, rs->last);
    fclose(f);
    if (rename(tmp, STATE_FILE) < 0)
        logmsg("rename %s: %s", STATE_FILE, strerror(errno));
}

enum reset_boot_kind {
    BOOT_CLEAN_REBOOT = 0, /* reset-clear disarmed the startup marker before rebooting */
    BOOT_COLD_POWER,       /* PMIC was really powered off: REG 0x36 back at its 0x59 default */
    BOOT_HARD_RESET,       /* armed marker survived the SoC reset: RESET key (or another reset) */
    BOOT_MARKER_OTHER,     /* anything else: not counted */
};

static const char *boot_kind_str(enum reset_boot_kind k)
{
    switch (k) {
    case BOOT_CLEAN_REBOOT: return "clean reboot (disarm marker)";
    case BOOT_COLD_POWER:   return "PMIC cold power-on (defaults)";
    case BOOT_HARD_RESET:   return "armed marker survived -> RESET-key hard reset";
    default:                return "unarmed/unknown";
    }
}

/* Classify a boot from the AXP809 PEK register snapshot (shutdown/startup, ms). */
static enum reset_boot_kind boot_kind_from_marker(int pek_shutdown_ms, int pek_startup_ms)
{
    if (pek_startup_ms == MARK_STARTUP_DISARM_MS)
        return BOOT_CLEAN_REBOOT;
    if (pek_shutdown_ms == g_cfg.pek_shutdown_ms)
        return BOOT_HARD_RESET;
    if (pek_shutdown_ms == PEK_SHUTDOWN_DEFAULT_MS && pek_startup_ms == MARK_STARTUP_DEFAULT_MS)
        return BOOT_COLD_POWER;
    return BOOT_MARKER_OTHER;
}

/*
 * Advance the boot counter for one boot. Pure state transition (no I/O) so it
 * can be exercised by --selftest. Returns 1 when the factory-reset threshold
 * is reached on this boot.
 */
static int reset_cycle(struct rstate *rs, enum reset_boot_kind kind, long long now)
{
    int prev = rs->resets;

    if (kind == BOOT_HARD_RESET) {
        if (rs->clean)
            rs->resets = 1; /* first RESET-key hard reset since a clean boot / power-on */
        else if (rs->last > 0 && now >= rs->last && now - rs->last <= g_cfg.reset_window_s)
            rs->resets = prev + 1;
        else
            rs->resets = 1; /* window expired: restart counting at 1 */
        rs->clean = 0;
    } else {
        rs->resets = 0; /* power cycle / clean reboot: never counts */
        rs->clean = 1;
    }
    rs->last = now;
    return rs->resets >= g_cfg.reset_count;
}

/* Called once per boot by cca80-resetboot.service (ExecStart). */
static int cmd_reset_tick(int force)
{
    struct rstate rs;
    rstate_read(&rs);
    long long now = (long long)time(NULL);
    int prev = rs.resets;
    int prev_clean = rs.clean;

    int sd = -1, su = -1;
    if (read_pek_attr("shutdown", &sd) < 0 || read_pek_attr("startup", &su) < 0) {
        logmsg("reset-tick: AXP809 PEK marker unreadable (%s) -> hard-reset counting disabled, counter cleared",
               g_pek_shutdown[0] ? g_pek_shutdown : "axp221-pek sysfs not found");
        rs.clean = 1;
        rs.resets = 0;
        rs.last = now;
        rstate_write(&rs);
        return 0;
    }

    enum reset_boot_kind kind = boot_kind_from_marker(sd, su);
    int trigger = reset_cycle(&rs, kind, now);

    logmsg("reset-tick: marker shutdown=%d startup=%d [%s]; prev_clean=%d prev_resets=%d -> resets=%d clean=%d (threshold %d within %ds)",
           sd, su, boot_kind_str(kind), prev_clean, prev, rs.resets, rs.clean,
           g_cfg.reset_count, g_cfg.reset_window_s);

    int rc = 0;
    if (trigger) {
        logmsg("RESET-key hard resets confirmed (%d in a row) -> factory reset", g_cfg.reset_count);
        rs.resets = 0; /* re-arm; the factory reset reboots and reset-clear follows */
        rstate_write(&rs);
        if (force || access(FACTORY_SCRIPT, X_OK) == 0) {
            if (g_cfg.dry_run) {
                logmsg("DRY_RUN: would run %s --auto --reason 'RESET key x%d'",
                       FACTORY_SCRIPT, g_cfg.reset_count);
            } else {
                char reason[64];
                snprintf(reason, sizeof(reason), "RESET key x%d", g_cfg.reset_count);
                char *argv[] = { FACTORY_SCRIPT, "--auto", "--reason", reason, NULL };
                int frc = run_cmd(argv);
                logmsg("factory reset script exited %d", frc);
                if (frc)
                    rc = 1;
            }
        } else {
            logmsg("factory reset script %s missing or not executable", FACTORY_SCRIPT);
            rc = 1;
        }
        /* No marker re-arm here: trigger implies the marker is already armed, and
         * the triggered reboot's reset-clear will disarm it. Skipping the writes
         * also avoids racing with that reset-clear. */
        return rc;
    }

    rstate_write(&rs);

    /* Leave the marker armed so the next RESET-key hard reset is recognised. */
    if (g_cfg.dry_run) {
        logmsg("DRY_RUN: skip arming marker (startup=%d ms, shutdown=%d ms)",
               MARK_STARTUP_DEFAULT_MS, g_cfg.pek_shutdown_ms);
    } else {
        set_pek_attr("startup", MARK_STARTUP_DEFAULT_MS, "power-on hold time");
        set_pek_shutdown(g_cfg.pek_shutdown_ms);
    }
    return 0;
}

/* Called on clean shutdown by cca80-resetboot.service (ExecStop). */
static int cmd_reset_clear(void)
{
    struct rstate rs;
    rstate_read(&rs);
    rs.clean = 1;
    rs.resets = 0;
    rs.last = (long long)time(NULL);
    rstate_write(&rs);

    /* Only the startup field is touched: the shutdown (auto force-off) time stays at
     * PEK_SHUTDOWN_MS so an orderly poweroff still gets its full grace period even
     * if PWER is being held. */
    if (g_cfg.dry_run) {
        logmsg("reset-clear: clean shutdown recorded (DRY_RUN: skip AXP809 disarm marker startup=%d ms)",
               MARK_STARTUP_DISARM_MS);
    } else if (set_pek_attr("startup", MARK_STARTUP_DISARM_MS, "clean-reboot disarm marker") == 0) {
        logmsg("reset-clear: clean shutdown recorded + AXP809 disarm marker set (startup=%d ms, restored at next boot)",
               MARK_STARTUP_DISARM_MS);
    } else {
        logmsg("reset-clear: clean shutdown recorded, WARN: could not set AXP809 disarm marker: %s",
               strerror(errno));
    }
    return 0;
}

/* ------------------------------------------------------------------ selftest */

/* Pure-logic checks of the RESET-key counter (marker decoding + window rules). */
static int selftest_reset_logic(void)
{
    int fails = 0;
    int saved_win = g_cfg.reset_window_s, saved_cnt = g_cfg.reset_count;
    g_cfg.reset_window_s = 60;
    g_cfg.reset_count = 3;
    long long t = 1700000000LL;
    struct rstate rs;
    int trig, fired_at;

    /* 0) marker decoding: armed / disarmed / PMIC power-on default */
    if (boot_kind_from_marker(g_cfg.pek_shutdown_ms, MARK_STARTUP_DEFAULT_MS) != BOOT_HARD_RESET ||
        boot_kind_from_marker(g_cfg.pek_shutdown_ms, MARK_STARTUP_DISARM_MS) != BOOT_CLEAN_REBOOT ||
        boot_kind_from_marker(PEK_SHUTDOWN_DEFAULT_MS, MARK_STARTUP_DEFAULT_MS) != BOOT_COLD_POWER) {
        logmsg("SELFTEST FAIL: marker decoding");
        fails++;
    } else {
        logmsg("SELFTEST ok: marker decoding (armed / disarmed / cold power-on)");
    }

    /* 1) rapid power cycles (PMIC defaults each time) must never count or trigger */
    memset(&rs, 0, sizeof(rs));
    rs.clean = 1;
    trig = 0;
    for (int i = 0; i < 5; i++) {
        t += 5;
        trig |= reset_cycle(&rs, BOOT_COLD_POWER, t);
    }
    if (trig || rs.resets != 0) {
        logmsg("SELFTEST FAIL: power cycles counted (trig=%d resets=%d)", trig, rs.resets);
        fails++;
    } else {
        logmsg("SELFTEST ok: 5 rapid power cycles not counted (excluded path)");
    }

    /* 2) 3 RESET-key hard resets within the window -> trigger on the 3rd only */
    trig = 0;
    fired_at = 0;
    for (int i = 1; i <= 3; i++) {
        t += 10;
        if (reset_cycle(&rs, BOOT_HARD_RESET, t)) {
            trig = 1;
            fired_at = i;
        }
    }
    if (!trig || fired_at != 3) {
        logmsg("SELFTEST FAIL: 3 rapid RESET hard resets: trig=%d at=%d", trig, fired_at);
        fails++;
    } else {
        logmsg("SELFTEST ok: 3 RESET-key hard resets within window trigger factory reset");
    }
    rs.resets = 0;

    /* 3) clean reboot (reset-clear disarmed the startup marker) clears the counter */
    rs.clean = 0;
    rs.resets = 2;
    t += 10;
    trig = reset_cycle(&rs, BOOT_CLEAN_REBOOT, t);
    if (trig || rs.resets != 0 || rs.clean != 1) {
        logmsg("SELFTEST FAIL: clean reboot handling (trig=%d resets=%d clean=%d)",
               trig, rs.resets, rs.clean);
        fails++;
    } else {
        logmsg("SELFTEST ok: clean reboot disarms marker -> counter cleared");
    }

    /* 4) 2 hard resets, then power cycles: cleared, never trigger; next hard reset restarts at 1 */
    rs.clean = 1;
    rs.resets = 0;
    t += 10;
    reset_cycle(&rs, BOOT_HARD_RESET, t);
    t += 10;
    trig = reset_cycle(&rs, BOOT_HARD_RESET, t);
    if (trig || rs.resets != 2) {
        logmsg("SELFTEST FAIL: 2 hard resets count=%d trig=%d", rs.resets, trig);
        fails++;
    }
    trig = 0;
    for (int i = 0; i < 6; i++) {
        t += 8;
        trig |= reset_cycle(&rs, BOOT_COLD_POWER, t);
    }
    if (trig || rs.resets != 0) {
        logmsg("SELFTEST FAIL: power cycles after 2 hard resets (trig=%d resets=%d)", trig, rs.resets);
        fails++;
    } else {
        logmsg("SELFTEST ok: power cycles after 2 hard resets clear the counter");
    }
    t += 5;
    if (reset_cycle(&rs, BOOT_HARD_RESET, t) || rs.resets != 1) {
        logmsg("SELFTEST FAIL: hard reset after power cycle should restart at 1 (resets=%d)", rs.resets);
        fails++;
    } else {
        logmsg("SELFTEST ok: hard reset after power cycle restarts count at 1");
    }

    /* 5) window expiry restarts at 1 */
    rs.clean = 1;
    rs.resets = 0;
    t += 10;
    reset_cycle(&rs, BOOT_HARD_RESET, t);
    t += 10;
    reset_cycle(&rs, BOOT_HARD_RESET, t);
    t += (long long)g_cfg.reset_window_s + 5;
    reset_cycle(&rs, BOOT_HARD_RESET, t);
    if (rs.resets != 1) {
        logmsg("SELFTEST FAIL: window expiry should restart at 1 (resets=%d)", rs.resets);
        fails++;
    } else {
        logmsg("SELFTEST ok: window expiry restarts count at 1");
    }

    g_cfg.reset_window_s = saved_win;
    g_cfg.reset_count = saved_cnt;
    return fails;
}

static int cmd_selftest(void)
{
    int saved_dry = g_cfg.dry_run;
    int fails = 0;
    g_cfg.dry_run = 1;

    logmsg("SELFTEST start (dry-run, hold threshold %d ms)", g_cfg.power_hold_ms);

    /* 1) short press -> must NOT fire */
    struct key_state ks;
    memset(&ks, 0, sizeof(ks));
    key_on_event(&ks, 1);
    int guard = 0;
    while (now_ms() - ks.press_ms < 600 && guard++ < 100) {
        if (key_check_timeout(&ks))
            break;
        sleep_ms(20);
    }
    key_on_event(&ks, 0);
    if (ks.fired) {
        logmsg("SELFTEST FAIL: short press fired poweroff");
        fails++;
    } else {
        logmsg("SELFTEST ok: short press ignored");
    }

    /* 2) long press -> must fire exactly once */
    memset(&ks, 0, sizeof(ks));
    key_on_event(&ks, 1);
    uint64_t t0 = now_ms();
    int fired = 0, fired_at_ms = -1;
    while (now_ms() - t0 < (uint64_t)g_cfg.power_hold_ms + 1500) {
        if (key_check_timeout(&ks)) {
            fired++;
            fired_at_ms = (int)(now_ms() - t0);
            break;
        }
        sleep_ms(20);
    }
    if (fired == 1 && fired_at_ms >= g_cfg.power_hold_ms - 20) {
        logmsg("SELFTEST ok: long press fired at %d ms", fired_at_ms);
    } else {
        logmsg("SELFTEST FAIL: long press fired=%d at %d ms", fired, fired_at_ms);
        fails++;
    }
    key_on_event(&ks, 0);
    key_check_timeout(&ks);
    key_check_timeout(&ks); /* must not fire again */
    if (fired != 1)
        fails++;

    /* 3) RESET-key counter / marker logic */
    fails += selftest_reset_logic();

    g_cfg.dry_run = saved_dry;
    logmsg("SELFTEST %s", fails ? "FAIL" : "PASS");
    return fails ? 1 : 0;
}

/* -------------------------------------------------------------------- status */

static int cmd_status(void)
{
    printf("cca80-keyd %s\n", KEYD_VERSION);
    printf("config: %s  (power_hold_ms=%d pek_shutdown_ms=%d reset=%dx/%ds dry_run=%d no_grab=%d)\n",
           CFG_PATH, g_cfg.power_hold_ms, g_cfg.pek_shutdown_ms,
           g_cfg.reset_count, g_cfg.reset_window_s, g_cfg.dry_run, g_cfg.no_grab);

    char evpath[64] = "(not found)";
    int fd = open_power_event(evpath, sizeof(evpath));
    printf("power key event device: %s%s\n", evpath, fd >= 0 ? " [axp20x-pek]" : "");
    if (fd >= 0)
        close(fd);

    if (find_pek_sysfs() == 0) {
        int sd = -1, su = -1;
        read_int_file(g_pek_shutdown, &sd);
        char supath[512];
        snprintf(supath, sizeof(supath), "%s", g_pek_shutdown);
        char *p = strrchr(supath, '/');
        if (p)
            snprintf(p, sizeof(supath) - (size_t)(p - supath), "/startup");
        read_int_file(supath, &su);
        printf("AXP809 PEK sysfs: %s\n  shutdown=%d ms (hardware force-off hold)  startup=%d ms (power-on hold)\n",
               g_pek_shutdown, sd, su);
        enum reset_boot_kind k = boot_kind_from_marker(sd, su);
        const char *now = "unarmed/unknown";
        if (k == BOOT_HARD_RESET)
            now = "ARMED (steady state while running: if the SoC resets now, next boot counts it as a RESET-key hard reset)";
        else if (k == BOOT_CLEAN_REBOOT)
            now = "DISARMED by reset-clear (next boot will be treated as a clean reboot, not counted)";
        else if (k == BOOT_COLD_POWER)
            now = "AXP809 defaults (power was removed; next boot will be treated as a cold power-on, not counted)";
        printf("  reset marker now: %s\n", now);
        printf("  marker encoding: armed = shutdown %d + startup %d; disarm = startup %d; PMIC power-on default = shutdown %d + startup %d\n",
               g_cfg.pek_shutdown_ms, MARK_STARTUP_DEFAULT_MS, MARK_STARTUP_DISARM_MS,
               PEK_SHUTDOWN_DEFAULT_MS, MARK_STARTUP_DEFAULT_MS);
    } else {
        printf("AXP809 PEK sysfs: not found (RESET hard-reset counting disabled)\n");
    }

    struct rstate rs;
    rstate_read(&rs);
    printf("reset state (%s): clean=%d resets=%d last=%lld\n", STATE_FILE, rs.clean, rs.resets, rs.last);

    struct stat st;
    if (stat(BASELINE_DIR, &st) == 0)
        printf("factory baseline: %s (present)\n", BASELINE_DIR);
    else
        printf("factory baseline: %s (MISSING)\n", BASELINE_DIR);
    return 0;
}

/* ---------------------------------------------------------------------- main */

static void usage(void)
{
    fprintf(stderr,
        "cca80-keyd %s - CC-A80 (Cubieboard4) PWER/RESET/BOOT key adapter\n"
        "\n"
        "Usage: cca80-keyd <command>\n"
        "  daemon        run the PWER long-press daemon (systemd: cca80-keyd.service)\n"
        "  reset-tick    boot-time RESET hard-reset counter (cca80-resetboot.service ExecStart)\n"
        "  reset-clear   mark clean shutdown (cca80-resetboot.service ExecStop)\n"
        "  status        show config, input device, AXP809 PEK times, reset state\n"
        "  selftest      dry-run check of the PWER long-press state machine\n"
        "  version       print version\n"
        "\n"
        "Config: %s  (POWER_HOLD_MS, PEK_SHUTDOWN_MS, RESET_WINDOW_S, RESET_COUNT, DRY_RUN, NO_GRAB)\n",
        KEYD_VERSION, CFG_PATH);
}

int main(int argc, char **argv)
{
    setvbuf(stderr, NULL, _IOLBF, 0);
    load_config(CFG_PATH);

    if (argc < 2) {
        usage();
        return 2;
    }
    const char *cmd = argv[1];
    if (!strcmp(cmd, "daemon"))
        return cmd_daemon();
    if (!strcmp(cmd, "reset-tick"))
        return cmd_reset_tick(0);
    if (!strcmp(cmd, "reset-clear"))
        return cmd_reset_clear();
    if (!strcmp(cmd, "status")) {
        return cmd_status();
    }
    if (!strcmp(cmd, "selftest"))
        return cmd_selftest();
    if (!strcmp(cmd, "version")) {
        printf("cca80-keyd %s\n", KEYD_VERSION);
        return 0;
    }
    usage();
    return 2;
}