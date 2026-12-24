"""Headless preview of an AppLoad app at reMarkable 2 resolution.

    python tools/preview.py apps/maze out.png [--solve] [--partial N] [--bump] [--tap X,Y]

Builds the app, loads its resources.rcc (so shared lib/ components resolve
exactly as on the tablet) in a 1404x1872 window with stubs for AppLoad's QML
modules, fails on any QML warning or error, and writes a screenshot.
--solve draws the maze's solution as one smooth pen stroke (synthetic pointer
events every few px), --partial N stops after N cells, --bump draws from the
start straight up into the outer wall.
"""
import argparse
import json
import os
import sys
from collections import deque

os.environ.setdefault("QT_QPA_PLATFORM", "offscreen")
os.environ.setdefault("QT_QUICK_BACKEND", "software")

import subprocess  # noqa: E402

from PySide6.QtCore import QEvent, QPointF, QResource, Qt, QTimer, QUrl, qInstallMessageHandler, QtMsgType  # noqa: E402
from PySide6.QtGui import QGuiApplication, QMouseEvent  # noqa: E402
from PySide6.QtQuick import QQuickView  # noqa: E402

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
    args = ap.parse_args()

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
        print(f"{what}: free strokes={doodle.property('strokeCount') if doodle else '-'} "
              f"won={root.property('won')} bumps={root.property('bumps')} "
              f"ink points={ink.property('count')} length={ink.property('length'):.0f}px "
              f"strokes kept={ink.property('strokeCount')}")

    if args.solve:
        cols, rows, cell, gx, gy = geometry()
        walls = [int(v) for v in root.property("walls").toVariant()]
        path = solution(walls, cols, rows)
        if args.partial:
            path = path[: args.partial]
        stroke([(gx + (c % cols + 0.5) * cell, gy + (c // cols + 0.5) * cell) for c in path])
        report(f"solve ({len(path)} cells)")

    if args.bump:
        cols, rows, cell, gx, gy = geometry()
        sx, sy = gx + 0.5 * cell, gy + 0.5 * cell
        # from the start through a wall of the first cell that stays inside the board
        w0 = int(root.property("walls").toVariant()[0])
        end = (sx + cell * 1.2, sy) if w0 & 2 else (sx, sy + cell * 1.2)
        stroke([(sx, sy), end])
        report("bump into a wall")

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
