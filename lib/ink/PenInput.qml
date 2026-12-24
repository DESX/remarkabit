// PenInput: pen drawing input for remarkabit apps, with palm rejection.
// See lib/ink/README.md for the API and how it decides what is pen and palm.
//
// What xochitl delivers to an AppLoad app (measured on the rM2, OS 3.29.1):
//  - The pen arrives as ordinary mouse events from the "core pointer" device
//    (source MouseEventNotSynthesized, no pressure). A passive PointHandler only
//    ever sees the press, so this is a MouseArea that keeps the grab.
//  - A finger or palm arrives twice: as touch contacts from the touchscreen
//    (pt_mt), and as core-pointer mouse moves to a contact's position, which look
//    exactly like the pen's moves (same source; the buttons field is unreliable).
//
// The palm model: every live touch contact is tracked (position, size, when it
// landed). The palm region is a padded box around each contact, kept a moment
// after it lifts. A pointer sample inside the region is a palm echo and never
// makes ink; every other sample is the pen and is drawn at once (no delay, no
// continuity guessing). Contacts can be reported a little after their first
// echo, so each sample is kept for `reviseMs`; when a contact lands or moves,
// samples drawn inside its region since it (nearly) landed are retracted from
// every InkLayer and the line is rejoined. A pen sample is never inside a
// contact's region in practice: the nib cannot be under the hand.
import QtQuick
import "PenState.js" as PenState

MouseArea {
    id: pen
    signal down(real x, real y)
    signal move(real x, real y)
    signal up()
    signal retracted(int samples, int points)

    property bool acceptTouch: false    // desktop preview: every mouse event is the pen
    property bool debug: false
    readonly property bool penIsDown: pressed
    property int moves: 0
    property int rejected: 0

    property real regionPad: 36         // px added around each contact's own size
    property real minContact: 24        // px: contact size when the touchscreen reports none
    property int lingerMs: 300          // a lifted contact's region stays this long
    property int reviseMs: 1000         // how long drawn samples can still be retracted
    property int landSlackMs: 150       // samples this long before a contact was seen can be its echo
    property int nearMs: 1500           // how long after the pen was seen it still counts as near
    property bool penNear: false

    preventStealing: true
    acceptedButtons: Qt.LeftButton
    hoverEnabled: true                  // pen hover (proximity) moves the core pointer too

    property bool _down: false          // the pen is down (our own state; see onReleased)
    property int _sid: 0
    property var _history: []           // drawn samples {id, x, y, t}
    property var _why: ({})

    // A finger touching down while the pen draws can take the mouse grab away
    // from this MouseArea without any release or cancel (seen on the rM2). The
    // pen's moves then still arrive, ungrabbed, with the button held; when they
    // stop for liftMs the pen has lifted (it sends ~500 moves a second).
    property int liftMs: 120
    onPressedChanged: if (!pressed && _down) { if (debug) console.log("[remarkabit] pen grab lost while down"); liftTimer.restart(); }
    Timer { id: liftTimer; interval: pen.liftMs; onTriggered: if (pen._down && !pen.pressed) pen._finish("lifted (no release)") }
    function _finish(how) {
        _down = false;
        liftTimer.stop();
        if (debug) console.log("[remarkabit] pen up (" + how + ") after " + moves + " moves, " + rejected + " rejected " + JSON.stringify(_why));
        pen.up();
    }
    Component.onCompleted: PenState.add(pen)
    Component.onDestruction: PenState.remove(pen)

    // Touch contacts. This takes every touch on the drawing area, so Qt makes
    // no mouse events from them (a finger's release would otherwise end the
    // pen's stroke) and reports each contact with its size. Mouse (the pen)
    // passes through to the MouseArea.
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

    // Contacts: id -> {x, y, r, t0, seen, live}. A lifted contact lingers for
    // lingerMs; a canceled one (the system stops reporting touches) stays until
    // no palm copy has landed in it for ghostMs and the pen is up.
    property var _contacts: ({})
    property int ghostMs: 1500
    property int ghostMaxMs: 8000       // a ghost never outlives this, however it is fed
    property real contPx: 25            // a sample this close to the last pen sample (within contMs) is the pen
    property int contMs: 60
    property int _ncontacts: 0

    function _contact(tp, what) {
        const now = Date.now();
        const a = tp.area, size = a ? Math.max(a.width, a.height) : 0;
        const r = Math.max(minContact, size) / 2 + regionPad;
        let c = _contacts[tp.pointId];
        if (!c) { c = { t0: now }; _contacts[tp.pointId] = c; }
        c.x = tp.x; c.y = tp.y; c.r = r; c.seen = now;
        c.live = what === "down" || what === "move";
        c.ghost = what === "cancel";
        if (what === "up") c.until = now + lingerMs;
        _ncontacts = Object.keys(_contacts).length;
        if (debug && what !== "move") console.log("[remarkabit] touch " + what + " " + tp.pointId + " at " +
                                                  Math.round(tp.x) + "," + Math.round(tp.y) + " size " + Math.round(size));
        if (c.live) _retractNear(c);
    }

    function _alive(c, now) {
        if (c.live) return true;
        if (c.ghost) return now - c.t0 < ghostMaxMs && (_down || now - c.seen < ghostMs);
        return c.until >= now;
    }

    // The palm region: inside a live contact's box, a lingering one, or a ghost.
    // follow: the sample was refused during a stroke, so it is a palm copy and a
    // ghost it lands in may move toward it and stay alive. Hover, taps and pen
    // samples never feed a ghost (or it could latch onto the pen and follow it).
    function inPalmRegion(x, y, follow) {
        if (acceptTouch) return false;
        const now = Date.now();
        for (const k in _contacts) {
            const c = _contacts[k];
            if (!_alive(c, now)) { delete _contacts[k]; continue; }
            if (Math.abs(c.x - x) <= c.r && Math.abs(c.y - y) <= c.r) {
                if (follow && !c.live) { c.seen = now; c.x += (x - c.x) * 0.3; c.y += (y - c.y) * 0.3; }  // follow the hand
                return true;
            }
        }
        return false;
    }
    function _isTouchEcho(x, y) { return inPalmRegion(x, y); }   // older name, used by TapArea

    // A contact landed or moved: take back ink drawn inside its box since it landed.
    function _retractNear(c) {
        if (acceptTouch || _history.length === 0) return;
        const now = Date.now(), from = Math.max(now - reviseMs, c.t0 - landSlackMs);
        const ids = {};
        let n = 0;
        for (const s of _history)
            if (s.t >= from && Math.abs(s.x - c.x) <= c.r && Math.abs(s.y - c.y) <= c.r) { ids[s.id] = true; n++; }
        if (n) _retract(ids, n, "on a touch contact");
    }

    function _retract(ids, n, why) {
        _history = _history.filter(s => !ids[s.id]);
        const pts = PenState.retract(ids);
        if (debug) console.log("[remarkabit] pen retract " + n + " samples (" + pts + " points): " + why);
        pen.retracted(n, pts);
    }

    // Without touch reports (some arrive late, some never while the pen is down),
    // a palm copy still shows: it lands far off the line and the next sample is
    // back on it. The pen cannot do that: maxJump px and back within detourMax
    // samples (~2 ms each) is far faster than any hand. Such a detour is retracted
    // and its place becomes a ghost contact, so later copies there are refused.
    property real maxJump: 120
    property int detourMax: 3
    function _checkDetour() {
        const h = _history, n = h.length;
        if (n < 3) return;
        const last = h[n - 1];
        for (let k = 1; k <= detourMax && n - 2 - k >= 0; k++) {
            const anchor = h[n - 2 - k];
            if (Math.abs(last.x - anchor.x) + Math.abs(last.y - anchor.y) > maxJump) continue;
            const run = h.slice(n - 1 - k, n - 1);
            if (!run.every(s => Math.abs(s.x - anchor.x) + Math.abs(s.y - anchor.y) > maxJump)) continue;
            if (last.t - anchor.t > 60) continue;
            const ids = {};
            for (const s of run) ids[s.id] = true;
            const e = run[0];
            _contacts["echo" + e.id] = { x: e.x, y: e.y, r: minContact / 2 + regionPad, t0: e.t, seen: Date.now(), live: false, ghost: true };
            _retract(ids, run.length, "a detour off the line and back");
            return;
        }
    }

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

    // Deliver one pen sample, tagged so the ink it makes can be retracted.
    function _deliver(isDown, x, y) {
        const now = Date.now();
        _sid = PenState.nextId();
        if (_history.length > 0 && _history[0].t < now - reviseMs)
            _history = _history.filter(s => s.t >= now - reviseMs);
        _history.push({ id: _sid, x: x, y: y, t: now });
        PenState.sampleId = _sid;
        if (isDown) pen.down(x, y); else pen.move(x, y);
        PenState.sampleId = 0;
        if (!isDown && !acceptTouch) _checkDetour();
    }

    onPressed: (m) => {
        const isPen = acceptTouch || (m.source === Qt.MouseEventNotSynthesized && !inPalmRegion(m.x, m.y));
        if (!isPen) { m.accepted = false; return; }
        if (_down) _finish("new press before the release");
        moves = 0;
        rejected = 0;
        _why = {};
        _down = true;
        _seen();
        if (debug) console.log("[remarkabit] pen down " + Math.round(m.x) + "," + Math.round(m.y));
        _deliver(true, m.x, m.y);
    }
    onPositionChanged: (m) => {
        if (!acceptTouch && m.source !== Qt.MouseEventNotSynthesized) {
            if (_down) _reject("synthesized", m.x, m.y);
            return;
        }
        // Continuing the line is the pen: a palm copy lands where the hand is,
        // away from the nib, never a few px on from the last pen sample.
        const last = _history.length ? _history[_history.length - 1] : null;
        const cont = _down && last && Date.now() - last.t <= contMs &&
                     Math.abs(m.x - last.x) <= contPx && Math.abs(m.y - last.y) <= contPx;
        if (!cont && inPalmRegion(m.x, m.y, _down)) {
            if (_down) _reject("palm region", m.x, m.y);
            return;
        }
        _seen();
        if (!pressed && !acceptTouch) {
            // Not grabbed: hover, or the pen still drawing after a lost grab.
            if (!(m.buttons & Qt.LeftButton)) return;     // hover: the pen is in proximity
            liftTimer.restart();
            if (!_down) {                       // drawing again before the lift timer ran out
                moves = 0; rejected = 0; _why = {}; _down = true;
                _deliver(true, m.x, m.y);
                return;
            }
        } else if (!_down) return;
        moves++;
        _deliver(false, m.x, m.y);
    }
    onReleased: (m) => {
        if (!acceptTouch && m.source !== Qt.MouseEventNotSynthesized) {
            // A finger's release, not the pen's: the pen is still down. (Should
            // not happen now that touches are taken by touchArea; kept as a guard.)
            _reject("synthesized release", m.x, m.y);
            return;
        }
        _seen();
        if (_down) _finish("released");
    }
    onCanceled: if (_down) _finish("canceled")
}
