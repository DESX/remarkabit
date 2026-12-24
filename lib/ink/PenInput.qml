// PenInput: pen drawing input for remarkabit apps, with palm rejection.
//
// On the reMarkable, xochitl hands the pen to AppLoad apps as ordinary Qt
// mouse events (device type Mouse, source MouseEventNotSynthesized), and a
// finger as touch that Qt turns into synthesized mouse events. A passive
// PointHandler only ever sees the press (checked on the device), so this uses
// a MouseArea that keeps the grab (preventStealing) and gets every move.
// The pen reports no pressure on this path.
//
// Fingers are refused here (accepted = false), so they never draw and fall
// through to whatever is underneath. Set acceptTouch for the desktop preview
// or for apps that want finger drawing.
import QtQuick

MouseArea {
    id: pen
    signal down(real x, real y)
    signal move(real x, real y)
    signal up()

    property bool acceptTouch: false
    property bool debug: false
    readonly property bool penIsDown: pressed
    property int moves: 0

    preventStealing: true
    acceptedButtons: Qt.LeftButton
    hoverEnabled: false

    onPressed: (m) => {
        const isPen = m.source === Qt.MouseEventNotSynthesized;
        if (!isPen && !acceptTouch) { m.accepted = false; return; }
        moves = 0;
        if (debug) console.log("[remarkabit] pen down " + Math.round(m.x) + "," + Math.round(m.y) + " src=" + m.source);
        pen.down(m.x, m.y);
    }
    onPositionChanged: (m) => {
        moves++;
        pen.move(m.x, m.y);
    }
    onReleased: (m) => {
        if (debug) console.log("[remarkabit] pen up " + Math.round(m.x) + "," + Math.round(m.y) + " after " + moves + " moves");
        pen.up();
    }
    onCanceled: {
        if (debug) console.log("[remarkabit] pen canceled after " + moves + " moves");
        pen.up();
    }
}
