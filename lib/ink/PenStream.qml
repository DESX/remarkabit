// PenStream: the pen straight from the digitizer, from the link agent's
// loopback WebSocket (link/cmd/rmlink-agent/penstream.go). Loaded by PenInput
// through a Loader, so an app still runs where QtWebSockets is missing.
//
// Lines: "h 1 <w> <h>" on connect, "s <ms> <x> <y> <pressure> <flags>" per pen
// report, "d 0" / "d 1" when the agent loses or regains the digitizer (agents
// before 2026-12-25 send no "d": their digitizer counts as open).
// It reconnects 100 ms after a drop, backing off to 2 s. Nothing is replayed:
// while it is not live, PenInput uses the mouse.
import QtQuick
import QtWebSockets

WebSocket {
    id: ws
    signal sample(real t, real x, real y, int pressure, int flags)
    property bool connected: false      // connected and greeted
    property bool device: false         // the agent has the digitizer open
    readonly property bool live: connected && device
    property bool marks: false          // the agent sends "d" lines, and so marks stroke starts (flag 8)
    property int _delay: 100

    url: "ws://127.0.0.1:8896/pen"
    active: true
    onTextMessageReceived: (m) => {
        const lines = m.split("\n");
        for (let i = 0; i < lines.length; i++) {
            const f = lines[i].split(" ");
            if (f[0] === "s") ws.sample(+f[1], +f[2], +f[3], +f[4], +f[5]);
            else if (f[0] === "d") { ws.marks = true; ws.device = f[1] === "1"; }
            else if (f[0] === "h") { ws.marks = false; ws.device = true; ws.connected = true; ws._delay = 100; }
        }
    }
    onStatusChanged: {
        if (status !== WebSocket.Error && status !== WebSocket.Closed) return;
        connected = false;
        device = false;                 // unknown until the next greeting
        marks = false;
        active = false;
        if (retry.running) return;
        retry.interval = _delay;
        _delay = Math.min(2 * _delay, 2000);
        retry.start();
    }
    property Timer retry: Timer { onTriggered: ws.active = true }
}
