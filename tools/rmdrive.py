"""Drive the reMarkable 2 over USB for deploys and on-device tests.

    rmdrive.py open <app> [build-id]   restart xochitl, open the app, check its build id
    rmdrive.py restart                 restart xochitl with xovi (make restart over USB)
    rmdrive.py shot <out.png>          save the screen
    rmdrive.py ink-test                the on-device ink test (make ink-test)
    rmdrive.py latency-test            pen latency on an empty and on a full pad (pen chat open, pad empty; ~40 s)

It injects synthetic pen and touch events with `rmprobe` (tools/rmprobe, copied
to /home/root/rmprobe) and reads the screen from xochitl's frame buffer. An
injected pen is not a real one: it goes through the same kernel input device
and xochitl, but proves nothing about the digitizer hardware or the e-ink
panel's own refresh.

Safety: before restarting xochitl it checks that the boot breaker allows xovi
(/home/root/remarkabit/boot.sh status), that nobody is using the pen or the
touchscreen (unless RM_FORCE=1), and the restart budget: it waits rather than
start xochitl while it has started 3 times in the last 10 minutes, any cause
(the link agent refuses at the same count). It never opens or changes notebooks.
"""
import json
import math
import os
import re
import subprocess
import sys
import time

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(HERE)
HOST = os.environ.get("RM_HOST", "rm2")
PROBE = "/home/root/rmprobe"
APPS = "/home/root/xovi/exthome/appload"
BOOT = "/home/root/remarkabit/boot.sh"
SW, SH = 1404, 1872

# xochitl UI positions (screen px, OS 3.29.1): library menu button, the
# AppLoad entry in that menu, and AppLoad's icon grid (220 px cells, centred).
MENU_BUTTON = (60, 60)
APPLOAD_ENTRY = (150, 636)
GRID_COLS, GRID_CELL, GRID_X0, GRID_Y0 = 6, 220, 142, 200


# ---- tablet access ---------------------------------------------------------------
def sh(cmd, check=True):
    r = subprocess.run(["ssh", HOST, cmd], capture_output=True, text=True)
    if check and r.returncode != 0:
        raise RuntimeError(f"ssh {cmd!r} failed: {r.stderr.strip()}")
    return r.stdout


def install_probe():
    src = os.path.join(REPO, "build", "rmprobe")
    subprocess.run(["bash", "-c", f"cd {HERE}/rmprobe && CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 "
                                  f"go build -trimpath -ldflags='-s -w' -o {src} ."], check=True)
    have = sh(f"md5sum {PROBE} 2>/dev/null || true").split(" ")[0]
    want = subprocess.run(["md5sum", src], capture_output=True, text=True).stdout.split(" ")[0]
    if have != want:
        subprocess.run(["scp", "-q", src, f"{HOST}:{PROBE}"], check=True)


def tablet_now():
    return sh("date -u '+%Y-%m-%d %H:%M:%S'").strip()


def journal(since):
    out = sh(f"journalctl -u xochitl --since '{since}' --no-pager -o cat | grep -v 'Hashed derived' || true")
    return out.splitlines()


def wait_log(since, pattern, timeout=20.0):
    rx = re.compile(pattern)
    end = time.time() + timeout
    while time.time() < end:
        for line in journal(since):
            m = rx.search(line)
            if m:
                return m
        time.sleep(0.5)
    return None


def irq_counts():
    pen = touch = 0
    for line in sh("cat /proc/interrupts").splitlines():
        if line.rstrip().endswith("wacom_i2c"):
            pen = int(line.split()[1])
        elif line.rstrip().endswith("2-0024"):
            touch = int(line.split()[1])
    return pen, touch


def pen_activity(seconds):
    """Read the pen digitizer for `seconds`: (moved, touched). A pen left in
    range (on the magnetic edge, say) keeps the interrupt busy while reporting
    one still position, so look at what it reports, not how often."""
    import struct
    raw = subprocess.run(["ssh", HOST, f"timeout {seconds} cat /dev/input/event1"],
                         capture_output=True).stdout
    xs, ys, touched = [], [], False
    for i in range(0, len(raw) - 15, 16):
        _, _, typ, code, val = struct.unpack("<IIHHi", raw[i:i + 16])
        if typ == 3 and code == 0: xs.append(val)
        elif typ == 3 and code == 1: ys.append(val)
        elif typ == 3 and code == 24 and val > 0: touched = True    # pressure
        elif typ == 1 and code == 330 and val == 1: touched = True  # BTN_TOUCH
    spread = max((max(v) - min(v) for v in (xs, ys) if v), default=0)
    return spread > 100, touched        # 100 units is under 7 screen px


def ensure_idle(seconds=4):
    """Refuse to disturb the tablet while a person is using the pen or screen."""
    if os.environ.get("RM_FORCE") == "1":
        return
    a = irq_counts()
    moved, touched = pen_activity(seconds)
    b = irq_counts()
    # The touch controller ticks about once every 2 s on its own, and fast when touched.
    if moved or touched or b[1] - a[1] > seconds + 2:
        sys.exit("rmdrive: the pen or touchscreen is in use on the tablet; not restarting xochitl. "
                 "Try again when it is idle, or set RM_FORCE=1.")


class AwakeHold:
    """Hold off sleep while testing; released afterwards."""
    def __enter__(self):
        self.pid = sh("systemd-inhibit --what=sleep:idle --who=remarkabit --why='ink test' "
                      "sleep 900 >/dev/null 2>&1 & echo $!").strip()
        return self

    def __exit__(self, *exc):
        if self.pid:
            sh(f"kill {self.pid} 2>/dev/null || true", check=False)


def tap(x, y):
    sh(f"{PROBE} touch tap {x:.0f} {y:.0f}")


def pen(points):
    """One pen stroke through screen points (lifted at the end)."""
    sh(f"{PROBE} screen " + " ".join(f"{x:.1f} {y:.1f}" for x, y in points))


def pen_held(points, hold=2.0):
    """Stroke through screen points and keep the nib down at the end for `hold`
    seconds; returns a screen capture taken while it is still down."""
    cmd = f"RMPROBE_HOLD_MS={int(hold * 1000)} {PROBE} screen " + " ".join(f"{x:.1f} {y:.1f}" for x, y in points)
    p = subprocess.Popen(["ssh", HOST, cmd])
    n = len(sample(points))
    time.sleep(0.6 + n * 0.0015)      # the probe sends about one event per 3 px every 5 ms
    img = grab()
    p.wait()
    return img


def grab():
    from PySide6.QtGui import QImage
    for attempt in range(20):       # right after a restart the buffer is not mapped yet
        r = subprocess.run(["ssh", HOST, f"{PROBE} shot"], capture_output=True)
        raw = r.stdout
        if r.returncode == 0 and len(raw) == SW * SH * 4:
            break
        time.sleep(0.5)
    else:
        raise RuntimeError(f"screen capture failed: {r.stderr.decode().strip()} ({len(raw)} bytes)")
    return QImage(raw, SW, SH, SW * 4, QImage.Format_RGB32).copy()


def dark_share(img, x0, y0, x1, y1, step=4):
    n = d = 0
    for y in range(y0, y1, step):
        for x in range(x0, x1, step):
            n += 1
            d += img.pixelColor(x, y).lightness() < 110
    return d / max(1, n)


# Which xochitl screen is showing (OS 3.29.1 layout).
def menu_open(img):        # the side menu's black "My files" row
    return dark_share(img, 120, 30, 380, 90) > 0.5


def library_toolbar(img):  # the round search / + / calendar toolbar at the bottom
    return dark_share(img, 520, 1680, 880, 1750, 2) > 0.02


def wait_screen(pred, timeout=10.0):
    end = time.time() + timeout
    while time.time() < end:
        img = grab()
        if pred(img):
            return img
        time.sleep(0.4)
    return None


def dark(img, x, y, r=2, level=110):
    x, y = int(round(x)), int(round(y))
    for yy in range(max(0, y - r), min(SH, y + r + 1)):
        for xx in range(max(0, x - r), min(SW, x + r + 1)):
            if img.pixelColor(xx, yy).lightness() < level:
                return True
    return False


# ---- apps ------------------------------------------------------------------------
# systemd allows xochitl 4 starts in 10 minutes; one more runs remarkable-fail
# (which reboots the tablet, or right after an OS update falls back to the
# other partition). Deliberate restarts stay well under that.
MAX_OWN_STARTS = 3   # restart only while fewer than this many starts are in the window (limit refuses the 5th)
START_WINDOW = 600


# The same journal entries the link agent counts (link/cmd/rmlink-agent/guard.go):
# xochitl.service started, or failed to start.
START_MATCH = ("MESSAGE_ID=39f53479d3a045ac8e11786248231fbf MESSAGE_ID=be02cf6855d2428ba40df7e9d022f03d "
               "UNIT=xochitl.service")


def recent_starts():
    """Epoch times of xochitl starts (any cause) in the last 10 minutes, oldest first.
    A journalctl error raises (no restart), as in the agent."""
    out = sh(f"journalctl -b --since '-11min' -o short-unix --no-pager {START_MATCH}")
    now = float(sh("date +%s").strip())
    times = [float(l.split()[0]) for l in out.splitlines() if re.match(r"^\d+(\.\d+)?\s", l)]
    return sorted(t for t in times if now - t < START_WINDOW)


def restart_budget():
    limit = float(os.environ.get("RM_WAIT_MAX", "660"))
    waited = 0.0
    while True:
        starts = recent_starts()
        if len(starts) < MAX_OWN_STARTS:
            return
        now = float(sh("date +%s").strip())
        # the count drops below the limit when this start leaves the window
        wait = max(1.0, starts[len(starts) - MAX_OWN_STARTS] + START_WINDOW - now + 5)
        if waited + wait > limit:
            raise RuntimeError(f"xochitl started {len(starts)} times in 10 minutes; not restarting it again "
                               f"for {wait:.0f} s (systemd's limit would reboot the tablet)")
        print(f"xochitl started {len(starts)} times in the last 10 minutes; waiting {wait:.0f} s "
              "before restarting it again, to stay clear of systemd's start limit", flush=True)
        time.sleep(wait)
        waited += wait


def xovi_armed():
    """Refuse unless the boot breaker allows xovi (no off switch, not tripped, tested OS)."""
    r = subprocess.run(["ssh", HOST, f"sh {BOOT} status"], capture_output=True, text=True)
    if r.returncode != 0:
        why = (r.stdout + r.stderr).strip() or f"exit {r.returncode}"
        raise RuntimeError(f"xovi is held off, not restarting xochitl: {why} "
                           f"(re-arm: ssh {HOST} sh {BOOT} arm; install: make reinstall)")


def restart_xovi():
    """make restart over USB: the same checks as the link agent, then xovi/start."""
    xovi_armed()
    ensure_idle()
    restart_budget()
    out = sh("/home/root/xovi/start >/dev/null 2>&1; systemctl is-active xochitl", check=False)
    print(f"xochitl {out.strip()}")


def restart_xochitl():
    xovi_armed()
    restart_budget()
    since = tablet_now()
    sh("systemctl restart xochitl")
    if not wait_log(since, r"\[AppLoad\]: Loaded app root", 40):
        raise RuntimeError("xochitl did not come back with AppLoad loaded")
    if not wait_screen(lambda i: library_toolbar(i) and not menu_open(i), 30):
        raise RuntimeError("the library screen did not appear after the restart")
    time.sleep(2)   # it draws before it takes input


def app_ids():
    out = sh(f"for m in {APPS}/*/manifest.json; do cat \"$m\"; echo; echo '\x1e'; done")
    ids = {}
    for part in out.split("\x1e"):
        if part.strip():
            m = json.loads(part)
            ids[m["id"]] = m
    return ids


def open_app(name, want_id=None):
    """Restart xochitl (so AppLoad loads fresh resources) and open the app through the UI.
    Returns the running build id, checked against want_id."""
    manifest = json.loads(sh(f"cat {APPS}/{name}/manifest.json"))
    order = sorted(app_ids())          # AppLoad lists apps by id (a std::map)
    i = order.index(manifest["id"])
    ensure_idle()
    restart_xochitl()
    since = tablet_now()
    for attempt in range(5):
        tap(*MENU_BUTTON)
        if wait_screen(menu_open, 4):
            break
    else:
        raise RuntimeError("the side menu did not open")
    time.sleep(0.5)
    for attempt in range(3):
        tap(*APPLOAD_ENTRY)
        if wait_screen(lambda i: not menu_open(i) and not library_toolbar(i), 6):
            break
    else:
        raise RuntimeError("the AppLoad page did not open")
    time.sleep(1.0)
    return launch_from_grid(name, i, since, want_id)


def appload_page(img):
    return not menu_open(img) and not library_toolbar(img)


def switch_app(close_at, name, want_id=None):
    """Close the open app with its Close button (app coordinates) and open another
    from the AppLoad page, without restarting xochitl."""
    manifest = json.loads(sh(f"cat {APPS}/{name}/manifest.json"))
    i = sorted(app_ids()).index(manifest["id"])
    since = tablet_now()
    tap(close_at[0] * SW / 1620, close_at[1] * SW / 1620)
    if not wait_log(since, r"Unloading frontends", 6):
        raise RuntimeError("the app did not close")
    if not wait_screen(appload_page, 6):
        raise RuntimeError("the AppLoad page did not come back")
    time.sleep(1.0)
    return launch_from_grid(name, i, tablet_now(), want_id)


def launch_from_grid(name, i, since, want_id):
    tap(GRID_X0 + GRID_CELL * (i % GRID_COLS), GRID_Y0 + GRID_CELL * (i // GRID_COLS))
    m = wait_log(since, r"\[remarkabit\] build (\S+) (\S+)", 20)
    if not m:
        grab().save(os.path.join(REPO, "build", "open-failed.png"))
        raise RuntimeError(f"{name} did not start (no build line in the log); screen saved to build/open-failed.png")
    app, bid = m.group(1), m.group(2)
    if app != name or (want_id and bid != want_id):
        raise RuntimeError(f"running build is {app} {bid}, expected {name} {want_id or '(any)'}")
    time.sleep(1.5)
    return bid, since


# ---- ink test --------------------------------------------------------------------
class Report:
    def __init__(self):
        self.rows = []

    def check(self, name, ok, detail=""):
        self.rows.append((name, ok, detail))
        print(f"  {'PASS' if ok else 'FAIL'}  {name}" + (f"  ({detail})" if detail else ""), flush=True)
        return ok

    @property
    def ok(self):
        return all(ok for _, ok, _ in self.rows)


def sample(points, step=4.0):
    out = []
    for (x0, y0), (x1, y1) in zip(points, points[1:]):
        n = max(1, int(((x1 - x0) ** 2 + (y1 - y0) ** 2) ** 0.5 / step))
        out += [(x0 + (x1 - x0) * k / n, y0 + (y1 - y0) * k / n) for k in range(n)]
    return out + [points[-1]]


def inked(before, after, pts, r=2):
    """Share of the points (white before) that are dark after."""
    fresh = [p for p in pts if not dark(before, *p, r=r)]
    if not fresh:
        return 0.0, 0
    return sum(dark(after, *p, r=r) for p in fresh) / len(fresh), len(fresh)


def cleared(img, pts, r=1):
    return sum(not dark(img, *p, r=r) for p in pts) / max(1, len(pts))


def solution(walls, cols, rows):
    goal, prev, queue = cols * rows - 1, {0: None}, [0]
    while queue:
        c = queue.pop(0)
        if c == goal:
            break
        x, y = c % cols, c // cols
        for bit, n, ok in ((1, c - cols, y > 0), (2, c + 1, x < cols - 1),
                           (4, c + cols, y < rows - 1), (8, c - 1, x > 0)):
            if ok and not walls[c] & bit and n not in prev:
                prev[n] = c
                queue.append(n)
    path, c = [], goal
    while c is not None:
        path.append(c)
        c = prev[c]
    return path[::-1]


class Maze:
    def __init__(self, g):
        self.g = g
        self.s = SW / g["rootW"]

    def app(self, x, y):          # app coordinates -> screen pixels
        return x * self.s, y * self.s

    def center(self, c):
        g = self.g
        return self.app(g["boardX"] + g["ox"] + (c % g["cols"] + 0.5) * g["cell"],
                        g["boardY"] + g["oy"] + (c // g["cols"] + 0.5) * g["cell"])

    @property
    def cell(self):
        return self.g["cell"] * self.s


def geometry(since, after_build=None):
    lines = [l for l in journal(since) if "[remarkabit] maze geometry " in l]
    if not lines:
        return None
    text = lines[-1].split("maze geometry ", 1)[1]
    return json.JSONDecoder().raw_decode(text)[0]


def wait_geometry(since, timeout=10):
    end = time.time() + timeout
    while time.time() < end:
        g = geometry(since)
        if g and g["cell"] > 0:
            return g
        time.sleep(0.5)
    raise RuntimeError("maze did not log its geometry")


def ink_test():
    install_probe()
    rep = Report()
    with AwakeHold():
        # 1. Rendering alone: the ink test app draws strokes on a timer, no input.
        want = open(os.path.join(REPO, "build", "inktest", "build-id")).read().strip()
        print(f"ink test app (build {want}): rendering without input", flush=True)
        bid, since = open_app("inktest", want)
        rep.check("ink test app runs the new build", bid == want, bid)
        rep.check("timer strokes done", bool(wait_log(since, r"timer strokes done", 10)))
        img = grab()
        s = SW / 1620
        for label, x0 in (("fast (pen waveform)", 0), ("content waveform", 810)):
            pts = [((x0 + 60 + t / 60 * 690) * s, (100 + 350 + 200 * math.sin(t / 60 * 6.28)) * s)
                   for t in range(1, 60)]
            share = sum(dark(img, *p, r=3) for p in pts) / len(pts)
            rep.check(f"timer stroke on screen, {label}", share >= 0.95, f"{share:.0%} of samples dark")

        # 2. The maze, with the pen.
        want = open(os.path.join(REPO, "build", "maze", "build-id")).read().strip()
        print(f"maze (build {want}): opened from AppLoad after closing the ink test", flush=True)
        bid, since = switch_app((1510, 45), "maze", want)   # ink test's Close button
        rep.check("maze runs the new build", bid == want, bid)
        irq0, t_maze = irq_counts(), tablet_now()
        mz = Maze(wait_geometry(since))
        g = mz.g
        cols, rows = g["cols"], g["rows"]
        c = mz.cell

        # Five strokes in different places, none on the start dot: each must leave ink.
        places = {"top right": cols - 1, "middle": (rows // 2) * cols + cols // 2,
                  "bottom left": (rows - 1) * cols, "near the star": (rows - 1) * cols + cols - 2,
                  "next to the start": cols}
        strokes = {}
        for label, cell_i in places.items():
            x, y = mz.center(cell_i)
            pts = [(x - c * 0.25, y - c * 0.2), (x - c * 0.05, y + c * 0.2), (x + c * 0.1, y - c * 0.2),
                   (x + c * 0.25, y + c * 0.2)]
            before = grab()
            during = pen_held(pts, 1.5)
            share, n = inked(before, during, sample(pts))
            rep.check(f"pen leaves ink under the nib: {label}", share >= 0.9, f"{share:.0%} of {n} points")
            fresh = [p for p in sample(pts) if not dark(before, *p)]
            strokes[label] = fresh
            time.sleep(1.0)
            gone = cleared(grab(), fresh, r=1)
            rep.check(f"stray ink is erased when the pen lifts: {label}", gone >= 0.97, f"{gone:.0%} white")

        # The path: from the start along the solution, lift, still there.
        path = solution(g["walls"], cols, rows)
        k = min(4, len(path) - 2)
        pts = [mz.center(p) for p in path[:k]]
        before = grab()
        pen(pts)
        time.sleep(0.4)
        after = grab()
        share, n = inked(before, after, sample(pts))
        rep.check("path from the start leaves ink", share >= 0.9, f"{share:.0%} of {n} points")
        time.sleep(1.0)
        kept = sum(dark(grab(), *p) for p in sample(pts)) / len(sample(pts))
        rep.check("path stays after the pen lifts", kept >= 0.95, f"{kept:.0%}")

        # Bump: from the path's end into a wall that is not the way on.
        end_cell = path[k - 1]
        nxt = path[k]
        way = {1: end_cell - cols, 2: end_cell + 1, 4: end_cell + cols, 8: end_cell - 1}
        bit = next(b for b in (1, 2, 4, 8) if g["walls"][end_cell] & b and way[b] != nxt)
        dx, dy = {1: (0, -1), 2: (1, 0), 4: (0, 1), 8: (-1, 0)}[bit]
        ex, ey = mz.center(end_cell)
        into = [(ex, ey), (ex + dx * c * 0.9, ey + dy * c * 0.9)]
        t0 = tablet_now()
        before = grab()
        during = pen_held(into, 1.5)
        bumped = wait_log(t0, r"maze bump \d+", 5)
        rep.check("wall bump is detected", bool(bumped), bumped.group(0) if bumped else "no bump in log")
        beyond = sample([(ex + dx * c * 0.62, ey + dy * c * 0.62), (ex + dx * c * 0.9, ey + dy * c * 0.9)])
        share, n = inked(before, during, beyond)
        rep.check("the pen keeps inking past the bump while down", share >= 0.8, f"{share:.0%} of {n}")
        time.sleep(2.0)                 # burst and ring time out (1.2 s), clean refresh
        after = grab()
        # Rolled back: the stretch drawn towards the wall is gone again (rollback is
        # longer than that stretch, so it also eats a little of the path before it).
        back = sample([(ex + dx * c * 0.1, ey + dy * c * 0.1), (ex + dx * c * 0.36, ey + dy * c * 0.36)])
        gone = cleared(after, back)
        rep.check("bump erases the last stretch of the path", gone >= 0.95, f"{gone:.0%} white")
        fresh = [p for p in beyond if not dark(before, *p)]
        gone = cleared(after, fresh)
        rep.check("ink past the bump is erased after the pen lifts", gone >= 0.97, f"{gone:.0%} white")
        first = sample([mz.center(p) for p in path[:2]])
        kept = sum(dark(after, *p) for p in first) / len(first)
        rep.check("the path before that stretch is kept", kept >= 0.95, f"{kept:.0%}")

        # Resume from the ring at the rolled-back end and carry on along the path.
        resume = [mz.center(p) for p in path[k - 1:k + 2]]
        t0 = tablet_now()
        before = grab()
        pen(resume)
        time.sleep(0.5)
        share, n = inked(before, grab(), sample(resume))
        rep.check("drawing resumes after the bump", share >= 0.8, f"{share:.0%} of {n} new points")
        rep.check("no bump on the clear way on", not wait_log(t0, r"maze bump", 1))

        # New maze: the board is cleared and the pen still draws.
        t0 = tablet_now()
        tap(*mz.app(1077, 90))     # "New maze" button (app coordinates, see main.qml's top bar)
        time.sleep(0.5)
        g2 = wait_geometry(t0)
        rep.check("new maze generated", g2["walls"] != g["walls"])
        time.sleep(1.0)
        img = grab()
        oldpath = sample([Maze(g).center(p) for p in path[:k + 2]])
        rep.check("new maze clears the old path", cleared(img, oldpath) >= 0.75, f"{cleared(img, oldpath):.0%} white")
        mz = Maze(g2)
        x, y = mz.center(g2["cols"] * (g2["rows"] // 2) + 1)
        pts = [(x - c * 0.25, y), (x, y + c * 0.2), (x + c * 0.25, y - c * 0.2)]
        before = grab()
        share, n = inked(before, pen_held(pts, 1.5), sample(pts))
        rep.check("pen leaves ink after a new maze", share >= 0.9, f"{share:.0%} of {n}")
        time.sleep(1.0)
        p2 = solution(g2["walls"], g2["cols"], g2["rows"])
        pts = [mz.center(p) for p in p2[:3]]
        before = grab()
        pen(pts)
        time.sleep(0.4)
        share, n = inked(before, grab(), sample(pts))
        rep.check("path ink in the new maze", share >= 0.9, f"{share:.0%} of {n}")

        # A real hand on the tablet during the run makes the results meaningless.
        irq1 = irq_counts()
        slept = [l for l in journal(t_maze) if "to DeepSleep" in l or "Power key" in l]
        rep.check("nobody used the tablet during the run",
                  irq1[0] == irq0[0] and irq1[1] - irq0[1] < 60 and not slept,
                  f"pen irq +{irq1[0] - irq0[0]}, touch irq +{irq1[1] - irq0[1]}" + (", display slept" if slept else ""))

        # Still open: nothing closed the app behind our back.
        closed = [l for l in journal(since) if "Unloading frontends of remarkabit-maze" in l]
        rep.check("maze is still open", not closed)
        grab().save(os.path.join(REPO, "build", "ink-test-final.png"))
        print("final screen saved to build/ink-test-final.png")
    print("ink test: " + ("PASS" if rep.ok else "FAIL") +
          " (injected pen events; a real pen stroke is still worth one check)")
    return 0 if rep.ok else 1


# ---- palm test (pen chat open) ---------------------------------------------------
def cursive_hello(x0, y0, h=110):
    """One joined-up stroke of 'hello', screen px, baseline at y0."""
    import math
    pts = []
    def arc(cx, cy, rx, ry, a0, a1, n=24):
        for k in range(n + 1):
            a = a0 + (a1 - a0) * k / n
            pts.append((cx + rx * math.cos(a), cy + ry * math.sin(a)))
    x = x0
    pts.append((x, y0))
    # h: tall loop up and down, then the hump
    arc(x + 25, y0 - h * 0.55, 22, h * 0.55, math.pi * 0.5, -math.pi * 1.5)
    pts.append((x + 10, y0)); arc(x + 40, y0 - 30, 28, 30, math.pi, 2 * math.pi); pts.append((x + 70, y0))
    x += 80
    # e
    pts.append((x + 45, y0 - 30)); arc(x + 25, y0 - 30, 22, 26, 0, -2 * math.pi * 0.8); pts.append((x + 55, y0))
    x += 60
    for _ in range(2):  # l l
        arc(x + 18, y0 - h * 0.55, 16, h * 0.55, math.pi * 0.5, -math.pi * 1.5); pts.append((x + 40, y0)); x += 45
    # o
    arc(x + 25, y0 - 28, 24, 28, math.pi, 3 * math.pi); pts.append((x + 60, y0 - 50))
    return pts


PALM_OFFS = [(0, 0), (70, 25), (130, 70)]      # rmprobe's palm contacts, relative to its origin


def gaps_in(img, pts):
    miss = [not dark(img, *p, r=2) for p in pts]
    gaps, run = [], 0
    for m in miss + [False]:
        if m:
            run += 1
        elif run:
            gaps.append(run)
            run = 0
    return len(pts) - sum(miss), gaps


def palm_scenario(rep, name, palm=None, taps=(), step=None, word_at=(220, 1260)):
    """Write 'hello' in pen chat's pad, with an optional resting palm
    palm=(x, y, contacts, start_s, hold_s[, flicker_period_ms]) and finger taps
    [(at_s, x, y)]. With a flicker period the palm's contacts keep lifting and
    landing again (rmprobe touch flicker), as a real resting hand does.
    Checks: no gaps in the word, the word is one stroke (nothing cut it), no ink
    left at the palm or the taps."""
    pen([(251, 1785), (252, 1785)])            # Clear, tapped with the pen
    time.sleep(1.8)
    word = cursive_hello(*word_at)
    t0 = tablet_now()
    env = f"RMPROBE_STEP={step} " if step else ""
    jobs = [f"(sleep 0.5; {env}{PROBE} screen " + " ".join(f"{x:.1f} {y:.1f}" for x, y in word) + ") &"]
    if palm:
        px, py, n, start, hold = palm[:5]
        if len(palm) > 5:
            jobs.append(f"(sleep {start}; {PROBE} touch flicker {px:.0f} {py:.0f} {int(hold * 1000)} {n} {palm[5]}) &")
        else:
            jobs.append(f"(sleep {start}; {PROBE} touch palm {px:.0f} {py:.0f} {int(hold * 1000)} {n}) &")
    for at, x, y in taps:
        jobs.append(f"(sleep {at}; {PROBE} touch tap {x:.0f} {y:.0f}) &")
    before = grab()
    sh(" ".join(jobs) + " wait")
    time.sleep(1.2)                             # retractions settle, clean refresh done
    after = grab()
    pts = sample(word, 3)
    inked, gaps = gaps_in(after, pts)
    rep.check(f"{name}: no gaps in the word", not gaps,
              f"{inked}/{len(pts)} points inked, {len(gaps)} gaps" + (f", longest {max(gaps) * 3} px" if gaps else ""))
    log = journal(t0)
    downs = sum("pen down" in l for l in log)
    ups = sum("pen up" in l for l in log)
    rep.check(f"{name}: the word is one stroke", downs == 1 and ups == 1,
              f"{downs} pen downs, {ups} pen ups")
    spots = []
    if palm:
        px, py, n = palm[0], palm[1], palm[2]
        for ox, oy in PALM_OFFS[:n]:
            spots += [(px + ox + dx, py + oy + dy) for dx in range(-6, 26, 3) for dy in range(-6, 16, 3)]
    for _, x, y in taps:
        if y < 1700:                            # on the pad (a button changes look by itself)
            spots += [(x + dx, y + dy) for dx in range(-8, 9, 3) for dy in range(-8, 9, 3)]
    if spots:
        stray = sum(dark(after, *q, r=0) and not dark(before, *q, r=0) for q in spots)
        rep.check(f"{name}: no palm or finger ink left", stray == 0, f"{stray} new dark samples")
    why = [re.sub(r"\x1b\[[0-9;]*m", "", l).split("[remarkabit] ", 1)[-1].split(" (qrc")[0]
           for l in log if "pen up" in l or "pen retract" in l or "tap src" in l or "touch " in l]
    for w in why:
        print("      " + w)
    after.save(os.path.join(REPO, "build", f"palm-{re.sub('[^a-z]+', '-', name.lower())}.png"))


def ghost_scenario(rep, name="pen hovering over a palm ghost, then writing there"):
    """A palm rests where the word will go while the pen draws a short line
    beside it (the touchscreen then cancels the contacts: ghosts), the hand
    lifts, the pen hovers over that place, then writes the word through it."""
    pen([(251, 1785), (252, 1785)])
    time.sleep(1.8)
    word = cursive_hello(220, 1260)
    mx, my = word[len(word) // 2]
    t0 = tablet_now()
    sh(f"({PROBE} touch palm {mx:.0f} {my:.0f} 1500 3) & sleep 0.3; "
       f"{PROBE} screen 900 1500 1100 1500; wait; "
       f"{PROBE} hover " + " ".join(f"{x:.1f} {y:.1f}" for x, y in word[::8]) + "; "
       f"{PROBE} screen " + " ".join(f"{x:.1f} {y:.1f}" for x, y in word))
    time.sleep(1.2)
    after = grab()
    pts = sample(word, 3)
    inked, gaps = gaps_in(after, pts)
    rep.check(f"{name}: no gaps in the word", not gaps,
              f"{inked}/{len(pts)} points inked, {len(gaps)} gaps" + (f", longest {max(gaps) * 3} px" if gaps else ""))
    for l in journal(t0):
        if "pen up" in l:
            print("      " + re.sub(r"\x1b\[[0-9;]*m", "", l).split("[remarkabit] ", 1)[-1].split(" (")[0])


def latency(rep, label, palm=None):
    pen([(251, 1785), (252, 1785)])
    time.sleep(1.8)
    jobs = ""
    if palm:
        jobs = f"({PROBE} touch palm {palm[0]} {palm[1]} 3500 3) & sleep 0.3; "
    out = sh(jobs + f"{PROBE} latency 250 1550 25; wait")
    line = out.strip().splitlines()[-1]
    rep.check(f"pen latency, {label}", "median" in line, line)
    return line


def latency_suite():
    """Pen to screen buffer on an empty pad, right after writing about 2000
    points, and once the pen has rested. Works with any build of pen chat (run it before and
    after a deploy to compare). Writes on the pad, so it refuses one with ink,
    and taps Clear at the end. Newer builds also log where the time goes."""
    install_probe()
    ensure_idle()
    rep = Report()
    with AwakeHold():
        if dark_share(grab(), 60, 1020, 1340, 1690, 3) > 0.0005:
            sys.exit("rmdrive: open pen chat with an empty pad first (there is something on it)")
        since = tablet_now()
        latency(rep, "empty pad")
        for row in range(6):
            y = 1070 + 70 * row
            pen([(120 + 10 * k, y + (22 if k % 2 else -22)) for k in range(75)])
        out = [sh(f"{PROBE} latency 250 1550 25").strip().splitlines()[-1]]
        time.sleep(4)
        out.append(sh(f"{PROBE} latency 250 1610 25").strip().splitlines()[-1])
        rep.check("pen latency, full pad, just written", "median" in out[0], out[0])
        rep.check("pen latency, full pad, after a 4 s rest", "median" in out[1], out[1])
        lines = [l.split("[remarkabit] ", 1)[1] for l in journal(since) if "pen latency ms" in l]
        for l in lines:
            print("  app: " + l)
        tap(251, 1785)
    return rep.ok


def palm_suite():
    """Pen chat must be open with a tab chosen or not (the pad works either way)."""
    install_probe()
    rep = Report()
    word = cursive_hello(220, 1260)
    right = max(x for x, _ in word)
    # The palm's nearest contact rests 60 px (5 mm) below-right of the word's
    # end: closer than a real hand can be (its contact patch alone is wider).
    beside = (right + 20, 1300)
    with AwakeHold():
        palm_scenario(rep, "word, palm resting (1 contact)", palm=(*beside, 1, 0, 4.5))
        palm_scenario(rep, "word, palm resting (3 contacts)", palm=(*beside, 3, 0, 4.5))
        palm_scenario(rep, "palm landing mid-word", palm=(*beside, 3, 1.3, 3.0))
        palm_scenario(rep, "palm landing before the pen", palm=(*beside, 3, 0.0, 4.5))
        palm_scenario(rep, "finger taps while writing (pad and Clear)",
                      taps=[(0.9, 1150, 1500), (1.5, 251, 1785), (2.0, 1000, 1150)])
        palm_scenario(rep, "fast writing, palm resting", palm=(*beside, 3, 0, 3.0), step=300)
        # A real resting hand flickers: contacts lift and land again, and the
        # hand's edge blinks (the user's try on 25 Dec cut strokes this way).
        palm_scenario(rep, "flickering palm resting (2 contacts)", palm=(*beside, 2, 0, 4.5, 150))
        palm_scenario(rep, "fast flickering palm (3 contacts)", palm=(*beside, 3, 0, 4.5, 60))
        palm_scenario(rep, "flickering palm landing mid-word", palm=(*beside, 3, 1.3, 3.0, 100))
        palm_scenario(rep, "flickering palm right under the word", palm=(right - 200, 1330, 3, 0, 4.5, 80))
        ghost_scenario(rep)
        latency(rep, "no palm")
        latency(rep, "palm resting", palm=(900, 1450))
    print("palm suite: " + ("PASS" if rep.ok else "FAIL") + " (injected pen and touch)")
    return rep.ok


def main():
    if len(sys.argv) < 2:
        sys.exit(__doc__)
    cmd = sys.argv[1]
    if cmd == "open":
        install_probe()
        with AwakeHold():
            bid, _ = open_app(sys.argv[2], sys.argv[3] if len(sys.argv) > 3 else None)
        print(f"running {sys.argv[2]} build {bid}")
    elif cmd == "restart":
        restart_xovi()
    elif cmd == "shot":
        grab().save(sys.argv[2])
    elif cmd == "palm-test":
        sys.exit(0 if palm_suite() else 1)
    elif cmd == "latency-test":
        sys.exit(0 if latency_suite() else 1)
    elif cmd == "ink-test":
        sys.exit(ink_test())
    else:
        sys.exit(__doc__)


if __name__ == "__main__":
    try:
        main()
    except RuntimeError as e:
        sys.exit(f"rmdrive: {e}")
