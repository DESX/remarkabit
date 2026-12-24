// PenInput: pen drawing input for remarkabit apps, with palm rejection.
//
// What xochitl delivers to an AppLoad app (measured on the rM2, OS 3.29.1):
//  - The pen arrives as ordinary mouse events from the "core pointer" device
//    (source MouseEventNotSynthesized, no pressure). A passive PointHandler only
//    ever sees the press, so this is a MouseArea that keeps the grab.
//  - A finger or palm arrives twice: as real touch points from the touchscreen
//    (device pt_mt), and as core-pointer mouse moves to the same position, which
//    look just like the pen's (same source; the buttons field is not reliable).
//    Those echoes are what made a resting palm pull the line to the palm.
//
// So a move counts as pen only if it is not on a point the touchscreen reports
// right now, and not a jump further than a pen moves between two samples (the
// pen sends ~500 samples a second). Presses synthesized from touch never draw.
// While the pen is down or was used in the last moment, `penNear` is true;
// PalmGuard uses it to ignore touches on buttons too.
//
// Set acceptTouch for the desktop preview (where all input is a mouse).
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
    property int rejected: 0

    property real maxJump: 120          // px between two pen samples; more is not the pen
    property real echoRadius: 40        // px around a touch point that is the touch's echo
    property int nearMs: 1500           // how long after the pen was seen it still counts as near
    property bool penNear: false

    preventStealing: true
    acceptedButtons: Qt.LeftButton
    hoverEnabled: true                  // pen hover (proximity) moves the core pointer too

    property point _last

    // Touch points, watched passively (they still reach buttons underneath).
    PointHandler {
        id: touch
        acceptedDevices: PointerDevice.TouchScreen
        acceptedPointerTypes: PointerDevice.AllPointerTypes
        grabPermissions: PointerHandler.ApprovesTakeOverByAnything
    }

    function _isTouchEcho(x, y) {
        if (acceptTouch || !touch.active) return false;
        const p = touch.point.position;
        return Math.abs(p.x - x) < echoRadius && Math.abs(p.y - y) < echoRadius;
    }

    function _seen() {
        penNear = true;
        nearTimer.restart();
    }

    Timer {
        id: nearTimer
        interval: pen.nearMs
        onTriggered: pen.penNear = pen.pressed
    }

    onPressed: (m) => {
        const isPen = m.source === Qt.MouseEventNotSynthesized && !_isTouchEcho(m.x, m.y);
        if (!isPen && !acceptTouch) { m.accepted = false; return; }
        moves = 0;
        rejected = 0;
        _last = Qt.point(m.x, m.y);
        _seen();
        if (debug) console.log("[remarkabit] pen down " + Math.round(m.x) + "," + Math.round(m.y));
        pen.down(m.x, m.y);
    }
    onPositionChanged: (m) => {
        if (!acceptTouch && (m.source !== Qt.MouseEventNotSynthesized || _isTouchEcho(m.x, m.y))) {
            if (pressed) rejected++;
            return;
        }
        if (!pressed) { _seen(); return; }      // hover: the pen is in proximity
        if (!acceptTouch && Math.abs(m.x - _last.x) + Math.abs(m.y - _last.y) > maxJump) {
            rejected++;
            return;
        }
        _last = Qt.point(m.x, m.y);
        _seen();
        moves++;
        pen.move(m.x, m.y);
    }
    onReleased: (m) => {
        if (debug) console.log("[remarkabit] pen up after " + moves + " moves, " + rejected + " rejected");
        _seen();
        pen.up();
    }
    onCanceled: {
        if (debug) console.log("[remarkabit] pen canceled after " + moves + " moves");
        pen.up();
    }
}
