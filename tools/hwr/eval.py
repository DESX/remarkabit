#!/usr/bin/env python3
"""Word errors of small handwriting recognizers on public pen strokes. Runs on the PC, never on private ink.

  eval.py --home DIR [--n 400] [--set brush|iam] [--models brush3,small,tiny,accuscan,onlinehtr] [--width 0.05]

DIR holds what docs/on-device-reading.md says to download (weights and data are not in this repo: their licences differ).
CER = character edits / characters; WER = word edits / words; case and punctuation count. Greedy CTC, no language model.
BRUSH is what brush3 was trained on, so brush3's BRUSH number flatters it; the IAM lines are the fairer test.
"""
import argparse, glob, io, os, pickle, random, time
import numpy as np
import onnxruntime as ort
import yaml
from PIL import Image, ImageDraw

ap = argparse.ArgumentParser()
ap.add_argument("--home", required=True)
ap.add_argument("--n", type=int, default=400)
ap.add_argument("--set", default="brush")
ap.add_argument("--models", default="brush3,small,tiny,accuscan,onlinehtr")
ap.add_argument("--width", type=float, default=0.05, help="pen width as a share of the line's height")
ap.add_argument("--maxw", type=int, default=1600, help="PP-OCR input width limit, px at 48 px height")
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
    import json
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


MAKE = {"brush3": lambda: ppocr("brush3"), "small": lambda: ppocr("ppocr6small"), "tiny": lambda: ppocr("ppocr6tiny"),
        "accuscan": accuscan, "onlinehtr": onlinehtr}
data = list(brush(a.n) if a.set == "brush" else iam())
print(f"{a.set}: {len(data)} lines, {sum(len(t.split()) for t, _ in data)} words")
for name in a.models.split(","):
    read = MAKE[name](); ce = we = c = w = exact = 0; t0 = time.time()
    for i, (text, strokes) in enumerate(data):
        got = " ".join(read(strokes).split()); text = " ".join(text.split())
        ce += edits(text, got); c += len(text); we += edits(text.split(), got.split()); w += len(text.split()); exact += text == got
        if i < a.show: print("   ", repr(text), "->", repr(got))
    print(f"{name:10} CER {100*ce/c:5.1f}%  WER {100*we/w:5.1f}%  exact lines {100*exact/len(data):4.0f}%  {1000*(time.time()-t0)/len(data):6.1f} ms/line here", flush=True)
