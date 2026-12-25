"""Soak test: pen chat and Diagram (headless, the desktop preview) against a
local bridge and link agent, for memory growth and polling cost.

    tools/py tools/soak.py [minutes]      (default 30)

What runs, all on this PC, with a throwaway HOME (the real diagram and keys
are never touched):
  - rmlink-bridge + rmlink-agent on ports 28895/28896, the agent's app API
    behind a counting proxy on 28897 (requests, bytes, per call);
  - pen chat, waiting on a reply that never comes (its long-poll loop), to a
    real Claude tab, read-only: nothing is typed anywhere;
  - Diagram, following the shared diagram while a fake agent rewrites the file
    every 3 s and fake tablet edits (add, move, delete, undo) arrive every 10 s;
    in the last fifth nothing changes, to measure the idle polling cost.
Every 30 s it samples each process's memory (RSS) and CPU time; at the end it
checks that Diagram shows what the file holds, and writes build/soak.json.
"""
import http.client
import http.server
import json
import os
import random
import shutil
import subprocess
import sys
import tempfile
import threading
import time

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
MINUTES = float(sys.argv[1]) if len(sys.argv) > 1 else 30
PORT_BRIDGE, PORT_AGENT, PORT_PROXY = 28895, 28896, 28897

counts, lock = {}, threading.Lock()


class Proxy(http.server.BaseHTTPRequestHandler):
    """Forwards the apps' calls to the agent's app API and counts them."""
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        t0 = time.time()
        c = http.client.HTTPConnection("127.0.0.1", PORT_AGENT, timeout=120)
        try:
            c.request("POST", self.path, body, {"Content-Type": "application/json"})
            r = c.getresponse()
            data, status = r.read(), r.status
        except OSError as e:
            data, status = json.dumps({"ok": False, "error": str(e)}).encode(), 502
        name = self.path.strip("/")
        with lock:
            k = counts.setdefault(name, {"n": 0, "up": 0, "down": 0, "secs": 0.0})
            k["n"] += 1; k["up"] += len(body); k["down"] += len(data); k["secs"] += time.time() - t0
        try:
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
        except OSError:
            pass                    # the app quit while its long poll was open

    def log_message(self, *a):
        pass


def api(name, body):
    c = http.client.HTTPConnection("127.0.0.1", PORT_AGENT, timeout=60)
    c.request("POST", "/" + name, json.dumps(body), {"Content-Type": "application/json"})
    return json.loads(c.getresponse().read())


def proc_stats(pid):
    try:
        rss = next(int(l.split()[1]) for l in open(f"/proc/{pid}/status") if l.startswith("VmRSS:"))
        f = open(f"/proc/{pid}/stat").read().rsplit(")", 1)[1].split()
        cpu = (int(f[11]) + int(f[12])) / os.sysconf("SC_CLK_TCK")
        return rss, cpu
    except (OSError, StopIteration):
        return None, None


def main():
    home = tempfile.mkdtemp(prefix="remarkabit-soak-")
    bin_ = os.path.join(home, "bin")
    env = dict(os.environ, HOME=home, CLAUDE_CONFIG_DIR=os.path.expanduser("~/.claude"))
    subprocess.run(["go", "build", "-o", bin_ + "/", "./cmd/rmlink-bridge", "./cmd/rmctl", "./cmd/rmlink-agent"],
                   cwd=os.path.join(REPO, "link"), check=True)
    subprocess.run([bin_ + "/rmctl", "keygen"], env=env, check=True, capture_output=True)
    procs = {}
    procs["bridge"] = subprocess.Popen([bin_ + "/rmlink-bridge", "-listen", f"127.0.0.1:{PORT_BRIDGE}"], env=env,
                                       stdout=open(home + "/bridge.log", "w"), stderr=subprocess.STDOUT)
    time.sleep(0.5)
    ag = os.path.join(home, "agent"); os.makedirs(ag); os.makedirs(home + "/apps")
    keys = os.path.join(home, ".config/remarkabit/keys")
    shutil.copy(os.path.join(keys, os.listdir(keys)[0]), ag + "/link.key")
    json.dump({"url": f"ws://127.0.0.1:{PORT_BRIDGE}/ws"}, open(ag + "/link.json", "w"))
    procs["agent"] = subprocess.Popen([bin_ + "/rmlink-agent", "-config", ag, "-apps", home + "/apps",
                                       "-app-api", f"127.0.0.1:{PORT_AGENT}"], env=env,
                                      stdout=open(home + "/agent.log", "w"), stderr=subprocess.STDOUT)
    for _ in range(50):
        try:
            if api("chat.tabs", {}).get("ok"):
                break
        except OSError:
            pass
        time.sleep(0.2)
    tabs = api("chat.tabs", {})["data"]["tabs"]
    if not tabs:
        sys.exit("no Claude tab to follow (read-only) for the pen chat loop")
    target = tabs[0]["target"]
    srv = http.server.ThreadingHTTPServer(("127.0.0.1", PORT_PROXY), Proxy)
    threading.Thread(target=srv.serve_forever, daemon=True).start()

    # A starting diagram: boxes, connectors, a stroke.
    api("diagram.edit", {"ops": [{"op": "add", "item": it} for it in [
        {"id": "a1", "by": "agent", "kind": "rect", "x": 200, "y": 300, "w": 360, "h": 160, "label": "Idea"},
        {"id": "a2", "by": "agent", "kind": "ellipse", "x": 900, "y": 250, "w": 340, "h": 180, "label": "Plan"},
        {"id": "a3", "by": "agent", "kind": "line", "from": "a1", "to": "a2"},
        {"id": "u1", "by": "user", "kind": "stroke", "pts": [100, 1000, 200, 950, 300, 1010, 400, 960]}]]})

    ms = int(MINUTES * 60 * 1000)
    py = os.path.join(REPO, "tools", "py")
    proxy = f"http://127.0.0.1:{PORT_PROXY}/"
    chat_out, diag_out = open(home + "/chat.out", "w"), open(home + "/diagram.out", "w")
    procs["chat app"] = subprocess.Popen(
        [py, "-I", "tools/preview.py", "apps/chat", home + "/chat.png", "--set", "api=" + proxy,
         "--eval", "loadTabs()",
         "--eval", f'target = "{target}"; targetName = "soak"; waiting = true; maxWaitMs = 1e9; '
                   f'poll(++gen, "{target}", "remarkabit soak: a prompt never sent", Date.now(), "")',
         "--wait", str(ms)], cwd=REPO, stdout=chat_out, stderr=subprocess.STDOUT)
    procs["diagram app"] = subprocess.Popen(
        [py, "-I", "tools/preview.py", "apps/diagram", home + "/diagram.png", "--set", "api=" + proxy,
         "--eval", "watch()", "--wait", str(ms)], cwd=REPO, stdout=diag_out, stderr=subprocess.STDOUT)

    dfile = os.path.join(home, ".cache/remarkabit/diagrams/current.json")
    stop = threading.Event()

    def fake_agent():               # rewrites the file directly, as an agent may
        k = 0
        while not stop.wait(3):
            k += 1
            try:
                d = json.load(open(dfile))
            except (OSError, ValueError):
                continue
            for it in d["items"]:
                if it["id"] == "a1":
                    it["x"] = 200 + (k % 10) * 20
            d["items"] = [i for i in d["items"] if i["id"] != "a9"]
            if k % 2:
                d["items"].append({"id": "a9", "by": "agent", "kind": "text", "x": 600, "y": 900, "text": f"note {k}"})
            tmp = dfile + ".soak"
            json.dump(d, open(tmp, "w")); os.replace(tmp, dfile)

    def fake_tablet():              # the other side's edits, through the agent's API
        k = 0
        while not stop.wait(10):
            k += 1
            try:
                op = k % 4
                if op == 1:
                    api("diagram.edit", {"ops": [{"op": "add", "item": {"id": f"u{k}", "by": "user", "kind": "stroke",
                        "pts": [random.randint(100, 1400) for _ in range(40)]}}]})
                elif op == 2:
                    api("diagram.edit", {"ops": [{"op": "move", "id": "a2", "dx": random.choice([-30, 30]), "dy": 0}]})
                elif op == 3:
                    api("diagram.edit", {"ops": [{"op": "delete", "id": f"u{k - 2}"}]})
                else:
                    api("diagram.undo", {})
            except (OSError, ValueError):
                pass

    for f in (fake_agent, fake_tablet):
        threading.Thread(target=f, daemon=True).start()

    samples, t0, quiet_from, quiet_calls = [], time.time(), None, None
    while time.time() - t0 < MINUTES * 60:
        time.sleep(30)
        if quiet_from is None and time.time() - t0 >= MINUTES * 60 * 0.8:
            stop.set()
            quiet_from = time.time()
            with lock:
                quiet_calls = {k: v["n"] for k, v in counts.items()}
        s = {"t": round(time.time() - t0)}
        for name, p in procs.items():
            s[name] = proc_stats(p.pid)
        hist = os.path.join(home, ".cache/remarkabit/diagrams/history")
        s["history files"] = len(os.listdir(hist)) if os.path.isdir(hist) else 0
        with lock:
            s["calls"] = {k: v["n"] for k, v in counts.items()}
        samples.append(s)
        print(json.dumps(s), flush=True)
    stop.set()
    with lock:
        quiet_rate = {k: round((v["n"] - (quiet_calls or {}).get(k, 0)) / ((time.time() - (quiet_from or t0)) / 60), 2)
                      for k, v in counts.items()}
    for name in ("chat app", "diagram app"):
        procs[name].wait(timeout=120)

    # Does Diagram show what the file holds? Its last "diagram N items rev R" line.
    final_rev = api("diagram.get", {"rev": "", "wait": 0})["data"]["rev"]
    final_n = len(json.load(open(dfile))["items"])
    lines = [l for l in open(home + "/diagram.out") if "] diagram " in l and " items rev " in l]
    last = lines[-1].split("] diagram ", 1)[1].split() if lines else ["?", "", "", "?"]
    for p in procs.values():
        p.terminate()
    srv.shutdown()
    result = {"minutes": MINUTES, "samples": samples, "calls": counts, "idle calls per minute": quiet_rate,
              "diagram app last": {"items": last[0], "rev": last[3]},
              "file": {"items": final_n, "rev": final_rev},
              "diagram app applies": len(lines),
              "errors in app output": sum(1 for f in ("chat.out", "diagram.out") for l in open(os.path.join(home, f))
                                          if "rror" in l or "Warning" in l)}
    json.dump(result, open(os.path.join(REPO, "build", "soak.json"), "w"), indent=1)
    print(json.dumps({k: v for k, v in result.items() if k != "samples"}, indent=1))
    shutil.rmtree(home, ignore_errors=True)


if __name__ == "__main__":
    main()
