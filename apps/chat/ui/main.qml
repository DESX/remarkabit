// Pen chat: write to one of the Claude Code tabs on the PC.
// Top: the agent's latest reply. Below: the writing area. Write, tap Send: the
// PC reads the handwriting, types it into the chosen tab, and the reply
// replaces the top block. AppLoad app for the reMarkable 2.
//
// Talks to the tablet's link agent on http://127.0.0.1:8896 (see
// link/cmd/rmlink-agent/apps.go), which forwards over the encrypted link.
import QtQuick
import "ink"
import "BuildInfo.js" as BuildInfo

Rectangle {
    id: root
    anchors.fill: parent
    color: "white"

    signal close
    function unloading() { gen++; }

    property bool debug: true
    readonly property string api: "http://127.0.0.1:8896/"

    // ---- state -------------------------------------------------------------
    property var tabs: []               // [{target, name, cwd, claude}]
    property string target: ""
    property string targetName: ""
    property string status: "Loading your agent tabs…"
    property bool busy: false           // reading the writing / sending
    property bool waiting: false        // waiting for the agent's reply
    property string replyText: ""
    property string youWrote: ""
    property int gen: 0                 // bumps on every send, so stale polls stop
    property int page: 0                // the reply page shown

    function call(name, body, done) {
        const x = new XMLHttpRequest();
        x.onreadystatechange = function () {
            if (x.readyState !== XMLHttpRequest.DONE) return;
            let r;
            try { r = JSON.parse(x.responseText); }
            catch (e) { r = { ok: false, error: x.status ? "HTTP " + x.status : "the tablet's link agent is not answering" }; }
            done(r);
        };
        x.open("POST", api + name);
        x.setRequestHeader("Content-Type", "application/json");
        x.send(JSON.stringify(body || {}));
    }

    function loadTabs() {
        status = "Loading your agent tabs…";
        call("chat.tabs", {}, function (r) {
            if (!r.ok) { status = "Can't reach the PC: " + r.error; return; }
            tabs = r.data.tabs || [];
            if (tabs.length === 0) { status = "No Claude tabs are open on the PC."; return; }
            // No default: a message should never land in a tab nobody chose. The
            // tab chosen last time counts as chosen if it is still open under the
            // same name (tmux reuses window ids).
            if (target && !tabs.some(t => t.target === target)) { target = ""; targetName = ""; }
            if (!target && store.item) {
                const last = store.item.get("target"), name = store.item.get("name");
                const t = tabs.find(t => t.target === last && t.name === name);
                if (t) { target = t.target; targetName = t.name; }
            }
            if (!busy && !waiting)
                status = target ? "Write below, then tap Send." : "Choose a tab at the top, then write below.";
        });
    }

    function pick(t) {
        target = t.target;
        targetName = t.name;
        picker.visible = false;
        if (store.item) { store.item.set("target", t.target); store.item.set("name", t.name); }
        if (!busy && !waiting) status = "Write below, then tap Send.";
    }

    function send() {
        if (!target || busy || !ink.strokeCount && !ink.hasStroke) return;
        const strokes = ink.strokes();
        const myGen = ++gen;
        busy = true;
        waiting = false;
        status = "Reading your writing…";
        if (debug) console.log("[remarkabit] chat send " + strokes.length + " strokes to " + target);
        call("chat.send", { target: target, strokes: strokes }, function (r) {
            if (myGen !== gen) return;
            busy = false;
            if (!r.ok) { status = "Not sent: " + r.error; return; }
            ink.clear();
            youWrote = r.data.text;
            status = targetName + " is working…";
            waiting = true;
            poll(myGen, target, r.data.text, r.data.since, "");
        });
    }

    function poll(myGen, tgt, sent, since, have) {
        call("chat.reply", { target: tgt, sent: sent, since: since, wait: 25, have: have }, function (r) {
            if (myGen !== gen) return;
            if (!r.ok) { status = "Lost the reply: " + r.error; waiting = false; return; }
            if (r.data.text && r.data.text !== have) {
                const first = replyText === "" || have === "";
                replyText = plain(r.data.text);
                if (first) page = 0;            // a new reply opens at its first page
            }
            if (r.data.state === "done") {
                waiting = false;
                status = "Reply from " + targetName + ". Write again below.";
            } else {
                poll(myGen, tgt, sent, since, r.data.text || have);
            }
        });
    }

    // Markdown read badly on paper: drop the symbols, keep the words.
    function plain(t) {
        return t.replace(/```[a-z]*\n?/g, "").replace(/\*\*|__|`/g, "").replace(/^#+\s*/gm, "")
                .replace(/^\s*[-*]\s+/gm, "• ").replace(/\[([^\]]+)\]\([^)]+\)/g, "$1");
    }

    Component.onCompleted: {
        console.log("[remarkabit] build " + BuildInfo.app + " " + BuildInfo.id + " size " + width + "x" + height);
        loadTabs();
    }

    // ---- buttons ---------------------------------------------------------------
    component BigButton: Rectangle {
        id: btn
        property string label
        property bool primary: false
        property bool enabledLook: true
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
            text: btn.label
            color: btn.primary && btn.enabledLook ? "white" : btn.enabledLook ? "black" : "#a0a0a0"
            font.pixelSize: 44
            font.bold: true
        }
        TapArea { anchors.fill: parent; debug: root.debug; onTapped: btn.tapped() }
    }

    Row {
        id: bar
        x: 40; y: 30
        spacing: 22
        BigButton {
            width: 1620 - 80 - 22 * 2 - 200 - 190
            label: root.targetName ? "To: " + root.targetName + "  ▾" : "Choose a tab  ▾"
            onTapped: { picker.visible = !picker.visible; if (picker.visible) root.loadTabs(); }
        }
        BigButton { width: 190; label: "Tabs"; onTapped: root.loadTabs() }
        BigButton { width: 200; label: "Close"; onTapped: root.close() }
    }

    // ---- the agent's latest reply ---------------------------------------------
    Rectangle {
        id: replyBox
        x: 40; y: bar.y + bar.height + 24
        width: parent.width - 80
        height: 900
        radius: 18
        border.width: 3
        border.color: "black"
        Text {
            id: you
            x: 30; y: 20
            width: parent.width - 60
            visible: root.youWrote !== ""
            text: "You: " + root.youWrote
            font.pixelSize: 30
            font.italic: true
            color: "#505050"
            elide: Text.ElideRight
            maximumLineCount: 2
            wrapMode: Text.WordWrap
        }
        // The reply, a page at a time: e-ink turns pages better than it scrolls.
        Item {
            id: pageView
            x: 30
            y: you.visible ? you.y + you.height + 20 : 30
            width: parent.width - 60
            height: parent.height - y - 90 - 16 - 10    // the page buttons' row is kept free
            clip: true
            readonly property real lineH: 54
            readonly property real pageH: Math.max(lineH, Math.floor(height / lineH) * lineH)
            readonly property int pages: Math.max(1, Math.ceil(replyBody.contentHeight / pageH - 0.001))
            Text {
                id: replyBody
                width: parent.width
                y: -Math.min(root.page, pageView.pages - 1) * pageView.pageH
                text: root.replyText !== "" ? root.replyText
                      : "Replies from your agent appear here.\n\nPick a tab at the top, write your message below, then tap Send."
                color: root.replyText !== "" ? "black" : "#707070"
                wrapMode: Text.WordWrap
                font.pixelSize: 40
                lineHeightMode: Text.FixedHeight
                lineHeight: pageView.lineH
            }
        }
        Row {
            id: pager
            visible: pageView.pages > 1
            anchors.right: parent.right
            anchors.bottom: parent.bottom
            anchors.margins: 16
            spacing: 20
            Text {
                anchors.verticalCenter: parent.verticalCenter
                text: "Page " + (Math.min(root.page, pageView.pages - 1) + 1) + " of " + pageView.pages
                font.pixelSize: 32
            }
            BigButton {
                objectName: "pagePrev"
                width: 150; height: 90
                label: "◀"
                enabledLook: root.page > 0
                onTapped: root.page = Math.max(0, root.page - 1)
            }
            BigButton {
                objectName: "pageNext"
                width: 150; height: 90
                label: "▶"
                enabledLook: root.page < pageView.pages - 1
                onTapped: root.page = Math.min(pageView.pages - 1, root.page + 1)
            }
        }
    }

    Text {
        id: statusLine
        x: 40; y: replyBox.y + replyBox.height + 14
        width: parent.width - 80
        text: root.status
        font.pixelSize: 32
        elide: Text.ElideRight
    }

    // ---- writing area -------------------------------------------------------------
    Rectangle {
        id: pad
        x: 40; y: statusLine.y + statusLine.height + 14
        width: parent.width - 80
        height: parent.height - y - 40 - 120 - 24
        border.width: 3
        border.color: "black"
        radius: 18
        clip: true
        Repeater {          // faint lines to write on
            model: Math.max(0, Math.floor(pad.height / 130))
            Rectangle { x: 30; width: pad.width - 60; y: 130 * (index + 1) - 10; height: 2; color: "#c8c8c8" }
        }
        InkLayer {
            id: ink
            objectName: "ink"
            anchors.fill: parent
            thickness: 5
            minStep: 2
        }
        PenInput {
            id: penInput
            anchors.fill: parent
            debug: root.debug
            nearMs: 1000                // finger taps on buttons work 1 s after the pen lifts
            onDown: (x, y) => ink.begin(x, y)
            onMove: (x, y) => ink.add(x, y)
            onUp: ink.end()
        }
    }

    Row {
        x: 40; y: parent.height - 40 - 120
        spacing: 40
        BigButton {
            width: 500
            label: "Clear"
            enabledLook: ink.strokeCount > 0 || ink.hasStroke
            onTapped: ink.clear()
        }
        BigButton {
            width: 1620 - 80 - 40 - 500
            primary: true
            label: root.busy ? "Reading…" : "Send"
            enabledLook: !root.busy && root.target !== "" && (ink.strokeCount > 0 || ink.hasStroke)
            onTapped: root.send()
        }
    }

    // ---- tab picker -----------------------------------------------------------------
    Rectangle {
        id: picker
        visible: false
        x: 40; y: bar.y + bar.height + 10
        width: parent.width - 80
        height: Math.min(parent.height - y - 40, list.height + 60)
        radius: 18
        border.width: 5
        color: "white"
        Column {
            id: list
            x: 30; y: 30
            spacing: 18
            Repeater {
                model: root.tabs
                BigButton {
                    required property var modelData
                    width: picker.width - 60
                    primary: modelData.target === root.target
                    label: modelData.name + "   ·   " + modelData.cwd.replace(/^\/home\/[^/]+/, "~")
                    onTapped: root.pick(modelData)
                }
            }
            Text { visible: root.tabs.length === 0; text: "No Claude tabs found."; font.pixelSize: 40 }
        }
    }


    Loader { id: store; source: "Store.qml" }

    Text {
        visible: root.debug
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        anchors.margins: 6
        font.pixelSize: 18
        color: "#808080"
        text: "build " + BuildInfo.id
    }
}
