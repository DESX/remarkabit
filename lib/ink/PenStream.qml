// PenStream: the pen straight from the digitizer, from the link agent's
// loopback WebSocket (link/cmd/rmlink-agent/penstream.go). Loaded by PenInput
// through a Loader, so an app still runs where QtWebSockets is missing.
//
// Every sample is numbered. After a lost connection it reconnects within about
// 100 ms and asks for the samples it missed (after=N, same agent boot), so a
// stroke goes on with nothing lost and nothing doubled.
import QtQuick
import QtWebSockets

WebSocket {
    id: ws
    signal sample(real t, real x, real y, int pressure, int flags)
    signal lost()                       // the agent no longer had some missed samples
    property bool connected: false      // connected and greeted
    property bool device: false         // the agent has the digitizer open
    readonly property bool live: connected && device
    property bool pending: true         // the first connection attempt is still going
    property string boot: ""            // the agent's boot id; "" asks for no replay
    property real lastSeq: 0
    property int _delay: 100

    url: "ws://127.0.0.1:8896/pen"
    active: true
    onTextMessageReceived: (m) => {
        const lines = m.split("\n");
        for (let i = 0; i < lines.length; i++) {
            const f = lines[i].split(" ");
            if (f[0] === "s") {
                const seq = +f[1];
                if (seq <= ws.lastSeq) continue;      // already had it
                ws.lastSeq = seq;
                ws.sample(+f[2], +f[3], +f[4], +f[5], +f[6]);
            } else if (f[0] === "d") {
                ws.device = f[1] === "1";
            } else if (f[0] === "l") {
                ws.lost();
            } else if (f[0] === "h") {
                if (f[4] !== ws.boot) ws.lastSeq = +f[5];   // another agent: its numbers start fresh
                ws.boot = f[4];
                ws.device = f[6] === "1";
                ws.connected = true;
                ws.pending = false;
                ws._delay = 100;
            }
        }
    }
    onStatusChanged: {
        if (status !== WebSocket.Error && status !== WebSocket.Closed) return;
        connected = false;
        pending = false;
        active = false;
        if (retry.running) return;
        retry.interval = _delay;
        _delay = Math.min(2 * _delay, 2000);
        retry.start();
    }
    property Timer retry: Timer {
        onTriggered: {
            ws.url = "ws://127.0.0.1:8896/pen?after=" + ws.lastSeq + "&boot=" + ws.boot;
            ws.active = true;
        }
    }
}
