"""What a resting palm does to PenInput/InkLayer, replayed through real Qt Quick.

    tools/py tools/replay/qt_palm.py        (needs .tools, see README; no tablet)

The tablet gives pen and palm to QML on ONE mouse device, the core pointer (see
the journal lines in docs/palm-breaks-writing.md). Each case draws the same
straight pen stroke and mixes in what the palm adds to that device, 330 px or
more from the nib. Prints, per case, the strokes and the longest hole in the ink.
"""
import os, sys
os.environ.setdefault("QT_QPA_PLATFORM", "offscreen")
os.environ.setdefault("QT_QUICK_BACKEND", "software")
from PySide6.QtCore import QEvent, QPointF, Qt, QUrl, QTimer
from PySide6.QtGui import QGuiApplication, QMouseEvent
from PySide6.QtQuick import QQuickView

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
app = QGuiApplication([])
QML = b"""
import QtQuick
import "file://%s/lib/ink"
Item { width: 1400; height: 800
  function strokes() { return JSON.stringify(ink.strokes()) }
  InkLayer { id: ink; anchors.fill: parent; minStep: 2 }
  PenInput { anchors.fill: parent; debug: true
    onDown: (x, y) => ink.begin(x, y)
    onMove: (x, y) => ink.add(x, y)
    onUp: ink.end() } }
""" % ROOT.encode()
import tempfile
tmp = tempfile.mkdtemp()
open(tmp + "/t.qml", "wb").write(QML)

def wait(ms):
    t = QTimer(); t.setSingleShot(True); t.start(ms)
    while t.isActive(): app.processEvents()

P, M, R = QEvent.MouseButtonPress, QEvent.MouseMove, QEvent.MouseButtonRelease
def run(name, palm):
    v = QQuickView()
    v.engine().addImportPath(ROOT + "/tools/preview")
    v.setSource(QUrl.fromLocalFile(tmp + "/t.qml")); v.show(); wait(50)
    def ev(kind, x, y, held=True):
        p = QPointF(x, y)
        b = Qt.LeftButton if kind != M else Qt.NoButton
        app.sendEvent(v, QMouseEvent(kind, p, p, p, b, Qt.LeftButton if held and kind != R else Qt.NoButton, Qt.NoModifier))
    print("==", name, flush=True)
    ev(P, 100, 100)
    for i in range(1, 101):                 # 400 px, a sample every 4 px
        wait(2)
        if i in palm: ev(palm[i], 700 + i % 3, 420)
        ev(M, 100 + 4 * i, 100)
    ev(R, 500, 100); wait(250)
    import json
    st = json.loads(v.rootObject().strokes())
    xs = sorted(x for s in st for x, y in zip(s[::2], s[1::2]) if abs(y - 100) < 1)
    hole = max([b - a for a, b in zip(xs, xs[1:])] + [500 - xs[-1]]) if xs else 400
    global bad; bad += hole > 8
    print(f"   {len(st)} stroke(s), ink {xs[0]:.0f}..{xs[-1]:.0f} of 100..500, longest hole {hole:.0f} px", flush=True)

bad = 0
run("no palm", {})
run("palm copies as moves only", {i: M for i in range(30, 60, 5)})
run("palm press on the shared pointer mid-stroke", {40: P})
run("palm press, moves, release", {40: P, 45: M, 50: M, 60: R})
run("palm release only", {40: R})
sys.exit(f"{bad} case(s) lose ink" if bad else 0)
