// One diagram item, drawn from round-capped segments (like InkLayer), a
// Rectangle or a Text. It sits at its bounding box, so moving it (dx, dy)
// only repaints the item itself.
import QtQuick
import "Geo.js" as Geo
import "ink"
import "ink/PenState.js" as PenState

Item {
    id: shape
    property string json: "{}"
    property real dx: 0
    property real dy: 0
    property bool selected: false
    property bool pending: false        // not saved on the PC yet: drawn grey
    readonly property color inkColor: pending ? "#808080" : "black"
    property var world: null            // the board: world.find(id), world.rev bumps when items move

    readonly property var it: { try { return JSON.parse(json); } catch (e) { return {}; } }
    // A connector depends on the items it is attached to, so it is redrawn
    // when they change or move (world.rev); nothing else is.
    readonly property var segs: {
        const conn = Geo.isConnector(it);
        if (conn && world) world.rev;
        return Geo.segments(it, conn && world ? world.find : null);
    }
    readonly property var bb: Geo.bbox(it, segs)
    readonly property real lw: Geo.width(it)
    x: bb.x + dx
    y: bb.y + dy
    width: bb.w
    height: bb.h

    // A drawn stroke, once saved and the pen rests, is one picture instead of an
    // item per segment: every item in the scene slows every frame of new ink
    // (lib/ink/StrokeImage.qml).
    readonly property bool pictured: strokePic.of === segs && strokePic.ready && !pending
    onSegsChanged: picTimer.restart()
    onPendingChanged: picTimer.restart()
    Component.onCompleted: picTimer.restart()
    Timer {
        id: picTimer
        interval: 500
        onTriggered: {
            if (shape.pending || shape.it.kind !== "stroke" || shape.it.dash || shape.segs.length < 4 || strokePic.of === shape.segs) return;
            if (PenState.writing()) { restart(); return; }
            const s = shape.segs, flat = [s[0][0] - shape.bb.x, s[0][1] - shape.bb.y];
            for (const q of s) flat.push(q[2] - shape.bb.x, q[3] - shape.bb.y);
            strokePic.of = null;
            if (strokePic.bake(flat, shape.lw, "black", 1e6)) strokePic.of = s;
        }
    }
    StrokeImage {
        id: strokePic
        property var of: null           // the segments it shows
        visible: shape.pictured
    }

    // strokes, lines, ellipses
    Repeater {
        model: shape.pictured ? [] : shape.segs
        Rectangle {
            required property var modelData
            readonly property real len: Math.sqrt((modelData[2] - modelData[0]) * (modelData[2] - modelData[0]) +
                                                  (modelData[3] - modelData[1]) * (modelData[3] - modelData[1]))
            antialiasing: true
            color: shape.inkColor
            radius: shape.lw / 2
            width: len + shape.lw
            height: shape.lw
            x: (modelData[0] + modelData[2]) / 2 - len / 2 - shape.lw / 2 - shape.bb.x
            y: (modelData[1] + modelData[3]) / 2 - shape.lw / 2 - shape.bb.y
            rotation: Math.atan2(modelData[3] - modelData[1], modelData[2] - modelData[0]) * 180 / Math.PI
        }
    }

    // rect
    Rectangle {
        visible: shape.it.kind === "rect"
        x: Geo.num(shape.it.x, 0) - shape.bb.x - shape.lw / 2
        y: Geo.num(shape.it.y, 0) - shape.bb.y - shape.lw / 2
        width: Geo.num(shape.it.w, 0) + shape.lw
        height: Geo.num(shape.it.h, 0) + shape.lw
        radius: Geo.num(shape.it.r, 0)
        color: "transparent"
        border.width: shape.lw
        border.color: shape.inkColor
        antialiasing: true
    }

    // the label of a rect or ellipse
    Text {
        visible: Geo.boxed(shape.it) && !!shape.it.label
        x: Geo.num(shape.it.x, 0) - shape.bb.x + 12
        y: Geo.num(shape.it.y, 0) - shape.bb.y + 8
        width: Math.max(0, Geo.num(shape.it.w, 0) - 24)
        height: Math.max(0, Geo.num(shape.it.h, 0) - 16)
        text: shape.it.label || ""
        horizontalAlignment: Text.AlignHCenter
        verticalAlignment: Text.AlignVCenter
        wrapMode: Text.WordWrap
        fontSizeMode: Text.Fit
        minimumPixelSize: 18
        color: shape.inkColor
        font.pixelSize: Geo.num(shape.it.size, 40)
    }

    // text
    Text {
        visible: shape.it.kind === "text"
        x: 0; y: 0
        text: shape.it.text || ""
        font.pixelSize: Geo.textSize(shape.it)
        color: shape.inkColor
        lineHeight: 1.25
    }

    // selection (move tool)
    Rectangle {
        visible: shape.selected
        anchors.fill: parent
        anchors.margins: -8
        color: "transparent"
        border.width: 3
        border.color: "#606060"
        radius: 6
    }
}
