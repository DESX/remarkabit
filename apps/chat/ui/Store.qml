// Store: pen chat's own settings (the last tab chosen), in
// ~/.local/share/remarkabit/chat.ini, never in xochitl's settings. Loaded
// through a Loader, so pen chat still runs if QtCore is missing.
import QtQuick
import QtCore

Item {
    id: store
    readonly property string base: {
        const d = String(StandardPaths.writableLocation(StandardPaths.GenericDataLocation));
        return d.indexOf("file:///") === 0 ? d : "file:///home/root/.local/share";
    }
    readonly property string path: base + "/remarkabit/chat.ini"
    // Without a location, Settings would use xochitl's own file: only touch it
    // once it points at ours.
    readonly property bool ok: String(settings.location) === path

    function get(key) { return ok ? String(settings.value(key, "")) : ""; }
    function set(key, v) {
        if (!ok) return;
        settings.setValue(key, v);
        settings.sync();
    }

    Settings {
        id: settings
        location: store.path
        category: "chat"
    }
}
