// PenInput: pen drawing input for remarkabit apps.
// See lib/ink/README.md for the API and how it works.
//
// The rule (from the person writing, 2026-12-25): once a pen stroke has begun,
// every sample of it is kept: nothing is dropped, cut or retracted, and a hand
// on the screen never changes a stroke. Rejection may only ever act right at
// the palm's own contacts, away from the writing; when in doubt, keep the ink.
//
// How: on the tablet the pen comes straight from the digitizer (/dev/input/
// event1), streamed by the link agent over a loopback WebSocket (PenStream).
// The digitizer reports only the pen, so a stroke is simply tip down to tip
// up, and touch takes no part in it. That matters because xochitl hands the
// pen to apps as mouse events and a palm moves, presses and releases the same
// mouse: Qt then cancels or restarts the pen's stroke (the user's try on
// 2026-12-25: "pen up (canceled)", "new press before the release", "grab lost
// while down"). In stream mode the mouse events this MouseArea gets are used
// for nothing but evidence; the area still takes them, so nothing under the
// drawing area sees them.
//
// A stroke from the stream belongs to the PenInput the pen came down on: the
// point is inside it, it is visible, and no other item (a dialog, a card) is on
// top there.
//
// Whenever the stream is not live (the desktop preview, an agent too old to
// stream, before it connects, after it drops, while the agent has lost the
// digitizer) the mouse is used, as before the stream: no retraction; during a
// stroke only a sample inside a touch contact's region and away from the line
// is left out. A stroke the stream drops mid-way goes on by mouse. One the
// mouse is drawing when the stream comes back goes on from the digitizer: as
// the same stroke if the pen is near where the mouse is, otherwise (the mouse
// lags far behind, or it is a palm's) as a new one. If the pen has lifted by then, the mouse
// finishes its stroke.
import QtQuick
import "PenState.js" as PenState

MouseArea {
    id: pen
    signal down(real x, real y)
    signal move(real x, real y)
    signal up()
    signal retracted(int samples, int points)   // no longer emitted: nothing is retracted

    property bool acceptTouch: false    // desktop preview: every mouse event is the pen
    property bool debug: false
    readonly property bool penIsDown: _down
    property int moves: 0
    property int rejected: 0
    property bool penNear: false
    property int nearMs: 1500           // how long after the pen was seen it still counts as near

    // Touch contacts (only for buttons, TapArea, and the mouse fallback).
    property real regionPad: 36         // px added around each contact's own size
    property real minContact: 24        // px: contact size when the touchscreen reports none
    property int lingerMs: 300          // a lifted contact's region stays this long
    property real joinPx: 200           // the stream back mid-stroke: a mouse stroke this close is the pen's
    property real keepPx: 80            // mouse fallback: a sample this close to the line is always kept

    // The digitizer stream (PenStream). Strokes come from it while it is live
    // (connected, and the agent has the digitizer); otherwise from the mouse.
    property var stream: streamLoader.item
    property alias streamActive: streamLoader.active   // tests turn it on in the preview
    readonly property bool streaming: !acceptTouch && !!stream && stream.live
    property real penSlop: 10           // px a hovering pen must move to count as near (a parked one jitters)

    preventStealing: true
    acceptedButtons: Qt.LeftButton
    hoverEnabled: true

    property bool _down: false
    property var _why: ({})
    property real _lastX: 0
    property real _lastY: 0
    property real _lastT: 0

    Component.onCompleted: PenState.add(pen)
    Component.onDestruction: PenState.remove(pen)

    // ---- the stream -------------------------------------------------------------
    Loader {
        id: streamLoader
        // Not in the headless desktop preview (no digitizer), unless a test turns it on.
        active: !pen.acceptTouch && Qt.platform.pluginName !== "offscreen"
        source: "PenStream.qml"
    }
    Connections {
        target: pen.stream
        ignoreUnknownSignals: true
        function onSample(t, x, y, p, flags) { pen._streamSample(t, x, y, p, flags); }
        function onLiveChanged() {
            const live = pen.stream.live;
            if (pen.debug) console.log("[remarkabit] pen stream " + (live ? "live" : "down"));
            pen._sFresh = live;
            pen._sLate = false;
            if (live) return;
            // The stream went away mid-stroke: the same stroke goes on by mouse.
            if (pen._sDown) {
                pen._sDown = false;
                console.log("[remarkabit] pen stream down mid-stroke after " + pen._sSamples + " samples: the stroke goes on by mouse");
                liftTimer.restart();
            }
            pen._sTip = false;
            pen._sEraser = false;
        }
    }

    property bool _sTip: false          // the digitizer says the tip is down
    property bool _sDown: false         // ...and the stroke is this PenInput's
    property bool _sEraser: false
    property bool _sFresh: false        // (re)connected, no sample yet: a tip may be mid-stroke
    property bool _sLate: false         // mid-stroke since the stream came back, and no stroke here (yet)
    // The mouse began this stroke and the digitizer has not taken it over: the
    // mouse goes on drawing it, also when the stream is back.
    readonly property bool _mouseStroke: _down && !_sDown
    property int _sSamples: 0           // samples of the current stroke from the digitizer
    property int _sMouse: 0             // Qt mouse moves seen during it (evidence only)
    property real _hovX: -1e9
    property real _hovY: -1e9

    // ---- where the time goes (only while debug) ----------------------------------
    // Per frame of a stroke, in ms: from the digitizer's report to here (the
    // agent and the socket), waiting for the frame to start, and drawing it (up
    // to its pixels handed to the screen driver). The panel's own time comes on
    // top. One line per stroke in the journal; pure bookkeeping, no effect on ink.
    property var _lat: null
    function _latSample(t) {
        const now = Date.now();
        if (_lat.arrive.length < 2000) _lat.arrive.push(now - t);
        if (!_lat.t) { _lat.t = t; _lat.at = now; }
    }
    Connections {
        target: pen._lat ? pen.Window.window : null
        ignoreUnknownSignals: true
        function onAfterAnimating() { if (pen._lat && pen._lat.t) pen._lat.frame = Date.now(); }
        function onFrameSwapped() {
            const l = pen._lat;
            if (!l || !l.t || !l.frame) return;
            const now = Date.now();
            l.wait.push(l.frame - l.at); l.draw.push(now - l.frame); l.all.push(now - l.t);
            l.t = 0; l.frame = 0;
        }
    }
    function _latReport() {
        const l = _lat;
        _lat = null;
        if (!l || l.all.length < 5) return;
        const s = a => { a.sort((x, y) => x - y); return a[a.length >> 1] + "/" + a[Math.floor(a.length * 0.95)] + "/" + a[a.length - 1]; };
        console.log("[remarkabit] pen latency ms (median/p95/max): report to app " + s(l.arrive) + ", wait " + s(l.wait) +
                    ", draw " + s(l.draw) + ", total " + s(l.all) + "; " + l.all.length + " frames, " + PenState.items() + " ink items");
    }

    function _streamSample(t, sx, sy, p, flags) {
        const tip = (flags & 1) !== 0;
        const q = pen.mapFromItem(null, sx, sy);
        const fresh = _sFresh;
        _sFresh = false;
        if (!tip && (flags & 2) && q.x >= 0 && q.y >= 0 && q.x <= width && q.y <= height &&
            (Math.abs(q.x - _hovX) > penSlop || Math.abs(q.y - _hovY) > penSlop)) {
            // Hovering over the area and moving: near (a parked pen jitters in place).
            _hovX = q.x; _hovY = q.y;
            _seen();
        }
        // A stroke starts where the agent says so (flag 8); an older agent
        // does not mark it, and then a tip seen first right after connecting
        // may be mid-stroke.
        const start = tip && (pen.stream && pen.stream.marks ? (flags & 8) !== 0 : !_sTip && !fresh);
        if (start) {
            _sTip = true;
            _sLate = false;
            _sEraser = (flags & 4) !== 0;
            if (_mouseStroke) _finish("a new stroke from the digitizer");
            if (_sEraser) { if (debug) console.log("[remarkabit] eraser end down: not inked"); return; }
            if (_owns(sx, sy, q)) _streamDown(q, t);
            return;
        }
        if (tip && (!_sTip || _sLate && _mouseStroke)) {
            // Mid-stroke (after a reconnect, or the agent started while the pen
            // was down). If the mouse is drawing here, the digitizer takes over:
            // the same stroke if the pen is near where the mouse is (it may lag:
            // a short straight line then stands for what it had not drawn yet),
            // else a new one, since the mouse's may be a palm's. If the mouse is not
            // drawing, the stroke is another area's, or the mouse is so late
            // that its press is still to come (onPressed, _sLate).
            _sTip = true;
            _sEraser = (flags & 4) !== 0;
            _sLate = !_mouseStroke && !_sEraser;
            const away = Math.max(Math.abs(q.x - _lastX), Math.abs(q.y - _lastY));
            if (_mouseStroke && !_sEraser && (away <= keepPx || away <= joinPx && !inPalmRegion(_lastX, _lastY))) {
                _sDown = true;
                _sSamples = 1;
                _sMouse = 0;
                liftTimer.stop();
                if (debug) console.log("[remarkabit] pen stroke drawn by mouse goes on from the digitizer");
                _deliver(false, q.x, q.y);
            } else if (_mouseStroke) {
                _finish("the digitizer has the pen elsewhere");
                if (!_sEraser && _owns(sx, sy, q)) _streamDown(q, t);
            }
            return;
        }
        // The pen has lifted: the mouse may lag, but not for long.
        if (!tip && _mouseStroke && !liftTimer.running) liftTimer.start();
        if (!tip && _sTip) {            // tip up
            _sTip = false;
            _sEraser = false;
            _sLate = false;
            if (_sDown) _streamUp("lifted");
            return;
        }
        if (_sDown) {
            _sSamples++;
            moves++;
            if (_lat) _latSample(t);
            _deliver(false, q.x, q.y);
        }
    }

    function _streamDown(q, t) {
        _sDown = true;
        _down = true;
        _sSamples = 1;
        _sMouse = 0;
        moves = 0;
        rejected = 0;
        _seen();
        if (debug) {
            console.log("[remarkabit] pen down " + Math.round(q.x) + "," + Math.round(q.y) + " (digitizer)");
            _lat = { t: 0, at: 0, frame: 0, arrive: [], wait: [], draw: [], all: [] };
            _latSample(t);
        }
        _deliver(true, q.x, q.y);
    }

    function _streamUp(how) {
        _sDown = false;
        _down = false;
        _seen();                        // near for nearMs more, then not (a pen lifted away stops sending)
        if (debug) console.log("[remarkabit] pen up (" + how + ", digitizer): " + _sSamples +
                               " samples from the digitizer, all inked; " + _sMouse + " Qt mouse moves meanwhile");
        pen.up();
        _latReport();
    }

    // The stroke is ours: it starts inside this area, which is visible, and no
    // other item is on top at that point.
    function _owns(sx, sy, q) {
        if (!pen.visible || !pen.enabled || q.x < 0 || q.y < 0 || q.x > width || q.y > height) return false;
        const win = pen.Window.window;
        let it = win ? win.contentItem : null;
        let deepest = null;
        for (let n = 0; it && n < 64; n++) {
            const p = it.mapFromItem(null, sx, sy);
            const c = it.childAt(p.x, p.y);
            if (!c) break;
            deepest = c;
            it = c;
        }
        // Inside this area, or inside the item it fills (the pad, with the ink
        // layer drawn over it).
        for (let a = deepest; a; a = a.parent)
            if (a === pen || a === pen.parent) return true;
        if (debug) console.log("[remarkabit] pen stroke at " + Math.round(q.x) + "," + Math.round(q.y) + " is not this area's: something is on top");
        return deepest === null;
    }

    // ---- touch contacts ----------------------------------------------------------
    // Takes every touch on the drawing area, so Qt makes no mouse events from
    // them, and reports each contact with its size (for TapArea and the mouse
    // fallback; touch never touches a stroke from the stream).
    MultiPointTouchArea {
        id: touchArea
        anchors.fill: parent
        mouseEnabled: false
        maximumTouchPoints: 10
        onPressed: (tps) => { for (const tp of tps) pen._contact(tp, "down"); }
        onUpdated: (tps) => { for (const tp of tps) pen._contact(tp, "move"); }
        onReleased: (tps) => { for (const tp of tps) pen._contact(tp, "up"); }
        onCanceled: (tps) => { for (const tp of tps) pen._contact(tp, "cancel"); }
    }

    property var _contacts: ({})
    property int _ncontacts: 0
    function _contact(tp, what) {
        const now = Date.now();
        const a = tp.area, size = a ? Math.max(a.width, a.height) : 0;
        const r = Math.max(minContact, size) / 2 + regionPad;
        let c = _contacts[tp.pointId];
        if (!c) { c = { t0: now }; _contacts[tp.pointId] = c; }
        c.x = tp.x; c.y = tp.y; c.r = r; c.seen = now;
        if (what === "move" && c.live) return;      // a resting palm reports many moves a second
        c.live = what === "down" || what === "move";
        c.until = c.live ? 0 : now + lingerMs;
        _ncontacts = Object.keys(_contacts).length;
        if (debug && what !== "move") console.log("[remarkabit] touch " + what + " " + tp.pointId + " at " +
                                                  Math.round(tp.x) + "," + Math.round(tp.y) + " size " + Math.round(size));
    }

    // Inside a touch contact's padded box (or one that lifted a moment ago).
    function inPalmRegion(x, y) {
        if (acceptTouch) return false;
        const now = Date.now();
        for (const k in _contacts) {
            const c = _contacts[k];
            if (!c.live && c.until < now) { delete _contacts[k]; continue; }
            if (Math.abs(c.x - x) <= c.r && Math.abs(c.y - y) <= c.r) return true;
        }
        return false;
    }
    function _isTouchEcho(x, y) { return inPalmRegion(x, y); }   // used by TapArea

    function _seen() {
        penNear = true;
        nearTimer.restart();
    }
    Timer {
        id: nearTimer
        interval: pen.nearMs
        onTriggered: pen.penNear = pen._down
    }

    function _reject(why, x, y) {
        rejected++;
        _why[why] = (_why[why] || 0) + 1;
        if (debug) console.log("[remarkabit] pen reject " + why + " at " + Math.round(x) + "," + Math.round(y));
    }

    function _deliver(isDown, x, y) {
        PenState.sampleId = PenState.nextId();
        if (isDown) pen.down(x, y); else pen.move(x, y);
        PenState.sampleId = 0;
        _lastX = x; _lastY = y; _lastT = Date.now();
    }

    function _finish(how) {
        _down = false;
        liftTimer.stop();
        if (debug) console.log("[remarkabit] pen up (" + how + ", mouse) after " + moves + " moves, " + rejected + " left out " + JSON.stringify(_why));
        pen.up();
    }

    // ---- the mouse (fallback, and evidence in stream mode) ------------------------
    // A palm can take the mouse grab with no release; the pen's moves then still
    // arrive ungrabbed with the button held, and a pause of liftMs means it lifted.
    property int liftMs: 120
    // The digitizer saying the tip is up means the same, even if a palm holds the mouse.
    Timer {
        id: liftTimer
        interval: pen.liftMs
        onTriggered: if (pen._mouseStroke && (!pen.pressed || pen.streaming && !pen._sFresh && !pen._sTip)) pen._finish("lifted (no release)")
    }

    // Near recent writing (3 s): a press there is the pen, whatever touches.
    function _nearWriting(x, y) {
        return Date.now() - _lastT < 3000 && Math.abs(x - _lastX) <= 200 && Math.abs(y - _lastY) <= 200;
    }

    onPressed: (m) => {
        if (streaming) {                // the stream has (or will have) this stroke
            if (_mouseStroke) _finish("new press before the release");
            // ...unless it came back mid-stroke and this is that stroke's late
            // press: then it is this area's, and the next sample takes it over.
            if (!_sLate || m.source !== Qt.MouseEventNotSynthesized || inPalmRegion(m.x, m.y)) return;
        }
        const isPen = acceptTouch || (m.source === Qt.MouseEventNotSynthesized &&
                                      (!inPalmRegion(m.x, m.y) || _nearWriting(m.x, m.y)));
        if (!isPen) { m.accepted = false; return; }
        if (_down) _finish("new press before the release");
        moves = 0; rejected = 0; _why = {};
        _down = true;
        _seen();
        if (debug) console.log("[remarkabit] pen down " + Math.round(m.x) + "," + Math.round(m.y) + " (mouse)");
        _deliver(true, m.x, m.y);
    }
    onPositionChanged: (m) => {
        if (streaming && !_mouseStroke) {
            if (_sDown && m.source === Qt.MouseEventNotSynthesized) _sMouse++;
            return;
        }
        if (!acceptTouch && m.source !== Qt.MouseEventNotSynthesized) {
            if (_down) _reject("synthesized", m.x, m.y);
            return;
        }
        // During a stroke every sample is kept, except one inside a touch
        // contact's region and away from the line (a palm copy at the palm).
        const near = Math.abs(m.x - _lastX) <= keepPx && Math.abs(m.y - _lastY) <= keepPx;
        if (_down && !near && inPalmRegion(m.x, m.y)) { _reject("at the palm, away from the line", m.x, m.y); return; }
        if (!_down && inPalmRegion(m.x, m.y)) return;
        _seen();
        if (streaming && liftTimer.running) liftTimer.restart();    // lifted, and the mouse is still catching up
        if (!pressed && !acceptTouch) {
            if (!(m.buttons & Qt.LeftButton)) return;     // hover
            liftTimer.restart();
            if (!_down) {
                moves = 0; rejected = 0; _why = {}; _down = true;
                _deliver(true, m.x, m.y);
                return;
            }
        } else if (!_down) return;
        moves++;
        _deliver(false, m.x, m.y);
    }
    onReleased: (m) => {
        if (streaming && !_mouseStroke) return;
        if (!acceptTouch && m.source !== Qt.MouseEventNotSynthesized) { _reject("synthesized release", m.x, m.y); return; }
        _seen();
        if (_down) _finish("released");
    }
    onCanceled: if (_mouseStroke) _finish("canceled")
    onPressedChanged: if (!pressed && _mouseStroke) { if (debug) console.log("[remarkabit] pen grab lost while down"); liftTimer.restart(); }
}
