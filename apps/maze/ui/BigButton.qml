// The maze's big, kid-sized button (black when selected).
import QtQuick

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
    MouseArea { anchors.fill: parent; onClicked: btn.tapped() }
}
