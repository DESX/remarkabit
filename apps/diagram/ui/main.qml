// Diagram: one diagram that the person and a Claude Code agent edit together.
// The board shows the shared diagram (docs/diagram-format.md), kept on the PC
// by the bridge and edited by the agent directly. Here the pen draws (Pen),
// drags any item, the agent's included (Move), or wipes items away (Erase).
// Write a note in the pad below and tap Ask: the agent gets the note with the
// diagram, changes it, and the board follows. AppLoad app for the reMarkable 2.
import QtQuick
import "ink"
import "Geo.js" as Geo
import "BuildInfo.js" as BuildInfo

Rectangle {
    id: root
    anchors.fill: parent
    color: "white"

    signal close
    function unloading() { alive = false; gen++; }

    property bool alive: true
    property bool debug: true
    property string api: "http://127.0.0.1:8896/"   // the link agent (tests point it elsewhere)

    // ---- diagram state ----------------------------------------------------------
    property string tool: "pen"         // pen, move, erase
    property string rev: ""
    property string docError: ""        // the agent's last edit did not parse
    property var held: null             // a remote update held while an item is dragged
    property int seq: 0

    // ---- agent state (as in pen chat) ---------------------------------------------
    property var tabs: []
    property string target: ""
    property string targetName: ""
    property string status: "Loading the diagram…"
    property bool busy: false
    property bool waiting: false
    property string replyText: ""
    property var question: null
    property var pollArgs: null
    property int gen: 0

    ListModel { id: items }             // {iid, json}: the diagram's items, in drawing order

    // What connectors see: find(id) gives an item as it is drawn now (a dragged
    // item at its dragged place); rev bumps whenever any item changes or moves.
    QtObject {
        id: boardWorld
        property int rev: 0
        function find(id) {
            for (let i = 0; i < items.count; i++) {
                if (items.get(i).iid !== id) continue;
                const it = root.itemAt(i);
                if (i === drag.index) {
                    const s = shapes.itemAt(i);
                    if (s && (s.dx || s.dy)) return Geo.shifted(it, s.dx, s.dy);
                }
                return it;
            }
            return null;
        }
    }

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

    // Bring the model in line with doc, touching only items that changed, so the
    // e-ink repaints only those.
    function applyDoc(doc) {
        if (drag.index >= 0) { held = doc; return; }
        const want = (doc && doc.items) || [];
        const ids = {};
        for (const it of want) ids[String(it.id)] = true;
        for (let i = items.count - 1; i >= 0; i--)
            if (!ids[items.get(i).iid]) items.remove(i);
        for (let k = 0; k < want.length; k++) {
            const id = String(want[k].id), js = JSON.stringify(want[k]);
            let j = -1;
            for (let i = k; i < items.count; i++) if (items.get(i).iid === id) { j = i; break; }
            if (j < 0) items.insert(k, { iid: id, json: js });
            else {
                if (j !== k) items.move(j, k, 1);
                if (items.get(k).json !== js) items.setProperty(k, "json", js);
            }
        }
        boardWorld.rev++;
        if (debug) console.log("[remarkabit] diagram " + items.count + " items rev " + rev);
    }

    function itemAt(i) { try { return JSON.parse(items.get(i).json); } catch (e) { return {}; } }

    // Follow the shared diagram: a long poll that returns when it changes.
    function watch() {
        if (!alive) return;
        call("diagram.get", { rev: rev, wait: 25 }, function (r) {
            if (!alive) return;
            if (!r.ok) {
                status = "Can't reach the diagram on the PC: " + r.error;
                retry.start();
                return;
            }
            if (r.data.rev !== rev) { rev = r.data.rev; applyDoc(r.data.doc); }
            docError = r.data.error || "";
            if (status.indexOf("Can't reach") === 0 || status === "Loading the diagram…")
                status = target ? "Draw, or write a note below and tap Ask." : "Choose a tab at the top to ask an agent.";
            watch();
        });
    }
    Timer { id: retry; interval: 3000; onTriggered: root.watch() }

    function edit(ops, done) {
        call("diagram.edit", { ops: ops }, function (r) {
            if (!r.ok) { status = "Not saved: " + r.error; if (done) done(false); return; }
            rev = r.data.rev;
            applyDoc(r.data.doc);
            if (done) done(true);
        });
    }

    function newId() { seq++; return "u" + Date.now().toString(36) + seq; }

    // ---- the pen on the board -----------------------------------------------------
    // Pen strokes stay in the live ink layer until the pen has rested a moment
    // (palm rejection may still revise them), then become diagram items.
    function commitInk(done) {
        commitTimer.stop();
        const strokes = live.strokes().filter(s => s.length >= 2);
        if (strokes.length === 0) { if (done) done(); return; }
        const ops = [];
        for (const s of strokes) {
            const it = { id: newId(), by: "user", kind: "stroke", pts: Geo.simplify(s, 0.75), lw: 5 };
            items.append({ iid: it.id, json: JSON.stringify(it) });
            ops.push({ op: "add", item: it });
        }
        live.clear(true);               // the items now draw the same ink
        edit(ops, function () { if (done) done(); });
    }
    Timer { id: commitTimer; interval: 1100; onTriggered: if (!boardPen.penIsDown) root.commitInk() }

    QtObject {
        id: drag
        property int index: -1
        property real sx: 0
        property real sy: 0
        property var erased: []
    }

    function topHit(x, y) {
        for (let i = items.count - 1; i >= 0; i--)
            if (Geo.hit(itemAt(i), x, y, 16, boardWorld.find)) return i;
        return -1;
    }

    function penDown(x, y) {
        if (tool === "pen") { commitTimer.stop(); live.begin(x, y); return; }
        if (tool === "move") {
            drag.index = topHit(x, y);
            drag.sx = x; drag.sy = y;
            if (drag.index >= 0) shapes.itemAt(drag.index).selected = true;
            return;
        }
        drag.erased = [];
        eraseAt(x, y);
    }
    function penMove(x, y) {
        if (tool === "pen") { live.add(x, y); return; }
        if (tool === "move") {
            if (drag.index < 0) return;
            const s = shapes.itemAt(drag.index);
            s.dx = x - drag.sx; s.dy = y - drag.sy;
            boardWorld.rev++;                // attached connectors follow
            return;
        }
        eraseAt(x, y);
    }
    function penUp() {
        if (tool === "pen") { live.end(); commitTimer.restart(); return; }
        if (tool === "move") {
            const i = drag.index;
            drag.index = -1;
            if (i < 0) return;
            const s = shapes.itemAt(i), dx = s.dx, dy = s.dy;
            s.selected = false;
            const moved = Geo.shifted(itemAt(i), dx, dy);
            items.setProperty(i, "json", JSON.stringify(moved));
            s.dx = 0; s.dy = 0;
            boardWorld.rev++;
            const id = items.get(i).iid;
            if (Math.abs(dx) + Math.abs(dy) >= 1) edit([{ op: "move", id: id, dx: dx, dy: dy }]);
            if (held) { const d = held; held = null; applyDoc(d); }
            return;
        }
        if (drag.erased.length) edit(drag.erased.map(id => ({ op: "delete", id: id })));
        drag.erased = [];
    }
    function eraseAt(x, y) {
        const i = topHit(x, y);
        if (i < 0) return;
        drag.erased.push(items.get(i).iid);
        items.remove(i);
        boardWorld.rev++;
        live.cleanRefresh();            // wipe the e-ink cleanly where it was
    }

    function setTool(t) { if (live.strokeCount || live.hasStroke) commitInk(); tool = t; }

    // ---- asking the agent ----------------------------------------------------------
    function loadTabs() {
        call("chat.tabs", {}, function (r) {
            if (!r.ok) { status = "Can't reach the PC: " + r.error; return; }
            tabs = r.data.tabs || [];
            if (target && !tabs.some(t => t.target === target)) { target = ""; targetName = ""; }
            if (!target && store.item) {
                const last = store.item.get("target"), name = store.item.get("name");
                const t = tabs.find(t => t.target === last && t.name === name);
                if (t) { target = t.target; targetName = t.name; }
            }
        });
    }
    function pick(t) {
        target = t.target; targetName = t.name;
        picker.visible = false;
        if (store.item) { store.item.set("target", t.target); store.item.set("name", t.name); }
        if (!busy && !waiting) status = "Draw, or write a note below and tap Ask.";
    }

    function ask() {
        if (!target || busy || !(note.strokeCount || note.hasStroke)) return;
        const strokes = note.strokes();
        const myGen = ++gen;
        busy = true;
        question = null;
        status = "Reading your note…";
        commitInk(function () {         // the agent must see the latest drawing
            call("diagram.ask", { target: target, strokes: strokes }, function (r) {
                if (myGen !== gen) return;
                busy = false;
                if (!r.ok) { status = "Not sent: " + r.error; return; }
                note.clear();
                replyText = "You: " + (r.data.shown || r.data.text);
                status = targetName + " is working…";
                waiting = true;
                poll(myGen, target, r.data.text, r.data.since, "");
            });
        });
    }

    function poll(myGen, tgt, sent, since, have) {
        pollArgs = [myGen, tgt, sent, since];
        const asked = question ? question.text : "";
        call("chat.reply", { target: tgt, sent: sent, since: since, wait: 25, have: have, asked: asked }, function (r) {
            if (myGen !== gen) return;
            if (!r.ok) { status = "Lost the reply: " + r.error; waiting = false; return; }
            if (r.data.state === "asking" && r.data.question) {
                question = r.data.question;
                status = targetName + " is asking you:";
            } else if (question) {
                question = null;
                status = targetName + " is working…";
            }
            if (r.data.text && r.data.text !== have) replyText = plain(r.data.text);
            if (r.data.state === "done") {
                waiting = false;
                const dg = r.data.diagram;
                status = dg && dg.error ? "The agent's drawing did not work: " + dg.error
                       : dg && dg.applied ? targetName + " changed the diagram. Undo puts it back."
                       : "Reply from " + targetName + ".";
            } else {
                poll(myGen, tgt, sent, since, r.data.text || have);
            }
        });
    }

    function answer(n) {
        if (!question || !pollArgs) return;
        const q = question;
        status = "Answering…";
        call("chat.answer", { target: pollArgs[1], n: n, question: q.text }, function (r) {
            if (!r.ok) { status = "Not answered: " + r.error; return; }
            if (question === q) question = null;
            status = targetName + " is working…";
        });
    }

    function plain(t) {
        return t.replace(/```[a-z]*\n?/g, "").replace(/\*\*|__|`/g, "").replace(/^#+\s*/gm, "")
                .replace(/^\s*[-*]\s+/gm, "• ").replace(/\[([^\]]+)\]\([^)]+\)/g, "$1");
    }

    function undo() {
        commitInk(function () {
            call("diagram.undo", {}, function (r) {
                if (!r.ok) { status = r.error === "nothing to undo" ? "Nothing to undo." : "Not undone: " + r.error; return; }
                live.cleanRefresh();
                rev = r.data.rev;
                applyDoc(r.data.doc);
                status = "Undone.";
            });
        });
    }

    property bool confirmNew: false
    Timer { id: confirmTimer; interval: 3000; onTriggered: root.confirmNew = false }
    function startNew() {
        if (!confirmNew) { confirmNew = true; confirmTimer.restart(); return; }
        confirmNew = false;
        live.clear(true);
        call("diagram.new", {}, function (r) {
            if (!r.ok) { status = "No new diagram: " + r.error; return; }
            live.cleanRefresh();
            rev = r.data.rev;
            applyDoc(r.data.doc);
            status = "A new, empty diagram. The last one is archived on the PC.";
        });
    }

    Component.onCompleted: {
        console.log("[remarkabit] build " + BuildInfo.app + " " + BuildInfo.id + " size " + width + "x" + height);
        watch();
        loadTabs();
    }

    // ---- top bar -------------------------------------------------------------------
    Row {
        id: bar
        x: 40; y: 30
        spacing: 16
        BigButton { objectName: "toolPen"; width: 150; label: "Pen"; primary: root.tool === "pen"; onTapped: root.setTool("pen") }
        BigButton { objectName: "toolMove"; width: 170; label: "Move"; primary: root.tool === "move"; onTapped: root.setTool("move") }
        BigButton { objectName: "toolErase"; width: 170; label: "Erase"; primary: root.tool === "erase"; onTapped: root.setTool("erase") }
        BigButton { objectName: "undo"; width: 170; label: "Undo"; onTapped: root.undo() }
        BigButton { objectName: "newDiagram"; width: 150; label: root.confirmNew ? "Sure?" : "New"; primary: root.confirmNew; onTapped: root.startNew() }
        BigButton {
            width: 1540 - 16 * 6 - 150 - 170 - 170 - 170 - 150 - 170
            fontSize: 38
            label: root.targetName ? "To: " + root.targetName + " ▾" : "Choose a tab ▾"
            onTapped: { picker.visible = !picker.visible; if (picker.visible) root.loadTabs(); }
        }
        BigButton { width: 170; label: "Close"; onTapped: root.close() }
    }

    // ---- the board ---------------------------------------------------------------
    Rectangle {
        id: board
        objectName: "board"
        x: 40; y: 170
        width: 1540; height: 1500
        border.width: 3
        border.color: "#909090"
        clip: true
        Repeater {
            id: shapes
            model: items
            Shape { json: model.json; world: boardWorld }
        }
        InkLayer {
            id: live
            objectName: "ink"
            anchors.fill: parent
            thickness: 5
            minStep: 2
        }
        PenInput {
            id: boardPen
            anchors.fill: parent
            debug: root.debug
            onDown: (x, y) => root.penDown(x, y)
            onMove: (x, y) => root.penMove(x, y)
            onUp: root.penUp()
        }
        Text {
            visible: items.count === 0 && !live.hasStroke && live.strokeCount === 0
            anchors.centerIn: parent
            width: parent.width - 200
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.WordWrap
            color: "#909090"
            font.pixelSize: 40
            text: "Draw here. Write a note below and tap Ask, and the agent draws with you.\nMove drags anything, Erase wipes it."
        }
    }

    // ---- status, the agent's reply, the note pad ---------------------------------------
    Text {
        id: statusLine
        x: 40; y: board.y + board.height + 8
        width: 1540
        text: root.docError ? "The agent's last change did not work: " + root.docError : root.status
        font.pixelSize: 30
        font.italic: true
        elide: Text.ElideRight
    }
    Text {
        id: replyLine
        x: 40; y: statusLine.y + 38
        width: 1540
        text: root.replyText
        font.pixelSize: 32
        wrapMode: Text.WordWrap
        maximumLineCount: 2
        elide: Text.ElideRight
        TapArea { anchors.fill: parent; onTapped: if (root.replyText) replyView.visible = true }
    }
    Rectangle {
        id: pad
        x: 40; y: 1806
        width: 1180; height: 314
        radius: 18
        border.width: 3
        border.color: "black"
        clip: true
        Text {
            visible: !note.hasStroke && note.strokeCount === 0
            anchors.centerIn: parent
            text: "Write a note to the agent here"
            color: "#a0a0a0"
            font.pixelSize: 36
        }
        InkLayer { id: note; anchors.fill: parent; thickness: 5; minStep: 2 }
        PenInput {
            anchors.fill: parent
            debug: root.debug
            onDown: (x, y) => note.begin(x, y)
            onMove: (x, y) => note.add(x, y)
            onUp: note.end()
        }
    }
    BigButton {
        x: 1240; y: 1806
        width: 340; height: 150
        primary: true
        label: root.busy ? "Reading…" : "Ask"
        enabledLook: !root.busy && root.target !== "" && (note.strokeCount > 0 || note.hasStroke)
        onTapped: root.ask()
    }
    BigButton {
        x: 1240; y: 1970
        width: 340; height: 150
        label: "Clear"
        enabledLook: note.strokeCount > 0 || note.hasStroke
        onTapped: note.clear()
    }

    // ---- a question from the tab (permission prompt) ---------------------------------
    Rectangle {
        id: questionCard
        visible: root.question !== null
        x: 140; y: 500
        width: 1340
        height: questionColumn.height + 60
        radius: 18
        border.width: 6
        color: "white"
        MouseArea { anchors.fill: parent }
        Column {
            id: questionColumn
            x: 30; y: 30
            width: parent.width - 60
            spacing: 18
            Text {
                width: parent.width
                text: root.question ? root.question.text : ""
                wrapMode: Text.WrapAnywhere
                maximumLineCount: 6
                elide: Text.ElideRight
                font.pixelSize: 38
                font.bold: true
            }
            Repeater {
                model: root.question ? root.question.options : []
                BigButton {
                    required property var modelData
                    width: parent.width
                    height: 110
                    fontSize: 36
                    wrap: true
                    label: modelData.n + ".  " + modelData.label
                    onTapped: root.answer(modelData.n)
                }
            }
        }
    }

    // ---- the whole reply -----------------------------------------------------------
    Rectangle {
        id: replyView
        visible: false
        anchors.fill: parent
        color: "white"
        MouseArea { anchors.fill: parent }
        BigButton { x: 1620 - 40 - 200; y: 30; width: 200; label: "Back"; onTapped: replyView.visible = false }
        Text {
            x: 40; y: 180
            width: 1540; height: 2160 - 180 - 40
            text: root.replyText
            wrapMode: Text.WordWrap
            font.pixelSize: 40
            fontSizeMode: Text.Fit
            minimumPixelSize: 24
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
        MouseArea { anchors.fill: parent }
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
