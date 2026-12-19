import QtQuick
import Lithic
import ".."

// Stub: the page agent builds this out. Keep the route and the header.
PageView {
    PageHeader {
        title: "Mods"
        lead: "Stage files cleanly before deploy."
    }
    Empty {
        glyph: "extension"
        title: "Not built yet"
        body: "The native Mods page is not built yet. It will stage and deploy mod files."
    }
}
