import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."
import "../library"

// The moddable titles, grouped as the web list groups them: deployed, ready
// to mod, and the ones still waiting for a game folder.
ColumnLayout {
    id: list

    property var games: []
    property var library: []
    property var status: null
    property string selectedId: ""
    property bool showUnconfigured: false

    signal openGame(var game)
    signal setFolder(var game)

    readonly property var deployed: games.filter(g => g.configured && g.deploy_active)
    readonly property var ready: games.filter(g => g.configured && !g.deploy_active)
    readonly property var rest: games.filter(g => !g.configured)

    Layout.fillWidth: true
    Layout.minimumWidth: 0
    spacing: LithicTokens.space.s3

    Component {
        id: glyphMark
        Glyph { name: "extension"; ink: Lithic.fg3 }
    }

    component ConfiguredRow: Tablet {
        id: row
        required property var modelData
        // the library's cached cover when it knows this title, as the web list
        readonly property var cover: list.library.find(g => g.id === modelData.id) ?? null
        Layout.fillWidth: true
        title: modelData.name
        facts: [modelData.deployed_profile ?? (modelData.profiles[0] ?? ""),
                modelData.nexus_domain || Lithic.tr("No Nexus domain")].filter(Boolean).join(" · ")
        tone: modelData.deploy_active ? "alive" : "idle"
        selected: modelData.id === list.selectedId
        claim: modelData.deploy_active ? Lithic.tr("Deployed") : ""
        mark: row.cover ? artMark : glyphMark
        onClicked: list.openGame(modelData)
        Component {
            id: artMark
            GameArt { game: row.cover; variant: "thumb"; objectName: "modGameArt" }
        }
    }

    Empty {
        visible: list.games.length === 0
        Layout.fillWidth: true
        glyph: "extension"
        title: status && status.available ? Lithic.tr("No moddable titles detected") : Lithic.tr("Modding backend unavailable")
        body: status && status.available
            ? Lithic.tr("Installed supported titles appear here automatically.")
            : Hikari.say(status && status.reason)
    }

    ColumnLayout {
        visible: list.deployed.length > 0
        Layout.fillWidth: true
        spacing: LithicTokens.space.s1
        GroupHeader { title: Lithic.tr("Deployed"); count: list.deployed.length; Layout.fillWidth: true }
        Repeater { model: list.deployed; delegate: ConfiguredRow {} }
    }

    ColumnLayout {
        visible: list.ready.length > 0
        Layout.fillWidth: true
        spacing: LithicTokens.space.s1
        GroupHeader { title: Lithic.tr("Ready to mod"); count: list.ready.length; Layout.fillWidth: true }
        Repeater { model: list.ready; delegate: ConfiguredRow {} }
    }

    ColumnLayout {
        visible: list.rest.length > 0
        Layout.fillWidth: true
        spacing: LithicTokens.space.s2
        RowLayout {
            Layout.fillWidth: true
            GroupHeader { title: Lithic.tr("Needs folder"); count: list.rest.length; Layout.fillWidth: true }
            Action {
                text: list.showUnconfigured ? Lithic.tr("Hide") : Lithic.tr("Show")
                kind: "quiet"
                onClicked: list.showUnconfigured = !list.showUnconfigured
            }
        }
        Repeater {
            model: list.showUnconfigured ? list.rest : []
            delegate: SettingRow {
                required property var modelData
                Layout.fillWidth: true
                title: modelData.name
                detail: Hikari.storeName(modelData.store).toUpperCase()
                activatable: true
                onActivated: list.openGame(modelData)
                Action {
                    text: Lithic.tr("Set folder")
                    kind: "line"
                    onClicked: list.setFolder(modelData)
                }
            }
        }
    }
}