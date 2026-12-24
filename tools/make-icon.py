"""Draw a 256x256 black-on-white maze icon: python tools/make-icon.py out.png"""
import os, random, sys
os.environ.setdefault("QT_QPA_PLATFORM", "offscreen")
from PySide6.QtCore import Qt
from PySide6.QtGui import QGuiApplication, QImage, QPainter, QPen

app = QGuiApplication([])
n, size, m = 5, 256, 20
s = (size - 2 * m) / n
random.seed(7)
walls = {(x, y): 15 for x in range(n) for y in range(n)}
seen, stack = {(0, 0)}, [(0, 0)]
while stack:
    x, y = stack[-1]
    opts = [(dx, dy, a, b) for dx, dy, a, b in ((0, -1, 1, 4), (1, 0, 2, 8), (0, 1, 4, 1), (-1, 0, 8, 2))
            if (x + dx, y + dy) in walls and (x + dx, y + dy) not in seen]
    if not opts:
        stack.pop(); continue
    dx, dy, a, b = random.choice(opts)
    walls[(x, y)] &= ~a; walls[(x + dx, y + dy)] &= ~b
    seen.add((x + dx, y + dy)); stack.append((x + dx, y + dy))
img = QImage(size, size, QImage.Format_RGB32); img.fill(Qt.white)
p = QPainter(img); p.setRenderHint(QPainter.Antialiasing)
p.setPen(QPen(Qt.black, 10, Qt.SolidLine, Qt.SquareCap))
for (x, y), w in walls.items():
    X, Y = m + x * s, m + y * s
    if w & 1: p.drawLine(X, Y, X + s, Y)
    if w & 8: p.drawLine(X, Y, X, Y + s)
    if x == n - 1 and w & 2: p.drawLine(X + s, Y, X + s, Y + s)
    if y == n - 1 and w & 4: p.drawLine(X, Y + s, X + s, Y + s)
p.setBrush(Qt.black); p.setPen(Qt.NoPen); p.drawEllipse(m + s * 0.25, m + s * 0.25, s * 0.5, s * 0.5)
p.end(); img.save(sys.argv[1])
