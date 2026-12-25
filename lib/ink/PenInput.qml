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
// Without the stream (the desktop preview, an agent too old to stream, or a
// stream that stays silent while the pen draws) the mouse is used, under the
// same rule: no retraction; during a stroke only a sample inside a touch
// contact's region and away from the line is left out.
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
    property real keepPx: 80            // mouse fallback: a sample this close to the line is always kept

    property bool testStream: false     // tests: samples come from _streamSample() calls
    readonly property bool streaming: testStream || !acceptTouch && streamLoader.item !== null && streamLoader.item.live && !_streamSilent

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
        // Not in the headless desktop preview (no digitizer, no QtWebSockets).
        active: !pen.acceptTouch && Qt.platform.pluginName !== "offscreen"
        source: "PenStream.qml"
    }
    Connections {
        target: streamLoader.item
        ignoreUnknownSignals: true
        function onSample(t, x, y, p, flags) { pen._streamSample(t, x, y, p, flags); }
        function onLiveChanged() {
            // The stream went away mid-stroke: the stroke goes on by mouse, not cut.
            if (!streamLoader.item.live && pen._sDown) {
                pen._sDown = false;
                pen._sTip = false;
                console.log("[remarkabit] pen stream closed mid-stroke after " + pen._sSamples + " samples: the stroke goes on by mouse");
                liftTimer.restart();
            }
            if (pen.debug) console.log("[remarkabit] pen stream " + (streamLoader.item.live ? "live" : "down"));
        }
    }

    property bool _sTip: false          // the digitizer says the tip is down
    property bool _sDown: false         // ...and the stroke is this PenInput's
    property int _sSamples: 0           // samples of the current stroke from the digitizer
    property int _sMouse: 0             // Qt mouse moves seen during it (evidence only)
    property bool _streamSilent: false  // the pen drew by mouse while the stream said nothing
    property real _sLastT: 0            // when the stream last sent anything (hover too)
    property int _mouseSinceStream: 0   // pen-like mouse moves since then
    property real _mouseDownT: 0

    function _streamSample(t, sx, sy, p, flags) {
        const tip = (flags & 1) !== 0;
        _sLastT = Date.now();
        _mouseSinceStream = 0;
        if (_streamSilent) { _streamSilent = false; console.log("[remarkabit] pen stream speaks again: using it"); }
        if (flags & 2) _seen();
        if (tip && !_sTip) {            // tip down
            _sTip = true;
            _streamSilent = false;
            silentTimer.stop();
            const q = pen.mapFromItem(null, sx, sy);
            // A stroke the mouse fallback began a moment ago is this one: carry it on.
            if (_down && !_sDown && Date.now() - _mouseDownT < 250) {
                _sDown = true; _sSamples = 1; _sMouse = 0;
                if (debug) console.log("[remarkabit] pen stroke begun by mouse goes on from the digitizer");
                _deliver(false, q.x, q.y);
                return;
            }
            if (_down && !_sDown) _finish("a new stroke from the digitizer");
            if (!_owns(sx, sy, q)) return;
            _sDown = true;
            _down = true;
            _sSamples = 1;
            _sMouse = 0;
            moves = 0;
            rejected = 0;
            _seen();
            if (debug) console.log("[remarkabit] pen down " + Math.round(q.x) + "," + Math.round(q.y) + " (digitizer)");
            _deliver(true, q.x, q.y);
            return;
        }
        if (!tip && _sTip) {            // tip up
            _sTip = false;
            if (_sDown) _streamUp("lifted");
            return;
        }
        if (_sDown) {
            const q = pen.mapFromItem(null, sx, sy);
            _sSamples++;
            moves++;
            _deliver(false, q.x, q.y);
        }
    }

    function _streamUp(how) {
        _sDown = false;
        _down = false;
        if (debug) console.log("[remarkabit] pen up (" + how + ", digitizer): " + _sSamples +
                               " samples from the digitizer, all inked; " + _sMouse + " Qt mouse moves meanwhile");
        pen.up();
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

    // A stream that is connected but silent while the pen clearly draws (by
    // mouse) is not trusted: fall back to the mouse until it speaks again.
    Timer {
        id: silentTimer
        interval: 300
        // Only when the stream said nothing at all (not even hover) for 2 s
        // while the mouse moved like a pen: a pen in range always sends hover.
        onTriggered: if (!pen._sTip && Date.now() - pen._sLastT > 2000 && pen._mouseSinceStream >= 20) {
            pen._streamSilent = true;
            console.log("[remarkabit] pen stream silent while the pen draws: using the mouse");
        }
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
    Timer { id: liftTimer; interval: pen.liftMs; onTriggered: if (pen._down && !pen.streaming && !pen.pressed) pen._finish("lifted (no release)") }

    // Near recent writing (3 s): a press there is the pen, whatever touches.
    function _nearWriting(x, y) {
        return Date.now() - _lastT < 3000 && Math.abs(x - _lastX) <= 200 && Math.abs(y - _lastY) <= 200;
    }

    onPressed: (m) => {
        if (streaming) {
            if (m.source === Qt.MouseEventNotSynthesized && !_sTip) silentTimer.restart();
            return;                     // the stream has (or will have) this stroke
        }
        const isPen = acceptTouch || (m.source === Qt.MouseEventNotSynthesized &&
                                      (!inPalmRegion(m.x, m.y) || _nearWriting(m.x, m.y)));
        if (!isPen) { m.accepted = false; return; }
        if (_down) _finish("new press before the release");
        moves = 0; rejected = 0; _why = {};
        _down = true;
        _seen();
        _mouseDownT = Date.now();
        if (debug) console.log("[remarkabit] pen down " + Math.round(m.x) + "," + Math.round(m.y) + " (mouse)");
        _deliver(true, m.x, m.y);
    }
    onPositionChanged: (m) => {
        if (streaming) {
            if (m.source === Qt.MouseEventNotSynthesized) {
                if (_sDown) _sMouse++;
                _mouseSinceStream++;
            }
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
        if (streaming) return;
        if (!acceptTouch && m.source !== Qt.MouseEventNotSynthesized) { _reject("synthesized release", m.x, m.y); return; }
        _seen();
        if (_down) _finish("released");
    }
    onCanceled: if (!streaming && _down) _finish("canceled")
    onPressedChanged: if (!streaming && !pressed && _down) { if (debug) console.log("[remarkabit] pen grab lost while down"); liftTimer.restart(); }
}
