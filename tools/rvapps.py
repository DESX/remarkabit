"""Pen chat, Diagram, Review and Maze against a fake link API that can fail, drop or
delay calls: checks that nothing written or drawn is lost or sent twice.

    tools/py tools/rvapps.py [diagram|pictures|pen|chat|review|ink|maze|all]     (default all)

Each app runs headless (the desktop preview's Qt setup, tools/preview.py) in
its own process with a throwaway data folder. The fake API answers chat.* and
diagram.* like the bridge (with the rid contract: a request id it has seen is
answered with the remembered result and applied only once), and per call can
"fail" (the link is down: 503, do nothing), "refuse" (the PC says no: 200 with
ok false), "drop" (do it, then answer an error: a lost answer) or be slow. Prints one line per check and exits 1 if any failed.
"""
import fcntl
import json
import math
import os
import subprocess
import sys
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

failed = []
drawn = []             # "down", "move", "up" as the board's PenInput emits them


def check(what, ok, detail=""):
    print(("ok   " if ok else "FAIL ") + what + (f"   [{detail}]" if detail else ""), flush=True)
    if not ok:
        failed.append(what)
    if what.startswith("stream:") and drawn:
        # What PenInput gave the app since the last stream check: compare these lines between two versions.
        print(f"     drawn: {sum(1 for d in drawn if d != 'up')} samples in {drawn.count('down')} strokes", flush=True)
        drawn.clear()


# ---- the fake API -------------------------------------------------------------------
S = {
    "doc": {"v": 1, "size": [1540, 1500], "items": []}, "rev": 1,
    "mode": {},          # call -> "fail" | "drop"
    "delay": {},         # call -> seconds
    "log": [],           # (call, body)
    "rids": {},          # call:rid -> remembered answer
    "applied": {},       # call:rid -> times applied
    "reply": None,       # chat.reply answer (dict) or a function(body) -> dict
    "answer": {"ok": True, "data": {}},
    "tab": None,         # why the tab takes no message now (a notSent code), None if it does
    "tabs": [{"target": "@1", "name": "w", "cwd": "/home/x/w", "claude": True}],
}
lock = threading.Lock()


class Fake(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def out(self, o, code=200):
        try:
            j = json.dumps(o).encode()
            self.send_response(code)
            self.send_header("Content-Length", str(len(j)))
            self.end_headers()
            self.wfile.write(j)
        except OSError:
            pass

    def do_POST(self):
        b = json.loads(self.rfile.read(int(self.headers["Content-Length"])) or "{}")
        n = self.path.strip("/")
        with lock:
            S["log"].append((n, b))
            mode, delay = S["mode"].get(n), S["delay"].get(n, 0)
        if delay:
            time.sleep(delay)
        if mode == "fail":      # the link is down: the tablet's agent answers 503, as the real one does
            return self.out({"ok": False, "error": "not connected to the PC"}, 503)
        if mode == "refuse":    # the PC got the call and said no (HTTP 200, ok false)
            return self.out({"ok": False, "error": "op 1: bad item"})
        res = self.answer_call(n, b)
        if mode == "drop":
            return self.out({"ok": False, "error": "connection closed before the reply"})
        self.out(res)

    def answer_call(self, n, b):
        doc = lambda: {"rev": str(S["rev"]), "doc": json.loads(json.dumps(S["doc"])), "error": ""}
        rid = b.get("rid")
        key = f"{n}:{rid}"
        if rid and key in S["rids"]:
            return S["rids"][key]
        if n == "chat.tabs":
            return {"ok": True, "data": {"tabs": S["tabs"]}}
        if n == "diagram.get":
            end = time.time() + 2
            while time.time() < end and str(S["rev"]) == b.get("rev") and S["mode"].get(n) != "fail":
                time.sleep(0.05)
            return {"ok": True, "data": doc()}
        res = None
        with lock:
            if n == "diagram.edit":
                for o in b["ops"]:
                    if o["op"] == "add":
                        S["doc"]["items"].append(o["item"])
                    elif o["op"] == "delete":
                        S["doc"]["items"] = [i for i in S["doc"]["items"] if i["id"] != o["id"]]
                S["rev"] += 1
                res = {"ok": True, "data": doc()}
            elif n == "diagram.undo":
                res = {"ok": False, "error": "nothing to undo"}
            elif n == "chat.send" and S["tab"]:         # refused, not remembered for its rid
                t = b.get("text") or "please read this"
                return {"ok": True, "data": {"notSent": S["tab"], "error": "tabs: " + S["tab"], "tab": "w", "text": t, "shown": t}}
            elif n in ("chat.send", "diagram.ask"):
                res = {"ok": True, "data": {"text": "typed", "shown": "typed", "since": 7}}
            elif n == "chat.reply":
                r = S["reply"]
                res = r(b) if callable(r) else (r or {"ok": True, "data": {"state": "working", "text": ""}})
            elif n == "review.list":
                res = {"ok": True, "data": {"reviews": S["reviews"], "skipped": 2}}
            elif n == "review.get":
                sh = S["sheets"].get(b["id"])
                res = {"ok": True, "data": sh} if sh else {"ok": False, "error": "no such review"}
            elif n == "review.read":
                res = S["read"](b)
            elif n == "review.send":
                res = {"ok": True, "data": {"saved": sum(d["decision"] not in ("none", "unclear") for d in b["decisions"]), "file": "x.jsonl", "older": S.get("older", False)}}
            elif n == "chat.answer":
                res = S["answer"]
            elif n == "chat.image":
                res = {"ok": True, "data": {"png": "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAAAAAA6fptVAAAACklEQVR4nGNgAAAAAgABSK+kcQAAAABJRU5ErkJggg=="}}
            else:
                res = {"ok": False, "error": "unknown call " + n}
            if rid:
                S["rids"][key] = res
                S["applied"][key] = S["applied"].get(key, 0) + 1
        return res


def serve():
    srv = ThreadingHTTPServer(("127.0.0.1", 0), Fake)
    srv.daemon_threads = True
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    return f"http://127.0.0.1:{srv.server_address[1]}/"


def calls(name, since=0):
    with lock:
        return [b for n, b in S["log"][since:] if n == name]


# ---- driving an app -------------------------------------------------------------------
class App:
    def __init__(self, name, data, api):
        from PySide6.QtCore import QResource, QUrl
        from PySide6.QtGui import QGuiApplication
        from PySide6.QtQuick import QQuickView
        import preview as P
        self.P, self.name, self.data, self.api = P, name, data, api
        if not getattr(App, "app", None):
            os.makedirs(os.path.join(HERE, "..", "build"), exist_ok=True)
            with open(os.path.join(HERE, "..", "build", ".rvapps.lock"), "w") as lk:
                fcntl.flock(lk, fcntl.LOCK_EX)      # the parts may run side by side
                subprocess.run([os.path.join(HERE, "..", "scripts", "build-app.sh"), name], check=True,
                               stdout=subprocess.DEVNULL)
                QResource.registerResource(os.path.join(HERE, "..", "build", name, "resources.rcc"))
            P.qInstallMessageHandler(P.on_message)
            App.app = QGuiApplication([])
        self.v = QQuickView()
        self.v.engine().addImportPath(os.path.join(HERE, "preview"))
        self.v.setResizeMode(QQuickView.SizeRootObjectToView)
        self.v.resize(P.W, P.H)
        self.v.setSource(QUrl("qrc:/ui/main.qml"))
        if self.v.status() != QQuickView.Ready:
            for e in self.v.errors():
                print(e.toString())
            sys.exit(1)
        self.v.show()
        self.r = self.v.rootObject()
        if name != "maze":
            self.ev("api = " + json.dumps(api))
        if name in ("diagram", "chat"):
            self.ev("backoffMs = [300, 600, 1000, 1500]")
        self.pump(300)

    def pump(self, ms):
        self.P.pump(App.app, ms)

    def ev(self, js):
        from PySide6.QtQml import QQmlExpression, qmlContext
        ex = QQmlExpression(qmlContext(self.r), self.r, js)
        val, _ = ex.evaluate()
        if ex.hasError():
            raise RuntimeError(f"{js!r}: {ex.error().toString()}")
        return val

    def prop(self, name):
        v = self.r.property(name)
        return v.toVariant() if hasattr(v, "toVariant") else v

    def stroke(self, a, b, n=20):
        from PySide6.QtCore import QEvent
        m = self.P.mouse
        m(self.v, QEvent.MouseButtonPress, *a)
        for k in range(1, n + 1):
            m(self.v, QEvent.MouseMove, a[0] + (b[0] - a[0]) * k / n, a[1] + (b[1] - a[1]) * k / n)
        m(self.v, QEvent.MouseButtonRelease, *b)
        self.pump(60)

    def find(self, name):
        todo, found = [self.v.contentItem()], []
        while todo:
            it = todo.pop()
            if it.objectName() == name and it.isVisible():
                found.append(it)
            todo.extend(it.childItems())
        return found[0] if found else None

    def tap(self, name, wait=200):
        from PySide6.QtCore import QEvent, QPointF
        it = self.find(name)
        if it is None:
            raise RuntimeError("no visible " + name)
        c = it.mapToScene(QPointF(it.width() / 2, it.height() / 2))
        self.P.mouse(self.v, QEvent.MouseButtonPress, c.x(), c.y())
        self.P.mouse(self.v, QEvent.MouseButtonRelease, c.x(), c.y())
        self.pump(wait)

    def until(self, cond, ms=8000):
        end = time.time() + ms / 1000
        while time.time() < end:
            if cond():
                return True
            self.pump(50)
        return cond()

    def close(self):
        self.r.metaObject().invokeMethod(self.r, "unloading")
        self.pump(400)
        self.v.close()
        self.v.deleteLater()
        self.pump(100)

    def stored(self, key):
        from PySide6.QtCore import QSettings
        q = QSettings(os.path.join(self.data, "remarkabit", self.name + ".ini"), QSettings.IniFormat)
        v = q.value(self.name + "/" + key, "")
        return json.loads(v) if v else None


def shapes(a):
    b = a.r.findChild(a.P.QQuickItem, "board")
    return [c for c in b.childItems() if c.metaObject().className().startswith("Shape")]


# ---- Diagram ------------------------------------------------------------------------------
def test_diagram(data, api):
    a = App("diagram", data, api)
    a.ev("watch()")
    a.pump(500)
    ink = a.r.findChild(object, "ink")
    on_pc = lambda: len(S["doc"]["items"])

    a.stroke((200, 400), (500, 600))
    a.until(lambda: on_pc() == 1, 3000)
    check("diagram: a stroke is saved while linked", on_pc() == 1 and len(shapes(a)) == 1, f"on PC {on_pc()}")

    S["mode"]["diagram.edit"] = "fail"
    a.stroke((600, 400), (900, 600))
    a.pump(1500)
    a.stroke((600, 900), (900, 1000))
    a.pump(1500)
    ob = a.stored("outbox") or []
    check("diagram: link down: strokes stay on the board, queued on disk",
          len(shapes(a)) == 3 and on_pc() == 1 and len(ob) == 2 and a.prop("pendingCount") == 2,
          f"shown {len(shapes(a))} on PC {on_pc()} queued {len(ob)} | {a.find('board') and a.r.findChild(object, 'board') and ''}")
    pend = [s.property("pending") for s in shapes(a)]
    check("diagram: unsaved strokes are drawn as pending", pend.count(True) == 2, str(pend))

    # Ask and Undo must not go on while edits cannot be saved.
    n0 = len(S["log"])
    a.ev('target = "@1"; targetName = "w"')
    a.stroke((300, 1900), (700, 1950))        # a note
    a.tap("askButton", 1500)
    a.ev("undo()")
    a.pump(1500)
    check("diagram: Ask does not run while edits are unsent and failing", not calls("diagram.ask", n0),
          a.prop("status"))
    check("diagram: Undo does not run while edits are unsent and failing", not calls("diagram.undo", n0))

    # The link comes back, but the first answer is lost (the bridge applied it).
    S["mode"]["diagram.edit"] = "drop"
    a.pump(1500)
    S["mode"].pop("diagram.edit")
    a.until(lambda: a.prop("pendingCount") == 0, 8000)
    ids = [i["id"] for i in S["doc"]["items"]]
    rids = [b["rid"] for b in calls("diagram.edit")]
    applied = {k: v for k, v in S["applied"].items() if k.startswith("diagram.edit:")}
    check("diagram: link back: every stroke saved once, none lost",
          on_pc() == 3 and len(set(ids)) == 3 and len(shapes(a)) == 3 and not a.stored("outbox"),
          f"on PC {on_pc()} shown {len(shapes(a))}")
    check("diagram: retries reuse the rid, the bridge applied each rid once",
          len(rids) > len(set(rids)) and all(v == 1 for v in applied.values()),
          f"{len(rids)} edits, {len(set(rids))} rids, applied {sorted(set(applied.values()))}")
    check("diagram: saved strokes are no longer pending", not any(s.property("pending") for s in shapes(a)))

    # A stroke during a slow edit (a dead link times out after 20 s): the board stays usable.
    S["delay"]["diagram.edit"] = 2.5
    a.stroke((200, 1200), (500, 1300))
    a.pump(1300)
    t0 = time.time()
    a.stroke((900, 1200), (1200, 1300))
    a.pump(1300)
    check("diagram: drawing goes on while an edit hangs", time.time() - t0 < 2.0 and len(shapes(a)) == 5,
          f"shown {len(shapes(a))}")
    a.until(lambda: a.prop("pendingCount") == 0, 10000)
    S["delay"].pop("diagram.edit")
    check("diagram: both saved after the slow edit", on_pc() == 5)

    # Fresh note ink is kept, and a lost Ask answer keeps the rid.
    n0 = len(S["log"])
    S["delay"]["diagram.ask"] = 1.2
    a.tap("askButton", 300)
    a.stroke((300, 2050), (700, 2080))         # written while the note is read
    a.until(lambda: not a.prop("busy"), 4000)
    note = a.r.findChild(object, "note")
    check("diagram: a note stroke written during Ask stays", note.property("strokeCount") == 1,
          f"note strokes {note.property('strokeCount')} | {a.prop('status')}")
    S["delay"].pop("diagram.ask")
    S["mode"]["diagram.ask"] = "drop"
    a.tap("askButton", 300)
    a.until(lambda: not a.prop("busy"), 4000)
    st = a.prop("status")
    S["mode"].pop("diagram.ask")
    a.tap("askButton", 300)
    a.until(lambda: not a.prop("busy"), 4000)
    asks = calls("diagram.ask", n0)
    check("diagram: a lost Ask answer says 'Not confirmed' and the retry reuses the rid",
          st.startswith("Not confirmed") and len(asks) == 3 and asks[1]["rid"] == asks[2]["rid"] != asks[0]["rid"]
          and S["applied"].get("diagram.ask:" + asks[2]["rid"]) == 1,
          st)
    a.pump(300)

    # A stroke made just before Close is saved (queued, sent).
    S["mode"]["diagram.edit"] = "fail"
    a.stroke((200, 1400), (500, 1450))
    a.close()
    ob = a.stored("outbox") or []
    check("diagram: a stroke made right before Close is queued on disk", len(ob) == 1, f"queued {len(ob)}")
    S["mode"].pop("diagram.edit")

    # Reopen: the queue is sent.
    b = App("diagram", data, api)
    b.until(lambda: on_pc() == 6 and not b.stored("outbox"), 8000)
    check("diagram: reopened, the queued stroke is saved", on_pc() == 6 and not b.stored("outbox"), f"on PC {on_pc()}")

    # An edit the PC refuses for good is dropped after 3 tries, and the edits
    # after it still get saved.
    S["mode"]["diagram.edit"] = "refuse"
    b.stroke((200, 300), (400, 320))
    b.pump(9000)
    S["mode"].pop("diagram.edit")
    b.stroke((200, 700), (400, 720))
    b.until(lambda: on_pc() == 7, 8000)
    check("diagram: an edit the PC refuses is dropped, later ones are saved",
          on_pc() == 7 and b.prop("pendingCount") == 0, f"on PC {on_pc()} pending {b.prop('pendingCount')} | {b.prop('status')}")

    # Polling for the diagram resumes after errors.
    S["mode"]["diagram.get"] = "fail"
    b.pump(2500)
    S["mode"].pop("diagram.get")
    n0 = len(S["log"])
    b.pump(3000)
    check("diagram: following the diagram resumes after errors", len(calls("diagram.get", n0)) >= 1,
          b.prop("status"))

    # A tiny pen dot is not an item either.
    ink = b.r.findChild(object, "ink")
    n_before = len(shapes(b))
    b.stroke((700, 700), (702, 701), n=1)
    b.pump(1500)
    check("diagram: a 2 px dot does not become an item", len(shapes(b)) == n_before and ink.property("strokeCount") == 0)
    b.close()


def test_pictures(data, api):
    """The strokes' pictures share one pixel budget: taken when drawn, given back
    when a stroke is redrawn or deleted; strokes without room stay segments."""
    from PySide6.QtCore import QCoreApplication, QEvent
    def big(n, w=900):
        pts = []
        for k in range(151):        # a wave: Qt takes a second for a big zigzag's corners
            pts += [20 + n * 5 + w * k / 150, 20 + n * 5 + w * (1 + math.sin(k / 10)) / 2]
        return {"id": f"b{n}", "by": "user", "kind": "stroke", "w": 5, "pts": pts}
    S["doc"]["items"] = [big(n) for n in range(20)]
    a = App("diagram", data, api)
    a.ev("watch()")
    used = lambda: a.ev("boardWorld.picturePixels")
    pictured = lambda: [s for s in shapes(a) if s.property("pictured")]
    def pump(ms):           # processEvents alone never deletes destroyed items
        a.pump(ms)
        QCoreApplication.sendPostedEvents(None, QEvent.DeferredDelete)
        a.pump(50)
    def pics():             # the pixels really held by pictures, shown or not
        t = 0
        for s in shapes(a):
            for c in s.childItems():
                if c.metaObject().className().startswith("StrokeImage") and c.property("source").toString():
                    t += c.property("pixels")
        return t
    def full(n):
        a.until(lambda: len(pictured()) == n, 6000)
        pump(800)
        return len(pictured()) == n and used() == pics() and used() <= 12e6
    say = lambda: f"{len(pictured())} of {len(shapes(a))} pictured, {used():.0f} px counted, {pics():.0f} held"
    ok = full(14)
    check("pictures: 20 large strokes stop at the shared limit, the rest stay segments", ok and len(shapes(a)) == 20, say())
    def edit(f):
        f(S["doc"]["items"])
        S["rev"] += 1
        a.ev("watch()")
        pump(600)
    edit(lambda its: its.__delitem__(slice(0, 4)))
    ok = full(14)
    check("pictures: deleted strokes give their share back, waiting ones take it", ok and len(shapes(a)) == 16, say())
    edit(lambda its: its.__delitem__(slice(0, 6)))
    ok = full(10)
    check("pictures: with room for all, all are pictures", ok and len(shapes(a)) == 10, say())
    before = used()
    def redraw(its):
        for i, it in enumerate(its):
            its[i] = dict(big(i, 450), id=it["id"])
    edit(redraw)
    ok = full(10)
    check("pictures: redrawn strokes swap their share for the new size", ok and used() < before / 3, say())
    edit(lambda its: its.clear())
    pump(500)
    check("pictures: an empty board holds nothing", used() == 0 and not shapes(a), say())


# ---- the pen stream (on Diagram's board) ----------------------------------------------------
def test_pen(data, api):
    b = App("diagram", data, api)
    b.pump(500)

    # The pen from the digitizer: the real PenStream.qml over a stand-in
    # QtWebSockets (tools/preview/QtWebSockets); the test plays the agent.
    from PySide6.QtCore import QEvent
    b.ev('tool = "pen"; boardPen.streamActive = true')
    b.until(lambda: b.ev("!!boardPen.stream"), 3000)
    def msg(text):
        b.ev("boardPen.stream.textMessageReceived(" + json.dumps(text) + ")")
    def hello(new=True):
        b.ev("boardPen.stream.status = 1")
        msg("h 1 1404 1872\nd 1" if new else "h 1 1404 1872")
    def drop():
        b.ev("boardPen.stream.status = 3")
    def scene(x, y):
        return [float(b.ev(f"boardPen.mapToItem(null, {x}, {y}).x")), float(b.ev(f"boardPen.mapToItem(null, {x}, {y}).y"))]
    def PS(k, x, y, flags=3):
        msg(f"s {k} {x:.1f} {y:.1f} 900 {flags}")
    def M(kind, x, y):
        b.P.mouse(b.v, kind, x, y)
    palm = scene(900, 900)
    def palm_event(k, pid):
        # A flickering palm: lands, moves, lifts, every 30 samples; its touch
        # and its mouse copies at the palm, 300+ px from the line.
        if k % 30 == 5:
            b.ev(f"boardPen._contact({{pointId: {pid}, x: 900, y: 900, area: {{width: 90, height: 90}}}}, 'down')")
            M(QEvent.MouseButtonPress, palm[0], palm[1])
        if k % 30 == 12:
            M(QEvent.MouseMove, palm[0] + 5, palm[1])
        if k % 30 == 20:
            M(QEvent.MouseButtonRelease, palm[0] + 5, palm[1])
            b.ev(f"boardPen._contact({{pointId: {pid}, x: 900, y: 900, area: {{width: 90, height: 90}}}}, 'up')")
    def word(y0, x0=300, n=240):
        return [scene(x, y) for x, y in [(x0 + 3 * k, y0 + (25 if (k // 8) % 2 else 0) + k % 8 * 3) for k in range(n)]]
    def items():
        return len(shapes(b))
    def strokes_since(n):
        b.until(lambda: len(S["doc"]["items"]) >= n, 1500)
        return [i for i in S["doc"]["items"][n:] if i.get("kind") == "stroke"]
    def spans(st, lo, hi):          # a stroke with points both left of lo and right of hi joins two letters
        xs = st["pts"][0::2]
        return min(xs) < lo and max(xs) > hi
    def pen_word(sp, k0=0, palm_pid=None, mouse=False):
        for k, (x, y) in enumerate(sp):
            PS(k0 + k, x, y, 11 if k == 0 else 3)
            if mouse:
                M(QEvent.MouseButtonPress if k == 0 else QEvent.MouseMove, x, y)
            if palm_pid is not None:
                palm_event(k, palm_pid + k // 30)
            if k % 10 == 0:
                b.pump(2)
    def lift(sp, mouse=False):
        PS(9999, *sp[-1], flags=2)
        if mouse:
            M(QEvent.MouseButtonRelease, *sp[-1])
        b.pump(1600)
    from PySide6.QtCore import QObject, SIGNAL
    board_pen = b.ev("boardPen")
    on = [lambda x, y: drawn.append("down"), lambda x, y: drawn.append("move"), lambda: drawn.append("up")]
    QObject.connect(board_pen, SIGNAL("down(double,double)"), on[0])
    QObject.connect(board_pen, SIGNAL("move(double,double)"), on[1])
    QObject.connect(board_pen, SIGNAL("up()"), on[2])
    hello()
    b.pump(50)
    ink = b.r.findChild(object, "ink")

    # 1. Live stream, flickering palm: every sample, one stroke.
    n0, d0 = items(), len(S["doc"]["items"])
    sp = word(600)
    pen_word(sp[:100], palm_pid=100)
    # A palm's mouse press with no touch reported yet (xochitl's order varies):
    # while the stream is live the mouse takes no part.
    M(QEvent.MouseButtonPress, palm[0] - 300, palm[1])
    M(QEvent.MouseMove, palm[0] - 295, palm[1])
    for k in range(100, 240):
        PS(k, *sp[k], 3)
        palm_event(k, 100 + k // 30)
        if k % 10 == 0:
            b.pump(2)
    M(QEvent.MouseButtonRelease, palm[0] - 295, palm[1])
    mid_down = b.ev("boardPen.penIsDown")
    lift(sp)
    check("stream: a palm landing and lifting during a stroke never ends it", mid_down is True, f"down before the lift: {mid_down}")
    check("stream: every digitizer sample of the stroke is kept", b.ev("boardPen.moves") == len(sp) - 1,
          f"moves {b.ev('boardPen.moves')} of {len(sp) - 1}")
    check("stream: one stroke, one item, nothing from the palm", items() == n0 + 1, f"items +{items() - n0}")
    # Saved and at rest, it is one picture; unsaved (grey) it is segments again.
    sh = shapes(b)[-1]
    nseg = len(sh.property("segs").toVariant())
    b.until(lambda: sh.property("pictured"), 4000)
    was = sh.property("pictured")
    sh.setProperty("pending", True)
    b.pump(100)
    grey = sh.property("pictured")
    sh.setProperty("pending", False)
    b.until(lambda: sh.property("pictured"), 2000)
    check("diagram: a saved stroke is one picture, an unsaved one is segments",
          nseg > 20 and was is True and grey is False and sh.property("pictured") is True, f"{nseg} segments, {was} {grey}")

    # The pen lands while the picture is being drawn: it waits for the lift.
    sh.setProperty("json", sh.property("json").replace('"pts":', '"was":1,"pts":'))
    b.ev("boardPen._down = true")
    b.pump(900)
    not_begun = sh.property("canPicture")
    b.ev("boardPen._down = false")
    sh.metaObject().invokeMethod(sh, "bakeNow")
    b.ev("boardPen._down = true")
    b.until(lambda: sh.property("canPicture"), 3000)
    b.pump(700)
    held = sh.property("canPicture"), sh.property("pictured")
    b.ev("boardPen._down = false")
    b.until(lambda: sh.property("pictured"), 2000)
    check("diagram: the pen lands while a picture is drawn: swapped only after the lift",
          not_begun is False and held == (True, False) and sh.property("pictured") is True, f"{not_begun} {held} {sh.property('pictured')}")

    # 2. The agent loses the digitizer mid-stroke ('d 0'): the same stroke goes on by mouse.
    n0 = items()
    sp = word(800)
    pen_word(sp[:120], mouse=True)
    msg("d 0")
    for x, y in sp[120:]:
        M(QEvent.MouseMove, x, y)
    mid_down = b.ev("boardPen.penIsDown")
    M(QEvent.MouseButtonRelease, *sp[-1])
    b.pump(1600)
    mv = b.ev("boardPen.moves")
    check("stream: the digitizer closing mid-stroke does not end or shorten it", mid_down is True and mv >= 235 and items() == n0 + 1,
          f"down {mid_down}, moves {mv} of 239, items +{items() - n0}")
    msg("d 1")

    # 3. The agent restarts mid-letter (stream away for good): letters stay apart, both whole.
    d0, n0 = len(S["doc"]["items"]), items()
    l1, l2 = word(1000, 300, 70), word(1000, 520, 70)
    pen_word(l1[:30], mouse=True)
    drop()
    for x, y in l1[30:]:
        M(QEvent.MouseMove, x, y)
    M(QEvent.MouseButtonRelease, *l1[-1])
    b.pump(400)
    M(QEvent.MouseButtonPress, *l2[0])
    for x, y in l2[1:]:
        M(QEvent.MouseMove, x, y)
    mv2 = b.ev("boardPen.moves")
    M(QEvent.MouseButtonRelease, *l2[-1])
    b.pump(200)
    hello()
    b.pump(1600)
    st = strokes_since(d0)
    check("stream: after the agent restarts mid-letter, the letters stay apart and the next is whole",
          len(st) == 2 and not any(spans(x, 500, 520) for x in st) and mv2 == 69,
          f"{len(st)} strokes, joined {[spans(x, 500, 520) for x in st]}, letter 2 moves {mv2} of 69")

    # 4. An agent from before the 'd' lines (no stroke marks): the pen still draws.
    o0 = b.ev("boardPen.stream.opened")
    drop()
    b.pump(150)
    check("stream: PenStream reconnects within 150 ms of a drop", b.ev("boardPen.stream.opened") == o0 + 1,
          f"opened {b.ev('boardPen.stream.opened') - o0} times")
    hello(new=False)
    n0 = items()
    sp = word(400, 300, 80)
    PS(1, *sp[0], flags=2)                       # hovering, then down
    for k, (x, y) in enumerate(sp):
        PS(2 + k, x, y, 3)
        M(QEvent.MouseButtonPress if k == 0 else QEvent.MouseMove, x, y)   # xochitl's copy of the pen
    lift(sp, mouse=True)
    check("stream: with an older agent (protocol 1, no marks) the pen draws", items() == n0 + 1 and b.ev("boardPen.moves") == 79,
          f"items +{items() - n0}, moves {b.ev('boardPen.moves')} of 79")
    drop()
    b.pump(150)

    # 5. Writing while the first connection is made: the mouse draws, the stream carries it on: one whole stroke.
    n0 = items()
    sp = word(1200)
    M(QEvent.MouseButtonPress, *sp[0])
    for x, y in sp[1:100]:
        M(QEvent.MouseMove, x, y)
    hello()
    for k in range(100, 240):
        PS(k, *sp[k], 3)
        M(QEvent.MouseMove, *sp[k])
    lift(sp, mouse=True)
    check("stream: a stroke begun before the stream connects is kept whole, as one stroke",
          items() == n0 + 1 and b.ev("boardPen.moves") >= 238, f"items +{items() - n0}, moves {b.ev('boardPen.moves')}")

    # 6. The agent is down: the mouse draws everything.
    drop()
    n0 = items()
    sp = word(1300)
    M(QEvent.MouseButtonPress, *sp[0])
    for x, y in sp[1:]:
        M(QEvent.MouseMove, x, y)
    M(QEvent.MouseButtonRelease, *sp[-1])
    b.pump(1600)
    check("stream: with the agent down the mouse draws the whole stroke", items() == n0 + 1 and b.ev("boardPen.moves") == 239,
          f"items +{items() - n0}, moves {b.ev('boardPen.moves')}")

    # 7. A drop between strokes: nothing is drawn twice.
    hello()
    d0 = len(S["doc"]["items"])
    a1, a2 = word(500, 300, 60), word(500, 600, 60)
    pen_word(a1)
    lift(a1)
    drop()
    M(QEvent.MouseButtonPress, *a2[0])
    for x, y in a2[1:]:
        M(QEvent.MouseMove, x, y)
    M(QEvent.MouseButtonRelease, *a2[-1])
    b.pump(200)
    hello()
    b.pump(1600)
    check("stream: a drop between strokes draws nothing twice", len(strokes_since(d0)) == 2, f"{len(strokes_since(d0))} strokes")

    # 8. A stroke begun off the board, the stream dropping and coming back mid-way: not drawn on the board.
    n0 = items()
    off = scene(-60, 300)
    PS(1, *off, 11)
    PS(2, off[0] + 20, off[1], 3)
    drop()
    b.pump(150)
    hello()
    on = scene(200, 300)
    for k in range(20):
        PS(3 + k, on[0] + 5 * k, on[1], 3)
    PS(99, on[0] + 100, on[1], 2)
    b.pump(1600)
    check("stream: a stroke begun off the board is not drawn on it, even after a drop", items() == n0, f"items +{items() - n0}")

    # 9. A palm alone with the stream live and the pen away for 2.5 s draws nothing.
    n0 = items()
    b.ev("boardPen._contact({pointId: 400, x: 900, y: 900, area: {width: 90, height: 90}}, 'down')")
    M(QEvent.MouseButtonPress, *palm)
    for k in range(50):
        M(QEvent.MouseMove, palm[0] + k % 7, palm[1] + k % 5)
        b.pump(50)
    M(QEvent.MouseButtonRelease, *palm)
    b.ev("boardPen._contact({pointId: 400, x: 900, y: 900, area: {width: 90, height: 90}}, 'up')")
    b.pump(1600)
    check("stream: a palm alone, pen away 2.5 s, draws nothing", items() == n0 and ink.property("strokeCount") == 0,
          f"items +{items() - n0}, live strokes {ink.property('strokeCount')}")

    # 10. A palm press just before the stream connects is not joined to the pen.
    drop()
    b.pump(150)
    d0 = len(S["doc"]["items"])
    M(QEvent.MouseButtonPress, *palm)
    M(QEvent.MouseMove, palm[0] + 40, palm[1] + 30)
    hello()
    sp = word(300, 300, 60)
    pen_word(sp)
    M(QEvent.MouseButtonRelease, palm[0] + 40, palm[1] + 30)
    lift(sp)
    st = strokes_since(d0)
    check("stream: a palm press before the stream connects is not joined to the pen",
          not any(spans(x, 500, 800) for x in st) and any(min(x["pts"][0::2]) < 320 for x in st),
          f"{len(st)} strokes, x ranges {[(min(x['pts'][0::2]), max(x['pts'][0::2])) for x in st]}")

    # 11. The eraser end does not ink.
    n0 = items()
    sp = word(500, 300, 60)
    for k, (x, y) in enumerate(sp):
        PS(k, x, y, 15 if k == 0 else 7)
    PS(999, *sp[-1], flags=6)
    b.pump(1600)
    check("stream: the eraser end does not ink", items() == n0 and ink.property("strokeCount") == 0)

    # 12. A pen parked in range and jittering is not 'near'; one moving over the board is.
    b.pump(1700)
    park = scene(700, 700)
    for k in range(40):
        PS(k, park[0] + (k % 3) * 2, park[1] + (k % 2) * 2, flags=2)
        b.pump(50)
    parked = b.ev("boardPen.penNear")
    for k in range(10):
        PS(k, park[0] + 30 * k, park[1], flags=2)
    moving = b.ev("boardPen.penNear")
    check("stream: a parked, jittering pen does not block finger taps; a moving one counts as near",
          parked is False and moving is True, f"parked {parked}, moving {moving}")

    # 13. A slow 'O' ending where it began, the pen lifted away: not near 2 s later.
    import math
    o = [scene(800 + 100 * math.cos(k / 40 * 2 * math.pi), 800 + 100 * math.sin(k / 40 * 2 * math.pi)) for k in range(41)]
    PS(98, *o[0], flags=2)                       # hovering where it lands (and lifts)
    for k, (x, y) in enumerate(o):
        PS(k, x, y, 11 if k == 0 else 3)
        b.pump(45)
    PS(99, *o[-1], flags=2)
    b.pump(2000)
    check("stream: after a slow stroke and a lift, finger taps work again", b.ev("boardPen.penNear") is False)

    # 14. The stream comes back mid-stroke while the mouse lags behind the pen: the rest is drawn.
    # 105 px behind: one stroke. 300 px behind, or 105 px but the mouse is at a palm: a stroke of its own.
    line = [scene(300 + 3 * k, 1100) for k in range(200)]
    def contact(what):
        b.ev(f"boardPen._contact({{pointId: 500, x: 327, y: 1100, area: {{width: 90, height: 90}}}}, '{what}')")
    for lag, at_palm, want in ((35, False, 1), (100, False, 2), (35, True, 2)):
        drop()
        b.pump(150)
        d0 = len(S["doc"]["items"])
        M(QEvent.MouseButtonPress, *line[0])
        for x, y in line[1:10]:
            M(QEvent.MouseMove, x, y)
        if at_palm:
            contact("down")
        hello()
        for k in range(9 + lag, 200):
            PS(k, *line[k], 3)
            M(QEvent.MouseMove, *line[k - lag])
        lift(line, mouse=True)
        if at_palm:
            contact("up")
            b.pump(350)
        st = strokes_since(d0)
        n, all_n = sum(1 for d in drawn if d != "up"), 10 + 200 - 9 - lag
        check(f"stream: back mid-stroke with the mouse {3 * lag} px behind{' at a palm' if at_palm else ''}, the rest is drawn",
              n == all_n and any(max(x["pts"][0::2]) > 890 for x in st) and len(st) == want,
              f"{n} of {all_n} samples, {len(st)} strokes")
    line = line[:130]

    # 15. The same with the mouse so late that its press comes after the stream is back.
    drop()
    b.pump(150)
    d0 = len(S["doc"]["items"])
    hello()
    for k in range(5, 12):
        PS(k, *line[k], 3)
    M(QEvent.MouseButtonPress, *line[0])
    for k in range(12, 130):
        PS(k, *line[k], 3)
        M(QEvent.MouseMove, *line[k - 11])
    lift(line, mouse=True)
    st = strokes_since(d0)
    n = sum(1 for d in drawn if d != "up")
    check("stream: back mid-stroke before the mouse's press arrives, the stroke is drawn as one",
          n == 1 + 118 and len(st) == 1, f"{n} of 119 samples, {len(st)} strokes")

    # 16. The same late press, but it is a palm's, and the pen's stroke began off the board
    # with the stream live: the board draws nothing.
    n0 = items()
    PS(1, *off, 11)
    PS(2, *line[0], 3)
    M(QEvent.MouseButtonPress, *palm)
    for k in range(3, 40):
        PS(k, *line[k], 3)
    M(QEvent.MouseButtonRelease, *palm)
    lift(line[:40])
    check("stream: a palm press does not make the board draw a stroke begun off it", items() == n0 and not drawn,
          f"items +{items() - n0}, {len(drawn)} events")

    # 17. The stream comes back as the pen lifts: the lagging mouse finishes the stroke, which ends.
    for how in ("released", "released, and the pen gone", "a palm holds the mouse"):
        drop()
        b.pump(150)
        d0 = len(S["doc"]["items"])
        M(QEvent.MouseButtonPress, *line[0])
        for x, y in line[1:60]:
            M(QEvent.MouseMove, x, y)
        hello()
        if "gone" not in how:           # out of range already: the digitizer says nothing
            PS(60, *line[79], 2)
        for x, y in line[60:80]:
            M(QEvent.MouseMove, x, y)
        if "released" in how:
            M(QEvent.MouseButtonRelease, *line[79])
        b.pump(400)
        down = b.ev("boardPen.penIsDown")
        b.pump(1700)
        near = b.ev("boardPen.penNear")
        if "released" not in how:
            M(QEvent.MouseButtonRelease, *line[79])
        st = strokes_since(d0)
        n = sum(1 for d in drawn if d != "up")
        check(f"stream: back as the pen lifts ({how}), the stroke is whole and ends",
              down is False and near is False and n == 80 and len(st) == 1,
              f"down {down}, near {near}, {n} of 80 samples, {len(st)} strokes")

    # A stroke starting outside the board is not drawn on it.
    n0 = items()
    out = scene(-50, 300)
    PS(2000, *out, 11)
    PS(2001, out[0] + 30, out[1])
    PS(2002, out[0] + 30, out[1], flags=2)
    b.pump(1600)
    check("stream: a stroke that starts off the board is not drawn on it", items() == n0)
    b.ev("boardPen.streamActive = false")
    b.pump(50)
    b.close()


# ---- pen chat -------------------------------------------------------------------------------
def long_question(lines=30, whole=True):
    text = "\n".join(f"line {i + 1:02d}: rm -rf /home/x/work/project-{i}/build  # step {i + 1}" for i in range(lines))
    return {"id": "q-" + str(lines), "text": "Bash command\n" + text + "\nDo you want to proceed?", "whole": whole,
            "options": [{"n": 1, "label": "Yes"},
                        {"n": 2, "label": "Yes, and don't ask again for rm commands in /home/x/work/project and every "
                                          "folder below it, for the rest of this session and the next ones too"},
                        {"n": 3, "label": "No, and tell Claude what to do differently (esc)"}]}


def test_chat(data, api):
    a = App("chat", data, api)
    a.ev('target = "@1"; targetName = "w"')
    ink = a.r.findChild(object, "ink")
    p = ink.mapToScene(a.P.QPointF(0, 0))
    px, py = p.x(), p.y()

    # Strokes written while a send is read stay on the pad.
    S["delay"]["chat.send"] = 1.2
    n0 = len(S["log"])
    a.stroke((px + 100, py + 100), (px + 400, py + 150))
    a.ev("send()")
    a.pump(200)
    a.stroke((px + 100, py + 300), (px + 400, py + 350))
    a.stroke((px + 500, py + 300), (px + 800, py + 350))
    a.until(lambda: not a.prop("busy"), 4000)
    S["delay"].pop("chat.send")
    check("chat: strokes written during a send stay; the sent one is cleared", ink.property("strokeCount") == 2,
          f"pad strokes {ink.property('strokeCount')} | {a.prop('status')}")
    a.until(lambda: calls("chat.reply", n0), 3000)
    sends = calls("chat.send", n0)
    replies = calls("chat.reply", n0)
    check("chat: chat.send carries a rid, chat.reply carries whole: true",
          sends and sends[0].get("rid") and replies and all(r.get("whole") is True for r in replies),
          json.dumps({k: v for k, v in (replies[0] if replies else {}).items()}))
    pend = a.stored("pending")
    check("chat: the pending reply is kept on disk", pend and pend.get("rid") == sends[0]["rid"] and pend["since"] == 7,
          json.dumps(pend))

    # Polling resumes after errors; the reply is shown when it comes.
    S["mode"]["chat.reply"] = "fail"
    a.pump(2500)
    check("chat: a failed poll says reconnecting", a.prop("status").startswith("Reconnecting"), a.prop("status"))
    S["mode"].pop("chat.reply")
    S["reply"] = {"ok": True, "data": {"state": "done", "text": "late answer", "pictures": [{"id": "p1", "name": "one.png"}]}}
    a.until(lambda: a.prop("replyText") == "late answer", 5000)
    check("chat: polling resumed after errors and the reply arrived", a.prop("replyText") == "late answer"
          and not a.prop("waiting") and not a.stored("pending"), a.prop("status"))
    a.until(lambda: "p1" in (a.prop("pictureData") or {}), 3000)
    check("chat: the reply's picture is loaded", "p1" in (a.prop("pictureData") or {}))
    a.tap("viewerBack")

    # A lost send answer: "Not confirmed", and Send again reuses the rid (typed once).
    n0 = len(S["log"])
    S["reply"] = {"ok": True, "data": {"state": "working", "text": ""}}
    S["mode"]["chat.send"] = "drop"
    a.ev("send()")
    a.until(lambda: not a.prop("busy"), 3000)
    st = a.prop("status")
    S["mode"].pop("chat.send")
    a.ev("send()")
    a.until(lambda: not a.prop("busy"), 3000)
    sends = calls("chat.send", n0)
    check("chat: a lost send says 'Not confirmed', the retry reuses the rid and is typed once",
          st.startswith("Not confirmed") and "not be sent twice" in st and len(sends) == 2
          and sends[0]["rid"] == sends[1]["rid"] and S["applied"]["chat.send:" + sends[0]["rid"]] == 1, st)
    check("chat: the pad is empty once it was sent", ink.property("strokeCount") == 0)
    a.stroke((px + 100, py + 100), (px + 400, py + 150))
    S["mode"]["chat.send"] = "fail"
    a.ev("send()")
    a.until(lambda: not a.prop("busy"), 3000)
    a.stroke((px + 100, py + 300), (px + 400, py + 350))
    S["mode"].pop("chat.send")
    n1 = len(S["log"])
    S["delay"]["chat.send"] = 0.5
    a.ev("send()")
    a.until(lambda: not a.prop("busy"), 3000)
    S["delay"].pop("chat.send")
    s2 = calls("chat.send", n1)
    check("chat: changed pad content gets a new rid", s2 and s2[0]["rid"] != calls("chat.send", n0)[-2]["rid"])

    # The question card: a 30-line question, all of it, in pages; answer by id.
    q = long_question(30)
    S["reply"] = lambda b: ({"ok": True, "data": {"state": "asking", "text": "", "question": q}} if not S.get("answered")
                            else {"ok": True, "data": {"state": "working", "text": ""}})
    S["answer"] = {"ok": False, "error": "the question has changed"}
    a.until(lambda: a.find("questionCard") is not None, 4000)
    card = a.find("questionCard")
    tv = a.find("questionText")
    # The page count follows the text's layout: read it once the text is laid
    # out and the count has held for a few frames (it was read too early before).
    def settled():
        if not tv:
            return False
        b = tv.childItems()[0]
        now = (tv.property("pages"), b.property("lineCount"), card.property("height"))
        settled.hist = (getattr(settled, "hist", []) + [now])[-4:]
        return now[1] >= 32 and len(settled.hist) == 4 and len(set(settled.hist)) == 1
    a.until(settled, 3000)
    pages = tv.property("pages") if tv else 0
    body = [c for c in tv.childItems()][0] if tv else None
    full = body.property("text") == q["text"] if body else False
    seen = []
    for k in range(pages):
        seen.append(card.property("page"))
        if k < pages - 1:
            a.tap("questionNext", 150)
    covered = pages * tv.property("pageH") >= body.property("contentHeight") if body else False
    lines = body.property("lineCount") if body else 0
    check("chat: a 30-line question is shown whole, in pages", card is not None and full and pages > 1 and covered
          and seen == list(range(pages)) and lines >= 32,
          f"pages {pages}, lines {lines}, card height {card.property('height') if card else 0}")
    b2 = a.find("answer2")
    lab = [c for c in b2.childItems() if c.metaObject().className().startswith("QQuickText")][0]
    check("chat: a long choice shows its whole label", lab.property("lineCount") >= 2 and
          b2.property("height") >= lab.property("contentHeight"), f"{lab.property('lineCount')} lines")
    n0 = len(S["log"])
    a.tap("answer2", 600)
    ans = calls("chat.answer", n0)
    check("chat: an answer error is shown and the card stays", a.prop("status").startswith("Not answered")
          and a.find("questionCard") is not None, a.prop("status"))
    check("chat: chat.answer sends the question id", ans and ans[0].get("id") == q["id"] and ans[0]["n"] == 2,
          json.dumps({k: v for k, v in ans[0].items() if k != "question"}) if ans else "")
    S["answer"] = {"ok": True, "data": {}}
    a.tap("answer1", 300)
    check("chat: after a good answer the card stays until the next poll", a.find("questionCard") is not None)
    S["answered"] = True
    a.until(lambda: a.find("questionCard") is None, 4000)
    check("chat: the next poll without the question takes the card away", a.find("questionCard") is None)
    S["answered"] = False
    S["reply"] = {"ok": True, "data": {"state": "asking", "text": "", "question": long_question(8, whole=False)}}
    a.until(lambda: a.find("questionCard") is not None, 4000)
    check("chat: a question that is not whole offers no choices", a.find("questionCard") is not None
          and a.find("answer1") is None)

    # No news for maxWaitMs: polling stops with Check again; it resumes on a tap.
    S["reply"] = {"ok": True, "data": {"state": "unknown", "text": ""}}
    a.ev("maxWaitMs = 3000")
    a.until(lambda: a.prop("stalled"), 8000)
    a.pump(300)
    n0 = len(S["log"])
    a.pump(3000)
    check("chat: polling on 'unknown' stops after maxWaitMs, with Check again",
          a.prop("stalled") and not calls("chat.reply", n0) and a.find("checkAgain") is not None)
    check("chat: a reply that comes back at once is not polled in a hot loop",
          len(calls("chat.reply")) < 200, f"{len(calls('chat.reply'))} polls in all")
    a.tap("checkAgain", 500)
    check("chat: Check again polls again", len(calls("chat.reply", n0)) >= 1 and not a.prop("stalled"))
    a.ev("maxWaitMs = 30 * 60 * 1000")

    # Pictures: only the current reply's are kept.
    S["reply"] = {"ok": True, "data": {"state": "done", "text": "r2", "pictures": [{"id": "p2", "name": "two.png"}]}}
    a.until(lambda: "p2" in (a.prop("pictureData") or {}), 10000)
    pd = a.prop("pictureData") or {}
    check("chat: a new reply frees the previous reply's pictures", list(pd) == ["p2"], str(list(pd)))
    a.ev("freePictures.interval = 300")
    a.tap("viewerBack", 800)
    check("chat: leaving the viewer frees the pictures after a while", not a.prop("pictureData"))
    a.tap("showPictures", 800)
    check("chat: they are fetched again when looked at", "p2" in (a.prop("pictureData") or {}))
    a.tap("viewerBack", 100)

    # Close with a draft and a pending reply; reopen: both come back.
    S["reply"] = {"ok": True, "data": {"state": "working", "text": ""}}
    a.stroke((px + 100, py + 100), (px + 400, py + 150))
    a.ev("send()")
    a.until(lambda: a.prop("waiting"), 3000)
    a.stroke((px + 100, py + 300), (px + 400, py + 350))
    a.pump(1700)
    a.close()
    S["reply"] = {"ok": True, "data": {"state": "done", "text": "answer after reopening", "pictures": []}}
    b = App("chat", data, api)
    ink = b.r.findChild(object, "ink")
    check("chat: the pad's draft is back after reopening", ink.property("strokeCount") == 1)
    b.until(lambda: b.prop("replyText") == "answer after reopening", 6000)
    check("chat: reopened, it waits for the pending reply and shows it",
          b.prop("replyText") == "answer after reopening" and not b.stored("pending"), b.prop("status"))
    test_not_sent(b, data, api, px, py)


def test_not_sent(a, data, api, px, py):
    """A send that did not work: said in plain words, the ink kept, nothing typed twice."""
    ink = a.r.findChild(object, "ink")
    title = lambda: (a.prop("notice") or {}).get("title", "")
    n_ink = lambda: ink.property("strokeCount")
    typed = lambda rid: S["applied"].get("chat.send:" + rid, 0)
    write = lambda y=100: a.stroke((px + 100, py + y), (px + 400, py + y + 50))
    S["reply"] = {"ok": True, "data": {"state": "working", "text": ""}}
    a.ev("heldEveryMs = 300")
    a.pump(1200)            # finger taps work a second after the pen
    a.tap("clearButton")
    shot = os.environ.get("RV_SHOTS")
    def snap(name):
        a.pump(600)         # after InkLayer's clean refresh
        if shot:
            a.v.grabWindow().save(os.path.join(shot, name + ".png"))

    # No tab chosen, nothing written.
    a.ev('target = ""; targetName = ""')
    write()
    a.tap("sendButton")
    check("chat: Send without a tab says to choose one", "no tab is chosen" in title() and a.find("notice_tab") is not None, title())
    a.tap("notice_ok")
    a.ev('target = "@1"; targetName = "w"')

    # The tap shows at once, before the PC answers.
    S["tab"], S["delay"]["chat.send"] = "draft", 1.0
    n0 = len(S["log"])
    a.tap("sendButton", 60)
    check("chat: the tap on Send shows at once", a.find("noticeCard") is not None and title() == "Sending to w…" and a.prop("busy"), title())
    snap("sending")
    a.until(lambda: not a.prop("busy"), 4000)
    S["delay"].pop("chat.send")

    # Unsent text in the tab: said so, ink kept, nothing retried by itself.
    a.pump(1000)
    check("chat: a tab with unsent text says so, and the ink stays",
          title() == "Not sent: w already has unsent text in it" and n_ink() == 1 and len(calls("chat.send", n0)) == 1, title())
    head, card, box = a.find("noticeTitle"), a.find("noticeCard"), a.find("sendButton")
    check("chat: the card is big and does not cover the pad", head.property("font").pixelSize() >= 44
          and card.y() + card.height() < py and card.width() > 1400, f"bottom {card.y() + card.height()} pad {py}")
    snap("draft")
    rid = calls("chat.send", n0)[0]["rid"]

    # "Send it when free": waits, then sends once, without reading it again.
    a.tap("notice_wait", 1500)
    tries = calls("chat.send", n0)[1:]
    check("chat: it waits for the unsent text to go", title() == "Waiting: w has unsent text in it" and n_ink() == 1
          and len(tries) >= 2 and all(t["rid"] == rid and t["text"] == "please read this" and "strokes" not in t for t in tries), title())
    write(300)              # written while it waits
    S["tab"] = None
    a.until(lambda: not a.prop("held"), 4000)
    a.pump(1000)
    check("chat: once the tab is free it is sent, once, and only its ink goes",
          typed(rid) == 1 and n_ink() == 1 and not a.prop("notice") and a.prop("waiting") and not a.stored("held"), a.prop("status"))

    # A busy agent: waits by itself, with a Cancel that works.
    S["tab"] = "busy"
    n0 = len(S["log"])
    a.tap("sendButton", 1200)
    rid = calls("chat.send", n0)[0]["rid"]
    check("chat: a busy agent: shown as waiting, with Cancel", title() == "Waiting: w is busy"
          and a.find("notice_cancel") is not None and n_ink() == 1, title())
    snap("waiting")
    a.tap("notice_cancel", 600)
    n1 = len(S["log"])
    S["tab"] = None
    a.pump(1200)
    check("chat: Cancel: nothing is sent, the ink stays", not a.prop("held") and not calls("chat.send", n1) and typed(rid) == 0
          and n_ink() == 1 and not a.prop("notice"), a.prop("status"))

    # Clear takes the waiting message back too.
    a.tap("sendButton", 500)
    S["tab"] = "busy"
    write()
    a.pump(1200)
    a.tap("sendButton", 500)
    was = title()
    a.tap("clearButton", 600)
    check("chat: Clear while waiting: the message is not sent either", was == "Waiting: w is busy" and not a.prop("held")
          and n_ink() == 0 and not a.prop("notice"), was)
    write()
    a.pump(1200)

    # Cancel while a try is under way that gets through: say so.
    S["tab"] = "busy"
    a.tap("sendButton", 500)
    S["tab"], S["delay"]["chat.send"] = None, 1.0
    a.until(lambda: a.prop("heldTrying") and a.ev("Date.now() - heldTrying") < 300, 3000)
    a.pump(100)
    a.ev("cancelHeld()")
    a.until(lambda: not a.prop("held"), 5000)
    S["delay"].pop("chat.send")
    check("chat: Cancel too late says it was sent", a.prop("status").startswith("Too late to cancel") and n_ink() == 0, a.prop("status"))

    # The answer to a waiting message's try is lost: retried with its id, typed once.
    write()
    S["tab"] = "busy"
    n0 = len(S["log"])
    a.pump(1200)
    a.tap("sendButton", 500)
    rid = calls("chat.send", n0)[0]["rid"]
    S["tab"], S["mode"]["chat.send"] = None, "drop"
    a.until(lambda: title() == "Waiting: can't reach the PC", 3000)
    lost = title()
    S["mode"].pop("chat.send")
    a.until(lambda: not a.prop("held"), 5000)
    check("chat: a lost answer while waiting: tried again, typed once", lost and typed(rid) == 1 and n_ink() == 0, lost)

    # Unanswered for longer than the PC remembers the id: stop, never risk twice.
    write()
    S["tab"] = "busy"
    a.pump(1200)
    a.tap("sendButton", 500)
    S["mode"]["chat.send"] = "drop"
    a.ev("maxUnsureMs = 500")
    a.until(lambda: not a.prop("held"), 6000)
    S["mode"].pop("chat.send")
    n0 = len(S["log"])
    a.pump(1000)
    check("chat: unanswered too long: stops and says to look", title().startswith("Not confirmed: it may have been sent")
          and not calls("chat.send", n0) and n_ink() == 1, title())
    a.ev("maxUnsureMs = 25 * 60 * 1000; act('ok')")

    # The end of the reply before is not lost when the waiting message goes out first.
    S["tab"] = None
    S["reply"] = lambda b: {"ok": True, "data": {"state": "done", "text": "end of the first"} if b["wait"] == 0
                            else {"state": "working", "text": ""}}
    a.ev("ink.clear(); replyText = ''")
    for y in (100, 300):
        write(y)
        a.ev("send()")
        a.until(lambda: not a.prop("busy"), 3000)
    a.until(lambda: a.prop("replyText") == "end of the first", 3000)
    check("chat: the reply before is fetched to its end", a.prop("replyText") == "end of the first")
    S["reply"] = {"ok": True, "data": {"state": "working", "text": ""}}

    # An older bridge's error text is put in the same words.
    says = lambda e: a.ev("sendCode({ok: false, error: " + json.dumps(e) + "})")
    src = open(os.path.join(HERE, "..", "link", "internal", "tabs", "tabs.go")).read()
    import re
    errs = dict(re.findall(r'(Err\w+) = errors\.New\("([^"]+)"\)', src))
    got = {k: says(v) for k, v in errs.items()}
    check("chat: every refusal of tabs.go has plain words", got == {"ErrNotClaude": "gone", "ErrPrompt": "prompt", "ErrDraft": "draft",
          "ErrBusy": "busy", "ErrCommand": "command", "ErrChanged": "changed", "ErrNotReady": "notready"}, str(got))

    # Closed while a message waits; reopened: it still waits, then goes, once.
    write()
    S["tab"] = "busy"
    n0 = len(S["log"])
    a.pump(1200)
    a.tap("sendButton", 500)
    rid = calls("chat.send", n0)[0]["rid"]
    write(300)
    a.close()
    S["tab"] = "draft"
    a = App("chat", data, api)
    a.ev("heldEveryMs = 300")
    ink = a.r.findChild(object, "ink")
    a.until(lambda: title() == "Waiting: w has unsent text in it", 5000)
    check("chat: reopened, the message still waits, with its ink", bool(a.prop("held")) and n_ink() == 2, title())
    S["tab"] = None
    a.until(lambda: not a.prop("held"), 5000)
    check("chat: reopened, it is sent once, later ink stays", typed(rid) == 1 and n_ink() == 1, a.prop("status"))
    a.close()


# ---- lib/ink: finished strokes shown as pictures ---------------------------------------------
def test_ink(data, api):
    """The same writing, as segments and as pictures: same stored strokes, same
    look, and erasing, retracting and drawing go on working. Uses pen chat's pad."""
    from PySide6.QtCore import QCoreApplication, QEvent, QPointF
    from inkbench import writing
    a = App("chat", data, api)
    a.ev("penInput.streamActive = true")
    a.until(lambda: a.ev("!!penInput.stream"), 3000)
    a.ev("penInput.stream.status = 1")
    a.ev('penInput.stream.textMessageReceived("h 1 1404 1872\\nd 1")')
    pad = a.r.findChild(a.P.QQuickItem, "ink")

    def sample(x, y, flags):
        q = pad.mapToScene(QPointF(x, y))
        a.ev(f'penInput.stream.textMessageReceived("s {time.time() * 1000:.0f} {q.x():.2f} {q.y():.2f} 900 {flags}")')

    def write(strokes, lift=True):
        for st in strokes:
            for k, (x, y) in enumerate(st):
                sample(x, y, 11 if k == 0 else 3)
            if lift:
                sample(*st[-1], 2)
    ids = lambda: json.loads(a.ev("JSON.stringify(ink.strokeIds())"))
    strokes = lambda: a.ev("JSON.stringify(ink.strokes())")
    settle = lambda: a.until(lambda: not a.ev("ink._waiting") and not a.ev("!!ink._baking"), 8000)

    def pump(ms):           # processEvents alone never deletes destroyed items
        a.pump(ms)
        QCoreApplication.sendPostedEvents(None, QEvent.DeferredDelete)
        a.pump(50)

    def shot():
        pump(150)
        im = a.v.grabWindow().convertToFormat(P_GRAY)
        o, c = pad.mapToScene(QPointF(0, 0)), pad.mapToScene(QPointF(pad.width(), pad.height()))
        rows = [bytes(im.constScanLine(y))[int(o.x()):int(c.x())] for y in range(int(o.y()), min(int(c.y()), im.height()))]
        return rows

    def differ(p, q):
        """Ink in one picture with no ink within a pixel of it in the other, and
        clear differences at the edges (the antialiasing is not identical)."""
        lost = edge = 0
        for a_, b_ in ((p, q), (q, p)):
            for y in range(1, len(a_) - 1):
                if a_[y] == b_[y]:
                    continue
                for x in range(1, len(a_[y]) - 1):
                    if a_[y][x] < 80 and b_[y][x] > 110:
                        edge += b_[y][x] - a_[y][x] > 110
                        lost += min(min(b_[k][x - 1:x + 2]) for k in (y - 1, y, y + 1)) > 110
        return lost, edge, sum(v < 128 for r in p for v in r)

    from PySide6.QtGui import QImage
    P_GRAY = QImage.Format_Grayscale8
    words = writing(420) + [[(300.0, 600.0)], [(320.0, 600.0), (360.0, 640.0)], [(400 + 9 * k, 560 + (k % 2) * 60) for k in range(30)]]
    for scale in (1.0, 1404 / 1620):        # the preview's size, and the tablet's (AppLoad scales the app)
        a.r.setTransformOrigin(a.P.QQuickItem.TopLeft)
        a.r.setScale(scale)
        a.ev("ink.clear(true)")
        a.ev("ink.bake = false")
        write(words)
        segs, before, n0 = shot(), strokes(), a.ev("ink.items")
        a.ev("ink.bake = true; ink._bakeNext()")
        settle()
        pics, n1 = shot(), a.ev("ink.items")
        lost, edge, px = differ(segs, pics)
        tag = f"ink (scale {scale:.3f}): "
        check(tag + "pictures replace the segments", n1 < 20 and n0 > 400, f"{n0} items, then {n1}")
        check(tag + "the stored strokes are the same", strokes() == before and len(json.loads(before)) == len(words))
        check(tag + "they look the same", px > 5000 and lost == 0 and edge < px * 0.015,
              f"{px} ink pixels, {lost} moved more than a pixel, {edge} edge pixels differ")
    a.r.setScale(1.0)

    # Taking strokes away, or part of one, after they became pictures.
    n = len(words)
    a.ev("ink.removeStrokes([ink.strokeIds()[0]], true)")
    check("ink: one pictured stroke removed, the rest stay", len(ids()) == n - 1 and a.ev("ink.strokeCount") == n - 1)
    a.ev("ink.clear(true)")
    check("ink: clear leaves nothing behind", min(min(r[10:-10]) for r in shot()[10:-10]) > 190 and
          a.ev("ink.items") == 0 and a.ev("ink._pixels") == 0, f"{a.ev('ink.items')} items, {a.ev('ink._pixels')} px")
    write([words[-1]])
    settle()
    got = a.ev("(() => { const p = ink._donePts[0], ids = {}; for (let i = 10; i < 15; i++) ids[p[i].tag] = true; return ink.retract(ids, 60000); })()")
    check("ink: retract works on a pictured stroke", got == 5 and len(json.loads(strokes())[0]) == 50 and a.ev("ink.items") == 25,
          f"removed {got}, {a.ev('ink.items')} items")
    settle()
    check("ink: ...and it becomes a picture again", a.ev("ink.items") == 1)

    # Never while the pen is down; erased while its picture is being drawn.
    a.ev("ink.clear(true)")
    a.ev("ink.bake = false")
    write([words[0]])
    write([words[1]], lift=False)
    a.ev("ink.bake = true; ink._bakeNext()")
    a.pump(900)
    check("ink: nothing is swapped while the pen is down", a.ev("ink.items") == 120, f"{a.ev('ink.items')} items")
    sample(*words[1][-1], 2)
    a.ev("ink._bakeNext()")
    under_way = a.ev("!!ink._baking")
    # The pen lands while the picture is being drawn: it waits for the lift.
    sample(300, 300, 11)
    a.until(lambda: a.ev("!ink._baking || ink._baking.pic.ready"), 3000)
    a.pump(900)
    for k in range(1, 20):
        sample(300 + 5 * k, 300, 3)
    held = a.ev("ink.items"), a.ev("!!ink._baking && ink._baking.pic.ready"), a.ev("!!ink._baking && ink._baking.pic.visible")
    sample(395, 300, 2)
    settle()
    check("ink: the pen lands while a picture is drawn: swapped only after the lift",
          under_way and held == (140, True, False) and a.ev("ink.items") == 3 and len(json.loads(strokes())) == 3,
          f"{held} while down, {a.ev('ink.items')} items after")
    a.ev("ink.clear(true)")
    a.ev("ink.bake = false")
    write([words[0]])
    a.ev("ink.bake = true; ink._bakeNext()")
    under_way = a.ev("!!ink._baking")
    a.ev("ink.clear(true)")
    pump(700)
    check("ink: cleared while its picture is drawn: nothing comes back", under_way and a.ev("ink.items") == 0 and len(kids(pad)) == 0, f"{len(kids(pad))} items left")

    # Too big a stroke, or a picture that cannot be drawn: the segments stay.
    a.ev("ink.bakeMaxPixels = 100")
    write([words[0]])
    settle()
    check("ink: a stroke over the size limit stays segments", a.ev("ink.items") == 60, f"{a.ev('ink.items')} items")
    a.ev("ink.clear(true); ink.bakeMaxPixels = 1.5e6")
    write([words[0]])
    a.ev("ink._bakeNext(); ink._baking.pic.source = 'data:image/svg+xml,broken'")
    a.until(lambda: not a.ev("!!ink._baking"), 3000)
    pump(300)
    check("ink: a picture that fails leaves the segments", a.ev("ink.items") == 60 and len(kids(pad)) == 60, f"{a.ev('ink.items')} items")
    a.P.problems[:] = [w for w in a.P.problems if "broken" not in w and "Error decoding" not in w]


def kids(pad):
    return [c for c in pad.childItems()[0].childItems()]


# ---- maze -----------------------------------------------------------------------------------
def test_maze(data, api):
    os.makedirs(data + "/remarkabit", exist_ok=True)
    good = json.dumps({"v": 1, "mazes": {"easy-1": {"lv": 0, "n": 1, "plays": 2, "times": [], "best": 8000, "sig": None}}})
    bad = '{\\"v\\":1,\\"mazes\\":{\\"easy-1\\":{\\"lv\\":0,\\"n\\":1,\\"plays\\":1,\\"times\\":[],\\"best\\":9000,\\"sig\\":nu'
    open(data + "/remarkabit/maze-records.ini", "w").write(
        '[maze]\nrecords="' + bad + '"\nrecords.good="' + good.replace('"', '\\"') + '"\n')
    a = App("maze", data, api)
    m = a.prop("mazes")
    check("maze: unreadable records: the last good ones are loaded", m and m.get("easy-1", {}).get("plays") == 2, str(m))
    a.r.metaObject().invokeMethod(a.r, "saveRecords")
    a.pump(100)
    text = open(data + "/remarkabit/maze-records.ini").read()
    check("maze: the unreadable value is kept as records.bad.<time>", "records.bad." in text and "9000" in text, text[:300])
    # Unreadable and no good copy: still kept, nothing silently lost.
    open(data + "/remarkabit/maze-records.ini", "w").write('[maze]\nrecords="{\\"v\\":1,\\"maz"\n')
    a.close()
    b = App("maze", data, api)
    b.r.metaObject().invokeMethod(b.r, "saveRecords")
    b.pump(100)
    text = open(data + "/remarkabit/maze-records.ini").read()
    check("maze: with no good copy the bad value is still kept", "records.bad." in text and "maz" in text)


# ---- Review ----------------------------------------------------------------------------------
def review_sheet():
    long = " ".join(f"Step {k}: the pump runs dry when the tank is low, so check the float first." for k in range(1, 60))
    texts = ["HIGH, reproduced: the robot waters the cat. Fix: check is_cat() first.",
             "MEDIUM: <b>a tag</b> <img src=x> in a plant's name breaks the page.",
             "LOW: the timer drifts 3 s a day.", long, "The manual names a button that is gone.",
             "Add a test for the rain sensor.", "The log grows without limit.", "Rename the hose module."]
    return {"id": "00000000000000aa", "name": "garden.md", "sha256": "0" * 64, "title": "Review of the garden robot",
            "intro": "Do not merge yet: two things block it.", "rest": "Nothing else was checked.", "sent": {},
            "findings": [{"index": i + 1, "item": str(i + 1), "section": "Later" if i > 5 else "", "title": t[:60], "text": t}
                         for i, t in enumerate(texts)]}


def live_stream(a):
    """The review app's pen on the real PenStream.qml (stand-in QtWebSockets),
    connected to a new agent with the digitizer open; the test plays the agent."""
    from PySide6.QtQml import QQmlExpression, qmlContext
    it = a.find("marginPen")
    def ev(js):
        ex = QQmlExpression(qmlContext(it), it, js)
        v, _ = ex.evaluate()
        if ex.hasError():
            raise RuntimeError(f"{js}: {ex.error().toString()}")
        return v
    if ev("streamActive && !!stream && stream.live"):
        return
    ev("streamActive = true")
    a.until(lambda: ev("!!stream"), 3000)
    ev("stream.status = 1")
    ev("stream.textMessageReceived(" + json.dumps("h 1 1404 1872\nd 1") + ")")
    a.pump(20)
    if not ev("stream.live"):
        raise RuntimeError("review: the pen stream did not go live")


def test_review(data, api):
    from PySide6.QtCore import QEvent
    import math
    sheet = review_sheet()
    S["sheets"] = {sheet["id"]: sheet}
    S["reviews"] = [{"id": sheet["id"], "name": "garden.md", "title": sheet["title"], "findings": 8, "time": 1766600000000, "decided": False}]
    # The fake PC tells marks apart by the number of strokes and their size.
    S["read"] = lambda b: {"ok": True, "data": {1: {"mark": "tick", "note": "", "by": "shape"},
                                                2: {"mark": "cross", "note": "", "by": "shape"},
                                                3: {"mark": "none", "note": "after the release", "by": "model"},
                                                4: {"mark": "tick", "note": "but test it", "by": "model"},
                                                5: {"mark": "none", "note": "", "by": "model"}}[len(b["strokes"])]}
    a = App("review", data, api)
    a.tap("main")       # Look again: the app started before it knew the fake API
    a.until(lambda: a.find("review0") is not None, 3000)
    a.tap("review0", 500)
    check("review: a tap opens the sheet", a.prop("view") == "sheet" and a.prop("pages"), a.prop("status"))
    pages = a.prop("pages")
    blocks = [(n, b) for n, p in enumerate(pages) for b in p["blocks"]]
    parts = [b for _, b in blocks if b["index"] == 4]
    H = a.find("ink").height()
    check("review: every finding is on the sheet, whole, in order",
          [b["index"] for _, b in blocks if b["index"] and not b["part"]] == list(range(1, 9))
          and all(sum(b["lines"] for _, b in blocks if b["index"] == i) ==
                  a.ev(f"countLines(sheet.findings[{i - 1}].text, false)") for i in range(1, 9))
          and all(b["y"] + b["h"] <= H + 0.5 for _, b in blocks), f"{len(pages)} pages")
    check("review: a finding longer than a page goes on on the next", len(parts) >= 2, f"{len(parts)} parts")
    check("review: the intro and the rest have no margin", pages[0]["blocks"][0]["index"] == 0
          and pages[0]["penTop"] == pages[0]["blocks"][0]["h"] and pages[-1]["penTop"] == -1)

    def where(i, part=0):
        for n, b in blocks:
            if b["index"] == i and b["part"] == part:
                return n, b

    t = [0]
    PALM = (1500, 1700)

    def pen(pts, palm=True):
        """One stroke from the digitizer, with a palm down, moving, lifting and landing."""
        o = a.find("ink").mapToScene(a.P.QPointF(0, 0))
        pts = [(x + o.x(), y + o.y()) for x, y in pts]
        full = [pts[0]]
        for (x0, y0), (x1, y1) in zip(pts, pts[1:]):
            n = max(1, int(math.hypot(x1 - x0, y1 - y0) / 4))
            full += [(x0 + (x1 - x0) * k / n, y0 + (y1 - y0) * k / n) for k in range(1, n + 1)]
        q = o.x() + PALM[0] - 1050, o.y() + PALM[1]
        touch = lambda k, what: P_(f"_contact({{pointId: {k}, x: 400, y: 900, area: {{width: 95, height: 90}}}}, '{what}')")
        for k, (x, y) in enumerate(full):
            t[0] += 1
            P_(f"_streamSample({t[0]}, {x}, {y}, 900, {11 if k == 0 else 3})")
            if palm and k % 12 == 2:
                touch(k, "down")
                a.P.mouse(a.v, QEvent.MouseButtonPress, *q)
                a.P.mouse(a.v, QEvent.MouseMove, q[0] - 200, q[1] - 300)
            if palm and k % 12 == 8:
                a.P.mouse(a.v, QEvent.MouseButtonRelease, q[0] - 200, q[1] - 300)
                touch(k - 6, "up")
        P_(f"_streamSample({t[0] + 1}, {full[-1][0]}, {full[-1][1]}, 0, 2)")
        a.pump(10)
        return len(full)

    def P_(js):
        from PySide6.QtQml import QQmlExpression, qmlContext
        it = a.find("marginPen")
        ex = QQmlExpression(qmlContext(it), it, js)
        v, _ = ex.evaluate()
        if ex.hasError():
            raise RuntimeError(f"{js}: {ex.error().toString()}")
        return v

    def go(i, part=0):
        a.ev(f"turnTo({where(i, part)[0]})")
        a.pump(80)
        live_stream(a)
        return where(i, part)[1]["y"]

    tick = lambda y, x=120: [(x, y + 90), (x + 30, y + 130), (x + 110, y + 40)]
    word = lambda y, n, x=60: [[(x + 80 * k, y + 60), (x + 80 * k + 30, y + 120), (x + 80 * k + 60, y + 60)] for k in range(n)]

    # Marks beside findings 1, 2, 3 and 5, with the palm down the whole time.
    y = go(1)
    n = pen(tick(y))
    check("review: with a palm down every pen sample is ink, and only the pen's",
          a.find("ink").property("strokeCount") == 1 and P_("moves") == n - 1, f"{P_('moves')} of {n - 1}")
    y = go(2)
    pen([(100, y + 60), (180, y + 140)])
    pen([(180, y + 60), (100, y + 140)])
    y = go(3)
    for st in word(y, 3):
        pen(st)
    y = go(5)
    for st in [tick(y, 60)] + word(y, 3, 200):
        pen(st)
    a.pump(1500)
    own = lambda: {int(k): sum(len(p) for p in v) for k, v in a.prop("inks").items()}
    check("review: each mark belongs to the finding beside it", own() == {1: 1, 2: 2, 3: 3, 5: 4}, str(own()))
    # The second part of a long finding is that finding's; ink low on a page is the last finding's.
    y = go(4, 1)
    pen(tick(y))
    lastn, lastb = max(((n, b) for n, b in blocks if b["index"] == 8), key=lambda q: q[0])
    go(8)
    for st in word(H - 200, 3):
        pen(st)
    # Half of a line in 6, half in 7 (same page) must not count for either silently.
    n6, b6 = where(6)
    n7, b7 = where(7)
    check("review: findings 6 and 7 share a page (for the next check)", n6 == n7, f"pages {n6}, {n7}")
    if n6 == n7:
        go(6)
        pen([(200, b7["y"] - 60), (260, b7["y"] + 60)])
    a.pump(1500)
    check("review: a mark on a finding's second page is that finding's", own().get(4) == 1, str(own()))
    check("review: ink in the space under the last finding is that finding's", own().get(8) == 3, str(own()))
    def inks_now():               # parts without strokes are no ink
        return json.dumps({k: [p for p in v if p] for k, v in a.prop("inks").items()}, sort_keys=True)
    before = inks_now()
    for k in list(range(len(pages))) + [0]:
        a.ev(f"turnTo({k})")
        a.pump(30)
    check("review: turning pages does not change the ink", inks_now() == before and before != "{}", before[:80])

    # What was understood; nothing is sent by looking.
    S["delay"]["review.read"] = 0.3
    n0 = len(S["log"])
    a.tap("main", 100)
    check("review: Send waits while marks are read", a.prop("view") == "check" and a.prop("pending") > 0 and not a.ev("send()"))
    a.until(lambda: a.prop("pending") == 0, 8000)
    S["delay"].pop("review.read")
    got = lambda: {r["index"]: (r["decision"], r["note"]) for r in a.prop("rows")}
    straddle = 6 if 6 in own() else 7 if 7 in own() else 0
    want = {1: ("do", ""), 2: ("drop", ""), 3: ("note", "after the release"), 4: ("do", ""), 5: ("do", "but test it"),
            6: ("none", ""), 7: ("none", ""), 8: ("note", "after the release")}
    if straddle:
        want[6] = want[7] = ("unclear", "")     # whose it is, nobody knows
    check("review: the marks are understood", got() == want, str(got()))
    check("review: a line between two findings is unclear for both, not guessed", straddle in (6, 7))
    check("review: looking sends nothing, and reads each mark once",
          not calls("review.send") and len(calls("review.read", n0)) == len(own()), f"{len(calls('review.read', n0))} reads")
    a.v.grabWindow().save(os.path.join(HERE, "..", "build", "review-check.png"))

    # Correct by a tap; and by rewriting.
    a.tap("ask2")
    check("review: a tap corrects a decision", got()[2] == ("ask", "") and a.prop("rows")[1]["by"] == "person")
    a.tap("goto3", 200)
    check("review: a tap on a finding goes back to it", a.prop("view") == "sheet" and a.prop("page") == where(3)[0])
    a.tap("wipe3", 200)
    check("review: Wipe clears that finding's ink only", own() == {k: v for k, v in
          {1: 1, 2: 2, 4: 1, 5: 4, 8: 3, straddle: 1}.items() if k}, str(own()))
    # Removed ink is deleted by the event loop; pump() (processEvents) never gets to that.
    from PySide6.QtCore import QCoreApplication
    QCoreApplication.sendPostedEvents(None, QEvent.DeferredDelete)
    a.pump(50)
    canvas = [c for c in a.find("ink").childItems() if c.childItems()][0]
    b1 = where(3)[1]["y"], where(3)[1]["y"] + where(3)[1]["h"]
    left = [c for c in canvas.childItems() if b1[0] < c.y() < b1[1]]
    foreign = [i for i in own() if where(i)[0] != a.prop("page")]
    drawn = len(canvas.childItems())
    inked = a.ev("(function() { let n = 0; for (const st of ink.strokes()) n += st.length / 2; return n; })()")
    check("review: only this page's ink is on the page, and none where it was wiped", foreign and not left and drawn == inked,
          f"{drawn} pieces drawn, {inked} points, {len(left)} left beside 3")
    a.v.grabWindow().save(os.path.join(HERE, "..", "build", "review-sheet.png"))
    y = go(3)
    for st in word(y, 2):
        pen(st)
    n0 = len(S["log"])
    a.tap("main", 300)
    a.until(lambda: a.prop("pending") == 0, 4000)
    check("review: a rewritten mark is read again, the others and the correction stay",
          got()[3] == ("drop", "") and got()[2] == ("ask", "") and len(calls("review.read", n0)) == 1, str(got()))

    # Close and open the app without a link: all of it is still there.
    a.close()
    a = App("review", data, "http://127.0.0.1:9/")
    check("review: reopened without a link, the sheet and its marks are back",
          a.prop("view") == "sheet" and own() == {k: v for k, v in {1: 1, 2: 2, 3: 2, 4: 1, 5: 4, 8: 3, straddle: 1}.items() if k})
    a.tap("main", 500)
    check("review: and what was read and corrected", got()[2] == ("ask", "") and got()[5] == ("do", "but test it"), str(got()))
    a.ev("send()")
    a.until(lambda: not a.prop("sending"), 3000)
    check("review: a failed send says so and keeps the marks", a.prop("status").startswith("Not confirmed") and len(own()) >= 6)

    # A lost answer: the retry has the same rid, and is applied once.
    a.ev("api = " + json.dumps(api))
    S["mode"]["review.send"] = "drop"
    a.tap("main", 400)
    a.until(lambda: not a.prop("sending"), 3000)
    S["mode"].pop("review.send")
    final = got()
    a.tap("main", 400)
    a.until(lambda: not a.prop("sending"), 3000)
    sends = calls("review.send")
    check("review: Send again after a lost answer is not a second send", len(sends) == 2 and sends[0]["rid"] == sends[1]["rid"]
          and S["applied"]["review.send:" + sends[0]["rid"]] == 1)
    check("review: every finding is sent once, as it was shown",
          {d["index"]: (d["decision"], d["note"]) for d in sends[1]["decisions"]} == final and len(sends[1]["decisions"]) == 8)
    check("review: sent, the list is back and nothing is left unsent", a.prop("view") == "list" and not a.prop("drafts")
          and a.prop("status").startswith("Sent: "), a.prop("status"))

    # Reopened after sending: the earlier decisions show, and stay unless changed.
    sheet["sent"] = {str(d["index"]): d for d in sends[1]["decisions"]}
    a.until(lambda: a.find("review0") is not None, 3000)
    a.tap("review0", 500)
    go(6)
    pen(tick(where(6)[1]["y"]))
    a.tap("main", 300)
    a.until(lambda: a.prop("pending") == 0, 4000)
    check("review: a later mark changes only its finding", got() == {**final, 6: ("do", "")}, str(got()))
    # A mark made while the decisions are being sent is kept.
    S["delay"]["review.send"] = 1.0
    a.tap("main", 100)
    a.tap("back", 100)
    go(7)
    pen(tick(where(7)[1]["y"]))
    a.until(lambda: not a.prop("sending"), 4000)
    S["delay"].pop("review.send")
    check("review: a mark made during a send stays", own() == {7: 1} and a.prop("view") == "sheet", str(own()))
    # An unread mark is unclear, with the reason, and can be decided by a tap.
    S["mode"]["review.read"] = "refuse"
    a.tap("main", 500)
    a.until(lambda: a.prop("pending") == 0, 4000)
    check("review: a mark that could not be read is unclear", got()[7][0] == "unclear", str(got()[7]))
    S["mode"].pop("review.read")
    a.ev("checkPage = checkPages.findIndex(p => p.some(u => u.index === 7))")
    a.pump(100)
    a.tap("do7")
    check("review: and a tap decides it", got()[7] == ("do", ""))
    check("review: only review calls are ever made", {n for n, _ in S["log"]} <= {"review.list", "review.get", "review.read", "review.send"})
    a.close()


def test_review_more(data, api):
    """The second review's cases: closing text over a page, a note running into
    the next finding, decisions kept after a restart, a send finished from the list."""
    from PySide6.QtCore import QEvent
    rest = " ".join(f"Closing remark {k}: nothing else was checked in this part of the code." for k in range(1, 80))
    sh = {"id": "00000000000000bb", "name": "short.md", "sha256": "1" * 64, "title": "Short review",
          "intro": "Two things.", "rest": rest, "sent": {},
          "findings": [{"index": i + 1, "item": str(i + 1), "section": "", "title": t, "text": t}
                       for i, t in enumerate(["Alpha.", "Beta.", "Gamma.", "Delta.", "Epsilon."])]}
    S["sheets"][sh["id"]] = sh
    S["reviews"].append({"id": sh["id"], "name": "short.md", "title": sh["title"], "findings": 5, "time": 1766600000001, "decided": False})
    S["read"] = lambda b: {"ok": True, "data": {"mark": "tick", "note": "", "by": "shape"} if len(b["strokes"]) == 1
                           else {"mark": "none", "note": "a note", "by": "model"}}
    a = App("review", data, api)
    a.ev("toList()")
    a.ev(f"open('{sh['id']}')")
    a.until(lambda: a.prop("view") == "sheet" and a.prop("sheet")["id"] == sh["id"], 3000)
    pages = a.prop("pages")

    # Closing text longer than a page: its own text on every page it is on.
    rest_pages = [n for n, p in enumerate(pages) if any(b["kind"] == "rest" for b in p["blocks"])]
    wrong = []
    for n in rest_pages:
        a.ev(f"turnTo({n})")
        a.pump(50)
        for b in pages[n]["blocks"]:
            if b["kind"] == "rest" and a.find(f"body-rest-{b['part']}").property("text") != rest:
                wrong.append(n)
    a.ev("turnTo(0)")
    a.pump(50)
    check("review: closing text over a page shows on all its pages, never the intro",
          len(rest_pages) >= 2 and not wrong, f"rest on pages {rest_pages}, wrong on {wrong}")

    def where(i):
        for n, p in enumerate(pages):
            for b in p["blocks"]:
                if b["index"] == i and b["part"] == 0:
                    return n, b
    t = [0]
    def pen(pts):
        o = a.find("ink").mapToScene(a.P.QPointF(0, 0))
        m = a.find("marginPen")
        for k, (x, y) in enumerate(pts):
            t[0] += 1
            from PySide6.QtQml import QQmlExpression, qmlContext
            live_stream(a)
            ex = QQmlExpression(qmlContext(m), m, f"_streamSample({t[0]}, {x + o.x()}, {y + o.y()}, 900, {11 if k == 0 else 3})")
            ex.evaluate()
        ex = QQmlExpression(qmlContext(m), m, f"_streamSample({t[0] + 1}, {pts[-1][0] + o.x()}, {pts[-1][1] + o.y()}, 0, 2)")
        ex.evaluate()
        a.pump(10)
    line = lambda x0, y: [(x0 + 4 * k, y + (k % 6) * 3) for k in range(60)]
    tick = lambda y, x=120: [(x, y + 90), (x + 15, y + 110), (x + 30, y + 130), (x + 70, y + 85), (x + 110, y + 40)]
    got = lambda: {r["index"]: r["decision"] for r in a.prop("rows")}

    # A three-line note beside finding 1 whose last line is beside finding 2.
    n1, b1 = where(1)
    n2, b2 = where(2)
    check("review: findings 1 and 2 share a page (for the next check)", n1 == n2)
    a.ev(f"turnTo({n1})")
    a.pump(50)
    for y in (b1["y"] + b1["h"] - 150, b1["y"] + b1["h"] - 80, b2["y"] + 15):
        pen(line(60, y))
    a.pump(1500)
    a.tap("main", 300)
    a.until(lambda: a.prop("pending") == 0, 4000)
    check("review: a note that runs on into the next finding is unclear for both",
          got().get(1) == "unclear" and got().get(2) == "unclear", str(got()))
    a.tap("back", 100)
    a.ev("wipe(1); wipe(2)")

    # A tick high beside finding 1 and a word of its note 47/53 on the line to 2:
    # 1 is not 'do' without its note. A tap settles it; a later stroke on the line unsettles it.
    a.ev(f"turnTo({n1})")
    a.pump(50)
    low = b2["y"]
    onto = lambda x: [(x + 2 * k, low - 47 + 100 * (k % 26) / 25) for k in range(26)]
    pen([(x, y - 30) for x, y in tick(b1["y"])])
    a.pump(1500)
    a.tap("main", 300)
    a.until(lambda: a.prop("pending") == 0, 4000)
    check("review: a tick high beside a finding, nothing on the line, is 'do'", got().get(1) == "do" and got().get(2) == "none", str(got()))
    a.tap("back", 100)
    pen(onto(300))
    a.pump(1500)
    a.tap("main", 300)
    owned = {int(k): sum(len(p) for p in v) for k, v in a.prop("inks").items()}
    a.until(lambda: a.prop("pending") == 0, 4000)
    check("review: a word on the line makes both findings unclear, the one with a clear tick too",
          owned == {1: 1, 2: 1} and got().get(1) == "unclear" and got().get(2) == "unclear" and got().get(3) == "none", f"{owned} {got()}")
    a.tap("do1")
    a.tap("none2")
    check("review: a tap settles each", got().get(1) == "do" and got().get(2) == "none", str(got()))
    a.tap("back", 100)
    pen(onto(400))
    a.pump(1500)
    a.tap("main", 300)
    a.until(lambda: a.prop("pending") == 0, 4000)
    check("review: another word on the line after that: unclear again", got().get(1) == "unclear" and got().get(2) == "unclear", str(got()))
    a.tap("back", 100)
    a.ev("wipe(1); wipe(2)")

    # Marks, a send, a mark made during it; then the app restarts: the decisions sent still show.
    n3, b3 = where(3)
    a.ev(f"turnTo({n3})")
    a.pump(50)
    pen(tick(b3["y"]))
    a.pump(1500)
    S["delay"]["review.send"] = 1.0
    a.tap("main", 300)
    a.until(lambda: a.prop("pending") == 0, 4000)
    a.ev("send()")
    a.pump(100)
    a.ev("view = 'sheet'")
    n4, b4 = where(4)
    a.ev(f"turnTo({n4})")
    a.pump(50)
    pen(tick(b4["y"]))
    a.until(lambda: not a.prop("sending"), 4000)
    S["delay"].pop("review.send")
    a.pump(1500)
    a.close()
    a = App("review", data, api)
    a.until(lambda: a.prop("view") == "sheet", 3000)
    a.tap("main", 300)
    a.until(lambda: a.prop("pending") == 0, 4000)
    check("review: after a send with a mark made meanwhile and a restart, the decisions sent still show",
          got().get(3) == "do" and got().get(4) == "do", str(got()))

    # A send finished while the list is showing: nothing is left 'not sent'.
    S["delay"]["review.send"] = 1.0
    a.ev("send()")
    a.pump(100)
    a.ev("toList()")
    a.until(lambda: not a.prop("sending"), 4000)
    S["delay"].pop("review.send")
    a.pump(200)
    subs = [r["sub"] for r in a.prop("listRows") if r["id"] == sh["id"]]
    check("review: a send finished from the list leaves nothing marked 'not sent'",
          not [d for d in a.prop("drafts") if d["id"] == sh["id"]] and subs and "not sent" not in subs[0], str(subs))

    # Two reviews with one title, and long names: the file name tells them apart everywhere.
    names = ["remarkabit-1224215353-second-review-of-the-review-shee.md", "remarkabit-1224199999-first-review-of-the-review-sheet.md"]
    twins = [{**sh, "id": f"00000000000000c{k}", "name": n, "sent": {}} for k, n in enumerate(names)]
    for w in twins:
        S["sheets"][w["id"]] = w
    S["reviews"] = [{"id": w["id"], "name": w["name"], "title": w["title"], "findings": 5, "time": 1766600000002, "decided": False} for w in twins]
    a.ev("drafts = []")         # the first sheet's marks: not in this list
    a.tap("main", 100)
    a.until(lambda: [r["id"] for r in a.prop("listRows")] == [w["id"] for w in twins], 3000)
    a.pump(100)
    shown = [a.find(f"reviewName{k}") for k in range(2)]
    check("review: the list shows each review's file name, whole", [s.property("text") for s in shown] == names
          and not any(s.property("truncated") for s in shown), str([s.property("text") for s in shown]))
    a.v.grabWindow().save(os.path.join(HERE, "..", "build", "review-list.png"))
    a.tap("review1", 500)
    head = a.find("fileName")
    on_sheet = head.property("text"), head.property("visible"), head.property("truncated")
    a.pump(100)
    pen(tick(b3["y"]))
    a.pump(1500)
    a.v.grabWindow().save(os.path.join(HERE, "..", "build", "review-name.png"))
    a.tap("main", 300)
    a.until(lambda: a.prop("pending") == 0, 4000)
    check("review: the file name is on the sheet and before Send",
          on_sheet == (names[1], True, False) and head.property("text") == names[1] and head.property("visible"), str(on_sheet))
    a.v.grabWindow().save(os.path.join(HERE, "..", "build", "review-name-check.png"))
    # The PC kept it apart from newer decisions: the tablet says so.
    S["older"] = True
    a.ev("send()")
    a.until(lambda: not a.prop("sending"), 4000)
    S.pop("older")
    check("review: decisions on an earlier version: the tablet says they are kept apart",
          a.prop("view") == "list" and "kept apart" in a.prop("status"), a.prop("status"))
    a.close()


def run_one(name):
    data = tempfile.mkdtemp(prefix=f"rvapps-{name}-")
    os.environ["XDG_DATA_HOME"] = os.environ["XDG_CONFIG_HOME"] = data
    os.environ.setdefault("QT_QPA_PLATFORM", "offscreen")
    os.environ.setdefault("QT_QUICK_BACKEND", "software")
    api = serve()
    {"diagram": test_diagram, "pictures": test_pictures, "pen": test_pen, "chat": test_chat, "ink": test_ink,
     "review": lambda d, a: (test_review(d, a), test_review_more(d, a)), "maze": test_maze}[name](data, api)
    import preview as P
    warns = [w for w in P.problems]
    check(f"{name}: no QML warnings", not warns, "; ".join(warns[:3]))
    sys.stdout.flush()
    os._exit(1 if failed else 0)


if __name__ == "__main__":
    which = sys.argv[1] if len(sys.argv) > 1 else "all"
    if which != "all":
        run_one(which)
    # One after another: side by side, a loaded machine makes timing checks flaky.
    bad = 0
    for n in ("diagram", "pictures", "pen", "chat", "review", "ink", "maze"):
        bad |= subprocess.run([sys.executable, "-I", os.path.abspath(__file__), n]).returncode
    sys.exit(1 if bad else 0)
