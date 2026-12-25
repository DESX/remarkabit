// One finished stroke as a single picture instead of one item per segment.
//
// Why: the reMarkable's renderer walks every item of the scene for every frame
// (measured with Qt's software renderer too, tools/inkbench.py), so a pad full
// of small segments makes each new bit of line slower to appear. A picture is
// one item however long the stroke is.
//
// bake() draws the same line (round caps and joins, same width and colour) as
// an SVG at the screen's own pixels, decoded off the GUI thread. `ready` turns
// true once it can be shown; only then should the segments go. If it cannot be
// decoded, or the area is scaled unevenly or rotated, `ready` stays false and the
// caller keeps its segments.
import QtQuick

Image {
    id: pic
    property bool ready: status === Image.Ready
    property real pixels: 0             // its size in screen pixels (memory: 4 bytes each)
    property real wanted: 0             // the size bake() last found, also when it said no
    cache: false
    asynchronous: true
    fillMode: Image.Stretch
    smooth: true

    // pts: [x0, y0, x1, y1, ...] in the parent's coordinates. Returns false if
    // this stroke should stay as segments (over maxPixels, or an odd transform).
    function bake(pts, thickness, color, maxPixels) {
        wanted = 0;
        const p = pic.parent;
        if (!p || pts.length < 4) return false;
        const o = p.mapToItem(null, 0, 0), u = p.mapToItem(null, 1000, 0), v = p.mapToItem(null, 0, 1000);
        const s = (u.x - o.x) / 1000;
        if (!(s > 0) || Math.abs(u.y - o.y) > 0.5 || Math.abs(v.x - o.x) > 0.5 || Math.abs((v.y - o.y) / 1000 - s) > 0.001) return false;
        let x0 = 1e9, y0 = 1e9, x1 = -1e9, y1 = -1e9;
        for (let i = 0; i + 1 < pts.length; i += 2) {
            x0 = Math.min(x0, pts[i]); x1 = Math.max(x1, pts[i]);
            y0 = Math.min(y0, pts[i + 1]); y1 = Math.max(y1, pts[i + 1]);
        }
        // Whole screen pixels, so the picture is shown one to one.
        const r = thickness / 2 + 1 / s;
        const X = Math.floor(o.x + (x0 - r) * s), Y = Math.floor(o.y + (y0 - r) * s);
        const w = Math.ceil(o.x + (x1 + r) * s) - X, h = Math.ceil(o.y + (y1 + r) * s) - Y;
        wanted = w * h;
        if (wanted > maxPixels) return false;
        const d = [];
        for (let i = 0; i + 1 < pts.length; i += 2)
            d.push((i ? "L" : "M") + (o.x + pts[i] * s - X).toFixed(2) + " " + (o.y + pts[i + 1] * s - Y).toFixed(2));
        pixels = w * h;
        x = (X - o.x) / s; y = (Y - o.y) / s;
        width = w / s; height = h / s;
        sourceSize = Qt.size(w, h);
        source = "data:image/svg+xml," + encodeURIComponent(
            '<svg xmlns="http://www.w3.org/2000/svg" width="' + w + '" height="' + h + '" viewBox="0 0 ' + w + ' ' + h + '"><path d="' + d.join("") +
            '" fill="none" stroke="' + color + '" stroke-width="' + (thickness * s).toFixed(3) +
            '" stroke-linecap="round" stroke-linejoin="round"/></svg>');
        return true;
    }
}
