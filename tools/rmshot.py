"""Capture the reMarkable 2 screen to a PNG: tools/rmshot.py out.png [raw-file]

Reads xochitl's screen buffer through `rmprobe shot` on the tablet (BGRA,
1404x1872, portrait). With a raw file, converts that instead.
"""
import subprocess
import sys

from PySide6.QtGui import QImage

W, H = 1404, 1872


def grab(host="rm2"):
    raw = subprocess.run(["ssh", host, "/home/root/rmprobe shot"], check=True,
                         capture_output=True).stdout
    if len(raw) != W * H * 4:
        sys.exit(f"rmshot: got {len(raw)} bytes, expected {W * H * 4}")
    return raw


def to_image(raw):
    return QImage(raw, W, H, W * 4, QImage.Format_RGB32).copy()


if __name__ == "__main__":
    raw = open(sys.argv[2], "rb").read() if len(sys.argv) > 2 else grab()
    to_image(raw).save(sys.argv[1])
