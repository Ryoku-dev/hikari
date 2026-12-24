import QtQuick
import QtQuick.Layouts
import Lithic
import ".."

// hubcapDB page: runtime state, API key, and installed titles (sync/launch/remove).
// Browsing and installing live in the Store's HubcapDB tab. everything here goes
// through hubcap.* / settings.* RPCs; the daemon owns the key and all writes.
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
            slsMessage = "Starting slsteam-moon install…"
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
        lead: "Steam manifests straight from hubcapDB — one API key, no Discord login."
        facts: [
            {label: "Installed", value: page.installed.length},
            {label: "Runtime", value: page.slsInstalled ? (page.slsVersion || "Installed") : "Not installed"}
        ]
    }

    Waiting { active: page.loading; text: "Reading hubcapDB status"; Layout.fillWidth: true }

    Slab {
        visible: !!page.error
        Layout.fillWidth: true
        tone: "failed"
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            Label { text: "hubcapDB error"; typeRole: "row" }
            BodyText { objectName: "hubcapError"; text: page.error }
            Action { text: "Dismiss"; kind: "quiet"; onClicked: page.error = "" }
        }
    }

    SectionTitle { text: "Runtime"; index: 1; total: 3 }

    Slab {
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s3
            RowLayout {
                Layout.fillWidth: true
                spacing: LithicTokens.space.s2
                Claim {
                    tone: page.slsInstalled ? "alive" : "idle"
                    text: page.slsInstalled ? (page.slsVersion || "Installed") : "Not installed"
                }
                BodyText {
                    Layout.fillWidth: true
                    muted: true
                    text: page.slsSteamFound
                        ? "slsteam-moon is installed automatically from its release mirror when you install a game from Store; no LuaTools, Lumen or Discord setup needed."
                        : "Native Steam was not found. Install Steam first; slsteam-moon only works with native Steam."
                }
            }
            BodyText {
                visible: !!page.slsMessage
                objectName: "slsMessage"
                muted: true
                text: page.slsMessage
                wrapMode: Text.Wrap
            }
            RowLayout {
                spacing: LithicTokens.space.s2
                Action {
                    objectName: "slsInstall"
                    text: page.slsInstalled && page.slsUpdate ? "Update slsteam-moon" : "Install slsteam-moon"
                    kind: "line"
                    enabled: page.slsSteamFound && !page.slsBusy
                    busy: page.slsBusy
                    onClicked: page.installSlsteam()
                }
            }
        }
    }

    SectionTitle { text: "API key"; index: 2; total: 3 }

    Slab {
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s3
            RowLayout {
                Layout.fillWidth: true
                spacing: LithicTokens.space.s2
                Claim {
                    tone: page.configured ? "alive" : "idle"
                    text: page.configured ? "Key set" : "No key"
                }
                BodyText {
                    muted: true
                    text: page.configured
                        ? ("Stored in " + (page.backend || "the system keyring") + ". Not required: Discord.")
                        : "Paste an smm_ API key from hubcapmanifest.com. Stored in the system keyring and never read back to this window."
                }
            }
            Field {
                id: keyField
                objectName: "hubcapKey"
                Layout.fillWidth: true
                label: "API key"
                secret: true
                mono: true
                placeholderText: page.configured ? "Replace the stored key" : "smm_..."
                errorText: page.keyError
            }
            RowLayout {
                spacing: LithicTokens.space.s2
                Action {
                    objectName: "hubcapStoreKey"
                    text: "Store key"
                    primary: true
                    busy: page.savingKey
                    enabled: keyField.text.trim() !== ""
                    onClicked: page.saveKey()
                }
                Action {
                    visible: page.configured
                    text: "Forget key"
                    danger: true
                    onClicked: page.forgetKey()
                }
            }
        }
    }

    SectionTitle {
        text: "Installed"
        index: 3
        total: 3
    }

    RowLayout {
        visible: page.installed.length > 0
        Layout.fillWidth: true
        spacing: LithicTokens.space.s2
        BodyText {
            Layout.fillWidth: true
            muted: true
            text: "Browse and install more titles from the HubcapDB tab in Store. Manifests are synced automatically when they change."
        }
        Action {
            objectName: "hubcapSync"
            text: "Sync updates"
            kind: "line"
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
                    text: "Launch"
                    kind: "line"
                    onClicked: Hikari.call("game.launch", {store: modelData.store, id: modelData.id},
                        () => hikari.notify("Launching " + modelData.title),
                        message => hikari.notify("Could not launch: " + message))
                }
                Action { text: "Remove"; kind: "quiet"; onClicked: page.uninstall(modelData.id, modelData.title) }
            }
        }
    }
}
