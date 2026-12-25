// QuestionCard: a question from a Claude Code tab (a permission prompt), for
// pen chat and Diagram. The whole question is shown, a page at a time (◀ ▶;
// e-ink turns pages better than it scrolls), and every choice shows its whole
// label. Choices are offered only when the bridge sent the whole question
// (question.whole); otherwise the person is told to answer it on the PC.
//
// question: {id, text, options: [{n, label}], whole}; answer(n) is emitted for
// a tapped choice. The app sends chat.answer {target, n, id}.
import QtQuick
import "../ink"

Rectangle {
    id: card
    objectName: "questionCard"
    property var question: null
    property real minHeight: 0
    property real maxHeight: 1400
    property string message: ""         // a line under the choices (the app's status)
    property bool debug: false
    signal answer(int n)

    readonly property bool whole: !!question && question.whole === true
    readonly property var options: whole && question.options ? question.options : []
    property int page: 0
    property string _shownId: ""
    onQuestionChanged: {
        const id = question ? String(question.id || question.text) : "";
        if (id !== _shownId) { _shownId = id; page = 0; }
    }

    visible: question !== null
    radius: 18
    border.width: 6
    color: "white"

    readonly property real pad: 30
    readonly property real lineH: 48
    readonly property real fullH: body.contentHeight
    // Everything but the question text: margins, choices, notice, message.
    readonly property real fixedH: pad + 20 + below.height + pad
    readonly property bool fits: fullH + fixedH <= maxHeight
    readonly property real pagerH: fits ? 0 : 110
    height: Math.min(maxHeight, Math.max(minHeight, fixedH + pagerH + fullH))

    MouseArea { anchors.fill: parent }     // nothing underneath takes taps

    Item {
        id: textView
        objectName: "questionText"
        x: card.pad; y: card.pad
        width: card.width - 2 * card.pad
        height: Math.max(card.lineH, card.height - card.fixedH - card.pagerH)
        clip: true
        readonly property real pageH: Math.max(card.lineH, Math.floor(height / card.lineH) * card.lineH)
        readonly property int pages: Math.max(1, Math.ceil(card.fullH / pageH - 0.001))
        Text {
            id: body
            width: parent.width
            y: -Math.min(card.page, textView.pages - 1) * textView.pageH
            text: card.question ? String(card.question.text || "") : ""
            wrapMode: Text.WrapAtWordBoundaryOrAnywhere
            font.pixelSize: 36
            font.bold: true
            lineHeightMode: Text.FixedHeight
            lineHeight: card.lineH
        }
    }

    Row {
        id: pager
        visible: textView.pages > 1
        anchors.right: parent.right
        anchors.rightMargin: card.pad
        y: textView.y + textView.height + 10
        spacing: 20
        Text {
            objectName: "questionPage"
            anchors.verticalCenter: parent.verticalCenter
            text: "Page " + (Math.min(card.page, textView.pages - 1) + 1) + " of " + textView.pages
            font.pixelSize: 32
        }
        CardButton {
            objectName: "questionPrev"
            width: 150; height: 90
            label: "◀"
            enabledLook: card.page > 0
            onTapped: card.page = Math.max(0, card.page - 1)
        }
        CardButton {
            objectName: "questionNext"
            width: 150; height: 90
            label: "▶"
            enabledLook: card.page < textView.pages - 1
            onTapped: card.page = Math.min(textView.pages - 1, card.page + 1)
        }
    }

    Column {
        id: below
        x: card.pad
        y: textView.y + textView.height + card.pagerH + 20
        width: card.width - 2 * card.pad
        spacing: 18
        Text {
            visible: !!card.question && !card.whole
            width: parent.width
            text: "This question could not be shown whole here: answer it on the PC."
            wrapMode: Text.WordWrap
            font.pixelSize: 34
            font.italic: true
        }
        Repeater {
            model: card.options
            CardButton {
                required property var modelData
                objectName: "answer" + modelData.n
                width: parent.width
                fontSize: 36
                label: modelData.n + ".  " + modelData.label
                onTapped: card.answer(modelData.n)
            }
        }
        Text {
            visible: card.message !== ""
            width: parent.width
            text: card.message
            wrapMode: Text.WordWrap
            font.pixelSize: 30
            font.italic: true
        }
    }

    // A button that grows to show its whole label.
    component CardButton: Rectangle {
        id: btn
        property string label
        property bool enabledLook: true
        property int fontSize: 44
        signal tapped
        height: Math.max(100, caption.implicitHeight + 36)
        radius: 18
        border.width: 5
        border.color: enabledLook ? "black" : "#a0a0a0"
        color: "white"
        Text {
            id: caption
            anchors.centerIn: parent
            width: parent.width - 30
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.WrapAtWordBoundaryOrAnywhere
            text: btn.label
            color: btn.enabledLook ? "black" : "#a0a0a0"
            font.pixelSize: btn.fontSize
            font.bold: true
        }
        TapArea { anchors.fill: parent; debug: card.debug; onTapped: btn.tapped() }
    }
}
