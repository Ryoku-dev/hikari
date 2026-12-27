import QtQuick
import QtQuick.Layouts
import Lithic
import ".."

// hubcapDB page: 2-Column Preflight Strip (Runtime + API key side-by-side)
// above the Full-Width Installed Manifest Ledger.
PageView {
    id: page

    property bool configured: false
    property string backend: ""
    property string steamRoot: ""
    property string slsDir: ""
    property bool savingKey: false
    property string keyError: ""
    property string error: ""
    property var installed: []
    property bool loading: false
    property bool slsInstalled: false
    property string slsVersion: ""
    property string slsLatest: ""
    property bool slsUpdate: false
    property bool slsSteamFound: false
    property bool slsBusy: false
    property string slsMessage: ""
    property bool syncing: false

    readonly property bool twoCol: width >= 760

    function load() {
        loading = true
        Hikari.call("hubcap.status", {}, result => {
            loading = false
            configured = !!result.configured
            steamRoot = result.steam_root || ""
            slsDir = result.sls_dir || ""
            backend = (result.secret && result.secret.backend) || ""
            const sls = result.slsteam || {}
            slsInstalled = !!sls.installed
            slsVersion = sls.version || ""
            slsLatest = sls.latest || ""
            slsUpdate = !!sls.update_available
            slsSteamFound = !!sls.steam_found
            keyError = ""
            loadInstalled()
        }, message => {
            loading = false
            error = message
        })
    }

    function saveKey() {
        const value = keyField.text.trim()
        if (!value) return
        savingKey = true
        Hikari.call("settings.setSecret", {name: "hubcapdb", value: value}, () => {
            savingKey = false
            keyField.text = ""
            hikari.notify("hubcapDB key stored")
            load()
        }, message => {
            savingKey = false
            keyError = message
        })
    }

    function forgetKey() {
        hikari.confirm("Forget hubcapDB key?", "Remove the stored key from the system keyring?", () => {
            Hikari.call("settings.deleteSecret", {name: "hubcapdb"}, () => {
                hikari.notify("hubcapDB key removed")
                load()
            }, message => keyError = message)
        })
    }

    function loadInstalled() {
        Hikari.call("library.list", {store: "hubcap"}, result => {
            installed = result.games || []
        }, () => {})
    }

    function installSlsteam() {
        if (slsBusy) return
        hikari.confirm("Install slsteam-moon?",
            "Hikari will download slsteam-moon from its release mirror, verify its checksum and run its setup. Steam will be closed during installation.", () => {
            slsBusy = true
            slsMessage = "Starting slsteam-moon install..."
            Hikari.call("slsteam.install", {}, () => {}, message => {
                slsBusy = false
                slsMessage = message
                error = message
            })
        })
    }

    function sync() {
        if (syncing) return
        syncing = true
        Hikari.call("hubcap.sync", {}, () => {}, message => {
            syncing = false
            error = message
        })
    }

    function uninstall(id, title) {
        hikari.confirm("Remove " + title + "?", "Remove its manifest from slsteam-moon and from Hikari's library?", () => {
            Hikari.call("hubcap.uninstall", {app_id: id}, () => {
                hikari.notify(title + " removed")
                loadInstalled()
            }, message => hikari.notify("Could not remove " + title + ": " + message))
        })
    }

    Connections {
        target: Hikari
        function onEvent(name, data) {
            if (name === "hubcap.synced") {
                syncing = false
                loadInstalled()
            } else if (name === "slsteam.progress") {
                slsMessage = data.message || ""
                if (data.state === "done" || data.state === "error") {
                    slsBusy = false
                    if (data.state === "done") hikari.notify("slsteam-moon installed")
                    else error = "slsteam-moon: " + slsMessage
                    load()
                }
            } else if (name === "slsteam.changed") page.load()
            else if (name === "library.changed" && data.store === "hubcap") page.loadInstalled()
            else if (name === "daemon.state" && data.state === "live") page.load()
        }
    }

    Component.onCompleted: {
        if (Hikari.daemonState === "live") load()
    }

    PageHeader {
        lead: Lithic.tr("Steam manifests straight from hubcapDB. One API key, no Discord login.")
        facts: [
            {label: Lithic.tr("Installed"), value: page.installed.length},
            {label: Lithic.tr("Runtime"), value: page.slsInstalled ? (page.slsVersion || Lithic.tr("Installed")) : Lithic.tr("Not installed"), lit: page.slsInstalled},
            {label: Lithic.tr("API key"), value: page.configured ? Lithic.tr("Key set") : Lithic.tr("No key"), lit: page.configured}
        ]

        Action {
            text: Lithic.tr("Refresh")
            kind: "quiet"
            glyph: "refresh"
            busy: page.loading
            onClicked: page.load()
        }
        Action {
            text: Lithic.tr("Open Store")
            kind: "tonal"
            glyph: "storefront"
            onClicked: hikari.navigate("store")
        }
    }

    Slab {
        visible: !!page.error
        Layout.fillWidth: true
        tone: "failed"
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            Label { text: Lithic.tr("hubcapDB error"); typeRole: "row" }
            BodyText { objectName: "hubcapError"; text: page.error }
            Action { text: Lithic.tr("Dismiss"); kind: "quiet"; onClicked: page.error = "" }
        }
    }

    // Side-by-side 2-column Preflight Strip: Runtime (left) + API key (right)
    GridLayout {
        Layout.fillWidth: true
        columns: page.twoCol ? 2 : 1
        columnSpacing: LithicTokens.space.s4
        rowSpacing: LithicTokens.space.s4

        SpecimenCard {
            Layout.fillWidth: true
            Layout.fillHeight: true
            accentTone: page.slsInstalled ? "alive" : (!page.slsSteamFound ? "attention" : "")
            accentEdge: "top"
            showNotch: true
            inset: LithicTokens.space.s3

            ColumnLayout {
                width: parent.width
                spacing: LithicTokens.space.s3

                RowLayout {
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s2
                    Label {
                        visible: hikari.tone.engraved
                        text: "01 / 03"
                        typeRole: "monoSm"
                        ink: hikari.tone.accent
                        numeric: true
                    }
                    Label {
                        Layout.fillWidth: true
                        text: Lithic.tr("Runtime")
                        typeRole: "title"
                    }
                    Claim {
                        tone: page.slsInstalled ? "alive" : "idle"
                        text: page.slsInstalled ? (page.slsVersion || Lithic.tr("Installed")) : Lithic.tr("Not installed")
                    }
                }

                Rectangle { Layout.fillWidth: true; height: 1; color: hikari.tone.guide }

                BodyText {
                    Layout.fillWidth: true
                    muted: true
                    text: page.slsSteamFound
                        ? Lithic.tr("slsteam-moon is installed automatically from its release mirror when you install a game from Store; no LuaTools, Lumen or Discord setup needed.")
                        : Lithic.tr("Native Steam was not found. Install Steam first; slsteam-moon only works with native Steam.")
                }

                BodyText {
                    visible: !!page.slsMessage
                    objectName: "slsMessage"
                    muted: true
                    text: page.slsMessage
                    wrapMode: Text.Wrap
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s2
                    Action {
                        objectName: "slsInstall"
                        text: page.slsInstalled && page.slsUpdate ? Lithic.tr("Update slsteam-moon") : Lithic.tr("Install slsteam-moon")
                        kind: "tonal"
                        glyph: "download"
                        enabled: page.slsSteamFound && !page.slsBusy
                        busy: page.slsBusy
                        onClicked: page.installSlsteam()
                    }
                }
            }
        }

        SpecimenCard {
            Layout.fillWidth: true
            Layout.fillHeight: true
            accentTone: page.configured ? "alive" : ""
            accentEdge: "top"
            showNotch: true
            inset: LithicTokens.space.s3

            ColumnLayout {
                width: parent.width
                spacing: LithicTokens.space.s3

                RowLayout {
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s2
                    Label {
                        visible: hikari.tone.engraved
                        text: "02 / 03"
                        typeRole: "monoSm"
                        ink: hikari.tone.accent
                        numeric: true
                    }
                    Label {
                        Layout.fillWidth: true
                        text: Lithic.tr("API key")
                        typeRole: "title"
                    }
                    Claim {
                        tone: page.configured ? "alive" : "idle"
                        text: page.configured ? Lithic.tr("Key set") : Lithic.tr("No key")
                    }
                }

                Rectangle { Layout.fillWidth: true; height: 1; color: hikari.tone.guide }

                BodyText {
                    muted: true
                    text: page.configured
                        ? ("Stored in " + (page.backend || "the system keyring") + ". Not required: Discord.")
                        : Lithic.tr("Paste an smm_ API key from hubcapmanifest.com. Stored in the system keyring and never read back to this window.")
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s2
                    Field {
                        id: keyField
                        objectName: "hubcapKey"
                        Layout.fillWidth: true
                        label: Lithic.tr("API key")
                        secret: true
                        mono: true
                        placeholderText: page.configured ? Lithic.tr("Replace the stored key") : "smm_..."
                        errorText: page.keyError
                    }
                    Action {
                        objectName: "hubcapStoreKey"
                        Layout.alignment: Qt.AlignBottom
                        text: Lithic.tr("Store key")
                        kind: keyField.text.trim() !== "" ? "gold" : "tonal"
                        busy: page.savingKey
                        enabled: keyField.text.trim() !== ""
                        onClicked: page.saveKey()
                    }
                }

                RowLayout {
                    visible: page.configured
                    Layout.fillWidth: true
                    Item { Layout.fillWidth: true }
                    Action {
                        text: Lithic.tr("Forget key")
                        danger: true
                        onClicked: page.forgetKey()
                    }
                }
            }
        }
    }

    // Full-Width Installed Manifest Ledger (immediately visible above the fold)
    RowLayout {
        Layout.fillWidth: true
        spacing: LithicTokens.space.s2
        SectionTitle {
            Layout.fillWidth: true
            text: Lithic.tr("Installed")
            index: 3
            total: 3
        }
        Action {
            visible: page.installed.length > 0
            objectName: "hubcapSync"
            text: Lithic.tr("Sync updates")
            kind: "tonal"
            glyph: "refresh"
            enabled: !page.syncing
            busy: page.syncing
            onClicked: page.sync()
        }
    }

    Panel {
        visible: page.installed.length > 0
        spacingInside: 0
        Repeater {
            model: page.installed
            SettingRow {
                required property var modelData
                required property int index
                Layout.fillWidth: true
                first: index === 0
                title: modelData.title
                detail: "App " + modelData.id + " · Steam manifest"
                Action {
                    text: Lithic.tr("Launch")
                    kind: "tonal"
                    glyph: "play_arrow"
                    onClicked: Hikari.call("game.launch", {store: modelData.store, id: modelData.id},
                        () => hikari.notify("Launching " + modelData.title),
                        message => hikari.notify("Could not launch: " + message))
                }
                Action { text: Lithic.tr("Remove"); kind: "quiet"; onClicked: page.uninstall(modelData.id, modelData.title) }
            }
        }
    }

    Slab {
        visible: page.installed.length === 0
        Layout.fillWidth: true
        inset: LithicTokens.space.s3
        RowLayout {
            width: parent.width
            spacing: LithicTokens.space.s3
            BodyText {
                Layout.fillWidth: true
                muted: true
                text: page.loading
                    ? Lithic.tr("Checking hubcapDB status and installed manifests...")
                    : Lithic.tr("No hubcapDB manifests installed yet. Browse and install titles from the HubcapDB tab in Store once your key is set.")
            }
            Action {
                visible: !page.loading
                text: Lithic.tr("Browse Store")
                kind: "quiet"
                glyph: "arrow_forward"
                onClicked: hikari.navigate("store")
            }
        }
    }
}
