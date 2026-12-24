// SignaturePad: sign your name with the pen. Keeps every stroke as points,
// so the name can be saved and shown again (SignatureView).
import QtQuick
import "ink"

Rectangle {
    id: pad
    property bool debug: false
    property bool acceptTouch: false
    readonly property bool empty: strokeCount === 0
    property int strokeCount: 0
    property var _strokes: []
    property var _cur: null

    color: "white"
    border.width: 4
    border.color: "black"
    radius: 12

    // The line to write on.
    Rectangle {
        x: 30; width: parent.width - 60
        y: parent.height * 0.75; height: 3
        color: "#a0a0a0"
    }

    function clear() {
        ink.clear();
        _strokes = []; _cur = null; strokeCount = 0;
    }
    // { w, h, s: [[x0, y0, x1, y1, ...], ...] }, or null if nothing was written.
    function signature() {
        if (_strokes.length === 0) return null;
        return { w: Math.round(width), h: Math.round(height), s: _strokes.map(st => st.slice()) };
    }

    function _add(x, y) {
        if (ink.add(x, y)) _cur.push(Math.round(x), Math.round(y));
    }

    InkLayer {
        id: ink
        anchors.fill: parent
        thickness: 7
        color: "black"
    }

    PenInput {
        anchors.fill: parent
        debug: pad.debug
        acceptTouch: pad.acceptTouch
        onDown: (x, y) => {
            ink.begin(x, y);
            pad._cur = [Math.round(x), Math.round(y)];
        }
        onMove: (x, y) => { if (pad._cur) pad._add(x, y); }
        onUp: {
            if (!pad._cur) return;
            ink.end();
            pad._strokes.push(pad._cur);
            pad._cur = null;
            pad.strokeCount = pad._strokes.length;
        }
    }
}
