// The maze's big, kid-sized button (black when selected).
import QtQuick
import "ink"

Rectangle {
    id: btn
    property string label
    property bool selected: false
    property int fontSize: 44
    signal tapped
    height: 120
    radius: 18
    border.width: 5
    border.color: "black"
    color: selected ? "black" : "white"
    Text {
        anchors.centerIn: parent
        text: btn.label
        color: btn.selected ? "white" : "black"
        font.pixelSize: btn.fontSize
        font.bold: true
    }
    // TapArea: a resting palm or finger can't press it while the pen is in use.
    TapArea { anchors.fill: parent; onTapped: btn.tapped() }
}
