// Review sheet: decide on an agent's numbered findings by pen.
// Each finding is a block with a wide margin. A tick (do it), a cross (drop
// it), a circle (ask me) or a short note in the margin belongs to the finding
// it stands beside. Done shows what was understood, to correct; Send returns
// the decisions to the PC, which writes them to a file and does nothing else.
// AppLoad app for the reMarkable 2. How it works: docs/review-sheet.md.
//
// Talks to the tablet's link agent on http://127.0.0.1:8896 (see
// link/cmd/rmlink-agent/apps.go), which forwards over the encrypted link.
import QtQuick
import "ink"
import "Sheet.js" as Sheet
import "BuildInfo.js" as BuildInfo

Rectangle {
    id: root
    anchors.fill: parent
    color: "white"

    signal close
    function unloading() { stash(); saveDraft(); }

    property bool debug: true
    property string api: "http://127.0.0.1:8896/"   // the link agent (tests point it elsewhere)

    // ---- state -------------------------------------------------------------
    property string view: "list"        // list, sheet, check
    property string status: ""
    property var reviews: []            // from the PC
    property int skipped: 0
    property var drafts: []             // reviews with marks not sent yet [{id, title, name, findings, at}]
    property int listPage: 0
    property bool opening: false

    property var sheet: null            // the open review: {id, title, findings, intro, rest, sent}
    property var pages: []              // Sheet.layout's
    property int page: 0
    // The marks: finding index -> [strokes of part 0, of part 1, ...], each
    // stroke in its block's coordinates, so it stays with its finding.
    property var inks: ({})
    property var reads: ({})            // index -> {key, mark, note, by, failed}: what the PC read
    property var choices: ({})          // index -> {key, decision}: what the person tapped instead
    property var rows: []               // the check page's rows, all findings
    property int checkPage: 0
    property int reading: 0             // marks being read
    property bool sending: false
    property string sendRid: ""         // the same decisions are sent under the same id
    property string sendKey: ""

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

    // ---- kept on the tablet --------------------------------------------------
    function storeGet(key) {
        if (!store.item) return null;
        try { const v = store.item.get(key); return v ? JSON.parse(v) : null; } catch (e) { return null; }
    }
    function storeSet(key, v) { if (store.item) store.item.set(key, v === null ? "" : JSON.stringify(v)); }
    function saveDraft() {
        draftTimer.stop();
        if (!sheet) return;
        const has = touched();
        storeSet("draft_" + sheet.id, has ? { inks: inks, reads: reads, choices: choices, page: page } : null);
        const rest = drafts.filter(d => d.id !== sheet.id);
        if (has) rest.unshift({ id: sheet.id, title: sheet.title, name: sheet.name, findings: sheet.findings.length, at: Date.now() });
        drafts = rest;
        storeSet("drafts", rest);
    }
    // A moment after the pen lifts, not at every stroke (a word is many).
    Timer { id: draftTimer; interval: 1200; onTriggered: if (penInput.penIsDown) restart(); else { root.stash(); root.saveDraft(); } }

    // ---- the list ------------------------------------------------------------
    function loadList() {
        if (!status) status = "Loading the reviews…";
        call("review.list", {}, function (r) {
            if (!r.ok) { if (view === "list") status = "Can't reach the PC: " + r.error; return; }
            reviews = r.data.reviews || [];
            skipped = r.data.skipped || 0;
            if (view === "list" && (status.startsWith("Loading") || status.startsWith("Can't")))
                status = reviews.length ? "Tap a review to open it." : "No reviews with numbered findings on the PC.";
        });
    }
    // The PC's reviews, after marks not sent on a review that has changed or gone there since.
    readonly property var listRows: {
        const here = {}, marked = {};
        for (const r of reviews) here[r.id] = true;
        for (const d of drafts) marked[d.id] = true;
        const old = drafts.filter(d => !here[d.id]).map(d => ({ id: d.id, title: d.title, name: d.name || "", sub: d.findings + " findings   ·   marks not sent yet" + (reviews.length ? " (an earlier version)" : "") }));
        return old.concat(reviews.map(r => ({ id: r.id, title: r.title, name: r.name || "",
            sub: r.findings + (r.findings === 1 ? " finding" : " findings") + "   ·   " + Qt.formatDateTime(new Date(r.time), "d MMM HH:mm") +
                 (marked[r.id] ? "   ·   marks not sent yet" : r.decided ? "   ·   decided" : "") })));
    }

    function open(id) {
        if (opening) return;
        opening = true;
        status = "Opening…";
        call("review.get", { id: id }, function (r) {
            opening = false;
            if (!r.ok) { status = "Could not open it: " + r.error; return; }
            storeSet("open", r.data);           // reopening the app needs no link
            show(r.data);
        });
    }
    function show(s) {
        const d = storeGet("draft_" + s.id) || {};
        ink.clear();
        _loaded = {};
        pages = [];
        inks = d.inks || {};
        reads = d.reads || {};
        choices = d.choices || {};
        rows = [];
        checkPage = 0;
        sheet = s;
        pages = Sheet.layout(s, countLines, { pageH: content.height, lineH: lineH, pad: blockPad, minH: 260, sectionH: 50 });
        page = Math.max(0, Math.min(d.page || 0, pages.length - 1));
        view = "sheet";
        status = "";
        loadPage();
    }
    function toList() {
        stash(); saveDraft();
        storeSet("open", null);
        sheet = null;
        view = "list";
        status = "";
        loadList();
    }

    // ---- the page's ink ---------------------------------------------------------
    // On the page the strokes are one InkLayer; in `inks` they belong to their
    // findings. A stroke that came from `inks` goes back as it was.
    property var _loaded: ({})          // InkLayer stroke id -> the stroke in `inks`
    function loadPage() {
        ink.clear();
        _loaded = {};
        const p = pages[page];
        if (!p) return;
        for (const b of p.blocks) {
            if (b.index === 0) continue;
            for (const st of (inks[b.index] || [])[b.part] || []) {
                ink.addStrokes([Sheet.shifted(st, b.y)]);
                const ids = ink.strokeIds();
                _loaded[ids[ids.length - 1]] = st;
            }
        }
    }
    function stash() {
        const p = sheet && pages[page];
        if (!p) return;
        const all = ink.strokes(), ids = ink.strokeIds();
        const fresh = {};
        for (const b of p.blocks) if (b.index > 0) fresh[b.index + "/" + b.part] = [];
        for (let i = 0; i < all.length; i++) {
            const b = Sheet.owner(all[i], p.blocks);
            if (!b) continue;
            const st = _loaded[ids[i]] || Sheet.shifted(all[i], -b.y);
            fresh[b.index + "/" + b.part].push(st);
        }
        const next = Object.assign({}, inks);
        for (const b of p.blocks) {
            if (b.index === 0) continue;
            const parts = (next[b.index] || []).slice();
            while (parts.length <= b.part) parts.push([]);
            parts[b.part] = fresh[b.index + "/" + b.part];
            if (parts.some(q => q.length > 0)) next[b.index] = parts;
            else delete next[b.index];
        }
        inks = next;
    }
    function turnTo(n) {
        if (n < 0 || n >= pages.length || n === page) return;
        stash(); saveDraft();
        page = n;
        loadPage();
    }
    function wipe(index) {
        stash();
        const next = Object.assign({}, inks);
        delete next[index];
        inks = next;
        const nc = Object.assign({}, choices);
        delete nc[index];
        choices = nc;
        loadPage();
        saveDraft();
    }

    // ---- what a mark means --------------------------------------------------------
    function blocksOf(index) {
        const out = [];
        for (const p of pages) for (const b of p.blocks) if (b.index === index) out.push(b);
        return out;
    }
    function strokesOf(index) {         // all parts, one under the other
        const parts = inks[index] || [], blocks = blocksOf(index), out = [];
        let y = 0;
        for (let k = 0; k < parts.length; k++) {
            for (const st of parts[k]) out.push(Sheet.shifted(st, y));
            y += blocks[k] ? blocks[k].h : 0;
        }
        return out;
    }
    function sure(index) {              // every stroke lies mostly beside its finding
        const parts = inks[index] || [], blocks = blocksOf(index);
        for (let k = 0; k < parts.length; k++)
            for (const st of parts[k])
                if (blocks[k] && Sheet.share(st, 0, blocks[k].h) < Sheet.SURE) return false;
        return !spills(index);
    }
    // A note that runs on across the line into the next (or from the one before)
    // finding on the page: ink close to the line on both sides.
    function spills(index) {
        for (const p of pages) {
            const bs = p.blocks.filter(b => b.index > 0);
            for (let i = 0; i < bs.length; i++) {
                if (bs[i].index !== index) continue;
                const mine = (inks[index] || [])[bs[i].part] || [];
                const next = bs[i + 1], prev = bs[i - 1];
                if (next && Sheet.runsOn(mine, bs[i].h, (inks[next.index] || [])[next.part] || [])) return true;
                if (prev && Sheet.runsOn((inks[prev.index] || [])[prev.part] || [], prev.h, mine)) return true;
            }
        }
        return false;
    }
    // Strokes kept with the finding before or after this one that lie on the
    // line between: they may be this one's (its note, say), so both are unclear.
    function lineStrokes(index) {
        const out = [];
        for (const p of pages) {
            const bs = p.blocks.filter(b => b.index > 0);
            for (let i = 0; i < bs.length; i++) {
                if (bs[i].index !== index) continue;
                for (const o of [bs[i - 1], bs[i + 1]])
                    for (const st of o ? (inks[o.index] || [])[o.part] || [] : [])
                        if (Sheet.onLine(st, o, bs[i])) out.push(st);
            }
        }
        return out;
    }
    function touched() {
        for (const k in inks) return true;
        for (const k in choices) return true;
        return false;
    }

    // {decision, mark, note, by, key, why}; decision "reading" while the PC reads it.
    function understood(index) {
        const strokes = strokesOf(index);
        const key = strokes.length ? Sheet.key(strokes) : "";
        const line = lineStrokes(index);
        const before = sheet.sent ? sheet.sent[index] : null;
        const r = key && reads[index] && reads[index].key === key ? reads[index] : null;
        let u;
        if (!key && line.length) u = { decision: "unclear", mark: "none", note: "", by: "", why: "a stroke lies on its line" };
        else if (!key) u = before ? { decision: before.decision, mark: before.mark, note: before.note, by: before.by, why: "sent before" }
                             : { decision: "none", mark: "none", note: "", by: "", why: "" };
        else if (!r) u = { decision: "reading", mark: "none", note: "", by: "", why: "" };
        else if (r.failed) u = { decision: "unclear", mark: "none", note: "", by: "", why: "could not be read: " + r.failed };
        else {
            u = { decision: { tick: "do", cross: "drop", circle: "ask" }[r.mark] || (r.note ? "note" : "unclear"),
                  mark: r.mark, note: r.note, by: r.by, why: "" };
            if (!sure(index)) { u.decision = "unclear"; u.why = spills(index) ? "it runs on into the next finding" : "it lies between two findings"; }
            else if (line.length) { u.decision = "unclear"; u.why = "a stroke lies on its line"; }
        }
        u.key = key + (line.length ? "+" + Sheet.key(line) : "");     // a choice made before that stroke does not hold
        const c = choices[index];
        if (c && c.key === u.key && u.decision !== "reading") {
            u.decision = c.decision; u.by = "person"; u.why = "your choice";
            if (c.decision === "none") { u.mark = "none"; u.note = ""; }
        }
        return u;
    }
    function choose(index, decision) {
        if (sending) return;
        const next = Object.assign({}, choices);
        next[index] = { key: understood(index).key, decision: decision };
        choices = next;
        fillRows();
        saveDraft();
    }

    // ---- check, then send --------------------------------------------------------------
    function check() {
        stash(); saveDraft();
        view = "check";
        status = "";
        const again = Object.assign({}, reads);     // a failed one is tried again
        for (const k in again) if (again[k].failed) delete again[k];
        reads = again;
        fillRows();
        checkPage = 0;
        readNext();
    }
    property var _busy: ({})            // index -> the key being read
    function readNext() {
        if (!sheet) return;
        for (const f of sheet.findings) {
            if (reading >= 3) return;
            const i = f.index, strokes = strokesOf(i);
            if (!strokes.length) continue;
            const key = Sheet.key(strokes);
            if (reads[i] && reads[i].key === key || _busy[sheet.id + i] === key) continue;
            readOne(sheet.id, i, key, strokes);
        }
    }
    function readOne(id, index, key, strokes) {
        reading++;
        _busy[id + index] = key;
        call("review.read", { strokes: strokes }, function (r) {
            reading--;
            if (_busy[id + index] === key) delete _busy[id + index];
            if (sheet && sheet.id === id) {
                const next = Object.assign({}, reads);
                next[index] = r.ok ? { key: key, mark: r.data.mark, note: r.data.note || "", by: r.data.by }
                                   : { key: key, failed: String(r.error || "no answer") };
                reads = next;
                if (view === "check") fillRows();
                saveTimer.restart();
            }
            if (view === "check") readNext();
        });
    }
    Timer { id: saveTimer; interval: 500; onTriggered: root.saveDraft() }

    function fillRows() {
        rows = sheet.findings.map(function (f) {
            const u = understood(f.index);
            u.index = f.index; u.item = f.item; u.title = f.title;
            return u;
        });
    }
    readonly property int pending: rows.filter(u => u.decision === "reading").length
    readonly property int unclear: rows.filter(u => u.decision === "unclear").length
    readonly property int decided: rows.filter(u => ["do", "drop", "ask", "note"].indexOf(u.decision) >= 0).length
    // The rows' pages: as many as fit, each as tall as its note needs.
    readonly property var checkPages: {
        const out = [[]];
        let y = 0;
        for (const u of rows) {
            const h = rowHeight(u);
            if (y + h > checkArea.height && y > 0) { out.push([]); y = 0; }
            out[out.length - 1].push(Object.assign({ y: y, h: h }, u));
            y += h;
        }
        return out;
    }
    function rowHeight(u) {
        const n = u.note ? countLines("“" + u.note + "”", false, 740) : 0;
        return Math.max(176, 24 + 2 * 40 + 56 + n * 44 + 20);
    }

    function send() {
        if (sending || pending > 0 || !touched()) return;
        stash();
        const sent = rows.slice(), id = sheet.id;
        const snapshot = JSON.stringify({ inks: inks, choices: choices });   // what this send is of
        const req = { id: id, decisions: sent.map(u => ({ index: u.index, decision: u.decision, mark: u.mark, note: u.note, by: u.by })) };
        const key = JSON.stringify(req);
        if (key !== sendKey || !sendRid) { sendKey = key; sendRid = Date.now().toString(36) + Math.random().toString(36).slice(2, 8); }
        req.rid = sendRid;
        sending = true;
        status = "Sending…";
        if (debug) console.log("[remarkabit] review send " + sent.length + " decisions rid " + sendRid);
        call("review.send", req, function (r) {
            sending = false;
            if (!r.ok) { status = "Not confirmed: tap Send to retry (it will not be sent twice). " + r.error; return; }
            sendRid = ""; sendKey = "";
            const lost = sent.filter(u => u.decision === "unclear").length;
            const done = "Sent: " + r.data.saved + (r.data.saved === 1 ? " decision is" : " decisions are") + " on the PC" + (lost ? ", " + lost + " unclear." : ".") +
                         (r.data.older ? " They are on an earlier version, kept apart from the newer decisions." : "");
            if (!sheet || sheet.id !== id) {
                // Left for the list meanwhile: if nothing changed since, nothing is left unsent.
                const d = storeGet("draft_" + id);
                if (d && JSON.stringify({ inks: d.inks || {}, choices: d.choices || {} }) === snapshot) {
                    storeSet("draft_" + id, null);
                    drafts = drafts.filter(x => x.id !== id);
                    storeSet("drafts", drafts);
                }
                status = done;
                return;
            }
            // Marks made since stay; the ones sent are done with.
            stash();
            const s = Object.assign({}, sheet), ni = Object.assign({}, inks), nc = {}, before = {};
            for (const u of sent) {
                before[u.index] = { index: u.index, decision: u.decision, mark: u.mark, note: u.note, by: u.by };
                const now = understood(u.index);
                if (now.key === u.key) delete ni[u.index];
                else if (choices[u.index]) nc[u.index] = choices[u.index];
            }
            s.sent = before;
            sheet = s; inks = ni; choices = nc; reads = {};
            storeSet("open", s);                // reopened, it shows these as sent
            loadPage();
            if (touched()) { saveDraft(); view = "sheet"; status = done + " Marks made since then are still here."; return; }
            toList();
            status = done;
        });
    }

    // ---- measuring ---------------------------------------------------------------------
    readonly property real lineH: 48
    readonly property real blockPad: 22
    readonly property real textX: 150           // after the number
    readonly property real textW: 880
    readonly property real wideW: 1500          // text of no finding
    function countLines(text, wide, width) {
        ruler.width = width || (wide ? wideW : textW);
        ruler.text = text;
        return ruler.lineCount;
    }
    component Body: Text {
        textFormat: Text.PlainText              // a review may hold <tags>; never render them
        wrapMode: Text.WrapAtWordBoundaryOrAnywhere
        font.pixelSize: 34
        lineHeightMode: Text.FixedHeight
        lineHeight: root.lineH
    }
    Body { id: ruler; visible: false }

    Component.onCompleted: {
        console.log("[remarkabit] build " + BuildInfo.app + " " + BuildInfo.id + " size " + width + "x" + height);
        drafts = storeGet("drafts") || [];
        const last = storeGet("open");
        if (last && last.id && last.findings) show(last);
        loadList();
    }

    // ---- buttons ---------------------------------------------------------------
    component BigButton: Rectangle {
        id: btn
        property string label
        property bool primary: false
        property bool enabledLook: true
        property int fontSize: 44
        signal tapped
        height: 120
        radius: 18
        border.width: 5
        border.color: enabledLook ? "black" : "#a0a0a0"
        color: primary && enabledLook ? "black" : "white"
        Text {
            anchors.centerIn: parent
            width: parent.width - 20
            horizontalAlignment: Text.AlignHCenter
            elide: Text.ElideRight
            textFormat: Text.PlainText
            text: btn.label
            color: btn.primary && btn.enabledLook ? "white" : btn.enabledLook ? "black" : "#a0a0a0"
            font.pixelSize: btn.fontSize
            font.bold: true
        }
        TapArea { anchors.fill: parent; debug: root.debug; onTapped: btn.tapped() }
    }

    // ---- the top bar -------------------------------------------------------------
    Text {      // which file this is about: titles can be the same
        objectName: "fileName"
        visible: root.view !== "list"
        x: 40; y: 122
        width: 1036
        textFormat: Text.PlainText
        elide: Text.ElideMiddle
        font.pixelSize: 26
        color: "#404040"
        text: root.sheet ? root.sheet.name || "" : ""
    }
    Row {
        x: 40; y: 30
        spacing: 22
        Text {
            width: 1540 - 200 - 22 - (backButton.visible ? 260 + 22 : 0)
            height: root.view === "list" ? 110 : 92
            verticalAlignment: Text.AlignVCenter
            textFormat: Text.PlainText
            elide: Text.ElideRight
            wrapMode: Text.WordWrap
            maximumLineCount: 2
            font.pixelSize: root.view === "list" ? 52 : 38
            font.bold: true
            text: root.view === "list" ? "Reviews" : root.view === "check" ? "This is what I understood" : root.sheet ? root.sheet.title : ""
        }
        BigButton {
            id: backButton
            objectName: "back"
            visible: root.view !== "list"
            width: 260; height: 110
            label: root.view === "check" ? "Back" : "All reviews"
            fontSize: 36
            onTapped: {
                if (root.view === "check") { root.view = "sheet"; if (!root.sending) root.status = ""; }
                else root.toList();
            }
        }
        BigButton { objectName: "close"; width: 200; height: 110; label: "Close"; onTapped: root.close() }
    }

    // ---- the list of reviews --------------------------------------------------------
    Item {
        id: listView
        visible: root.view === "list"
        x: 40; y: 170
        width: 1540; height: 1750
        readonly property int perPage: 11
        readonly property int pages: Math.max(1, Math.ceil(root.listRows.length / perPage))
        readonly property int at: Math.min(root.listPage, pages - 1)
        Repeater {
            model: root.listRows.slice(listView.at * listView.perPage, (listView.at + 1) * listView.perPage)
            Rectangle {
                id: entry
                required property var modelData
                required property int index
                objectName: "review" + index
                y: index * 158
                width: 1540; height: 142
                radius: 18
                border.width: 3
                Text {
                    x: 30; y: 20; width: parent.width - 60
                    textFormat: Text.PlainText; elide: Text.ElideRight
                    font.pixelSize: 38; font.bold: true
                    text: entry.modelData.title
                }
                // The file name tells two reviews with the same title apart.
                Text {
                    id: entryName
                    objectName: "reviewName" + entry.index
                    x: 30; y: 80; width: Math.min(implicitWidth, parent.width - 60 - entrySub.implicitWidth)
                    textFormat: Text.PlainText; elide: Text.ElideMiddle
                    font.pixelSize: 30
                    text: entry.modelData.name
                }
                Text {
                    id: entrySub
                    x: 30 + entryName.width; y: 80
                    textFormat: Text.PlainText
                    font.pixelSize: 30; color: "#404040"
                    text: (entry.modelData.name ? "   ·   " : "") + entry.modelData.sub
                }
                TapArea { anchors.fill: parent; debug: root.debug; onTapped: root.open(entry.modelData.id) }
            }
        }
    }

    // ---- the sheet -------------------------------------------------------------------
    Item {
        id: content
        visible: root.view === "sheet"
        x: 0; y: 160
        width: 1620; height: 1760
        readonly property var current: root.pages[root.page] || { blocks: [], penTop: -1 }
        Rectangle { width: parent.width; height: 3; color: "black" }
        Repeater {
            model: content.current.blocks
            Item {
                id: block
                required property var modelData
                readonly property int index: modelData.index
                readonly property var finding: index > 0 && root.sheet ? root.sheet.findings[index - 1] : null
                readonly property var before: index > 0 && root.sheet && root.sheet.sent ? root.sheet.sent[index] : null
                objectName: "block" + index + (modelData.part ? "." + modelData.part : "")
                y: modelData.y
                width: content.width; height: modelData.h
                Text {
                    x: 40; y: root.blockPad - 4
                    text: block.finding ? block.finding.item : ""
                    textFormat: Text.PlainText
                    font.pixelSize: 46; font.bold: true
                }
                Text {
                    visible: block.index > 0 && block.modelData.part > 0
                    x: 40; y: 74
                    text: "goes on"
                    font.pixelSize: 24; font.italic: true
                }
                BigButton {
                    objectName: "wipe" + block.index
                    visible: block.index > 0 && !!root.inks[block.index]
                    x: 30; y: 120
                    width: 104; height: 90
                    fontSize: 28
                    label: "Wipe"
                    onTapped: root.wipe(block.index)
                }
                Text {
                    visible: block.modelData.section !== ""
                    x: root.textX; y: root.blockPad
                    width: root.textW
                    text: block.modelData.section
                    textFormat: Text.PlainText
                    elide: Text.ElideRight
                    font.pixelSize: 28; font.italic: true
                }
                Item {
                    x: block.index > 0 ? root.textX : 60
                    y: root.blockPad + (block.modelData.section ? 50 : 0)
                    width: block.index > 0 ? root.textW : root.wideW
                    height: block.modelData.lines * root.lineH
                    clip: true
                    Body {
                        objectName: "body-" + (block.index > 0 ? block.index : block.modelData.kind) + "-" + block.modelData.part
                        width: parent.width
                        y: -block.modelData.first * root.lineH
                        text: block.finding ? block.finding.text
                              : !root.sheet ? "" : block.modelData.kind === "rest" ? root.sheet.rest : root.sheet.intro
                    }
                }
                // Sent earlier: shown until a new mark replaces it.
                Column {
                    visible: !!block.before && block.before.decision !== "none" && !root.inks[block.index] && block.modelData.part === 0
                    x: ink.parent.x + 24; y: root.blockPad
                    width: ink.parent.width - 60
                    spacing: 8
                    Text {
                        text: "Sent: " + (block.before ? root.wordFor(block.before.decision) : "")
                        font.pixelSize: 28; font.bold: true; color: "#707070"
                    }
                    Text {
                        width: parent.width
                        text: block.before ? block.before.note : ""
                        textFormat: Text.PlainText
                        wrapMode: Text.WrapAtWordBoundaryOrAnywhere
                        maximumLineCount: 4; elide: Text.ElideRight
                        font.pixelSize: 28; color: "#707070"
                    }
                }
                Rectangle { anchors.bottom: parent.bottom; width: parent.width; height: 3; color: "black" }
            }
        }
        // The margin: one ink layer for the page, so a mark is never cut at a line.
        Item {
            x: 1050
            width: content.width - x; height: content.height
            Rectangle {
                visible: content.current.penTop >= 0
                y: content.current.penTop
                width: 3; height: parent.height - y
                color: "#808080"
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
                objectName: "marginPen"
                visible: content.current.penTop >= 0
                y: Math.max(0, content.current.penTop)
                width: parent.width; height: parent.height - y
                debug: root.debug
                nearMs: 1000            // finger taps on buttons work 1 s after the pen lifts
                onDown: (x, y) => ink.begin(x, y + penInput.y)
                onMove: (x, y) => ink.add(x, y + penInput.y)
                onUp: { ink.end(); draftTimer.restart(); }
            }
        }
    }

    // ---- what was understood ------------------------------------------------------------
    function wordFor(d) {
        return { do: "Do it", drop: "Drop it", ask: "Ask me", note: "Note", none: "No decision",
                 unclear: "Unclear", reading: "Reading…" }[d] || d;
    }
    Item {
        id: checkArea
        visible: root.view === "check"
        x: 0; y: 160
        width: 1620; height: 1760
        Repeater {
            model: root.view === "check" ? root.checkPages[Math.min(root.checkPage, root.checkPages.length - 1)] : []
            Item {
                id: row
                required property var modelData
                readonly property string is: modelData.decision
                objectName: "row" + modelData.index
                y: modelData.y
                width: checkArea.width; height: modelData.h
                Rectangle { width: parent.width; height: 2; color: "black" }
                Text {
                    x: 40; y: 20
                    text: row.modelData.item
                    textFormat: Text.PlainText
                    font.pixelSize: 40; font.bold: true
                }
                Text {
                    x: 130; y: 24
                    width: 800
                    text: row.modelData.title
                    textFormat: Text.PlainText
                    wrapMode: Text.WordWrap
                    maximumLineCount: 2; elide: Text.ElideRight
                    lineHeightMode: Text.FixedHeight; lineHeight: 40
                    font.pixelSize: 29
                    color: "#404040"
                }
                Symbol {
                    id: sym
                    visible: kind !== "none"
                    x: 130; y: 110
                    size: 40
                    kind: ({ do: "tick", drop: "cross", ask: "circle" })[row.is] || "none"
                }
                Text {
                    x: sym.visible ? 186 : 130; y: 106
                    width: 930 - x
                    text: root.wordFor(row.is) + (row.modelData.why ? "  (" + row.modelData.why + ")" : "")
                    textFormat: Text.PlainText
                    elide: Text.ElideRight
                    font.pixelSize: 36
                    font.bold: row.is !== "none" && row.is !== "reading"
                    color: row.is === "none" ? "#707070" : "black"
                }
                Text {
                    objectName: "note" + row.modelData.index
                    visible: text !== ""
                    x: 186; y: 160
                    width: 740
                    text: row.modelData.note ? "“" + row.modelData.note + "”" : ""
                    textFormat: Text.PlainText
                    wrapMode: Text.WrapAtWordBoundaryOrAnywhere
                    lineHeightMode: Text.FixedHeight; lineHeight: 44
                    font.pixelSize: 34; font.italic: true
                }
                // The finding itself: back to its page, to look again or rewrite the mark.
                TapArea {
                    objectName: "goto" + row.modelData.index
                    width: 940; height: parent.height
                    debug: root.debug
                    onTapped: root.goTo(row.modelData.index)
                }
                Row {
                    x: 960; y: 36
                    spacing: 12
                    Repeater {
                        model: [["do", "Do"], ["drop", "Drop"], ["ask", "Ask"], ["note", "Note"], ["none", "None"]]
                        BigButton {
                            required property var modelData
                            objectName: modelData[0] + row.modelData.index
                            width: 114; height: 104
                            fontSize: 32
                            label: modelData[1]
                            primary: row.is === modelData[0]
                            enabledLook: row.is !== "reading" && (modelData[0] !== "note" || !!row.modelData.note)
                            onTapped: if (enabledLook) root.choose(row.modelData.index, modelData[0])
                        }
                    }
                }
            }
        }
    }
    function goTo(index) {
        const n = pages.findIndex(p => p.blocks.some(b => b.index === index));
        view = "sheet";
        if (!sending) status = "";
        turnTo(n);
    }

    // ---- the bottom -----------------------------------------------------------------
    Row {
        visible: root.view === "sheet" && root.status === "" && content.current.penTop >= 0
        x: 40; y: 1934
        spacing: 14
        component Hint: Text { font.pixelSize: 30; rightPadding: 34 }
        Hint { text: "In the margin:"; rightPadding: 10 }
        Symbol { size: 34; kind: "tick" }
        Hint { text: "do it" }
        Symbol { size: 34; kind: "cross" }
        Hint { text: "drop it" }
        Symbol { size: 34; kind: "circle" }
        Hint { text: "ask me" }
        Hint { text: "or write a short note" }
    }
    Text {
        objectName: "status"
        x: 40; y: 1934
        width: 1540
        textFormat: Text.PlainText
        elide: Text.ElideRight
        font.pixelSize: 30
        text: root.status !== "" ? root.status
              : root.view === "list" ? (root.skipped ? root.skipped + " files on the PC have no numbered findings and are not listed." : "")
              : root.view !== "check" ? ""
              : root.pending ? "Reading " + root.pending + (root.pending === 1 ? " mark…" : " marks…")
              : root.unclear ? root.unclear + " unclear: tap what you meant, or send as unclear."
              : "Tap a button to correct it, or a finding to go back to it."
    }

    Row {
        id: bottom
        x: 40; y: 2000
        spacing: 24
        readonly property int pages: root.view === "list" ? listView.pages : root.view === "check" ? root.checkPages.length : root.pages.length
        readonly property int at: root.view === "list" ? listView.at : root.view === "check" ? Math.min(root.checkPage, pages - 1) : root.page
        function turn(by) {
            const n = Math.max(0, Math.min(pages - 1, at + by));
            if (root.view === "list") root.listPage = n;
            else if (root.view === "check") root.checkPage = n;
            else root.turnTo(n);
        }
        BigButton { objectName: "prev"; width: 190; label: "◀"; enabledLook: bottom.at > 0; onTapped: bottom.turn(-1) }
        Text {
            width: 250; height: 120
            horizontalAlignment: Text.AlignHCenter
            verticalAlignment: Text.AlignVCenter
            text: "Page " + (bottom.at + 1) + " of " + bottom.pages
            font.pixelSize: 32
        }
        BigButton { objectName: "next"; width: 190; label: "▶"; enabledLook: bottom.at < bottom.pages - 1; onTapped: bottom.turn(1) }
        BigButton {
            objectName: "main"
            width: 1540 - 2 * 190 - 250 - 3 * 24
            primary: true
            enabledLook: root.view === "list" || root.view === "sheet" || !root.sending && root.pending === 0 && root.rows.length > 0 && root.touched()
            label: root.view === "list" ? "Look again" : root.view === "sheet" ? "Done: check it"
                   : root.sending ? "Sending…" : root.pending ? "Reading…"
                   : "Send " + root.decided + (root.decided === 1 ? " decision" : " decisions")
            onTapped: {
                if (root.view === "list") { root.status = ""; root.loadList(); }
                else if (root.view === "sheet") root.check();
                else root.send();
            }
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
