#!/usr/bin/env python3
"""AccuScan's ONNX model (int8, MIT) as an ncnn model, which runs on the tablet's ARMv7.
  accuscan2ncnn.py model.onnx OUT      -> OUT.param, OUT.bin (float16 weights; 8 MB)
The ONNX file uses dynamic-quantization operators that converters refuse, so the 9 layers are written out by hand."""
import sys
import numpy as np
import onnx
from onnx import numpy_helper

w = {i.name: numpy_helper.to_array(i) for i in onnx.load(sys.argv[1]).graph.initializer}
out = open(sys.argv[2] + ".bin", "wb")
lines, prev, n = ["Input in 0 1 in"], "in", 0


def put(a, flag=True):
    """One weight array: a 4-byte tag for float16, then the data padded to 4 bytes. Without the tag: raw float32 (biases)."""
    if flag:
        b = a.astype("<f2").tobytes()
        out.write((0x01306B47).to_bytes(4, "little") + b + b"\0" * (-len(b) % 4))
    else:
        out.write(a.astype("<f4").tobytes())


def layer(kind, args):
    global prev, n
    n += 1
    lines.append(f"{kind} l{n} 1 1 {prev} b{n} {args}")
    prev = f"b{n}"


def conv(name, bias, kh=3, kw=3, pad=1):
    a = w[name] if name in w else w[name + "_quantized"].astype(np.float32) * w[name + "_scale"]
    layer("Convolution", f"0={a.shape[0]} 1={kw} 11={kh} 4={pad} 5=1 6={a.size} 9=1")  # 9=1: a ReLU follows
    put(a); put(w[bias], False)


def pool(kw):
    layer("Pooling", f"0=0 1={kw} 11=2 2={kw} 12=2 5=1")


def lstm(x, r, b):
    """ONNX gates are i o f c, ncnn's i f o g; ONNX has two biases per gate, ncnn one."""
    W = [w[k + "_quantized"].astype(np.float32) * w[k + "_scale"][:, None, None] for k in (x, r)]
    H = 256
    gates = lambda a: np.concatenate([a[g * H:(g + 1) * H] for g in (0, 2, 1, 3)])
    X = np.stack([gates(W[0][d].T) for d in (0, 1)])
    R = np.stack([gates(W[1][d].T) for d in (0, 1)])
    B = np.stack([gates(w[b][d][:4 * H] + w[b][d][4 * H:]) for d in (0, 1)])
    layer("LSTM", f"0={H} 1={X.size} 2=2")
    put(X); put(B); put(R)


conv("onnx::Conv_378", "onnx::Conv_379"); pool(2)
conv("onnx::Conv_381", "onnx::Conv_382"); pool(2)
conv("onnx::Conv_384", "onnx::Conv_385")
conv("onnx::Conv_387", "onnx::Conv_388"); pool(1)
conv("onnx::Conv_390", "onnx::Conv_391")
conv("onnx::Conv_393", "onnx::Conv_394"); pool(1)
conv("onnx::Conv_396", "onnx::Conv_397", 4, 1, 0)
layer("Squeeze", "1=1")         # height 1 -> (time, channels)
layer("Permute", "0=1")
lstm("onnx::LSTM_441", "onnx::LSTM_442", "onnx::LSTM_440")
lstm("onnx::LSTM_484", "onnx::LSTM_485", "onnx::LSTM_483")
head = (w["onnx::MatMul_486_quantized"].astype(np.float32) * w["onnx::MatMul_486_scale"]).T
layer("InnerProduct", f"0=96 1=1 2={head.size}")
put(head); put(w["head.bias"], False)
lines[-1] = lines[-1].replace(f" {prev} ", " out ")
open(sys.argv[2] + ".param", "w").write(f"7767517\n{len(lines)} {len(lines)}\n" + "\n".join(lines) + "\n")
