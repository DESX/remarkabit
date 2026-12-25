"""What one pen sample costs in lib/ink, on this PC (no tablet).

    tools/py tools/inkbench.py [ITEMS ...]      (default 0 1000 3000 6000)

Pen chat runs headless with the tablet's kind of renderer (Qt's software one:
no GPU, only changed pixels repainted; the tablet's own is reMarkable's fork
of the same idea). For each amount of ink already on the pad (ITEMS sample
points of small handwriting) it feeds pen samples one by one through the real
PenInput and InkLayer, with a frame after each, and prints the median ms of
the JavaScript part (sample to items) and of the frame (items to pixels).
The numbers are this PC's; only how they grow with the ink carries over.
"""
import json
import math
import os
import statistics
import sys
import tempfile
import time

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)


def writing(n, x0=60, y0=120, width=1400, line=130):
    """n points of small joined-up loops, in strokes of 60 points, line by line."""
    strokes, st, x, y = [], [], x0, y0
    for k in range(n):
        a = k * 0.45
        st.append((x + 14 * math.cos(a), y + 22 * math.sin(a)))
        x += 2.2
        if len(st) == 60:
            strokes.append(st)
            st, x = [], x + 25
            if x > x0 + width - 160:
                x, y = x0, y + line
                if y > y0 + 6 * line:
                    y = y0 + 40
    return strokes + ([st] if st else [])


def main():
    sizes = [int(a) for a in sys.argv[1:]] or [0, 1000, 3000, 6000]
    data = tempfile.mkdtemp(prefix="inkbench-")
    os.environ["XDG_DATA_HOME"] = os.environ["XDG_CONFIG_HOME"] = data
    os.environ.setdefault("QT_QPA_PLATFORM", "offscreen")
    os.environ.setdefault("QT_QUICK_BACKEND", "software")
    os.environ["QT_QPA_UPDATE_IDLE_TIME"] = "0"     # the wait is known (5 ms); time the work
    import rvapps
    a = rvapps.App("chat", data, rvapps.serve())
    ink = a.r.findChild(a.P.QQuickItem, "ink")
    a.ev('penInput.streamActive = true')
    a.until(lambda: a.ev("!!penInput.stream"), 3000)
    a.ev("penInput.stream.status = 1")
    a.ev('penInput.stream.textMessageReceived("h 1 1404 1872\\nd 1")')
    frames = {"n": 0}
    a.v.frameSwapped.connect(lambda: frames.__setitem__("n", frames["n"] + 1))
    msg = a.ev("penInput.stream").textMessageReceived
    ox, oy = (float(a.ev(f"penInput.mapToItem(null, 0, 0).{c}")) for c in "xy")
    out = []
    for n in sizes:
        a.ev("ink.clear()")
        for st in writing(n):
            a.ev("ink.addStrokes(" + json.dumps([[round(v, 1) for p in st for v in p]]) + ")")
        a.until(lambda: not a.ev("ink._waiting"), 15000)
        a.pump(100)
        points = sum(len(s) for s in writing(n))
        items = int(a.ev("ink.items"))
        js, fr = [], []
        for k, (x, y) in enumerate(p for st in writing(180, y0=600) for p in st):
            first = k % 60 == 0
            t0 = time.perf_counter()
            msg.emit(f"s {time.time() * 1000:.0f} {ox + x:.1f} {oy + y:.1f} 900 {11 if first else 3}")
            t1 = time.perf_counter()
            f0 = frames["n"]
            while frames["n"] == f0 and time.perf_counter() - t1 < 0.05:
                a.app.processEvents()
            t2 = time.perf_counter()
            if not first and frames["n"] > f0:
                js.append((t1 - t0) * 1000)
                fr.append((t2 - t1) * 1000)
            if k % 60 == 59:
                msg.emit(f"s {time.time() * 1000:.0f} {ox + x:.1f} {oy + y:.1f} 0 2")
                a.pump(5)
        out.append((points, statistics.median(js), statistics.median(fr)))
        print(f"ink on the pad {points:5d} points, {items:4d} items: sample {out[-1][1]:6.3f} ms, frame {out[-1][2]:6.3f} ms  (n={len(js)})", flush=True)
    os._exit(0)


if __name__ == "__main__":
    main()
