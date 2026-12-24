// Geometry of shared-diagram items (docs/diagram-format.md): bounding boxes,
// the straight segments that draw them, hit tests and moves.
.pragma library

function num(v, d) { return typeof v === "number" && isFinite(v) ? v : d; }
function width(it) { return num(it.lw, it.kind === "stroke" ? 5 : 4); }

function boxed(it) { return it.kind === "rect" || it.kind === "ellipse"; }

function textLines(it) { return String(it.text || "").split("\n"); }
function textSize(it) { return num(it.size, 40); }

function isConnector(it) { return it.kind === "line" && (typeof it.from === "string" || typeof it.to === "string"); }

// The box an item occupies, for attaching connectors (rect, ellipse, text).
function body(it) {
    if (!it) return null;
    if (boxed(it)) return { x: num(it.x, 0), y: num(it.y, 0), w: num(it.w, 0), h: num(it.h, 0), round: it.kind === "ellipse" };
    if (it.kind === "text") { const b = bbox(it); return { x: b.x, y: b.y, w: b.w, h: b.h, round: false }; }
    return null;
}

// Where the ray from the body's centre towards (tx, ty) leaves the body.
function exitPoint(b, tx, ty) {
    const cx = b.x + b.w / 2, cy = b.y + b.h / 2, dx = tx - cx, dy = ty - cy;
    if (dx === 0 && dy === 0) return [cx, cy];
    let t;
    if (b.round) t = 1 / Math.sqrt((dx / (b.w / 2 || 1)) ** 2 + (dy / (b.h / 2 || 1)) ** 2);
    else t = Math.min(dx !== 0 ? (b.w / 2) / Math.abs(dx) : Infinity, dy !== 0 ? (b.h / 2) / Math.abs(dy) : Infinity);
    t = Math.min(t, 1);
    return [cx + dx * t, cy + dy * t];
}

// The points a line goes through; for a connector its attached ends are
// worked out from the items find(id) returns (null if they can't be).
function linePoints(it, find) {
    const p = pts(it);
    if (!isConnector(it)) return p;
    const a = typeof it.from === "string" && find ? body(find(it.from)) : null;
    const b = typeof it.to === "string" && find ? body(find(it.to)) : null;
    const centre = bb => [bb.x + bb.w / 2, bb.y + bb.h / 2];
    const out = p.slice();
    if (a) {
        const toward = p.length ? p[0] : b ? centre(b) : null;
        if (!toward) return [];
        out.unshift(exitPoint(a, toward[0], toward[1]));
    }
    if (b) {
        const toward = p.length ? p[p.length - 1] : a ? centre(a) : null;
        if (!toward) return [];
        out.push(exitPoint(b, toward[0], toward[1]));
    }
    return out.length >= 2 ? out : [];
}

// Bounding box {x, y, w, h} of what the item draws, line width included;
// segs: its segments, if already worked out (connectors need them).
function bbox(it, segs) {
    const pad = width(it) / 2 + 2;
    if (boxed(it)) return { x: num(it.x, 0) - pad, y: num(it.y, 0) - pad, w: num(it.w, 0) + 2 * pad, h: num(it.h, 0) + 2 * pad };
    if (it.kind === "text") {
        const ls = textLines(it), s = textSize(it);
        const longest = ls.reduce((m, l) => Math.max(m, l.length), 1);
        return { x: num(it.x, 0), y: num(it.y, 0), w: longest * s * 0.6 + 8, h: ls.length * s * 1.25 + 4 };
    }
    if (!segs) segs = segments(it);
    if (segs.length === 0) return { x: 0, y: 0, w: 0, h: 0 };
    let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
    for (const s of segs) {
        x0 = Math.min(x0, s[0], s[2]); y0 = Math.min(y0, s[1], s[3]);
        x1 = Math.max(x1, s[0], s[2]); y1 = Math.max(y1, s[1], s[3]);
    }
    return { x: x0 - pad, y: y0 - pad, w: x1 - x0 + 2 * pad, h: y1 - y0 + 2 * pad };
}

function pts(it) {
    const p = Array.isArray(it.pts) ? it.pts : [];
    const out = [];
    for (let i = 0; i + 1 < p.length; i += 2) out.push([num(p[i], 0), num(p[i + 1], 0)]);
    return out;
}

// Straight segments [x0, y0, x1, y1] (absolute) that draw a stroke, line or
// ellipse; [] for rect and text, which are drawn as a Rectangle and a Text.
function segments(it, find) {
    const out = [];
    if (it.kind === "stroke" || it.kind === "line") {
        const p = it.kind === "line" ? linePoints(it, find) : pts(it);
        if (p.length === 1) out.push([p[0][0], p[0][1], p[0][0], p[0][1]]);
        for (let i = 1; i < p.length; i++) {
            if (it.dash) dashed(out, p[i - 1], p[i], 18, 12);
            else out.push([p[i - 1][0], p[i - 1][1], p[i][0], p[i][1]]);
        }
        if (it.kind === "line" && p.length >= 2) {
            const a = it.arrow || (isConnector(it) ? "end" : "none");
            if (a === "end" || a === "both") head(out, p[p.length - 2], p[p.length - 1], width(it));
            if (a === "start" || a === "both") head(out, p[1], p[0], width(it));
        }
    } else if (it.kind === "ellipse") {
        const cx = num(it.x, 0) + num(it.w, 0) / 2, cy = num(it.y, 0) + num(it.h, 0) / 2;
        const rx = num(it.w, 0) / 2, ry = num(it.h, 0) / 2, n = 48;
        for (let k = 0; k < n; k++) {
            const a0 = 2 * Math.PI * k / n, a1 = 2 * Math.PI * (k + 1) / n;
            out.push([cx + rx * Math.cos(a0), cy + ry * Math.sin(a0), cx + rx * Math.cos(a1), cy + ry * Math.sin(a1)]);
        }
    }
    return out;
}

function dashed(out, a, b, on, off) {
    const dx = b[0] - a[0], dy = b[1] - a[1], len = Math.sqrt(dx * dx + dy * dy);
    if (len === 0) return;
    for (let d = 0; d < len; d += on + off) {
        const e = Math.min(len, d + on);
        out.push([a[0] + dx * d / len, a[1] + dy * d / len, a[0] + dx * e / len, a[1] + dy * e / len]);
    }
}

function head(out, from, to, w) {
    const dx = to[0] - from[0], dy = to[1] - from[1], len = Math.sqrt(dx * dx + dy * dy);
    if (len === 0) return;
    const ux = dx / len, uy = dy / len, l = 18 + 3 * w, s = 0.5;
    for (const sgn of [1, -1]) {
        const hx = to[0] - l * (ux * Math.cos(s) - sgn * uy * Math.sin(s));
        const hy = to[1] - l * (uy * Math.cos(s) + sgn * ux * Math.sin(s));
        out.push([to[0], to[1], hx, hy]);
    }
}

function distToSeg(x, y, s) {
    const dx = s[2] - s[0], dy = s[3] - s[1], l2 = dx * dx + dy * dy;
    let t = l2 === 0 ? 0 : ((x - s[0]) * dx + (y - s[1]) * dy) / l2;
    t = Math.max(0, Math.min(1, t));
    const px = s[0] + t * dx - x, py = s[1] + t * dy - y;
    return Math.sqrt(px * px + py * py);
}

// Is (x, y) on the item, within `slop` px?
function hit(it, x, y, slop, find) {
    const segs = segments(it, find);
    const b = bbox(it, segs);
    if (x < b.x - slop || y < b.y - slop || x > b.x + b.w + slop || y > b.y + b.h + slop) return false;
    if (boxed(it) || it.kind === "text") return true;      // anywhere in the box
    const r = slop + width(it) / 2;
    return segs.some(s => distToSeg(x, y, s) <= r);
}

// A copy of the item moved by dx, dy.
function shifted(it, dx, dy) {
    const c = JSON.parse(JSON.stringify(it));
    if (Array.isArray(c.pts)) c.pts = c.pts.map((v, i) => Math.round((num(v, 0) + (i % 2 ? dy : dx)) * 10) / 10);
    if (typeof c.x === "number") c.x = Math.round((c.x + dx) * 10) / 10;
    if (typeof c.y === "number") c.y = Math.round((c.y + dy) * 10) / 10;
    return c;
}

// Ramer-Douglas-Peucker on a flat [x0, y0, x1, y1, ...] list.
function simplify(p, tol) {
    const n = p.length / 2;
    if (n <= 2) return p.slice();
    const keep = new Array(n).fill(false);
    keep[0] = keep[n - 1] = true;
    const stack = [[0, n - 1]];
    while (stack.length) {
        const [a, b] = stack.pop();
        let best = 0, bi = -1;
        for (let i = a + 1; i < b; i++) {
            const d = distToSeg(p[2 * i], p[2 * i + 1], [p[2 * a], p[2 * a + 1], p[2 * b], p[2 * b + 1]]);
            if (d > best) { best = d; bi = i; }
        }
        if (bi >= 0 && best > tol) { keep[bi] = true; stack.push([a, bi], [bi, b]); }
    }
    const out = [];
    for (let i = 0; i < n; i++) if (keep[i]) out.push(Math.round(p[2 * i] * 10) / 10, Math.round(p[2 * i + 1] * 10) / 10);
    return out;
}
