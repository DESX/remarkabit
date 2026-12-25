// PenStream: the pen straight from the digitizer, from the link agent's
// loopback WebSocket (link/cmd/rmlink-agent/penstream.go). Loaded by PenInput
// through a Loader, so an app still runs where QtWebSockets is missing.
import QtQuick
import QtWebSockets

WebSocket {
    id: ws
    signal sample(real t, real x, real y, int pressure, int flags)
    property bool live: false           // connected and greeted
    url: "ws://127.0.0.1:8896/pen"
    active: true
    onTextMessageReceived: (m) => {
        const lines = m.split("\n");
        for (let i = 0; i < lines.length; i++) {
            const f = lines[i].split(" ");
            if (f[0] === "s") ws.sample(+f[1], +f[2], +f[3], +f[4], +f[5]);
            else if (f[0] === "h") ws.live = true;
        }
    }
    onStatusChanged: {
        if (status === WebSocket.Error || status === WebSocket.Closed) {
            live = false;
            active = false;
            retry.start();
        }
    }
    property Timer retry: Timer { interval: 2000; onTriggered: ws.active = true }
}
