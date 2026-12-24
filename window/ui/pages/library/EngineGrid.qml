import QtQuick
import QtQuick.Layouts
import Lithic

// The store engines and whether each is ready, the web EngineGrid.tsx. A
// shared part for the pages that show engine health (Settings, the game page).
// It reads the engines map it is given; it makes no call of its own.
GridLayout {
    id: grid
    objectName: "engineGrid"

    property var engines: null

    readonly property var order: ["legendary", "gogdl", "nile", "comet", "umu", "wine"]
    readonly property var purpose: ({
        legendary: Lithic.tr("Epic Games store, library and installs"),
        gogdl: Lithic.tr("GOG store, library and installs"),
        nile: Lithic.tr("Amazon Games store, library and installs"),
        comet: Lithic.tr("GOG achievements and cloud saves in game"),
        umu: Lithic.tr("Runs Windows games through Proton"),
        wine: Lithic.tr("Runs Windows games through Wine")
    })

    function detail(engine) {
        if (!engine || !engine.available) return { text: Lithic.tr("Not installed"), mono: false }
        const version = (engine.version || "").trim()
        if (version && !version.toLowerCase().startsWith("usage:")) return { text: version, mono: true }
        if (engine.path) return { text: engine.path, mono: true }
        return { text: Lithic.tr("Installed"), mono: true }
    }

    columns: Math.max(1, Math.floor(width / 240))
    columnSpacing: LithicTokens.space.s3
    rowSpacing: LithicTokens.space.s3

    Repeater {
        model: grid.order
        delegate: Slab {
            required property var modelData
            required property int index
            Layout.fillWidth: true
            Layout.preferredWidth: 220
            inset: LithicTokens.space.s3
            readonly property var engine: (grid.engines || {})[modelData]
            readonly property bool ready: !!(engine && engine.available)
            readonly property var info: grid.detail(engine)
            ColumnLayout {
                width: parent.width
                spacing: LithicTokens.space.s2
                RowLayout {
                    Layout.fillWidth: true
                    Label { text: modelData; typeRole: "title"; Layout.fillWidth: true }
                    Claim { tone: ready ? "alive" : "failed"; text: ready ? Lithic.tr("Ready") : Lithic.tr("Missing") }
                }
                Label {
                    Layout.fillWidth: true
                    text: grid.purpose[modelData] || ""
                    typeRole: "detail"
                    inkRole: "fg2"
                    wrapMode: Text.Wrap
                }
                Label {
                    Layout.fillWidth: true
                    text: info.text
                    typeRole: info.mono ? "mono" : "caption"
                    ink: ready ? Lithic.fg3 : Lithic.jasper
                    elide: Text.ElideRight
                }
            }
        }
    }
}