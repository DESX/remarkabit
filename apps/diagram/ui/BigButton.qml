// A big e-ink button; TapArea keeps a resting palm from pressing it.
import QtQuick
import "ink"

Rectangle {
    id: btn
    property string label
    property bool primary: false
    property bool enabledLook: true
    property int fontSize: 44
    property bool wrap: false           // up to two lines, for long labels
    property bool debug: false
    signal tapped
    height: 120
    radius: 18
    border.width: 5
    border.color: enabledLook ? "black" : "#a0a0a0"
    color: primary && enabledLook ? "black" : "white"
    Text {
        anchors.centerIn: parent
        width: parent.width - 30
        horizontalAlignment: Text.AlignHCenter
        elide: Text.ElideRight
        wrapMode: btn.wrap ? Text.WordWrap : Text.NoWrap
        maximumLineCount: btn.wrap ? 2 : 1
        text: btn.label
        color: btn.primary && btn.enabledLook ? "white" : btn.enabledLook ? "black" : "#a0a0a0"
        font.pixelSize: btn.fontSize
        font.bold: true
    }
    TapArea { anchors.fill: parent; debug: btn.debug; onTapped: btn.tapped() }
}
