// Pen chat: write to one of the Claude Code tabs on the PC.
// Top: the agent's latest reply. Below: the writing area. Write, tap Send: the
// PC reads the handwriting, types it into the chosen tab, and the reply
// replaces the top block. AppLoad app for the reMarkable 2.
//
// Talks to the tablet's link agent on http://127.0.0.1:8896 (see
// link/cmd/rmlink-agent/apps.go), which forwards over the encrypted link.
import QtQuick
import "ink"
import "agent"
import "BuildInfo.js" as BuildInfo

Rectangle {
    id: root
    anchors.fill: parent
    color: "white"

    signal close
    function unloading() {
        if (heldTrying && held && !held.unsure) held.unsure = heldTrying;
        saveDraft(); gen++; closed = true;
    }

    property bool debug: true
    property string api: "http://127.0.0.1:8896/"   // the link agent (tests point it elsewhere)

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
    property bool drawMode: false       // Send sends a drawing (vectors), not handwriting
    property var pictures: []           // the reply's pictures [{id, name}]
    property var pictureData: ({})      // id -> data: URL, once fetched (only the current reply's)
    property int viewing: -1            // the picture shown full screen, -1 for none
    property var question: null         // the tab asks this (a permission prompt): {id, text, options, whole}
    property var pollArgs: null         // the reply being followed: [gen, target, sent, since]
    property var follow: null           // the same, with its progress: {gen, target, sent, since, rid, have, failures, progress, state}
    property bool reconnecting: false   // the last poll failed; retrying with backoff
    property bool stalled: false        // stopped waiting (no news for maxWaitMs): Check again
    property int maxWaitMs: 30 * 60 * 1000
    // A send's request id: kept while the pad holds the same strokes, so a
    // retry after a lost answer is never typed twice (the bridge remembers it).
    property string sendRid: ""
    property string sendKey: ""
    property bool closed: false
    // The last pad the PC read ({key, text, shown}): sending the same writing
    // again does not read it again.
    property var read: null
    // What became of the last Send, as a card above the pad: {kind: "sending" |
    // "waiting" | "failed", title, detail, buttons: [[action, label]]}.
    property var notice: null
    // A message waiting for its tab to be free: {target, name, text, shown, rid,
    // ids (its strokes, which stay on the pad), at, code (what it waits for),
    // unsure (when a try went unanswered), failures, cancelled}. This app tries
    // it, not the PC: nothing is typed once nobody could cancel it.
    property var held: null
    property real heldTrying: 0         // when the try under way started, 0 for none
    property int heldEveryMs: 3000
    // The PC remembers a request id for 30 minutes; after an unanswered try, a
    // later one could be typed twice, so waiting stops before that.
    property int maxUnsureMs: 25 * 60 * 1000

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

    function newRid() { return Date.now().toString(36) + Math.random().toString(36).slice(2, 8); }
    // Retry delays after the 1st, 2nd, 3rd failure, then the last one for ever.
    property var backoffMs: [2000, 5000, 10000, 30000]
    function backoff(n) { return backoffMs[Math.max(0, Math.min(n, backoffMs.length) - 1)]; }
    function later(ms, fn) { pollTimer.fn = fn; pollTimer.interval = ms; pollTimer.restart(); }
    Timer { id: pollTimer; property var fn: null; onTriggered: { const f = fn; fn = null; if (f) f(); } }

    // ---- kept on the tablet: the pad's draft and the reply being waited for --
    function storeGet(key) {
        if (!store.item) return null;
        try { const v = store.item.get(key); return v ? JSON.parse(v) : null; } catch (e) { return null; }
    }
    function storeSet(key, v) { if (store.item) store.item.set(key, v === null ? "" : JSON.stringify(v)); }
    function saveDraft() {
        draftTimer.stop();
        const st = ink.strokes();
        storeSet("draft", st.length ? { strokes: st, mode: drawMode, rid: sendRid, key: sendKey } : null);
        const h = held;
        if (!h) { storeSet("held", null); return; }
        const now = ink.strokeIds();
        storeSet("held", { target: h.target, name: h.name, text: h.text, shown: h.shown, rid: h.rid, at: h.at, code: h.code,
                           unsure: h.unsure, n: h.ids.filter(id => now.indexOf(id) >= 0).length });
    }
    Timer { id: draftTimer; interval: 1500; onTriggered: root.saveDraft() }   // after palm rejection has had its say
    function restore() {
        const d = storeGet("draft");
        if (d && d.strokes && d.strokes.length) {
            ink.addStrokes(d.strokes);
            drawMode = !!d.mode;
            sendRid = d.rid || ""; sendKey = d.key || "";
        }
        const p = storeGet("pending");
        if (p && p.target && Date.now() - (p.at || 0) < 12 * 3600 * 1000) {
            target = p.target; targetName = p.name || p.target;
            youWrote = p.shown || "";
            status = "Waiting for the reply from " + targetName + "…";
            poll(++gen, p.target, p.sent, p.since, "", p.rid || "");
        } else if (p) storeSet("pending", null);
        const h = storeGet("held");
        if (h && h.target && h.text && Date.now() - (h.at || 0) < 12 * 3600 * 1000) {
            const all = ink.strokeIds();
            h.ids = all.slice(0, h.n || 0);     // strokes written later come after them
            if (h.ids.length === all.length) read = { key: padKey(), text: h.text, shown: h.shown };
            hold(h);
        } else if (h) {
            storeSet("held", null);
            fail("old", h.name || "the tab", {});
        }
    }

    function loadTabs() {
        if (!busy && !waiting) status = "Loading your agent tabs…";
        call("chat.tabs", {}, function (r) {
            if (!r.ok) { if (!waiting) status = "Can't reach the PC: " + r.error; return; }
            tabs = r.data.tabs || [];
            if (tabs.length === 0) { if (!waiting) status = "No Claude tabs are open on the PC."; return; }
            // No default: a message should never land in a tab nobody chose. The
            // tab chosen last time counts as chosen if it is still open under the
            // same name (tmux reuses window ids).
            if (target && !tabs.some(t => t.target === target)) { target = ""; targetName = ""; }
            if (!target && store.item) {
                const last = store.item.get("target"), name = store.item.get("name");
                const t = tabs.find(t => t.target === last && t.name === name);
                if (t) { target = t.target; targetName = t.name; }
            }
            if (!busy && !waiting && !stalled)
                status = target ? "Write below, then tap Send." : "Choose a tab at the top, then write below.";
        });
    }

    function pick(t) {
        target = t.target;
        targetName = t.name;
        picker.visible = false;
        if (store.item) { store.item.set("target", t.target); store.item.set("name", t.name); }
        if (notice && notice.kind === "failed") {
            notice = null;
            status = "Tap Send to send it to " + targetName + ".";
        } else if (!busy && !waiting) status = "Write below, then tap Send.";
    }

    function padKey() { return JSON.stringify([drawMode, ink.strokes()]); }

    // orWait: if the tab cannot take it now, wait for it whatever the reason.
    // Without it, only a busy agent is waited for.
    function send(orWait) {
        if (busy) return;
        if (held) { status = "Already waiting to send to " + held.name + ". Cancel it to change it."; return; }
        if (!ink.strokeCount && !ink.hasStroke) { status = "Nothing to send yet: write below first."; return; }
        if (!target) {
            notice = { kind: "failed", title: "Not sent: no tab is chosen",
                       detail: "Choose which agent gets it, then tap Send again. Your writing stays here.",
                       buttons: [["tab", "Choose a tab"], ["ok", "OK"]] };
            return;
        }
        const strokes = ink.strokes(), ids = ink.strokeIds();   // only these are cleared when it is sent
        const draw = drawMode, tgt = target, name = targetName, pk = padKey();
        let req = { target: tgt, strokes: strokes };
        if (draw) { req.mode = "draw"; req.size = [pad.width, pad.height]; }
        const key = JSON.stringify(req);
        if (key !== sendKey || !sendRid) { sendKey = key; sendRid = newRid(); }
        const rid = sendRid;
        const known = read && read.key === pk ? read : null;
        if (known) req = { target: tgt, text: known.text };
        req.rid = rid;
        req.refusals = true;
        busy = true;
        status = known ? "Sending…" : draw ? "Sending your drawing…" : "Reading your writing…";
        notice = { kind: "sending", title: "Sending to " + name + "…",
                   detail: known || draw ? "" : "The PC is reading your writing. This takes a few seconds.", buttons: [] };
        if (debug) console.log("[remarkabit] chat send " + strokes.length + " strokes to " + tgt + " rid " + rid);
        call("chat.send", req, function (r) {
            if (closed) return;
            busy = false;
            const code = sendCode(r), d = r.data || {};
            if (r.ok && !code) {
                sent({ target: tgt, name: name, rid: rid, ids: ids, text: d.text, since: d.since,
                       shown: known ? known.shown : d.shown || d.text });
                return;
            }
            if (d.text) read = { key: pk, text: d.text, shown: known ? known.shown : d.shown || d.text };
            if (d.text && (code === "busy" || orWait === true && canWait(code))) {
                hold({ target: tgt, name: d.tab || name, text: d.text, shown: read.shown, rid: rid, ids: ids,
                       at: Date.now(), code: code });
            } else fail(code, name, r);
            saveDraft();
        });
    }

    // m was typed into its tab: clear its strokes and follow the reply.
    function sent(m) {
        const before = waiting && follow && follow.target === m.target ? follow : null;
        ink.removeStrokes(m.ids);       // what was written meanwhile stays
        if (sendRid === m.rid) { sendRid = ""; sendKey = ""; }
        read = null;
        held = null;
        notice = null;
        saveDraft();
        youWrote = m.shown;
        picGen++; pictures = []; pictureData = ({});
        viewing = -1;
        status = m.name + " is working…";
        question = null;
        reconnecting = false;
        storeSet("pending", { target: m.target, name: m.name, sent: m.text, since: m.since, rid: m.rid,
                              shown: youWrote, at: Date.now() });
        const g = ++gen;
        poll(g, m.target, m.text, m.since, "", m.rid);
        // The tab took this message, so its turn before is over; if that
        // reply's end was not here yet, get it, until the new reply starts.
        if (before) call("chat.reply", { target: before.target, sent: before.sent, since: before.since, wait: 0,
                                         have: "", asked: "", whole: true }, function (r) {
            if (closed || g !== gen || !follow || follow.have !== "" || !r.ok || !r.data || !r.data.text) return;
            replyText = plain(r.data.text);
            page = 0;
            if (r.data.pictures && r.data.pictures.length) showPictures(r.data.pictures);
        });
    }

    // ---- a send that did not work, in plain words ------------------------------
    // Why the PC did not type it: its code, or for an older bridge its error
    // text. "" when it was sent, and when nobody knows (a lost answer).
    function sendCode(r) {
        if (r.ok) return r.data && r.data.notSent || "";
        const e = String(r.error);
        for (const [re, code] of [[/input box is not empty/, "draft"], [/agent is busy/, "busy"], [/menu or question/, "prompt"],
                                  [/does not show an empty input box/, "notready"], [/changed while typing/, "changed"],
                                  [/starts with \/ ! or #/, "command"], [/not running Claude|no Claude tab/, "gone"],
                                  [/could not read the writing|transcription failed/, "unread"],
                                  [/not connected to the PC/, "offline"]])
            if (re.test(e)) return code;
        return "";
    }
    // The tab will be free by itself or when somebody deals with it there.
    // "changed" is not one: somebody is typing there right now.
    function canWait(code) { return ["busy", "draft", "prompt", "notready"].indexOf(code) >= 0; }

    function fail(code, name, r) {
        const kept = " Your writing is still below.";
        const wait = ["wait", "Wait and send"], retry = ["retry", "Try again"], tab = ["tab", "Another tab"], ok = ["ok", "OK"];
        const read = r.data && r.data.text ? "The PC read: “" + short(r.data.shown || r.data.text) + "”. " : "";
        const t = {
            draft: ["Not sent: " + name + " already has unsent text in it",
                    "That text was left alone." + kept + " Send or clear that text on the PC, or let your message wait until it is gone.",
                    [wait, tab, ok]],
            prompt: ["Not sent: " + name + " is asking a question", "Answer it first, or let your message wait until it is answered." + kept,
                     [wait, tab, ok]],
            notready: ["Not sent: " + name + " is not ready for a message", "Its input box is not on the screen." + kept, [wait, tab, ok]],
            busy: ["Not sent: " + name + " is busy", "Tap Try again when it is done." + kept, [retry, tab, ok]],
            changed: ["Not sent: " + name + " changed while your message was being typed",
                      "Somebody may be using it on the PC. Have a look there, then try again." + kept, [retry, tab, ok]],
            command: ["Not sent: it starts with /, ! or #", read + "The agent would run that as a command. Start with a word instead.", [ok]],
            gone: ["Not sent: " + name + " is closed or was renamed", "Choose a tab, then tap Send again." + kept, [["tab", "Choose a tab"], ok]],
            unread: ["Not sent: the PC could not read your writing", "Try again, or write it more clearly.", [retry, ok]],
            offline: ["Can't reach the PC", "Try again when the tablet is online. It will not be sent twice." + kept, [retry, ok]],
            old: ["Not sent: a message from more than 12 hours ago", "It was still waiting for " + name + ". Tap Send if you still want to send it." , [ok]],
            unsure: ["Not confirmed: it may have been sent to " + name,
                     "The PC stopped answering while it was being sent. Look at the tab before you send it again." + kept, [ok]]
        }[code] || ["Not confirmed: the PC did not say if it was sent",
                    "Tap Try again: it will not be sent twice." + kept + " (" + r.error + ")", [retry, ok]];
        notice = { kind: "failed", title: t[0], detail: t[1], buttons: t[2] };
        status = t[0] + (code === "" ? ". Tap Try again (it will not be sent twice)." : ".");
    }
    function short(t) { t = String(t); return t.length > 140 ? t.slice(0, 140) + "…" : t; }

    function act(what) {
        if (what === "cancel") { cancelHeld(); return; }
        notice = null;
        if (what === "retry") send();
        else if (what === "wait") send(true);
        else if (what === "tab") { picker.visible = true; loadTabs(); }
    }

    // ---- a message waiting for its tab -------------------------------------------
    function hold(h) {
        h.failures = 0;
        h.cancelled = false;
        held = h;
        showHeld();
        status = "Waiting to send to " + h.name + ".";
        holdTimer.interval = heldEveryMs;
        holdTimer.restart();
    }
    Timer { id: holdTimer; onTriggered: root.tryHeld() }
    function showHeld() {
        const h = held;
        const t = h.failures ? ["Waiting: can't reach the PC", "Pen chat keeps trying to send your message to " + h.name + "."]
            : h.code === "draft" ? ["Waiting: " + h.name + " has unsent text in it", "Your message will be sent when that text is sent or cleared on the PC."]
            : h.code === "prompt" ? ["Waiting: " + h.name + " is asking a question", "Your message will be sent when it is answered."]
            : h.code === "notready" ? ["Waiting: " + h.name + " is not ready yet", "Your message will be sent when it is."]
            : ["Waiting: " + h.name + " is busy", "Your message will be sent when it is done."];
        const n = { kind: "waiting", title: t[0], detail: t[1] + " Keep pen chat open.\n“" + short(h.shown) + "”",
                    buttons: [["cancel", "Cancel"]] };
        if (h.cancelled) { n.title = "Cancelling…"; n.detail = "Making sure it was not sent just now."; n.buttons = []; }
        if (!notice || notice.title !== n.title || notice.detail !== n.detail) notice = n;   // e-ink: redraw only news
    }
    function tryHeld() {
        const h = held;
        if (!h || heldTrying || closed) return;
        if (h.unsure && Date.now() - h.unsure > maxUnsureMs) { dropHeld("unsure", {}); return; }
        const t0 = Date.now();
        heldTrying = t0;
        call("chat.send", { target: h.target, tab: h.name, text: h.text, rid: h.rid, refusals: true }, function (r) {
            heldTrying = 0;
            if (closed || held !== h) return;
            const code = sendCode(r), d = r.data || {};
            if (r.ok && !code) {
                const late = h.cancelled;
                sent({ target: h.target, name: h.name, rid: h.rid, ids: h.ids, text: d.text, since: d.since, shown: h.shown });
                if (late) status = "Too late to cancel: " + h.name + " already has it.";
                return;
            }
            // "offline" never left the tablet; no code at all is a lost answer.
            if (!code) h.unsure = h.unsure || t0;
            else if (code !== "offline") h.unsure = 0;      // the PC knows this id, and says it was not typed
            if (h.cancelled) { cancelHeld(); return; }
            if (!code || code === "offline") h.failures++;
            else if (canWait(code)) { h.failures = 0; h.code = code; }
            else { dropHeld(code, r); return; }
            showHeld();
            holdTimer.interval = h.failures ? backoff(h.failures) : heldEveryMs;
            holdTimer.restart();
        });
    }
    function dropHeld(code, r) {
        const h = held;
        held = null;
        holdTimer.stop();
        fail(code, h.name, r);
        saveDraft();
    }
    function cancelHeld() {
        const h = held;
        if (!h) return;
        h.cancelled = true;
        holdTimer.stop();
        if (heldTrying) { showHeld(); return; }     // its answer says whether it was in time
        if (h.unsure) { dropHeld("unsure", {}); return; }
        held = null;
        notice = null;
        status = "Cancelled: nothing was sent." + (ink.strokeCount ? " Your writing is still below." : "");
        saveDraft();
    }

    // Follow the reply with long polls. A failed poll is retried with backoff
    // (2, 5, 10, then every 30 s) and polling resumes when the link is back; it
    // stops only when the reply is done, or with Check again after maxWaitMs
    // without any news.
    function poll(myGen, tgt, sent, since, have, rid) {
        if (myGen !== gen) return;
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
            if (myGen !== gen || follow !== f) return;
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
            if (d.text && d.text !== f.have) {
                const first = replyText === "" || f.have === "";
                replyText = plain(d.text);
                if (first) page = 0;            // a new reply opens at its first page
                f.have = d.text;
                news = true;
            }
            if (news) f.progress = Date.now();
            if (d.state === "done") {
                waiting = false;
                follow = null;
                storeSet("pending", null);
                showPictures(d.pictures || []);
                status = "Reply from " + targetName + ". Write again below.";
                return;
            }
            if (Date.now() - f.progress > maxWaitMs) { giveUp(); return; }
            // A poll that comes back at once with nothing new must not spin.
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
            // The card stays until the next poll says the question is gone.
            status = "Answered " + n + ". Waiting for " + targetName + "…";
        });
    }

    // Only the current reply's pictures are kept in memory, and only while
    // they are looked at (or were, in the last two minutes).
    property int picGen: 0              // bumps with every new reply's pictures
    function showPictures(list) {
        picGen++;
        pictures = list;
        const d = {};
        for (const p of list) if (pictureData[p.id]) d[p.id] = pictureData[p.id];
        pictureData = d;
        if (list.length === 0) return;
        if (viewing === 0) fetchPictures();
        else viewing = 0;               // a reply with pictures opens on the first (and fetches them)
    }
    function fetchPictures() {
        const g = picGen;
        for (const p of pictures) {
            if (pictureData[p.id]) continue;
            call("chat.image", { id: p.id }, function (r) {
                if (g !== picGen) return;               // a newer reply: not needed
                if (!r.ok) { status = "Could not load " + p.name + ": " + r.error; return; }
                const d = Object.assign({}, pictureData);
                d[p.id] = "data:image/png;base64," + r.data.png;
                pictureData = d;
            });
        }
    }
    onViewingChanged: {
        if (viewing >= 0) { freePictures.stop(); fetchPictures(); }
        else freePictures.restart();
    }
    Timer { id: freePictures; interval: 120000; onTriggered: if (root.viewing < 0) root.pictureData = ({}) }

    // Markdown read badly on paper: drop the symbols, keep the words.
    function plain(t) {
        return t.replace(/```[a-z]*\n?/g, "").replace(/\*\*|__|`/g, "").replace(/^#+\s*/gm, "")
                .replace(/^\s*[-*]\s+/gm, "• ").replace(/\[([^\]]+)\]\([^)]+\)/g, "$1");
    }

    Component.onCompleted: {
        console.log("[remarkabit] build " + BuildInfo.app + " " + BuildInfo.id + " size " + width + "x" + height);
        restore();
        loadTabs();
    }

    // ---- buttons ---------------------------------------------------------------
    component BigButton: Rectangle {
        id: btn
        property string label
        property bool primary: false
        property bool enabledLook: true
        property int fontSize: 44
        property bool wrap: false       // up to two lines, for long labels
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
        height: fullHeight - (noticeCard.visible ? noticeCard.height + 20 : 0)
        readonly property real fullHeight: 900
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
        BigButton {
            objectName: "checkAgain"
            visible: root.stalled && !root.busy
            anchors.left: parent.left
            anchors.bottom: parent.bottom
            anchors.margins: 16
            width: 400; height: 90
            label: "Check again"
            onTapped: root.checkAgain()
        }
        Row {
            id: pager
            visible: pageView.pages > 1 || root.pictures.length > 0
            anchors.right: parent.right
            anchors.bottom: parent.bottom
            anchors.margins: 16
            spacing: 20
            BigButton {
                objectName: "showPictures"
                visible: root.pictures.length > 0
                width: 330; height: 90
                label: root.pictures.length === 1 ? "Picture" : root.pictures.length + " pictures"
                onTapped: root.viewing = 0
            }
            Text {
                visible: pageView.pages > 1
                anchors.verticalCenter: parent.verticalCenter
                text: "Page " + (Math.min(root.page, pageView.pages - 1) + 1) + " of " + pageView.pages
                font.pixelSize: 32
            }
            BigButton {
                objectName: "pagePrev"
                visible: pageView.pages > 1
                width: 150; height: 90
                label: "◀"
                enabledLook: root.page > 0
                onTapped: root.page = Math.max(0, root.page - 1)
            }
            BigButton {
                objectName: "pageNext"
                visible: pageView.pages > 1
                width: 150; height: 90
                label: "▶"
                enabledLook: root.page < pageView.pages - 1
                onTapped: root.page = Math.min(pageView.pages - 1, root.page + 1)
            }
        }
    }

    // ---- what became of Send: sending, waiting, or not sent and what to do --------
    // Between the reply (which gives up the room) and the pad, so that neither
    // the writing nor the reply is covered.
    Rectangle {
        id: noticeCard
        objectName: "noticeCard"
        visible: root.notice !== null
        x: replyBox.x
        y: replyBox.y + replyBox.fullHeight - height
        width: replyBox.width
        height: noticeHead.height + noticeBody.height + (noticeBody.height > 0 ? 48 : 0)
        radius: 18
        border.width: 6
        border.color: "black"
        Rectangle {
            id: noticeHead
            width: parent.width
            height: noticeTitle.height + 40
            radius: 18
            color: "black"
            Text {
                id: noticeTitle
                objectName: "noticeTitle"
                x: 30; y: 20
                width: parent.width - 60
                text: root.notice ? root.notice.title : ""
                textFormat: Text.PlainText
                color: "white"
                font.pixelSize: 48
                font.bold: true
                wrapMode: Text.Wrap
                maximumLineCount: 3
                elide: Text.ElideRight
            }
        }
        Column {
            id: noticeBody
            x: 30; y: noticeHead.height + 24
            width: parent.width - 60
            spacing: 24
            Text {
                visible: text !== ""
                width: parent.width
                text: root.notice ? root.notice.detail : ""
                textFormat: Text.PlainText
                font.pixelSize: 38
                wrapMode: Text.Wrap
            }
            Row {
                visible: noticeButtons.count > 0
                spacing: 24
                Repeater {
                    id: noticeButtons
                    model: root.notice ? root.notice.buttons : []
                    BigButton {
                        required property var modelData
                        required property int index
                        objectName: "notice_" + modelData[0]
                        width: 460; height: 110
                        primary: index === 0 && root.notice.kind === "failed"
                        label: modelData[1]
                        onTapped: root.act(modelData[0])
                    }
                }
            }
        }
    }

    // ---- a question from the tab (permission prompt), over the reply -----------
    // It may grow over the pad for long choices; its text is paged.
    QuestionCard {
        id: questionCard
        x: replyBox.x; y: replyBox.y
        z: 1
        width: replyBox.width
        minHeight: replyBox.fullHeight
        maxHeight: root.height - y - 40 - 120 - 24
        question: root.question
        message: root.status
        debug: root.debug
        onAnswer: (n) => root.answer(n)
    }

    Text {
        id: statusLine
        x: 40; y: replyBox.y + replyBox.fullHeight + 14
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
        Repeater {          // faint lines to write on (none for drawing)
            model: root.drawMode ? 0 : Math.max(0, Math.floor(pad.height / 130))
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
            onUp: { ink.end(); draftTimer.restart(); }
            onRetracted: draftTimer.restart()
        }
    }

    Row {
        x: 40; y: parent.height - 40 - 120
        spacing: 30
        BigButton {
            objectName: "clearButton"
            width: 380
            label: "Clear"
            enabledLook: ink.strokeCount > 0 || ink.hasStroke
            onTapped: { ink.clear(); root.cancelHeld(); root.saveDraft(); }   // a waiting message goes too
        }
        BigButton {
            objectName: "modeButton"
            width: 380
            label: root.drawMode ? "Mode: Draw" : "Mode: Write"
            onTapped: { root.drawMode = !root.drawMode; root.saveDraft(); }
        }
        BigButton {
            width: 1620 - 80 - 30 * 2 - 380 * 2
            primary: true
            objectName: "sendButton"
            label: root.held ? "Waiting…" : root.busy ? (root.drawMode ? "Sending…" : "Reading…") : root.drawMode ? "Send drawing" : "Send"
            enabledLook: !root.busy && !root.held && root.target !== "" && (ink.strokeCount > 0 || ink.hasStroke)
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


    // ---- a reply's pictures, full screen ----------------------------------------
    Rectangle {
        id: viewer
        objectName: "viewer"
        visible: root.viewing >= 0 && root.viewing < root.pictures.length
        anchors.fill: parent
        color: "white"
        readonly property var pic: visible ? root.pictures[root.viewing] : null
        MouseArea { anchors.fill: parent }     // nothing underneath takes taps
        Row {
            id: viewerBar
            x: 40; y: 30
            spacing: 22
            Text {
                width: 1620 - 80 - 22 * 3 - 150 * 2 - 200
                height: 120
                verticalAlignment: Text.AlignVCenter
                elide: Text.ElideMiddle
                font.pixelSize: 40
                font.bold: true
                text: viewer.pic ? viewer.pic.name + (root.pictures.length > 1
                      ? "   (" + (root.viewing + 1) + " of " + root.pictures.length + ")" : "") : ""
            }
            BigButton {
                width: 150; label: "◀"
                visible: root.pictures.length > 1
                enabledLook: root.viewing > 0
                onTapped: root.viewing = Math.max(0, root.viewing - 1)
            }
            BigButton {
                width: 150; label: "▶"
                visible: root.pictures.length > 1
                enabledLook: root.viewing < root.pictures.length - 1
                onTapped: root.viewing = Math.min(root.pictures.length - 1, root.viewing + 1)
            }
            BigButton { objectName: "viewerBack"; width: 200; label: "Back"; onTapped: root.viewing = -1 }
        }
        Image {
            id: picture
            x: 40; y: viewerBar.y + viewerBar.height + 30
            width: parent.width - 80
            height: parent.height - y - 40
            fillMode: Image.PreserveAspectFit
            asynchronous: true
            smooth: true
            source: viewer.pic && root.pictureData[viewer.pic.id] ? root.pictureData[viewer.pic.id] : ""
        }
        Text {
            anchors.centerIn: picture
            visible: picture.status !== Image.Ready
            text: picture.status === Image.Error ? "This picture could not be shown." : "Loading the picture…"
            font.pixelSize: 40
            color: "#707070"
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
