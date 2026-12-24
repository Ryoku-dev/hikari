import QtQuick
import QtQuick.Shapes
import Lithic
import "StoreMarks.js" as Marks

// A store's brand mark, the same Simple Icons paths the web StoreIcon drew.
// Steam and local have no brand
// path and fall back to a glyph, as the web does. The mark is content: it
// takes the ink of the part that holds it.
Item {
    id: root

    property string store: ""
    property int size: 14
    property color ink: Lithic.fg2

    readonly property string path: Marks.paths[store.toLowerCase()] || ""

    implicitWidth: size
    implicitHeight: size

    Shape {
        anchors.fill: parent
        visible: root.path !== ""
        preferredRendererType: Shape.CurveRenderer
        transform: Scale { xScale: root.size / 24; yScale: root.size / 24 }
        ShapePath {
            fillColor: root.ink
            strokeColor: "transparent"
            PathSvg { path: root.path }
        }
    }
    Glyph {
        anchors.centerIn: parent
        visible: root.path === ""
        name: root.store.toLowerCase() === "steam" ? "sports_esports"
            : root.store.toLowerCase() === "hubcap" ? "inventory_2"
            : root.store.toLowerCase() === "sources" ? "cloud_download" : "folder_special"
        size: root.size
        ink: root.ink
    }
}