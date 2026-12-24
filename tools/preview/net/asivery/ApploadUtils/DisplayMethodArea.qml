// Desktop stand-in for AppLoad's DisplayMethodArea (e-ink refresh hint).
import QtQuick
Item {
    enum Method { UFast, Fast, Animate, Content, UI }
    property int displayMethod: DisplayMethodArea.Content
}
