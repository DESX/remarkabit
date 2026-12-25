// The three marks, drawn (the tablet's font may lack them): tick, cross, circle.
import QtQuick

Item {
    id: sym
    property string kind: "none"
    property color color: "black"
    property real size: 44
    readonly property real t: Math.max(3, size / 9)
    width: size; height: size
    component Bar: Rectangle {
        property real x0; property real y0; property real x1; property real y1     // 0..1
        readonly property real dx: (x1 - x0) * sym.size
        readonly property real dy: (y1 - y0) * sym.size
        width: Math.sqrt(dx * dx + dy * dy) + sym.t
        height: sym.t
        radius: sym.t / 2
        color: sym.color
        antialiasing: true
        x: (x0 + x1) / 2 * sym.size - width / 2
        y: (y0 + y1) / 2 * sym.size - height / 2
        rotation: Math.atan2(dy, dx) * 180 / Math.PI
    }
    Bar { visible: sym.kind === "tick"; x0: 0.08; y0: 0.55; x1: 0.36; y1: 0.88 }
    Bar { visible: sym.kind === "tick"; x0: 0.36; y0: 0.88; x1: 0.94; y1: 0.14 }
    Bar { visible: sym.kind === "cross"; x0: 0.12; y0: 0.12; x1: 0.88; y1: 0.88 }
    Bar { visible: sym.kind === "cross"; x0: 0.88; y0: 0.12; x1: 0.12; y1: 0.88 }
    Rectangle {
        visible: sym.kind === "circle"
        anchors.fill: parent
        anchors.margins: sym.size * 0.06
        radius: width / 2
        color: "transparent"
        border.width: sym.t
        border.color: sym.color
        antialiasing: true
    }
}
