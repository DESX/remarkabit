// Store: the maze records on the tablet, in their own INI file
// (~/.local/share/remarkabit/maze-records.ini), never in xochitl's settings.
// main.qml loads this through a Loader, so if QtCore were ever missing the
// maze still runs, only without saved records.
import QtQuick
import QtCore

Item {
    id: store
    readonly property string base: {
        const d = String(StandardPaths.writableLocation(StandardPaths.GenericDataLocation));
        return d.indexOf("file:///") === 0 ? d : "file:///home/root/.local/share";
    }
    readonly property string path: base + "/remarkabit/maze-records.ini"
    // Without a location, Settings would use the host app's own settings file
    // (xochitl's): only ever touch it once it points at our file.
    readonly property bool ok: String(settings.location) === path

    function load() { return ok ? settings.value("records", "") : ""; }
    function save(json) {
        if (!ok) { console.log("[remarkabit] maze records: bad location " + settings.location + ", not saved"); return; }
        settings.setValue("records", json);
        settings.sync();
    }

    Settings {
        id: settings
        location: store.path
        category: "maze"
    }
}
