// TapArea: a button's tap area that ignores touches while the pen is in use.
//
// Use instead of MouseArea in buttons. A tap from the touchscreen (a finger,
// or a palm resting while writing) does nothing while the pen is down, hovering,
// or was used in the last moment on any of the app's PenInputs (they register
// in PenState.js). Pen taps always work, and finger taps work when the pen is away.
import QtQuick
import "PenState.js" as PenState

MouseArea {
    id: area
    property bool debug: false
    signal tapped

    onClicked: (m) => {
        const touch = m.source !== Qt.MouseEventNotSynthesized || PenState.touchEcho(area, m.x, m.y);
        const near = PenState.near();
        if (debug) console.log("[remarkabit] tap src=" + m.source + " touch=" + touch + " penNear=" + near);
        if (touch && near) return;
        area.tapped();
    }
}
