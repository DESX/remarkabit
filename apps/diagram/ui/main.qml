// Diagram: one diagram that the person and a Claude Code agent edit together.
// The board shows the shared diagram (docs/diagram-format.md), kept on the PC
// by the bridge and edited by the agent directly. Here the pen draws (Pen),
// drags any item, the agent's included (Move), or wipes items away (Erase).
// Write a note in the pad below and tap Ask: the agent gets the note with the
// diagram, changes it, and the board follows. AppLoad app for the reMarkable 2.
import QtQuick
import "ink"
import "agent"
import "Geo.js" as Geo
import "BuildInfo.js" as BuildInfo

Rectangle {
    id: root
    anchors.fill: parent
    color: "white"

    signal close
    // Closing commits the ink not yet committed (queued like any edit, so it is
    // sent now or the next time the app opens) and keeps the note's draft.
    function unloading() { commitInk(); flush(); saveDraft(); alive = false; gen++; }

    property bool alive: true
    property bool debug: true
    property string api: "http://127.0.0.1:8896/"   // the link agent (tests point it elsewhere)

    // ---- diagram state ----------------------------------------------------------
    property string tool: "pen"         // pen, move, erase
    property string rev: ""
    property string docError: ""        // the agent's last edit did not parse
    property var serverDoc: null        // the diagram as the PC last sent it
    property bool held: false           // a remote update came while an item is dragged
    property int seq: 0

    // ---- unsent edits -------------------------------------------------------------
    // Every change made here is an entry {rid, ops} in the outbox, kept on the
    // tablet (Store) until the bridge has saved it, sent one at a time in order
    // and retried with backoff; the board shows them (grey) on top of the PC's
    // diagram meanwhile. The rid makes a retry safe: the bridge applies each
    // rid once and answers a repeat with the remembered result.
    property var outbox: []
    property int pendingCount: 0
    property bool saving: false
    property int saveFailures: 0
    property string saveError: ""
    property var saveWaiters: []
    property int watchGen: 0
    property int watchFailures: 0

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
    property var follow: null           // the reply being followed (see pen chat)
    property bool reconnecting: false
    property bool stalled: false
    property int maxWaitMs: 30 * 60 * 1000
    property int gen: 0
    property string askRid: ""          // kept while the note holds the same strokes
    property string askKey: ""

    ListModel { id: items }             // {iid, json, pending}: the diagram's items, in drawing order

    // What connectors see: find(id) gives an item as it is drawn now (a dragged
    // item at its dragged place); rev bumps whenever any item changes or moves.
    QtObject {
        id: boardWorld
        property int rev: 0
        // The strokes' pictures, all together (Shape.qml): 12e6 px are 48 MB.
        property real picturePixels: 0
        property real pictureLimit: 12e6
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
            r.refused = !r.ok && x.status === 200;     // the PC got it and said no (not a link problem)
            done(r);
        };
        x.open("POST", api + name);
        x.setRequestHeader("Content-Type", "application/json");
        x.send(JSON.stringify(body || {}));
    }

    function newRid() { return Date.now().toString(36) + Math.random().toString(36).slice(2, 8); }
    // Retry delays after the 1st, 2nd, 3rd failure, then the last one for ever.
    property var backoffMs: [2000, 5000, 10000, 30000]
    function backoff(n) { return backoffMs[Math.max(0, Math.min(n, backoffMs.length) - 1)]; }

    function storeGet(key) {
        if (!store.item) return null;
        try { const v = store.item.get(key); return v ? JSON.parse(v) : null; } catch (e) { return null; }
    }
    function storeSet(key, v) { if (store.item) store.item.set(key, v === null ? "" : JSON.stringify(v)); }

    // The PC's diagram with the unsent edits on top: what the board shows.
    function applyDoc(doc) { serverDoc = doc; refresh(); }
    function refresh() {
        if (drag.index >= 0) { held = true; return; }
        held = false;
        let want = ((serverDoc && serverDoc.items) || []).slice();
        const pend = {};
        for (const e of outbox) for (const o of e.ops) {
            if (o.op === "add" && o.item) {
                const id = String(o.item.id);
                if (!want.some(it => String(it.id) === id)) want.push(o.item);
                pend[id] = true;
            } else if (o.op === "move") {
                want = want.map(it => String(it.id) === String(o.id) ? Geo.shifted(it, o.dx, o.dy) : it);
                pend[String(o.id)] = true;
            } else if (o.op === "delete") {
                want = want.filter(it => String(it.id) !== String(o.id));
            }
        }
        show(want, pend);
    }

    // Bring the model in line with the wanted items, touching only items that
    // changed, so the e-ink repaints only those.
    function show(want, pend) {
        const ids = {};
        for (const it of want) ids[String(it.id)] = true;
        for (let i = items.count - 1; i >= 0; i--)
            if (!ids[items.get(i).iid]) items.remove(i);
        for (let k = 0; k < want.length; k++) {
            const id = String(want[k].id), js = JSON.stringify(want[k]), p = !!pend[id];
            let j = -1;
            for (let i = k; i < items.count; i++) if (items.get(i).iid === id) { j = i; break; }
            if (j < 0) items.insert(k, { iid: id, json: js, pending: p });
            else {
                if (j !== k) items.move(j, k, 1);
                if (items.get(k).json !== js) items.setProperty(k, "json", js);
                if (items.get(k).pending !== p) items.setProperty(k, "pending", p);
            }
        }
        boardWorld.rev++;
        if (debug) console.log("[remarkabit] diagram " + items.count + " items rev " + rev +
                               (pendingCount ? " (" + pendingCount + " edits unsent)" : ""));
    }

    function itemAt(i) { try { return JSON.parse(items.get(i).json); } catch (e) { return {}; } }

    // Follow the shared diagram: a long poll that returns when it changes. A
    // failed poll is retried with backoff (2, 5, 10, then every 30 s). Calling
    // watch() again replaces the running loop.
    function watch() {
        if (!alive) return;
        const g = ++watchGen;
        watchTimer.stop();
        call("diagram.get", { rev: rev, wait: 25 }, function (r) {
            if (!alive || g !== watchGen) return;
            if (!r.ok) {
                watchFailures++;
                status = "Reconnecting to the diagram on the PC… (" + r.error + ")";
                watchTimer.interval = backoff(watchFailures);
                watchTimer.restart();
                return;
            }
            const back = watchFailures > 0;
            watchFailures = 0;
            if (r.data.rev !== rev) { rev = r.data.rev; applyDoc(r.data.doc); }
            docError = r.data.error || "";
            if (status.indexOf("Reconnecting to the diagram") === 0 || status === "Loading the diagram…")
                status = target ? "Draw, or write a note below and tap Ask." : "Choose a tab at the top to ask an agent.";
            if (back && outbox.length && !saving) flush();     // the link is back: send what waits
            watch();
        });
    }
    Timer { id: watchTimer; onTriggered: root.watch() }

    // ---- the outbox ------------------------------------------------------------------
    function saveOutbox() { pendingCount = outbox.length; storeSet("outbox", outbox.length ? outbox : null); }
    function enqueue(ops) {
        if (!ops.length) return;
        outbox.push({ rid: newRid(), ops: ops });
        saveOutbox();
        refresh();
        flush();
    }
    function flush() {
        if (outbox.length === 0) { settle(true, ""); return; }
        if (saving) return;
        flushTimer.stop();
        saving = true;
        const e = outbox[0];
        call("diagram.edit", { ops: e.ops, rid: e.rid }, function (r) {
            saving = false;
            if (!r.ok && r.refused && (e.refusals = (e.refusals || 0) + 1) >= 3) {
                // The PC keeps refusing this change (not a link problem): drop
                // it rather than hold back every change after it.
                console.log("[remarkabit] diagram edit " + e.rid + " refused, dropped: " + r.error);
                if (outbox.length && outbox[0].rid === e.rid) outbox.shift();
                saveOutbox();
                refresh();
                status = "One change could not be saved (" + r.error + ")";
                if (alive) flush();
                return;
            }
            if (!r.ok) {
                saveFailures++;
                saveError = r.error;
                if (debug) console.log("[remarkabit] diagram edit " + e.rid + " not saved (" + r.error + "), " + outbox.length + " unsent");
                settle(false, r.error);
                if (alive) { flushTimer.interval = backoff(saveFailures); flushTimer.restart(); }
                return;
            }
            saveFailures = 0;
            saveError = "";
            if (outbox.length && outbox[0].rid === e.rid) outbox.shift();
            saveOutbox();
            if (r.data && r.data.rev !== undefined) { rev = r.data.rev; applyDoc(r.data.doc); }
            else refresh();
            if (alive) flush();
        });
    }
    Timer { id: flushTimer; onTriggered: root.flush() }
    // Tell whoever waits for the outbox (Ask, Undo, New) how it went.
    function settle(ok, err) {
        if (!saveWaiters.length) return;
        const w = saveWaiters;
        saveWaiters = [];
        for (const f of w) f(ok, err);
    }
    // Commit the ink, then run fn(true) once every edit is saved, or fn(false,
    // error) at the first failure (it must not go on then).
    function whenSaved(fn) {
        commitInk();
        if (outbox.length === 0) { fn(true, ""); return; }
        saveWaiters.push(fn);
        if (!saving) flush();           // try now, not at the next backoff
    }

    function newId() { seq++; return "u" + Date.now().toString(36) + seq; }

    // ---- the pen on the board -----------------------------------------------------
    // Pen strokes stay in the live ink layer until the pen has rested a moment
    // (palm rejection may still revise them), then become diagram items. A dot
    // (under 6 px and 3 points: a palm's, mostly) does not become an item.
    function tiny(s) {
        if (s.length >= 6) return false;
        let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
        for (let i = 0; i + 1 < s.length; i += 2) {
            x0 = Math.min(x0, s[i]); x1 = Math.max(x1, s[i]);
            y0 = Math.min(y0, s[i + 1]); y1 = Math.max(y1, s[i + 1]);
        }
        return Math.max(x1 - x0, y1 - y0) < 6;
    }
    function commitInk() {
        commitTimer.stop();
        if (live.hasStroke && !boardPen.penIsDown) live.end();
        const all = live.strokes(), ids = live.strokeIds(), n = live.strokeCount;   // finished ones first
        const ops = [], used = [], dots = [];
        for (let k = 0; k < n; k++) {
            if (tiny(all[k])) { dots.push(ids[k]); continue; }
            const it = { id: newId(), by: "user", kind: "stroke", pts: Geo.simplify(all[k], 0.75), lw: 5 };
            ops.push({ op: "add", item: it });
            used.push(ids[k]);
        }
        if (dots.length) live.removeStrokes(dots);
        if (!ops.length) return;
        enqueue(ops);                   // the items now draw the same ink
        live.removeStrokes(used, true);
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
            if (i < 0) { if (held) refresh(); return; }
            const s = shapes.itemAt(i), dx = s.dx, dy = s.dy;
            s.selected = false;
            const moved = Geo.shifted(itemAt(i), dx, dy);
            items.setProperty(i, "json", JSON.stringify(moved));
            s.dx = 0; s.dy = 0;
            boardWorld.rev++;
            const id = items.get(i).iid;
            if (Math.abs(dx) + Math.abs(dy) >= 1) enqueue([{ op: "move", id: id, dx: dx, dy: dy }]);
            if (held) refresh();
            return;
        }
        if (drag.erased.length) enqueue(drag.erased.map(id => ({ op: "delete", id: id })));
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
            if (!r.ok) { if (!waiting && !busy) status = "Can't reach the PC: " + r.error; return; }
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

    function saveDraft() {
        draftTimer.stop();
        const st = note.strokes();
        storeSet("draft", st.length ? { strokes: st, rid: askRid, key: askKey } : null);
    }
    Timer { id: draftTimer; interval: 1500; onTriggered: root.saveDraft() }

    function ask() {
        if (!target || busy || !(note.strokeCount || note.hasStroke)) return;
        const myGen = ++gen;
        const tgt = target, name = targetName;
        busy = true;
        question = null;
        stalled = false; reconnecting = false;
        status = outbox.length || live.strokeCount || live.hasStroke ? "Saving your drawing first…" : "Reading your note…";
        whenSaved(function (ok, err) {  // the agent must see the latest drawing
            if (myGen !== gen) return;
            if (!ok) {
                busy = false;
                status = "Not asked: your drawing is not saved yet (" + err + "). Tap Ask to try again.";
                return;
            }
            status = "Reading your note…";
            const strokes = note.strokes(), ids = note.strokeIds();   // only these are cleared when it is sent
            const req = { target: tgt, strokes: strokes };
            const key = JSON.stringify(req);
            if (key !== askKey || !askRid) { askKey = key; askRid = newRid(); }
            const rid = askRid;
            req.rid = rid;
            call("diagram.ask", req, function (r) {
                if (myGen !== gen) return;
                busy = false;
                if (!r.ok) {
                    status = "Not confirmed: tap Ask to retry (it will not be sent twice). " + r.error;
                    saveDraft();
                    return;
                }
                note.removeStrokes(ids);    // what was written meanwhile stays
                if (askRid === rid) { askRid = ""; askKey = ""; }
                saveDraft();
                const shown = r.data.shown || r.data.text;
                replyText = "You: " + shown;
                status = name + " is working…";
                storeSet("pending", { target: tgt, name: name, sent: r.data.text, since: r.data.since, rid: rid,
                                      shown: shown, at: Date.now() });
                poll(myGen, tgt, r.data.text, r.data.since, "", rid);
            });
        });
    }

    // Follow the reply as pen chat does: backoff on errors, resume, give up
    // only after maxWaitMs without news (Check again). The bridge applies the
    // agent's diagram block by itself; this is for the text.
    function later(ms, fn) { pollTimer.fn = fn; pollTimer.interval = ms; pollTimer.restart(); }
    Timer { id: pollTimer; property var fn: null; onTriggered: { const f = fn; fn = null; if (f) f(); } }
    function poll(myGen, tgt, sent, since, have, rid) {
        if (myGen !== gen || !alive) return;
        let f = follow;
        if (!f || f.gen !== myGen) {
            f = { gen: myGen, target: tgt, sent: sent, since: since, rid: rid || "", have: "",
                  failures: 0, progress: Date.now(), state: "" };
            follow = f;
        }
        f.have = have || "";
        pollArgs = [myGen, tgt, sent, since];
        waiting = true;
        stalled = false;
        const asked = question ? question.text : "";
        const t0 = Date.now();
        call("chat.reply", { target: tgt, sent: sent, since: since, wait: 25, have: f.have, asked: asked, whole: true }, function (r) {
            if (myGen !== gen || follow !== f || !alive) return;
            const again = () => poll(myGen, tgt, sent, since, f.have, f.rid);
            if (!r.ok) {
                f.failures++;
                if (Date.now() - f.progress > maxWaitMs) { giveUp(); return; }
                reconnecting = true;
                status = "Reconnecting… (" + r.error + ")";
                later(backoff(f.failures), again);
                return;
            }
            const d = r.data || {};
            let news = false;
            if (reconnecting) { reconnecting = false; status = targetName + " is working…"; }
            f.failures = 0;
            if (d.state !== f.state) { f.state = d.state; news = true; }
            if (d.state === "asking" && d.question) {
                if (!question || question.id !== d.question.id || question.text !== d.question.text) {
                    question = d.question;
                    status = targetName + " is asking you:";
                    news = true;
                }
            } else if (question) {
                question = null;
                status = targetName + " is working…";
                news = true;
            }
            if (d.text && d.text !== f.have) { replyText = plain(d.text); f.have = d.text; news = true; }
            if (news) f.progress = Date.now();
            if (d.state === "done") {
                waiting = false;
                follow = null;
                storeSet("pending", null);
                const dg = d.diagram;
                status = dg && dg.error ? "The agent's drawing did not work: " + dg.error
                       : dg && dg.applied ? targetName + " changed the diagram. Undo puts it back."
                       : "Reply from " + targetName + ".";
                return;
            }
            if (Date.now() - f.progress > maxWaitMs) { giveUp(); return; }
            if (!news && Date.now() - t0 < 1000) later(2000, again);
            else again();
        });
    }
    function giveUp() {
        waiting = false;
        reconnecting = false;
        stalled = true;
        status = "No news from " + targetName + " for " + Math.round(maxWaitMs / 60000) + " minutes. Tap Check again.";
    }
    function checkAgain() {
        const f = follow;
        if (!f || busy) return;
        follow = null;
        status = "Checking for the reply…";
        poll(++gen, f.target, f.sent, f.since, "", f.rid);
    }

    function answer(n) {
        if (!question || !pollArgs || question.whole !== true) return;
        const q = question;
        status = "Answering…";
        call("chat.answer", { target: pollArgs[1], n: n, id: q.id, question: q.text }, function (r) {
            if (!r.ok) { status = "Not answered: " + r.error; return; }
            status = "Answered " + n + ". Waiting for " + targetName + "…";
        });
    }

    function plain(t) {
        return t.replace(/```[a-z]*\n?/g, "").replace(/\*\*|__|`/g, "").replace(/^#+\s*/gm, "")
                .replace(/^\s*[-*]\s+/gm, "• ").replace(/\[([^\]]+)\]\([^)]+\)/g, "$1");
    }

    property bool undoing: false
    function undo() {
        if (undoing) return;
        undoing = true;
        whenSaved(function (ok, err) {
            if (!ok) { undoing = false; status = "Not undone: your last change is not saved yet (" + err + ")."; return; }
            call("diagram.undo", {}, function (r) {
                undoing = false;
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
        whenSaved(function (ok, err) {  // what was drawn goes into the archived diagram
            if (!ok) { status = "No new diagram: your last change is not saved yet (" + err + ")."; return; }
            call("diagram.new", {}, function (r) {
                if (!r.ok) { status = "No new diagram: " + r.error; return; }
                live.cleanRefresh();
                rev = r.data.rev;
                applyDoc(r.data.doc);
                status = "A new, empty diagram. The last one is archived on the PC.";
            });
        });
    }

    function restore() {
        const ob = storeGet("outbox");
        if (ob && ob.length) { outbox = ob.filter(e => e && e.rid && e.ops); saveOutbox(); refresh(); flush(); }
        const d = storeGet("draft");
        if (d && d.strokes && d.strokes.length) { note.addStrokes(d.strokes); askRid = d.rid || ""; askKey = d.key || ""; }
        const p = storeGet("pending");
        if (p && p.target && Date.now() - (p.at || 0) < 12 * 3600 * 1000) {
            target = p.target; targetName = p.name || p.target;
            replyText = "You: " + (p.shown || "");
            poll(++gen, p.target, p.sent, p.since, "", p.rid || "");
            status = targetName + " is working…";
        } else if (p) storeSet("pending", null);
    }

    Component.onCompleted: {
        console.log("[remarkabit] build " + BuildInfo.app + " " + BuildInfo.id + " size " + width + "x" + height);
        restore();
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
            Shape { json: model.json; pending: model.pending; world: boardWorld }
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
        width: root.stalled ? 1180 : 1540
        text: root.docError ? "The agent's last change did not work: " + root.docError
              : root.pendingCount && root.saveFailures
                ? root.pendingCount + (root.pendingCount === 1 ? " change" : " changes") + " not saved yet (" + root.saveError +
                  "), trying again. Your drawing is kept."
              : root.status
        font.pixelSize: 30
        font.italic: true
        elide: Text.ElideRight
    }
    Text {
        id: replyLine
        x: 40; y: statusLine.y + 38
        width: root.stalled ? 1180 : 1540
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
        InkLayer { id: note; objectName: "note"; anchors.fill: parent; thickness: 5; minStep: 2 }
        PenInput {
            anchors.fill: parent
            debug: root.debug
            onDown: (x, y) => note.begin(x, y)
            onMove: (x, y) => note.add(x, y)
            onUp: { note.end(); draftTimer.restart(); }
            onRetracted: draftTimer.restart()
        }
    }
    BigButton {
        x: 1240; y: 1806
        width: 340; height: 150
        primary: true
        objectName: "askButton"
        label: root.busy ? "Reading…" : "Ask"
        enabledLook: !root.busy && root.target !== "" && (note.strokeCount > 0 || note.hasStroke)
        onTapped: root.ask()
    }
    BigButton {
        x: 1240; y: 1970
        width: 340; height: 150
        label: "Clear"
        enabledLook: note.strokeCount > 0 || note.hasStroke
        onTapped: { note.clear(); root.saveDraft(); }
    }
    BigButton {
        objectName: "checkAgain"
        visible: root.stalled && !root.busy
        x: 1240; y: board.y + board.height + 10
        width: 340; height: 110
        fontSize: 38
        label: "Check again"
        onTapped: root.checkAgain()
    }

    // ---- a question from the tab (permission prompt) ---------------------------------
    QuestionCard {
        id: questionCard
        x: 140; y: 400
        z: 1
        width: 1340
        maxHeight: 2160 - y - 60
        question: root.question
        message: root.status
        debug: root.debug
        onAnswer: (n) => root.answer(n)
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
