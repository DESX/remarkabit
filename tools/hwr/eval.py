#!/usr/bin/env python3
"""Word errors of small handwriting recognizers on public pen strokes. Runs on the PC, never on private ink.

  eval.py --home DIR [--n 400] [--set brush|iam|brushpages|iampages] [--models brush3,small,tiny,accuscan,onlinehtr] [--width 0.05]

DIR holds what docs/on-device-reading.md says to download (weights and data are not in this repo: their licences differ).
The pages sets are for rmread with a pitch of 130; every other reader takes single lines.
CER = character edits / characters; WER = word edits / words; case and punctuation count. Greedy CTC, no language model.
BRUSH is what brush3 was trained on, so brush3's BRUSH number flatters it; the IAM lines are the fairer test.
"""
import argparse, glob, json, pickle, random, re, shlex, subprocess, time
import numpy as np
import onnxruntime as ort
import yaml
from PIL import Image, ImageDraw

ap = argparse.ArgumentParser()
ap.add_argument("--home", required=True)
ap.add_argument("--n", type=int, default=400)
ap.add_argument("--set", default="brush", choices=["brush", "iam", "brushpages", "iampages"])
ap.add_argument("--models", default="brush3,small,tiny,accuscan,onlinehtr")
ap.add_argument("--width", type=float, default=0.05, help="pen width as a share of the line's height")
ap.add_argument("--maxw", type=int, default=1600, help="PP-OCR input width limit, px at 48 px height")
ap.add_argument("--cmd", help="for the model rmread: the command to run")
ap.add_argument("--show", type=int, default=0)
a = ap.parse_args()


class Numpy(pickle.Unpickler):  # the dataset is pickles: allow numpy arrays, nothing else
    def find_class(self, module, name):
        if (module, name) in {("numpy.core.multiarray", "_reconstruct"), ("numpy.core.multiarray", "scalar"),
                              ("numpy._core.multiarray", "_reconstruct"), ("numpy._core.multiarray", "scalar"),
                              ("numpy", "ndarray"), ("numpy", "dtype"), ("_codecs", "encode")}:
            return super().find_class(module, name)
        raise pickle.UnpicklingError(f"refused {module}.{name}")


def brush(n):
    files = sorted(f for f in glob.glob(a.home + "/dl/brush/x/BRUSH/*/*") if "resample" not in f)
    random.Random(1).shuffle(files)
    for f in files[:n]:
        text, d, _ = Numpy(open(f, "rb")).load()
        d = np.asarray(d, float)
        ends = np.flatnonzero(d[:, 2] > 0.5) + 1
        yield text, [s[:, :2] for s in np.split(d, ends) if len(s)]


def iam():  # 13 IAM-OnDB lines, as offsets (dx, dy up, pen lifts after this point)
    for i in range(13):
        d = np.load(f"{a.home}/dl/iam/style-{i}-strokes.npy", allow_pickle=False).astype(float)
        text = bytes(np.load(f"{a.home}/dl/iam/style-{i}-chars.npy", allow_pickle=False)).decode()
        xy = np.cumsum(d[:, :2], 0) * [1, -1]
        yield text, [s for s in np.split(xy, np.flatnonzero(d[:, 2] > 0.5) + 1) if len(s)]


def pages(lines, per=4, pitch=130):
    """Lines stacked as on pen chat's pad (ruled every 130 px): capitals about 70 px high, a little uneven."""
    rnd = random.Random(2)
    for i in range(0, len(lines) - per + 1, per):
        text, page = [], []
        for j, (t, strokes) in enumerate(lines[i:i + per]):
            p = np.concatenate(strokes); lo, k = p.min(0), min(85 / np.ptp(p[:, 1]), 1450 / np.ptp(p[:, 0]))
            page += [(s - lo) * k + [30 + rnd.uniform(0, 40), pitch * j + 25 + rnd.uniform(-8, 8)] for s in strokes]
            text.append(t)
        yield " ".join(text), page


def draw(strokes, height, pad=0.08):
    """The line as grey 0..255, `height` px high, drawn 4 times larger and averaged down."""
    p = np.concatenate(strokes)
    lo, hi = p.min(0), p.max(0)
    size = max(hi[1] - lo[1], (hi[0] - lo[0]) / 40, 1e-6)
    S = 4 * height * (1 - 2 * pad) / size
    m = 4 * height * pad
    w = int(((hi[0] - lo[0]) * S + 2 * m) / 4) + 1
    im = Image.new("L", (4 * w, 4 * height), 255)
    g, r = ImageDraw.Draw(im), a.width * 4 * height / 2
    for s in strokes:
        q = [tuple(v) for v in (s - lo) * S + m]
        if len(q) > 1:
            g.line(q, fill=0, width=max(1, round(2 * r)), joint="curve")
        for x, y in (q[0], q[-1]):
            g.ellipse((x - r, y - r, x + r, y + r), fill=0)
    return np.asarray(im, np.float32).reshape(height, 4, w, 4).mean((1, 3))


def greedy(ids, chars):
    out, prev = [], 0
    for i in ids:
        if i != prev and i:
            out.append(chars[i])
        prev = i
    return "".join(out)


def session(path):
    o = ort.SessionOptions()
    o.intra_op_num_threads, o.log_severity_level = 1, 3
    return ort.InferenceSession(path, o)


def ppocr(folder):
    s = session(f"{a.home}/{folder}/inference.onnx")
    chars = [""] + [str(c) for c in yaml.safe_load(open(f"{a.home}/{folder}/inference.yml"))["PostProcess"]["character_dict"]] + [" "]

    def read(strokes):
        g = draw(strokes, 48)
        if g.shape[1] > a.maxw:
            g = np.asarray(Image.fromarray(g).resize((a.maxw, 48), Image.BILINEAR))
        x = np.repeat((g / 127.5 - 1)[None, None], 3, 1).astype(np.float32)
        return greedy(s.run(None, {"x": x})[0][0].argmax(-1), chars)
    return read


def accuscan():
    s = session(a.home + "/accuscan/model.onnx")
    chars = [""] + [chr(c) for c in range(32, 127)]

    def read(strokes):
        g = draw(strokes, 64)
        w = min(1024, -(-g.shape[1] // 4) * 4)
        if g.shape[1] > 1024:
            g = np.asarray(Image.fromarray(g).resize((1024, 64), Image.BILINEAR))
        x = np.full((64, w), -1, np.float32)
        x[:, :g.shape[1]] = 1 - g / 127.5
        return greedy(s.run(None, {"image": x[None, None]})[0][:, 0].argmax(-1), chars)
    return read


def onlinehtr():
    """3 bidirectional LSTM layers of 64 on (dx, dy, dt, new stroke), run here in plain numpy. Weights: npz from its checkpoint."""
    z = np.load(a.home + "/dl/onlinehtr/weights.npz")
    chars = [""] + list(json.load(open(a.home + "/dl/onlinehtr/alphabet.json"))["alphabet"])
    sg = lambda v: 1 / (1 + np.exp(-v))

    def lstm(x, sfx):
        W, U, b = z["lstm_stack.weight_ih_" + sfx], z["lstm_stack.weight_hh_" + sfx], z["lstm_stack.bias_ih_" + sfx] + z["lstm_stack.bias_hh_" + sfx]
        n = U.shape[1]; h = np.zeros(n, np.float32); c = h; out = np.empty((len(x), n), np.float32); wx = x @ W.T + b
        for t in range(len(x)):
            i, f, g, o = np.split(wx[t] + U @ h, 4)
            c = sg(f) * c + sg(i) * np.tanh(g); h = sg(o) * np.tanh(c); out[t] = h
        return out

    def read(strokes):
        strokes = [s * [1, -1] for s in strokes]  # it was trained with y up
        p = np.concatenate(strokes); y0 = p[:, 1].min(); k = np.ptp(p[:, 1]) or 1; x0 = p[0, 0]
        pts, t0 = [], 0.0
        for j, s in enumerate(strokes):
            q = (s - [x0, y0]) / k; t = t0 + np.arange(len(q)) * 0.01; t0 = t[-1] + 0.2
            m = max(2, int(np.ceil(np.hypot(*np.diff(q, axis=0).T).sum() * 20))) if len(q) > 1 else 1
            u = np.linspace(t[0], t[-1], m)
            pts += [(np.interp(v, t, q[:, 0]), np.interp(v, t, q[:, 1]), v, j) for v in u]
        d = np.diff(np.array(pts), axis=0, prepend=np.array(pts[:1])); d[0, 3] = 1
        x = d.astype(np.float32)
        for l in range(3):
            x = np.concatenate([lstm(x, f"l{l}"), lstm(x[::-1], f"l{l}_reverse")[::-1]], 1)
        return greedy((x @ z["linear.weight"].T + z["linear.bias"]).argmax(-1), chars)
    return read


def edits(x, y):
    row = list(range(len(y) + 1))
    for i, p in enumerate(x, 1):
        prev, row[0] = row[0], i
        for j, q in enumerate(y, 1):
            prev, row[j] = row[j], min(row[j] + 1, row[j - 1] + 1, prev + (p != q))
    return row[-1]


def ncnn_accuscan():
    """The same network as accuscan, converted by accuscan2ncnn.py; pip's ncnn on this PC."""
    import ncnn
    net = ncnn.Net(); net.opt.num_threads = 1
    assert net.load_param(a.home + "/conv/acc.param") == 0 and net.load_model(a.home + "/conv/acc.bin") == 0
    chars = [""] + [chr(c) for c in range(32, 127)]

    def read(strokes):
        g = draw(strokes, 64)
        if g.shape[1] > 1024:
            g = np.asarray(Image.fromarray(g).resize((1024, 64), Image.BILINEAR))
        x = np.full((1, 64, -(-g.shape[1] // 4) * 4), -1, np.float32)
        x[0, :, :g.shape[1]] = 1 - g / 127.5
        ex = net.create_extractor(); ex.input("in", ncnn.Mat(x))
        return greedy(np.array(ex.extract("out")[1]).argmax(-1), chars)
    return read


def program(cmd, reply):
    """A program that answers each line of strokes (JSON) with a line of JSON, such as rmread under qemu-arm."""
    p = subprocess.Popen(shlex.split(cmd), stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)

    def read(strokes):
        lo = np.concatenate(strokes).min(0)
        p.stdin.write(json.dumps([[round(float(v), 3) for v in (s - lo).ravel()] for s in strokes]) + "\n"); p.stdin.flush()
        return json.loads(p.stdout.readline())[reply]
    return read


def inkcommons():
    """InkCommons' own command line (stroke model, beam 4, its English letter model), one process per line."""
    import tempfile

    def read(strokes):
        t, tr = 0, []
        k = 100 / (np.ptp(np.concatenate(strokes)[:, 1]) or 1)
        for s in strokes:
            tr.append("<trace>" + ",".join(f"{x*k:.2f} {y*k:.2f} {t+10*i} 0.5" for i, (x, y) in enumerate(s)) + "</trace>"); t += 10 * len(s) + 200
        with tempfile.NamedTemporaryFile("w", suffix=".inkml") as f:
            f.write('<ink xmlns="http://www.w3.org/2003/InkML"><context><traceFormat><channel name="X" type="decimal"/><channel name="Y" type="decimal"/>'
                    '<channel name="T" type="decimal" units="ms"/><channel name="F" type="decimal"/></traceFormat></context>' + "".join(tr) + "</ink>"); f.flush()
            r = subprocess.run([a.home + "/inkrec-x86", "recognize", a.home + "/inkw/model.safetensors", f.name, "en", "--mark-order", "strokes",
                                "--lm", a.home + "/inkw/lm/en-4.lm", "0.35", "1.5", "1.0"], capture_output=True, text=True)
        got = [l.split("\t", 1)[1] for l in r.stdout.splitlines() if "\t" in l and not l.startswith("order")]
        if not got and r.stderr: print("inkrec:", r.stderr[:200])
        return got[0] if got else ""
    return read


def claude(data):
    """Today's reader: claude -p sonnet, as rmlink-bridge calls it, on pages of 10 lines drawn like its render()."""
    import tempfile
    assert not a.set.endswith("pages"), "claude is given lines; a page drawn at one line's height is unreadable"
    got = []
    for i in range(0, len(data), 10):
        ims = [draw(s, 100) for _, s in data[i:i + 10]]
        page = np.full((130 * len(ims), max(g.shape[1] for g in ims) + 80), 255, np.uint8)
        for j, g in enumerate(ims): page[130 * j + 15:130 * j + 115, 40:40 + g.shape[1]] = g
        with tempfile.TemporaryDirectory() as d:
            Image.fromarray(page).save(d + "/page.png")
            r = subprocess.run(["claude", "-p", "--model", "sonnet", "--tools", "Read", "--restricted", "--strict-mcp-config", "--safe-mode", "--",
                                f"The image file {d}/page.png shows {len(ims)} separate handwritten lines. Transcribe each exactly as written, one per output line, "
                                "keeping case and punctuation. If a word is unclear, give your best reading. Reply with only the lines, nothing else."],
                               cwd=d, capture_output=True, text=True, timeout=110)
        lines = [l for l in r.stdout.strip().splitlines() if l.strip()]
        if len(lines) != len(ims): print(f"claude: {len(lines)} lines for {len(ims)}: {r.stdout[:200]} {r.stderr[:200]}")
        got += (lines + [""] * len(ims))[:len(ims)]
    it = iter(got)
    return lambda strokes: next(it)


MAKE = {"accuscan-ncnn": ncnn_accuscan, "rmread": lambda: program(a.cmd, "text"), "inkcommons": inkcommons, "claude": lambda: claude(data),
        "brush3": lambda: ppocr("brush3"), "small": lambda: ppocr("ppocr6small"), "tiny": lambda: ppocr("ppocr6tiny"),
        "accuscan": accuscan, "onlinehtr": onlinehtr}
data = list(iam() if a.set.startswith("iam") else brush(a.n))
if a.set.endswith("pages"): data = list(pages(data))
print(f"{a.set}: {len(data)} lines, {sum(len(t.split()) for t, _ in data)} words")
for name in a.models.split(","):
    t0 = time.time(); read = MAKE[name](); ce = we = le = c = w = exact = 0
    loose = lambda t: re.sub(r"[^a-z0-9 ]", "", t.lower()).split()
    for i, (text, strokes) in enumerate(data):
        got = " ".join(read(strokes).split()); text = " ".join(text.split())
        ce += edits(text, got); c += len(text); we += edits(text.split(), got.split()); w += len(text.split()); le += edits(loose(text), loose(got)); exact += text == got
        if i < a.show: print("   ", repr(text), "->", repr(got))
    print(f"{name:10} CER {100*ce/c:5.1f}%  WER {100*we/w:5.1f}% ({100*le/w:5.1f}% without case and punctuation)  exact lines {100*exact/len(data):4.0f}%  {1000*(time.time()-t0)/len(data):6.1f} ms/line here", flush=True)
