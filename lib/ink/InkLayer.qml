// InkLayer: low-latency pen ink for remarkabit apps.
//
// Each piece of stroke is its own small round-capped item, so every pen
// movement dirties only a few pixels around the nib. The reMarkable's e-ink
// pipeline then refreshes just that patch, in the fast (A2-like) waveform set
// by the DisplayMethodArea below. Removing ink (rollback, clear) also only
// refreshes the pixels it covered.
//
// Input is not handled here: an app (or PenInput.qml) feeds points in with
// begin()/add()/end(), so it can decide what a stroke means (maze walls,
// handwriting, diagrams).
//
// Revisable: every point remembers which pen sample it came from (PenState's
// sampleId while PenInput delivers it). When PenInput later finds that some
// samples were a palm, not the pen, it calls retract() on every InkLayer; the
// points from those samples are removed and the line is rejoined from the
// points around them. Only the last second or so is ever revised.
import QtQuick
import net.asivery.ApploadUtils
import "PenState.js" as PenState

Item {
    id: ink

    property real thickness: 10
    property color color: "black"
    property real minStep: 2.5          // px between points; smaller = smoother, more items
    property bool fast: true            // fast e-ink waveform for this layer

    // Current stroke: points {x, y, d} (d = length so far) and one item per segment.
    property int count: 0               // number of points in the current stroke
    property real length: 0
    property point endPoint: Qt.point(0, 0)
    readonly property bool hasStroke: count > 0

    // Finished strokes (for apps that keep several, e.g. handwriting).
    property int strokeCount: 0

    property var _pts: []
    property var _segs: []
    property var _done: []              // finished strokes: arrays of items
    property var _donePts: []           // finished strokes: their points
    property int retracted: 0           // points removed by retract() so far

    Component.onCompleted: PenState.addInk(ink)
    Component.onDestruction: PenState.removeInk(ink)

    Component {
        id: segComponent
        Rectangle { antialiasing: true }
    }
    Component {
        id: dotComponent
        Rectangle { antialiasing: true }
    }

    function _seg(x0, y0, x1, y1) {
        const r = thickness / 2, dx = x1 - x0, dy = y1 - y0;
        const len = Math.sqrt(dx * dx + dy * dy);
        return segComponent.createObject(canvas, {
            x: (x0 + x1) / 2 - len / 2 - r, y: (y0 + y1) / 2 - r,
            width: len + 2 * r, height: 2 * r, radius: r, color: ink.color,
            rotation: Math.atan2(dy, dx) * 180 / Math.PI
        });
    }

    function begin(x, y) {
        _pts = [{ x: x, y: y, d: 0, tag: PenState.sampleId, t: Date.now() }];
        _segs = [dotComponent.createObject(canvas, {
            x: x - thickness / 2, y: y - thickness / 2, width: thickness, height: thickness,
            radius: thickness / 2, color: ink.color })];
        count = 1; length = 0; endPoint = Qt.point(x, y);
    }

    // Continue the current stroke (or start one). Returns false if the point
    // was too close to the last one to be worth an item.
    function add(x, y) {
        if (count === 0) { begin(x, y); return true; }
        const p = _pts[_pts.length - 1], dx = x - p.x, dy = y - p.y;
        const dist = Math.sqrt(dx * dx + dy * dy);
        if (dist < minStep) return false;
        _segs.push(_seg(p.x, p.y, x, y));
        _pts.push({ x: x, y: y, d: p.d + dist, tag: PenState.sampleId, t: Date.now() });
        count = _pts.length; length = p.d + dist; endPoint = Qt.point(x, y);
        return true;
    }

    // Erase the last `dist` px of the current stroke (never the first point).
    // Returns the new end point.
    function rollback(dist) {
        cleanRefresh();
        const target = Math.max(0, length - dist);
        while (_pts.length > 1 && _pts[_pts.length - 1].d > target) {
            _pts.pop();
            _segs.pop().destroy();
        }
        const p = _pts[_pts.length - 1];
        count = _pts.length; length = p.d; endPoint = Qt.point(p.x, p.y);
        return endPoint;
    }

    // Finish the current stroke and keep it on screen.
    function end() {
        if (count === 0) return;
        _done.push(_segs);
        _donePts.push(_pts);
        _segs = []; _pts = [];
        count = 0; length = 0; strokeCount = _done.length;
    }

    // Remove the points that came from the pen samples in `ids` (an object used
    // as a set: {id: true}) and rejoin the line around them. A stroke's first
    // point is never removed (it is where the pen went down). Returns how many
    // points were removed.
    function retract(ids, maxAgeMs) {
        const since = Date.now() - (maxAgeMs || 2000);
        let removed = 0;
        const revise = (pts, segs) => {
            let i = 1;
            while (i < pts.length && !(pts[i].t >= since && ids[pts[i].tag])) i++;
            if (i >= pts.length) return 0;
            const keep = pts.slice(i).filter(p => !(p.t >= since && ids[p.tag]));
            const n = pts.length - i - keep.length;
            for (let k = i; k < segs.length; k++) segs[k].destroy();
            segs.length = i;
            pts.length = i;
            for (const p of keep) {
                const q = pts[pts.length - 1], d = Math.sqrt((p.x - q.x) * (p.x - q.x) + (p.y - q.y) * (p.y - q.y));
                p.d = q.d + d;
                segs.push(_seg(q.x, q.y, p.x, p.y));
                pts.push(p);
            }
            return n;
        };
        removed += revise(_pts, _segs);
        for (let k = _donePts.length - 1; k >= 0 && k >= _donePts.length - 3; k--)
            removed += revise(_donePts[k], _done[k]);
        if (removed > 0) {
            cleanRefresh();
            retracted += removed;
            if (_pts.length) {
                const e = _pts[_pts.length - 1];
                count = _pts.length; length = e.d; endPoint = Qt.point(e.x, e.y);
            }
        }
        return removed;
    }

    function points() { return _pts.map(p => Qt.point(p.x, p.y)); }

    // All strokes kept so far (finished and current), each as [x0, y0, x1, y1, ...].
    function strokes() {
        const all = _donePts.concat(_pts.length ? [_pts] : []);
        return all.map(st => { const a = []; for (const p of st) a.push(Math.round(p.x * 10) / 10, Math.round(p.y * 10) / 10); return a; });
    }

    // quiet: the strokes are being replaced by identical ink drawn elsewhere
    // (e.g. a diagram item), so skip the clean refresh: nothing visibly changes.
    function clear(quiet) {
        if (!quiet) cleanRefresh();
        for (const s of _segs) s.destroy();
        for (const st of _done) for (const s of st) s.destroy();
        _segs = []; _pts = []; _done = []; _donePts = [];
        count = 0; length = 0; strokeCount = 0;
    }

    // Erasing in the fast pen waveform can leave faint marks on the e-ink, so
    // for a moment around every erase (rollback, clear) this layer refreshes in
    // the Content waveform instead, which redraws the erased pixels cleanly.
    // Apps with several layers over the same area should call cleanRefresh()
    // on all of them, since they share the screen region.
    property int cleanRefreshMs: 500
    property bool _cleaning: false
    function cleanRefresh() { _cleaning = true; cleanTimer.restart(); }
    Timer { id: cleanTimer; interval: ink.cleanRefreshMs; onTriggered: ink._cleaning = false }

    Item { id: canvas; anchors.fill: parent }

    DisplayMethodArea {
        anchors.fill: parent
        // UFast is xochitl's pen waveform. AppLoad 0.6 maps the last two enum
        // values the wrong way round (Content gives UI mode and UI gives Content),
        // so ask for UI to get Content.
        displayMethod: ink.fast && !ink._cleaning ? DisplayMethodArea.UFast : DisplayMethodArea.UI
    }
}
