// TapArea: a button's tap area that ignores touches while the pen is in use.
//
// Use instead of MouseArea in buttons, with `pen` set to the app's PenInput.
// A tap from the touchscreen (a finger, or a palm resting while writing) does
// nothing while pen.penNear (the pen is down, hovering, or was used in the last
// moment). Pen taps always work, and finger taps work when the pen is away.
import QtQuick

MouseArea {
    id: area
    property var pen: null
    property bool debug: false
    signal tapped

    function fromTouch(m) {
        if (m.source !== Qt.MouseEventNotSynthesized) return true;
        if (!pen) return false;
        const p = pen.mapFromItem(area, m.x, m.y);
        return pen._isTouchEcho(p.x, p.y);
    }
    onClicked: (m) => {
        const touch = fromTouch(m);
        if (debug) console.log("[remarkabit] tap src=" + m.source + " touch=" + touch + " penNear=" + (pen ? pen.penNear : "-"));
        if (touch && pen && pen.penNear) return;
        area.tapped();
    }
}
