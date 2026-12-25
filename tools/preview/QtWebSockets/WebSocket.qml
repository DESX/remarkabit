// Stand-in for QtWebSockets' WebSocket in the desktop preview and tools/rvapps.py:
// the test plays the agent by setting status and emitting textMessageReceived.
import QtQuick

QtObject {
    enum Status { Connecting, Open, Closing, Closed, Error }
    property url url
    property bool active: false
    property int status: 3              // Closed
    property int opened: 0              // times it was made active
    signal textMessageReceived(string message)
    onActiveChanged: if (active) { opened++; status = 0; }
}
