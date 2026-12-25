"""Headless preview of an AppLoad app at reMarkable 2 resolution.

    python tools/preview.py apps/maze out.png [--solve] [--partial N] [--bump] [--tap X,Y]
        [--fail-at N ...] [--pace MS] [--sign] [--next] [--records] [--row N] [--data DIR]

Builds the app, loads its resources.rcc (so shared lib/ components resolve
exactly as on the tablet) in a 1404x1872 window with stubs for AppLoad's QML
modules, fails on any QML warning or error, and writes a screenshot.
--solve draws the maze's solution as one smooth pen stroke (synthetic pointer
events every few px), --partial N stops after N cells, --bump draws from the
start straight up into the outer wall.
Maze v3: --fail-at N (repeatable) draws along the solution to cell N and then
into a wall, before --solve, which carries on from the end of the line.
--pace MS waits between cells (for a non-zero time), --sign writes a name on
the new-best card and taps Done, --see taps See my maze, --next taps Next maze, --records opens the
records, --row N taps row N there, --before NAME taps the item with that
objectName before any drawing, in order (to replay a record: --data DIR
--before recordsButton --before recordRow0 --before playThis --solve). App data (the records file) goes to --data
DIR (XDG_DATA_HOME), a fresh temporary folder by default; reuse it to test
that records survive a restart.
"""
import argparse
import json
import os
import sys
from collections import deque

os.environ.setdefault("QT_QPA_PLATFORM", "offscreen")
os.environ.setdefault("QT_QUICK_BACKEND", "software")

import subprocess  # noqa: E402
import tempfile  # noqa: E402

from PySide6.QtCore import QEvent, QMetaObject, QPointF, Q_ARG, QResource, Qt, QTimer, QUrl, qInstallMessageHandler, QtMsgType  # noqa: E402
from PySide6.QtGui import QGuiApplication, QMouseEvent  # noqa: E402
from PySide6.QtQml import QQmlExpression  # noqa: E402
from PySide6.QtQuick import QQuickItem, QQuickView  # noqa: E402

W, H = 1620, 2160  # AppLoad's app size on the rM2 (scaled to 1404x1872 on screen)
HERE = os.path.dirname(os.path.abspath(__file__))

problems = []


def on_message(kind, ctx, msg):
    if kind in (QtMsgType.QtWarningMsg, QtMsgType.QtCriticalMsg, QtMsgType.QtFatalMsg):
        problems.append(msg)
    print(f"[qml] {msg}", file=sys.stderr)


def pump(app, ms=30):
    end = QTimer()
    end.setSingleShot(True)
    end.start(ms)
    while end.isActive():
        app.processEvents()


def mouse(view, kind, x, y):
    buttons = Qt.NoButton if kind == QEvent.MouseButtonRelease else Qt.LeftButton
    p = QPointF(x, y)
    ev = QMouseEvent(kind, p, p, view.mapToGlobal(p), Qt.LeftButton, buttons, Qt.NoModifier)
    QGuiApplication.sendEvent(view, ev)


def solution(walls, cols, rows):
    goal = cols * rows - 1
    prev = {0: None}
    q = deque([0])
    while q:
        c = q.popleft()
        if c == goal:
            break
        x, y = c % cols, c // cols
        for bit, n, ok in ((1, c - cols, y > 0), (2, c + 1, x < cols - 1),
                           (4, c + cols, y < rows - 1), (8, c - 1, x > 0)):
            if ok and not walls[c] & bit and n not in prev:
                prev[n] = c
                q.append(n)
    out, c = [], goal
    while c is not None:
        out.append(c)
        c = prev[c]
    return out[::-1]


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("app")
    ap.add_argument("out")
    ap.add_argument("--solve", action="store_true")
    ap.add_argument("--partial", type=int, default=0)
    ap.add_argument("--bump", action="store_true")
    ap.add_argument("--free", action="store_true", help="stroke away from the start: must still leave ink")
    ap.add_argument("--tap", action="append", default=[])
    ap.add_argument("--fail-at", type=int, action="append", default=[])
    ap.add_argument("--pace", type=int, default=0)
    ap.add_argument("--sign", action="store_true")
    ap.add_argument("--next", action="store_true")
    ap.add_argument("--see", action="store_true", help="tap See my maze on the win card")
    ap.add_argument("--records", action="store_true")
    ap.add_argument("--row", type=int, default=-1)
    ap.add_argument("--data", default="")
    ap.add_argument("--before", action="append", default=[], help="tap the item with this objectName first")
    ap.add_argument("--call", action="append", default=[], metavar="FUNC=JSON",
                    help="call a root function with one JSON argument, e.g. the diagram's applyDoc")
    ap.add_argument("--eval", action="append", default=[], metavar="JS",
                    help="evaluate JavaScript in the root item's scope (after --set and --call)")
    ap.add_argument("--stroke", action="append", default=[], metavar="X,Y X,Y ...",
                    help="a pen stroke through these window points (after --set, --call, --before)")
    ap.add_argument("--wait", type=int, default=0, help="ms to run the event loop before the screenshot")
    ap.add_argument("--set", action="append", default=[], metavar="PROP=TEXT",
                    help="set a root property first, e.g. pen chat's replyText; TEXT @file reads a file, json:... is JSON")
    args = ap.parse_args()
    # Never let the app's settings land in this PC's real ~/.local/share or ~/.config.
    data = args.data or tempfile.mkdtemp(prefix="remarkabit-preview-")
    os.makedirs(data, exist_ok=True)
    os.environ["XDG_DATA_HOME"] = os.path.abspath(data)
    os.environ["XDG_CONFIG_HOME"] = os.path.abspath(data)
    print(f"app data in {data}")

    name = os.path.basename(os.path.normpath(args.app))
    repo = os.path.dirname(HERE)
    subprocess.run([os.path.join(repo, "scripts", "build-app.sh"), name], check=True, stdout=subprocess.DEVNULL)
    manifest = json.load(open(os.path.join(args.app, "manifest.json")))
    if not QResource.registerResource(os.path.join(repo, "build", name, "resources.rcc")):
        sys.exit("cannot load resources.rcc")

    qInstallMessageHandler(on_message)
    app = QGuiApplication([])
    view = QQuickView()
    view.engine().addImportPath(os.path.join(HERE, "preview"))
    view.setResizeMode(QQuickView.SizeRootObjectToView)
    view.resize(W, H)
    view.setSource(QUrl("qrc:" + manifest["entry"]))
    if view.status() != QQuickView.Ready:
        for e in view.errors():
            print(e.toString(), file=sys.stderr)
        sys.exit(1)
    view.show()
    pump(app, 200)
    root = view.rootObject()

    for t in args.tap:
        x, y = (float(v) for v in t.split(","))
        mouse(view, QEvent.MouseButtonPress, x, y)
        mouse(view, QEvent.MouseButtonRelease, x, y)
        pump(app, 100)

    def geometry():
        board = root.findChild(object, "board")
        return (root.property("cols"), root.property("rows"), root.property("cell"),
                board.property("x") + root.property("ox"), board.property("y") + root.property("oy"))

    def stroke(points, step=6.0):
        """One pen-down stroke through points, with a move event every `step` px."""
        mouse(view, QEvent.MouseButtonPress, *points[0])
        for (x0, y0), (x1, y1) in zip(points, points[1:]):
            n = max(1, int(((x1 - x0) ** 2 + (y1 - y0) ** 2) ** 0.5 / step))
            for k in range(1, n + 1):
                mouse(view, QEvent.MouseMove, x0 + (x1 - x0) * k / n, y0 + (y1 - y0) * k / n)
            app.processEvents()
        mouse(view, QEvent.MouseButtonRelease, *points[-1])
        pump(app, 200)

    def report(what):
        ink = root.findChild(object, "ink")
        doodle = root.findChild(object, "doodle")
        on_screen = len([c for c in root.findChild(QQuickItem, "doodle").findChildren(QQuickItem)
                         if c.metaObject().className().startswith("QQuickRectangle")])
        print(f"{what}: free strokes={doodle.property('strokeCount') if doodle else '-'} free ink items={on_screen} "
              f"maze={root.property('mazeNumber')} time={root.property('elapsed'):.0f}ms "
              f"fail marks={root.findChild(object, 'fails').property('strokeCount')} "
              f"won={root.property('won')} bumps={root.property('bumps')} "
              f"ink points={ink.property('count')} length={ink.property('length'):.0f}px "
              f"strokes kept={ink.property('strokeCount')}")

    def tap_item(name, wait=300):
        # Walk the visual tree: ListView delegates have no QObject parent.
        found, todo = [], [view.contentItem()]
        while todo:
            it = todo.pop()
            if it.objectName() == name and it.isVisible():
                found.append(it)
            todo.extend(it.childItems())
        if not found:
            sys.exit(f"no visible item {name}")
        item = found[0]
        c = item.mapToScene(QPointF(item.width() / 2, item.height() / 2))
        mouse(view, QEvent.MouseButtonPress, c.x(), c.y())
        mouse(view, QEvent.MouseButtonRelease, c.x(), c.y())
        pump(app, wait)

    def trace(upto, poke):
        """From the end of the line along the solution to cell `upto`, then
        (poke) into a wall of that cell."""
        cols, rows, cell, gx, gy = geometry()
        walls = [int(v) for v in root.property("walls").toVariant()]
        path = solution(walls, cols, rows)
        upto = min(upto, len(path) - 1)
        centre = lambda c: (gx + (c % cols + 0.5) * cell, gy + (c // cols + 0.5) * cell)
        ink = root.findChild(object, "ink")
        board = root.findChild(object, "board")
        if ink.property("count") > 0:
            e = ink.property("endPoint")
            ex, ey = e.x() + board.property("x"), e.y() + board.property("y")
        else:
            ex, ey = centre(0)
        here = int((ey - gy) // cell) * cols + int((ex - gx) // cell)
        j = path.index(here) if here in path else 0
        pts = [(ex, ey)] + [centre(c) for c in path[j:upto + 1]]
        if poke:
            c = path[upto]
            x, y = centre(c)
            w = walls[c]
            for bit, dx, dy in ((1, 0, -1), (2, 1, 0), (4, 0, 1), (8, -1, 0)):
                if w & bit:
                    pts.append((x + dx * cell * 0.6, y + dy * cell * 0.6))
                    break
        mouse(view, QEvent.MouseButtonPress, *pts[0])
        for (x0, y0), (x1, y1) in zip(pts, pts[1:]):
            n = max(1, int(((x1 - x0) ** 2 + (y1 - y0) ** 2) ** 0.5 / 6.0))
            for k in range(1, n + 1):
                mouse(view, QEvent.MouseMove, x0 + (x1 - x0) * k / n, y0 + (y1 - y0) * k / n)
            app.processEvents()
            if args.pace:
                pump(app, args.pace)
        mouse(view, QEvent.MouseButtonRelease, *pts[-1])
        pump(app, 200)
        return len(path)

    for kv in args.set:
        k, v = kv.split("=", 1)
        if v.startswith("@"):
            v = open(v[1:]).read()
        elif v.startswith("json:"):
            v = json.loads(v[5:])
        root.setProperty(k, v)
        pump(app, 100)
    for fc in args.call:
        f, v = fc.split("=", 1)
        QMetaObject.invokeMethod(root, f, Q_ARG("QVariant", json.loads(v)))
        pump(app, 100)
    for js in args.eval:
        ex = QQmlExpression(view.rootContext(), root, js)
        val, bad = ex.evaluate()
        if ex.hasError():
            sys.exit(f"--eval {js!r}: {ex.error().toString()}")
        pump(app, 100)
    for name in args.before:
        tap_item(name)
    for st in args.stroke:
        stroke([tuple(float(c) for c in p.split(",")) for p in st.split()])
    if args.wait:
        # Block in Qt's event loop (not pump's busy loop), so CPU use while
        # waiting is the app's own (tools/soak.py measures it).
        from PySide6.QtCore import QEventLoop
        loop = QEventLoop()
        QTimer.singleShot(args.wait, loop.quit)
        loop.exec()

    for n in args.fail_at:
        trace(n, True)
        report(f"fail at cell {n}")

    if args.solve and root.property("won"):
        print("already won: no --solve stroke")
    elif args.solve:
        if args.partial:
            n = trace(args.partial - 1, False)
        else:
            n = trace(10 ** 6, False)
        report(f"solve ({n} cells)")

    if args.bump:
        cols, rows, cell, gx, gy = geometry()
        sx, sy = gx + 0.5 * cell, gy + 0.5 * cell
        # from the start through a wall of the first cell that stays inside the board
        w0 = int(root.property("walls").toVariant()[0])
        end = (sx + cell * 1.2, sy) if w0 & 2 else (sx, sy + cell * 1.2)
        stroke([(sx, sy), end])
        report("bump into a wall")

    if (args.see or args.next) and not args.sign:
        pad = root.findChild(QQuickItem, "sigPad")
        args.sign = pad is not None and pad.isVisible()   # a new best: sign first (as a kid must)

    if args.sign:
        pad = root.findChild(QQuickItem, "sigPad")
        if pad is None or not pad.isVisible():
            sys.exit("no signature pad: not a new best?")
        o = pad.mapToScene(QPointF(0, 0))
        w, h = pad.width(), pad.height()
        import math
        # "a wavy name": three loops, then a dot
        pts = [(o.x() + w * (0.15 + 0.6 * t / 80), o.y() + h * (0.55 - 0.2 * math.sin(t / 80 * 6 * math.pi)))
               for t in range(81)]
        stroke(pts)
        stroke([(o.x() + w * 0.82, o.y() + h * 0.3), (o.x() + w * 0.83, o.y() + h * 0.7)])
        tap_item("sigDone")
        print("signed")

    if args.see:
        tap_item("seeMaze")
    if args.next:
        tap_item("nextMaze")

    if args.records:
        tap_item("recordsButton")
    if args.row >= 0:
        tap_item(f"recordRow{args.row}")

    if args.free:
        cols, rows, cell, gx, gy = geometry()
        x, y = gx + (cols - 0.5) * cell, gy + 0.5 * cell
        stroke([(x, y), (x - cell * 0.3, y + cell * 0.4), (x + cell * 0.2, y + cell * 0.6)])
        report("free stroke away from the start")

    pump(app, 200)
    view.grabWindow().save(args.out)
    print(f"wrote {args.out}")
    if problems:
        print(f"{len(problems)} QML warning(s)", file=sys.stderr)
        sys.exit(2)


if __name__ == "__main__":
    main()
