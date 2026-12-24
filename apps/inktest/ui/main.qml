// Ink test: diagnostics for pen input and e-ink rendering (used by make ink-test).
// - Top half: a timer draws fixed strokes with no input, left in fast (UFast)
//   mode, right in Content mode, to test rendering on its own.
// - Bottom half: a MouseArea logs every pen/mouse event and draws ink.
import QtQuick
import "ink"
import "BuildInfo.js" as BuildInfo

Rectangle {
    id: root
    anchors.fill: parent
    color: "white"
    signal close
    function unloading() {}

    Component.onCompleted: console.log("[remarkabit] build " + BuildInfo.app + " " + BuildInfo.id +
                                       " size " + width + "x" + height)

    Text { x: 20; y: 10; font.pixelSize: 28; text: "ink test " + BuildInfo.id }
    Rectangle {
        x: parent.width - 220; y: 0; width: 220; height: 90; border.width: 4
        Text { anchors.centerIn: parent; font.pixelSize: 36; text: "Close" }
        MouseArea { anchors.fill: parent; onClicked: root.close() }
    }

    InkLayer { id: fastInk; x: 0; y: 100; width: parent.width / 2; height: 700; thickness: 12; fast: true }
    InkLayer { id: slowInk; x: parent.width / 2; y: 100; width: parent.width / 2; height: 700; thickness: 12; fast: false }
    Timer {
        property int i: 0
        interval: 20; repeat: true; running: true
        onTriggered: {
            const t = i / 60, w = fastInk.width;
            const x = 60 + t * (w - 120), y = 350 + 200 * Math.sin(t * 6.28);
            if (i === 0) { fastInk.begin(x, y); slowInk.begin(x, y); }
            else { fastInk.add(x, y); slowInk.add(x, y); }
            if (++i > 60) { running = false; console.log("[remarkabit] timer strokes done fast=" + fastInk.count + " slow=" + slowInk.count); }
        }
    }

    Rectangle { x: 0; y: 810; width: parent.width; height: 3; color: "black" }
    InkLayer { id: penInk; x: 0; y: 820; width: parent.width; height: parent.height - 820; thickness: 10 }
    MouseArea {
        anchors.fill: penInk
        preventStealing: true
        property int moves: 0
        onPressed: (m) => {
            moves = 0;
            console.log("[remarkabit] ma press " + Math.round(m.x) + "," + Math.round(m.y) + " src=" + m.source + " buttons=" + m.buttons);
            penInk.end(); penInk.begin(m.x, m.y);
        }
        onPositionChanged: (m) => {
            moves++;
            if (moves % 20 === 1) console.log("[remarkabit] ma move " + Math.round(m.x) + "," + Math.round(m.y));
            penInk.add(m.x, m.y);
        }
        onReleased: (m) => console.log("[remarkabit] ma release " + Math.round(m.x) + "," + Math.round(m.y) + " after " + moves + " moves, ink " + penInk.count)
        onCanceled: console.log("[remarkabit] ma canceled after " + moves)
    }
}
