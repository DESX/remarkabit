// Store: the review sheet's marks that are not sent yet, and the open sheet, in
// ~/.local/share/remarkabit/review.ini, never in xochitl's settings. Loaded
// through a Loader, so the app still runs if QtCore is missing.
import QtQuick
import QtCore

Item {
    id: store
    readonly property string base: {
        const d = String(StandardPaths.writableLocation(StandardPaths.GenericDataLocation));
        return d.indexOf("file:///") === 0 ? d : "file:///home/root/.local/share";
    }
    readonly property string path: base + "/remarkabit/review.ini"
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
        category: "review"
    }
}
